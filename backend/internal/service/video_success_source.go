package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const videoSuccessSettingKey = "video_success_source"
const videoSuccessInterval = 3 * time.Hour

type videoSuccessConfig[Site any] struct {
	URL        string `json:"statistics_url"`
	Enabled    bool   `json:"enabled"`
	DailyRuns  int    `json:"daily_runs,omitempty"`
	ShowCounts bool   `json:"show_counts_to_users,omitempty"`
	Sites      []Site `json:"video_stats_sources,omitempty"`
}

type VideoSuccessSource = videoSuccessConfig[VideoStatsSiteInput]
type videoSuccessStored = videoSuccessConfig[videoStatsSite]
type VideoSuccessSourceView = videoSuccessConfig[VideoStatsSiteView]

func (c videoSuccessConfig[Site]) valid() bool {
	if len(c.Sites) > 0 {
		return c.URL == "" && c.DailyRuns >= 0 && c.DailyRuns <= 3
	}
	if c.URL == "" {
		return !c.Enabled
	}
	u, err := url.Parse(c.URL)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(c.URL, "?#")
}

func (c videoSuccessConfig[Site]) period() time.Duration {
	runs := c.DailyRuns
	if runs == 0 {
		runs = 2
	}
	return 24 * time.Hour / time.Duration(runs)
}

type videoSuccessSnapshot struct {
	config      videoSuccessStored
	unavailable bool
	feed        map[string][]VideoSuccessRecord
	sites       map[string]videoStatsResult
}

func (s videoSuccessSnapshot) records(id string, manual *VideoSuccessManual) (feed, fallback []VideoSuccessRecord) {
	if id == "" || s.unavailable {
		return nil, nil
	}
	if manual != nil && manual.Supply == id {
		fallback = manual.Manual
	}
	if s.config.URL != "" {
		feed = s.feed[id]
	}
	return feed, fallback
}

type videoSuccessSourceState struct {
	current    atomic.Pointer[videoSuccessSnapshot]
	save       sync.Mutex
	refreshing sync.Mutex
	wake       chan struct{}
	encryptor  SecretEncryptor
}

func (s *SettingService) videoSuccessSnapshot() videoSuccessSnapshot {
	if s != nil {
		if state := s.videoSuccess.current.Load(); state != nil {
			return *state
		}
	}
	return videoSuccessSnapshot{}
}

func (s *SettingService) loadVideoSuccessSource(raw string, readFailed bool) {
	state := &videoSuccessSnapshot{}
	state.unavailable = readFailed || (raw != "" && (adminaccess.DecodeStrictJSON([]byte(raw), &state.config) != nil || !state.config.valid() || !validStoredVideoStatsSites(state.config.Sites)))
	if state.unavailable {
		state.config = videoSuccessStored{}
	}
	s.videoSuccess.current.Store(state)
}

func (s *SettingService) GetVideoSuccessSource() (VideoSuccessSourceView, error) {
	state := s.videoSuccessSnapshot()
	if state.unavailable {
		return VideoSuccessSourceView{}, infraerrors.ServiceUnavailable("VIDEO_SUCCESS_UNAVAILABLE", "未能加载统计设置，当前不展示统计，请检查配置后重试")
	}
	c := state.config
	view := VideoSuccessSourceView{URL: c.URL, Enabled: c.Enabled, DailyRuns: c.DailyRuns, ShowCounts: c.ShowCounts}
	for _, site := range c.Sites {
		result := state.sites[site.Host]
		entry := VideoStatsSiteView{Host: site.Host, Metric: site.Metric, SecretConfigured: site.Ciphertext != ""}
		if !result.at.IsZero() {
			entry.LastAt = &result.at
			entry.LastResult = "success"
			if result.reason != "" {
				entry.LastResult = "failed"
				entry.LastReason = result.reason
				entry.HTTPStatus = result.status
			}
		}
		view.Sites = append(view.Sites, entry)
	}
	return view, nil
}

func (s *SettingService) SaveVideoSuccessSource(ctx context.Context, input VideoSuccessSource) error {
	input.URL = strings.TrimSpace(input.URL)
	if input.URL != "" && len(input.Sites) > 0 {
		return infraerrors.BadRequest("VIDEO_SUCCESS_MIXED", "设置未保存，统计网址和统计域名不能混填")
	}
	if !input.valid() {
		if len(input.Sites) > 0 {
			return infraerrors.BadRequest("VIDEO_SUCCESS_FREQUENCY", "设置未保存，每家每天只能更新 1、2 或 3 次")
		}
		return infraerrors.BadRequest("VIDEO_SUCCESS_URL", "设置未保存，请填写不含认证信息、查询参数或片段的公开 HTTPS 网址，或清空网址并关闭定时更新")
	}
	v := &s.videoSuccess
	v.save.Lock()
	defer v.save.Unlock()
	old := s.videoSuccessSnapshot()
	sites, err := s.prepareVideoStatsSites(input.Sites, old.config.Sites)
	if err != nil {
		return err
	}
	c := videoSuccessStored{URL: input.URL, Enabled: input.Enabled, ShowCounts: input.ShowCounts, Sites: sites}
	if len(sites) > 0 {
		c.DailyRuns = input.DailyRuns
	}
	if !old.unavailable && sameVideoSuccessSchedule(old.config, c) &&
		old.config.ShowCounts == c.ShowCounts && slices.Equal(old.config.Sites, c.Sites) {
		return nil
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err := s.settingRepo.Set(ctx, videoSuccessSettingKey, string(raw)); err != nil {
		return infraerrors.ServiceUnavailable("VIDEO_SUCCESS_SAVE", "统计设置未保存，请稍后重试")
	}
	s.publishVideoSuccessConfig(c, false)
	return nil
}

// publishVideoSuccessConfig keeps results only for the same source. The caller
// serializes configuration writes with videoSuccess.save.
func (s *SettingService) publishVideoSuccessConfig(c videoSuccessStored, unavailable bool) {
	v := &s.videoSuccess
	old := s.videoSuccessSnapshot()
	if old.unavailable == unavailable && sameVideoSuccessSchedule(old.config, c) &&
		old.config.ShowCounts == c.ShowCounts && slices.Equal(old.config.Sites, c.Sites) {
		return
	}
	for {
		current := v.current.Load()
		next := &videoSuccessSnapshot{config: c, unavailable: unavailable}
		if current != nil && !unavailable {
			if current.config.URL == c.URL {
				next.feed = current.feed
			}
			for _, site := range c.Sites {
				if result, ok := current.sites[site.Host]; ok && slices.Contains(current.config.Sites, site) {
					if next.sites == nil {
						next.sites = make(map[string]videoStatsResult)
					}
					next.sites[site.Host] = result
				}
			}
		}
		if v.current.CompareAndSwap(current, next) {
			break
		}
	}
	if !sameVideoSuccessSchedule(old.config, c) {
		select {
		case v.wake <- struct{}{}:
		default:
		}
	}
}

func (s *ModelPlazaService) RefreshVideoSuccess(ctx context.Context) error {
	if s == nil || s.videoGateway == nil || s.videoGateway.settingService == nil {
		return errVideoSuccessRead
	}
	return s.videoGateway.refreshVideoSuccess(ctx, false)
}

func (s *ModelPlazaService) RefreshVideoSuccessSite(ctx context.Context, host string) error {
	if s == nil || s.videoGateway == nil || s.videoGateway.settingService == nil {
		return errVideoSuccessRead
	}
	return s.videoGateway.refreshVideoSuccessSite(ctx, host)
}

var errVideoSuccessRead = infraerrors.ServiceUnavailable("VIDEO_SUCCESS_READ", "统计更新失败，仅显示匹配的有效手填数据，请核对网址和数据格式后重试")
var errVideoSuccessBusy = infraerrors.Conflict("VIDEO_SUCCESS_BUSY", "统计正在更新，请稍后再试")
var errVideoSuccessChanged = infraerrors.Conflict("VIDEO_SUCCESS_CHANGED", "统计设置已变更，本次结果已丢弃，请重新更新")

func (s *OpenAIGatewayService) refreshVideoSuccess(ctx context.Context, scheduled bool) error {
	v := &s.settingService.videoSuccess
	if !v.refreshing.TryLock() {
		return errVideoSuccessBusy
	}
	defer v.refreshing.Unlock()
	state := v.current.Load()
	if state == nil || state.config.URL == "" || (scheduled && !state.config.Enabled) {
		return infraerrors.BadRequest("VIDEO_SUCCESS_NO_URL", "未更新，请先保存统计网址")
	}
	feed := s.fetchVideoSuccess(ctx, state.config.URL)
	if !v.current.CompareAndSwap(state, &videoSuccessSnapshot{config: state.config, feed: feed}) {
		return errVideoSuccessChanged
	}
	if feed == nil {
		return errVideoSuccessRead
	}
	return nil
}

func (s *OpenAIGatewayService) fetchVideoSuccess(ctx context.Context, address string) map[string][]VideoSuccessRecord {
	raw, _, _ := s.readVideoStats(ctx, address, "")
	var feed map[string][]VideoSuccessRecord
	if raw == nil || adminaccess.DecodeStrictJSON(raw, &feed) != nil || len(feed) == 0 {
		return nil
	}
	return feed
}

func (s *OpenAIGatewayService) readVideoStats(ctx context.Context, address, secret string) ([]byte, string, int) {
	if s.httpUpstream == nil {
		return nil, "request", 0
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := s.validateOutboundURL(address); err != nil {
		return nil, "address", 0
	}
	ctx = context.WithValue(ctx, httpUpstreamProfileContextKey{}, HTTPUpstreamProfileDefault)
	ctx = WithHTTPUpstreamPublicHostsOnly(WithHTTPUpstreamRedirectsDisabled(ctx))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, "address", 0
	}
	req.Header.Set("Accept", "application/json")
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	resp, err := s.httpUpstream.Do(req, "", 0, 0)
	if err != nil || resp == nil || resp.Body == nil {
		return nil, videoStatsReadFailure(ctx, err), 0
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, "http", resp.StatusCode
	}
	raw, err := readVideoRelayBody(resp.Body, videoRelayResponseLimit)
	if err != nil || ctx.Err() != nil {
		return nil, videoStatsReadFailure(ctx, err), 0
	}
	return raw, "", 0
}

func (s *OpenAIGatewayService) runVideoSuccessUpdates(ctx context.Context) {
	settings := s.settingService
	var previous videoSuccessStored
	var earliest time.Time
	for ctx.Err() == nil {
		config := settings.videoSuccessSnapshot().config
		now := time.Now()
		if !sameVideoSuccessSchedule(previous, config) {
			earliest = nextVideoStatsWindow(now)
			previous = config
		}
		var tick <-chan time.Time
		var timer *time.Timer
		var site int
		var at time.Time
		if config.Enabled {
			delay := videoSuccessInterval
			if len(config.Sites) > 0 {
				at, site = nextVideoStatsTime(now, earliest, config)
				delay = at.Sub(now)
			}
			timer = time.NewTimer(delay)
			tick = timer.C
		}
		select {
		case <-ctx.Done():
		case <-settings.videoSuccess.wake:
		case <-tick:
			if ctx.Err() == nil {
				if len(config.Sites) == 0 {
					if sameVideoSuccessSchedule(settings.videoSuccessSnapshot().config, config) {
						_ = s.refreshVideoSuccess(ctx, true)
					}
				} else if time.Now().Before(nextVideoStatsWindow(at)) {
					s.refreshBuiltinVideoStats(ctx, config, site, nextVideoStatsWindow(at))
				}
			}
		}
		if timer != nil {
			timer.Stop()
		}
	}
}
