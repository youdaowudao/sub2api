//go:build unit

package handler

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Use the existing SettingsService and Forward entry points so RED can run on
// the old code without any new symbols or configuration fields.
const tpmRecoverySettingKey = "openai_native_tpm_stream_recovery_enabled"
const nativeTPMStart = "data: " + `{"type":"response.created","sequence_number":0,"response":{"id":"resp_tpm","object":"response","model":"gpt-5.4","status":"in_progress","output":[]}}` + "\n\n" +
	"data: " + `{"type":"response.output_item.added","sequence_number":1,"output_index":0,"item":{"id":"msg_tpm","type":"message","role":"assistant","status":"in_progress","content":[]}}` + "\n\n" +
	"data: " + `{"type":"response.output_text.delta","sequence_number":2,"item_id":"msg_tpm","output_index":0,"content_index":0,"delta":"committed text"}` + "\n\n"
const nativeTPMError = "event: error\ndata: " + `{"type":"error","sequence_number":3,"error":{"type":"tokens","code":"rate_limit_exceeded","message":"Rate limit reached on tokens per min (TPM). Please try again in 20ms."}}` + "\n\n"
const nativeTPMContinue = "event: response.output_text.delta\ndata: " + `{"type":"response.output_text.delta","sequence_number":4,"item_id":"msg_tpm","output_index":0,"content_index":0,"delta":" continued text"}` + "\n\n" +
	"data: " + `{"type":"response.output_item.done","sequence_number":5,"output_index":0,"item":{"id":"msg_tpm","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"committed text continued text"}]}}` + "\n\n" +
	"data: " + `{"type":"response.completed","sequence_number":6,"response":{"id":"resp_tpm","object":"response","model":"gpt-5.4","status":"completed","output":[{"id":"msg_tpm","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"committed text continued text"}]}],"usage":{"input_tokens":3,"output_tokens":4,"total_tokens":7}}}` + "\n\n"

func newNativeTPMRecoveryHandler(t *testing.T, enabled bool, upstream service.HTTPUpstream) (*OpenAIGatewayHandler, *compatStreamUsageBillingRepo, *openAIWSUsageHandlerUsageLogRepoStub) {
	t.Helper()
	cfg := &config.Config{RunMode: config.RunModeStandard}
	cfg.Default.RateMultiplier = 1
	cfg.Gateway.MaxAccountSwitches = 1
	settingsRepo := &wechatOAuthSettingRepoStub{values: map[string]string{tpmRecoverySettingKey: "false"}}
	if enabled {
		settingsRepo.values[tpmRecoverySettingKey] = "true"
	}
	settings := service.NewSettingService(settingsRepo, cfg)
	// Refresh the existing process-wide forwarding cache through the existing
	// public setting API, independently of other handler fixtures.
	stored, err := settings.GetAllSettings(context.Background())
	require.NoError(t, err)
	require.NoError(t, settings.UpdateSettings(context.Background(), stored))
	t.Cleanup(func() {
		settingsRepo.values[tpmRecoverySettingKey] = "true"
		reset, err := settings.GetAllSettings(context.Background())
		require.NoError(t, err)
		require.NoError(t, settings.UpdateSettings(context.Background(), reset))
	})

	usageRepo := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 4)}
	billingRepo := &compatStreamUsageBillingRepo{}
	billingCache := service.NewBillingCacheService(&preOutputRecoveryBillingCache{newHandlerInflightCache(100)}, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)
	gateway := service.NewOpenAIGatewayService(
		openAIImagesFailoverAccountRepo{accounts: routeCapabilityTestAccounts(2)}, usageRepo, billingRepo, nil, nil, nil, nil, cfg, nil, nil,
		service.NewBillingService(cfg, nil), nil, billingCache, upstream,
		&service.DeferredService{}, nil, nil, nil, nil, nil, settings, nil,
	)
	return NewOpenAIGatewayHandler(gateway, service.NewConcurrencyService(nil), billingCache,
		service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg), nil, nil, nil, nil, cfg), billingRepo, usageRepo
}

func TestOpenAIResponsesTPMRecovery(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Run("same_response_progress", func(t *testing.T) {
		upstream := &preContentFailoverUpstream{respond: func(call int) (*http.Response, error) {
			require.Equal(t, 1, call)
			return preContentSSEResponse(io.NopCloser(strings.NewReader(nativeTPMStart + nativeTPMError + nativeTPMContinue))), nil
		}}
		h, billing, usage := newNativeTPMRecoveryHandler(t, true, upstream)
		c, rec := newOpenAIResponsesFailoverTestContext(t, nil)
		prepareNativeHTTP2RecoveryAuth(c)
		c.Request.Body = io.NopCloser(strings.NewReader(`{"model":"gpt-5.4","stream":true,"input":"hello"}`))
		h.Responses(c)
		require.Equal(t, []int64{1}, upstream.hits)
		require.Equal(t, http.StatusOK, rec.Code)
		require.NotContains(t, rec.Body.String(), "rate_limit_exceeded")
		require.Contains(t, rec.Body.String(), `"delta":" continued text"`)
		require.Contains(t, rec.Body.String(), "response.completed")
		_, exists := c.Get(service.OpsUpstreamErrorsKey)
		require.False(t, exists)
		billing.mu.Lock()
		defer billing.mu.Unlock()
		require.Len(t, billing.commands, 1)
		require.Len(t, usage.created, 1)
	})
}

func TestOpenAIResponsesTPMAttribution(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name           string
		errorFrame     string
		enabled        bool
		noVisibleError bool
	}{
		{name: "bare_terminal", errorFrame: nativeTPMError},
		{name: "enabled_terminal", errorFrame: nativeTPMError, enabled: true},
		{name: "no_visible_after_metadata", errorFrame: nativeTPMError + `data: {"type":"response.metadata","sequence_number":4}` + "\n\n", enabled: true, noVisibleError: true},
		{name: "multiple_data", errorFrame: strings.TrimSuffix(strings.TrimPrefix(nativeTPMError, "event: error\n"), "\n") + `data: {"type":"response.metadata","sequence_number":4}` + "\n\n"},
		{name: "following_completed_same_frame", errorFrame: strings.TrimSuffix(strings.TrimPrefix(nativeTPMError, "event: error\n"), "\n") + `data: {"type":"response.completed","sequence_number":4,"response":{"id":"resp_tpm","status":"completed","usage":{"input_tokens":3,"output_tokens":4}}}` + "\n\n"},
		{name: "long_data_only", errorFrame: strings.TrimPrefix(strings.Replace(nativeTPMError, "20ms.", strings.Repeat("x", 20*1024), 1), "event: error\n")},
		{name: "long_event_header", errorFrame: strings.Replace(nativeTPMError, "20ms.", strings.Repeat("x", 20*1024), 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupOpsErrorLogTestQueue(t, 4)
			repo := &ingressRejectOpsRepo{}
			ops := service.NewOpsService(repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			upstream := &preContentFailoverUpstream{respond: func(call int) (*http.Response, error) {
				require.Equal(t, 1, call)
				return preContentSSEResponse(io.NopCloser(strings.NewReader(nativeTPMStart + tc.errorFrame))), nil
			}}
			h, billing, usage := newNativeTPMRecoveryHandler(t, tc.enabled, upstream)
			router := gin.New()
			router.Use(OpsErrorLoggerMiddleware(ops))
			router.POST("/v1/responses", func(c *gin.Context) {
				prepareNativeHTTP2RecoveryAuth(c)
				h.Responses(c)
				events := nativeHTTP2RecoveryEvents(t, c)
				require.Len(t, events, 1)
				require.EqualValues(t, 1, events[0].AccountID)
				require.Equal(t, http.StatusTooManyRequests, events[0].UpstreamStatusCode)
			})
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-5.4","stream":true,"input":"hello"}`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, []int64{1}, upstream.hits)
			require.Equal(t, http.StatusOK, rec.Code)
			if tc.noVisibleError {
				require.NotContains(t, rec.Body.String(), "rate_limit_exceeded")
				require.Contains(t, rec.Body.String(), "response.metadata")
			} else {
				require.Contains(t, rec.Body.String(), "rate_limit_exceeded")
			}
			if tc.name == "bare_terminal" {
				require.Contains(t, rec.Body.String(), nativeTPMError)
				require.NotContains(t, rec.Body.String(), "response.completed")
			}
			require.EqualValues(t, 1, OpsErrorLogQueueLength())
			job := <-opsErrorLogQueue
			flushOpsErrorLogBatch([]opsErrorLogJob{job})
			require.Len(t, repo.entries, 1)
			logs := repo.entries
			require.Equal(t, "upstream", logs[0].ErrorPhase)
			require.Equal(t, "provider", logs[0].ErrorOwner)
			require.Equal(t, "upstream_http", logs[0].ErrorSource)
			require.Equal(t, http.StatusTooManyRequests, logs[0].StatusCode)
			require.NotNil(t, logs[0].UpstreamErrorsJSON)
			events, err := service.ParseOpsUpstreamErrors(*logs[0].UpstreamErrorsJSON)
			require.NoError(t, err)
			require.Len(t, events, 1)
			billing.mu.Lock()
			defer billing.mu.Unlock()
			require.Empty(t, billing.commands)
			require.Empty(t, usage.created)
		})
	}
}
