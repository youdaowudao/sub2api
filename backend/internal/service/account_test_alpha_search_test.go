//go:build unit && !red_old

package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

type alphaSearchTestRepo struct {
	AccountRepository
	account *Account
	reads   int
}

func (r *alphaSearchTestRepo) GetByID(_ context.Context, id int64) (*Account, error) {
	r.reads++
	if r.account == nil || r.account.ID != id {
		return nil, ErrAccountNotFound
	}
	return r.account, nil
}

type alphaSearchTestUpstream struct {
	httpUpstreamRecorder
	accountIDs  []int64
	concurrency int
	cancel      context.CancelFunc
}

func (u *alphaSearchTestUpstream) Do(req *http.Request, proxyURL string, accountID int64, concurrency int) (*http.Response, error) {
	u.accountIDs = append(u.accountIDs, accountID)
	u.concurrency = concurrency
	if u.cancel != nil {
		u.cancel()
		return nil, req.Context().Err()
	}
	return u.httpUpstreamRecorder.Do(req, proxyURL, accountID, concurrency)
}

func alphaSearchTestAccount() *Account {
	proxyID := int64(9)
	return &Account{
		ID: 7, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusError, Concurrency: 3,
		Extra: map[string]any{OpenAIAlphaSearchModeExtraKey: OpenAIAlphaSearchModeDisabled},
		Credentials: map[string]any{
			"api_key": "fixture-key-1", "base_url": "https://fixture.example/v4",
			"model_mapping":           map[string]any{"public-search": "actual-search"},
			"header_override_enabled": true,
			"header_overrides":        map[string]any{"x-fixture": "xx-fixture-header", "x-short": "xz"},
		},
		ProxyID: &proxyID, Proxy: &Proxy{ID: proxyID, Protocol: "http", Host: "proxy.example", Port: 8080, Username: "fixture-user", Password: "fixture-password"},
	}
}

func newAlphaSearchTestService(account *Account, upstream HTTPUpstream) (*AccountTestService, *alphaSearchTestRepo) {
	repo := &alphaSearchTestRepo{account: account}
	cfg := &config.Config{}
	gateway := &OpenAIGatewayService{cfg: cfg, accountRepo: repo, httpUpstream: upstream}
	s := &AccountTestService{accountRepo: repo, cfg: cfg, httpUpstream: upstream}
	s.SetOpenAIGatewayService(gateway)
	return s, repo
}

func TestAccountAlphaSearchTestUsesSavedConnectionWithoutStateChanges(t *testing.T) {
	account := alphaSearchTestAccount()
	body := &passthroughCloseTrackingReadCloser{Reader: strings.NewReader(`{"output":"search content NOT SHOWN","encrypted_output":"fixture ciphertext"}`)}
	upstream := &alphaSearchTestUpstream{httpUpstreamRecorder: httpUpstreamRecorder{resp: &http.Response{StatusCode: http.StatusOK, Body: body}}}
	svc, repo := newAlphaSearchTestService(account, upstream)
	c, rec := newTestContext()
	err := svc.TestAccountConnection(c, account.ID, " public-search ", " fixture query ", " ALPHA_SEARCH ")
	require.NoError(t, err)
	require.Equal(t, 1, repo.reads)
	require.Equal(t, []int64{account.ID}, upstream.accountIDs)
	require.Equal(t, account.Concurrency, upstream.concurrency)
	require.Equal(t, account.Proxy.URL(), upstream.lastProxyURL)
	require.Equal(t, http.MethodPost, upstream.lastReq.Method)
	require.Equal(t, "https://fixture.example/v4/alpha/search", upstream.lastReq.URL.String())
	require.Equal(t, "Bearer fixture-key-1", upstream.lastReq.Header.Get("Authorization"))
	require.Equal(t, []string{"xx-fixture-header"}, upstream.lastReq.Header["x-fixture"])
	require.True(t, HTTPUpstreamRedirectsDisabled(upstream.lastReq.Context()))
	require.Equal(t, HTTPUpstreamProfileOpenAI, HTTPUpstreamProfileFromContext(upstream.lastReq.Context()))
	require.Equal(t, "actual-search", gjson.GetBytes(upstream.lastBody, "model").String())
	require.Equal(t, "fixture query", gjson.GetBytes(upstream.lastBody, "commands.search_query.0.q").String())
	require.NotEmpty(t, gjson.GetBytes(upstream.lastBody, "id").String())
	require.Equal(t, "direct", gjson.GetBytes(upstream.lastBody, "settings.allowed_callers.0").String())
	require.True(t, gjson.GetBytes(upstream.lastBody, "settings.external_web_access").Bool())
	require.True(t, body.closed)
	require.Equal(t, "text/event-stream", rec.Header().Get("Content-Type"))
	require.Contains(t, rec.Body.String(), `"model":"actual-search"`)
	require.Contains(t, rec.Body.String(), "上游 HTTP 200")
	require.Contains(t, rec.Body.String(), "本次返回可识别搜索结果")
	require.Contains(t, rec.Body.String(), `"success":true`)
	for _, forbidden := range []string{"search content NOT SHOWN", "fixture ciphertext", "fixture-key-1", "xx-fixture-header"} {
		require.NotContains(t, rec.Body.String(), forbidden)
	}
	require.Equal(t, StatusError, account.Status)
	require.Equal(t, OpenAIAlphaSearchModeDisabled, account.Extra[OpenAIAlphaSearchModeExtraKey])
}

func TestAccountAlphaSearchTestResultsAndRedaction(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		body    string
		success bool
		want    string
	}{
		{"output", 200, `{"output":"visible only as success"}`, true, "本次返回可识别搜索结果"},
		{"results", 201, `{"results":[{"type":"text_result","url":"https://example.com/private"}]}`, true, "本次返回可识别搜索结果"},
		{"empty", 200, `{"output":" ","results":[]}`, false, "无法确认有效搜索结果"},
		{"encrypted", 200, `{"encrypted_output":"cipher"}`, false, "无法确认有效搜索结果"},
		{"error", 200, `{"output":"not success","error":{"message":"fixture error"}}`, false, "无法确认有效搜索结果"},
		{"invalid_type", 200, `{"output":{"text":"not a string"}}`, false, "无法确认有效搜索结果"},
		{"failed", 200, `{"output":"partial","status":"failed"}`, false, "无法确认有效搜索结果"},
		{"invalid_json", 200, `{"output":"partial"} trailing`, false, "无法确认有效搜索结果"},
		{"redirect", 302, `{}`, false, "测试不跟随重定向，生产会按现有规则跟随"},
		{"403", 403, `{"error":{"message":"临时封禁 fixture-key-1 xx-fixture-header xz fixture-password https://fixture.example/sensitive"}}`, false, "临时封禁"},
		{"404", 404, `{"error":{"message":"not found"}}`, false, "not found"},
		{"429", 429, `{"message":"retry later"}`, false, "retry later"},
		{"503", 503, `<html>fixture-key-1</html>`, false, "未提供可安全展示的提示"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := alphaSearchTestAccount()
			upstream := &alphaSearchTestUpstream{httpUpstreamRecorder: httpUpstreamRecorder{resp: newJSONResponse(tc.status, tc.body)}}
			svc, repo := newAlphaSearchTestService(a, upstream)
			c, rec := newTestContext()
			core, logs := observer.New(zap.InfoLevel)
			c.Request = c.Request.WithContext(logger.IntoContext(c.Request.Context(), zap.New(core)))
			err := svc.TestAccountConnection(c, a.ID, "public-search", "fixture query", AccountTestModeAlphaSearch)
			if tc.success {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
			require.Equal(t, 1, repo.reads)
			require.Len(t, upstream.accountIDs, 1)
			require.Contains(t, rec.Body.String(), tc.want)
			require.Equal(t, tc.success, strings.Contains(rec.Body.String(), `"success":true`))
			for _, secret := range []string{"fixture-key-1", "xx-fixture-header", "xz", "fixture-password", "https://fixture.example", "https://example.com/private", "visible only as success", "not success", "cipher"} {
				require.NotContains(t, rec.Body.String(), secret)
				for _, entry := range logs.All() {
					require.NotContains(t, fmt.Sprint(entry.ContextMap()["error"]), secret)
				}
			}
			require.NotContains(t, rec.Body.String(), "永久")
		})
	}
}

func TestAccountAlphaSearchRejectsScopeAndInputsBeforeUpstream(t *testing.T) {
	for _, tc := range []struct {
		name          string
		change        func(*Account)
		model, prompt string
		options       AccountTestOptions
	}{
		{name: "oauth", change: func(a *Account) { a.Type = AccountTypeOAuth }, model: "model", prompt: "query"},
		{name: "grok", change: func(a *Account) { a.Platform = PlatformGrok }, model: "model", prompt: "query"},
		{name: "shadow", change: func(a *Account) { parent := int64(99); a.ParentAccountID = &parent }, model: "model", prompt: "query"},
		{name: "video", change: func(a *Account) { a.Credentials["openai_videos"] = nil }, model: "model", prompt: "query"},
		{name: "synthetic", change: func(a *Account) { a.Extra["synthetic_ui_test"] = true }, model: "model", prompt: "query"},
		{name: "empty_model", model: " ", prompt: "query"},
		{name: "empty_query", model: "model", prompt: " "},
		{name: "mapping", model: "model", prompt: "query", options: AccountTestOptions{MappingTarget: "target"}},
		{name: "media", model: "model", prompt: "query", options: AccountTestOptions{ImageDataURL: "fixture"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := alphaSearchTestAccount()
			if tc.change != nil {
				tc.change(a)
			}
			upstream := &alphaSearchTestUpstream{}
			svc, repo := newAlphaSearchTestService(a, upstream)
			c, rec := newTestContext()
			require.Error(t, svc.TestAccountConnection(c, a.ID, tc.model, tc.prompt, AccountTestModeAlphaSearch, tc.options))
			require.Equal(t, 1, repo.reads)
			require.Empty(t, upstream.accountIDs)
			require.Contains(t, rec.Body.String(), `"type":"error"`)
			require.NotContains(t, rec.Body.String(), `"type":"test_start"`)
		})
	}
}

func TestAccountAlphaSearchTestFailuresDoNotExposeTransportOrPartialBody(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		upstream   *alphaSearchTestUpstream
		cancel     bool
		limit      int64
	}{
		{"network", "请求上游搜索失败", &alphaSearchTestUpstream{httpUpstreamRecorder: httpUpstreamRecorder{err: errors.New("raw fixture-key-1")}}, false, 0},
		{"timeout", "请求上游搜索超时", &alphaSearchTestUpstream{httpUpstreamRecorder: httpUpstreamRecorder{err: context.DeadlineExceeded}}, false, 0},
		{"cancel", "搜索测试已取消", &alphaSearchTestUpstream{}, true, 0},
		{"oversize", "上游搜索响应超过读取上限", &alphaSearchTestUpstream{httpUpstreamRecorder: httpUpstreamRecorder{resp: newJSONResponse(200, strings.Repeat("x", 50))}}, false, 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := alphaSearchTestAccount()
			svc, repo := newAlphaSearchTestService(a, tc.upstream)
			if tc.limit > 0 {
				svc.openaiGatewayService.cfg.Gateway.UpstreamResponseReadMaxBytes = tc.limit
			}
			c, rec := newTestContext()
			ctx, cancel := context.WithCancel(c.Request.Context())
			defer cancel()
			c.Request = c.Request.WithContext(ctx)
			if tc.cancel {
				tc.upstream.cancel = cancel
			}
			require.Error(t, svc.TestAccountConnection(c, a.ID, "public-search", "fixture query", AccountTestModeAlphaSearch))
			require.Equal(t, 1, repo.reads)
			require.Len(t, tc.upstream.accountIDs, 1)
			require.Contains(t, rec.Body.String(), tc.want)
			require.NotContains(t, rec.Body.String(), "fixture-key-1")
			require.NotContains(t, rec.Body.String(), `"success":true`)
		})
	}
}

func TestAccountAlphaSearchSummaryBoundsUTF8(t *testing.T) {
	a := alphaSearchTestAccount()
	req, err := http.NewRequest(http.MethodPost, "https://fixture.example", nil)
	require.NoError(t, err)
	body := append([]byte(`{"error":{"message":"`), bytes.Repeat([]byte("汉"), 2048)...)
	body = append(body, []byte(`"}}`)...)
	summary := alphaSearchTestSummary(a, req, "fixture-key-1", body)
	require.True(t, utf8.ValidString(summary))
	require.LessOrEqual(t, len(summary), 2048)
	require.NotEmpty(t, summary)
}
