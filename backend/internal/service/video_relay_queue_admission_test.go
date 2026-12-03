//go:build unit

package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestVideoRelayQueuePayloadExactEncodedLimitAndIPPolicy(t *testing.T) {
	ctx := context.Background()
	key := &APIKey{}
	raw, err := json.Marshal(videoRelayQueuePayload{IPPolicy: videoRelayNoIPRules})
	require.NoError(t, err)
	input := VideoRelayRequest{Prompt: strings.Repeat("x", videoRelayPayloadLimit-len(raw))}
	prepared, failure := PrepareVideoRelayAdmission(ctx, key, input, 1, nil)
	require.Nil(t, failure)
	require.Len(t, prepared.Value(videoRelayAdmissionKey{}).(videoRelayAdmission).payload, videoRelayPayloadLimit)
	input.Prompt += "x"
	_, failure = PrepareVideoRelayAdmission(ctx, key, input, 1, nil)
	require.Equal(t, http.StatusRequestEntityTooLarge, failure.Status)
	// Escaping expands the stored byte size even when the field lengths fit.
	input.Prompt = strings.Repeat("<", videoRelayPayloadLimit/2)
	_, failure = PrepareVideoRelayAdmission(ctx, key, input, 1, nil)
	require.Equal(t, http.StatusRequestEntityTooLarge, failure.Status)
	cfg := &config.Config{}
	key.IPWhitelist = []string{"127.0.0.1"}
	cfg.SetForwardedClientIPSettings(true, []string{"X-Fixture-A", "X-Fixture-B"})
	old := VideoRelayIPPolicy(key, cfg, cfg.ForwardedClientIPSettings())
	ctx = WithVideoRelayIPPolicy(ctx, old)
	cfg.SetForwardedClientIPSettings(true, []string{"X-Fixture-B", "X-Fixture-A"})
	changed := VideoRelayIPPolicy(key, cfg, cfg.ForwardedClientIPSettings())
	require.NotEqual(t, old, changed)
	prepared, failure = PrepareVideoRelayAdmission(ctx, key, VideoRelayRequest{Prompt: "fixture"}, 1, nil)
	require.Nil(t, failure)
	var payload videoRelayQueuePayload
	require.NoError(t, json.Unmarshal(prepared.Value(videoRelayAdmissionKey{}).(videoRelayAdmission).payload, &payload))
	require.Equal(t, old, payload.IPPolicy)
	_, failure = PrepareVideoRelayAdmission(context.Background(), key, VideoRelayRequest{Prompt: "fixture"}, 1, nil)
	require.NotNil(t, failure, "a mutable later config is not evidence of actual authentication")
	key.IPWhitelist = nil
	require.Equal(t, videoRelayNoIPRules, VideoRelayIPPolicy(key, cfg, cfg.ForwardedClientIPSettings()))
}

type videoRelayAdmissionFixture struct {
	videoRelaySubmissionStore
	rejected  []int64
	attempts  []int64
	uncertain bool
}

func (r *videoRelayAdmissionFixture) Reserve(ctx context.Context, task *VideoRelayTask) error {
	r.attempts = append(r.attempts, task.AccountID)
	for _, id := range r.rejected {
		if task.AccountID == id {
			return ErrVideoRelayQueueUnavailable
		}
	}
	if r.uncertain {
		return ErrVideoRelayReserveUncertain
	}
	return r.videoRelaySubmissionStore.Reserve(ctx, task)
}
func TestVideoRelayAdmissionReselectsOnlyProvenNoWriteAndDoesNotRepeatQueue(t *testing.T) {
	for _, advanced := range []string{"false", "true"} {
		for _, uncertain := range []bool{false, true} {
			t.Run(advanced+"/"+map[bool]string{true: "uncertain", false: "no-write"}[uncertain], func(t *testing.T) {
				resetOpenAIAdvancedSchedulerSettingCacheForTest()
				defer resetOpenAIAdvancedSchedulerSettingCacheForTest()
				group := &Group{ID: 10, Platform: PlatformOpenAI, RateMultiplier: 1, VideoRateIndependent: true, VideoRateMultiplier: 1, ModelPricing: []ChannelModelPricing{{Models: []string{"public"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{relayRule("720p", VideoRelayPricePerItem, 5, 5, 1), relayRule("1440p", VideoRelayPricePerItem, 10, 10, 3)}}}}
				makeAccount := func(id int64, credential, res string, seconds int, cost float64) Account {
					return Account{ID: id, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: int(id), GroupIDs: []int64{group.ID}, Credentials: map[string]any{"base_url": "https://fixture.test", "api_key": credential, "openai_capabilities": []string{"videos"}, "model_mapping": map[string]any{"public": "base-video"}, OpenAIVideoRelayCredentialsKey: map[string]any{"resolutions": []string{res}, "min_seconds": seconds, "max_seconds": seconds, "default_seconds": seconds, "cost_rules": []VideoRelayPriceRule{relayRule(res, VideoRelayPricePerItem, seconds, seconds, cost)}}}}
				}
				a, b, c := makeAccount(1, "same", "720p", 5, 0.2), makeAccount(2, "same", "720p", 5, 0.4), makeAccount(3, "other", "1440p", 10, 0.7)
				acquired := []int64{}
				cfg := &config.Config{}
				cfg.Gateway.Scheduling.LoadBatchEnabled = true
				cfg.Gateway.OpenAIWS.LBTopK = 1
				cfg.Gateway.OpenAIWS.SchedulerScoreWeights.Priority = 1
				billing := &BillingService{}
				gateway := &OpenAIGatewayService{cfg: cfg, accountRepo: schedulerTestOpenAIAccountRepo{accounts: []Account{a, b, c}}, rateLimitService: newOpenAIAdvancedSchedulerRateLimitService(advanced), concurrencyService: NewConcurrencyService(schedulerTestConcurrencyCache{acquiredIDs: &acquired}), billingService: billing, resolver: NewModelPricingResolver(nil, billing)}
				fixture := &videoRelayAdmissionFixture{rejected: []int64{1}, uncertain: uncertain}
				if uncertain {
					fixture.rejected = nil
				}
				svc := NewVideoRelayService(fixture, gateway, nil)
				ginCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
				ginCtx.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
				task, failure := svc.Submit(ginCtx, &APIKey{ID: 1, UserID: 1, Group: group, GroupID: &group.ID}, VideoRelayRequest{Model: "public", Prompt: "fixture"})
				require.Empty(t, acquired)
				if uncertain {
					require.Nil(t, task)
					require.NotNil(t, failure)
					require.Contains(t, failure.Message, "受理结果不确定")
					require.Len(t, fixture.attempts, 1)
					return
				}
				require.Nil(t, failure)
				require.NotNil(t, task)
				require.Equal(t, []int64{1, 3}, fixture.attempts)
				require.Equal(t, int64(3), task.AccountID)
				require.Equal(t, 10, task.Seconds)
				require.Equal(t, "1440p", task.Resolution)
				require.Equal(t, 3.0, task.HoldAmount)
				require.Equal(t, 0.7, *task.UpstreamCost)
			})
		}
	}
}

// Non-array wire formats already re-encode the selected manifest in a short
// budget scope. Single-source URL must not bypass that existing protection.
func TestVideoRelaySingleSourceURLAdmissionBudget(t *testing.T) {
	resetOpenAIAdvancedSchedulerSettingCacheForTest()
	defer resetOpenAIAdvancedSchedulerSettingCacheForTest()
	rule := relayRule("720p", VideoRelayPricePerItem, 5, 5, 1)
	rule.HasReferenceVideo = true
	group := &Group{ID: 7, Platform: PlatformOpenAI, RateMultiplier: 1, VideoRateIndependent: true, VideoRateMultiplier: 1,
		ModelPricing: []ChannelModelPricing{{Models: []string{"public-edit"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{rule}}}}
	first := singleSourceFixtureAccount()
	first.Schedulable, first.Concurrency, first.Priority = true, 1, 1
	second := singleSourceFixtureAccount()
	second.ID, second.Schedulable, second.Concurrency, second.Priority = 43, true, 1, 2
	second.Credentials["api_key"] = "synthetic-second-key"
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(first.Platform, first.Type, first.Credentials))
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(second.Platform, second.Type, second.Credentials))
	cfg := &config.Config{}
	cfg.Gateway.Scheduling.LoadBatchEnabled = true
	cfg.Gateway.OpenAIWS.LBTopK = 1
	cfg.Gateway.OpenAIWS.SchedulerScoreWeights.Priority = 1
	billing := &BillingService{}
	acquired := []int64{}
	gateway := &OpenAIGatewayService{cfg: cfg, accountRepo: schedulerTestOpenAIAccountRepo{accounts: []Account{*first, *second}},
		rateLimitService:   newOpenAIAdvancedSchedulerRateLimitService("false"),
		concurrencyService: NewConcurrencyService(schedulerTestConcurrencyCache{acquiredIDs: &acquired}), billingService: billing,
		resolver: NewModelPricingResolver(nil, billing)}
	fixture := &videoRelayAdmissionFixture{rejected: []int64{first.ID}}
	svc := NewVideoRelayService(fixture, gateway, nil)
	key := &APIKey{ID: 1, UserID: 1, Group: group, GroupID: &group.ID}
	input := VideoRelayRequest{Model: "public-edit", Prompt: "fixture", Seconds: 5, Resolution: "720p", Videos: []string{singleSourceFixtureURL}}
	budget := httputil.NewBodyMemoryBudget(1 << 20)
	ctx, release := httputil.WithRequestBodyMemoryBudget(context.Background(), budget)
	defer release()
	prepared, failure := PrepareVideoRelayAdmission(ctx, key, input, 1, nil)
	require.Nil(t, failure)
	baseline := budget.Snapshot().Used
	require.Positive(t, baseline)
	ginCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ginCtx.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil).WithContext(prepared)
	require.True(t, budget.SetLimit(baseline+videoRelayPayloadLimit-1))
	task, failure := svc.Submit(ginCtx, key, input)
	require.Nil(t, task)
	require.NotNil(t, failure)
	require.Equal(t, http.StatusServiceUnavailable, failure.Status)
	require.Equal(t, VideoRelayBufferBusyError().Message, failure.Message)
	require.Empty(t, fixture.attempts)
	require.Equal(t, baseline, budget.Snapshot().Used)

	// Precisely one extra manifest fits. The first account is rejected by the
	// existing Reserve decision; the next candidate must be able to reuse that
	// released reservation rather than accumulate the first one.
	require.True(t, budget.SetLimit(baseline+videoRelayPayloadLimit))
	task, failure = svc.Submit(ginCtx, key, input)
	require.Nil(t, failure)
	require.NotNil(t, task)
	require.Equal(t, []int64{first.ID, second.ID}, fixture.attempts)
	require.Equal(t, second.ID, task.AccountID)
	require.Equal(t, 1.0, task.TotalCost)
	require.Equal(t, 1.0, task.HoldAmount)
	require.Equal(t, 1.0, task.RateMultiplier)
	require.Nil(t, task.UpstreamCost)
	require.Equal(t, baseline, budget.Snapshot().Used)
	release()
	require.Zero(t, budget.Snapshot().Used)
}
