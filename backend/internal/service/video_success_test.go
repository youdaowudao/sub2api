//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestVideoSuccessPrecedenceAndFreshness(t *testing.T) {
	now := time.Now().UTC()
	percent := 92.5
	model := VideoSuccessRecord{Scope: "model", Kind: "accepted", RealOnly: true, Start: now.Add(-7 * 24 * time.Hour), End: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour), Percent: &percent}
	res := model
	res.Scope = "720p"
	exact := res
	exact.Scope = "720p/5-10/false"
	exact.Kind = "output"
	get := func(records ...VideoSuccessRecord) *VideoSuccessDisplay {
		rows := []VideoModelCombination{{Resolution: "720p", Seconds: VideoModelSeconds{Min: 5, Max: 10}}}
		applyVideoSuccess(rows, records, now, "feed")
		return rows[0].UpstreamSuccess
	}
	require.Equal(t, "model", get(model).Scope)
	require.Equal(t, "accepted", get(model).Kind)
	require.Nil(t, get(model).Requests)
	require.Equal(t, "resolution", get(res, model).Scope)
	require.Equal(t, "spec", get(model, exact, res).Scope)
	require.Equal(t, "output", get(exact).Kind)
	for _, change := range []func(*VideoSuccessRecord){
		func(r *VideoSuccessRecord) { r.ExpiresAt = now },
		func(r *VideoSuccessRecord) { r.Requests = new(int) },
		func(r *VideoSuccessRecord) { r.UpdatedAt = now.Add(time.Second) },
		func(r *VideoSuccessRecord) { r.Kind = "unknown" },
	} {
		bad := exact
		change(&bad)
		require.Nil(t, get(exact, bad, model))
	}
	model.Start = now.Add(-time.Hour)
	require.Nil(t, get(model))
}

func TestVideoSuccessSourceScheduling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		settings := NewSettingService(newMockSettingRepo(), nil)
		config := VideoSuccessSource{URL: "https://public.example.test/rates"}
		manual := &VideoSuccessManual{Supply: "a", Manual: []VideoSuccessRecord{{Scope: "model"}}}
		records := func() []VideoSuccessRecord {
			feed, fallback := settings.videoSuccessSnapshot().records("a", manual)
			require.Equal(t, manual.Manual, fallback)
			return feed
		}
		calls := 0
		body := `{"a":[{"scope":"720p"}]}`
		gateway := &OpenAIGatewayService{settingService: settings, httpUpstream: videoPricingFixtureTransport{do: func(r *http.Request, proxy string, id int64, limit int) (*http.Response, error) {
			calls++
			if r.Method != "GET" || r.Header.Get("Authorization") != "" || proxy != "" || id != 0 || limit != 0 || !HTTPUpstreamPublicHostsOnly(r.Context()) || !HTTPUpstreamRedirectsDisabled(r.Context()) {
				t.Error("unexpected feed request")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		}}}
		go gateway.runVideoSuccessUpdates(ctx)
		require.Empty(t, records())
		for _, address := range []string{"http://public.example.test", "https://name@public.example.test", "https://public.example.test/?q=a"} {
			require.Error(t, settings.SaveVideoSuccessSource(ctx, VideoSuccessSource{URL: address}))
		}
		require.NoError(t, settings.SaveVideoSuccessSource(ctx, config))
		time.Sleep(4 * time.Hour)
		synctest.Wait()
		require.Zero(t, calls)
		require.Empty(t, records())
		require.NoError(t, gateway.refreshVideoSuccess(ctx, false))
		require.Equal(t, 1, calls)
		require.Equal(t, "720p", records()[0].Scope)
		config.Enabled = true
		require.NoError(t, settings.SaveVideoSuccessSource(ctx, config))
		body = "not json"
		time.Sleep(3*time.Hour - time.Second)
		synctest.Wait()
		require.Equal(t, 1, calls)
		time.Sleep(time.Second)
		synctest.Wait()
		require.Equal(t, 2, calls)
		require.Empty(t, records(), "failed refresh discards stale feed")
		require.NoError(t, settings.SaveVideoSuccessSource(ctx, VideoSuccessSource{}))
		time.Sleep(4 * time.Hour)
		synctest.Wait()
		require.Equal(t, 2, calls)
		require.Empty(t, records())
	})
}

func TestVideoSuccessIgnoresLateResponseAfterSourceChange(t *testing.T) {
	ctx := context.Background()
	settings := NewSettingService(newMockSettingRepo(), nil)
	require.NoError(t, settings.SaveVideoSuccessSource(ctx, VideoSuccessSource{URL: "https://public.example.test/first"}))
	gateway := &OpenAIGatewayService{settingService: settings, httpUpstream: videoPricingFixtureTransport{do: func(*http.Request, string, int64, int) (*http.Response, error) {
		require.NoError(t, settings.SaveVideoSuccessSource(ctx, VideoSuccessSource{URL: "https://public.example.test/second"}))
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"a":[{"scope":"model"}]}`))}, nil
	}}}
	require.Error(t, gateway.refreshVideoSuccess(ctx, false))
	require.Nil(t, settings.videoSuccessSnapshot().feed)
}

func TestVideoSuccessManualPatch(t *testing.T) {
	row := ScopedGroupPriceRow{}
	row.Set("platform", PlatformOpenAI)
	row.Set("subscription_type", "standard")
	row.Set("updated_at", "2026-12-02T01:00:00Z")
	row["model_pricing"] = json.RawMessage(`[{"models":["a"],"billing_mode":"video","per_request_price":1}]`)
	row["video_presentation"] = json.RawMessage(`{"a":{"rank":1,"note":"keep"}}`)
	now := time.Now().UTC().Truncate(time.Second)
	percent := 50.0
	sample := VideoSuccessRecord{Scope: "720p", Kind: "output", Start: now.Add(-time.Hour), End: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour), Percent: &percent}
	config := VideoSuccessManual{Supply: strings.Repeat("a", 64), Manual: []VideoSuccessRecord{sample}}
	patch := ScopedGroupPriceRow{"expected_updated_at": row["updated_at"]}
	patch.Set("video_presentation_patch", map[string]any{"success": map[string]any{"a": config}})
	changes, err := ApplyScopedGroupPricePatch(row, patch, nil, 8)
	require.NoError(t, err)
	entries := DecodeVideoPresentation(changes["video_presentation"])
	require.Equal(t, &config, VideoPresentationForAuth(entries)["a"].Success)
	require.Nil(t, projectVideoPresentation(entries, false)["a"].Success)
	explicitFalse := string(patch["video_presentation_patch"])
	require.Contains(t, explicitFalse, `,"real_only":false`)
	patch["video_presentation_patch"] = json.RawMessage(strings.Replace(explicitFalse, `,"real_only":false`, "", 1))
	require.NotContains(t, string(patch["video_presentation_patch"]), "real_only")
	withoutDeclaration, err := ApplyScopedGroupPricePatch(row, patch, nil, 8)
	require.NoError(t, err)
	require.JSONEq(t, string(changes["video_presentation"]), string(withoutDeclaration["video_presentation"]))
	row["video_presentation"] = changes["video_presentation"]
	patch["video_presentation_patch"] = json.RawMessage(`{"success":{"a":null}}`)
	changes, err = ApplyScopedGroupPricePatch(row, patch, nil, 8)
	require.NoError(t, err)
	require.JSONEq(t, `{"a":{"rank":1,"note":"keep"}}`, string(changes["video_presentation"]))
}

func TestVideoSuccessSupplyTracksSegmentOwnership(t *testing.T) {
	a := videoCatalogTestAccount(8, []string{"a"}, map[string]any{})
	other := videoCatalogTestAccount(8, []string{"a"}, map[string]any{})
	other.ID = 2
	metadata := videoCatalogTestAccount(8, []string{"a"}, map[string]any{})
	a.Credentials[credKeyHeaderOverrideEnabled] = true
	a.Credentials[credKeyHeaderOverrides] = map[string]any{"x-route": "first"}
	metadata.Credentials[VideoSuccessRouteKey] = VideoSuccessRoute(&a)
	supply := func(first, second Account, reverse bool) string {
		var s videoSuccessSupply
		s.snapshot = reverse
		add := func(account Account, res string) {
			s.add(&account, "base", OpenAIVideoRelaySettings{}, []videoCatalogSegment{{row: VideoModelCombination{Resolution: res}, bounds: videoRelaySecondsRange{5, 10}}})
		}
		if reverse {
			second.Credentials[VideoSuccessRouteKey] = VideoSuccessRoute(&second)
			add(second, "1080p")
			add(first, "720p")
		} else {
			add(first, "720p")
			add(second, "1080p")
		}
		return s.id(8, "a")
	}
	original := supply(a, other, false)
	require.NotEmpty(t, original)
	require.Equal(t, original, supply(metadata, other, true))
	require.NotEqual(t, original, supply(other, a, false))
	a.Credentials[credKeyHeaderOverrides] = map[string]any{"x-route": "second"}
	require.NotEqual(t, original, supply(a, other, false))

	delete(metadata.Credentials, VideoSuccessRouteKey)
	require.Empty(t, supply(metadata, other, true))
}

func TestVideoSuccessPerCombinationFallback(t *testing.T) {
	now := time.Now()
	zero := 0.
	manual := VideoSuccessRecord{Scope: "model", Kind: "output", RealOnly: true, Start: now.Add(-7 * 24 * time.Hour), End: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour), Percent: &zero}
	active := manual
	active.Scope = "720p"
	expired := active
	expired.Scope = "1080p"
	expired.ExpiresAt = now
	saved := &VideoSuccessManual{Supply: "a", Manual: []VideoSuccessRecord{manual}}
	snapshot := videoSuccessSnapshot{config: videoSuccessStored{URL: "https://public.example.test/feed"}, feed: map[string][]VideoSuccessRecord{"a": {active, expired}}}
	rows := []VideoModelCombination{{Resolution: "720p"}, {Resolution: "1080p"}, {Resolution: "480p"}}
	feed, fallback := snapshot.records("a", saved)
	applyVideoSuccess(rows, feed, now, "feed")
	applyVideoSuccess(rows, fallback, now, "manual")
	require.Equal(t, "feed", rows[0].UpstreamSuccess.Source)
	for _, r := range rows[1:] {
		require.Equal(t, "manual", r.UpstreamSuccess.Source)
		require.Zero(t, r.UpstreamSuccess.Percent)
	}
	_, other := snapshot.records("b", saved)
	require.Empty(t, other)
	snapshot.unavailable = true
	feed, fallback = snapshot.records("a", saved)
	require.Empty(t, feed)
	require.Empty(t, fallback)
}
