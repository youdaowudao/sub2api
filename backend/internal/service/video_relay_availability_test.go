//go:build unit

package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestVideoRelaySubmitAvailabilityClassification(t *testing.T) {
	for _, advanced := range []string{"false", "true"} {
		for _, loadBatch := range []bool{false, true} {
			for _, tc := range []struct {
				name, secondResolution string
				secondMinSeconds       int
				cooling                bool
				status                 int
			}{
				{"priced_cooling", "720p", 5, true, http.StatusServiceUnavailable},
				{"only_unpriced", "", 0, false, http.StatusBadRequest},
				{"unpriced_cooling", "480p", 5, true, http.StatusBadRequest},
				{"incompatible_cooling", "720p", 10, true, http.StatusBadRequest},
				{"priced_available", "720p", 5, false, http.StatusOK},
			} {
				t.Run(fmt.Sprintf("advanced=%s/load=%t/%s", advanced, loadBatch, tc.name), func(t *testing.T) {
					resetOpenAIAdvancedSchedulerSettingCacheForTest()
					defer resetOpenAIAdvancedSchedulerSettingCacheForTest()
					price := 0.1
					group := &Group{ID: 10, Platform: PlatformOpenAI, RateMultiplier: 1, VideoRateIndependent: true, VideoRateMultiplier: 1,
						ModelPricing: []ChannelModelPricing{{Models: []string{"public"}, BillingMode: BillingModeVideo,
							Intervals: []PricingInterval{{TierLabel: "720p", PerRequestPrice: &price}}}}}
					account := func(id int64, res string, minSeconds int) Account {
						a := fullRelayAccount(id)
						a.GroupIDs = []int64{group.ID}
						a.Priority = int(id)
						a.Credentials["model_mapping"] = map[string]any{"public": "base-video"}
						a.Credentials[OpenAIVideoRelayCredentialsKey] = map[string]any{"resolutions": []string{res}, "min_seconds": minSeconds, "max_seconds": 30, "default_seconds": minSeconds}
						return a
					}
					accounts := []Account{account(1, "480p", 5)}
					if tc.secondResolution != "" {
						second := account(2, tc.secondResolution, tc.secondMinSeconds)
						if tc.cooling {
							until := time.Now().Add(time.Hour)
							second.RateLimitResetAt = &until
						}
						accounts = append(accounts, second)
					}
					cfg := &config.Config{}
					cfg.Gateway.Scheduling.LoadBatchEnabled = loadBatch
					cfg.Gateway.OpenAIWS.LBTopK = 1
					cfg.Gateway.OpenAIWS.SchedulerScoreWeights.Priority = 1
					acquired := []int64{}
					billing := &BillingService{}
					gateway := &OpenAIGatewayService{cfg: cfg, accountRepo: schedulerTestOpenAIAccountRepo{accounts: accounts},
						rateLimitService:   newOpenAIAdvancedSchedulerRateLimitService(advanced),
						concurrencyService: NewConcurrencyService(schedulerTestConcurrencyCache{acquiredIDs: &acquired}),
						billingService:     billing, resolver: NewModelPricingResolver(nil, billing)}
					require.Equal(t, advanced == "true", gateway.isOpenAIAdvancedSchedulerEnabled(context.Background()))
					calls := 0
					gateway.httpUpstream = videoRelayTestTransport{request: func(*http.Request) { calls++ },
						client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
							t.Fatal("intake must not send upstream")
							return nil, nil
						})}}
					store := &videoRelayAdmissionFixture{}
					svc := NewVideoRelayService(store, gateway, nil)
					key := &APIKey{ID: 1, UserID: 1, Group: group, GroupID: &group.ID}
					c, _ := gin.CreateTestContext(httptest.NewRecorder())
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
					task, failure := svc.Submit(c, key, VideoRelayRequest{Model: "public", Prompt: "fixture", Seconds: 5})
					require.Zero(t, calls)
					require.Empty(t, acquired)
					if tc.status == http.StatusOK {
						require.Nil(t, failure)
						require.NotNil(t, task)
						require.Equal(t, []int64{2}, store.attempts)
						require.Equal(t, VideoRelayHeld, store.task.BillingState)
						require.NotEmpty(t, store.task.QueuedPayload)
						require.Equal(t, int64(2), task.AccountID)
						require.InDelta(t, 0.5, task.HoldAmount, 1e-8)
						require.Nil(t, task.SentAt)
						return
					}
					require.Nil(t, task)
					require.Empty(t, store.attempts, "rejection must precede reservation")
					require.Empty(t, store.task.TaskID)
					require.NotNil(t, failure)
					require.Equal(t, tc.status, failure.Status, failure.Message)
					if tc.status == http.StatusServiceUnavailable {
						require.Equal(t, "upstream_error", failure.Code)
						require.Contains(t, failure.Message, "暂时没有可用的视频线路，请稍后重试")
					} else {
						require.Equal(t, "invalid_request_error", failure.Code)
						require.Equal(t, VideoResolutionPriceMissingMessage, failure.Message)
					}
				})
			}
		}
	}
}
