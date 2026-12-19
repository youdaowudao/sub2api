//go:build unit

package handler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const chargedFailureDefaultSettings = `{"enabled":true,"rate_limit_first_wait_seconds":15,"rate_limit_next_wait_seconds":30,"rate_limit_no_alternative_wait_seconds":45,"rate_limit_switch_after":3,"rate_limit_avoid_minutes":10,"unclear_switch_after":2,"avoid_minutes":60}`

func chargedFailureHandler(t *testing.T, code string, passthrough bool, settingsJSON string) (*OpenAIGatewayHandler, *preContentFailoverUpstream) {
	t.Helper()
	accounts := routeCapabilityTestAccounts(2)
	accounts[0].Extra = map[string]any{"upstream_newapi_group": "test", "openai_passthrough": passthrough}
	accounts[1].Extra = map[string]any{"openai_passthrough": passthrough}
	return chargedFailureHandlerWithRepo(t, code, settingsJSON, &chargedFailureAccountRepo{openAIImagesFailoverAccountRepo: openAIImagesFailoverAccountRepo{accounts: accounts}})
}

type chargedFailureAccountRepo struct {
	openAIImagesFailoverAccountRepo
	markCalls  int
	rejectMark bool
}

func (r *chargedFailureAccountRepo) MarkNewAPIUpstreamDetected(_ context.Context, id int64, baseURL string) (bool, error) {
	r.markCalls++
	for i := range r.accounts {
		if r.accounts[i].ID == id {
			if r.rejectMark {
				r.accounts[i].Extra["upstream_newapi_manual"] = false
				return false, nil
			}
			r.accounts[i].Extra["upstream_newapi_detected"] = baseURL
			return true, nil
		}
	}
	return false, nil
}

func chargedFailureHandlerWithRepo(t *testing.T, code, settingsJSON string, accounts *chargedFailureAccountRepo) (*OpenAIGatewayHandler, *preContentFailoverUpstream) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{RunMode: config.RunModeSimple}
	repo := &contentModerationHandlerSettingRepo{values: map[string]string{"upstream_charged_failure": settingsJSON}}
	settings := service.NewSettingService(repo, cfg)
	publish := func() {
		snapshot, err := settings.GetAllSettings(context.Background())
		require.NoError(t, err)
		require.NoError(t, settings.UpdateSettings(context.Background(), snapshot))
		settings.WarmOpenAIQuotaAutoPauseSettings(context.Background())
	}
	publish()
	t.Cleanup(func() {
		repo.values["upstream_charged_failure"] = chargedFailureDefaultSettings
		publish()
	})
	failure := preContentHandlerCreated +
		`data: {"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"partial answer"}` + "\n\n" +
		fmt.Sprintf(`data: {"type":"response.failed","response":{"status":"failed","error":{"code":%q,"message":"test upstream failure"}}}`, code) + "\n\n"
	upstream := &preContentFailoverUpstream{respond: func(call int) (*http.Response, error) {
		return preContentSSEResponse(io.NopCloser(strings.NewReader(failure))), nil
	}}
	billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	gateway := service.NewOpenAIGatewayService(
		accounts, nil, nil, nil, nil, nil, nil,
		cfg, nil, nil, service.NewBillingService(cfg, nil), nil, nil,
		upstream, &service.DeferredService{}, nil, nil, nil, nil, nil, settings, nil,
	)
	h := NewOpenAIGatewayHandler(gateway, service.NewConcurrencyService(nil), billing,
		service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg), nil, nil, nil, nil, cfg)
	return h, upstream
}

func sendChargedFailureRequest(t *testing.T, h *OpenAIGatewayHandler) {
	t.Helper()
	c, rec := newOpenAIResponsesFailoverTestContext(t, nil)
	c.Request.Body = io.NopCloser(strings.NewReader(`{"model":"gpt-5.4","stream":true,"input":"hello","prompt_cache_key":"charged-failure-session"}`))
	h.Responses(c)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "partial answer")
	require.Contains(t, rec.Body.String(), "response.failed")
}

func TestResponsesOldConversationFailureSwitchesAccount(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, code := range []string{"invalid_compaction_state", "invalid_encrypted_content", "codex_response_context_unavailable"} {
			t.Run(fmt.Sprintf("%s/passthrough=%t", code, passthrough), func(t *testing.T) {
				h, upstream := chargedFailureHandler(t, code, passthrough, chargedFailureDefaultSettings)
				sendChargedFailureRequest(t, h)
				sendChargedFailureRequest(t, h)
				require.Equal(t, []int64{1, 2}, upstream.hits)
			})
		}
	}
}

func TestResponsesUnclearFailureSwitchesAccountOnSecond(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		t.Run(fmt.Sprintf("passthrough=%t", passthrough), func(t *testing.T) {
			h, upstream := chargedFailureHandler(t, "upstream_error", passthrough, chargedFailureDefaultSettings)
			for range 3 {
				sendChargedFailureRequest(t, h)
			}
			require.Equal(t, []int64{1, 1, 2}, upstream.hits)
		})
	}
}

func TestResponsesRateLimitSwitchesAccountOnThird(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		t.Run(fmt.Sprintf("passthrough=%t", passthrough), func(t *testing.T) {
			settings := strings.NewReplacer(":15", ":0", ":30", ":0", ":45", ":0").Replace(chargedFailureDefaultSettings)
			h, upstream := chargedFailureHandler(t, "rate_limit_exceeded", passthrough, settings)
			for range 4 {
				sendChargedFailureRequest(t, h)
			}
			require.Equal(t, []int64{1, 1, 1, 2}, upstream.hits)
		})
	}
}

func TestResponsesRateLimitWaitsBeforeResend(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		t.Run(fmt.Sprintf("passthrough=%t", passthrough), func(t *testing.T) {
			settings := strings.Replace(chargedFailureDefaultSettings, ":15", ":1", 1)
			h, upstream := chargedFailureHandler(t, "rate_limit_exceeded", passthrough, settings)
			respond := upstream.respond
			var firstFailure, secondSend time.Time
			upstream.respond = func(call int) (*http.Response, error) {
				if call == 1 {
					firstFailure = time.Now()
				} else if call == 2 {
					secondSend = time.Now()
				}
				return respond(call)
			}
			sendChargedFailureRequest(t, h)
			sendChargedFailureRequest(t, h)
			require.Equal(t, []int64{1, 1}, upstream.hits)
			require.GreaterOrEqual(t, secondSend.Sub(firstFailure), time.Second)
		})
	}
}

func TestResponsesChargedFailureIdentificationAndBoundaries(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, tc := range []struct {
			name, code               string
			extra                    map[string]any
			header, reject, disabled bool
			wantCalls                []int64
			wantMarks                int
		}{
			{"first_header_detection", "invalid_compaction_state", nil, true, false, false, []int64{1, 2}, 1},
			{"already_detected", "invalid_encrypted_content", map[string]any{"upstream_newapi_detected": "https://api.example.test"}, true, false, false, []int64{1, 2}, 0},
			{"manual_false", "invalid_compaction_state", map[string]any{"upstream_newapi_manual": false, "upstream_newapi_group": "test"}, true, false, false, []int64{1, 1}, 0},
			{"concurrent_manual_change", "invalid_compaction_state", nil, true, true, false, []int64{1, 1}, 1},
			{"ordinary_other_code", "server_error", map[string]any{"upstream_newapi_group": "test"}, true, false, false, []int64{1, 1}, 0},
			{"disabled", "invalid_compaction_state", map[string]any{"upstream_newapi_group": "test"}, true, false, true, []int64{1, 1}, 0},
		} {
			t.Run(fmt.Sprintf("%s/passthrough=%t", tc.name, passthrough), func(t *testing.T) {
				accounts := routeCapabilityTestAccounts(2)
				accounts[0].Extra = map[string]any{"openai_passthrough": passthrough}
				accounts[1].Extra = map[string]any{"openai_passthrough": passthrough}
				for k, v := range tc.extra {
					accounts[0].Extra[k] = v
				}
				repo := &chargedFailureAccountRepo{openAIImagesFailoverAccountRepo: openAIImagesFailoverAccountRepo{accounts: accounts}, rejectMark: tc.reject}
				settings := chargedFailureDefaultSettings
				if tc.disabled {
					settings = strings.Replace(settings, `"enabled":true`, `"enabled":false`, 1)
				}
				h, upstream := chargedFailureHandlerWithRepo(t, tc.code, settings, repo)
				respond := upstream.respond
				upstream.respond = func(call int) (*http.Response, error) {
					resp, err := respond(call)
					if tc.header && upstream.hits[call-1] == 1 {
						resp.Header.Set("X-Oneapi-Request-Id", "test-upstream")
					}
					return resp, err
				}
				sendChargedFailureRequest(t, h)
				sendChargedFailureRequest(t, h)
				require.Equal(t, tc.wantCalls, upstream.hits)
				require.Equal(t, tc.wantMarks, repo.markCalls)
			})
		}
	}
}

func TestResponsesChargedFailureUnidentifiedAccountsIgnoreAllCodes(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, code := range []string{"rate_limit_exceeded", "upstream_error", "invalid_compaction_state", "invalid_encrypted_content", "codex_response_context_unavailable"} {
			t.Run(fmt.Sprintf("%s/passthrough=%t", code, passthrough), func(t *testing.T) {
				accounts := routeCapabilityTestAccounts(2)
				accounts[0].Extra = map[string]any{"openai_passthrough": passthrough}
				repo := &chargedFailureAccountRepo{openAIImagesFailoverAccountRepo: openAIImagesFailoverAccountRepo{accounts: accounts}}
				settings := strings.NewReplacer(":15", ":0", ":30", ":0", ":45", ":0").Replace(chargedFailureDefaultSettings)
				h, upstream := chargedFailureHandlerWithRepo(t, code, settings, repo)
				for range 4 {
					sendChargedFailureRequest(t, h)
				}
				require.Equal(t, []int64{1, 1, 1, 1}, upstream.hits)
				require.Zero(t, repo.markCalls)
			})
		}
	}
}

func TestResponsesChargedFailureSuccessResetsStreak(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		t.Run(fmt.Sprintf("passthrough=%t", passthrough), func(t *testing.T) {
			h, upstream := chargedFailureHandler(t, "upstream_error", passthrough, chargedFailureDefaultSettings)
			sendChargedFailureRequest(t, h)
			failed := upstream.respond
			upstream.respond = func(call int) (*http.Response, error) {
				return preContentSSEResponse(io.NopCloser(strings.NewReader(preContentHandlerSuccess))), nil
			}
			c, rec := newOpenAIResponsesFailoverTestContext(t, nil)
			c.Request.Body = io.NopCloser(strings.NewReader(`{"model":"gpt-5.4","stream":true,"input":"hello","prompt_cache_key":"charged-failure-session"}`))
			h.Responses(c)
			require.Contains(t, rec.Body.String(), "response.completed")
			upstream.respond = failed
			for range 3 {
				sendChargedFailureRequest(t, h)
			}
			require.Equal(t, []int64{1, 1, 1, 1, 2}, upstream.hits)
		})
	}
}

func TestResponsesChargedFailureIsolationAndCanceledWait(t *testing.T) {
	h, upstream := chargedFailureHandler(t, "rate_limit_exceeded", false, chargedFailureDefaultSettings)
	sendChargedFailureRequest(t, h)
	for _, tc := range []struct {
		user    int64
		session string
	}{{100, "other"}, {101, "charged-failure-session"}, {100, ""}} {
		c, rec := newOpenAIResponsesFailoverTestContext(t, nil)
		c.Request.Body = io.NopCloser(strings.NewReader(fmt.Sprintf(`{"model":"gpt-5.4","stream":true,"input":"hello","prompt_cache_key":%q}`, tc.session)))
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: tc.user, Concurrency: 0})
		key, _ := middleware.GetAPIKeyFromContext(c)
		key.User.ID = tc.user
		h.Responses(c)
		require.Contains(t, rec.Body.String(), "response.failed")
	}
	ctx, cancel := context.WithCancel(context.Background())
	c, rec := newOpenAIResponsesFailoverTestContext(t, ctx)
	c.Request.Body = io.NopCloser(strings.NewReader(`{"model":"gpt-5.4","stream":true,"input":"hello","prompt_cache_key":"charged-failure-session"}`))
	timer := time.AfterFunc(50*time.Millisecond, cancel)
	defer timer.Stop()
	defer cancel()
	h.Responses(c)
	require.Equal(t, statusClientClosedRequest, c.Writer.Status())
	require.Empty(t, rec.Body.String())
	require.Equal(t, []int64{1, 1, 1, 1}, upstream.hits)
}

type chargedFailureDisconnectWriter struct {
	gin.ResponseWriter
	disconnected bool
	cancel       context.CancelFunc
}

func (w *chargedFailureDisconnectWriter) Write(p []byte) (int, error) {
	if w.disconnected {
		return 0, errors.New("client disconnected")
	}
	n, err := w.ResponseWriter.Write(p)
	if strings.Contains(string(p), "answer from second account") {
		w.disconnected = true
		w.cancel()
	}
	return n, err
}
func (w *chargedFailureDisconnectWriter) WriteString(p string) (int, error) {
	return w.Write([]byte(p))
}

func TestResponsesChargedFailureCompletionAfterClientDisconnect(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, completed := range []bool{false, true} {
			t.Run(fmt.Sprintf("passthrough=%t/completed=%t", passthrough, completed), func(t *testing.T) {
				h, upstream := chargedFailureHandler(t, "upstream_error", passthrough, chargedFailureDefaultSettings)
				sendChargedFailureRequest(t, h)
				failed := upstream.respond
				upstream.respond = func(int) (*http.Response, error) {
					body := preContentHandlerSuccess
					if !completed {
						body = strings.Split(body, `data: {"type":"response.completed"`)[0]
					}
					return preContentSSEResponse(io.NopCloser(strings.NewReader(body))), nil
				}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				c, rec := newOpenAIResponsesFailoverTestContext(t, ctx)
				c.Writer = &chargedFailureDisconnectWriter{ResponseWriter: c.Writer, cancel: cancel}
				c.Request.Body = io.NopCloser(strings.NewReader(`{"model":"gpt-5.4","stream":true,"input":"hello","prompt_cache_key":"charged-failure-session"}`))
				h.Responses(c)
				require.Contains(t, rec.Body.String(), "answer from second account")
				require.ErrorIs(t, ctx.Err(), context.Canceled)
				upstream.respond = failed
				sendChargedFailureRequest(t, h)
				sendChargedFailureRequest(t, h)
				if completed {
					require.Equal(t, []int64{1, 1, 1, 1}, upstream.hits)
				} else {
					require.Equal(t, []int64{1, 1, 1, 2}, upstream.hits)
				}
			})
		}
	}
}

func TestResponsesChargedFailureCanceledWaitDoesNotAcquireUserSlot(t *testing.T) {
	for _, heartbeat := range []bool{false, true} {
		t.Run(fmt.Sprintf("heartbeat=%t", heartbeat), func(t *testing.T) {
			h, upstream := chargedFailureHandler(t, "rate_limit_exceeded", false, chargedFailureDefaultSettings)
			sendChargedFailureRequest(t, h)
			cache := &helperConcurrencyCacheStub{userSeq: []bool{true}}
			h.concurrencyHelper = NewConcurrencyHelper(service.NewConcurrencyService(cache), SSEPingFormatComment, time.Second)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			c, rec := newOpenAIResponsesFailoverTestContext(t, ctx)
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 100, Concurrency: 1})
			c.Request.Body = io.NopCloser(strings.NewReader(`{"model":"gpt-5.4","stream":true,"input":"hello","prompt_cache_key":"charged-failure-session"}`))
			if heartbeat {
				service.MarkOpenAICompactClientStream(c)
				stop := service.StartOpenAICompactSSEKeepalive(c, time.Millisecond)
				defer stop()
				require.Eventually(t, c.Writer.Written, time.Second, time.Millisecond)
			}
			timer := time.AfterFunc(50*time.Millisecond, cancel)
			defer timer.Stop()
			h.Responses(c)
			require.Equal(t, []int64{1}, upstream.hits)
			require.Zero(t, cache.userAcquireCalls)
			if heartbeat {
				require.Equal(t, http.StatusOK, rec.Code)
				require.Contains(t, rec.Body.String(), ":")
			} else {
				require.Equal(t, statusClientClosedRequest, c.Writer.Status())
				require.Empty(t, rec.Body.String())
			}
		})
	}
}

func TestResponsesChargedFailureNonStreamingDoesNotResetStreak(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		t.Run(fmt.Sprintf("passthrough=%t", passthrough), func(t *testing.T) {
			h, upstream := chargedFailureHandler(t, "upstream_error", passthrough, chargedFailureDefaultSettings)
			sendChargedFailureRequest(t, h)
			failed := upstream.respond
			upstream.respond = func(int) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"id":"resp_ok","object":"response","model":"gpt-5.4","status":"completed","usage":{"input_tokens":1,"output_tokens":1}}`))}, nil
			}
			c, rec := newOpenAIResponsesFailoverTestContext(t, nil)
			c.Request.Body = io.NopCloser(strings.NewReader(`{"model":"gpt-5.4","stream":false,"input":"hello","prompt_cache_key":"charged-failure-session"}`))
			h.Responses(c)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			upstream.respond = failed
			sendChargedFailureRequest(t, h)
			sendChargedFailureRequest(t, h)
			require.Equal(t, []int64{1, 1, 1, 2}, upstream.hits)
		})
	}
}

func TestResponsesChargedFailureBeforeOutputPreservesExistingFailover(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, status := range []int{200, 400, 403, 429} {
			t.Run(fmt.Sprintf("status=%d/passthrough=%t", status, passthrough), func(t *testing.T) {
				var previous []int64
				for _, enabled := range []bool{false, true} {
					settings := strings.NewReplacer(":15", ":0", ":30", ":0", ":45", ":0").Replace(chargedFailureDefaultSettings)
					if !enabled {
						settings = strings.Replace(settings, `"enabled":true`, `"enabled":false`, 1)
					}
					h, upstream := chargedFailureHandler(t, "invalid_compaction_state", passthrough, settings)
					upstream.respond = func(call int) (*http.Response, error) {
						if call != 1 {
							return preContentSSEResponse(io.NopCloser(strings.NewReader(preContentHandlerSuccess))), nil
						}
						if status == 200 {
							return preContentSSEResponse(io.NopCloser(strings.NewReader(preContentHandlerCreated + `data: {"type":"response.failed","response":{"error":{"code":"invalid_compaction_state","message":"upstream error"}}}` + "\n\n"))), nil
						}
						return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"invalid_compaction_state","message":"upstream error"}}`))}, nil
					}
					for range 2 {
						c, _ := newOpenAIResponsesFailoverTestContext(t, nil)
						c.Request.Body = io.NopCloser(strings.NewReader(`{"model":"gpt-5.4","stream":true,"input":"hello","prompt_cache_key":"charged-failure-session"}`))
						h.Responses(c)
					}
					require.GreaterOrEqual(t, len(upstream.hits), 2)
					if !enabled {
						previous = append([]int64(nil), upstream.hits...)
					} else {
						require.Equal(t, previous, upstream.hits)
					}
				}
			})
		}
	}
}
