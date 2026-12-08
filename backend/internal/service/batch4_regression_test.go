//go:build unit

package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// These tests use pre-batch entry points; newly introduced helpers are tested
// separately so RED proves behavior rather than a missing symbol.

func TestBatch4PoolModelFailureSkipsDefaultCooldown(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusUnauthorized} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			repo := &modelNotFoundAccountRepoStub{}
			svc := &RateLimitService{accountRepo: repo}
			account := &Account{ID: 101, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Credentials: map[string]any{"pool_mode": true}}
			handled := svc.HandleUpstreamModelNotFound(context.Background(), account, "gpt-5.4", status,
				[]byte(`{"error":{"code":"model_not_found","message":"The model gpt-5.4 does not exist"}}`))
			require.True(t, handled, "unavailable model must fail over even for pool mode")
			require.Zero(t, repo.tempCalls)
			require.Empty(t, repo.modelRateLimitCalls, "pool mode must not receive the default cooldown")
		})
	}
}

func TestBatch4CapacityLongRetryAfterSwitches(t *testing.T) {
	for _, status := range []int{http.StatusServiceUnavailable, http.StatusTooManyRequests} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			err := newOpenAIUpstreamFailoverError(status, http.Header{"Retry-After": []string{"315"}},
				[]byte(`{"error":{"code":"server_is_overloaded","message":"Our servers are currently overloaded. Please try again later."}}`),
				"Our servers are currently overloaded. Please try again later.", false)
			require.True(t, err.RequestScopedTransient)
			require.False(t, err.RetryableOnSameAccount, "a 315s wait must not be retried every 8s on the same non-pool account")
		})
	}
}

func TestBatch4BridgeBoundParentAllowed(t *testing.T) {
	for _, budget := range []int64{0, 64 << 20} {
		for _, store := range []bool{true, false} {
			t.Run(fmt.Sprintf("budget=%d/store=%t", budget, store), func(t *testing.T) {
				beforeTurn := false
				frame := fmt.Sprintf(`{"type":"response.create","model":"gpt-5.1","store":%t,"previous_response_id":"resp_batch4_parent","input":[{"role":"user","content":"current"}]}`, store)
				observed := runBudgetedBridgeHistory(t, []string{frame}, bridgeHistoryTestResponses(
					bridgeReplayCompleted("resp_batch4_child", "["+bridgeHistoryTestMessage("msg_batch4", "answer")+"]")),
					bridgeHistoryTestOptions{budgetBytes: budget, makeHooks: func(s *OpenAIGatewayService, c *gin.Context, _ *httputil.BodyMemoryBudget) *OpenAIWSIngressHooks {
						err := s.getOpenAIWSStateStore().BindResponseAccount(context.Background(), getOpenAIGroupIDFromContext(c), "resp_batch4_parent", 9011, time.Hour)
						return &OpenAIWSIngressHooks{BeforeTurn: func(int) error { beforeTurn = true; return err }}
					}})
				require.True(t, beforeTurn, "admission hooks must precede the parent guard")
				if store {
					require.NoError(t, observed.err)
					require.NoError(t, observed.clientErr)
					requireBridgeHistoryCompleted(t, observed, "resp_batch4_child")
					require.Len(t, observed.bodies, 1, "a bound API key parent must reach the HTTP bridge")
					require.False(t, gjson.GetBytes(observed.bodies[0], "previous_response_id").Exists(), "official bridge removes prev; this is not reconstructed history")
					require.Contains(t, string(observed.bodies[0]), "current")
				} else {
					require.Error(t, observed.err)
					require.Empty(t, observed.bodies, "store:false may not use the cross-connection parent")
					require.Len(t, observed.events, 1)
					require.Equal(t, "previous_response_not_found", gjson.GetBytes(observed.events[0], "error.code").String())
				}
				requireBridgeHistoryTestReleased(t, observed)
			})
		}
	}
}

func TestBatch4StreamFailureRecordedOnce(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stream := strings.Join([]string{
		"event: response.created",
		`data: {"type":"response.created","response":{"id":"resp_bare_capacity"}}`,
		"",
		"event: response.output_text.delta",
		`data: {"type":"response.output_text.delta","delta":"partial"}`,
		"",
		"event: error",
		`data: {"type":"error","error":{"type":"invalid_request_error","message":"Selected model is at capacity. Please try a different model."},"sequence_number":2}`,
		"",
	}, "\n")

	tests := []struct {
		name             string
		passthrough      bool
		accountType      string
		wantsSynthesized bool
	}{
		{name: "native OAuth synthesizes terminal failure", accountType: AccountTypeOAuth, wantsSynthesized: true},
		{name: "passthrough OAuth synthesizes terminal failure", passthrough: true, accountType: AccountTypeOAuth, wantsSynthesized: true},
		// Native API-key responses forward the bare error. The pre-existing
		// passthrough path synthesizes response.failed for every OpenAI account.
		{name: "native API key records forwarded error", accountType: AccountTypeAPIKey},
		{name: "passthrough API key synthesizes terminal failure", passthrough: true, accountType: AccountTypeAPIKey, wantsSynthesized: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &OpenAIGatewayService{cfg: &config.Config{Gateway: config.GatewayConfig{MaxLineSize: defaultMaxLineSize}}}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(stream)),
				Header:     http.Header{"X-Request-Id": []string{"rid-bare-capacity-after-output"}},
			}
			account := &Account{ID: 42, Platform: PlatformOpenAI, Type: tt.accountType, Name: "codex-account"}

			var err error
			if tt.passthrough {
				_, err = svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, account, time.Now(), "gpt-5.6-terra", "gpt-5.6-terra")
			} else {
				_, err = svc.handleStreamingResponse(c.Request.Context(), resp, c, account, time.Now(), "gpt-5.6-terra", "gpt-5.6-terra")
			}

			require.Error(t, err)
			var failoverErr *UpstreamFailoverError
			require.False(t, errors.As(err, &failoverErr), "post-output failures must not fail over")
			body := rec.Body.String()
			require.Contains(t, body, "partial")
			if tt.wantsSynthesized {
				require.NotContains(t, body, "event: error")
				require.Equal(t, 1, strings.Count(body, "event: response.failed"))
			} else {
				require.Contains(t, body, "event: error")
				require.NotContains(t, body, "event: response.failed")
			}
			require.Contains(t, body, "Selected model is at capacity")

			rawEvents, ok := c.Get(OpsUpstreamErrorsKey)
			require.True(t, ok)
			events, ok := rawEvents.([]*OpsUpstreamErrorEvent)
			require.True(t, ok)
			require.Len(t, events, 1, "one post-output failure must produce exactly one ops record")
			event := events[0]
			require.Equal(t, "stream_failed_after_output", event.Kind)
			require.Equal(t, "rid-bare-capacity-after-output", event.UpstreamRequestID)
			require.Equal(t, int64(42), event.AccountID)
			require.Equal(t, http.StatusBadGateway, event.UpstreamStatusCode)
			require.Contains(t, event.Message, "Selected model is at capacity")
		})
	}
}

// helper 单测：只有降载码被改写，其余错误码（尤其 rate_limit_exceeded，客户端
// 依赖其原码解析重试延时）必须原样保留。

func TestBatch4ReasoningOnlyCompletedIsEmpty(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader(
			"data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_reasoning\",\"object\":\"response\",\"status\":\"in_progress\"}}\n\n" +
				"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_reasoning\",\"object\":\"response\",\"status\":\"completed\",\"output\":[{\"type\":\"reasoning\",\"id\":\"rs_1\",\"encrypted_content\":\"enc\"}],\"usage\":{\"input_tokens\":40,\"output_tokens\":9,\"total_tokens\":49,\"output_tokens_details\":{\"reasoning_tokens\":9}}}}\n\n",
		)),
	}}
	svc := newOpenAIImageGenerationControlTestService(upstream)
	c, recorder := newOpenAIImageGenerationControlTestContext(true, "codex_cli_rs/0.144.1")
	account := newOpenAIImageGenerationControlTestAccount()
	account.Extra = map[string]any{"openai_passthrough": true}

	body := []byte(`{
		"model":"gpt-5.6-sol",
		"stream":true,
		"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"continue"}]}]
	}`)

	_, err := svc.Forward(context.Background(), c, account, body)
	require.Error(t, err)
	var failoverErr *UpstreamFailoverError
	require.True(t, errors.As(err, &failoverErr), "reasoning-only completed must produce UpstreamFailoverError, got: %v", err)
	require.Equal(t, http.StatusBadGateway, failoverErr.StatusCode)
	require.Empty(t, recorder.Body.String(), "no empty success stream may reach the client")
}

// TestOpenAIResponsesReasoningWithMessageCompletedSucceeds ensures reasoning
// items followed by a message with text are a normal completion, not an empty
// turn (issue #8966 regression guard).

func TestBatch4GrokContextTooLargePreservesReason(t *testing.T) {
	const body = `{"code":"invalid-argument","error":"Failed to start sampling: [input_too_large] The prompt is too long for this model's context window (612345 tokens > 500000 tokens)"}`
	svc := &OpenAIGatewayService{accountRepo: &grokQuotaAccountRepo{}}
	account := &Account{ID: 482, Platform: PlatformGrok, Type: AccountTypeOAuth}
	c, rec := newOpenAIUpstreamErrorTestContext(t)
	resp := newOpenAIUpstreamErrorResponse(http.StatusBadRequest, body)
	_, err := svc.handleErrorResponse(context.Background(), resp, c, account, nil, "grok-4.6")
	require.Error(t, err)
	var failover *UpstreamFailoverError
	require.False(t, errors.As(err, &failover))
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Equal(t, "context_length_exceeded", gjson.Get(rec.Body.String(), "error.code").String())
	require.Contains(t, gjson.Get(rec.Body.String(), "error.message").String(), "612345 tokens > 500000 tokens")
	require.Equal(t, "500000", rec.Header().Get("x-grok-context-window"))
}

type batch4DiagnosisRepo struct {
	*mockAccountRepoForPlatform
	calls int
}

func (r *batch4DiagnosisRepo) ListModelAvailabilityCandidates(ctx context.Context, groupID *int64, platforms []string, includeGrouped bool) ([]Account, error) {
	r.calls++
	return r.mockAccountRepoForPlatform.ListModelAvailabilityCandidates(ctx, groupID, platforms, includeGrouped)
}

func TestBatch4DiagnosisReusesOnlySameGroup(t *testing.T) {
	groupID, otherGroup := int64(42), int64(43)
	repo := &batch4DiagnosisRepo{mockAccountRepoForPlatform: &mockAccountRepoForPlatform{
		accounts: []Account{{ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true,
			AccountGroups: []AccountGroup{{GroupID: groupID}}, Credentials: map[string]any{"model_mapping": map[string]any{"gpt-5": "gpt-5"}}}},
		accountsByID: map[int64]*Account{},
	}}
	svc := &OpenAIGatewayService{accountRepo: repo, cfg: testConfig()}
	first := svc.DiagnoseModelAvailabilityForPlatform(context.Background(), &groupID, "gpt-5.1-codex-mini", PlatformOpenAI)
	require.True(t, first.HasAccountsInPool)
	other := svc.DiagnoseModelAvailabilityForPlatform(context.Background(), &otherGroup, "gpt-5.1-codex-mini", PlatformOpenAI)
	require.False(t, other.HasAccountsInPool, "diagnosis cannot cross group boundaries")
	again := svc.DiagnoseModelAvailabilityForPlatform(context.Background(), &groupID, "gpt-5.1-codex-mini", PlatformOpenAI)
	require.Equal(t, first, again)
	require.Equal(t, 2, repo.calls, "the repeated group/model diagnosis must reuse its existing result")
}

func TestBatch4BridgeKnownEmptyHistory(t *testing.T) {
	for _, budget := range []int64{0, 64 << 20} {
		t.Run(fmt.Sprint(budget), func(t *testing.T) {
			observed := runBudgetedBridgeHistory(t, []string{
				`{"type":"response.create","model":"gpt-5.1","input":[]}`,
				`{"type":"response.create","model":"gpt-5.1","previous_response_id":"resp_empty","input":[{"role":"user","content":"continue"}]}`,
			}, bridgeHistoryTestResponses(bridgeReplayCompleted("resp_empty", "[]"), bridgeReplayCompleted("resp_next", "[]")), bridgeHistoryTestOptions{budgetBytes: budget})
			require.NoError(t, observed.err)
			require.NoError(t, observed.clientErr)
			requireBridgeHistoryCompleted(t, observed, "resp_empty", "resp_next")
			require.Len(t, observed.bodies, 2)
			requireBridgeHistoryTestReleased(t, observed)
		})
	}
}
