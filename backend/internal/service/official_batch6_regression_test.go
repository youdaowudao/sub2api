//go:build unit

package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// These regressions deliberately use APIs present on the old main baseline.
// New platform/configuration tests live separately and cannot stand in for RED.
func TestOfficialBatch6TaggedPricingUsesIdentifiedBase(t *testing.T) {
	catalog := &PricingService{pricingData: map[string]*LiteLLMModelPricing{
		"metered-model": {InputCostPerToken: 2e-6, OutputCostPerToken: 5e-6},
	}}
	svc := NewBillingService(&config.Config{}, catalog)
	base, err := svc.GetModelPricing("metered-model")
	require.NoError(t, err)
	tagged, err := svc.GetModelPricing("metered-model:tenant")
	require.NoError(t, err)
	require.Equal(t, base.InputPricePerToken, tagged.InputPricePerToken)
	require.Equal(t, base.OutputPricePerToken, tagged.OutputPricePerToken)
}

func TestOfficialBatch6MiniMaxM4TokenPrice(t *testing.T) {
	svc := NewBillingService(&config.Config{}, nil)
	price, err := svc.GetModelPricing("MiniMax-M4")
	require.NoError(t, err)
	require.InDelta(t, 0.80e-6, price.InputPricePerToken, 1e-12)
	require.InDelta(t, 3.10e-6, price.OutputPricePerToken, 1e-12)
	require.InDelta(t, 0.05e-6, price.CacheReadPricePerToken, 1e-12)
}

func TestOfficialBatch6GLM54KeepsExplicitLow(t *testing.T) {
	body := []byte(`{"model":"glm-5.4","messages":[],"reasoning_effort":"low"}`)
	got, changed := NormalizeGLMOpenAIReasoningEffort(body, "glm-5.4")
	require.False(t, changed)
	require.Equal(t, body, got)
}

func TestOfficialBatch6ImagesRejectMalformedImageInput(t *testing.T) {
	body := []byte(`{"model":"gpt-image-2.6-flare","prompt":"edit","images":[{"file_id":"file-1"}]}`)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(string(body)))
	c.Request.Header.Set("Content-Type", "application/json")
	_, err := (&OpenAIGatewayService{}).ParseOpenAIImagesRequest(c, body)
	require.Error(t, err, "invalid image input must not silently become text-only generation")
}

type batch6RetryDeadlineRepo struct {
	AccountRepository
	resetAt time.Time
}

func (r *batch6RetryDeadlineRepo) SetRateLimited(_ context.Context, _ int64, resetAt time.Time) error {
	r.resetAt = resetAt
	return nil
}

func TestOfficialBatch6AntigravityHonorsRetryAfter(t *testing.T) {
	repo := &batch6RetryDeadlineRepo{}
	svc := &AntigravityGatewayService{accountRepo: repo}
	account := &Account{ID: 1, Platform: PlatformAntigravity, Type: AccountTypeOAuth}
	start := time.Now()
	svc.handleUpstreamError(context.Background(), "[test]", account, http.StatusTooManyRequests,
		http.Header{"Retry-After": []string{"120"}}, []byte(`{"error":{"message":"busy"}}`), "", 0, "", false)
	require.WithinDuration(t, start.Add(120*time.Second), repo.resetAt, time.Second)
}

func TestOfficialBatch6ExpiredAccessTokenDoesNotRequireReauth(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(server.Close)
	oldURLs, oldAvailability := antigravity.BaseURLs, antigravity.DefaultURLAvailability
	antigravity.BaseURLs = []string{server.URL, server.URL}
	antigravity.DefaultURLAvailability = antigravity.NewURLAvailability(time.Minute)
	t.Cleanup(func() { antigravity.BaseURLs, antigravity.DefaultURLAvailability = oldURLs, oldAvailability })
	t.Setenv("GATEWAY_ANTIGRAVITY_FORWARD_BASE_URL", "")
	svc := &AccountUsageService{cache: NewUsageCache(), antigravityQuotaFetcher: NewAntigravityQuotaFetcher(nil, &config.Config{})}
	account := &Account{ID: 1, Platform: PlatformAntigravity, Type: AccountTypeOAuth, Status: StatusActive,
		Credentials: map[string]any{"access_token": "synthetic-expired", "refresh_token": "synthetic-refresh", "expires_at": time.Now().Add(-time.Hour).Unix()}}
	usage, err := svc.GetUsageForAccount(context.Background(), account)
	require.NoError(t, err)
	require.Equal(t, "access_token_expired", usage.ErrorCode)
	require.False(t, usage.NeedsReauth, "a refreshable expired access token is not a rejected refresh token")
}
