//go:build unit && !red_old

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
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type geminiFallbackHTTPStub struct {
	geminiSequenceUpstreamStub
	paths []string
}

func (s *geminiFallbackHTTPStub) Do(req *http.Request, proxy string, id int64, concurrency int) (*http.Response, error) {
	s.paths = append(s.paths, req.URL.Path)
	finish, err := BeginGroupProbeHTTPAttempt(req, "")
	if err != nil {
		return nil, err
	}
	resp, err := s.geminiSequenceUpstreamStub.Do(req, proxy, id, concurrency)
	finish(resp, err)
	return resp, err
}
func (s *geminiFallbackHTTPStub) DoWithTLS(req *http.Request, proxy string, id int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return s.Do(req, proxy, id, concurrency)
}

const fallback503 = `{"error":{"message":"No available channel for this model","code":503}}`
const fallbackOK = `{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1}}`

func TestGeminiFallbackForwardKeepsFourthTarget(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := &geminiFallbackHTTPStub{geminiSequenceUpstreamStub: geminiSequenceUpstreamStub{responses: []geminiSequenceUpstreamResponse{
		{503, fallback503}, {503, fallback503}, {503, fallback503}, {200, fallbackOK}, {200, fallbackOK},
	}}}
	repo := &errorPolicyRepoStub{}
	cfg := &config.Config{}
	cfg.Gateway.MaxSameAccountRetriesGemini = 4
	svc := &GeminiMessagesCompatService{accountRepo: repo, rateLimitService: NewRateLimitService(repo, nil, cfg, nil, nil), httpUpstream: upstream, cfg: cfg}
	account := geminiFallbackTestAccount()
	account.Credentials["api_key"] = "test"
	account.Credentials["pool_mode"] = true
	run := func() (*ForwardResult, error) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx := WithGeminiModelFallback(context.Background(), true)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/flash:generateContent", nil).WithContext(ctx)
		return svc.ForwardNative(ctx, c, account, "flash", "generateContent", false, []byte(geminiTransportTestNativeBody))
	}
	_, err := run()
	var failover *UpstreamFailoverError
	require.ErrorAs(t, err, &failover)
	require.False(t, failover.ShouldRetryNextAccount())
	require.Len(t, upstream.paths, 2)
	require.Len(t, repo.modelRateLimitCalls, 2)
	limits := map[string]any{}
	for _, call := range repo.modelRateLimitCalls {
		limits[call.scope] = map[string]any{"rate_limit_reset_at": call.resetAt.Format(time.RFC3339)}
	}
	account.Extra[modelRateLimitsKey] = limits
	result, err := run()
	require.NoError(t, err)
	require.Equal(t, "D", result.UpstreamModel)
	require.Len(t, repo.modelRateLimitCalls, 3)
	// All other targets recovered. No automatic return to A.
	account.Extra = map[string]any{}
	result, err = run()
	require.NoError(t, err)
	require.Equal(t, "D", result.UpstreamModel)
	require.Len(t, upstream.paths, 5)
	for i, target := range []string{"A", "B", "C", "D", "D"} {
		require.True(t, strings.Contains(upstream.paths[i], "/"+target+":generateContent"), upstream.paths[i])
	}
}

func TestGeminiFallbackDoesNotRetryUncertainFailure(t *testing.T) {
	for _, status := range []int{http.StatusServiceUnavailable, 524, http.StatusBadGateway} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			upstream := &geminiFallbackHTTPStub{geminiSequenceUpstreamStub: geminiSequenceUpstreamStub{responses: []geminiSequenceUpstreamResponse{{status, `{"error":{"message":"upstream timeout"}}`}}}}
			repo := &errorPolicyRepoStub{}
			cfg := &config.Config{}
			cfg.Gateway.MaxSameAccountRetriesGemini = 4
			svc := &GeminiMessagesCompatService{accountRepo: repo, rateLimitService: NewRateLimitService(repo, nil, cfg, nil, nil), httpUpstream: upstream, cfg: cfg}
			account := geminiFallbackTestAccount()
			account.Credentials["api_key"] = "test"
			account.Credentials["pool_mode"] = true
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx := WithGeminiModelFallback(context.Background(), true)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/flash:generateContent", nil).WithContext(ctx)
			_, err := svc.ForwardNative(ctx, c, account, "flash", "generateContent", false, []byte(geminiTransportTestNativeBody))
			require.Error(t, err)
			require.Len(t, upstream.paths, 1)
			require.Empty(t, repo.modelRateLimitCalls)
		})
	}
}

func TestGeminiFallbackDoesNotRetryIncompleteRejection(t *testing.T) {
	upstream := &httpUpstreamRecorder{responses: []*http.Response{
		{StatusCode: http.StatusServiceUnavailable, Header: make(http.Header), Body: &streamReadCloser{payload: []byte(fallback503), err: io.ErrUnexpectedEOF}},
		newJSONResponse(http.StatusOK, fallbackOK),
	}}
	repo := &errorPolicyRepoStub{}
	cfg := &config.Config{}
	svc := &GeminiMessagesCompatService{accountRepo: repo, rateLimitService: NewRateLimitService(repo, nil, cfg, nil, nil), httpUpstream: upstream, cfg: cfg}
	account := geminiFallbackTestAccount()
	account.Credentials["api_key"] = "test"
	account.Credentials["pool_mode"] = true
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx := WithGeminiModelFallback(context.Background(), true)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/flash:generateContent", nil).WithContext(ctx)
	_, err := svc.ForwardNative(ctx, c, account, "flash", "generateContent", false, []byte(geminiTransportTestNativeBody))
	require.Error(t, err)
	require.Len(t, upstream.requests, 1, "an incomplete upstream response must not trigger another generation")
	require.Empty(t, repo.modelRateLimitCalls)
}

func TestQuickGeminiTargetSendsExactNonStreamingRequest(t *testing.T) {
	account := geminiFallbackTestAccount()
	account.Credentials["api_key"] = "test"
	// B is also a public alias mapping elsewhere: targeting B must not map to C.
	mapping, ok := account.Credentials["model_mapping"].(map[string]any)
	require.True(t, ok)
	mapping["B"] = "C"
	repo := &mockAccountRepoForGemini{accountsByID: map[int64]*Account{account.ID: account}}
	upstream := &geminiFallbackHTTPStub{geminiSequenceUpstreamStub: geminiSequenceUpstreamStub{responses: []geminiSequenceUpstreamResponse{{200, fallbackOK}}}}
	svc := &AccountTestService{accountRepo: repo, httpUpstream: upstream, cfg: &config.Config{}}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/admin/accounts/553/test", nil)
	require.NoError(t, svc.TestAccountConnection(c, account.ID, "flash", "", "", AccountTestOptions{MappingTarget: "B"}))
	require.Len(t, upstream.paths, 1)
	require.Contains(t, upstream.paths[0], "/B:generateContent")
	require.NotContains(t, upstream.paths[0], "streamGenerateContent")
	c2, _ := gin.CreateTestContext(httptest.NewRecorder())
	c2.Request = httptest.NewRequest(http.MethodPost, "/admin/accounts/553/test", nil)
	require.Error(t, svc.TestAccountConnection(c2, account.ID, "flash", "", "", AccountTestOptions{MappingTarget: "unsaved"}))
	require.Len(t, upstream.paths, 1)
}

func TestGeminiFallbackStreamSwitchesOnlyBeforeOutput(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &errorPolicyRepoStub{}
	cfg := &config.Config{}
	upstream := &geminiFallbackHTTPStub{geminiSequenceUpstreamStub: geminiSequenceUpstreamStub{responses: []geminiSequenceUpstreamResponse{
		{503, fallback503}, {200, "data: " + fallbackOK + "\n\n"},
	}}}
	svc := &GeminiMessagesCompatService{accountRepo: repo, rateLimitService: NewRateLimitService(repo, nil, cfg, nil, nil), httpUpstream: upstream, cfg: cfg}
	account := geminiFallbackTestAccount()
	account.Credentials["api_key"] = "test"
	account.Credentials["pool_mode"] = true
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	ctx := WithGeminiModelFallback(context.Background(), true)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/flash:streamGenerateContent", nil).WithContext(ctx)
	result, err := svc.ForwardNative(ctx, c, account, "flash", "streamGenerateContent", true, []byte(geminiTransportTestNativeBody))
	require.NoError(t, err)
	require.Equal(t, "B", result.UpstreamModel)
	require.Len(t, upstream.paths, 2)
	require.Contains(t, rec.Body.String(), "ok")
	require.NotContains(t, rec.Body.String(), "No available channel")
	raw, ok := c.Get(OpsUpstreamErrorsKey)
	require.True(t, ok)
	events, ok := raw.([]*OpsUpstreamErrorEvent)
	require.True(t, ok)
	require.Len(t, events, 1)
	require.Contains(t, events[0].UpstreamURL, "/A:streamGenerateContent")
}

func TestQuickTargetsAcrossNativeAdapters(t *testing.T) {
	responses := `data: {"type":"response.output_text.delta","delta":"ok"}` + "\n\n" + `data: {"type":"response.completed"}` + "\n\n"
	claude := `data: {"type":"content_block_delta","delta":{"text":"ok"}}` + "\n\n" + `data: {"type":"message_stop"}` + "\n\n"
	gemini := "data: " + fallbackOK + "\n\n"
	for _, tt := range []struct {
		name, platform, typ, target, mode, response, path string
		credentials                                       map[string]any
	}{
		{"Claude", PlatformAnthropic, AccountTypeAPIKey, "claude-sonnet-4-6", "", claude, "", nil},
		{"OpenAI", PlatformOpenAI, AccountTypeAPIKey, "gpt-4.1-mini", "", responses, "", nil},
		{"Grok", PlatformGrok, AccountTypeAPIKey, "grok-4.3", "text", responses, "", nil},
		{"Antigravity API key", PlatformAntigravity, AccountTypeAPIKey, "gemini-2.5-flash", "", gemini, "/gemini-2.5-flash:streamGenerateContent", nil},
		{"Vertex API key", PlatformGemini, AccountTypeServiceAccount, "gemini-2.5-flash", "", gemini, "/gemini-2.5-flash:streamGenerateContent", map[string]any{"auth_mode": "apikey"}},
		{"Bedrock API key", PlatformAnthropic, AccountTypeBedrock, "anthropic.claude-sonnet-4-20250514-v1:0", "", `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}`, "/model/anthropic.claude-sonnet-4-20250514-v1:0/invoke", map[string]any{"auth_mode": "apikey", "aws_region": "us-east-1"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			credentials := map[string]any{"api_key": "test", "model_mapping": map[string]any{"public": tt.target, tt.target: "must-not-be-used"}}
			for k, v := range tt.credentials {
				credentials[k] = v
			}
			account := &Account{ID: 42, Platform: tt.platform, Type: tt.typ, Concurrency: 1, Status: StatusActive, Credentials: credentials}
			repo := &openAIAccountTestRepo{mockAccountRepoForGemini: mockAccountRepoForGemini{accountsByID: map[int64]*Account{account.ID: account}}}
			upstream := &httpUpstreamRecorder{responses: []*http.Response{newJSONResponse(http.StatusOK, tt.response)}}
			svc := &AccountTestService{accountRepo: repo, httpUpstream: upstream, cfg: &config.Config{}}
			c, rec := newTestContext()
			require.NoError(t, svc.TestAccountConnection(c, account.ID, "public", "", tt.mode, AccountTestOptions{MappingTarget: tt.target}))
			require.Len(t, upstream.requests, 1)
			if tt.path != "" {
				require.Contains(t, upstream.requests[0].URL.Path, tt.path)
			} else {
				require.Equal(t, tt.target, gjson.GetBytes(upstream.bodies[0], "model").String())
			}
			require.Contains(t, rec.Body.String(), `"success":true`)
		})
	}
}

func TestQuickAdaptiveTargetAndPerProtocolOutput(t *testing.T) {
	account := adaptiveCNAccountTestAccount(42, PlatformDeepseek)
	account.Credentials["model_mapping"] = map[string]any{"public": "deepseek-v4-flash", "deepseek-v4-flash": "must-not-be-used"}
	svc, upstream := adaptiveCNAccountTestService(account, adaptiveCNChatTestResponse(), adaptiveCNAnthropicTestResponse(), adaptiveCNResponsesTestResponse())
	c, rec := newTestContext()
	require.NoError(t, svc.TestAccountConnection(c, account.ID, "public", "", "", AccountTestOptions{MappingTarget: "deepseek-v4-flash"}))
	require.Len(t, upstream.bodies, 3)
	for _, b := range upstream.bodies {
		require.Equal(t, "deepseek-v4-flash", gjson.GetBytes(b, "model").String())
	}
	require.Equal(t, 1, strings.Count(rec.Body.String(), `"type":"test_complete"`))
	svc, upstream = adaptiveCNAccountTestService(account, adaptiveCNChatTestResponse(), newJSONResponse(http.StatusOK, "data: {\"type\":\"message_stop\"}\n\n"))
	c, rec = newTestContext()
	require.Error(t, svc.TestAccountConnection(c, account.ID, "public", "", "", AccountTestOptions{MappingTarget: "deepseek-v4-flash"}))
	require.Len(t, upstream.requests, 2)
	require.NotContains(t, rec.Body.String(), `"success":true`)
}

func TestQuickStreamingRequiresValidGeneration(t *testing.T) {
	svc := &AccountTestService{}
	for _, tt := range []struct {
		name, body string
		parse      func(*gin.Context, io.Reader) error
	}{
		{"Gemini empty finish", `data: {"candidates":[{"finishReason":"STOP"}]}` + "\n\n", svc.processGeminiStream},
		{"Gemini error after output", `data: {"candidates":[{"content":{"parts":[{"text":"partial"}]}}]}` + "\n\n" + `data: {"error":{"code":503,"message":"failed"}}` + "\n\ndata: [DONE]\n\n", svc.processGeminiStream},
		{"Claude truncated", `data: {"type":"content_block_delta","delta":{"text":"partial"}}` + "\n\n", svc.processClaudeStream},
		{"OpenAI empty completed", `data: {"type":"response.completed"}` + "\n\n", svc.processOpenAIStream},
		{"Chat content filter", `data: {"choices":[{"delta":{"content":"partial"},"finish_reason":"content_filter"}]}` + "\n\ndata: [DONE]\n\n", svc.processOpenAIChatCompletionsStream},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, rec := newTestContext()
			c.Set(quickAccountTestStateKey, &quickAccountTestState{target: "test"})
			require.Error(t, tt.parse(c, strings.NewReader(tt.body)))
			require.NotContains(t, rec.Body.String(), `"success":true`)
		})
	}
	var completed geminiFallbackCompletion
	text, _ := extractContentFromSSEResponse([]byte("data: {\"response\":"+fallbackOK+"}\n\n"), &completed)
	require.Equal(t, "ok", text)
	require.True(t, completed.healthy())
}

func TestQuickVideoRejectsEmptyContent(t *testing.T) {
	account := &Account{ID: 42, Platform: PlatformGrok, Type: AccountTypeAPIKey, Concurrency: 1, Credentials: map[string]any{"api_key": "test"}}
	upstream := &httpUpstreamRecorder{responses: []*http.Response{newJSONResponse(http.StatusOK, "")}}
	svc := &AccountTestService{httpUpstream: upstream, cfg: &config.Config{}}
	c, rec := newTestContext()
	c.Set(quickAccountTestStateKey, &quickAccountTestState{target: "grok-imagine-video", output: true})
	require.Error(t, svc.emitGrokVideoResult(c, c.Request.Context(), account, "test", "request-id", []byte(`{"status":"done"}`)))
	require.Len(t, upstream.requests, 1)
	require.NotContains(t, rec.Body.String(), `"success":true`)
}

// Use the production ForwardNative fallback loop rather than fabricating
// attempt rows or manually choosing an account's alternate target.
func TestGroupProbeTraceObservesRealGeminiSameAccountFallback(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := &geminiFallbackHTTPStub{geminiSequenceUpstreamStub: geminiSequenceUpstreamStub{responses: []geminiSequenceUpstreamResponse{
		{503, fallback503}, {200, fallbackOK},
	}}}
	repo := &errorPolicyRepoStub{}
	cfg := &config.Config{}
	cfg.Gateway.MaxSameAccountRetriesGemini = 4
	svc := &GeminiMessagesCompatService{accountRepo: repo, rateLimitService: NewRateLimitService(repo, nil, cfg, nil, nil), httpUpstream: upstream, cfg: cfg}
	account := geminiFallbackTestAccount()
	account.Credentials["api_key"] = "test"
	account.Credentials["pool_mode"] = true
	trace := NewGroupProbeTrace(&Group{ID: 1, Platform: PlatformGemini}, "admin-only", nil)
	trace.BeginForward(account)
	ctx := WithGroupProbeTrace(WithGeminiModelFallback(context.Background(), true), trace)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/flash:generateContent", nil).WithContext(ctx)
	result, err := svc.ForwardNative(ctx, c, account, "flash", "generateContent", false, []byte(geminiTransportTestNativeBody))
	require.NoError(t, err)
	require.Equal(t, "B", result.UpstreamModel)
	trace.CompleteForward(account.ID, result.UpstreamModel, err)
	trace.ConfirmTerminal(true, "")
	rows, complete := trace.Snapshot()
	require.True(t, complete)
	require.Len(t, rows, 2)
	require.Len(t, repo.modelRateLimitCalls, 1)
	require.Equal(t, "failed", rows[0].Status)
	require.Equal(t, "A", rows[0].UpstreamModel)
	require.Equal(t, "success", rows[1].Status)
	require.Equal(t, "B", rows[1].UpstreamModel)
	require.Equal(t, account.ID, rows[0].AccountID)
	require.Equal(t, account.ID, rows[1].AccountID)
}
