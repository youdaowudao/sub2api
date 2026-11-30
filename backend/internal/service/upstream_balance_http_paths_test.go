//go:build !red_old

package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type balanceHTTPReadFailure struct{}

func (balanceHTTPReadFailure) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestPoolWalletBalanceHTTPClassificationAndReadCompleteness(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		status                       int
		body                         string
		disabled, partial, failWrite bool
		wantPause                    bool
	}{
		{name: "403 balance", status: 403, body: balanceHTTPRegressionResponse, wantPause: true},
		{name: "402 balance", status: 402, body: `{"error":{"message":"Account balance is exhausted. Please recharge or redeem a card before retrying."}}`, wantPause: true},
		{name: "429 balance", status: 429, body: `{"error":{"type":"insufficient_quota","message":"Insufficient balance"}}`, wantPause: true},
		{name: "regular rate limit", status: 429, body: `{"error":{"code":"rate_limit_exceeded","message":"Too many requests"}}`},
		{name: "positive preconsume", status: 403, body: `{"error":{"code":"insufficient_user_quota","message":"Not enough quota to pre-consume for this request, remaining quota: $12.0"}}`},
		{name: "Cloudflare", status: 403, body: "<html>Forbidden</html>"},
		{name: "disabled", status: 403, body: balanceHTTPRegressionResponse, disabled: true},
		{name: "partial valid JSON", status: 403, body: balanceHTTPRegressionResponse, partial: true},
		{name: "write failure still rejects request account", status: 429, body: `{"error":{"type":"insufficient_quota","message":"Insufficient balance"}}`, failWrite: true, wantPause: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &balanceHTTPRegressionRepo{}
			if tc.failWrite {
				repo.err = errors.New("test write failure")
			}
			var reader io.Reader = strings.NewReader(tc.body)
			if tc.partial {
				reader = io.MultiReader(reader, balanceHTTPReadFailure{})
			}
			svc, c, account := newBalanceHTTPRegressionService(t, tc.status, io.NopCloser(reader), !tc.disabled, repo)
			_, err := svc.Forward(context.Background(), c, account, []byte(balanceHTTPRegressionRequest))
			var fo *UpstreamFailoverError
			require.ErrorAs(t, err, &fo)
			require.Equal(t, tc.status, fo.StatusCode)
			if tc.wantPause {
				require.Equal(t, 1, repo.pauses)
				require.Equal(t, UpstreamBalanceExhaustedReason, fo.Reason)
				require.False(t, fo.RetryableOnSameAccount)
				_, _, eligible := classifyOpenAIAPIKeyHealthFailure(fo)
				require.False(t, eligible, "wallet decision must not add a second health penalty")
			} else {
				require.Zero(t, repo.pauses)
				require.NotEqual(t, UpstreamBalanceExhaustedReason, fo.Reason)
			}
		})
	}
}

func TestPoolWalletBalanceHTTPEntryPoints(t *testing.T) {
	const cc = `{"model":"gpt-5.4","messages":[{"role":"user","content":"hello"}],"stream":false}`
	const messages = `{"model":"gpt-5.4","max_tokens":32,"messages":[{"role":"user","content":"hello"}],"stream":false}`
	const alpha = `{"id":"search-session","model":"gpt-5.4","commands":{}}`
	const grok = `{"model":"grok-4.6","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]}],"stream":false}`
	const grokCC = `{"model":"grok-4.6","messages":[{"role":"user","content":"hello"}],"stream":false,"prompt_cache_key":"session-test"}`
	type forward = func(*OpenAIGatewayService, *gin.Context, *Account, []byte) (*OpenAIForwardResult, error)
	responses := forward(func(s *OpenAIGatewayService, c *gin.Context, a *Account, b []byte) (*OpenAIForwardResult, error) {
		return s.Forward(context.Background(), c, a, b)
	})
	for _, path := range []struct {
		name, path, request, upstream, platform string
		passthrough, excludedNative             bool
		run                                     forward
	}{
		{name: "Responses", path: "/v1/responses", request: balanceHTTPRegressionRequest, upstream: "/v1/responses", run: responses},
		{name: "Responses passthrough", path: "/v1/responses", request: balanceHTTPRegressionRequest, upstream: "/v1/responses", passthrough: true, run: responses},
		{name: "Compact", path: "/v1/responses/compact", request: balanceHTTPRegressionRequest, upstream: "/v1/responses/compact", run: responses},
		{name: "Compact passthrough", path: "/v1/responses/compact", request: balanceHTTPRegressionRequest, upstream: "/v1/responses/compact", passthrough: true, run: responses},
		{name: "Chat Completions", path: "/v1/chat/completions", request: cc, upstream: "/v1/responses", run: func(s *OpenAIGatewayService, c *gin.Context, a *Account, b []byte) (*OpenAIForwardResult, error) {
			return s.ForwardAsChatCompletions(context.Background(), c, a, b, "", "")
		}},
		{name: "Messages compatibility", path: "/v1/messages", request: messages, upstream: "/v1/responses", run: func(s *OpenAIGatewayService, c *gin.Context, a *Account, b []byte) (*OpenAIForwardResult, error) {
			return s.ForwardAsAnthropic(context.Background(), c, a, b, "", "")
		}},
		{name: "Raw Chat Completions", path: "/v1/chat/completions", request: cc, upstream: "/v1/chat/completions", run: func(s *OpenAIGatewayService, c *gin.Context, a *Account, b []byte) (*OpenAIForwardResult, error) {
			return s.forwardAsRawChatCompletionsWithStartTime(context.Background(), c, a, b, "", time.Now())
		}},
		{name: "Messages raw chat fallback", path: "/v1/messages", request: messages, upstream: "/v1/chat/completions", run: func(s *OpenAIGatewayService, c *gin.Context, a *Account, b []byte) (*OpenAIForwardResult, error) {
			return s.forwardAnthropicViaRawChatCompletions(context.Background(), c, a, b, "")
		}},
		{name: "Responses raw chat fallback", path: "/v1/responses", request: balanceHTTPRegressionRequest, upstream: "/v1/chat/completions", run: func(s *OpenAIGatewayService, c *gin.Context, a *Account, b []byte) (*OpenAIForwardResult, error) {
			return s.forwardResponsesViaRawChatCompletions(context.Background(), c, a, b, time.Now())
		}},
		// These native Anthropic routes are shared with multi-protocol
		// providers outside the approved four-platform scope.
		{name: "Native Anthropic Messages excluded provider", path: "/v1/messages", request: messages, upstream: "/v1/messages", platform: PlatformKimi, excludedNative: true, run: func(s *OpenAIGatewayService, c *gin.Context, a *Account, b []byte) (*OpenAIForwardResult, error) {
			return s.forwardAnthropicViaNativeAnthropicEndpoint(context.Background(), c, a, b, "")
		}},
		{name: "Native Anthropic Chat excluded provider", path: "/v1/chat/completions", request: cc, upstream: "/v1/messages", platform: PlatformKimi, excludedNative: true, run: func(s *OpenAIGatewayService, c *gin.Context, a *Account, b []byte) (*OpenAIForwardResult, error) {
			return s.forwardChatCompletionsViaNativeAnthropic(context.Background(), c, a, b, "")
		}},
		{name: "Native Anthropic Responses excluded provider", path: "/v1/responses", request: balanceHTTPRegressionRequest, upstream: "/v1/messages", platform: PlatformKimi, excludedNative: true, run: func(s *OpenAIGatewayService, c *gin.Context, a *Account, b []byte) (*OpenAIForwardResult, error) {
			return s.forwardResponsesViaNativeAnthropic(context.Background(), c, a, b, "")
		}},
		{name: "Alpha Search", path: "/alpha/search", request: alpha, upstream: "/v1/alpha/search", run: func(s *OpenAIGatewayService, c *gin.Context, a *Account, b []byte) (*OpenAIForwardResult, error) {
			return s.ForwardAlphaSearch(context.Background(), c, a, b)
		}},
		{name: "Grok Responses", path: "/v1/responses", request: grok, upstream: "/v1/responses", platform: PlatformGrok, run: func(s *OpenAIGatewayService, c *gin.Context, a *Account, b []byte) (*OpenAIForwardResult, error) {
			return s.forwardGrokResponses(context.Background(), c, a, b, "grok-4.6", false, time.Now())
		}},
		{name: "Grok raw Chat Completions", path: "/v1/chat/completions", request: grokCC, upstream: "/v1/chat/completions", platform: PlatformGrok, run: func(s *OpenAIGatewayService, c *gin.Context, a *Account, b []byte) (*OpenAIForwardResult, error) {
			return s.forwardAsRawChatCompletionsWithStartTime(context.Background(), c, a, b, "", time.Now())
		}},
		// Public dispatch currently favors this bridge for Grok OAuth. Exercise
		// the opted-in HTTP helper directly with an eligible pooled API key.
		{name: "Grok Responses bridge", path: "/v1/chat/completions", request: grokCC, upstream: "/v1/responses", platform: PlatformGrok, run: func(s *OpenAIGatewayService, c *gin.Context, a *Account, b []byte) (*OpenAIForwardResult, error) {
			// A downstream API key identity is required for the isolated cache session.
			c.Set("api_key", &APIKey{ID: 7101})
			return s.forwardGrokChatCompletionsViaResponses(context.Background(), c, a, b, "session-test", "")
		}},
	} {
		t.Run(path.name, func(t *testing.T) {
			for _, tc := range []struct {
				name, body string
				status     int
				match      bool
			}{
				{"wallet402", `{"error":{"message":"Account balance is exhausted"}}`, 402, true},
				{"wallet403", balanceHTTPRegressionResponse, 403, true},
				{"wallet429", `{"error":{"type":"insufficient_quota","message":"Insufficient balance"}}`, 429, true},
				{"ordinary402", `{"error":{"message":"Payment required for this operation"}}`, 402, false},
				{"ordinary403", `{"error":{"message":"Permission denied"}}`, 403, false},
				{"ordinary429", `{"error":{"type":"rate_limit_exceeded","message":"Too many requests"}}`, 429, false},
			} {
				t.Run(tc.name, func(t *testing.T) {
					type result struct {
						failover, retry, written bool
						status                   int
					}
					run := func(enabled bool) result {
						repo := &balanceHTTPRegressionRepo{}
						svc, c, account := newBalanceHTTPRegressionService(t, tc.status, io.NopCloser(strings.NewReader(tc.body)), enabled, repo)
						request := path.request
						if path.platform != "" {
							account.Platform = path.platform
						}
						if path.excludedNative {
							account.Credentials["api_protocol"] = APIProtocolAnthropic
							account.Credentials["base_url"] = "https://anthropic.example"
							request = strings.ReplaceAll(request, "gpt-5.4", "kimi-k2.5")
						}
						c.Request = httptest.NewRequest(http.MethodPost, path.path, strings.NewReader(request))
						c.Request.Header.Set("Content-Type", "application/json")
						if path.passthrough {
							account.Extra = map[string]any{"openai_passthrough": true}
						}
						_, err := path.run(svc, c, account, []byte(request))
						require.Error(t, err)
						upstream, ok := svc.httpUpstream.(*httpUpstreamRecorder)
						require.True(t, ok)
						require.Len(t, upstream.requests, 1)
						require.Equal(t, path.upstream, upstream.lastReq.URL.Path)
						var fo *UpstreamFailoverError
						got := result{failover: errors.As(err, &fo), written: c.Writer.Written(), status: c.Writer.Status()}
						if got.failover {
							got.status, got.retry = fo.StatusCode, fo.RetryableOnSameAccount
						}
						if tc.match && enabled && !path.excludedNative {
							require.True(t, got.failover)
							require.Equal(t, tc.status, fo.StatusCode)
							require.Equal(t, UpstreamBalanceExhaustedReason, fo.Reason)
							require.False(t, fo.RetryableOnSameAccount)
							require.Equal(t, 1, repo.pauses)
							require.False(t, got.written)
						} else {
							require.Zero(t, repo.pauses)
							if got.failover {
								require.NotEqual(t, UpstreamBalanceExhaustedReason, fo.Reason)
							}
						}
						return got
					}
					// Explicitly compare the enabled nonmatch/exclusion against
					// the original disabled behavior, including commit and retry.
					if !tc.match || path.excludedNative {
						legacy := run(false)
						// Reset gateway cache between two requests in this subtest.
						gatewayForwardingCache.Store(&cachedGatewayForwardingSettings{})
						require.Equal(t, legacy, run(true))
					} else {
						run(true)
					}
				})
			}
		})
	}
}

type balanceQuotaObservationRepo struct {
	AccountRepository
	updates, rateLimitedCalls, tempUnschedCalls int
}

func (r *balanceQuotaObservationRepo) UpdateExtra(context.Context, int64, map[string]any) error {
	r.updates++
	return nil
}

func (r *balanceQuotaObservationRepo) SetRateLimited(context.Context, int64, time.Time) error {
	r.rateLimitedCalls++
	return nil
}

func (r *balanceQuotaObservationRepo) SetTempUnschedulable(context.Context, int64, time.Time, string) error {
	r.tempUnschedCalls++
	return nil
}

func TestGrokWalletHTTPPreservesQuotaObservation(t *testing.T) {
	pauseRepo := &balanceHTTPRegressionRepo{}
	svc, c, account := newBalanceHTTPRegressionService(t, 429, io.NopCloser(strings.NewReader(`{"error":{"type":"insufficient_quota","message":"Insufficient account balance"}}`)), true, pauseRepo)
	account.Platform = PlatformGrok
	// On this response without quota
	// headers, the original Grok observation still writes a snapshot once.
	quotaRepo := &balanceQuotaObservationRepo{}
	svc.accountRepo = quotaRepo
	_, err := svc.forwardGrokResponses(context.Background(), c, account, []byte(`{"model":"grok-4.6","input":[{"role":"user","content":"hello"}]}`), "grok-4.6", false, time.Now())
	var fo *UpstreamFailoverError
	require.ErrorAs(t, err, &fo)
	require.Equal(t, UpstreamBalanceExhaustedReason, fo.Reason)
	require.Equal(t, 1, pauseRepo.pauses)
	require.Equal(t, 1, quotaRepo.updates)
	require.Zero(t, quotaRepo.rateLimitedCalls)
	require.Zero(t, quotaRepo.tempUnschedCalls)
	require.NotNil(t, account.Extra[grokQuotaSnapshotExtraKey])
}

func TestWalletPolicyKeepsExistingRequestRejection(t *testing.T) {
	// Preserve legacy request-level denials even when a separate error field
	// would otherwise look like an account wallet error.
	for _, body := range []string{
		`{"message":"Account balance is exhausted","response":{"error":{"code":"context_length_exceeded","message":"Maximum context length exceeded"}}}`,
		`{"message":"Account balance is exhausted","response":{"error":{"code":"cyber_policy","message":"Request blocked by upstream policy"}}}`,
		`{"message":"Account balance is exhausted","detail":"Maximum context length exceeded"}`,
	} {
		for _, passthrough := range []bool{false, true} {
			for _, enabled := range []bool{false, true} {
				repo := &balanceHTTPRegressionRepo{}
				svc, c, account := newBalanceHTTPRegressionService(t, 402, io.NopCloser(strings.NewReader(body)), enabled, repo)
				if passthrough {
					account.Extra = map[string]any{"openai_passthrough": true}
				}
				_, err := svc.Forward(context.Background(), c, account, []byte(balanceHTTPRegressionRequest))
				require.Error(t, err)
				var fo *UpstreamFailoverError
				require.False(t, errors.As(err, &fo))
				require.Zero(t, repo.pauses)
				require.True(t, c.Writer.Written())
			}
		}
	}
}

func TestOpenAIWalletKeepsOldHTTPErrorActivity(t *testing.T) {
	for _, baseURL := range []string{"https://ollama.com", DefaultOpenCodeGoBaseURL} {
		for _, passthrough := range []bool{false, true} {
			for _, tc := range []struct {
				name, body string
				status     int
				wallet     bool
			}{
				{"wallet402", `{"error":{"message":"Account balance is exhausted"}}`, 402, true},
				{"ordinary402", `{"error":{"message":"Payment required for this operation"}}`, 402, false},
				{"wallet403", balanceHTTPRegressionResponse, 403, true},
				{"ordinary403", `{"error":{"message":"Permission denied"}}`, 403, false},
			} {
				t.Run(tc.name+"/"+baseURL, func(t *testing.T) {
					repo := &balanceHTTPRegressionRepo{}
					svc, c, account := newBalanceHTTPRegressionService(t, tc.status, io.NopCloser(strings.NewReader(tc.body)), true, repo)
					account.Credentials["base_url"] = baseURL
					if passthrough {
						account.Extra = map[string]any{"openai_passthrough": true}
					}
					require.True(t, IsOllamaCloudUsageAccount(account) || IsOpenCodeGoUsageAccount(account))
					svc.deferredService = NewDeferredService(nil, nil, time.Second)
					_, err := svc.Forward(context.Background(), c, account, []byte(balanceHTTPRegressionRequest))
					require.Error(t, err)
					upstream, ok := svc.httpUpstream.(*httpUpstreamRecorder)
					require.True(t, ok)
					require.Len(t, upstream.requests, 1)
					_, recorded := svc.deferredService.lastUsedUpdates.Load(account.ID)
					require.True(t, recorded)
					if tc.wallet {
						require.Equal(t, 1, repo.pauses)
					} else {
						require.Zero(t, repo.pauses)
					}
				})
			}
		}
	}
}

func TestAlphaSearchWalletPreservesOriginalQuotaHeaderConditions(t *testing.T) {
	// The actual old OpenAI status rule already fails over 402. For a pure
	// wallet 402 the old path did not look at quota headers; ordinary non-
	// failover responses still use the old throttled observation.
	for _, enabled := range []bool{false, true} {
		for _, withHeaders := range []bool{false, true} {
			for _, status := range []int{402, 400} {
				body := `{"error":{"message":"Account balance is exhausted"}}`
				if status == 400 {
					body = `{"error":{"message":"Invalid search request"}}`
				}
				pauseRepo := &balanceHTTPRegressionRepo{}
				svc, c, account := newBalanceHTTPRegressionService(t, status, io.NopCloser(strings.NewReader(body)), enabled, pauseRepo)
				account.ID = 31201
				observation := &snapshotUpdateAccountRepo{updateExtraCalls: make(chan map[string]any, 2)}
				svc.accountRepo = observation
				svc.codexSnapshotThrottle = newAccountWriteThrottle(time.Minute)
				if withHeaders {
					upstream, ok := svc.httpUpstream.(*httpUpstreamRecorder)
					require.True(t, ok)
					upstream.resp.Header.Set("x-codex-primary-used-percent", "12")
				}
				req := []byte(`{"id":"search-session","model":"gpt-5.4","commands":{}}`)
				c.Request = httptest.NewRequest(http.MethodPost, "/alpha/search", strings.NewReader(string(req)))
				_, err := svc.ForwardAlphaSearch(context.Background(), c, account, req)
				if status == 402 {
					var fo *UpstreamFailoverError
					require.ErrorAs(t, err, &fo)
					require.Equal(t, 402, fo.StatusCode)
					if enabled {
						require.Equal(t, 1, pauseRepo.pauses)
					} else {
						require.Zero(t, pauseRepo.pauses)
					}
					require.Empty(t, svc.codexSnapshotThrottle.lastByID)
				} else {
					require.NoError(t, err) // original terminal upstream error was written
					require.True(t, c.Writer.Written())
					require.Zero(t, pauseRepo.pauses)
					if withHeaders {
						require.Contains(t, svc.codexSnapshotThrottle.lastByID, account.ID)
						select {
						case <-observation.updateExtraCalls:
						case <-time.After(2 * time.Second):
							t.Fatal("legacy quota observation was not persisted")
						}
					} else {
						require.Empty(t, svc.codexSnapshotThrottle.lastByID)
					}
				}
				// No newly scheduled header writes outside the original path.
				select {
				case <-observation.updateExtraCalls:
					t.Fatal("unexpected additional quota observation")
				default:
				}
			}
		}
	}
}

func TestGrokWalletKeepsExistingRequestDenial(t *testing.T) {
	repo := &balanceHTTPRegressionRepo{}
	body := `{"error":{"code":"INSUFFICIENT_BALANCE","message":"Insufficient account balance"},"category":"content_policy_violation"}`
	require.True(t, isGrokContentPolicyRejection(403, []byte(body)))
	svc, c, account := newBalanceHTTPRegressionService(t, 403, io.NopCloser(strings.NewReader(body)), true, repo)
	account.Platform = PlatformGrok
	_, err := svc.forwardGrokResponses(context.Background(), c, account, []byte(`{"model":"grok-4.6","input":[{"role":"user","content":"hello"}]}`), "grok-4.6", false, time.Now())
	require.Error(t, err)
	var fo *UpstreamFailoverError
	require.False(t, errors.As(err, &fo))
	require.True(t, c.Writer.Written())
	require.Zero(t, repo.pauses)
}

func TestWalletPolicyRetainsExplicitAccountAccessState(t *testing.T) {
	body := `{"error":{"message":"Account balance is exhausted"},"detail":{"code":"deactivated_workspace"}}`
	for _, enabled := range []bool{false, true} {
		repo := &walletHTTPPathRepo{}
		svc, c, account := newBalanceHTTPRegressionService(t, 402, io.NopCloser(strings.NewReader(body)), enabled, &repo.balanceHTTPRegressionRepo)
		svc.rateLimitService.accountRepo = repo
		_, err := svc.Forward(context.Background(), c, account, []byte(balanceHTTPRegressionRequest))
		var fo *UpstreamFailoverError
		require.ErrorAs(t, err, &fo)
		require.Equal(t, OpenAIUpstreamAccessStateReason, fo.Reason)
		require.Equal(t, 1, repo.setErrorCalls)
		require.Zero(t, repo.pauses)
	}
}
