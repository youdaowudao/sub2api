package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const videoSuccessSettingKey = "video_success_source"
const videoSuccessInterval = 3 * time.Hour

type VideoSuccessSource struct {
	URL     string `json:"statistics_url"`
	Enabled bool   `json:"enabled"`
}

func (c VideoSuccessSource) valid() bool {
	if c.URL == "" {
		return !c.Enabled
	}
	u, err := url.Parse(c.URL)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(c.URL, "?#")
}

type videoSuccessSnapshot struct {
	config      VideoSuccessSource
	unavailable bool
	feed        map[string][]VideoSuccessRecord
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
	state.unavailable = readFailed || (raw != "" && (adminaccess.DecodeStrictJSON([]byte(raw), &state.config) != nil || !state.config.valid()))
	if state.unavailable {
		state.config = VideoSuccessSource{}
	}
	s.videoSuccess.current.Store(state)
}

func (s *SettingService) GetVideoSuccessSource() (VideoSuccessSource, error) {
	state := s.videoSuccessSnapshot()
	if state.unavailable {
		return VideoSuccessSource{}, infraerrors.ServiceUnavailable("VIDEO_SUCCESS_UNAVAILABLE", "未能加载统计设置，当前不展示统计，请检查配置后重试")
	}
	return state.config, nil
}

func (s *SettingService) SaveVideoSuccessSource(ctx context.Context, c VideoSuccessSource) error {
	c.URL = strings.TrimSpace(c.URL)
	if !c.valid() {
		return infraerrors.BadRequest("VIDEO_SUCCESS_URL", "设置未保存，请填写不含认证信息、查询参数或片段的公开 HTTPS 网址，或清空网址并关闭定时更新")
	}
	v := &s.videoSuccess
	v.save.Lock()
	defer v.save.Unlock()
	old := s.videoSuccessSnapshot()
	if !old.unavailable && old.config == c {
		return nil
	}
	raw, _ := json.Marshal(c)
	if err := s.settingRepo.Set(ctx, videoSuccessSettingKey, string(raw)); err != nil {
		return infraerrors.ServiceUnavailable("VIDEO_SUCCESS_SAVE", "统计设置未保存，请稍后重试")
	}
	next := &videoSuccessSnapshot{config: c}
	if old.config.URL == c.URL {
		next.feed = s.videoSuccessSnapshot().feed
	}
	v.current.Store(next)
	select {
	case v.wake <- struct{}{}:
	default:
	}
	return nil
}

func (s *ModelPlazaService) RefreshVideoSuccess(ctx context.Context) error {
	if s == nil || s.videoGateway == nil || s.videoGateway.settingService == nil {
		return errVideoSuccessRead
	}
	return s.videoGateway.refreshVideoSuccess(ctx, false)
}

var errVideoSuccessRead = infraerrors.ServiceUnavailable("VIDEO_SUCCESS_READ", "上游统计更新失败，仅显示匹配的有效手填数据，请核对网址和数据格式后重试")

func (s *OpenAIGatewayService) refreshVideoSuccess(ctx context.Context, scheduled bool) error {
	v := &s.settingService.videoSuccess
	if !v.refreshing.TryLock() {
		return infraerrors.Conflict("VIDEO_SUCCESS_BUSY", "统计正在更新，请稍后再试")
	}
	defer v.refreshing.Unlock()
	state := v.current.Load()
	if state == nil || state.config.URL == "" || (scheduled && !state.config.Enabled) {
		return infraerrors.BadRequest("VIDEO_SUCCESS_NO_URL", "未更新，请先保存统计网址")
	}
	feed := s.fetchVideoSuccess(ctx, state.config.URL)
	if !v.current.CompareAndSwap(state, &videoSuccessSnapshot{config: state.config, feed: feed}) {
		return infraerrors.Conflict("VIDEO_SUCCESS_CHANGED", "统计设置已变更，本次结果已丢弃，请重新更新")
	}
	if feed == nil {
		return errVideoSuccessRead
	}
	return nil
}

func (s *OpenAIGatewayService) fetchVideoSuccess(ctx context.Context, address string) map[string][]VideoSuccessRecord {
	if s.httpUpstream == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := s.validateOutboundURL(address); err != nil {
		return nil
	}
	ctx = context.WithValue(ctx, httpUpstreamProfileContextKey{}, HTTPUpstreamProfileDefault)
	ctx = WithHTTPUpstreamPublicHostsOnly(WithHTTPUpstreamRedirectsDisabled(ctx))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Accept", "application/json")
	resp, err := s.httpUpstream.Do(req, "", 0, 0)
	if err != nil || resp == nil || resp.Body == nil {
		return nil
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	raw, err := readVideoRelayBody(resp.Body, videoRelayResponseLimit)
	var feed map[string][]VideoSuccessRecord
	if err != nil || ctx.Err() != nil || adminaccess.DecodeStrictJSON(raw, &feed) != nil || len(feed) == 0 {
		return nil
	}
	return feed
}

func (s *OpenAIGatewayService) runVideoSuccessUpdates(ctx context.Context) {
	for ctx.Err() == nil {
		var tick <-chan time.Time
		var timer *time.Timer
		if s.settingService.videoSuccessSnapshot().config.Enabled {
			timer = time.NewTimer(videoSuccessInterval)
			tick = timer.C
		}
		select {
		case <-ctx.Done():
		case <-s.settingService.videoSuccess.wake:
		case <-tick:
			_ = s.refreshVideoSuccess(ctx, true)
		}
		if timer != nil {
			timer.Stop()
		}
	}
}
