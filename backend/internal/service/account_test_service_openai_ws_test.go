//go:build unit && !red_old

package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type responsesWSProbeTestDialer struct {
	conn    openAIWSClientConn
	err     error
	status  int
	calls   int
	url     string
	headers http.Header
	proxy   string
	onDial  func(http.Header) error
}

func (d *responsesWSProbeTestDialer) Dial(_ context.Context, url string, headers http.Header, proxy string) (openAIWSClientConn, int, http.Header, error) {
	d.calls++
	d.url, d.headers, d.proxy = url, headers, proxy
	if d.onDial != nil {
		d.err = d.onDial(headers)
	}
	return d.conn, d.status, nil, d.err
}

type responsesWSProbeTestConn struct {
	events []string
	err    error
	writes []any
	closed bool
}

func (c *responsesWSProbeTestConn) WriteJSON(_ context.Context, value any) error {
	c.writes = append(c.writes, value)
	return nil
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
