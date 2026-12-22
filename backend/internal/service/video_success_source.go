package service

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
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
	config           videoSuccessStored
	unavailable      bool
	readFailed       bool
	revision         time.Time
	feedMarker       string
	sharedFeedMarker *videoSuccessFeedMarker
	feed             map[string][]VideoSuccessRecord
	sites            map[string]videoStatsResult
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
	cache      VideoSuccessCache
	leaderLock LeaderLockCache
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

// Shared configuration is read only by video statistics consumers. The
// persisted revision ensures an updated configuration cannot see late results.
func (s *SettingService) readVideoSuccessSnapshot(ctx context.Context) videoSuccessSnapshot {
	state := s.readVideoSuccessConfig(ctx)
	if s != nil && s.sharedWorkers && !state.unavailable && (state.config.URL != "" || len(state.config.Sites) != 0) {
		return s.readSharedVideoSuccessResults(ctx, state)
	}
	return state
}

func (s *SettingService) readVideoSuccessConfig(ctx context.Context) videoSuccessSnapshot {
	if s == nil || !s.sharedWorkers {
		return s.videoSuccessSnapshot()
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	s.videoSuccess.save.Lock()
	defer s.videoSuccess.save.Unlock()
	state, _ := s.reloadVideoSuccessSnapshot(ctx)
	return state
}

type videoSuccessRequestSnapshotKey struct{}

func (s *SettingService) reloadVideoSuccessSnapshot(ctx context.Context) (videoSuccessSnapshot, error) {
	if s.settingRepo == nil {
		return videoSuccessSnapshot{unavailable: true, readFailed: true}, errVideoSuccessRead
	}
	row, err := s.settingRepo.Get(ctx, videoSuccessSettingKey)
	if err != nil && !errors.Is(err, ErrSettingNotFound) {
		return videoSuccessSnapshot{unavailable: true, readFailed: true}, err
	}
	var c videoSuccessStored
	var raw string
	var revision time.Time
	if row != nil {
		raw, revision = row.Value, row.UpdatedAt
	}
	if raw != "" && (adminaccess.DecodeStrictJSON([]byte(raw), &c) != nil || !c.valid() || !validStoredVideoStatsSites(c.Sites)) {
		return videoSuccessSnapshot{unavailable: true, revision: revision}, nil
	}
	old := s.videoSuccessSnapshot()
	if old.unavailable || !old.revision.Equal(revision) || !sameVideoSuccessSchedule(old.config, c) || old.config.ShowCounts != c.ShowCounts || !slices.Equal(old.config.Sites, c.Sites) {
		s.publishVideoSuccessConfig(c, revision)
	}
	return s.videoSuccessSnapshot(), nil
}

func (s *SettingService) GetVideoSuccessSource(contexts ...context.Context) (VideoSuccessSourceView, error) {
	ctx := context.Background()
	if len(contexts) > 0 {
		ctx = contexts[0]
	}
	state := s.readVideoSuccessSnapshot(ctx)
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
	if s.sharedWorkers {
		var err error
		old, err = s.reloadVideoSuccessSnapshot(ctx)
		if err != nil {
			return infraerrors.ServiceUnavailable("VIDEO_SUCCESS_UNAVAILABLE", "未能加载当前统计设置，请稍后重试")
		}
	}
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
	var revision time.Time
	if s.sharedWorkers {
		retained := s.matchingSharedVideoResults(ctx, old, c)
		repository, ok := s.settingRepo.(interface {
			CompareAndSetVideoSuccessConfig(context.Context, *time.Time, time.Time, string) (bool, error)
		})
		if !ok {
			return infraerrors.ServiceUnavailable("VIDEO_SUCCESS_SAVE", "统计设置未保存，请稍后重试")
		}
		var expected *time.Time
		revision = time.Now().UTC().Truncate(time.Microsecond)
		if !old.revision.IsZero() {
			expected = &old.revision
			if !revision.After(old.revision) {
				revision = old.revision.Add(time.Microsecond)
			}
		}
		written, err := repository.CompareAndSetVideoSuccessConfig(ctx, expected, revision, string(raw))
		if err != nil {
			return infraerrors.ServiceUnavailable("VIDEO_SUCCESS_SAVE", "统计设置未保存，请稍后重试")
		}
		if !written {
			return errVideoSuccessChanged
		}
		for field, value := range retained {
			// A result is optional; the committed setting remains authoritative
			// even if Redis cannot preserve an older matching result.
			if err := v.cache.WriteVideoSuccessResult(ctx, videoSuccessRevisionKey(revision), field, value, videoSuccessResultsTTL, true); err != nil {
				slog.Warn("video success: matching result could not be retained")
			}
		}
	} else if err := s.settingRepo.Set(ctx, videoSuccessSettingKey, string(raw)); err != nil {
		return infraerrors.ServiceUnavailable("VIDEO_SUCCESS_SAVE", "统计设置未保存，请稍后重试")
	}
	s.publishVideoSuccessConfig(c, revision)
	return nil
}

func (s *SettingService) publishVideoSuccessConfig(c videoSuccessStored, revision time.Time) {
	v := &s.videoSuccess
	var old videoSuccessStored
	for {
		current := v.current.Load()
		next := &videoSuccessSnapshot{config: c, revision: revision}
		if current != nil {
			old = current.config
		}
		if current != nil {
			if current.config.URL == c.URL {
				next.feed = current.feed
				next.feedMarker = current.feedMarker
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
	if !sameVideoSuccessSchedule(old, c) {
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
	var slot *videoSuccessScheduleSlot
	if scheduled {
		value := legacyVideoSuccessSlot(time.Now())
		slot = &value
	}
	return s.refreshVideoSuccessAt(ctx, nil, slot)
}

func (s *OpenAIGatewayService) refreshVideoSuccessAt(ctx context.Context, expected *videoSuccessStored, slot *videoSuccessScheduleSlot) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	v := &s.settingService.videoSuccess
	if !v.refreshing.TryLock() {
		return errVideoSuccessBusy
	}
	defer v.refreshing.Unlock()
	if s.settingService.readVideoSuccessConfig(ctx).unavailable {
		if slot != nil {
			return errVideoSuccessScheduleRetry
		}
		return errVideoSuccessRead
	}
	state := v.current.Load()
	if state == nil || state.config.URL == "" || (slot != nil && !state.config.Enabled) {
		return infraerrors.BadRequest("VIDEO_SUCCESS_NO_URL", "未更新，请先保存统计网址")
	}
	if expected != nil && !sameVideoSuccessSchedule(state.config, *expected) {
		return errVideoSuccessChanged
	}
	release, err := s.settingService.acquireVideoSuccessRefresh(ctx, state, slot, "feed")
	if err != nil {
		return err
	}
	defer release()
	feed := s.fetchVideoSuccess(ctx, state.config.URL)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	next := *state
	next.feed = feed
	if s.settingService.sharedWorkers {
		fresh := s.settingService.readVideoSuccessConfig(ctx)
		if fresh.unavailable {
			return errVideoSuccessRead
		}
		if !fresh.revision.Equal(state.revision) {
			return errVideoSuccessChanged
		}
		marker := videoSuccessFeedMarker{Token: uuid.NewString(), Success: feed != nil}
		if err := s.settingService.storeVideoSuccessResult(ctx, state.revision, "feed_refresh", marker); err != nil {
			return errVideoSuccessRead
		}
		next.feedMarker = marker.Token
	}
	if !v.current.CompareAndSwap(state, &next) {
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
	var earliest, nextAt, retryAt time.Time
	var site int
	var refresh <-chan time.Time
	if settings.sharedWorkers {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		refresh = ticker.C
	}
	for ctx.Err() == nil {
		state := settings.readVideoSuccessConfig(ctx)
		now := time.Now()
		if settings.sharedWorkers && state.readFailed {
			// A failed read is not a confirmed disabled configuration. Preserve the
			// pending absolute slot and retry promptly if it is already due.
			delay := time.Minute
			if !nextAt.IsZero() && !now.Before(nextAt) {
				delay = 5 * time.Second
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
			case <-settings.videoSuccess.wake:
			case <-refresh:
			case <-timer.C:
			}
			timer.Stop()
			continue
		}
		config := state.config
		if !sameVideoSuccessSchedule(previous, config) {
			earliest = nextVideoStatsWindow(now)
			nextAt, retryAt = time.Time{}, time.Time{}
		}
		previous = config
		var tick <-chan time.Time
		var timer *time.Timer
		if config.Enabled {
			if nextAt.IsZero() {
				nextAt = now.Add(videoSuccessInterval)
				if len(config.Sites) > 0 {
					nextAt, site = nextVideoStatsTime(now, earliest, config)
				} else if settings.sharedWorkers {
					// All workers use the same legacy feed slot boundaries, so a
					// late admission remains within the slot it was scheduled for.
					nextAt = now.Truncate(videoSuccessInterval).Add(videoSuccessInterval)
				}
			}
			due := nextAt
			if retryAt.After(due) {
				due = retryAt
			}
			timer = time.NewTimer(time.Until(due))
			tick = timer.C
		}
		select {
		case <-ctx.Done():
		case <-settings.videoSuccess.wake:
		case <-refresh:
		case <-tick:
			if ctx.Err() == nil {
				var err error
				slot := legacyVideoSuccessSlot(nextAt)
				if len(config.Sites) > 0 {
					slot = videoSuccessScheduleSlot{at: nextAt, end: nextVideoStatsWindow(nextAt)}
				}
				if !settings.sharedWorkers || time.Now().Before(slot.end) {
					if len(config.Sites) == 0 {
						err = s.refreshVideoSuccessAt(ctx, &config, &slot)
					} else if time.Now().Before(slot.end) {
						err = s.refreshBuiltinVideoStats(ctx, config, site, slot.end, nextAt)
					}
				}
				if settings.sharedWorkers && (errors.Is(err, errVideoSuccessBusy) || errors.Is(err, errVideoSuccessScheduleRetry)) && time.Now().Before(slot.end) {
					retryAt = time.Now().Add(2 * time.Second)
					if retryAt.After(slot.end) {
						retryAt = slot.end
					}
				} else {
					retryAt = time.Time{}
					if !settings.sharedWorkers {
						// The standalone worker retains its original post-refresh
						// scheduling behavior; only supervised slots are shared.
						nextAt = time.Time{}
					} else if len(config.Sites) == 0 {
						// Retain the three-hour cadence, including after a late admission.
						nextAt = nextAt.Add(videoSuccessInterval)
						if !nextAt.After(time.Now()) {
							nextAt = nextAt.Add((time.Since(nextAt)/videoSuccessInterval + 1) * videoSuccessInterval)
						}
					} else {
						nextAt, site = nextVideoStatsTime(nextAt, earliest, config)
						if !time.Now().Before(nextVideoStatsWindow(nextAt)) {
							nextAt, site = nextVideoStatsTime(time.Now(), earliest, config)
						}
					}
				}
			}
		}
		if timer != nil {
			timer.Stop()
		}
	}
}
