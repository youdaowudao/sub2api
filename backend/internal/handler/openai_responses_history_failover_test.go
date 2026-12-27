//go:build unit && !red_old

package handler

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/model"
	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	historyFailureCode = "invalid_encrypted_content"
	historyFailure     = "event: response.failed\ndata: " + `{"type":"response.failed","response":{"id":"resp_failed","status":"failed","error":{"type":"invalid_request_error","code":"invalid_encrypted_content","param":"input[0]","message":"Cannot verify history from api.example.test for test-key","extra":"private-value"},"usage":{"input_tokens":123}}}` + "\n\n"
	historyInput       = `[{"type":"reasoning","encrypted_content":"sample-history"},{"role":"user","content":"hello"}]`
)

type historyUpstream struct {
	service.HTTPUpstream
	responses []*http.Response
	accounts  []int64
	bodies    [][]byte
}

func (u *historyUpstream) Do(req *http.Request, _ string, id int64, _ int) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	u.accounts = append(u.accounts, id)
	u.bodies = append(u.bodies, body)
	if len(u.accounts) > len(u.responses) {
		return nil, io.ErrUnexpectedEOF
	}
	return u.responses[len(u.accounts)-1], nil
}

func historySSE(frame string) *http.Response {
	return preContentSSEResponse(io.NopCloser(strings.NewReader(frame)))
}

func historyAccounts(count int, passthrough bool) openAIImagesFailoverAccountRepo {
	accounts := routeCapabilityTestAccounts(count)
	for i := range accounts {
		accounts[i].Concurrency = 1
		accounts[i].Extra = map[string]any{"openai_passthrough": passthrough}
		accounts[i].Credentials["pool_mode_retry_status_codes"] = []any{float64(http.StatusBadRequest)}
	}
	return openAIImagesFailoverAccountRepo{accounts: accounts}
}

func enableHistoryFailover(t *testing.T, h *OpenAIGatewayHandler) *service.SettingService {
	t.Helper()
	settings := service.NewSettingService(&contentModerationHandlerSettingRepo{}, h.cfg)
	stored, err := settings.GetAllSettings(t.Context())
	require.NoError(t, err)
	stored.OpenAIResponsesHistoryFailoverEnabled = true
	require.NoError(t, settings.UpdateSettings(t.Context(), stored))
	t.Cleanup(func() {
		stored.OpenAIResponsesHistoryFailoverEnabled = false
		require.NoError(t, settings.UpdateSettings(context.Background(), stored))
	})
	return settings
}

func newHistoryHandler(t *testing.T, upstream *historyUpstream, count, switches int, passthrough bool, rule *model.ErrorPassthroughRule) (*OpenAIGatewayHandler, *compatStreamUsageBillingRepo, *openAIWSUsageHandlerUsageLogRepoStub) {
	t.Helper()
	h, billing, usage := newNativeHTTP2RecoveryHandler(t, historyAccounts(count, passthrough), upstream, switches, rule)
	enableHistoryFailover(t, h)
	return h, billing, usage
}

func TestOpenAIResponsesHistoryFailover(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, stream := range []bool{false, true} {
			for _, tc := range []struct {
				name                         string
				accounts, switches, failures int
				success                      bool
			}{
				{"second_success", 2, 3, 1, true},
				{"third_success", 3, 3, 2, true},
				{"only_account", 1, 3, 1, false},
				{"no_candidate", 3, 3, 3, false},
				{"limit", 3, 1, 2, false},
			} {
				t.Run(fmt.Sprintf("pass=%t/stream=%t/%s", passthrough, stream, tc.name), func(t *testing.T) {
					upstream := &historyUpstream{}
					var want []int64
					for i := 0; i < tc.failures; i++ {
						upstream.responses = append(upstream.responses, historySSE(preContentHandlerCreated+historyFailure))
						want = append(want, int64(i+1))
					}
					if tc.success {
						upstream.responses = append(upstream.responses, historySSE(preContentHandlerSuccess))
						want = append(want, int64(tc.failures+1))
					}
					h, billing, usage := newHistoryHandler(t, upstream, tc.accounts, tc.switches, passthrough, nil)
					// The settings save also refreshes the scheduler configuration.
					service.EnableOpenAIAdvancedSchedulerStickyWeightedForTest(t)
					h.cfg.Gateway.OpenAIWS.SchedulerScoreWeights.Priority = 1
					h.cfg.Gateway.OpenAIWS.LBTopK = 1
					h.cfg.Gateway.LogUpstreamErrorBody = true
					c, rec := newOpenAIResponsesFailoverTestContext(t, nil)
					prepareNativeHTTP2RecoveryAuth(c)
					c.Request.Body = io.NopCloser(strings.NewReader(fmt.Sprintf(`{"model":"gpt-5.4","stream":%t,"input":%s}`, stream, historyInput)))
					c.Header("Vary", "Origin")
					upstream.responses[0].Header.Set("X-Request-Id", "failed-attempt")
					upstream.responses[0].Header.Set("X-Codex-Turn-State", "failed-turn")
					h.Responses(c)

					require.Equal(t, "Origin", rec.Header().Get("Vary"))
					require.NotContains(t, rec.Header().Get("X-Request-Id"), "failed-attempt")
					require.Empty(t, rec.Header().Get("X-Codex-Turn-State"))
					require.Equal(t, want, upstream.accounts)
					for _, id := range want[:tc.failures] {
						rate, hasTTFT := h.gatewayService.OpenAIAccountRuntimeStatsForTest(id)
						require.Zero(t, rate)
						require.False(t, hasTTFT)
					}
					for _, body := range upstream.bodies {
						require.Equal(t, "sample-history", gjson.GetBytes(body, "input.0.encrypted_content").String())
						require.Equal(t, "hello", gjson.GetBytes(body, "input.1.content").String())
					}
					events := nativeHTTP2RecoveryEvents(t, c)
					require.Len(t, events, tc.failures)
					for i, event := range events {
						require.Equal(t, want[i], event.AccountID)
						require.Equal(t, "request_compatibility", event.Stage)
						require.Equal(t, "request", event.Scope)
						require.Equal(t, historyFailureCode, event.Reason)
						require.Equal(t, 400, event.UpstreamStatusCode)
						require.NotContains(t, event.Detail, "private-value")
						require.NotContains(t, event.Message, "test-key")
					}
					out := rec.Body.String()
					require.NotContains(t, out, "resp_failed")
					require.NotContains(t, out, "api.example.test")
					require.NotContains(t, out, "test-key")
					require.NotContains(t, out, "private-value")
					billing.mu.Lock()
					defer billing.mu.Unlock()
					if !tc.success {
						require.Zero(t, h.gatewayService.SnapshotOpenAIAccountSchedulerMetrics().RuntimeStatsAccountCount)
						require.Equal(t, http.StatusBadRequest, rec.Code)
						require.Contains(t, rec.Header().Get("Content-Type"), "application/json")
						require.True(t, gjson.Valid(out))
						require.Equal(t, historyFailureCode, gjson.Get(out, "error.code").Str)
						require.Equal(t, "input[0]", gjson.Get(out, "error.param").Str)
						require.Equal(t, "invalid_request_error", gjson.Get(out, "error.type").Str)
						require.Contains(t, gjson.Get(out, "error.message").Str, "Cannot verify history")
						require.Empty(t, billing.commands)
						require.Empty(t, usage.created)
						return
					}
					require.Equal(t, http.StatusOK, rec.Code)
					require.EqualValues(t, 1, h.gatewayService.SnapshotOpenAIAccountSchedulerMetrics().RuntimeStatsAccountCount)
					require.Contains(t, out, "resp_pc")
					require.Contains(t, out, "answer from second account")
					require.NotContains(t, out, historyFailureCode)
					require.NotContains(t, out, "response.failed")
					require.Len(t, billing.commands, 1)
					require.Equal(t, want[len(want)-1], billing.commands[0].AccountID)
					require.Equal(t, 3, billing.commands[0].InputTokens)
					require.Equal(t, 4, billing.commands[0].OutputTokens)
					require.Positive(t, billing.commands[0].BalanceCost)
					require.Len(t, usage.created, 1)
					log := <-usage.created
					require.Equal(t, billing.commands[0].AccountID, log.AccountID)
					require.Equal(t, 3, log.InputTokens)
					require.Equal(t, 4, log.OutputTokens)
				})
			}
		}
	}
}

func TestOpenAIResponsesHistoryFailoverBoundaries(t *testing.T) {
	const plain = `"input":"hello"`
	for _, tc := range []struct {
		name, input, failure string
		wantSwitch           bool
	}{
		{"null_conversation", `"conversation":null,"input":"hello"`, historyFailure, true},
		{"conversation", `"conversation":{"id":"conv_a"},"input":"hello"`, historyFailure, false},
		{"previous_response_id", `"previous_response_id":"resp_a","messages":[{"role":"user","content":"hello"}]`, historyFailure, false},
		{"remote_item", `"input":[{"type":"item_reference","id":"item_a"}]`, historyFailure, false},
		{"partial_pair", `"input":[{"type":"function_call","call_id":"a","name":"read","arguments":"{}"},{"type":"function_call_output","call_id":"b","output":"x"}]`, historyFailure, false},
		{"complete_pair", `"input":[{"type":"function_call","call_id":"a","name":"read","arguments":"{}"},{"type":"function_call_output","call_id":"a","output":"x"}]`, historyFailure, true},
		{"tool_role_orphan", `"input":[{"role":"tool","tool_call_id":"orphan","content":"x"}]`, historyFailure, false},
		{"legacy_orphan", `"messages":[{"role":"tool","tool_call_id":"orphan","content":"x"}]`, historyFailure, false},
		{"legacy_pair", `"messages":[{"role":"assistant","tool_calls":[{"id":"a","type":"function","function":{"name":"read","arguments":"{}"}}]},{"role":"tool","tool_call_id":"a","content":"x"}]`, historyFailure, true},
		{"bare_error", plain, `data: {"type":"error","error":{"code":"invalid_encrypted_content","message":"bad history"}}` + "\n\n", false},
		{"paired_error", plain, `data: {"type":"error","error":{"code":"invalid_encrypted_content","message":"bad history"}}` + "\n\n" + historyFailure, false},
		{"other_code", plain, strings.Replace(historyFailure, historyFailureCode, "invalid_value", 1), false},
		{"only_message", plain, `data: {"type":"response.failed","error":{"type":"invalid_request_error","message":"invalid_encrypted_content"}}` + "\n\n", false},
		{"safety", plain, strings.Replace(historyFailure, "Cannot verify history", "Rejected by safety policy", 1), false},
		{"cyber_text", plain, strings.Replace(historyFailure, "Cannot verify history", "This request has been flagged for potentially high-risk cyber activity.", 1), false},
		{"context", plain, strings.Replace(historyFailure, "Cannot verify history", "Exceeded maximum context length", 1), false},
		{"outer_permission", plain, `data: {"type":"response.failed","error":{"type":"permission_error","code":"invalid_encrypted_content"},"response":{"error":{"type":"invalid_request_error","code":"invalid_encrypted_content"}}}` + "\n\n", false},
		{"inner_permission", plain, `data: {"type":"response.failed","error":{"type":"invalid_request_error","code":"invalid_encrypted_content"},"response":{"error":{"type":"permission_error","code":"invalid_encrypted_content"}}}` + "\n\n", false},
		{"existing_failover", plain, strings.Replace(historyFailure, historyFailureCode, "rate_limit_exceeded", 1), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := &historyUpstream{responses: []*http.Response{historySSE(tc.failure), historySSE(preContentHandlerSuccess)}}
			h, _, _ := newHistoryHandler(t, upstream, 2, 1, false, nil)
			c, rec := newOpenAIResponsesFailoverTestContext(t, nil)
			prepareNativeHTTP2RecoveryAuth(c)
			if tc.name == "previous_response_id" {
				require.NoError(t, h.gatewayService.BindOpenAIHTTPResponseOwner(c.Request.Context(), 3131, "resp_a", 100, 99))
			}
			c.Request.Body = io.NopCloser(strings.NewReader(`{"model":"gpt-5.4","stream":true,` + tc.input + "}"))
			h.Responses(c)
			if tc.name == "previous_response_id" {
				require.Len(t, upstream.bodies, 1)
				require.False(t, gjson.GetBytes(upstream.bodies[0], "previous_response_id").Exists())
			}
			if tc.wantSwitch {
				require.Equal(t, []int64{1, 2}, upstream.accounts)
				require.Contains(t, rec.Body.String(), "resp_pc")
			} else {
				require.Equal(t, []int64{1}, upstream.accounts)
				if tc.name == "bare_error" || tc.name == "paired_error" {
					require.Contains(t, rec.Body.String(), `"type":"error"`)
				} else {
					require.Contains(t, rec.Body.String(), "response.failed")
				}
				require.NotContains(t, rec.Body.String(), "resp_pc")
			}
		})
	}
}

func TestOpenAIResponsesHistoryFailoverCommitted(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, prefix := range []string{"queue", "heartbeat", "text"} {
			t.Run(fmt.Sprintf("pass=%t/%s", passthrough, prefix), func(t *testing.T) {
				upstream := &historyUpstream{responses: []*http.Response{historySSE(historyFailure)}}
				h, _, _ := newHistoryHandler(t, upstream, 2, 1, passthrough, nil)
				c, rec := newOpenAIResponsesFailoverTestContext(t, nil)
				prepareNativeHTTP2RecoveryAuth(c)
				c.Request.Body = io.NopCloser(strings.NewReader(`{"model":"gpt-5.4","stream":true,"input":"hello"}`))
				switch prefix {
				case "queue":
					c.Header("Content-Type", "text/event-stream")
					n, err := c.Writer.WriteString(":\n\n")
					require.NoError(t, err)
					recordGatewayStreamHeartbeat(c, n)
				case "heartbeat":
					h.cfg.Gateway.StreamKeepaliveInterval = 1
					upstream.responses[0] = preContentStallThenFail(historyFailure)
				case "text":
					upstream.responses[0] = historySSE(nativeHTTP2OutputFrame + historyFailure)
				}
				h.Responses(c)
				require.Equal(t, []int64{1}, upstream.accounts)
				require.Equal(t, http.StatusOK, rec.Code)
				require.Contains(t, rec.Body.String(), historyFailureCode)
				require.Contains(t, rec.Body.String(), "response.failed")
				require.Equal(t, 1, strings.Count(rec.Body.String(), historyFailureCode))
				if prefix == "heartbeat" {
					if passthrough {
						require.Contains(t, rec.Body.String(), ": keepalive\n\n")
					} else {
						require.Contains(t, rec.Body.String(), ":\n\n")
					}
				}
				if prefix == "text" {
					require.Contains(t, rec.Body.String(), "committed text")
				}
			})
		}
	}
}

func TestOpenAIResponsesHistoryFailoverRule(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusUnprocessableEntity} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			rule := newBodyLimitPassthroughRule(status, "configured history message")
			rule.ErrorCodes = []int{http.StatusBadRequest}
			rule.Keywords = []string{historyFailureCode}
			rule.MatchMode = model.MatchModeAll
			rule.SkipMonitoring = true
			upstream := &historyUpstream{responses: []*http.Response{historySSE(historyFailure), historySSE(historyFailure)}}
			h, _, _ := newHistoryHandler(t, upstream, 2, 1, true, rule)
			c, rec := newOpenAIResponsesFailoverTestContext(t, nil)
			prepareNativeHTTP2RecoveryAuth(c)
			h.Responses(c)
			require.Equal(t, []int64{1, 2}, upstream.accounts)
			require.Equal(t, status, rec.Code)
			require.Equal(t, "configured history message", gjson.Get(rec.Body.String(), "error.message").Str)
			events := nativeHTTP2RecoveryEvents(t, c)
			require.Len(t, events, 2)
			require.True(t, events[0].SkipMonitoring)
			require.True(t, events[1].SkipMonitoring)
		})
	}
}

func TestOpenAIResponsesHistoryFailoverQueuedHTTP400(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		t.Run(fmt.Sprint(passthrough), func(t *testing.T) {
			real400 := &http.Response{
				StatusCode: http.StatusBadRequest,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"error":{"type":"invalid_request_error","code":"invalid_value","message":"bad input"}}`)),
			}
			upstream := &historyUpstream{responses: []*http.Response{historySSE(historyFailure), real400}}
			cache := &helperConcurrencyCacheStub{accountSeq: []bool{true, false, false, false, true}}
			repo := historyAccounts(2, passthrough)
			delete(repo.accounts[1].Credentials, "pool_mode_retry_status_codes")
			h, _, _ := newResponsesRecoveryHandler(t, repo, upstream, 1, nil, service.NewConcurrencyService(cache))
			enableHistoryFailover(t, h)
			h.cfg.Gateway.Scheduling.FallbackWaitTimeout = 2 * time.Second
			h.cfg.Gateway.Scheduling.FallbackMaxWaiting = 1
			h.concurrencyHelper.pingInterval = time.Millisecond
			c, rec := newOpenAIResponsesFailoverTestContext(t, nil)
			prepareNativeHTTP2RecoveryAuth(c)
			c.Request.Body = io.NopCloser(strings.NewReader(`{"model":"gpt-5.4","stream":true,"input":"hello"}`))
			h.Responses(c)
			require.Equal(t, []int64{1, 2}, upstream.accounts)
			require.Equal(t, 5, cache.accountAcquireCalls)
			require.Equal(t, 2, cache.accountReleaseCalls)
			require.Equal(t, http.StatusBadRequest, rec.Code)
			require.Contains(t, rec.Header().Get("Content-Type"), "application/json")
			require.True(t, gjson.Valid(rec.Body.String()))
			require.NotContains(t, rec.Body.String(), historyFailureCode)
		})
	}
}

func TestOpenAIResponsesHistoryFailoverAfterExistingFailure(t *testing.T) {
	first := `data: {"type":"response.failed","response":{"error":{"type":"server_error","code":"server_error","message":"upstream processing failed"}}}` + "\n\n"
	upstream := &historyUpstream{responses: []*http.Response{historySSE(first), historySSE(historyFailure)}}
	rule := newBodyLimitPassthroughRule(http.StatusOK, "hidden")
	rule.ErrorCodes = []int{http.StatusBadRequest}
	rule.Keywords = []string{historyFailureCode}
	rule.MatchMode = model.MatchModeAll
	rule.SkipMonitoring = true
	h, _, _ := newHistoryHandler(t, upstream, 2, 1, false, rule)
	c, rec := newOpenAIResponsesFailoverTestContext(t, nil)
	prepareNativeHTTP2RecoveryAuth(c)
	h.Responses(c)
	require.Equal(t, []int64{1, 2}, upstream.accounts)
	require.Equal(t, http.StatusBadGateway, rec.Code)
	require.NotContains(t, rec.Body.String(), historyFailureCode)
	events := nativeHTTP2RecoveryEvents(t, c)
	require.Len(t, events, 2)
	require.Equal(t, historyFailureCode, events[1].Reason)
	require.True(t, events[1].SkipMonitoring)
	require.False(t, shouldSkipFinalOpsFailure(c))
}

func TestOpenAIResponsesHistoryFailoverMonitoring(t *testing.T) {
	for _, tc := range []struct {
		name, second string
		wantLogs     int64
	}{
		{"visible_final", strings.Replace(historyFailure, historyFailureCode, "invalid_value", 1), 1},
		{"hidden_final", historyFailure, 0},
		{"hidden_recovered", preContentHandlerSuccess, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupOpsErrorLogTestQueue(t, 2)
			t.Cleanup(func() { resetOpsErrorLoggerStateForTest(t) })
			rule := newBodyLimitPassthroughRule(http.StatusUnprocessableEntity, "hidden")
			rule.ErrorCodes = []int{http.StatusBadRequest}
			rule.Keywords = []string{historyFailureCode}
			rule.MatchMode = model.MatchModeAll
			rule.SkipMonitoring = true
			upstream := &historyUpstream{responses: []*http.Response{historySSE(historyFailure), historySSE(tc.second)}}
			h, _, _ := newHistoryHandler(t, upstream, 2, 1, false, rule)
			ops := service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			router := gin.New()
			router.Use(OpsErrorLoggerMiddleware(ops))
			router.POST("/v1/responses", func(c *gin.Context) {
				prepareNativeHTTP2RecoveryAuth(c)
				h.Responses(c)
				require.True(t, nativeHTTP2RecoveryEvents(t, c)[0].SkipMonitoring)
			})
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-5.4","stream":true,"input":"hello"}`))
			req.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(rec, req)
			require.Equal(t, []int64{1, 2}, upstream.accounts)
			require.Equal(t, tc.wantLogs, OpsErrorLogQueueLength())
			switch tc.name {
			case "visible_final":
				require.Contains(t, rec.Body.String(), "invalid_value")
				entry := (<-opsErrorLogQueue).entry
				require.Equal(t, http.StatusBadRequest, entry.StatusCode)
				require.Contains(t, entry.ErrorBody, "invalid_value")
			case "hidden_final":
				require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
				require.Contains(t, rec.Body.String(), "hidden")
			case "hidden_recovered":
				require.Contains(t, rec.Body.String(), "resp_pc")
			}
		})
	}
}

func TestOpenAIResponsesHistoryFailoverMonitoringAfterSameAccountRetry(t *testing.T) {
	for _, code := range []string{historyFailureCode, "invalid_compaction_state"} {
		t.Run(code, func(t *testing.T) {
			first := &http.Response{
				StatusCode: http.StatusBadGateway, Header: make(http.Header),
				Body: io.NopCloser(strings.NewReader(`{"error":{"type":"server_error","message":"bad gateway"}}`)),
			}
			second := historySSE(historyFailure)
			if code == "invalid_compaction_state" {
				second = &http.Response{StatusCode: http.StatusBadRequest, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(compactionFailureBody))}
			}
			upstream := &historyUpstream{responses: []*http.Response{first, second}}
			repo := historyAccounts(1, false)
			repo.accounts[0].Credentials["pool_mode_retry_status_codes"] = []any{float64(http.StatusBadGateway)}
			repo.accounts[0].Credentials["pool_mode_retry_count"] = float64(1)
			rule := newBodyLimitPassthroughRule(http.StatusBadGateway, "hidden gateway failure")
			rule.ErrorCodes = []int{http.StatusBadGateway}
			rule.SkipMonitoring = true
			h, _, _ := newNativeHTTP2RecoveryHandler(t, repo, upstream, 1, rule)
			enableHistoryFailover(t, h)

			setupOpsErrorLogTestQueue(t, 2)
			t.Cleanup(func() { resetOpsErrorLoggerStateForTest(t) })
			ops := service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			router := gin.New()
			router.Use(OpsErrorLoggerMiddleware(ops))
			router.POST("/v1/responses", func(c *gin.Context) {
				prepareNativeHTTP2RecoveryAuth(c)
				h.Responses(c)
				events := nativeHTTP2RecoveryEvents(t, c)
				require.Len(t, events, 2)
				require.True(t, events[0].SkipMonitoring)
				require.Equal(t, code, events[1].Reason)
				require.False(t, events[1].SkipMonitoring)
			})
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-5.4","stream":false,"input":"hello"}`))
			req.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(rec, req)
			require.Equal(t, []int64{1, 1}, upstream.accounts)
			require.Equal(t, http.StatusBadRequest, rec.Code)
			require.Equal(t, code, gjson.Get(rec.Body.String(), "error.code").Str)
			require.Equal(t, int64(1), OpsErrorLogQueueLength())
			entry := (<-opsErrorLogQueue).entry
			require.Equal(t, http.StatusBadRequest, entry.StatusCode)
			require.Equal(t, code, gjson.Get(entry.ErrorBody, "error.code").Str)
			require.Equal(t, "request", entry.ErrorPhase)
			require.NotNil(t, entry.AccountID)
			require.EqualValues(t, 1, *entry.AccountID)
		})
	}
}

func TestOpenAIResponsesHistoryFailoverSaveWithoutRestart(t *testing.T) {
	upstream := &historyUpstream{responses: []*http.Response{historySSE(historyFailure), historySSE(preContentHandlerSuccess), historySSE(historyFailure)}}
	h, _, _ := newNativeHTTP2RecoveryHandler(t, historyAccounts(2, false), upstream, 1, nil)
	settings := enableHistoryFailover(t, h)
	c, rec := newOpenAIResponsesFailoverTestContext(t, nil)
	prepareNativeHTTP2RecoveryAuth(c)
	h.Responses(c)
	require.Equal(t, []int64{1, 2}, upstream.accounts)
	require.Equal(t, http.StatusOK, rec.Code)
	stored, err := settings.GetAllSettings(t.Context())
	require.NoError(t, err)
	require.True(t, stored.OpenAIResponsesHistoryFailoverEnabled)
	stored.OpenAIResponsesHistoryFailoverEnabled = false
	require.NoError(t, settings.UpdateSettings(t.Context(), stored))
	c, rec = newOpenAIResponsesFailoverTestContext(t, nil)
	prepareNativeHTTP2RecoveryAuth(c)
	h.Responses(c)
	require.Equal(t, []int64{1, 2, 1}, upstream.accounts)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Equal(t, historyFailureCode, gjson.Get(rec.Body.String(), "error.code").Str)
}

func TestOpenAIResponsesHistoryFailoverPairedFrames(t *testing.T) {
	const bare = `data: {"type":"error","error":{"code":"invalid_encrypted_content","message":"bad history"}}` + "\n\n"
	const denied = `data: {"type":"error","error":{"type":"permission_error","message":"forbidden"}}` + "\n\n"
	for _, tc := range []struct {
		name, frames     string
		stream, switched bool
	}{
		{"passthrough_bare", bare, true, false},
		{"passthrough_pair", bare + historyFailure, true, true},
		{"passthrough_permission", denied + historyFailure, true, false},
		{"buffered_permission", denied + historyFailure, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := &historyUpstream{responses: []*http.Response{historySSE(tc.frames), historySSE(preContentHandlerSuccess)}}
			h, _, _ := newHistoryHandler(t, upstream, 2, 1, true, nil)
			c, rec := newOpenAIResponsesFailoverTestContext(t, nil)
			prepareNativeHTTP2RecoveryAuth(c)
			c.Request.Body = io.NopCloser(strings.NewReader(fmt.Sprintf(`{"model":"gpt-5.4","stream":%t,"input":"hello"}`, tc.stream)))
			h.Responses(c)
			if tc.switched {
				require.Equal(t, []int64{1, 2}, upstream.accounts)
				require.Contains(t, rec.Body.String(), "resp_pc")
			} else {
				require.Equal(t, []int64{1}, upstream.accounts)
				require.Contains(t, rec.Body.String(), historyFailureCode)
			}
		})
	}
}

const compactionFailureBody = `{"error":{"type":"invalid_request_error","code":"invalid_compaction_state","message":"Cannot read compaction state","extra":"private-value"}}`

func TestResponsesCompactionHistoryAfterExistingFailure(t *testing.T) {
	for _, withRule := range []bool{false, true} {
		t.Run(fmt.Sprintf("rule=%t", withRule), func(t *testing.T) {
			upstream := &historyUpstream{responses: []*http.Response{
				{StatusCode: http.StatusBadGateway, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":{"type":"server_error","message":"bad gateway"}}`))},
				{StatusCode: http.StatusBadRequest, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(compactionFailureBody))},
			}}
			var rule *model.ErrorPassthroughRule
			if withRule {
				rule = newBodyLimitPassthroughRule(http.StatusUnprocessableEntity, "configured history message")
				rule.ErrorCodes = []int{http.StatusBadRequest}
				rule.Keywords = []string{"invalid_compaction_state"}
				rule.MatchMode = model.MatchModeAll
			}
			h, _, _ := newHistoryHandler(t, upstream, 2, 1, false, rule)
			c, rec := newOpenAIResponsesFailoverTestContext(t, nil)
			prepareNativeHTTP2RecoveryAuth(c)
			h.Responses(c)
			require.Equal(t, []int64{1, 2}, upstream.accounts)
			if withRule {
				require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
				require.Equal(t, "configured history message", gjson.Get(rec.Body.String(), "error.message").Str)
			} else {
				require.Equal(t, http.StatusBadRequest, rec.Code)
				require.Equal(t, "invalid_compaction_state", gjson.Get(rec.Body.String(), "error.code").Str)
			}
		})
	}
}

func TestResponsesCompactionHistoryRule(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", stream), func(t *testing.T) {
			rule := newBodyLimitPassthroughRule(http.StatusUnprocessableEntity, "configured history message")
			rule.ErrorCodes = []int{http.StatusBadRequest}
			rule.Keywords = []string{"private-value"}
			rule.MatchMode = model.MatchModeAll
			rule.SkipMonitoring = true
			rejection := &http.Response{StatusCode: http.StatusBadRequest, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(compactionFailureBody))}
			if stream {
				frame := strings.TrimPrefix(compactionFailureBody, "{")
				rejection = historySSE("data: " + `{"type":"response.failed",` + frame + "\n\n")
			}
			u := &historyUpstream{responses: []*http.Response{rejection}}
			repo := historyAccounts(1, false)
			delete(repo.accounts[0].Credentials, "pool_mode_retry_status_codes")
			h, _, _ := newNativeHTTP2RecoveryHandler(t, repo, u, 1, rule)
			enableHistoryFailover(t, h)
			c, rec := newOpenAIResponsesFailoverTestContext(t, nil)
			prepareNativeHTTP2RecoveryAuth(c)
			if stream {
				c.Request.Body = io.NopCloser(strings.NewReader(`{"model":"gpt-5.4","stream":true,"input":"hello"}`))
			}
			h.Responses(c)
			require.Equal(t, []int64{1}, u.accounts)
			require.Equal(t, 422, rec.Code)
			require.Equal(t, "configured history message", gjson.Get(rec.Body.String(), "error.message").Str)
			require.NotContains(t, rec.Body.String(), "private-value")
			events := nativeHTTP2RecoveryEvents(t, c)
			require.Len(t, events, 1)
			require.True(t, events[0].SkipMonitoring)
			require.NotContains(t, events[0].Detail, "private-value")
		})
	}
}

func TestResponsesCompactionHistoryRulePassthrough(t *testing.T) {
	// The rule sees the top-level error and the SSE semantic status, while
	// the default client envelope prefers response.error and returns 400.
	const frame = `{"type":"response.failed","error":{"type":"bad_request_error","code":"invalid_compaction_state","message":"outer history rejection","extra":"rule-marker"},"response":{"status":"failed","error":{"type":"bad_request_error","code":"invalid_compaction_state","message":"inner history rejection"}}}`
	for _, live := range []bool{false, true} {
		t.Run(fmt.Sprintf("live=%t", live), func(t *testing.T) {
			rule := newBodyLimitPassthroughRule(http.StatusUnprocessableEntity, "unused")
			rule.PassthroughCode = true
			rule.PassthroughBody = true
			rule.ErrorCodes = []int{http.StatusBadGateway}
			rule.Keywords = []string{"rule-marker"}
			rule.MatchMode = model.MatchModeAll
			u := &historyUpstream{responses: []*http.Response{historySSE("data: " + frame + "\n\n")}}
			h, _, _ := newHistoryHandler(t, u, 1, 1, false, rule)
			c, rec := newOpenAIResponsesFailoverTestContext(t, nil)
			prepareNativeHTTP2RecoveryAuth(c)
			c.Request.Body = io.NopCloser(strings.NewReader(fmt.Sprintf(`{"model":"gpt-5.4","stream":%t,"input":"hello"}`, live)))
			h.Responses(c)
			require.Equal(t, []int64{1}, u.accounts)
			require.Equal(t, http.StatusBadGateway, rec.Code)
			require.Equal(t, "outer history rejection", gjson.Get(rec.Body.String(), "error.message").Str)
			require.NotContains(t, rec.Body.String(), "rule-marker")
			require.NotContains(t, rec.Body.String(), "inner history rejection")
		})
	}
}

func TestResponsesCompactionHistory(t *testing.T) {
	for _, tc := range []struct {
		name                                                                   string
		streamError, passthrough, disabled, anchored, exhausted, live, written bool
	}{
		{name: "http"},
		{name: "safety_400"},
		{name: "exhausted", exhausted: true},
		{name: "disabled", disabled: true},
		{name: "anchored", anchored: true},
		{name: "passthrough", passthrough: true},
		{name: "stream", streamError: true},
		{name: "sse", streamError: true, live: true},
		{name: "sse_passthrough", streamError: true, live: true, passthrough: true},
		{name: "sse_committed", streamError: true, live: true, written: true},
		{name: "queue", streamError: true, live: true, written: true},
		{name: "queue_passthrough", streamError: true, live: true, written: true, passthrough: true},
		{name: "output_code_only", streamError: true, live: true, written: true},
		{name: "output_code_only_passthrough", streamError: true, live: true, written: true, passthrough: true},
		{name: "stream_exhausted", streamError: true, exhausted: true},
		{name: "stream_disabled", streamError: true, disabled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failure := func() *http.Response {
				if tc.name == "safety_400" {
					return &http.Response{StatusCode: http.StatusBadRequest, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"message":"rejected by the safety system","error":{"type":"invalid_request_error","code":"invalid_compaction_state"}}`))}
				}
				if tc.streamError {
					frame := strings.Replace(historyFailure, historyFailureCode, "invalid_compaction_state", 1)
					if strings.HasPrefix(tc.name, "output_code_only") {
						frame = "data: " + `{"type":"response.failed","response":{"status":"failed","error":{"code":"invalid_compaction_state","message":"bad history"}}}` + "\n\n"
					}
					if tc.written && !strings.HasPrefix(tc.name, "queue") {
						frame = nativeHTTP2OutputFrame + frame
					}
					return historySSE(frame)
				}
				return &http.Response{StatusCode: 400, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(compactionFailureBody))}
			}
			u := &historyUpstream{responses: []*http.Response{failure(), historySSE(preContentHandlerSuccess)}}
			if tc.exhausted {
				u.responses[1] = failure()
			}
			repo := historyAccounts(2, tc.passthrough)
			for i := range repo.accounts {
				delete(repo.accounts[i].Credentials, "pool_mode_retry_status_codes")
			}
			h, billing, usage := newNativeHTTP2RecoveryHandler(t, repo, u, 1, nil)
			settings := enableHistoryFailover(t, h)
			service.EnableOpenAIAdvancedSchedulerStickyWeightedForTest(t)
			h.cfg.Gateway.OpenAIWS.SchedulerScoreWeights.Priority = 1
			h.cfg.Gateway.OpenAIWS.LBTopK = 1
			if tc.disabled {
				stored, err := settings.GetAllSettings(t.Context())
				require.NoError(t, err)
				stored.OpenAIResponsesHistoryFailoverEnabled = false
				require.NoError(t, settings.UpdateSettings(t.Context(), stored))
			}
			c, rec := newOpenAIResponsesFailoverTestContext(t, nil)
			prepareNativeHTTP2RecoveryAuth(c)
			body := `{"model":"gpt-5.4","input":[{"type":"compaction","encrypted_content":"sample-state"},{"role":"user","content":"hello"}]}`
			if tc.anchored {
				body = `{"model":"gpt-5.4","input":[{"type":"item_reference","id":"item_external"}]}`
			}
			if tc.live {
				body = strings.Replace(body, "{", `{"stream":true,`, 1)
			}
			c.Request.Body = io.NopCloser(strings.NewReader(body))
			if strings.HasPrefix(tc.name, "queue") {
				c.Header("Content-Type", "text/event-stream")
				n, err := c.Writer.WriteString(":\n\n")
				require.NoError(t, err)
				recordGatewayStreamHeartbeat(c, n)
			}
			h.Responses(c)
			if tc.name == "safety_400" {
				require.Equal(t, []int64{1}, u.accounts)
				require.Equal(t, http.StatusBadRequest, rec.Code)
				require.NotNil(t, service.GetOpsOpenAISafety(c))
				return
			}
			if tc.anchored || tc.disabled || (tc.passthrough && !tc.streamError) || tc.written {
				if tc.written {
					if strings.HasPrefix(tc.name, "output_code_only") {
						require.False(t, service.IsOpsRequestScopedError(c))
						require.EqualValues(t, 1, h.gatewayService.SnapshotOpenAIAccountSchedulerMetrics().RuntimeStatsAccountCount)
					} else {
						require.True(t, service.IsOpsRequestScopedError(c))
						require.Zero(t, h.gatewayService.SnapshotOpenAIAccountSchedulerMetrics().RuntimeStatsAccountCount)
					}
					require.Contains(t, rec.Body.String(), "response.failed")
					require.Contains(t, rec.Body.String(), "invalid_compaction_state")
				}
				require.Equal(t, []int64{1}, u.accounts)
				if tc.written && !strings.HasPrefix(tc.name, "queue") {
					require.Contains(t, rec.Body.String(), "committed text")
					require.NotContains(t, rec.Body.String(), "response.completed")
				} else {
					require.NotContains(t, rec.Body.String(), "resp_pc")
				}
				return
			}
			require.Equal(t, []int64{1, 2}, u.accounts)
			for _, request := range u.bodies {
				require.Equal(t, "sample-state", gjson.GetBytes(request, "input.0.encrypted_content").String())
			}
			events := nativeHTTP2RecoveryEvents(t, c)
			require.NotEmpty(t, events)
			require.Equal(t, "invalid_compaction_state", events[0].Reason)
			require.Equal(t, "request", events[0].Scope)
			require.NotContains(t, rec.Body.String(), "private-value")
			billing.mu.Lock()
			defer billing.mu.Unlock()
			if tc.exhausted {
				require.Equal(t, http.StatusBadRequest, rec.Code)
				require.Equal(t, "invalid_compaction_state", gjson.Get(rec.Body.String(), "error.code").String())
				require.Empty(t, billing.commands)
				require.Empty(t, usage.created)
				return
			}
			require.Equal(t, http.StatusOK, rec.Code)
			require.Contains(t, rec.Body.String(), "resp_pc")
			require.NotContains(t, rec.Body.String(), "invalid_compaction_state")
			require.Len(t, billing.commands, 1)
			require.EqualValues(t, 2, billing.commands[0].AccountID)
			require.Len(t, usage.created, 1)
		})
	}
}

func TestWSBridgeCompactionHistory(t *testing.T) {
	for _, tc := range []struct {
		name            string
		exhaust, second bool
		retryAt         int
	}{
		{name: "switch"}, {name: "exhausted", exhaust: true}, {name: "second_turn", second: true},
		{name: "busy_replacement", exhaust: true},
		{name: "second_after_429", second: true, retryAt: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			enableHistoryFailover(t, &OpenAIGatewayHandler{cfg: &config.Config{}})
			const frame = `{"type":"response.create","model":"gpt-5.4","input":[{"type":"compaction","encrypted_content":"sample-state"}]}`
			var slots *concurrencyCacheMock
			if tc.name == "busy_replacement" {
				slots = &concurrencyCacheMock{
					acquireIngressLeaseFn: func(context.Context, int64, int, string) (bool, error) { return true, nil },
					acquireUserSlotFn:     func(context.Context, int64, int, string) (bool, error) { return true, nil },
					acquireAccountSlotFn:  func(_ context.Context, id int64, _ int, _ string) (bool, error) { return id == 9901, nil },
				}
			}
			var ops *service.OpsService
			if !tc.second {
				setupOpsErrorLogTestQueue(t, 3)
				t.Cleanup(func() { resetOpsErrorLoggerStateForTest(t) })
				ops = service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			}
			fixture := openAIResponsesWSUsageLogCase{
				firstPayload: frame, secondPayload: frame, ingressMode: service.OpenAIWSIngressModeHTTPBridge,
				opsLogger:         ops,
				bridgeConcurrency: slots,
				accountVariants: func(a service.Account) []service.Account {
					b := a
					b.ID++
					b.Priority = a.Priority + 1
					if tc.retryAt > 0 {
						third := b
						third.ID++
						third.Priority++
						return []service.Account{a, b, third}
					}
					return []service.Account{a, b}
				},
				bridgeErrorProbe: true, bridgeProbeFollowup: tc.second, standardBridgeRetryAt: tc.retryAt,
				bridgeServe: func(w http.ResponseWriter, _ *http.Request, attempt int32) {
					if tc.exhaust || (attempt == 1) != tc.second {
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(400)
						_, _ = io.WriteString(w, compactionFailureBody)
						return
					}
					_, _ = io.WriteString(w, wsMeteredErrorEvent(`{"type":"response.completed","response":{"id":"resp_compaction_ok","model":"gpt-5.4","usage":{"input_tokens":2,"output_tokens":1}}}`))
				},
			}
			billing := &compatStreamUsageBillingRepo{}
			if tc.name == "switch" {
				// Simple mode records usage without billing. Exercise the standard settlement path.
				repo := newWSGroupPricingAPIKeyRepoStub(1)
				repo.apiKey.User.Balance = 100
				fixture.standardMode = true
				fixture.standardInflight = true
				fixture.apiKeyService = newWSGroupPricingAPIKeyService(repo)
				fixture.apiKeyCredential = wsGroupPricingKey
				fixture.standardBillingCache = &wsLogicalTurnReservationProbe{preOutputRecoveryBillingCache: &preOutputRecoveryBillingCache{newHandlerInflightCache(100)}}
				fixture.standardBillingRepo = billing
				fixture.bridgeExpectedLogs = 1
			}
			got := runOpenAIResponsesWebSocketUsageLogCase(t, fixture)
			wantAttempts := 2
			if slots != nil {
				wantAttempts = 1
			}
			if tc.retryAt > 0 {
				wantAttempts++
			}
			require.Len(t, got.upstreamPayloads, wantAttempts)
			for _, body := range got.upstreamPayloads {
				require.Equal(t, "sample-state", gjson.GetBytes(body, "input.0.encrypted_content").String())
			}
			require.NotEmpty(t, got.clientEvents)
			last := got.clientEvents[len(got.clientEvents)-1]
			if tc.exhaust {
				require.Len(t, got.clientEvents, 1)
				require.Equal(t, "error", gjson.GetBytes(last, "type").String())
				require.EqualValues(t, 400, gjson.GetBytes(last, "status").Int())
				require.Equal(t, "invalid_compaction_state", gjson.GetBytes(last, "error.code").String())
				require.Equal(t, "invalid_request_error", gjson.GetBytes(last, "error.type").String())
				require.Equal(t, "Cannot read compaction state", gjson.GetBytes(last, "error.message").String())
				require.NotContains(t, string(last), "private-value")
				require.Equal(t, coderws.StatusNormalClosure, got.closeStatus)
				require.Empty(t, got.logs)
				if slots != nil {
					require.Equal(t, int64(1), OpsErrorLogQueueLength())
					terminal := (<-opsErrorLogQueue).entry
					require.Equal(t, http.StatusBadRequest, terminal.StatusCode)
					require.NotNil(t, terminal.AccountID)
					require.EqualValues(t, 9901, *terminal.AccountID)
					return
				}
				require.Equal(t, int64(2), OpsErrorLogQueueLength())
				terminal := (<-opsErrorLogQueue).entry
				require.Equal(t, http.StatusBadRequest, terminal.StatusCode)
				require.Equal(t, "request", terminal.ErrorPhase)
				require.Equal(t, "invalid_compaction_state", gjson.Get(terminal.ErrorBody, "error.code").Str)
				require.NotNil(t, terminal.AccountID)
				require.EqualValues(t, 9902, *terminal.AccountID)
				require.Nil(t, terminal.UpstreamErrorsJSON)
			} else if tc.second {
				require.Equal(t, "error", gjson.GetBytes(last, "type").String())
			} else {
				require.False(t, wsMeteredErrorHasEvent(got.clientEvents, "error"))
				require.Equal(t, "resp_compaction_ok", gjson.GetBytes(last, "response.id").String())
				require.Len(t, got.logs, 1)
				require.EqualValues(t, 9902, got.logs[0].AccountID)
				billing.mu.Lock()
				defer billing.mu.Unlock()
				require.Len(t, billing.commands, 1)
				require.Equal(t, got.logs[0].AccountID, billing.commands[0].AccountID)
			}
			if !tc.second {
				require.Len(t, opsErrorLogQueue, 1)
				recovered := (<-opsErrorLogQueue).entry
				require.Equal(t, http.StatusSwitchingProtocols, recovered.StatusCode)
				require.Equal(t, "upstream", recovered.ErrorPhase)
				require.NotNil(t, recovered.AccountID)
				require.EqualValues(t, 9901, *recovered.AccountID)
				require.NotNil(t, recovered.UpstreamErrorsJSON)
				events, err := service.ParseOpsUpstreamErrors(*recovered.UpstreamErrorsJSON)
				require.NoError(t, err)
				require.Len(t, events, 1)
				require.EqualValues(t, 9901, events[0].AccountID)
				require.Equal(t, "invalid_compaction_state", events[0].Reason)
			}
		})
	}
}
