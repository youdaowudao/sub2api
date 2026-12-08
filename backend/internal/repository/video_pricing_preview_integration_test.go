//go:build integration && !red_old

package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type pricingPreviewFixtureTransport struct {
	service.HTTPUpstream
	calls int
}

func (f *pricingPreviewFixtureTransport) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	f.calls++
	if req.URL.Host != "pricing.example.com" || req.URL.Path != "/api/pricing" || req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" {
		return nil, fmt.Errorf("unexpected public preview route or credentials")
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"success":true,"group_ratio":{"default":1},"data":[{"model_name":"base","billing_mode":"video_multi","quota_type":1,"video_pricing":{"per_request":0.8,"ref_video_per_second":0},"enable_groups":["default"]}]}`))}, nil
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
	svc := service.NewAdminService(cfg, nil, groups, accounts, NewProxyRepository(client, integrationDB), nil, nil, nil, nil, nil, nil, nil, nil, client, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	account, err := accounts.GetByID(ctx, task.AccountID)
	require.NoError(t, err)
	otherPrice := 0.2
	account.Credentials = map[string]any{
		"base_url": "https://pricing.example.com", "api_key": "fixture-only", "openai_capabilities": []string{"videos"},
		"model_mapping": map[string]any{"video-public": "base", "other-public": "other"},
		"openai_videos": map[string]any{
			"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 10, "default_seconds": 5, "allowed_seconds": []int{5, 10},
			"model_overrides": map[string]any{"base": map[string]any{"timing_note": "fixture timing"}, "other": map[string]any{"timing_note": "unselected fixture", "cost_rules": []service.VideoRelayPriceRule{{Resolution: "720p", MinSeconds: 5, MaxSeconds: 10, Unit: service.VideoRelayPricePerItem, Price: &otherPrice}}}},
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
	otherBefore, err := json.Marshal(overrides["other"])
	require.NoError(t, err)
	overrides["base"].(map[string]any)["min_seconds"] = 4
	previewDraft := maps.Clone(videoDraft)
	previewDraft["model_overrides"] = map[string]any{"base": overrides["base"]}
	result := call(http.MethodPost, "/api/v1/admin/accounts/video-pricing-preview", map[string]any{
		"base_url": "https://pricing.example.com", "models": []string{"base"}, "conversion_factor": "1", "openai_videos": previewDraft,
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
	rulesExpected, err := json.Marshal(envelope.Data.Rows[0].CostRules)
	require.NoError(t, err)
	rulesActual, err := json.Marshal(row["cost_rules"])
	require.NoError(t, err)
	require.JSONEq(t, string(rulesExpected), string(rulesActual))
	otherAfter, err := json.Marshal(reopened.Credentials["openai_videos"].(map[string]any)["model_overrides"].(map[string]any)["other"])
	require.NoError(t, err)
	require.JSONEq(t, string(otherBefore), string(otherAfter))
	savedCredentials, err := json.Marshal(reopened.Credentials)
	require.NoError(t, err)
	reopened.Credentials["openai_videos"].(map[string]any)["resolutions"] = []string{"invalid-resolution"}
	badSave := call(http.MethodPut, path, map[string]any{"credentials": reopened.Credentials, "confirm_mixed_channel_risk": true})
	require.Equal(t, 400, badSave.Code, badSave.Body.String())
	reopened, err = accounts.GetByID(ctx, account.ID)
	require.NoError(t, err)
	afterBadSave, err := json.Marshal(reopened.Credentials)
	require.NoError(t, err)
	require.JSONEq(t, string(savedCredentials), string(afterBadSave))
	require.Equal(t, before.Credentials["model_mapping"], reopened.Credentials["model_mapping"])
	cost, err := reopened.EstimateVideoRelayAccountCost("base", "720p", 5)
	require.NoError(t, err)
	require.NotNil(t, cost)
	require.InDelta(t, 0.8, *cost, 1e-9)
	require.Equal(t, 1, transport.calls, "saving and reopening do not request another public preview")
	scoped := gin.New()
	policy := adminaccess.Policy{Rules: []adminaccess.Rule{{GroupIDs: []int64{task.GroupID}, AccountTypes: []string{"apikey"}, Platforms: []string{"openai"}, Permissions: []string{"accounts.config.read", "accounts.video_cost.preview", "accounts.videos.write"}}}}
	scoped.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{Policy: policy}))
		c.Next()
	})
	scoped.GET("/api/v1/admin/accounts/:id", saveHandler.ScopedAdminKeyAccounts, saveHandler.GetByID)
	scoped.PUT("/api/v1/admin/accounts/:id", saveHandler.ScopedAdminKeyAccounts, saveHandler.Update)
	scoped.POST("/api/v1/admin/accounts/video-pricing-preview", previewHandler.ScopedAdminKeyAccounts, previewHandler.PreviewVideoPricing)
	detail := scopedConfigHTTPRequest(scoped, "GET", path, "")
	require.Equal(t, 200, detail.Code, detail.Body.String())
	var responseDetail struct {
		Data struct {
			Credentials map[string]json.RawMessage `json:"credentials"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(detail.Body.Bytes(), &responseDetail))
	storedVideo, err := json.Marshal(reopened.Credentials["openai_videos"])
	require.NoError(t, err)
	require.JSONEq(t, string(storedVideo), string(responseDetail.Data.Credentials["openai_videos"]), "complete actual saved configuration read back")
	require.NotContains(t, detail.Body.String(), "fixture-only")
	require.NotContains(t, detail.Body.String(), "pricing.example.com")
	preview := scopedConfigHTTPRequest(scoped, "POST", "/api/v1/admin/accounts/video-pricing-preview", fmt.Sprintf(`{"account_id":%d,"models":["base"],"conversion_factor":"1","upstream_group":"default"}`, account.ID))
	require.Equal(t, 200, preview.Code, preview.Body.String())
	require.Equal(t, 2, transport.calls)
	var scopedEnvelope struct {
		Data service.VideoPricingPreviewResult
	}
	require.NoError(t, json.Unmarshal(preview.Body.Bytes(), &scopedEnvelope))
	require.Len(t, scopedEnvelope.Data.Rows, 1)
	require.NotNil(t, scopedEnvelope.Data.UpstreamReferenceVideoPrices)
	scopedRow := scopedEnvelope.Data.Rows[0]
	require.Equal(t, "unchanged", scopedRow.Reason, "already applied costs are not proposed a second time")
	require.Empty(t, scopedRow.CostRules)
	scopedRules, err := json.Marshal(scopedRow.OldCostRules)
	require.NoError(t, err)
	require.JSONEq(t, string(rulesExpected), string(scopedRules))
	require.NotEmpty(t, scopedRow.Segments)
	for _, segment := range scopedRow.Segments {
		require.Equal(t, "0", (*scopedEnvelope.Data.UpstreamReferenceVideoPrices)[segment.FinalModel][segment.Resolution])
		require.Equal(t, "unchanged", segment.Reason)
		require.NotNil(t, segment.Price)
		require.InDelta(t, 0.8, *segment.Price, 1e-9)
	}
	denied := scopedConfigHTTPRequest(scoped, "POST", "/api/v1/admin/accounts/video-pricing-preview", fmt.Sprintf(`{"account_id":%d,"models":["base"],"conversion_factor":"1","upstream_group":"default","base_url":"https://invalid.example"}`, account.ID))
	require.Equal(t, 400, denied.Code)
	require.Equal(t, 2, transport.calls)
	previewPath := "/api/v1/admin/accounts/video-pricing-preview"
	unknown := scopedConfigHTTPRequest(scoped, "POST", previewPath, fmt.Sprintf(`{"account_id":%d,"models":["unconfigured"],"conversion_factor":"1","upstream_group":"default"}`, account.ID))
	require.Equal(t, 400, unknown.Code)
	validBody := fmt.Sprintf(`{"account_id":%d,"models":["base"],"conversion_factor":"1","upstream_group":"default"}`, account.ID)
	policy.Rules[0].GroupIDs = []int64{task.GroupID + 999999}
	require.Equal(t, 404, scopedConfigHTTPRequest(scoped, "POST", previewPath, validBody).Code)
	policy.Rules[0].GroupIDs = []int64{task.GroupID}
	policy.Rules[0].Permissions = []string{"accounts.config.read"}
	require.Equal(t, 403, scopedConfigHTTPRequest(scoped, "POST", previewPath, validBody).Code)
	policy.Rules[0].Permissions = []string{"accounts.video_cost.preview"}
	require.Equal(t, 404, scopedConfigHTTPRequest(scoped, "GET", path, "").Code)
	require.Equal(t, 403, scopedConfigHTTPRequest(scoped, "PUT", path, `{"video_settings_patch":{"enabled":false}}`).Code)
	require.Equal(t, 200, scopedConfigHTTPRequest(scoped, "POST", previewPath, validBody).Code)
	require.Equal(t, 3, transport.calls, "only explicit authorized previews reach upstream")
	final, err := accounts.GetByID(ctx, account.ID)
	require.NoError(t, err)
	finalCredentials, err := json.Marshal(final.Credentials)
	require.NoError(t, err)
	require.JSONEq(t, string(savedCredentials), string(finalCredentials), "previews and denied writes leave configuration intact")
}
