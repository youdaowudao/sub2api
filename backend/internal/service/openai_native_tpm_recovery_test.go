//go:build !red_old

package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const recoveryCreated = `{"type":"response.created","sequence_number":0,"response":{"id":"resp_a","status":"in_progress"}}`
const recoveryOutput = `{"type":"response.output_text.delta","sequence_number":1,"item_id":"item_a","delta":"first"}`
const recoveryError = `{"type":"error","sequence_number":2,"error":{"type":"tokens","code":"rate_limit_exceeded","message":"Rate limit reached on tokens per min (TPM)"}}`
const recoveryNext = `{"type":"response.output_text.delta","sequence_number":3,"item_id":"item_a","delta":"next"}`
const recoveryDone = `{"type":"response.completed","sequence_number":4,"response":{"id":"resp_a","status":"completed","output":[],"usage":{"input_tokens":3,"output_tokens":4}}}`

func recoveryFrame(data string) string {
	return "data: " + data + "\n\n"
}

func nativeTPMTestContext(t *testing.T, enabled bool, interval bool, body io.ReadCloser) (*openaiStreamingResult, string, []*OpsUpstreamErrorEvent, error) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	gw := config.GatewayConfig{}
	if interval {
		gw.StreamDataIntervalTimeout = 3
	}
	svc := &OpenAIGatewayService{cfg: &config.Config{Gateway: gw}, toolCorrector: NewCodexToolCorrector()}
	gatewayForwardingCache.Store(&cachedGatewayForwardingSettings{
		openAINativeTPMStreamRecoveryEnabled: enabled,
		expiresAt:                            time.Now().Add(time.Minute).UnixNano(),
	})
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: body}
	result, err := svc.handleStreamingResponse(context.Background(), resp, c, account, time.Now(), "gpt-5", "gpt-5")
	raw, _ := c.Get(OpsUpstreamErrorsKey)
	events, _ := raw.([]*OpsUpstreamErrorEvent)
	return result, rec.Body.String(), events, err
}

func TestNativeTPMRecoveryFrames(t *testing.T) {
	for _, tc := range []struct {
		name       string
		errorFrame string
		after      string
		enabled    bool
		wantStatus int
		wantError  bool
		wantNext   bool
	}{
		{name: "recover", errorFrame: recoveryFrame(recoveryError), after: recoveryFrame(recoveryNext) + recoveryFrame(recoveryDone), enabled: true, wantNext: true},
		{name: "disabled", errorFrame: recoveryFrame(recoveryError), after: recoveryFrame(recoveryNext) + recoveryFrame(recoveryDone), wantStatus: 429, wantError: true},
		{name: "eof", errorFrame: recoveryFrame(recoveryError), enabled: true, wantStatus: 429, wantError: true},
		{name: "natural_eof_without_blank", errorFrame: "data: " + recoveryError + "\n", enabled: true, wantStatus: 429, wantError: true},
		{name: "backwards_error", errorFrame: recoveryFrame(strings.Replace(recoveryError, `"sequence_number":2`, `"sequence_number":0`, 1)), after: recoveryFrame(recoveryNext), enabled: true, wantStatus: 429, wantError: true},
		{name: "header_mismatch", errorFrame: "event: response.failed\n" + recoveryFrame(recoveryError), enabled: true, wantStatus: 429, wantError: true},
		{name: "different_response", errorFrame: recoveryFrame(recoveryError), after: recoveryFrame(strings.Replace(recoveryDone, "resp_a", "resp_b", 1)), enabled: true, wantStatus: 429, wantError: true},
		{name: "metadata_advanced", errorFrame: recoveryFrame(recoveryError), after: recoveryFrame(`{"type":"response.in_progress","sequence_number":3,"response":{"id":"resp_a"}}`), enabled: true, wantStatus: 429},
		{name: "repeat_before_progress", errorFrame: recoveryFrame(recoveryError), after: recoveryFrame(strings.Replace(recoveryError, `"sequence_number":2`, `"sequence_number":3`, 1)), enabled: true, wantStatus: 429, wantError: true},
		{name: "conflict_after_progress", errorFrame: recoveryFrame(recoveryError), after: recoveryFrame(recoveryNext) + recoveryFrame(strings.Replace(recoveryDone, "resp_a", "resp_b", 1)), enabled: true, wantStatus: 502, wantNext: true},
		{name: "second_tpm_after_progress", errorFrame: recoveryFrame(recoveryError), after: recoveryFrame(recoveryNext) + recoveryFrame(strings.Replace(recoveryError, `"sequence_number":2`, `"sequence_number":4`, 1)), enabled: true, wantStatus: 429, wantError: true, wantNext: true},
		{name: "done_sentinel", errorFrame: recoveryFrame(recoveryError), after: recoveryFrame("[DONE]"), enabled: true, wantStatus: 429, wantError: true},
		{name: "completed_at_eof_after_progress", errorFrame: recoveryFrame(recoveryError), after: recoveryFrame(recoveryNext) + "data: " + recoveryDone + "\n", enabled: true, wantNext: true},
		{name: "completed_at_eof_without_progress", errorFrame: recoveryFrame(recoveryError), after: "data: " + recoveryDone + "\n", enabled: true},
		{name: "unknown_typed_item", errorFrame: recoveryFrame(recoveryError), after: recoveryFrame(`{"type":"response.output_item.added","sequence_number":3,"item":{"type":"unknown","id":"item_x"}}`), enabled: true, wantStatus: 429, wantError: true},
		{name: "unknown_typed_part", errorFrame: recoveryFrame(recoveryError), after: recoveryFrame(`{"type":"response.content_part.added","sequence_number":3,"part":{"type":"unknown"}}`), enabled: true, wantStatus: 429, wantError: true},
		{name: "empty_known_tool", errorFrame: recoveryFrame(recoveryError), after: recoveryFrame(`{"type":"response.output_item.added","sequence_number":3,"item":{"type":"web_search_call","id":"item_x"}}`), enabled: true, wantStatus: 429},
		{name: "empty_added", errorFrame: recoveryFrame(recoveryError), after: recoveryFrame(`{"type":"response.output_item.added","sequence_number":3,"item":{}}`), enabled: true, wantStatus: 429, wantError: true},
		{name: "invalid_error", errorFrame: recoveryFrame(recoveryError), after: recoveryFrame(`{"type":"error","sequence_number":3,"error":{"code":true}}`), enabled: true, wantStatus: 429, wantError: true},
		{name: "invalid_error_after_progress", errorFrame: recoveryFrame(recoveryError), after: recoveryFrame(recoveryNext) + recoveryFrame(`{"type":"error","sequence_number":4,"error":{"code":true}}`), enabled: true, wantStatus: 502, wantNext: true},
	} {
		for _, async := range []bool{false, true} {
			mode := "sync"
			if async {
				mode = "async"
			}
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				resetGatewayForwardingSettingsCacheForTest(t)
				result, wire, events, err := nativeTPMTestContext(t, tc.enabled, async, io.NopCloser(strings.NewReader(recoveryFrame(recoveryCreated)+recoveryFrame(recoveryOutput)+tc.errorFrame+tc.after)))
				require.Contains(t, wire, `"delta":"first"`)
				require.Equal(t, tc.wantError, strings.Contains(wire, "rate_limit_exceeded"))
				require.Equal(t, tc.wantNext, strings.Contains(wire, `"delta":"next"`))
				require.NotContains(t, wire, "resp_b")
				if tc.wantStatus == 0 {
					require.NoError(t, err)
					require.Empty(t, events)
					require.Equal(t, 3, result.usage.InputTokens)
					require.Equal(t, 4, result.usage.OutputTokens)
					return
				}
				require.ErrorContains(t, err, "upstream response failed:")
				require.Len(t, events, 1)
				require.Equal(t, tc.wantStatus, events[0].UpstreamStatusCode)
			})
		}
	}
}

func TestNativeTPMRecoveryDeadlineAndProgress(t *testing.T) {
	for _, async := range []bool{false, true} {
		for _, continueStream := range []bool{false, true} {
			mode := "sync"
			if async {
				mode = "async"
			}
			name := "deadline"
			if continueStream {
				name = "progress"
			}
			t.Run(mode+"/"+name, func(t *testing.T) {
				resetGatewayForwardingSettingsCacheForTest(t)
				reader, writer := io.Pipe()
				defer func() { _ = reader.Close() }()
				defer func() { _ = writer.Close() }()
				guard := time.AfterFunc(3*time.Second, func() { _ = writer.Close() })
				defer guard.Stop()
				finish := make(chan struct{})
				defer close(finish)
				go func() {
					defer func() { _ = writer.Close() }()
					_, _ = io.WriteString(writer, recoveryFrame(recoveryCreated)+recoveryFrame(recoveryOutput)+recoveryFrame(recoveryError))
					if continueStream {
						_, _ = io.WriteString(writer, recoveryFrame(recoveryNext))
						time.Sleep(nativeTPMGrace + 100*time.Millisecond)
						_, _ = io.WriteString(writer, recoveryFrame(recoveryDone))
					} else {
						// Read must be unblocked by closing the response body, not
						// by the upstream returning EOF.
						<-finish
					}
				}()
				start := time.Now()
				_, wire, events, err := nativeTPMTestContext(t, true, async, reader)
				if continueStream {
					require.NoError(t, err)
					require.Contains(t, wire, "response.completed")
					require.NotContains(t, wire, "rate_limit_exceeded")
					require.Empty(t, events)
				} else {
					require.ErrorContains(t, err, "upstream response failed:")
					require.Less(t, time.Since(start), 2*time.Second)
					require.Contains(t, wire, "rate_limit_exceeded")
					require.Len(t, events, 1)
					require.Equal(t, "native_tpm_recovery_deadline", events[0].Reason)
				}
			})
		}
	}
}

func TestNativeTPMRecoveryPreservesActualTerminal(t *testing.T) {
	for _, tc := range []struct {
		name, terminal, expected string
		failed                   bool
	}{
		{name: "other_error", terminal: `{"type":"error","sequence_number":4,"code":"context_length_exceeded","message":"Context length exceeded"}`, expected: "context_length_exceeded", failed: true},
		{name: "response_failed", terminal: `{"type":"response.failed","sequence_number":4,"response":{"id":"resp_a","status":"failed","error":{"type":"server_error","code":"server_error","message":"Server error"}}}`, expected: "response.failed", failed: true},
		{name: "incomplete", terminal: `{"type":"response.incomplete","sequence_number":4,"response":{"id":"resp_a","status":"incomplete","usage":{"input_tokens":3,"output_tokens":4}}}`, expected: "response.incomplete"},
		{name: "cancelled", terminal: `{"type":"response.cancelled","sequence_number":4,"response":{"id":"resp_a","status":"cancelled","usage":{"input_tokens":3,"output_tokens":4}}}`, expected: "response.cancelled"},
	} {
		for _, progress := range []bool{false, true} {
			mode := "before_progress"
			if progress {
				mode = "after_progress"
			}
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				resetGatewayForwardingSettingsCacheForTest(t)
				wire := recoveryFrame(recoveryCreated) + recoveryFrame(recoveryOutput) + recoveryFrame(recoveryError)
				if progress {
					wire += recoveryFrame(recoveryNext)
				}
				_, got, events, err := nativeTPMTestContext(t, true, false, io.NopCloser(strings.NewReader(wire+recoveryFrame(tc.terminal))))
				require.Contains(t, got, tc.expected)
				require.NotContains(t, got, "rate_limit_exceeded")
				if tc.failed {
					require.ErrorContains(t, err, "upstream response failed:")
				} else {
					require.NoError(t, err)
				}
				for _, ev := range events {
					require.NotEqual(t, 429, ev.UpstreamStatusCode)
				}
			})
		}
	}
}

func TestNativeTPMRecoveryAppliesOriginalAccountSideEffectOnce(t *testing.T) {
	for _, recovered := range []bool{false, true} {
		name := "failed"
		if recovered {
			name = "recovered"
		}
		t.Run(name, func(t *testing.T) {
			resetGatewayForwardingSettingsCacheForTest(t)
			gatewayForwardingCache.Store(&cachedGatewayForwardingSettings{openAINativeTPMStreamRecoveryEnabled: true, expiresAt: time.Now().Add(time.Minute).UnixNano()})
			wire := recoveryFrame(recoveryCreated) + recoveryFrame(recoveryOutput) + recoveryFrame(recoveryError)
			if recovered {
				wire += recoveryFrame(recoveryNext) + recoveryFrame(recoveryDone)
			}
			svc, repo, account := newCompatStreamSideEffectsService(wire)
			svc.cfg = &config.Config{}
			svc.toolCorrector = NewCodexToolCorrector()
			c, _ := newCompatStreamContext("/v1/responses", nil)
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(wire))}
			_, err := svc.handleStreamingResponse(context.Background(), resp, c, account, time.Now(), "gpt-5", "gpt-5")
			if recovered {
				require.NoError(t, err)
				require.Empty(t, repo.rateLimitCalls)
			} else {
				require.Error(t, err)
				require.Len(t, repo.rateLimitCalls, 1)
			}
		})
	}
}

func TestNativeTPMRecoveryCancelledClientDoesNotGetHeldError(t *testing.T) {
	for _, async := range []bool{false, true} {
		for _, continuation := range []bool{false, true} {
			name := "sync"
			if async {
				name = "async"
			}
			if continuation {
				name += "/upstream_continues"
			} else {
				name += "/eof"
			}
			t.Run(name, func(t *testing.T) {
				resetGatewayForwardingSettingsCacheForTest(t)
				gatewayForwardingCache.Store(&cachedGatewayForwardingSettings{openAINativeTPMStreamRecoveryEnabled: true, expiresAt: time.Now().Add(time.Minute).UnixNano()})
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				reader, writer := io.Pipe()
				defer func() { _ = reader.Close() }()
				defer func() { _ = writer.Close() }()
				guard := time.AfterFunc(3*time.Second, func() { _ = writer.Close() })
				defer guard.Stop()
				rec := newOpenAIResponseFlushRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil).WithContext(ctx)
				cfg := &config.Config{}
				if async {
					cfg.Gateway.StreamDataIntervalTimeout = 3
				}
				svc := &OpenAIGatewayService{cfg: cfg, toolCorrector: NewCodexToolCorrector()}
				account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
				resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: reader}
				result := make(chan error, 1)
				go func() {
					_, err := svc.handleStreamingResponse(ctx, resp, c, account, time.Now(), "gpt-5", "gpt-5")
					result <- err
				}()
				_, err := io.WriteString(writer, recoveryFrame(recoveryCreated)+recoveryFrame(recoveryOutput))
				require.NoError(t, err)
				waitOpenAIResponseFlushCount(t, rec, 1)
				// A forwarded unsequenced heartbeat proves the error is held and
				// the grace window is active, without proving semantic progress.
				_, err = io.WriteString(writer, recoveryFrame(recoveryError)+recoveryFrame(`{"type":"keepalive"}`))
				require.NoError(t, err)
				waitOpenAIResponseFlushCount(t, rec, 2)
				before, _ := rec.snapshot()
				require.Contains(t, before, "keepalive")
				require.NotContains(t, before, "rate_limit_exceeded")
				cancel()
				if continuation {
					go func() {
						_, _ = io.WriteString(writer, recoveryFrame(recoveryNext)+recoveryFrame(recoveryDone))
						_ = writer.Close()
					}()
				} else {
					require.NoError(t, writer.Close())
				}
				select {
				case err = <-result:
					require.ErrorContains(t, err, "upstream response failed:")
				case <-time.After(3 * time.Second):
					t.Fatal("cancelled stream did not terminate")
				}
				wire, _ := rec.snapshot()
				require.Contains(t, wire, `"delta":"first"`)
				require.NotContains(t, wire, "rate_limit_exceeded")
				require.NotContains(t, wire, "response.completed")
				require.NotContains(t, wire, `"delta":"next"`)
				raw, ok := c.Get(OpsUpstreamErrorsKey)
				require.True(t, ok)
				events, ok := raw.([]*OpsUpstreamErrorEvent)
				require.True(t, ok)
				require.Len(t, events, 1)
				require.Equal(t, 429, events[0].UpstreamStatusCode)
				require.Equal(t, "native_tpm_recovery_client_cancelled", events[0].Reason)
			})
		}
	}
}

func TestNativeTPMRecoveryEOFKeepsConsumerError(t *testing.T) {
	for _, async := range []bool{false, true} {
		name := "sync"
		if async {
			name = "async"
		}
		t.Run(name, func(t *testing.T) {
			resetGatewayForwardingSettingsCacheForTest(t)
			gatewayForwardingCache.Store(&cachedGatewayForwardingSettings{openAINativeTPMStreamRecoveryEnabled: true, expiresAt: time.Now().Add(time.Minute).UnixNano()})
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			setOpenAIResponsesNamespaceNames(c, map[string]apicompat.ResponsesNamespaceName{"tool": {Namespace: "test", Name: "tool"}})
			cfg := &config.Config{}
			if async {
				cfg.Gateway.StreamDataIntervalTimeout = 3
			}
			svc := &OpenAIGatewayService{cfg: cfg, toolCorrector: NewCodexToolCorrector()}
			account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
			terminal := strings.TrimSuffix(recoveryDone, "}") + `,"extension":1e999}`
			wire := recoveryFrame(recoveryCreated) + recoveryFrame(recoveryOutput) + recoveryFrame(recoveryError) + recoveryFrame(recoveryNext) + "data: " + terminal + "\n"
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(wire))}
			_, err := svc.handleStreamingResponse(context.Background(), resp, c, account, time.Now(), "gpt-5", "gpt-5")
			require.ErrorContains(t, err, "restore OpenAI namespace response")
			require.NotContains(t, rec.Body.String(), "response.completed")
		})
	}
}
