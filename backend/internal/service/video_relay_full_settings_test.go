//go:build unit

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"io"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func relayRule(resolution, unit string, minSec, maxSec int, amount float64) VideoRelayPriceRule {
	return VideoRelayPriceRule{Resolution: resolution, Unit: unit, MinSeconds: minSec, MaxSeconds: maxSec, Price: &amount}
}

func fullRelayAccount(id int64) Account {
	return Account{ID: id, Name: "fixture video", Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1,
		Credentials: map[string]any{
			"base_url": "https://fixture.test", "api_key": "synthetic-video-key", "openai_capabilities": []string{"videos"},
			"model_mapping": map[string]any{"channel-video": "base-video"},
			OpenAIVideoRelayCredentialsKey: map[string]any{
				"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 15, "default_seconds": 5,
				"cost_rules":       []VideoRelayPriceRule{relayRule("", VideoRelayPricePerSecond, 1, 15, 0.12)},
				"expected_minutes": 2, "longest_observed_minutes": 5, "timing_note": "fixture sample",
				"model_overrides": map[string]any{
					"base-video": map[string]any{"resolutions": []string{"4k", "2K"}, "allowed_seconds": []int{10, 5, 10}, "default_seconds": 5,
						"models_by_seconds": map[string]string{"10": "actual-10s"},
						"cost_rules":        []VideoRelayPriceRule{relayRule("", VideoRelayPricePerItem, 5, 10, 0)}},
					"other-video": map[string]any{"allowed_seconds": []int{}, "models_by_seconds": map[string]string{}, "cost_rules": []VideoRelayPriceRule{}, "expected_minutes": nil, "longest_observed_minutes": nil, "timing_note": ""},
				},
			},
		}}
}

func TestVideoRelayModelOverridesNormalizeAndProject(t *testing.T) {
	account := fullRelayAccount(1)
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(account.Platform, account.Type, account.Credentials))
	config, valid := account.VideoRelaySettingsForModel("base-video")
	require.True(t, valid)
	require.Equal(t, []string{"1440p", "2160p"}, config.Resolutions)
	require.Equal(t, []int{5, 10}, config.AllowedSeconds)
	require.Equal(t, 5, config.MinSeconds)
	require.Equal(t, 10, config.MaxSeconds)
	require.Equal(t, "actual-10s", VideoRelayModelForSeconds("base-video", config.ModelsBySeconds, 10))
	require.False(t, config.duration().Allows(7))
	cost, err := account.EstimateVideoRelayAccountCost("base-video", "1440p", 10)
	require.NoError(t, err)
	require.NotNil(t, cost)
	require.Zero(t, *cost)
	cost, err = account.EstimateVideoRelayAccountCost("other-video", "720p", 5)
	require.NoError(t, err)
	require.Nil(t, cost)
	cost, err = account.EstimateVideoRelayAccountCost("unconfigured", "720p", 5)
	require.NoError(t, err)
	require.Equal(t, 0.60, *cost)
	other, valid := account.VideoRelaySettingsForModel("other-video")
	require.True(t, valid)
	require.True(t, other.duration().Allows(7))
	require.NotNil(t, other.AllowedSeconds)
	require.Empty(t, other.AllowedSeconds)
	require.NotNil(t, other.ModelsBySeconds)
	require.Empty(t, other.ModelsBySeconds)
	full, err := json.Marshal(account.Credentials[OpenAIVideoRelayCredentialsKey])
	require.NoError(t, err)
	projection := VideoRelaySchedulerProjection(account.Credentials[OpenAIVideoRelayCredentialsKey])
	trimmed, err := json.Marshal(projection)
	require.NoError(t, err)
	require.NotContains(t, string(trimmed), "cost_rules")
	require.NotContains(t, string(trimmed), "expected_minutes")
	require.NotContains(t, string(trimmed), "timing_note")
	projected := account
	projected.Credentials = maps.Clone(account.Credentials)
	projected.Credentials[OpenAIVideoRelayCredentialsKey] = projection
	require.True(t, projected.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityVideos))
	got, ok := projected.VideoRelaySettingsForModel("base-video")
	require.True(t, ok)
	require.Equal(t, config, got)
	require.Contains(t, string(full), `"cost_rules":[]`)
	require.Contains(t, string(full), `"expected_minutes":null`)
	var saved map[string]any
	require.NoError(t, json.Unmarshal(full, &saved))
	projected.Credentials[OpenAIVideoRelayCredentialsKey] = saved
	got, ok = projected.VideoRelaySettingsForModel("base-video")
	require.True(t, ok)
	require.Equal(t, config, got)
	cost, err = projected.EstimateVideoRelayAccountCost("base-video", "1440p", 10)
	require.NoError(t, err)
	require.NotNil(t, cost)
	require.Zero(t, *cost)
}

func TestVideoRelayModelOverridesRejectBadEffectiveRow(t *testing.T) {
	for _, row := range []map[string]any{
		{"resolutions": []string{}},
		{"allowed_seconds": []int{5, 10}, "default_seconds": 7},
		{"allowed_seconds": []int{math.MaxInt32 + 1}, "default_seconds": math.MaxInt32 + 1},
		{"models_by_seconds": map[string]string{"16": "bad"}},
		{"expected_minutes": 0, "timing_note": "fixture"},
		{"expected_minutes": 6, "longest_observed_minutes": 5, "timing_note": "fixture"},
		{"cost_rules": []VideoRelayPriceRule{{MinSeconds: 5, MaxSeconds: 10, Unit: VideoRelayPricePerItem}}},
	} {
		a := fullRelayAccount(1)
		raw := a.Credentials[OpenAIVideoRelayCredentialsKey].(map[string]any)
		raw["model_overrides"] = map[string]any{"base-video": row}
		require.Error(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials))
	}
}

func TestVideoRelayRuleGroupValidationAndIsolation(t *testing.T) {
	rules := []VideoRelayPriceRule{relayRule("2k", VideoRelayPricePerItem, 5, 10, 7.20)}
	card := ChannelModelPricing{Platform: PlatformOpenAI, Models: []string{"exact"}, BillingMode: BillingModeVideo, VideoRules: rules}
	got, err := normalizeGroupModelPricing(PlatformOpenAI, []ChannelModelPricing{card})
	require.NoError(t, err)
	require.Equal(t, "1440p", got[0].VideoRules[0].Resolution)
	require.Error(t, validatePricingEntries([]ChannelModelPricing{card}))
	require.Error(t, validateAccountStatsPricingRules([]AccountStatsPricingRule{{Pricing: []ChannelModelPricing{card}}}))
	_, err = normalizeGroupModelPricing(PlatformGrok, []ChannelModelPricing{card})
	require.Error(t, err)
	legacy := 0.25
	both := card
	both.PerRequestPrice = &legacy
	_, err = normalizeGroupModelPricing(PlatformOpenAI, []ChannelModelPricing{both})
	require.Error(t, err)
	empty := card
	empty.VideoRules = []VideoRelayPriceRule{}
	_, err = normalizeGroupModelPricing(PlatformOpenAI, []ChannelModelPricing{empty})
	require.Error(t, err)
	ordinary := ChannelModelPricing{Platform: PlatformOpenAI, Models: []string{"ex*"}, BillingMode: BillingModeVideo, PerRequestPrice: &legacy}
	group := &Group{Platform: PlatformOpenAI, Name: "source", ModelPricing: []ChannelModelPricing{ordinary, got[0]}}
	require.NotNil(t, matchGroupModelPricing(group, "exact").PerRequestPrice)
	require.NotNil(t, matchGroupModelPricingForRelay(group, "exact", true).VideoRules)
	duplicate := cloneGroupForDuplicate(group, "fixture")
	require.Len(t, duplicate.ModelPricing, 2)
	*duplicate.ModelPricing[0].PerRequestPrice = 5
	*duplicate.ModelPricing[1].VideoRules[0].Price = 8
	require.Equal(t, 0.25, *group.ModelPricing[0].PerRequestPrice)
	require.Equal(t, 7.20, *group.ModelPricing[1].VideoRules[0].Price)
}

func TestVideoRelayRuleSelectionUsesPublicPriceAndBaseCost(t *testing.T) {
	account := fullRelayAccount(21)
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(account.Platform, account.Type, account.Credentials))
	account.GroupIDs = []int64{10}
	group := &Group{ID: 10, Platform: PlatformOpenAI, RateMultiplier: 1, VideoRateIndependent: true, VideoRateMultiplier: 2,
		ModelPricing: []ChannelModelPricing{
			{Models: []string{"public-a"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{relayRule("1440p", VideoRelayPricePerItem, 5, 10, 7.2)}},
			{Models: []string{"public-b"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{relayRule("1440p", VideoRelayPricePerSecond, 5, 10, 0.48)}},
		}}
	channel := newTestChannelService(makeStandardRepo(Channel{
		ID: 1, Status: StatusActive, GroupIDs: []int64{10}, BillingModelSource: BillingModelSourceUpstream, RestrictModels: true,
		ModelMapping: map[string]map[string]string{PlatformOpenAI: {"public-a": "channel-video", "public-b": "channel-video"}},
		ModelPricing: []ChannelModelPricing{{Platform: PlatformOpenAI, Models: []string{"base-video", "actual-10s"}}},
	}, map[int64]string{10: PlatformOpenAI}))
	billing := &BillingService{}
	svc := &VideoRelayService{gateway: &OpenAIGatewayService{cfg: &config.Config{}, channelService: channel, accountRepo: stubOpenAIAccountRepo{accounts: []Account{account}}, billingService: billing, resolver: NewModelPricingResolver(nil, billing)}}
	key := &APIKey{ID: 3, UserID: 4, Group: group, GroupID: &group.ID}
	for _, tc := range []struct {
		name  string
		sec   int
		want  float64
		model string
	}{
		{"public-a", 10, 14.4, "actual-10s"}, {"public-b", 5, 4.8, "base-video"},
	} {
		_, task, release, err := svc.selectRoute(context.Background(), key, VideoRelayRequest{Model: tc.name, Seconds: tc.sec, Resolution: "1440p"})
		require.Nil(t, err)
		require.Equal(t, tc.model, task.UpstreamModel)
		require.Equal(t, tc.want, task.HoldAmount)
		require.NotNil(t, task.UpstreamCost)
		require.Zero(t, *task.UpstreamCost)
		releaseVideoRelaySlot(release)
	}
	_, _, release, failure := svc.selectRoute(context.Background(), key, VideoRelayRequest{Model: "public-a", Seconds: 7, Resolution: "1440p"})
	releaseVideoRelaySlot(release)
	require.NotNil(t, failure)
	require.Equal(t, http.StatusBadRequest, failure.Status)
	require.Contains(t, failure.Message, "1440p at 5 or 10 seconds")
	require.NotContains(t, failure.Message, "2160p")
	_, _, release, failure = svc.selectRoute(context.Background(), key, VideoRelayRequest{Model: "public-a", Seconds: 5, Resolution: "2160p"})
	releaseVideoRelaySlot(release)
	require.NotNil(t, failure)
	require.Equal(t, http.StatusBadRequest, failure.Status)
	require.Contains(t, failure.Message, "No price is configured")
	for raw, expected := range map[string]string{"4k": "2160p", "2k": "1440p", "1440p": "1440p"} {
		input, err := ParseVideoRelayRequest("application/json", []byte(`{"model":"public-a","prompt":"fixture","resolution":"`+raw+`"}`))
		require.Nil(t, err)
		require.Equal(t, expected, input.Resolution)
	}
}

func TestVideoRelayPriceWarningSameOrderAndSavedRate(t *testing.T) {
	account := fullRelayAccount(21)
	raw := account.Credentials[OpenAIVideoRelayCredentialsKey].(map[string]any)
	raw["model_overrides"] = map[string]any{"base-video": map[string]any{
		"allowed_seconds": []int{5, 10}, "resolutions": []string{"720p"}, "default_seconds": 5,
		"cost_rules": []VideoRelayPriceRule{relayRule("", VideoRelayPricePerItem, 5, 10, 0.6)},
	}}
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(account.Platform, account.Type, account.Credentials))
	quote := VideoRelayQuoteGroup{ID: 10, Name: "first", Platform: PlatformOpenAI, RateMultiplier: 1,
		ModelPricing: []ChannelModelPricing{{Models: []string{"channel-video"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{relayRule("720p", VideoRelayPricePerSecond, 5, 10, 0.14)}}}}
	warnings := CompareVideoRelayPrices(VideoRelayQuoteFromAccount(&account), quote)
	require.Len(t, warnings, 1)
	require.Equal(t, "below_threshold", warnings[0].Reason)
	require.Equal(t, 5, warnings[0].MinSeconds)
	require.Equal(t, 5, warnings[0].MaxSeconds)
	require.Equal(t, 0.70, *warnings[0].SellingAmount)
	require.Equal(t, 0.60, *warnings[0].CostAmount)
	quote.ModelPricing[0].VideoRules = []VideoRelayPriceRule{relayRule("720p", VideoRelayPricePerItem, 5, 10, 0.6)}
	quote.RateMultiplier = 1.49996
	require.Empty(t, CompareVideoRelayPrices(VideoRelayQuoteFromAccount(&account), quote))
	quote.VideoRateIndependent = true
	quote.VideoRateMultiplier = 0
	require.NotEmpty(t, CompareVideoRelayPrices(VideoRelayQuoteFromAccount(&account), quote))
}

func TestVideoRelayConfiguredLimitsBeforeNormalization(t *testing.T) {
	for _, tc := range []struct {
		field     string
		good, bad any
	}{
		{"allowed_seconds", make([]int, 32), make([]int, 33)},
		{"models_by_seconds", map[string]string{}, map[string]string{}},
		{"cost_rules", []VideoRelayPriceRule{}, make([]VideoRelayPriceRule, 65)},
		{"model_overrides", map[string]any{}, map[string]any{}},
		{"timing_note", strings.Repeat("界", 200), strings.Repeat("界", 201)},
	} {
		t.Run(tc.field, func(t *testing.T) {
			switch tc.field {
			case "allowed_seconds":
				for _, list := range [][]int{tc.good.([]int), tc.bad.([]int)} {
					for i := range list {
						list[i] = 5
					}
				}
			case "models_by_seconds":
				for i := 1; i <= 33; i++ {
					tc.bad.(map[string]string)[strconv.Itoa(i)] = "fixture"
					if i <= 32 {
						tc.good.(map[string]string)[strconv.Itoa(i)] = "fixture"
					}
				}
			case "model_overrides":
				for i := 1; i <= 501; i++ {
					tc.bad.(map[string]any)[strconv.Itoa(i)] = map[string]any{}
					if i <= 500 {
						tc.good.(map[string]any)[strconv.Itoa(i)] = map[string]any{}
					}
				}
			}
			for _, test := range []struct {
				value any
				valid bool
			}{{tc.good, true}, {tc.bad, false}} {
				a := fullRelayAccount(1)
				raw := a.Credentials[OpenAIVideoRelayCredentialsKey].(map[string]any)
				delete(raw, "model_overrides")
				raw["min_seconds"], raw["max_seconds"] = 1, 40
				raw[tc.field] = test.value
				err := NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials)
				if test.valid {
					require.NoError(t, err)
				} else {
					require.ErrorContains(t, err, tc.field)
				}
			}
		})
	}
	for _, isCost := range []bool{false, true} {
		var rules []VideoRelayPriceRule
		for i := 1; i <= 65; i++ {
			rules = append(rules, relayRule("", VideoRelayPricePerItem, i, i, 1))
		}
		_, err := NormalizeVideoRelayPriceRules(rules[:64], isCost)
		require.NoError(t, err)
		_, err = NormalizeVideoRelayPriceRules(rules, isCost)
		field := "video_rules"
		if isCost {
			field = "cost_rules"
		}
		require.ErrorContains(t, err, field)
	}
}

func TestVideoRelayPriceComparisonMergesMissingReasonsAndCapsWholeResponse(t *testing.T) {
	account := fullRelayAccount(1)
	raw := account.Credentials[OpenAIVideoRelayCredentialsKey].(map[string]any)
	raw["model_overrides"] = map[string]any{}
	raw["allowed_seconds"] = []int{5, 10, 15}
	raw["cost_rules"] = []VideoRelayPriceRule{relayRule("", VideoRelayPricePerItem, 15, 15, 1)}
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(account.Platform, account.Type, account.Credentials))
	quote := VideoRelayQuoteGroup{ID: 10, Platform: PlatformOpenAI, RateMultiplier: 1,
		ModelPricing: []ChannelModelPricing{{Models: []string{"channel-video"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{relayRule("720p", VideoRelayPricePerItem, 15, 15, 1)}}}}
	var collector videoRelayWarningCollector
	for id := int64(1); id <= 201; id++ {
		account.ID = id
		compareVideoRelayPrices(VideoRelayQuoteFromAccount(&account), quote, collector.add, func() decimal.Decimal { return decimal.NewFromFloat(1.5) })
	}
	summary := collector.summary()
	require.Equal(t, int64(402), summary.Total)
	require.Len(t, summary.Warnings, 200)
	require.True(t, summary.Truncated)
	for _, warning := range summary.Warnings {
		require.Equal(t, "below_threshold", warning.Reason)
	}
	warnings := CompareVideoRelayPrices(VideoRelayQuoteFromAccount(&account), quote)
	require.Len(t, warnings, 2)
	require.Equal(t, "missing_information", warnings[1].Reason)
	require.Equal(t, map[string]int64{"missing_price": 2, "missing_cost": 2}, warnings[1].MissingReasons)
	require.Equal(t, account.ID, warnings[1].AccountID)
}

func TestVideoRelayUnrelatedAccountUpdateKeepsExistingExtension(t *testing.T) {
	account := fullRelayAccount(1)
	raw := account.Credentials[OpenAIVideoRelayCredentialsKey].(map[string]any)
	// Existing imports may contain beyond-limit data. The unrelated edit
	// must not retroactively require correcting that data.
	raw["timing_note"] = strings.Repeat("界", 201)
	repo := &videoRelayAccountAdminRepo{saved: account}
	admin := &adminServiceImpl{accountRepo: repo}
	_, err := admin.UpdateAccount(context.Background(), 1, &UpdateAccountInput{Name: "renamed"})
	require.NoError(t, err)
	require.Equal(t, raw, repo.saved.Credentials[OpenAIVideoRelayCredentialsKey])
	require.Equal(t, "renamed", repo.saved.Name)
}

func TestVideoRelayPricePrescreenTriesPricedDefaultBeforeSlot(t *testing.T) {
	for _, advanced := range []string{"false", "true"} {
		for _, loadBatch := range []bool{false, true} {
			for _, scenario := range []string{"fallback", "all_missing", "busy", "zero_multiplier"} {
				t.Run(fmt.Sprintf("advanced=%s/load=%t/%s", advanced, loadBatch, scenario), func(t *testing.T) {
					resetOpenAIAdvancedSchedulerSettingCacheForTest()
					defer resetOpenAIAdvancedSchedulerSettingCacheForTest()
					first, second := fullRelayAccount(1), fullRelayAccount(2)
					for _, a := range []*Account{&first, &second} {
						a.GroupIDs = []int64{10}
						a.Credentials["model_mapping"] = map[string]any{"public": "base-video"}
						a.Credentials[OpenAIVideoRelayCredentialsKey] = map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 10, "default_seconds": 5}
					}
					first.Priority = 1
					second.Priority = 2
					if scenario != "all_missing" {
						second.Credentials[OpenAIVideoRelayCredentialsKey].(map[string]any)["default_seconds"] = 10
					}
					rate := 1.0
					if scenario == "zero_multiplier" {
						rate = 0
					}
					group := &Group{ID: 10, Platform: PlatformOpenAI, RateMultiplier: rate, VideoRateIndependent: true, VideoRateMultiplier: rate, ModelPricing: []ChannelModelPricing{{Models: []string{"public"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{relayRule("720p", VideoRelayPricePerItem, 10, 10, 2)}}}}
					acquired := []int64{}
					cache := schedulerTestConcurrencyCache{acquiredIDs: &acquired, acquireResults: map[int64]bool{2: scenario != "busy"}}
					cfg := &config.Config{}
					cfg.Gateway.Scheduling.LoadBatchEnabled = loadBatch
					billing := &BillingService{}
					gateway := &OpenAIGatewayService{cfg: cfg, accountRepo: schedulerTestOpenAIAccountRepo{accounts: []Account{first, second}}, concurrencyService: NewConcurrencyService(cache), rateLimitService: newOpenAIAdvancedSchedulerRateLimitService(advanced), billingService: billing, resolver: NewModelPricingResolver(nil, billing)}
					svc := &VideoRelayService{gateway: gateway}
					key := &APIKey{ID: 1, UserID: 1, Group: group, GroupID: &group.ID}
					_, task, release, failure := svc.selectRoute(context.Background(), key, VideoRelayRequest{Model: "public"})
					defer releaseVideoRelaySlot(release)
					require.Empty(t, acquired, "intake binding never consumes an account slot")
					switch scenario {
					case "all_missing":
						require.NotNil(t, failure)
						require.Equal(t, http.StatusBadRequest, failure.Status)
						require.Empty(t, acquired)
					default:
						require.Nil(t, failure)
						require.Equal(t, int64(2), task.AccountID)
						require.Equal(t, 10, task.Seconds)
						require.Equal(t, 2*rate, task.HoldAmount)
					}
				})
			}
		}
	}
}

func TestVideoRelayFreshSelectedAccountUsesFullCostNotCandidateProjection(t *testing.T) {
	for _, advanced := range []string{"false", "true"} {
		t.Run(advanced, func(t *testing.T) {
			resetOpenAIAdvancedSchedulerSettingCacheForTest()
			defer resetOpenAIAdvancedSchedulerSettingCacheForTest()
			groupID := int64(10)
			first, second := fullRelayAccount(1), fullRelayAccount(2)
			for _, a := range []*Account{&first, &second} {
				a.GroupIDs = []int64{groupID}
				a.Credentials["model_mapping"] = map[string]any{"public": "base-video"}
				a.Credentials[OpenAIVideoRelayCredentialsKey] = map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 10, "default_seconds": 10,
					"cost_rules": []VideoRelayPriceRule{relayRule("720p", VideoRelayPricePerItem, 5, 10, 0.6)}}
			}
			first.Priority, second.Priority = 1, 2
			metadata := func(a Account) *Account {
				a.Credentials = maps.Clone(a.Credentials)
				a.Credentials[OpenAIVideoRelayCredentialsKey] = VideoRelaySchedulerProjection(a.Credentials[OpenAIVideoRelayCredentialsKey])
				return &a
			}
			// Snapshot metadata initially says both defaults have a price.
			staleFirst, staleSecond := metadata(first), metadata(second)
			fullFirst, fullSecond := first, second
			fullFirst.Credentials = maps.Clone(first.Credentials)
			fullSecond.Credentials = maps.Clone(second.Credentials)
			first.Credentials[OpenAIVideoRelayCredentialsKey] = map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 10, "default_seconds": 5}
			second.Credentials[OpenAIVideoRelayCredentialsKey] = map[string]any{"resolutions": []string{"1440p"}, "min_seconds": 5, "max_seconds": 15, "default_seconds": 15, "models_by_seconds": map[string]string{"15": "actual-15"}, "cost_rules": []VideoRelayPriceRule{relayRule("1440p", VideoRelayPricePerItem, 5, 15, 0.8)}}
			cfg := &config.Config{}
			cfg.Gateway.Scheduling.LoadBatchEnabled = true
			cfg.Gateway.OpenAIWS.SchedulerScoreWeights.Priority = 1
			cfg.Gateway.OpenAIWS.LBTopK = 2
			acquired, released := []int64{}, []int64{}
			cache := schedulerTestConcurrencyCache{acquiredIDs: &acquired, releasedIDs: &released,
				loadMap: map[int64]*AccountLoadInfo{2: {AccountID: 2, CurrentConcurrency: 1, LoadRate: 100}}}
			billing := &BillingService{}
			group := &Group{ID: groupID, Platform: PlatformOpenAI, RateMultiplier: 1, VideoRateIndependent: true, VideoRateMultiplier: 1, ModelPricing: []ChannelModelPricing{{Models: []string{"public"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{relayRule("720p", VideoRelayPricePerItem, 10, 10, 2), relayRule("1440p", VideoRelayPricePerItem, 15, 15, 2.5)}}}}
			gateway := &OpenAIGatewayService{cfg: cfg, accountRepo: schedulerTestOpenAIAccountRepo{accounts: []Account{first, second}},
				schedulerSnapshot:  &SchedulerSnapshotService{cache: &openAISnapshotCacheStub{snapshotAccounts: []*Account{staleFirst, staleSecond}, accountsByID: map[int64]*Account{1: &fullFirst, 2: &fullSecond}}},
				concurrencyService: NewConcurrencyService(cache), rateLimitService: newOpenAIAdvancedSchedulerRateLimitService(advanced), billingService: billing, resolver: NewModelPricingResolver(nil, billing)}
			var submitted map[string]any
			gateway.httpUpstream = videoRelayTestTransport{client: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				require.Equal(t, "/v1/videos", req.URL.Path)
				require.NoError(t, json.NewDecoder(req.Body).Decode(&submitted))
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"id":"fixture-fresh","status":"queued"}`))}, nil
			})}}
			store := &videoRelaySubmissionStore{}
			svc := NewVideoRelayService(store, gateway, nil)
			key := &APIKey{ID: 1, UserID: 1, Group: group, GroupID: &group.ID}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
			task, failure := svc.Submit(c, key, VideoRelayRequest{Model: "public", Prompt: "fixture"})
			require.Nil(t, failure)
			require.Equal(t, int64(2), task.AccountID)
			require.Equal(t, 15, task.Seconds)
			require.Equal(t, "1440p", task.Resolution)
			require.Equal(t, "actual-15", task.UpstreamModel)
			require.Equal(t, 2.5, task.HoldAmount)
			require.NotNil(t, task.UpstreamCost)
			require.Equal(t, 0.8, *task.UpstreamCost)
			require.Empty(t, submitted, "admission does not send any upstream body")
			require.Nil(t, task.SentAt)
			require.Equal(t, 0.8, *store.task.UpstreamCost)
			require.Equal(t, 2.5, store.task.HoldAmount)
			require.Empty(t, acquired)
			require.Empty(t, released)
			// Confirm the actual sender uses the very same frozen mapping.
			runVideoRelayUnitSender(t, svc, store, &second, group, key, task, nil)
			require.Equal(t, "actual-15", submitted["model"])
			require.Equal(t, "15", submitted["seconds"])
			require.Equal(t, "1440p", submitted["resolution"])
		})
	}
}

func TestVideoRelayNoVideoCardDoesNotWarn(t *testing.T) {
	a := fullRelayAccount(1)
	a.Credentials["model_mapping"] = map[string]any{"public": "base"}
	a.Credentials[OpenAIVideoRelayCredentialsKey] = map[string]any{"resolutions": []string{"720p"}, "allowed_seconds": []int{5, 10}, "default_seconds": 5}
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials))
	quote := VideoRelayQuoteGroup{ID: 1, Platform: PlatformOpenAI, RateMultiplier: 1}
	require.Empty(t, CompareVideoRelayPrices(VideoRelayQuoteFromAccount(&a), quote))
	price := 0.2
	quote.ModelPricing = []ChannelModelPricing{{Models: []string{"public"}, BillingMode: BillingModePerRequest, PerRequestPrice: &price}}
	require.Empty(t, CompareVideoRelayPrices(VideoRelayQuoteFromAccount(&a), quote))
}

func TestVideoRelayComparisonOnlyActualVideoCards(t *testing.T) {
	a := fullRelayAccount(1)
	a.Credentials["model_mapping"] = map[string]any{"provider-video": "base", "image-1": "image-1", "public-image": "image-2", "other-*": "other"}
	a.Credentials[OpenAIVideoRelayCredentialsKey] = map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 5, "default_seconds": 5, "cost_rules": []VideoRelayPriceRule{relayRule("", VideoRelayPricePerItem, 5, 5, 1)}, "model_overrides": map[string]any{"unpriced-base": map[string]any{}}}
	price := 0.2
	quote := VideoRelayQuoteGroup{ID: 1, Platform: PlatformOpenAI, RateMultiplier: 1,
		ModelPricing: []ChannelModelPricing{
			{Models: []string{"public-image", "image-1"}, BillingMode: BillingModePerRequest, PerRequestPrice: &price},
			{Models: []string{"public-*"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{relayRule("720p", VideoRelayPricePerItem, 5, 5, 1)}},
			{Models: []string{"second-alias"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{relayRule("720p", VideoRelayPricePerItem, 5, 5, 2)}},
		}, Channel: &VideoRelayQuoteChannel{ID: 1, Mapping: map[string]map[string]string{PlatformOpenAI: {"public-video": "provider-video", "second-alias": "provider-video"}}},
	}
	warnings := CompareVideoRelayPrices(VideoRelayQuoteFromAccount(&a), quote)
	require.Len(t, warnings, 1, "%+v", warnings)
	require.Equal(t, "public-video", warnings[0].Model)
	require.Equal(t, "below_threshold", warnings[0].Reason)
	quote.RateMultiplier = 0.5
	warnings = CompareVideoRelayPrices(VideoRelayQuoteFromAccount(&a), quote)
	require.Len(t, warnings, 2)
	require.Equal(t, "second-alias", warnings[1].Model)
	// A genuine video card with no rule for this duration still warns, as does
	// a missing cost. The exact nonvideo card shadows the public-* video card.
	quote.ModelPricing[1].VideoRules = []VideoRelayPriceRule{relayRule("720p", VideoRelayPricePerItem, 10, 10, 1)}
	a.Credentials[OpenAIVideoRelayCredentialsKey].(map[string]any)["cost_rules"] = []VideoRelayPriceRule{}
	warnings = CompareVideoRelayPrices(VideoRelayQuoteFromAccount(&a), quote)
	require.Len(t, warnings, 2)
	require.Equal(t, map[string]int64{"missing_price": 1, "missing_cost": 1}, warnings[0].MissingReasons)
	require.Equal(t, map[string]int64{"missing_cost": 1}, warnings[1].MissingReasons)
}

func TestVideoRelayComparisonChecksOnlyVideoWildcardRegions(t *testing.T) {
	a := fullRelayAccount(1)
	a.Credentials["model_mapping"] = map[string]any{"media-*": "base", "text-*": "text-base"}
	a.Credentials[OpenAIVideoRelayCredentialsKey] = map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 5, "default_seconds": 5, "cost_rules": []VideoRelayPriceRule{relayRule("", VideoRelayPricePerItem, 5, 5, 1)}}
	quote := VideoRelayQuoteGroup{ID: 1, Platform: PlatformOpenAI, RateMultiplier: 1,
		ModelPricing: []ChannelModelPricing{
			{Models: []string{"media-image*"}, BillingMode: BillingModePerRequest},
			{Models: []string{"media-*"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{relayRule("720p", VideoRelayPricePerItem, 5, 5, 1)}},
		}}
	warnings := CompareVideoRelayPrices(VideoRelayQuoteFromAccount(&a), quote)
	require.Len(t, warnings, 1)
	require.Equal(t, "media-*", warnings[0].Model)
	require.Equal(t, "below_threshold", warnings[0].Reason)
	quote.Channel = &VideoRelayQuoteChannel{ID: 2, Mapping: map[string]map[string]string{PlatformOpenAI: {"media-*": "media-fixed", "media-special-*": "media-special"}}}
	warnings = CompareVideoRelayPrices(VideoRelayQuoteFromAccount(&a), quote)
	require.Len(t, warnings, 2)
	require.Equal(t, "below_threshold", warnings[0].Reason, "unambiguous fixed region remains comparable")
	require.Equal(t, "unknown_pattern", warnings[1].Reason)
	require.Equal(t, "media-special-*", warnings[1].Model)
	// Dynamic upstream names are not evidence that a given specification or
	// cost is missing across the entire wildcard region.
	a.Credentials["model_mapping"] = map[string]any{}
	quote.Channel = nil
	warnings = CompareVideoRelayPrices(VideoRelayQuoteFromAccount(&a), quote)
	require.Len(t, warnings, 1)
	require.Equal(t, "unknown_pattern", warnings[0].Reason)
}

func TestVideoRelayWildcardQuoteIncludesExplicitAllowedChannelName(t *testing.T) {
	a := fullRelayAccount(1)
	a.Credentials["model_mapping"] = map[string]any{"video-*": "base"}
	a.Credentials[OpenAIVideoRelayCredentialsKey] = map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 5, "default_seconds": 5, "cost_rules": []VideoRelayPriceRule{relayRule("", VideoRelayPricePerItem, 5, 5, 1)}}
	quote := VideoRelayQuoteGroup{ID: 1, Platform: PlatformOpenAI, RateMultiplier: 1,
		ModelPricing: []ChannelModelPricing{{Models: []string{"video-*"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{relayRule("720p", VideoRelayPricePerItem, 5, 5, 1)}}},
		Channel:      &VideoRelayQuoteChannel{ID: 1, BillingModelSource: BillingModelSourceRequested, RestrictModels: true, Pricing: []ChannelModelPricing{{Platform: PlatformOpenAI, Models: []string{"video-good"}}}},
	}
	warnings := CompareVideoRelayPrices(VideoRelayQuoteFromAccount(&a), quote)
	require.NotEmpty(t, warnings)
	require.Equal(t, "below_threshold", warnings[0].Reason)
	require.Equal(t, "video-good", warnings[0].Model)
}

func TestVideoRelayLegacyWaitSelectionReusesOnlyProvenDBFreshAccount(t *testing.T) {
	groupID := int64(10)
	cacheAccount, dbAccount := fullRelayAccount(1), fullRelayAccount(1)
	cacheAccount.GroupIDs = []int64{groupID}
	dbAccount.GroupIDs = []int64{groupID}
	cacheAccount.Credentials[OpenAIVideoRelayCredentialsKey] = map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 10, "default_seconds": 5}
	dbAccount.Credentials[OpenAIVideoRelayCredentialsKey] = map[string]any{"resolutions": []string{"1440p"}, "min_seconds": 5, "max_seconds": 10, "default_seconds": 10, "cost_rules": []VideoRelayPriceRule{relayRule("1440p", VideoRelayPricePerItem, 10, 10, 1)}}
	gateway := &OpenAIGatewayService{cfg: &config.Config{}, accountRepo: schedulerTestOpenAIAccountRepo{accounts: []Account{dbAccount}},
		schedulerSnapshot: &SchedulerSnapshotService{cache: &openAISnapshotCacheStub{accountsByID: map[int64]*Account{1: &cacheAccount}}}}
	ctx := context.WithValue(context.Background(), videoRelayChannelModelKey{}, videoRelayChannelModel{specs: &videoRelaySelectionSpecs{}})
	fresh := gateway.recheckSelectedOpenAIAccountFromDB(ctx, &cacheAccount, &groupID, PlatformOpenAI, "channel-video", false, OpenAIEndpointCapabilityVideos)
	require.NotNil(t, fresh)
	require.True(t, videoRelayIsSameDBFresh(ctx, fresh))
	selection, err := redCompatOpenAISelectionResult(gateway, ctx, fresh, "channel-video", false, nil, &AccountWaitPlan{AccountID: 1, MaxConcurrency: 1})
	require.NoError(t, err)
	require.Same(t, fresh, selection.Account)
	require.NotNil(t, selection.WaitPlan)
	cost, err := selection.Account.EstimateVideoRelayAccountCost("base-video", "1440p", 10)
	require.NoError(t, err)
	require.Equal(t, 1.0, *cost)
	// A new request with no account repository cannot establish DB provenance.
	// Even if recheck returns its input, the old hydration must still happen.
	gateway.accountRepo = nil
	ctx = context.WithValue(context.Background(), videoRelayChannelModelKey{}, videoRelayChannelModel{specs: &videoRelaySelectionSpecs{}})
	unproven := gateway.recheckSelectedOpenAIAccountFromDB(ctx, &dbAccount, &groupID, PlatformOpenAI, "channel-video", false, OpenAIEndpointCapabilityVideos)
	require.Same(t, &dbAccount, unproven)
	require.False(t, videoRelayIsSameDBFresh(ctx, unproven))
	hydrated, err := redCompatOpenAIHydrateSelectedAccount(gateway, ctx, unproven, "channel-video")
	require.NoError(t, err)
	settings, ok := hydrated.OpenAIVideoRelaySettings()
	require.True(t, ok)
	require.Equal(t, 5, settings.DefaultSeconds)
}

func TestVideoRelayRulesRemainOutOfOrdinaryAndSeedanceUsageAmounts(t *testing.T) {
	for _, model := range []string{"gpt-4o", "doubao-seedance"} {
		t.Run(model, func(t *testing.T) {
			price := 7.2
			cards, err := normalizeGroupModelPricing(PlatformOpenAI, []ChannelModelPricing{{Platform: PlatformOpenAI, Models: []string{model}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{relayRule("720p", VideoRelayPricePerItem, 5, 5, price)}}})
			require.NoError(t, err)
			id := int64(701)
			group := &Group{ID: id, Platform: PlatformOpenAI, RateMultiplier: 1, ModelPricing: cards}
			usage := &openAIRecordUsageLogRepoStub{inserted: true}
			svc := newOpenAIRecordUsageServiceForTest(usage, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{}, nil)
			// Use the existing configured channel token price fixture. Merely
			// inserting arbitrary names into fallbackPrices does not identify
			// either model in the ordinary price resolver.
			svc.resolver = newOpenAITokenImageChannelPricingResolverForTest(t, id, model)
			err = svc.RecordUsage(context.Background(), &OpenAIRecordUsageInput{
				Result: &OpenAIForwardResult{RequestID: "fixture-" + model, Model: model, BillingModel: model, Usage: OpenAIUsage{InputTokens: 10, OutputTokens: 5}},
				APIKey: &APIKey{ID: 1, GroupID: &id, Group: group}, User: &User{ID: 2}, Account: &Account{ID: 3, Platform: PlatformOpenAI},
			})
			require.NoError(t, err)
			require.NotNil(t, usage.lastLog)
			require.InDelta(t, 10*3e-6+5*15e-6, usage.lastLog.ActualCost, 1e-9)
		})
	}
}

func TestVideoRelayAuthSnapshotVersionAndRuleRoundTrip(t *testing.T) {
	groupID := int64(10)
	key := &APIKey{ID: 1, UserID: 2, GroupID: &groupID, User: &User{ID: 2}, Group: &Group{ID: groupID, Platform: PlatformOpenAI, ModelPricing: []ChannelModelPricing{{Models: []string{"public"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{relayRule("720p", VideoRelayPricePerItem, 5, 5, 1)}}}}}
	svc := &APIKeyService{}
	cache := &APIKeyAuthCacheEntry{Snapshot: svc.snapshotFromAPIKey(context.Background(), key)}
	require.Equal(t, 33, cache.Snapshot.Version)
	data, err := json.Marshal(cache)
	require.NoError(t, err)
	var decoded APIKeyAuthCacheEntry
	require.NoError(t, json.Unmarshal(data, &decoded))
	materialized, used, err := svc.applyAuthCacheEntry("fixture", &decoded)
	require.NoError(t, err)
	require.True(t, used)
	require.Equal(t, key.Group.ModelPricing, materialized.Group.ModelPricing)
	for _, version := range []int{29, 30, 31, 32} {
		decoded.Snapshot.Version = version
		materialized, used, err = svc.applyAuthCacheEntry("fixture", &decoded)
		require.NoError(t, err)
		require.False(t, used)
		require.Nil(t, materialized)
	}
}

func TestVideoPriceWarningThresholdAndLazyRead(t *testing.T) {
	ctx := context.Background()
	for _, p := range []int{0, 100} {
		repo := &panelRateLimitSettingRepo{values: map[string]string{SettingKeyVideoPriceWarningMarginPercent: strconv.Itoa(p)}}
		admin := &adminServiceImpl{settingService: newPanelRateLimitTestService(repo)}
		_, state := WithVideoRelayComparison(ctx, false, false)
		a := fullRelayAccount(1)
		a.GroupIDs = []int64{10, 11}
		raw := a.Credentials[OpenAIVideoRelayCredentialsKey].(map[string]any)
		raw["model_overrides"] = map[string]any{}
		cost := relayRule("720p", VideoRelayPricePerSecond, 5, 15, 1)
		cost.HasReferenceVideo = true
		cost.ReferenceBillingMode = VideoRelayReferenceSecondsMode
		cost.ReferencePrice = new(float64)
		*cost.ReferencePrice = 1
		raw["cost_rules"] = []VideoRelayPriceRule{relayRule("720p", VideoRelayPricePerSecond, 5, 15, 1), cost}
		raw["reference_limits"] = map[string]any{"max_videos": 1, "max_total": 1, "reference_resolutions": []string{"720p"}}
		sale := cost
		sale.Price = new(float64)
		*sale.Price = 1.5
		sale.ReferencePrice = new(float64)
		*sale.ReferencePrice = 1.5
		for _, gid := range a.GroupIDs {
			state.Groups[gid] = VideoRelayQuoteGroup{ID: gid, Platform: PlatformOpenAI, RateMultiplier: 1, ModelPricing: []ChannelModelPricing{{Models: []string{"channel-video"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{relayRule("720p", VideoRelayPricePerSecond, 5, 15, 1.5), sale}}}}
		}
		state.RecordAccount(&a)
		result := admin.FinishVideoRelayComparison(ctx, state)
		base, reference := 0, 0
		for _, w := range result.Warnings {
			if w.Reason == "below_threshold" {
				if w.Component == "reference_video" {
					reference++
				} else {
					base++
				}
			}
		}
		if p == 0 {
			require.Zero(t, base)
			require.Zero(t, reference)
		} else {
			require.Positive(t, base)
			require.Positive(t, reference)
		}
		require.Equal(t, 1, repo.getValueCalls, "one setting read for all pairs")
		for gid, q := range state.Groups {
			q.ModelPricing = nil
			state.Groups[gid] = q
		}
		repo.getValueCalls = 0
		admin.FinishVideoRelayComparison(ctx, state)
		require.Zero(t, repo.getValueCalls, "ordinary group save has no video pair")
	}
}

func TestCompositeVideoRelayRulesAndGroupPricing(t *testing.T) {
	rules := []VideoRelayPriceRule{relayRule("720p", VideoRelayPricePerItem, 5, 10, 1)}
	price := 0.125
	ordinary := ChannelModelPricing{Platform: PlatformOpenAI, BillingMode: BillingModePerRequest, PerRequestPrice: &price, Models: []string{"speech"}}
	for _, platform := range []string{"", PlatformComposite, PlatformOpenAI} {
		cards, err := normalizeGroupModelPricing(PlatformComposite, []ChannelModelPricing{
			{Platform: platform, Models: []string{"video-model"}, BillingMode: BillingModeVideo, VideoRules: rules},
			ordinary,
		})
		require.NoError(t, err)
		require.Equal(t, PlatformOpenAI, cards[0].Platform)
		require.Equal(t, rules, cards[0].VideoRules)
		require.Equal(t, ordinary.Platform, cards[1].Platform)
		key := &APIKey{Group: &Group{Platform: PlatformComposite, ModelPricing: cards}}
		require.True(t, IsOpenAIVideoRelayRoute(key, "POST", "/v1/videos"))
		require.True(t, IsOpenAIVideoRelayRoute(key, "GET", "/videos/:request_id/content"))
		require.False(t, IsOpenAIVideoRelayRoute(key, "POST", "/v1/videos/generations"))
		require.True(t, HasVideoRelayGroupPrice(key.Group.Platform, cards))
		_, err = normalizeGroupModelPricing(PlatformOpenAI, cards)
		require.NoError(t, err)
	}
	_, err := normalizeGroupModelPricing(PlatformComposite, []ChannelModelPricing{
		{Platform: PlatformGemini, Models: []string{"video-model"}, BillingMode: BillingModeVideo, VideoRules: rules},
	})
	require.ErrorContains(t, err, "INVALID_VIDEO_RULES")
	for _, platform := range []string{PlatformComposite, PlatformGrok} {
		key := &APIKey{Group: &Group{Platform: platform, ModelPricing: []ChannelModelPricing{{BillingMode: BillingModeVideo}}}}
		require.False(t, IsOpenAIVideoRelayRoute(key, "POST", "/v1/videos"))
		require.False(t, HasVideoRelayGroupPrice(platform, key.Group.ModelPricing))
	}
	require.True(t, IsOpenAIVideoRelayRoute(&APIKey{Group: &Group{Platform: PlatformOpenAI}}, "POST", "/v1/videos"))
}
