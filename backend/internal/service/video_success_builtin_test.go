//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service/videostats"
	"github.com/stretchr/testify/require"
)

type videoStatsFixtureCipher struct{ decryptErr error }

func (videoStatsFixtureCipher) Encrypt(string) (string, error) { return "fixture-ciphertext", nil }
func (c *videoStatsFixtureCipher) Decrypt(string) (string, error) {
	return "synthetic-read-key", c.decryptErr
}

func TestBuiltinVideoStatsSaveAndRefresh(t *testing.T) {
	ctx := context.Background()
	repo := newMockSettingRepo()
	cfg := &config.Config{}
	settings := NewSettingService(repo, cfg)
	cipher := &videoStatsFixtureCipher{}
	settings.videoSuccess.encryptor = cipher
	input := VideoSuccessSource{Enabled: true, Sites: []VideoStatsSiteInput{
		{Host: " COUNT.example.test ", Metric: "output"},
		{Host: "private.example.test", Metric: "success", Secret: "synthetic-read-key"},
	}}
	require.Error(t, settings.SaveVideoSuccessSource(ctx, input))
	cfg.Totp.EncryptionKeyConfigured = true
	require.NoError(t, settings.SaveVideoSuccessSource(ctx, input))
	raw, err := repo.GetValue(ctx, videoSuccessSettingKey)
	require.NoError(t, err)
	require.NotContains(t, raw, "synthetic-read-key")
	require.Contains(t, raw, "fixture-ciphertext")
	view, err := settings.GetVideoSuccessSource()
	require.NoError(t, err)
	require.True(t, view.Sites[1].SecretConfigured)
	reply, err := json.Marshal(view)
	require.NoError(t, err)
	require.NotContains(t, string(reply), "fixture-ciphertext")
	require.NotContains(t, string(reply), "synthetic-read-key")
	request, err := json.Marshal(input)
	require.NoError(t, err)
	require.NotContains(t, RedactAuditBody(request, "application/json"), "synthetic-read-key")

	var hosts []string
	deny := false
	privateIsPublic := false
	gateway := &OpenAIGatewayService{settingService: settings, httpUpstream: videoPricingFixtureTransport{
		do: func(r *http.Request, proxy string, id int64, limit int) (*http.Response, error) {
			host := r.URL.Hostname()
			hosts = append(hosts, host)
			require.Equal(t, http.MethodGet, r.Method)
			require.Equal(t, "/api/perf-metrics/summary", r.URL.Path)
			require.Equal(t, "168", r.URL.Query().Get("hours"))
			require.True(t, HTTPUpstreamPublicHostsOnly(r.Context()))
			require.True(t, HTTPUpstreamRedirectsDisabled(r.Context()))
			if host == "private.example.test" {
				expected := "Bearer synthetic-read-key"
				if privateIsPublic {
					expected = ""
				}
				require.Equal(t, expected, r.Header.Get("Authorization"))
				if deny {
					return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader("private failure"))}, nil
				}
			} else {
				require.Empty(t, r.Header.Get("Authorization"))
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(
				`{"success":true,"data":{"models":[{"model_name":"video","request_count":10,"success_count":8,"success_rate":90}]}}`,
			))}, nil
		},
	}}
	require.Error(t, gateway.refreshVideoSuccess(ctx, false))
	require.Empty(t, hosts)
	config := settings.videoSuccessSnapshot().config
	windowEnd := nextVideoStatsWindow(time.Now())
	gateway.refreshBuiltinVideoStats(ctx, config, 0, windowEnd)
	gateway.refreshBuiltinVideoStats(ctx, config, 1, windowEnd)
	require.Equal(t, []string{"count.example.test", "private.example.test"}, hosts)
	require.Equal(t, 8, *settings.videoSuccessSnapshot().sites["count.example.test"].models["video"].Successes)
	require.Equal(t, 90.0, *settings.videoSuccessSnapshot().sites["private.example.test"].models["video"].Percent)
	deny = true
	gateway.refreshBuiltinVideoStats(ctx, config, 1, windowEnd)
	view, err = settings.GetVideoSuccessSource()
	require.NoError(t, err)
	require.Equal(t, "failed", view.Sites[1].LastResult)
	require.Equal(t, 401, view.Sites[1].HTTPStatus)
	require.Equal(t, "success", view.Sites[0].LastResult)
	require.Empty(t, settings.videoSuccessSnapshot().sites["private.example.test"].models)
	cipher.decryptErr = errors.New("cannot decrypt")
	gateway.refreshBuiltinVideoStats(ctx, config, 1, windowEnd)
	require.Len(t, hosts, 3)
	require.Equal(t, "secret", settings.videoSuccessSnapshot().sites["private.example.test"].reason)
	cipher.decryptErr = nil
	input.Sites[1].Secret = ""
	input.Sites[0], input.Sites[1] = input.Sites[1], input.Sites[0]
	require.NoError(t, settings.SaveVideoSuccessSource(ctx, input))
	view, err = settings.GetVideoSuccessSource()
	require.NoError(t, err)
	require.True(t, view.Sites[0].SecretConfigured)
	require.False(t, view.Sites[1].SecretConfigured)
	input.Sites[0].Host = "replacement.example.test"
	require.NoError(t, settings.SaveVideoSuccessSource(ctx, input))
	view, err = settings.GetVideoSuccessSource()
	require.NoError(t, err)
	require.False(t, view.Sites[0].SecretConfigured)
	require.Nil(t, view.Sites[0].LastAt)

	input.Sites[0] = VideoStatsSiteInput{Host: "private.example.test", Metric: "success", Secret: "synthetic-read-key"}
	require.NoError(t, settings.SaveVideoSuccessSource(ctx, input))
	input.Sites[0].Secret = ""
	input.Sites[0].ClearSecret = true
	require.NoError(t, settings.SaveVideoSuccessSource(ctx, input))
	deny, privateIsPublic = false, true
	gateway.refreshBuiltinVideoStats(ctx, settings.videoSuccessSnapshot().config, 0, windowEnd)
	require.Len(t, hosts, 4)
	view, err = settings.GetVideoSuccessSource()
	require.NoError(t, err)
	require.False(t, view.Sites[0].SecretConfigured)
	require.Equal(t, "success", view.Sites[0].LastResult)
}

func TestBuiltinVideoStatsScheduleSurvivesManualRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		settings := NewSettingService(newMockSettingRepo(), nil)
		require.NoError(t, settings.SaveVideoSuccessSource(ctx, VideoSuccessSource{Enabled: true, Sites: []VideoStatsSiteInput{
			{Host: "manual.example.test", Metric: "success"}, {Host: "scheduled.example.test", Metric: "success"},
		}}))
		calls := make(chan string, 2)
		resume := make(chan struct{})
		gateway := &OpenAIGatewayService{settingService: settings, httpUpstream: videoPricingFixtureTransport{
			do: func(r *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
				host := r.URL.Hostname()
				calls <- host
				if host == "manual.example.test" {
					<-resume
				}
				const body = `{"success":true,"data":{"models":[{"model_name":"video","success_rate":90}]}}`
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			},
		}}
		manual := make(chan error, 1)
		go func() { manual <- gateway.refreshVideoSuccessSite(ctx, "manual.example.test") }()
		first := <-calls
		config := settings.videoSuccessSnapshot().config
		go gateway.refreshBuiltinVideoStats(ctx, config, 1, nextVideoStatsWindow(time.Now()))
		close(resume)
		require.NoError(t, <-manual)
		synctest.Wait()
		require.Equal(t, "manual.example.test", first)
		require.Len(t, calls, 1)
		require.Equal(t, "scheduled.example.test", <-calls)
	})
}

func TestBuiltinVideoStatsMatchCountsModelsOnce(t *testing.T) {
	now := time.Now()
	pct := 90.0
	sites := map[string]videoStatsResult{"one.example.test": {
		at: now, expires: now.Add(time.Hour), models: map[string]videostats.Result{"sample": {Percent: &pct}},
	}}
	matches := map[string]VideoStatsMatch{"one.example.test": {CollectedAt: now}}
	spec := VideoModelCombination{Resolution: "720p", Seconds: VideoModelSeconds{Min: 5, Max: 5}}
	seg := videoStatsSegment{host: "one.example.test", model: "sample", resolution: "720p", bounds: videoRelaySecondsRange{min: 5, max: 5}}
	rows := []VideoModelCombination{spec, spec}
	applyBuiltinVideoStats(rows, []videoStatsSegment{seg}, sites, now, matches)
	require.NotNil(t, rows[0].UpstreamSuccess)
	seg.model = "without-sample"
	rows = []VideoModelCombination{spec}
	applyBuiltinVideoStats(rows, []videoStatsSegment{seg}, sites, now, matches)
	require.Nil(t, rows[0].UpstreamSuccess)
	seg.host = "two.example.test"
	applyBuiltinVideoStats(rows, []videoStatsSegment{seg}, sites, now, matches)
	require.Equal(t, VideoStatsMatch{Total: 2, Matched: 1, CollectedAt: now}, matches["one.example.test"])
	require.Len(t, matches, 1)
}

func TestBuiltinVideoStatsScheduling(t *testing.T) {
	c := videoSuccessStored{Enabled: true, Sites: []videoStatsSite{{Host: "a.example.test"}, {Host: "b.example.test"}}}
	day := time.Date(2026, 12, 15, 0, 0, 0, 0, videoStatsZone)
	for _, tc := range []struct{ config, count int }{{1, 1}, {0, 2}, {2, 2}, {3, 3}} {
		c.DailyRuns = tc.config
		now := day.Add(-time.Second)
		var calls [2]int
		for {
			at, index := nextVideoStatsTime(now, day, c)
			if !at.Before(day.Add(24 * time.Hour)) {
				break
			}
			require.Equal(t, day.Add(time.Duration(calls[index]*24/tc.count+2*index)*time.Hour), at)
			calls[index]++
			now = at
		}
		require.Equal(t, [2]int{tc.count, tc.count}, calls)
	}

	// Site B already ran at midnight, 08:00 and 16:00 with no other sites.
	// Adding site A shifts B to 18:00, but restarting skips that window.
	afterRestart := day.Add(17 * time.Hour)
	c.DailyRuns = 3
	at, _ := nextVideoStatsTime(afterRestart, nextVideoStatsWindow(afterRestart), c)
	require.Equal(t, day.Add(24*time.Hour), at)
}

func TestVideoStatsCombinationSourceByDuration(t *testing.T) {
	row := VideoModelCombination{Resolution: "720p", Seconds: VideoModelSeconds{Values: []int{10}}}
	segments := []videoStatsSegment{
		{resolution: "720p", host: "a.example.test", model: "video-10", bounds: videoRelaySecondsRange{10, 10}},
		{resolution: "720p", host: "a.example.test", model: "video-60", bounds: videoRelaySecondsRange{60, 60}},
	}
	host, model := videoStatsCombinationSource(row, segments)
	require.Equal(t, "a.example.test", host)
	require.Equal(t, "video-10", model)
	row.Seconds.Values = []int{60}
	_, model = videoStatsCombinationSource(row, segments)
	require.Equal(t, "video-60", model)
	row.Seconds.Values = []int{10, 60}
	host, model = videoStatsCombinationSource(row, segments)
	require.Empty(t, host)
	require.Empty(t, model)
}
