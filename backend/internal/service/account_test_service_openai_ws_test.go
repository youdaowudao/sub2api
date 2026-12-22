//go:build unit && !red_old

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

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type responsesWSProbeTestDialer struct {
	conn            openAIWSClientConn
	err             error
	status          int
	calls           int
	url             string
	headers         http.Header
	responseHeaders http.Header
	proxy           string
	onDial          func(http.Header) error
}

func (d *responsesWSProbeTestDialer) Dial(_ context.Context, url string, headers http.Header, proxy string) (openAIWSClientConn, int, http.Header, error) {
	d.calls++
	d.url, d.headers, d.proxy = url, headers, proxy
	if d.onDial != nil {
		d.err = d.onDial(headers)
	}
	return d.conn, d.status, d.responseHeaders, d.err
}

type responsesWSProbeTestConn struct {
	events   []string
	err      error
	writeErr error
	writes   []any
	closed   bool
}

func (c *responsesWSProbeTestConn) WriteJSON(_ context.Context, value any) error {
	c.writes = append(c.writes, value)
	return c.writeErr
}

func (c *responsesWSProbeTestConn) ReadMessage(_ context.Context) ([]byte, error) {
	if len(c.events) > 0 {
		event := c.events[0]
		c.events = c.events[1:]
		return []byte(event), nil
	}
	if c.err != nil {
		return nil, c.err
	}
	return nil, io.EOF
}

func (*responsesWSProbeTestConn) Ping(context.Context) error { return nil }
func (c *responsesWSProbeTestConn) Close() error {
	c.closed = true
	return nil
}

type responsesWSProbeHTTPSpy struct{ calls int }

func (s *responsesWSProbeHTTPSpy) Do(*http.Request, string, int64, int) (*http.Response, error) {
	s.calls++
	return nil, errors.New("unexpected HTTP request")
}
func (s *responsesWSProbeHTTPSpy) DoWithTLS(*http.Request, string, int64, int, *tlsfingerprint.Profile) (*http.Response, error) {
	s.calls++
	return nil, errors.New("unexpected HTTP request")
}

func TestAccountResponsesWSProbeSingleRequest(t *testing.T) {
	for _, tc := range []struct {
		name       string
		events     []string
		readErr    error
		wantPass   bool
		wantFailed bool
	}{
		{"completed without text or status", []string{`{"type":"response.created","response":{"id":"resp_a"}}`, `{"type":"response.completed","response":{"id":"resp_a"}}`}, nil, true, false},
		{"done with completed status", []string{`{"type":"response.done","response":{"id":"resp_a","status":"completed"}}`}, nil, true, false},
		{"done without status", []string{`{"type":"response.done","response":{"id":"resp_a"}}`}, nil, false, false},
		{"completed missing ID", []string{`{"type":"response.completed","response":{"status":"completed"}}`}, nil, false, false},
		{"completed but contradictory status", []string{`{"type":"response.completed","response":{"id":"resp_a","status":"failed"}}`}, nil, false, false},
		{"malformed completion", []string{`{"type":"response.completed","response":{"id":"resp_a"}`}, nil, false, true},
		{"only upgraded", nil, io.EOF, false, false},
		{"timeout", nil, context.DeadlineExceeded, false, false},
		{"upstream unavailable", []string{`{"type":"error","error":{"code":"model_not_found","message":"no eligible channel"}}`}, nil, false, true},
		{"failed event", []string{`{"type":"response.failed","response":{"error":{"message":"model rejected"}}}`}, nil, false, true},
		{"different websocket protocol", []string{`{"type":"session.created","session":{"id":"rt"}}`}, nil, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := &Account{
				ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusError,
				Credentials: map[string]any{"api_key": "fixture-only", "base_url": "https://example.com/v1", "model_mapping": map[string]any{"alias": "mapped-model"}},
				Extra:       map[string]any{"openai_apikey_responses_websockets_v2_mode": "off", "openai_responses_supported": false},
			}
			repo := &openAIAccountTestRepo{mockAccountRepoForGemini: mockAccountRepoForGemini{accountsByID: map[int64]*Account{account.ID: account}}}
			conn := &responsesWSProbeTestConn{events: tc.events, err: tc.readErr}
			dialer := &responsesWSProbeTestDialer{conn: conn}
			transport := &responsesWSProbeHTTPSpy{}
			cfg := &config.Config{}
			svc := &AccountTestService{accountRepo: repo, cfg: cfg, httpUpstream: transport, responsesWSDialer: dialer,
				openaiGatewayService: &OpenAIGatewayService{accountRepo: repo, cfg: cfg, httpUpstream: transport}}
			c, recorder := newTestContext()

			err := svc.TestAccountConnection(c, account.ID, "alias", "", " RESPONSES_WS ")
			require.Equal(t, tc.wantPass, err == nil)
			body := recorder.Body.String()
			require.Equal(t, tc.wantPass, containsAccountTestCompletion(body))
			require.Equal(t, tc.wantFailed, containsAccountTestFailure(body))
			require.Contains(t, body, "WS 握手成功")
			require.Equal(t, 1, dialer.calls)
			require.Len(t, conn.writes, 1)
			payload, ok := conn.writes[0].(map[string]any)
			require.True(t, ok)
			require.Equal(t, "response.create", payload["type"])
			require.Equal(t, "mapped-model", payload["model"])
			require.Equal(t, false, payload["store"])
			require.NotContains(t, payload, "previous_response_id")
			require.Equal(t, "wss://example.com/v1/responses", dialer.url)
			require.Equal(t, "Bearer fixture-only", dialer.headers.Get("Authorization"))
			require.Equal(t, openAIWSBetaV2Value, dialer.headers.Get("OpenAI-Beta"))
			require.True(t, conn.closed)
			require.Zero(t, transport.calls)
			require.Zero(t, repo.clearedErrorID)
			require.Zero(t, repo.setErrorID)
			require.Nil(t, repo.updatedExtra)
		})
	}
}

func TestAccountResponsesWSProbeRedactsHandshakeAndDoesNotFallback(t *testing.T) {
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "synthetic-sensitive-key", "base_url": "https://example.com"}}
	repo := &mockAccountRepoForGemini{accountsByID: map[int64]*Account{account.ID: account}}
	dialer := &responsesWSProbeTestDialer{status: 401, err: &openAIWSHandshakeError{
		Err: errors.New("handshake rejected"), Body: []byte(`{"error":"invalid synthetic-sensitive-key"}`),
	}}
	cfg := &config.Config{}
	upstream := &responsesWSProbeHTTPSpy{}
	svc := &AccountTestService{accountRepo: repo, httpUpstream: upstream, responsesWSDialer: dialer,
		openaiGatewayService: &OpenAIGatewayService{accountRepo: repo, cfg: cfg}}
	c, rec := newTestContext()
	err := svc.TestAccountConnection(c, account.ID, "", "", AccountTestModeResponsesWS)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "synthetic-sensitive-key")
	require.NotContains(t, rec.Body.String(), "synthetic-sensitive-key")
	require.Contains(t, rec.Body.String(), "HTTP 401")
	require.Contains(t, rec.Body.String(), `"model":"gpt-6.2-sol"`)
	require.True(t, containsAccountTestFailure(rec.Body.String()))
	require.False(t, containsAccountTestCompletion(rec.Body.String()))
	require.Zero(t, upstream.calls)
}

func containsAccountTestCompletion(body string) bool {
	return containsAccountTestEvent(body, "test_complete")
}

func containsAccountTestFailure(body string) bool {
	return containsAccountTestEvent(body, "error")
}

func containsAccountTestEvent(body, event string) bool {
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "data: ") && gjson.Get(strings.TrimPrefix(line, "data: "), "type").String() == event {
			return true
		}
	}
	return false
}

type responsesWSProbeCountingRepo struct {
	mockAccountRepoForGemini
	reads []int64
}

func (r *responsesWSProbeCountingRepo) GetByID(ctx context.Context, id int64) (*Account, error) {
	r.reads = append(r.reads, id)
	return r.mockAccountRepoForGemini.GetByID(ctx, id)
}

func TestAccountResponsesWSProbeOAuthShadowUsesSavedIdentityAndProxy(t *testing.T) {
	parent := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth,
		Credentials: map[string]any{"access_token": "synthetic-parent-token", "chatgpt_account_id": "synthetic-parent-id"}}
	proxy := &Proxy{ID: 3, Protocol: "http", Host: "127.0.0.1", Port: 8421}
	shadow := &Account{ID: 2, Platform: PlatformOpenAI, Type: AccountTypeOAuth, ParentAccountID: &parent.ID,
		ProxyID: &proxy.ID, Proxy: proxy, Credentials: map[string]any{"model_mapping": map[string]any{"alias": "gpt-5.4"}}}
	repo := &responsesWSProbeCountingRepo{mockAccountRepoForGemini: mockAccountRepoForGemini{accountsByID: map[int64]*Account{parent.ID: parent, shadow.ID: shadow}}}
	conn := &responsesWSProbeTestConn{events: []string{`{"type":"response.completed","response":{"id":"resp_a"}}`}}
	dialer := &responsesWSProbeTestDialer{conn: conn}
	cfg := &config.Config{}
	svc := &AccountTestService{accountRepo: repo, responsesWSDialer: dialer,
		openaiGatewayService: &OpenAIGatewayService{accountRepo: repo, cfg: cfg}}
	c, rec := newTestContext()

	require.NoError(t, svc.TestAccountConnection(c, shadow.ID, "alias", "", AccountTestModeResponsesWS))
	require.Equal(t, []int64{shadow.ID, parent.ID, parent.ID}, repo.reads)
	require.Equal(t, "wss://chatgpt.com/backend-api/codex/responses", dialer.url)
	require.Equal(t, "Bearer synthetic-parent-token", dialer.headers.Get("Authorization"))
	require.Equal(t, "synthetic-parent-id", dialer.headers.Get("chatgpt-account-id"))
	require.Equal(t, proxy.URL(), dialer.proxy)
	require.Contains(t, rec.Body.String(), "gpt-5.4")
	require.True(t, containsAccountTestCompletion(rec.Body.String()))
}

func TestAccountResponsesWSProbeDoesNotRegisterMissingAgentTask(t *testing.T) {
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth,
		Credentials: map[string]any{openAIAuthModeCredentialKey: OpenAIAuthModeAgentIdentity}}
	repo := &mockAccountRepoForGemini{accountsByID: map[int64]*Account{account.ID: account}}
	dialer := &responsesWSProbeTestDialer{}
	svc := &AccountTestService{accountRepo: repo, responsesWSDialer: dialer,
		openaiGatewayService: &OpenAIGatewayService{accountRepo: repo, cfg: &config.Config{}}}
	c, rec := newTestContext()

	require.Error(t, svc.TestAccountConnection(c, account.ID, "", "", AccountTestModeResponsesWS))
	require.Zero(t, dialer.calls)
	require.Contains(t, rec.Body.String(), "测试未确认")
	require.False(t, containsAccountTestCompletion(rec.Body.String()))
	require.False(t, containsAccountTestFailure(rec.Body.String()))
}

func TestAccountResponsesWSProbeAgentIdentityErrors(t *testing.T) {
	key, privateKey := newTestAgentIdentityKey(t)
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Credentials: map[string]any{
			openAIAuthModeCredentialKey: OpenAIAuthModeAgentIdentity,
			"agent_private_key":         privateKey, "agent_runtime_id": key.runtimeID, "task_id": key.taskID,
		}}
		repo := &mockAccountRepoForGemini{accountsByID: map[int64]*Account{account.ID: account}}
		var nakedAssertion string
		dialer := &responsesWSProbeTestDialer{status: status, onDial: func(headers http.Header) error {
			nakedAssertion = strings.TrimPrefix(headers.Get("Authorization"), "AgentAssertion ")
			return &openAIWSHandshakeError{Err: errors.New("handshake rejected"), Body: []byte(`{"code":"task_expired","message":"` + key.runtimeID + " " + nakedAssertion + `"}`)}
		}}
		upstream := &responsesWSProbeHTTPSpy{}
		svc := &AccountTestService{accountRepo: repo, responsesWSDialer: dialer, httpUpstream: upstream,
			openaiGatewayService: &OpenAIGatewayService{accountRepo: repo, cfg: &config.Config{}}}
		c, rec := newTestContext()
		err := svc.TestAccountConnection(c, account.ID, "", "", AccountTestModeResponsesWS)
		require.Error(t, err)
		require.NotEmpty(t, nakedAssertion)
		require.NotContains(t, rec.Body.String(), key.runtimeID)
		require.NotContains(t, rec.Body.String(), nakedAssertion)
		require.NotContains(t, err.Error(), nakedAssertion)
		require.Equal(t, status == http.StatusForbidden, containsAccountTestFailure(rec.Body.String()))
		require.False(t, containsAccountTestCompletion(rec.Body.String()))
		require.Equal(t, 1, dialer.calls)
		require.Zero(t, upstream.calls)
	}
}

func findResponsesWSProbeEvent(t *testing.T, body, name string) gjson.Result {
	t.Helper()
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		event := gjson.Parse(strings.TrimPrefix(line, "data: "))
		if event.Get("type").String() == name {
			return event.Get("data")
		}
	}
	t.Fatalf("missing probe event %s", name)
	return gjson.Result{}
}

func TestAccountResponsesWSProbeHandshakeObservations(t *testing.T) {
	for _, tc := range []struct {
		name, declaration string
		wantLimit         int64
	}{
		{"128 MiB", "134217728", 128 << 20},
		{"64 MiB", "67108864", 64 << 20},
		{"other valid size", "1048577", 1048577},
		{"missing", "", 0},
		{"invalid", "no-limit", 0},
		{"negative", "-10", 0},
		{"outside parser range", "4294967296", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := &Account{ID: 91251, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
				Credentials: map[string]any{"api_key": "fixture-secret-token", "base_url": "https://example.com/v1"}}
			repo := &responsesWSProbeCountingRepo{mockAccountRepoForGemini: mockAccountRepoForGemini{accountsByID: map[int64]*Account{account.ID: account}}}
			headers := make(http.Header)
			if tc.declaration != "" {
				headers.Set(openAIWSMaxMessageBytesHeader, tc.declaration)
			}
			headers.Set("Sec-WebSocket-Extensions", "permessage-deflate; server_no_context_takeover")
			headers.Set("Sec-WebSocket-Protocol", "responses-v2")
			headers.Set("X-Request-Id", "req_fixture_request_123")
			headers.Set("x-codex-primary-used-percent", "NaN")
			headers.Set("x-codex-secondary-used-percent", "0")
			headers.Set("x-codex-secondary-window-minutes", "300")
			headers.Set("x-ratelimit-remaining-requests", "12")
			headers.Set("x-ratelimit-limit-requests", "50")
			headers.Set("x-ratelimit-reset-tokens", "2s")
			headers.Set("x-codex-credits-has-credits", "false")
			headers.Set("x-codex-credits-balance", "3.25")
			headers.Set("Set-Cookie", "example=fixture-cookie-secret; Path=/")
			headers.Set("X-Codex-Turn-State", "fixture-turn-state")
			headers.Set("Authorization", "Bearer fixture-response-token")
			conn := &responsesWSProbeTestConn{events: []string{
				`{"type":"codex.response.metadata","headers":{"x-ratelimit-remaining-tokens":["321"],"x-ratelimit-limit-requests":["40","50"],"x-codex-turn-state":"fixture-event-state"}}`,
				`{"type":"codex.rate_limits","metered_limit_name":"codex","rate_limits":{"primary":{"used_percent":5.5,"window_minutes":300,"reset_at":1800000000}},"credits":{"unlimited":false,"has_credits":true,"balance":"20.5"}}`,
				`{"type":"response.completed","response":{"id":"resp_fixture","model":"reported-model","output":[{"text":"fixture-body-must-not-leak"}],"usage":{"input_tokens":4,"output_tokens":2}}}`,
			}}
			dialer := &responsesWSProbeTestDialer{conn: conn, status: 101, responseHeaders: headers}
			upstream := &responsesWSProbeHTTPSpy{}
			svc := &AccountTestService{accountRepo: repo, responsesWSDialer: dialer, httpUpstream: upstream,
				openaiGatewayService: &OpenAIGatewayService{accountRepo: repo, cfg: &config.Config{}}}
			prior := make(http.Header)
			prior.Set(openAIWSMaxMessageBytesHeader, "3145728")
			openAIWSUpstreamMessageLimits.record(account.ID, prior, time.Now())
			t.Cleanup(func() { openAIWSUpstreamMessageLimits.record(account.ID, nil, time.Now()) })
			c, rec := newTestContext()
			require.NoError(t, svc.TestAccountConnection(c, account.ID, "", "", AccountTestModeResponsesWS))
			body := rec.Body.String()
			handshake := findResponsesWSProbeEvent(t, body, "ws_probe_handshake")
			require.True(t, handshake.Get("connected").Bool())
			require.EqualValues(t, 101, handshake.Get("http_status").Int())
			require.True(t, handshake.Get("elapsed_ms").Exists())
			if tc.wantLimit > 0 {
				require.Equal(t, tc.wantLimit, handshake.Get("max_message_bytes").Int())
			} else {
				require.False(t, handshake.Get("max_message_bytes").Exists())
			}
			require.Equal(t, "permessage-deflate; server_no_context_takeover", handshake.Get("compression").String())
			require.Equal(t, "responses-v2", handshake.Get("subprotocol").String())
			require.Equal(t, "req***123", handshake.Get("request_id").String())
			require.False(t, handshake.Get("rate_limits.codex.primary_used_percent").Exists())
			require.True(t, handshake.Get("rate_limits.codex.secondary_used_percent").Exists())
			require.EqualValues(t, 0, handshake.Get("rate_limits.codex.secondary_used_percent").Float())
			require.EqualValues(t, 12, handshake.Get("rate_limits.requests.remaining").Int())
			require.True(t, handshake.Get("rate_limits.tokens.reset_at").Exists())
			require.True(t, handshake.Get("rate_limits.has_credits").Exists())
			require.False(t, handshake.Get("rate_limits.has_credits").Bool())
			require.EqualValues(t, 3.25, handshake.Get("rate_limits.credit_balance").Float())
			generation := findResponsesWSProbeEvent(t, body, "ws_probe_generation")
			require.True(t, generation.Get("elapsed_ms").Exists())
			require.Equal(t, "reported-model", generation.Get("reported_model").String())
			require.EqualValues(t, 4, generation.Get("usage.input_tokens").Int())
			require.EqualValues(t, 2, generation.Get("usage.output_tokens").Int())
			require.EqualValues(t, 321, generation.Get("metadata_rate_limits.tokens.remaining").Int())
			require.False(t, generation.Get("metadata_rate_limits.requests.limit").Exists())
			require.EqualValues(t, 5.5, generation.Get("codex_rate_limits.codex.primary_used_percent").Float())
			require.EqualValues(t, 1800000000, generation.Get("codex_rate_limits.primary_reset_at").Int())
			require.EqualValues(t, 20.5, generation.Get("codex_rate_limits.credit_balance").Float())
			for _, secret := range []string{"fixture-secret-token", "fixture-cookie-secret", "fixture-turn-state", "fixture-response-token", "fixture-event-state", "fixture-body-must-not-leak", "req_fixture_request_123"} {
				require.NotContains(t, body, secret)
			}
			require.True(t, containsAccountTestCompletion(body))
			require.Equal(t, 1, dialer.calls)
			require.Len(t, conn.writes, 1)
			require.Zero(t, upstream.calls)
			require.Equal(t, []int64{account.ID}, repo.reads)
			limit, ok := openAIWSUpstreamMessageLimits.lookup(account.ID, time.Now())
			require.True(t, ok)
			require.EqualValues(t, 3145728, limit)
		})
	}
}

func TestAccountResponsesWSProbeKeepsHandshakeOnGenerationFailure(t *testing.T) {
	for _, tc := range []struct {
		name              string
		readErr, writeErr error
		events            []string
		wantClose         int
		wantFailure       bool
	}{
		{name: "upstream close", events: []string{`{"type":"codex.response.metadata","headers":{"x-codex-turn-state":"fixture-event-state","set-cookie":["state=fixture-event-cookie; Path=/"],"authorization":"Bearer fixture-event-auth"}}`}, readErr: coderws.CloseError{Code: coderws.StatusMessageTooBig, Reason: "too large fixture-cookie-secret fixture-event-state fixture-event-cookie fixture-event-auth"}, wantClose: 1009, wantFailure: true},
		{name: "normal close", readErr: coderws.CloseError{Code: coderws.StatusNormalClosure, Reason: "closing"}, wantClose: 1000},
		{name: "write failure", writeErr: errors.New("write refused"), wantFailure: true},
		{name: "failed event", events: []string{`{"type":"codex.rate_limits","metered_limit_name":"fixture-meter-state","rate_limits":{"primary":{"used_percent":2}}}`, `{"type":"response.failed","response":{"model":"fixture-error-state","error":{"message":"upstream rejected model fixture-error-state","headers":{"X-Codex-Turn-State":"fixture-error-state","X-Codex-Turn-Metadata":"fixture-meter-state","retry-after-ms":1500}}}}`}, wantFailure: true},
		{name: "incomplete reason", events: []string{`{"type":"response.incomplete","response":{"incomplete_details":{"reason":"max_output_tokens"}}}`}, wantFailure: true},
		{name: "failed event without headers", events: []string{`{"type":"response.failed","response":{"error":{"message":"upstream rejected model"}}}`}, wantFailure: true},
		{name: "timeout", readErr: context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "fixture-only"}}
			repo := &mockAccountRepoForGemini{accountsByID: map[int64]*Account{account.ID: account}}
			headers := make(http.Header)
			headers.Set(openAIWSMaxMessageBytesHeader, "67108864")
			headers.Set("Set-Cookie", "name=fixture-cookie-secret")
			conn := &responsesWSProbeTestConn{err: tc.readErr, writeErr: tc.writeErr, events: tc.events}
			dialer := &responsesWSProbeTestDialer{status: 101, conn: conn, responseHeaders: headers}
			svc := &AccountTestService{accountRepo: repo, responsesWSDialer: dialer, openaiGatewayService: &OpenAIGatewayService{accountRepo: repo, cfg: &config.Config{}}}
			c, rec := newTestContext()
			require.Error(t, svc.TestAccountConnection(c, account.ID, "", "", AccountTestModeResponsesWS))
			body := rec.Body.String()
			require.EqualValues(t, 67108864, findResponsesWSProbeEvent(t, body, "ws_probe_handshake").Get("max_message_bytes").Int())
			generation := findResponsesWSProbeEvent(t, body, "ws_probe_generation")
			if tc.wantClose != 0 {
				require.EqualValues(t, tc.wantClose, generation.Get("close_code").Int())
				require.NotEmpty(t, generation.Get("close_reason").String())
			} else {
				require.False(t, generation.Get("close_code").Exists())
			}
			for _, sensitive := range []string{"fixture-cookie-secret", "fixture-event-state", "fixture-event-cookie", "fixture-event-auth", "fixture-error-state", "fixture-meter-state"} {
				require.NotContains(t, body, sensitive)
			}
			if tc.name == "failed event" {
				require.EqualValues(t, 1500, generation.Get("metadata_rate_limits.retry_after_ms").Int())
				require.Contains(t, generation.Get("reported_model").String(), "redacted")
				require.Contains(t, generation.Get("codex_rate_limits.metered_limit").String(), "redacted")
			}
			if tc.name == "incomplete reason" {
				require.Contains(t, body, "max_output_tokens")
			}
			require.Equal(t, tc.wantFailure, containsAccountTestFailure(body))
			require.False(t, containsAccountTestCompletion(body))
			require.Equal(t, 1, dialer.calls)
			require.Len(t, conn.writes, 1)
		})
	}
}

func TestAccountResponsesWSProbeFailedHandshakeObservations(t *testing.T) {
	for _, tc := range []struct{ name, body, reason string }{
		{"standard error", `{"error":{"message":"try again soon"},"body":"fixture-private-body"}`, "try again soon"},
		{"oauth error", `{"error":"invalid_token","error_description":"account disabled","body":"fixture-private-body"}`, "account disabled"},
		{"validation error", `{"detail":[{"msg":"Field required","input":"fixture-private-body"}]}`, "Field required"},
		{"truncated JSON", `{"error":{"message":"model unavailable"},"body":"fixture-private-body`, "model unavailable"},
		{"plain text", `upstream unavailable`, "upstream unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "fixture-only"}}
			repo := &mockAccountRepoForGemini{accountsByID: map[int64]*Account{account.ID: account}}
			headers := make(http.Header)
			headers.Set(openAIWSMaxMessageBytesHeader, "67108864")
			headers.Set("Retry-After", "42")
			headers.Set("X-Codex-Primary-Used-Percent", "+Inf")
			dialer := &responsesWSProbeTestDialer{status: 429, responseHeaders: headers, err: &openAIWSHandshakeError{
				Err: errors.New("handshake rejected"), Body: []byte(tc.body),
			}}
			svc := &AccountTestService{accountRepo: repo, responsesWSDialer: dialer, openaiGatewayService: &OpenAIGatewayService{accountRepo: repo, cfg: &config.Config{}}}
			c, rec := newTestContext()
			require.Error(t, svc.TestAccountConnection(c, account.ID, "", "", AccountTestModeResponsesWS))
			body := rec.Body.String()
			handshake := findResponsesWSProbeEvent(t, body, "ws_probe_handshake")
			require.False(t, handshake.Get("connected").Bool())
			require.EqualValues(t, 429, handshake.Get("http_status").Int())
			require.False(t, handshake.Get("max_message_bytes").Exists())
			require.EqualValues(t, 42, handshake.Get("rate_limits.retry_after_seconds").Int())
			require.False(t, handshake.Get("rate_limits.codex").Exists())
			require.Contains(t, body, tc.reason)
			require.NotContains(t, body, "fixture-private-body")
			require.False(t, containsAccountTestEvent(body, "ws_probe_generation"))
		})
	}
}

func TestCoderOpenAIWSProbeDialReturnsActualStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(openAIWSMaxMessageBytesHeader, "134217728")
		conn, err := coderws.Accept(w, r, &coderws.AcceptOptions{CompressionMode: coderws.CompressionContextTakeover})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		_, _, _ = conn.Read(r.Context())
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, status, headers, err := newDefaultOpenAIWSClientDialer().Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil, "")
	require.NoError(t, err)
	defer conn.(openAIWSForceCloser).CloseNow()
	require.Equal(t, http.StatusSwitchingProtocols, status)
	require.Equal(t, "134217728", headers.Get(openAIWSMaxMessageBytesHeader))
	require.Contains(t, headers.Get("Sec-WebSocket-Extensions"), "permessage-deflate")
}
