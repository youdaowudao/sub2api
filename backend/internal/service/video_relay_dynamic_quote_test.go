//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func dynamicRule(res, unit string, base, ref float64) VideoRelayPriceRule {
	r := relayRule(res, unit, 1, 30, base)
	r.HasReferenceVideo = true
	r.ReferenceBillingMode = VideoRelayReferenceSecondsMode
	r.ReferencePrice = &ref
	return r
}
func TestVideoRelayDynamicQuoteBounds(t *testing.T) {
	sale, cost := dynamicRule("720p", VideoRelayPricePerSecond, .53, .30), dynamicRule("720p", VideoRelayPricePerSecond, .17, .17)
	total, per := 30., 10.
	yes := true
	for _, tc := range []struct {
		n         int
		limits    *videoRelayReferenceUpstreamLimits
		cap, hold string
	}{
		{1, &videoRelayReferenceUpstreamLimits{VideoTotalMaxSeconds: &total, VideoMaxSeconds: &per}, "10", "6.18000000"},
		{2, &videoRelayReferenceUpstreamLimits{VideoTotalMaxSeconds: &total, VideoMaxSeconds: &per}, "20", "9.18000000"},
		{9, &videoRelayReferenceUpstreamLimits{VideoTotalMaxSeconds: &total, VideoMaxSeconds: &per}, "30", "12.18000000"},
		{3, &videoRelayReferenceUpstreamLimits{VideoTotalLEOutput: &yes, VideoTotalMaxSeconds: &total}, "6", "4.98000000"},
	} {
		q, err := quoteVideoRelayDynamic(&sale, &cost, tc.limits, 6, tc.n, 1)
		require.NoError(t, err)
		require.Equal(t, tc.cap, q.Snapshot.ReferenceCap)
		require.Equal(t, tc.hold, q.Reservation.RequiredAmount)
		b, _ := decimal.NewFromString(*q.Reservation.BaseAmount)
		r, _ := decimal.NewFromString(*q.Reservation.ReferenceMaxAmount)
		require.Equal(t, tc.hold, b.Add(r).StringFixed(8))
		zero, err := quoteVideoRelayDynamic(&sale, &cost, tc.limits, 6, tc.n, 0)
		require.NoError(t, err)
		require.Zero(t, zero.Cost.ActualCost)
		require.Equal(t, q.Cost.TotalCost, zero.Cost.TotalCost)
		require.Equal(t, q.UpstreamCost, zero.UpstreamCost)
	}
	q, err := quoteVideoRelayDynamic(&sale, &cost, &videoRelayReferenceUpstreamLimits{VideoTotalLEOutput: &yes}, 6, 1, 1.5)
	require.NoError(t, err)
	require.Equal(t, "7.47000000", q.Reservation.RequiredAmount)
	require.Equal(t, 2.04, q.UpstreamCost)
	raw, err := videoRelayDynamicSnapshotJSON(q)
	require.NoError(t, err)
	task := &VideoRelayTask{BillingSnapshotRaw: raw, Seconds: 6, TotalCost: q.Cost.TotalCost, HoldAmount: q.Cost.ActualCost, UpstreamCost: &q.UpstreamCost}
	snap, err := task.DynamicBillingSnapshot()
	require.NoError(t, err)
	require.Equal(t, q.Snapshot, *snap)
	for _, raw := range []string{"null", "{}", "{\"version\":2}"} {
		task.BillingSnapshotRaw = []byte(raw)
		require.True(t, task.HasDynamicBilling())
		_, err := task.DynamicBillingSnapshot()
		require.Error(t, err)
	}
	_, err = quoteVideoRelayDynamic(&sale, &cost, nil, 6, 1, 1)
	require.Error(t, err)
	require.True(t, videoRelayCapWithinSnapshot("5.5", "6"))
	require.False(t, videoRelayCapWithinSnapshot("6.01", "6"))
	cost.ReferencePrice = nil
	_, err = quoteVideoRelayDynamic(&sale, &cost, &videoRelayReferenceUpstreamLimits{VideoTotalLEOutput: &yes}, 6, 1, 1)
	require.Error(t, err)
}

func TestVideoRelayDynamicPriceRuleValidationAndGate(t *testing.T) {
	r := dynamicRule("720p", VideoRelayPricePerItem, 5, 0)
	valid, err := NormalizeVideoRelayPriceRules([]VideoRelayPriceRule{r}, false)
	require.NoError(t, err)
	require.NotNil(t, valid[0].ReferencePrice)
	_, err = normalizeVideoRelayPriceRulesForSave([]VideoRelayPriceRule{r}, false)
	require.NoError(t, err)
	_, err = normalizeVideoRelayPriceRulesForSave([]VideoRelayPriceRule{r}, true)
	require.NoError(t, err)
	_, _, err = r.Amount(5, 1)
	require.Error(t, err)
	cost, err := EstimateVideoRelayCost(valid, "720p", 5, true)
	require.NoError(t, err)
	require.Nil(t, cost)
	card := ChannelModelPricing{VideoRules: valid}
	clone := card.Clone()
	*clone.VideoRules[0].ReferencePrice = 2
	require.Zero(t, *card.VideoRules[0].ReferencePrice)
	r.ReferenceBillingMode = ""
	_, err = NormalizeVideoRelayPriceRules([]VideoRelayPriceRule{r}, false)
	require.Error(t, err)
	r = dynamicRule("720p", VideoRelayPricePerItem, 5, 0)
	r.HasReferenceVideo = false
	_, err = NormalizeVideoRelayPriceRules([]VideoRelayPriceRule{r}, false)
	require.Error(t, err)
	r = dynamicRule("720p", VideoRelayPricePerItem, 5, math.Inf(1))
	_, err = NormalizeVideoRelayPriceRules([]VideoRelayPriceRule{r}, true)
	require.Error(t, err)
	require.True(t, VideoRelayDynamicSendAvailable())
	for _, v := range []string{"10000000", "9999999.999999999", "-0.0001"} {
		d, _ := decimal.NewFromString(v)
		_, err = videoRelayDynamicAmount(d)
		require.Error(t, err)
	}
	d, _ := decimal.NewFromString("9999999.12345678")
	f, err := videoRelayDynamicAmount(d)
	require.NoError(t, err)
	require.True(t, d.Equal(decimal.NewFromFloat(f)))
}

func TestVideoRelayDynamicCostProjectionMatchesEffectiveRules(t *testing.T) {
	cost := dynamicRule("", VideoRelayPricePerSecond, .17, .17)
	fixed := relayRule("1080p", VideoRelayPricePerItem, 1, 30, 1)
	fixed.HasReferenceVideo = true
	sale := dynamicRule("", VideoRelayPricePerSecond, .53, .3)
	a := fullRelayAccount(1)
	root := a.Credentials[OpenAIVideoRelayCredentialsKey].(map[string]any)
	root["cost_rules"] = []VideoRelayPriceRule{cost, fixed}
	root["reference_upstream_limits"] = map[string]any{"video_total_le_output": true}
	root["model_overrides"] = map[string]any{
		"inherited": map[string]any{"default_seconds": 5},
		"empty":     map[string]any{"cost_rules": []VideoRelayPriceRule{}},
		"fixed":     map[string]any{"cost_rules": []VideoRelayPriceRule{fixed}},
		"nonref":    map[string]any{"cost_rules": []VideoRelayPriceRule{relayRule("", VideoRelayPricePerSecond, 1, 30, 1)}},
		"dynamic":   map[string]any{"cost_rules": []VideoRelayPriceRule{dynamicRule("", VideoRelayPricePerSecond, .17, .21)}},
	}
	projected := VideoRelaySchedulerProjection(root)
	raw, err := json.Marshal(projected)
	require.NoError(t, err)
	var cache map[string]any
	require.NoError(t, json.Unmarshal(raw, &cache))
	again, err := json.Marshal(VideoRelaySchedulerProjection(cache))
	require.NoError(t, err)
	require.JSONEq(t, string(raw), string(again))
	b := Account{Credentials: map[string]any{OpenAIVideoRelayCredentialsKey: cache}}
	for _, model := range []string{"", "inherited", "empty", "fixed", "nonref", "dynamic"} {
		for _, res := range []string{"720p", "1080p"} {
			original, e := a.quoteDynamicVideo(&sale, model, res, 6, 2, 1.25, true)
			trimmed, e2 := b.quoteDynamicVideo(&sale, model, res, 6, 2, 1.25, false)
			require.Equal(t, e == nil, e2 == nil, model+"/"+res)
			if e == nil {
				require.Equal(t, original, trimmed)
			}
		}
	}
	require.NotContains(t, string(raw), "\"cost_rules\"")
	require.NotContains(t, string(raw), "api_key")
	delete(cache, dynamicCostVersionKey)
	_, err = b.quoteDynamicVideo(&sale, "inherited", "720p", 6, 1, 1, false)
	require.Error(t, err)
	// A legal draft is now saved; readiness still requires a verified profile.
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials))
}

func TestVideoRelayDynamicUnverifiedSubmitAndFixedSharedCost(t *testing.T) {
	for _, advanced := range []string{"false", "true"} {
		t.Run(advanced, func(t *testing.T) {
			resetOpenAIAdvancedSchedulerSettingCacheForTest()
			defer resetOpenAIAdvancedSchedulerSettingCacheForTest()
			a := fixtureVideoRelayReferenceAccount(1, map[string]any{
				"reference_limits":          map[string]any{"max_videos": 1, "max_total": 1, "reference_resolutions": []string{"720p"}},
				"reference_upstream_limits": map[string]any{"video_total_le_output": true},
				"cost_rules":                []VideoRelayPriceRule{dynamicRule("", VideoRelayPricePerSecond, .17, .17)},
			})
			sale := dynamicRule("", VideoRelayPricePerSecond, .53, .3)
			group := &Group{ID: 10, Platform: PlatformOpenAI, RateMultiplier: 1, ModelPricing: []ChannelModelPricing{{Models: []string{"public"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{sale}}}}
			cfg := &config.Config{}
			cfg.Gateway.Scheduling.LoadBatchEnabled = true
			cfg.Gateway.OpenAIWS.LBTopK = 1
			rates := &openAIUserGroupRateRepoStub{}
			billing := &BillingService{}
			gateway := &OpenAIGatewayService{cfg: cfg, accountRepo: schedulerTestOpenAIAccountRepo{accounts: []Account{a}}, rateLimitService: newOpenAIAdvancedSchedulerRateLimitService(advanced), billingService: billing, resolver: NewModelPricingResolver(nil, billing), userGroupRateResolver: newUserGroupRateResolver(rates, nil, time.Minute, nil, "fixture")}
			store := &videoRelayAdmissionFixture{}
			svc := NewVideoRelayService(store, gateway, nil)
			key := &APIKey{ID: 1, UserID: 1, GroupID: &group.ID, Group: group}
			submit := func() (*VideoRelayTask, *VideoRelayError) {
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
				return svc.Submit(c, key, VideoRelayRequest{Model: "public", Prompt: "fixture", Resolution: "720p", Seconds: 5, Videos: []string{"https://example.invalid/reference"}})
			}
			task, err := submit()
			require.Nil(t, task)
			require.NotNil(t, err)
			require.Contains(t, err.Message, "当前无可用")
			require.Empty(t, store.attempts)
			require.Zero(t, rates.calls)
			sale.ReferenceBillingMode = ""
			sale.ReferencePrice = nil
			group.ModelPricing[0].VideoRules = []VideoRelayPriceRule{sale}
			task, err = submit()
			require.Nil(t, err)
			require.NotNil(t, task)
			require.Len(t, store.attempts, 1)
			require.Nil(t, task.UpstreamCost)
			require.False(t, task.HasDynamicBilling())
		})
	}
}
func TestVideoRelayDynamicClosedCatalogAndProjectionEquivalence(t *testing.T) {
	sale, cost := dynamicRule("720p", VideoRelayPricePerItem, 2, .3), dynamicRule("720p", VideoRelayPricePerItem, 1, .17)
	root := map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 10, "default_seconds": 5,
		"reference_limits":          map[string]any{"max_videos": 2, "max_total": 2, "reference_resolutions": []string{"720p"}},
		"reference_upstream_limits": map[string]any{"video_total_le_output": true},
		"cost_rules":                []VideoRelayPriceRule{cost}}
	a := videoCatalogTestAccount(8, []string{"public"}, root)
	attachVideoRelayProfileFixture(t, &a, map[string][]string{"private-upstream": {"720p"}})
	card := &ChannelModelPricing{Models: []string{"public"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{sale}}
	calls := 0
	rate := func() float64 { calls++; return 1.5 }
	require.Empty(t, videoCatalogCombinationsWithDynamic(8, "public", card, []*Account{&a}, nil, rate, nil, false))
	require.Zero(t, calls)
	projected := a
	projected.Credentials = map[string]any{}
	for k, v := range a.Credentials {
		projected.Credentials[k] = v
	}
	delete(projected.Credentials, VideoRelayEvidenceProfileKey)
	projected.Credentials[VideoRelayEvidenceProjectionKey] = VideoRelayEvidenceProjection(&a)
	projected.Credentials[OpenAIVideoRelayCredentialsKey] = VideoRelaySchedulerProjection(root)
	full := videoCatalogCombinationsWithDynamic(8, "public", card, []*Account{&a}, nil, rate, nil, true)
	cached := videoCatalogCombinationsWithDynamic(8, "public", card, []*Account{&projected}, nil, rate, nil, true)
	require.Equal(t, full, cached)
	require.Equal(t, full, videoCatalogCombinations(8, "public", card, []*Account{&a}, nil, rate, nil))
	require.Len(t, full, 1)
	require.Equal(t, .45, *full[0].Price.ReferencePricePerSecond)
	require.Equal(t, 3., full[0].Price.Amount)
	wire, _ := json.Marshal(full)
	require.NotContains(t, string(wire), dynamicCostRulesKey)
	require.NotContains(t, string(wire), "reference_cost")
	require.Equal(t, videoSettingsSource(&a, nil).ExpectedRevision, videoSettingsSource(&projected, nil).ExpectedRevision)
	// Invalid unrelated or overlapping cost rows are rejected by both cold and hot.
	for _, invalid := range []VideoRelayPriceRule{cost, relayRule("", VideoRelayPricePerSecond, 1, 30, -1)} {
		root["cost_rules"] = []VideoRelayPriceRule{cost, invalid}
		projected.Credentials[OpenAIVideoRelayCredentialsKey] = VideoRelaySchedulerProjection(root)
		require.Empty(t, videoCatalogCombinationsWithDynamic(8, "public", card, []*Account{&a}, nil, rate, nil, true))
		require.Empty(t, videoCatalogCombinationsWithDynamic(8, "public", card, []*Account{&projected}, nil, rate, nil, true))
	}
	root["cost_rules"] = []VideoRelayPriceRule{cost}
	for _, bad := range []any{map[string]any{"private-upstream": false}, map[string]any{"private-upstream": nil}, false} {
		root["model_overrides"] = bad
		projected.Credentials[OpenAIVideoRelayCredentialsKey] = VideoRelaySchedulerProjection(root)
		require.Empty(t, videoCatalogCombinationsWithDynamic(8, "public", card, []*Account{&a}, nil, rate, nil, true))
		require.Empty(t, videoCatalogCombinationsWithDynamic(8, "public", card, []*Account{&projected}, nil, rate, nil, true))
	}
	delete(root, "model_overrides")

	expensive := dynamicRule("720p", VideoRelayPricePerItem, 1, 10000000)
	root["cost_rules"] = []VideoRelayPriceRule{expensive}
	projected.Credentials[OpenAIVideoRelayCredentialsKey] = VideoRelaySchedulerProjection(root)
	require.Empty(t, videoCatalogCombinationsWithDynamic(8, "public", card, []*Account{&a}, nil, rate, nil, true))
	require.Empty(t, videoCatalogCombinationsWithDynamic(8, "public", card, []*Account{&projected}, nil, rate, nil, true))
}
func TestVideoRelayDynamicConfigPreviewAndWarnings(t *testing.T) {
	r := dynamicRule("720p", VideoRelayPricePerItem, 1, 0)
	req := videoPricingFixture("base")
	req.ConversionFactor = "1"
	req.OpenAIVideos["cost_rules"] = []VideoRelayPriceRule{r}
	preview := videoPricingPreviewFixture(t, req, `{"standard":1}`, videoPricingRow("base", "per_request", 1, "2", ""))
	require.Len(t, preview.Rows, 1)
	require.Contains(t, preview.Rows[0].CostRules, r, "quote import must preserve explicit zero reference cost")
	require.False(t, scopedVideoRowSafe(map[string]any{"cost_rules": []map[string]any{{"resolution": "720p", "min_seconds": 1, "max_seconds": 30, "unit": "per_item", "price": 1, "has_reference_video": true, "reference_billing_mode": "reference_seconds", "reference_price": 1, "reference_dynamic_cost_rules": []any{}}}}, false, false))
	sale, cost := dynamicRule("", VideoRelayPricePerItem, 1, 0), dynamicRule("", VideoRelayPricePerItem, 2, .3)
	card := ChannelModelPricing{Platform: PlatformOpenAI, Models: []string{"public"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{sale}}
	// P4 permits a syntactically valid draft. The runtime proof gate below
	// remains independent; no account is activated by saving its price card.
	normalized, err := normalizeGroupModelPricing(PlatformOpenAI, []ChannelModelPricing{card})
	require.NoError(t, err)
	require.Len(t, normalized, 1)
	require.Len(t, normalized[0].VideoRules, 1)
	require.Equal(t, VideoRelayReferenceSecondsMode, normalized[0].VideoRules[0].ReferenceBillingMode)
	require.NotNil(t, normalized[0].VideoRules[0].ReferencePrice)
	require.Zero(t, *normalized[0].VideoRules[0].ReferencePrice)
	a := fixtureVideoRelayReferenceAccount(1, map[string]any{"reference_limits": map[string]any{"max_videos": 1, "max_total": 1, "reference_resolutions": []string{"720p"}}, "reference_upstream_limits": map[string]any{"video_total_le_output": true}, "cost_rules": []VideoRelayPriceRule{cost}})
	warnings := CompareVideoRelayPrices(VideoRelayQuoteFromAccount(&a), VideoRelayQuoteGroup{ID: 10, Platform: PlatformOpenAI, RateMultiplier: 1, ModelPricing: []ChannelModelPricing{card}})
	base, ref, closed := false, false, false
	for _, w := range warnings {
		if w.Reason == "below_threshold" {
			if w.Component == "reference_video" {
				ref = true
				require.Zero(t, *w.SellingAmount)
			} else {
				base = true
			}
		}
		if w.MissingReasons["reference_evidence_unverified"] > 0 {
			closed = true
		}
	}
	require.True(t, base && ref && closed)
	quoteGroup := VideoRelayQuoteGroup{ID: 10, Platform: PlatformOpenAI, RateMultiplier: 1, ModelPricing: []ChannelModelPricing{card}}
	hasContractWarning := func(q VideoRelayQuoteAccount) bool {
		for _, warning := range CompareVideoRelayPrices(q, quoteGroup) {
			if warning.MissingReasons["reference_evidence_unverified"] > 0 {
				return true
			}
		}
		return false
	}
	// A group comparison comes from the old authentication-free SQL
	// projection. It cannot claim either verified or unverified contract.
	safe := VideoRelayQuoteFromAccount(&a)
	wire, err := json.Marshal(safe)
	require.NoError(t, err)
	var projected VideoRelayQuoteAccount
	require.NoError(t, json.Unmarshal(wire, &projected))
	require.False(t, hasContractWarning(projected))
	a.Credentials[VideoRelayEvidenceProfileKey] = profileMap(fixtureVideoRelayEvidenceProfile(map[string][]string{"base-video": {"720p"}}))
	require.True(t, hasContractWarning(VideoRelayQuoteFromAccount(&a)))
	attachVideoRelayProfileFixture(t, &a, map[string][]string{"base-video": {"720p"}})
	require.False(t, hasContractWarning(VideoRelayQuoteFromAccount(&a)))
	a.Credentials["api_key"] = "synthetic-rotated"
	require.True(t, hasContractWarning(VideoRelayQuoteFromAccount(&a)))
}
func TestVideoRelayDynamicSnapshotLimitSources(t *testing.T) {
	sale, cost := dynamicRule("720p", VideoRelayPricePerItem, 2, .3), dynamicRule("720p", VideoRelayPricePerItem, 1, .17)
	yes := true
	q, e := quoteVideoRelayDynamic(&sale, &cost, &videoRelayReferenceUpstreamLimits{VideoTotalLEOutput: &yes}, 6, 1, 1)
	require.NoError(t, e)
	for _, mutate := range []func(*VideoRelayBillingSnapshot){
		func(s *VideoRelayBillingSnapshot) { s.LimitLEOutput = false },
		func(s *VideoRelayBillingSnapshot) { s.LimitTotal = videoTextPtr("NaN") },
		func(s *VideoRelayBillingSnapshot) { s.ReferenceCap = "7" },
		func(s *VideoRelayBillingSnapshot) { s.BaseSale = "10000000" },
		func(s *VideoRelayBillingSnapshot) { s.BaseSale = "3" },
	} {
		snap := q.Snapshot
		mutate(&snap)
		raw, _ := json.Marshal(snap)
		_, e := (&VideoRelayTask{BillingSnapshotRaw: raw, Seconds: 6, TotalCost: q.Cost.TotalCost, HoldAmount: q.Cost.ActualCost, UpstreamCost: &q.UpstreamCost}).DynamicBillingSnapshot()
		require.Error(t, e)
	}
}

func TestVideoRelayDynamicFreshRevocationUsesSelectedValidation(t *testing.T) {
	sale, cost := dynamicRule("", VideoRelayPricePerItem, 2, .3), dynamicRule("", VideoRelayPricePerItem, 1, .17)
	a := fixtureVideoRelayReferenceAccount(1, map[string]any{"reference_limits": map[string]any{"max_videos": 1, "max_total": 2, "allow_previous_video": true, "reference_resolutions": []string{"720p"}}, "reference_upstream_limits": map[string]any{"video_total_le_output": true}, "cost_rules": []VideoRelayPriceRule{cost}})
	attachVideoRelayProfileFixture(t, &a, map[string][]string{"base-video": {"720p"}})
	specs := &videoRelaySelectionSpecs{seconds: 5, resolution: "720p", pricing: &ChannelModelPricing{VideoRules: []VideoRelayPriceRule{sale}}, references: VideoRelayReferenceSummary{Videos: 1}, dynamicEnabled: true, groupID: 10}
	ctx := context.WithValue(context.Background(), videoRelayChannelModelKey{}, videoRelayChannelModel{requested: "public", mapping: ChannelMappingResult{MappedModel: "public"}, specs: specs})
	require.Empty(t, videoRelayCandidateRejection(ctx, &a))
	withContinuation := &videoRelaySelectionSpecs{seconds: 5, resolution: "720p", pricing: specs.pricing, references: VideoRelayReferenceSummary{Videos: 1, PreviousVideo: true}, dynamicEnabled: true, groupID: 10}
	continuationCtx := context.WithValue(context.Background(), videoRelayChannelModelKey{}, videoRelayChannelModel{requested: "public", mapping: ChannelMappingResult{MappedModel: "public"}, specs: withContinuation})
	require.Equal(t, "video_reference_mismatch", videoRelayCandidateRejection(continuationCtx, &a))
	require.False(t, withContinuation.dynamicEligible(&a, "base-video", "base-video", 5, "720p"))
	// Same selected ID, fresh account lacks the formerly qualified cost.
	a.Credentials[OpenAIVideoRelayCredentialsKey].(map[string]any)["cost_rules"] = []VideoRelayPriceRule{}
	videoRelayRecordDBFresh(ctx, &a)
	require.Empty(t, videoRelayCandidateRejection(ctx, &a), "do not run another selection round for a formerly qualified selected candidate")
	_, err := a.quoteDynamicVideo(&sale, "base-video", "720p", 5, 1, 1, true)
	require.Error(t, err)
	require.Equal(t, http.StatusServiceUnavailable, videoRelayDynamicConfigError().Status)
}

func TestVideoRelayDynamicProjectionCostBudget(t *testing.T) {
	// Real decoded JSON shape, 64 cost rows and selected overrides.
	rules := make([]VideoRelayPriceRule, 64)
	for i := range rules {
		rules[i] = relayRule("720p", VideoRelayPricePerItem, i+1, i+1, .17)
	}
	root := map[string]any{"resolutions": []string{"720p"}, "min_seconds": 1, "max_seconds": 64, "default_seconds": 5, "cost_rules": rules,
		"model_overrides": map[string]any{"a": map[string]any{"cost_rules": rules, "default_seconds": 6}, "b": map[string]any{"cost_rules": rules, "default_seconds": 7}}}
	wire, _ := json.Marshal(root)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(wire, &decoded))
	baseline := func() map[string]any {
		out := pickVideoRelaySettings(decoded, nil, videoRelayLocalSpecKeys)
		rows := map[string]any{}
		for name, v := range decoded["model_overrides"].(map[string]any) {
			row, _ := videoRelayObject(v)
			rows[name] = pickVideoRelaySettings(row, nil, videoRelayLocalSpecKeys)
		}
		out["model_overrides"] = rows
		return out
	}
	start := time.Now()
	for range 100 {
		baseline()
	}
	oldElapsed := time.Since(start)
	old, _ := json.Marshal(baseline())
	start = time.Now()
	for range 100 {
		VideoRelaySchedulerProjection(decoded)
	}
	fixedElapsed := time.Since(start)
	got, _ := json.Marshal(VideoRelaySchedulerProjection(decoded))
	require.JSONEq(t, string(old), string(got))
	for i := range rules {
		rules[i].HasReferenceVideo = true
		rules[i].ReferenceBillingMode = VideoRelayReferenceSecondsMode
		ref := .17
		rules[i].ReferencePrice = &ref
	}
	wire, _ = json.Marshal(root)
	require.NoError(t, json.Unmarshal(wire, &decoded))
	start = time.Now()
	for range 100 {
		VideoRelaySchedulerProjection(decoded)
	}
	dynamicElapsed := time.Since(start)
	dynamic, _ := json.Marshal(VideoRelaySchedulerProjection(decoded))
	require.Greater(t, len(dynamic), len(got))
	require.Less(t, len(dynamic), len(got)+45000)
	t.Logf("100 projection calls: baseline=%s fixed=%s dynamic=%s; bytes fixed=%d dynamic=%d (decoded 64 rows, 3 scopes)", oldElapsed, fixedElapsed, dynamicElapsed, len(got), len(dynamic))
}

func TestVideoRelayDynamicQueueRevalidatesWithoutRepricing(t *testing.T) {
	sale, cost := dynamicRule("720p", VideoRelayPricePerItem, 2, .3), dynamicRule("720p", VideoRelayPricePerItem, 1, .17)
	total := 6.
	q, err := quoteVideoRelayDynamic(&sale, &cost, &videoRelayReferenceUpstreamLimits{VideoTotalMaxSeconds: &total}, 6, 1, 1.5)
	require.NoError(t, err)
	raw, err := videoRelayDynamicSnapshotJSON(q)
	require.NoError(t, err)
	task := &VideoRelayTask{Model: "public", Resolution: "720p", Seconds: 6, TotalCost: q.Cost.TotalCost, HoldAmount: q.Cost.ActualCost, UpstreamCost: &q.UpstreamCost, BillingSnapshotRaw: raw}
	a := fixtureVideoRelayReferenceAccount(1, map[string]any{"cost_rules": []VideoRelayPriceRule{cost}, "reference_upstream_limits": map[string]any{"video_total_max_seconds": total}})
	g := &Group{ModelPricing: []ChannelModelPricing{{Models: []string{"public"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{sale}}}}
	refs := VideoRelayReferenceSummary{Videos: 1}
	root := a.Credentials[OpenAIVideoRelayCredentialsKey].(map[string]any)
	validate := func() error { return validateQueuedDynamicVideoBilling(task, refs, g, &a, "base-video") }
	require.NoError(t, validate())
	root["reference_upstream_limits"] = map[string]any{"video_total_max_seconds": 5}
	higher := 20000000.
	sale.ReferencePrice = &higher
	g.ModelPricing[0].VideoRules = []VideoRelayPriceRule{sale}
	require.NoError(t, validate(), "do not reprice an already frozen order even if new quote exceeds present limits")
	require.Equal(t, q.Cost.TotalCost, task.TotalCost)
	require.Equal(t, q.Cost.ActualCost, task.HoldAmount)
	require.Equal(t, raw, task.BillingSnapshotRaw)
	root["reference_upstream_limits"] = map[string]any{"video_total_max_seconds": 7}
	require.ErrorIs(t, validate(), ErrVideoRelayQueueBillingConfig)
	delete(root, "reference_upstream_limits")
	require.ErrorIs(t, validate(), ErrVideoRelayQueueBillingConfig)
	root["reference_upstream_limits"] = map[string]any{"video_total_max_seconds": 6}
	root["cost_rules"] = []VideoRelayPriceRule{}
	require.ErrorIs(t, validate(), ErrVideoRelayQueueBillingConfig)
	root["cost_rules"] = []VideoRelayPriceRule{cost}
	sale.ReferenceBillingMode = ""
	sale.ReferencePrice = nil
	g.ModelPricing[0].VideoRules = []VideoRelayPriceRule{sale}
	require.ErrorIs(t, validate(), ErrVideoRelayQueueBillingConfig)
	g.ModelPricing = nil
	require.ErrorIs(t, validate(), ErrVideoRelayQueueBillingConfig)
}

func TestVideoRelayDynamicCatalogKeepsFixedBoundaries(t *testing.T) {
	root := map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 10, "default_seconds": 5,
		"reference_limits":          map[string]any{"max_videos": 1, "max_total": 1, "reference_resolutions": []string{"720p"}},
		"reference_upstream_limits": map[string]any{"video_total_le_output": true}}
	a := videoCatalogTestAccount(8, []string{"public"}, root)
	attachVideoRelayProfileFixture(t, &a, map[string][]string{"private-upstream": {"720p"}})
	fixed := videoCatalogTestRule("720p", 5, 10, true, VideoRelayPricePerItem, 2)
	c1 := videoCatalogTestRule("720p", 5, 7, true, VideoRelayPricePerItem, 1)
	c2 := videoCatalogTestRule("720p", 8, 10, true, VideoRelayPricePerItem, 1.1)
	card := &ChannelModelPricing{Models: []string{"public"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{fixed}}
	root["cost_rules"] = []VideoRelayPriceRule{c1, c2}
	projected := a
	projected.Credentials = map[string]any{}
	for k, v := range a.Credentials {
		projected.Credentials[k] = v
	}
	delete(projected.Credentials, VideoRelayEvidenceProfileKey)
	projected.Credentials[VideoRelayEvidenceProjectionKey] = VideoRelayEvidenceProjection(&a)
	rate := func() float64 { return 1 }
	compare := func() []VideoModelCombination {
		projected.Credentials[OpenAIVideoRelayCredentialsKey] = VideoRelaySchedulerProjection(root)
		cold := videoCatalogCombinationsWithDynamic(8, "public", card, []*Account{&a}, nil, rate, nil, true)
		hot := videoCatalogCombinationsWithDynamic(8, "public", card, []*Account{&projected}, nil, rate, nil, true)
		require.Equal(t, cold, hot)
		return cold
	}
	require.Len(t, compare(), 1)
	fixed.MaxSeconds = 7
	dynamic := dynamicRule("720p", VideoRelayPricePerItem, 2, .3)
	dynamic.MinSeconds = 8
	cost := dynamicRule("720p", VideoRelayPricePerItem, 1, .17)
	cost.MinSeconds = 8
	c1.MaxSeconds = 5
	c2.MinSeconds = 6
	c2.MaxSeconds = 7
	root["cost_rules"] = []VideoRelayPriceRule{c1, c2, cost}
	card.VideoRules = []VideoRelayPriceRule{fixed, dynamic}
	rows := compare()
	require.Len(t, rows, 2)
	require.Equal(t, 5, rows[0].Seconds.Min)
	require.Equal(t, 7, rows[0].Seconds.Max)
	require.Equal(t, VideoRelayReferenceSecondsMode, rows[1].Price.ReferenceBillingMode)
}

func validateQueuedDynamicVideoBilling(claim *VideoRelayTask, refs VideoRelayReferenceSummary, g *Group, a *Account, base string) error {
	snap, err := claim.DynamicBillingSnapshot()
	if err != nil {
		return ErrVideoRelayQueueBillingConfig
	}
	return validateQueuedDynamicVideoSnapshot(claim, snap, refs, g, a, base)
}
