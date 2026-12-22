package service

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service/videostats"
)

type VideoStatsSiteInput struct {
	Host        string `json:"host"`
	Metric      string `json:"metric"`
	Secret      string `json:"query_secret,omitempty"`
	ClearSecret bool   `json:"clear_secret,omitempty"`
}

type videoStatsSite struct {
	Host       string `json:"host"`
	Metric     string `json:"metric"`
	Ciphertext string `json:"secret_ciphertext,omitempty"`
}

type VideoStatsSiteView struct {
	Host             string     `json:"host"`
	Metric           string     `json:"metric"`
	SecretConfigured bool       `json:"secret_configured"`
	LastAt           *time.Time `json:"last_at,omitempty"`
	LastResult       string     `json:"last_result,omitempty"`
	LastReason       string     `json:"last_reason,omitempty"`
	HTTPStatus       int        `json:"http_status,omitempty"`
}

type videoStatsResult struct {
	at, expires time.Time
	reason      string
	status      int
	models      map[string]videostats.Result
}

func validVideoStatsHost(host string) bool {
	if len(host) > 253 || !strings.Contains(host, ".") || net.ParseIP(host) != nil {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}
	return true
}

func validVideoStatsMetric(metric string) bool {
	return metric == "output" || metric == "success"
}

func validStoredVideoStatsSites(sites []videoStatsSite) bool {
	seen := make(map[string]bool, len(sites))
	for _, site := range sites {
		if seen[site.Host] || !validVideoStatsHost(site.Host) || !validVideoStatsMetric(site.Metric) {
			return false
		}
		seen[site.Host] = true
	}
	return true
}

func validVideoStatsSecret(secret string) bool {
	return secret != "" && strings.IndexFunc(secret, func(c rune) bool { return c <= ' ' || c >= 127 }) == -1
}

func videoStatsSettingError(index int, field, detail string) error {
	return infraerrors.BadRequest("VIDEO_SUCCESS_SITE", fmt.Sprintf("第 %d 行设置未保存，%s", index+1, detail)).
		WithMetadata(map[string]string{"row": fmt.Sprint(index + 1), "field": field})
}

func (s *SettingService) canStoreVideoStatsSecret() bool {
	return s.cfg != nil && s.IsTotpEncryptionKeyConfigured() && s.videoSuccess.encryptor != nil
}

func (s *SettingService) prepareVideoStatsSites(input []VideoStatsSiteInput, previous []videoStatsSite) ([]videoStatsSite, error) {
	stored := make(map[string]string, len(previous))
	for _, site := range previous {
		stored[site.Host] = site.Ciphertext
	}
	seen := make(map[string]bool, len(input))
	var sites []videoStatsSite
	for i, row := range input {
		host := strings.ToLower(strings.TrimSpace(row.Host))
		if !validVideoStatsHost(host) || seen[host] {
			return nil, videoStatsSettingError(i, "host", "请填写不重复的域名，不含协议、端口或路径")
		}
		if !validVideoStatsMetric(row.Metric) {
			return nil, videoStatsSettingError(i, "metric", "请选择统计口径")
		}
		seen[host] = true
		site := videoStatsSite{Host: host, Metric: row.Metric}
		secret := strings.TrimSpace(row.Secret)
		switch {
		case secret != "":
			if row.ClearSecret || !validVideoStatsSecret(secret) {
				return nil, videoStatsSettingError(i, "secret", "请填写有效的查询密钥，或仅选择清除")
			}
			if !s.canStoreVideoStatsSecret() {
				return nil, videoStatsSettingError(i, "encryption", "当前无法安全保存查询密钥，请联系管理员检查加密配置后重试")
			}
			encrypted, err := s.videoSuccess.encryptor.Encrypt(secret)
			if err != nil || encrypted == "" {
				return nil, videoStatsSettingError(i, "encryption", "当前无法安全保存查询密钥，请联系管理员检查加密配置后重试")
			}
			site.Ciphertext = encrypted
		case !row.ClearSecret:
			site.Ciphertext = stored[host]
		}
		sites = append(sites, site)
	}
	return sites, nil
}

func sameVideoSuccessSchedule(a, b videoSuccessStored) bool {
	if a.URL != b.URL || a.Enabled != b.Enabled || len(a.Sites) != len(b.Sites) {
		return false
	}
	if len(a.Sites) > 0 && a.period() != b.period() {
		return false
	}
	for i := range a.Sites {
		if a.Sites[i].Host != b.Sites[i].Host {
			return false
		}
	}
	return true
}

var videoStatsZone = time.FixedZone("JST", 9*60*60)

func videoStatsDay(t time.Time) time.Time {
	t = t.In(videoStatsZone)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, videoStatsZone)
}

func nextVideoStatsWindow(t time.Time) time.Time {
	day := videoStatsDay(t)
	const window = 8 * time.Hour
	return day.Add((t.Sub(day)/window + 1) * window)
}

func nextVideoStatsTime(now, earliest time.Time, c videoSuccessStored) (time.Time, int) {
	period := c.period()
	for day := videoStatsDay(now); ; day = day.Add(24 * time.Hour) {
		for offset := time.Duration(0); offset < 24*time.Hour; offset += period {
			for i := range c.Sites {
				at := day.Add(offset + 4*time.Hour*time.Duration(i)/time.Duration(len(c.Sites)))
				if at.After(now) && !at.Before(earliest) {
					return at, i
				}
			}
		}
	}
}

func videoStatsReadFailure(ctx context.Context, err error) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, errVideoRelayBodyTooLarge) {
		return "limit"
	}
	return "request"
}

func (s *OpenAIGatewayService) refreshVideoSuccessSite(ctx context.Context, host string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	v := &s.settingService.videoSuccess
	if !v.refreshing.TryLock() {
		return errVideoSuccessBusy
	}
	defer v.refreshing.Unlock()
	if s.settingService.readVideoSuccessConfig(ctx).unavailable {
		return errVideoSuccessRead
	}
	state := v.current.Load()
	if state != nil {
		i := slices.IndexFunc(state.config.Sites, func(site videoStatsSite) bool { return site.Host == host })
		if i >= 0 {
			release, err := s.settingService.acquireVideoSuccessRefresh(ctx, state, nil, "site:"+state.config.Sites[i].Host)
			if err != nil {
				return err
			}
			defer release()
			return s.collectBuiltinVideoStats(ctx, state, state.config.Sites[i])
		}
	}
	return infraerrors.BadRequest("VIDEO_SUCCESS_NO_SITE", "未更新，请先保存该统计域名")
}

func (s *OpenAIGatewayService) refreshBuiltinVideoStats(ctx context.Context, config videoSuccessStored, index int, windowEnd time.Time, scheduledAt ...time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	v := &s.settingService.videoSuccess
	if s.settingService.sharedWorkers {
		if !v.refreshing.TryLock() {
			return errVideoSuccessBusy
		}
	} else {
		v.refreshing.Lock()
	}
	defer v.refreshing.Unlock()
	if s.settingService.readVideoSuccessConfig(ctx).unavailable {
		return errVideoSuccessScheduleRetry
	}
	state := v.current.Load()
	if ctx.Err() != nil || !time.Now().Before(windowEnd) || state == nil || index < 0 || index >= len(state.config.Sites) ||
		!state.config.Enabled || !sameVideoSuccessSchedule(state.config, config) {
		return errVideoSuccessChanged
	}
	slotAt := windowEnd
	if len(scheduledAt) != 0 {
		slotAt = scheduledAt[0]
	}
	slot := videoSuccessScheduleSlot{at: slotAt, end: windowEnd}
	release, err := s.settingService.acquireVideoSuccessRefresh(ctx, state, &slot, "site:"+state.config.Sites[index].Host)
	if err != nil {
		return err
	}
	defer release()
	return s.collectBuiltinVideoStats(ctx, state, state.config.Sites[index])
}

func (s *OpenAIGatewayService) collectBuiltinVideoStats(ctx context.Context, state *videoSuccessSnapshot, site videoStatsSite) error {
	v := &s.settingService.videoSuccess
	result := s.fetchBuiltinVideoStats(ctx, site, state.config.period())
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if s.settingService.sharedWorkers {
		fresh := s.settingService.readVideoSuccessConfig(ctx)
		if fresh.unavailable {
			return errVideoSuccessRead
		}
		if !fresh.revision.Equal(state.revision) {
			return errVideoSuccessChanged
		}
		i := slices.Index(state.config.Sites, site)
		if i < 0 {
			return errVideoSuccessChanged
		}
		shared := sharedVideoStatsResult{At: result.at, Expires: result.expires, Reason: result.reason, Status: result.status, Models: result.models}
		if err := s.settingService.storeVideoSuccessResult(ctx, state.revision, videoSuccessSiteField(i), shared); err != nil {
			return errVideoSuccessRead
		}
	}
	next := *state
	next.sites = maps.Clone(state.sites)
	if next.sites == nil {
		next.sites = make(map[string]videoStatsResult)
	}
	next.sites[site.Host] = result
	if !v.current.CompareAndSwap(state, &next) {
		return errVideoSuccessChanged
	}
	return nil
}

func (s *OpenAIGatewayService) fetchBuiltinVideoStats(ctx context.Context, site videoStatsSite, period time.Duration) (result videoStatsResult) {
	defer func() {
		result.at = time.Now()
		result.expires = result.at.Add(period + 10*time.Second)
	}()
	var secret string
	if site.Ciphertext != "" {
		settings := s.settingService
		if !settings.canStoreVideoStatsSecret() {
			return videoStatsResult{reason: "secret"}
		}
		var err error
		secret, err = settings.videoSuccess.encryptor.Decrypt(site.Ciphertext)
		if err != nil || !validVideoStatsSecret(secret) {
			return videoStatsResult{reason: "secret"}
		}
	}
	raw, reason, status := s.readVideoStats(ctx, "https://"+site.Host+videostats.SummaryPath, secret)
	if reason != "" {
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			reason = "denied"
		}
		return videoStatsResult{reason: reason, status: status}
	}
	models, err := videostats.ParseSummary(raw, site.Metric == "output")
	switch {
	case errors.Is(err, videostats.ErrNoResults):
		return videoStatsResult{reason: "empty"}
	case err != nil:
		return videoStatsResult{reason: "format"}
	default:
		return videoStatsResult{models: models}
	}
}
