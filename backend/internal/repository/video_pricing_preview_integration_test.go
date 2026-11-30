//go:build integration && !red_old

package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type pricingPreviewFixtureTransport struct {
	service.HTTPUpstream
	calls int
}

func (f *pricingPreviewFixtureTransport) Do(_ *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	f.calls++
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"success":true,"group_ratio":{"default":1},"data":[{"model_name":"base","billing_mode":"per_request","quota_type":1,"model_price":0.8,"enable_groups":["default"]}]}`))}, nil
}

// Use the real existing account update/normalize/repository/comparison path.
// The public price is synthetic; preview itself must leave stored data alone.
func TestVideoPricingPreviewOriginalAccountSave(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 1)
	client := testEntClient(t)
	groups := NewAdminGroupRepository(client, integrationDB)
	accounts := NewAdminAccountRepository(client, integrationDB, nil)
	cfg := &config.Config{RunMode: config.RunModeStandard}
	svc := service.NewAdminService(cfg, nil, groups, accounts, NewProxyRepository(client, integrationDB), nil, nil, nil, nil, nil, nil, nil, nil, client, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	account, err := accounts.GetByID(ctx, task.AccountID)
	require.NoError(t, err)
	account.Credentials = map[string]any{
		"base_url": "https://pricing.example.com", "api_key": "fixture-only", "openai_capabilities": []string{"videos"},
		"model_mapping": map[string]any{"video-public": "base"},
		"openai_videos": map[string]any{
			"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 10, "default_seconds": 5, "allowed_seconds": []int{5, 10},
			"model_overrides": map[string]any{"base": map[string]any{"timing_note": "fixture timing"}},
		},
	}
	require.NoError(t, service.NormalizeOpenAIVideoRelayCredentials(account.Platform, account.Type, account.Credentials))
	require.NoError(t, accounts.Update(ctx, account))
	require.NoError(t, accounts.BindGroups(ctx, account.ID, []int64{task.GroupID}))
	g, err := groups.GetByID(ctx, task.GroupID)
	require.NoError(t, err)
	sale := 0.5
	g.ModelPricing = []service.ChannelModelPricing{{Platform: service.PlatformOpenAI, Models: []string{"video-public"}, BillingMode: service.BillingModeVideo, VideoRules: []service.VideoRelayPriceRule{{Resolution: "720p", MinSeconds: 5, MaxSeconds: 10, Unit: service.VideoRelayPricePerItem, Price: &sale}}}}
	require.NoError(t, groups.Update(ctx, g))
	transport := &pricingPreviewFixtureTransport{}
	priceService := service.NewAccountTestService(nil, nil, nil, nil, nil, transport, cfg, nil)
	previewHandler := admin.ProvideAccountHandler(cfg, svc, nil, nil, nil, nil, nil, nil, nil, priceService, nil, nil, nil, nil, nil, nil)
	saveHandler := admin.ProvideAccountHandler(cfg, svc, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	r := gin.New()
	r.POST("/api/v1/admin/accounts/video-pricing-preview", previewHandler.PreviewVideoPricing)
	r.PUT("/api/v1/admin/accounts/:id", saveHandler.Update)
	r.GET("/api/v1/admin/accounts/:id", saveHandler.GetByID)
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		var b []byte
		if body != nil {
			b, err = json.Marshal(body)
			require.NoError(t, err)
		}
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		return w
	}
	before, err := accounts.GetByID(ctx, account.ID)
	require.NoError(t, err)
	videoDraft := before.Credentials["openai_videos"].(map[string]any)
	overrides := videoDraft["model_overrides"].(map[string]any)
	overrides["base"].(map[string]any)["min_seconds"] = 4
	result := call(http.MethodPost, "/api/v1/admin/accounts/video-pricing-preview", map[string]any{
		"base_url": "https://pricing.example.com", "models": []string{"base"}, "conversion_factor": "1", "openai_videos": videoDraft,
	})
	require.Equal(t, http.StatusOK, result.Code, result.Body.String())
	var envelope struct {
		Data service.VideoPricingPreviewResult
	}
	require.NoError(t, json.Unmarshal(result.Body.Bytes(), &envelope))
	require.Len(t, envelope.Data.Rows, 1)
	require.Equal(t, 5, envelope.Data.Rows[0].Spec.MinSeconds)
	require.NotEmpty(t, envelope.Data.Rows[0].CostRules)
	require.Equal(t, 1, transport.calls)
	unchanged, err := accounts.GetByID(ctx, account.ID)
	require.NoError(t, err)
	unchangedRow := unchanged.Credentials["openai_videos"].(map[string]any)["model_overrides"].(map[string]any)["base"].(map[string]any)
	require.NotContains(t, unchangedRow, "cost_rules")
	require.NotContains(t, unchangedRow, "min_seconds")
	overrides["base"].(map[string]any)["cost_rules"] = envelope.Data.Rows[0].CostRules
	path := "/api/v1/admin/accounts/" + strconv.FormatInt(account.ID, 10)
	saved := call(http.MethodPut, path, map[string]any{"credentials": before.Credentials, "confirm_mixed_channel_risk": true})
	require.Equal(t, http.StatusOK, saved.Code, saved.Body.String())
	require.Contains(t, saved.Body.String(), "below_threshold")
	reopened, err := accounts.GetByID(ctx, account.ID)
	require.NoError(t, err)
	row := reopened.Credentials["openai_videos"].(map[string]any)["model_overrides"].(map[string]any)["base"].(map[string]any)
	require.EqualValues(t, 5, row["min_seconds"])
	require.Equal(t, "fixture timing", row["timing_note"])
	require.Equal(t, before.Credentials["model_mapping"], reopened.Credentials["model_mapping"])
	cost, err := reopened.EstimateVideoRelayAccountCost("base", "720p", 5)
	require.NoError(t, err)
	require.NotNil(t, cost)
	require.InDelta(t, 0.8, *cost, 1e-9)
	require.Equal(t, 1, transport.calls, "saving and reopening do not request another public preview")
}
