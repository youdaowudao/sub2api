//go:build unit && !red_old

package service

import (
	"context"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestWhitelistModelRoutedTestDoesNotFetchUnverifiedDirectory(t *testing.T) {
	for _, tc := range []string{"cold", "refreshing-cold", "stale", "unverified", "changed-credential", "changed-header", "changed-proxy", "model-missing"} {
		t.Run(tc, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				account := commandCodeTestAccount(601)
				base := "http://cc-whitelist-" + tc + ".example/provider/v1"
				account.Credentials["api_base_urls"] = map[string]any{APIProtocolChatCompletions: base, APIProtocolResponses: base}
				url := buildOpenAIModelsURL(base)
				key := modelProtocolCatalogKey(account, url)
				proof := modelProtocolCatalogConnectionProof(modelProtocolCatalogHeaders(account, url), "")
				models := map[string][]string{"vendor/responses-only": {APIProtocolResponses}}
				now := time.Now()
				switch tc {
				case "cold":
				case "refreshing-cold":
					upstreamModelProtocols.mu.Lock()
					entry := upstreamModelProtocols.entryLocked(key)
					entry.refreshing = true
					entry.done = make(chan struct{})
					entry.firstLoadDeadline = now.Add(modelProtocolCatalogFirstLoadWait)
					upstreamModelProtocols.mu.Unlock()
				case "stale":
					upstreamModelProtocols.store(key, models, nil, now.Add(-modelProtocolCatalogTTL), proof)
				case "unverified":
					upstreamModelProtocols.store(key, models, nil, now)
				case "changed-credential":
					upstreamModelProtocols.store(key, models, nil, now, proof)
					account.Credentials["api_key"] = "synthetic-replaced-key"
				case "changed-header":
					upstreamModelProtocols.store(key, models, nil, now, proof)
					account.Credentials["header_override_enabled"] = true
					account.Credentials["header_overrides"] = map[string]any{"X-Tenant": "different-tenant"}
				case "changed-proxy":
					upstreamModelProtocols.store(key, models, nil, now, proof)
					proxyID := int64(1)
					account.ProxyID = &proxyID
					account.Proxy = &Proxy{ID: proxyID, Protocol: "http", Host: "proxy.example", Port: 8080}
				case "model-missing":
					upstreamModelProtocols.store(key, map[string][]string{"other": {APIProtocolResponses}}, nil, now, proof)
				}
				t.Cleanup(func() {
					upstreamModelProtocols.mu.Lock()
					delete(upstreamModelProtocols.entries, key)
					upstreamModelProtocols.mu.Unlock()
				})
				upstream := &commandCodeAlphaUpstream{responses: map[string]commandCodeAlphaResponse{
					"/provider/v1/models": {status: http.StatusOK, body: `{"data":[{"id":"vendor/responses-only","supported_endpoints":["/responses"]}]}`},
				}}
				svc := &AccountTestService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream,
					openaiGatewayService: &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}}
				c, recorder := newTestContext()
				c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), whitelistProbeGuardKey{}, &whitelistProbeGuard{}))
				err := svc.testModelRoutedAccountConnection(c, account, "vendor/responses-only", "hi")
				synctest.Wait()
				require.ErrorContains(t, err, "无法确认模型的上游协议")
				require.Contains(t, recorder.Body.String(), "未发起请求")
				require.NotContains(t, recorder.Body.String(), `"type":"test_start"`)
				require.Empty(t, upstream.requests, "neither directory nor generation may be sent")
				require.Equal(t, now, time.Now(), "strict lookup must not wait on a refresh")
				if tc == "cold" {
					upstreamModelProtocols.mu.Lock()
					entry := upstreamModelProtocols.entries[key]
					upstreamModelProtocols.mu.Unlock()
					require.Nil(t, entry, "strict read does not create a catalog entry")
				}
			})
		})
	}
}

func TestWhitelistModelRoutedTestReusesOrdinaryFreshCatalog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		account := commandCodeTestAccount(602)
		base := "http://cc-whitelist-ordinary-refresh.example/provider/v1"
		account.Credentials["api_base_urls"] = map[string]any{APIProtocolChatCompletions: base, APIProtocolResponses: base}
		key := modelProtocolCatalogKey(account, buildOpenAIModelsURL(base))
		t.Cleanup(func() {
			upstreamModelProtocols.mu.Lock()
			delete(upstreamModelProtocols.entries, key)
			upstreamModelProtocols.mu.Unlock()
		})
		upstream := &commandCodeAlphaUpstream{responses: map[string]commandCodeAlphaResponse{
			"/provider/v1/models": {status: http.StatusOK, body: `{"data":[{"id":"vendor/responses-only","supported_endpoints":["/responses"]}]}`},
			"/provider/v1/responses": {status: http.StatusOK, body: `data: {"type":"response.output_text.delta","delta":"responses ok"}

data: {"type":"response.completed"}

`},
		}}
		svc := &AccountTestService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream,
			openaiGatewayService: &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}}
		c, _ := newTestContext()
		require.NoError(t, svc.testModelRoutedAccountConnection(c, account, "vendor/responses-only", "hi"))
		synctest.Wait()
		require.Len(t, upstream.requests, 2, "ordinary account test still loads the cold catalog and selects its endpoint")
		require.Equal(t, http.MethodGet, upstream.requests[0].Method)
		require.Equal(t, "/provider/v1/models", upstream.requests[0].URL.Path)
		require.Equal(t, http.MethodPost, upstream.requests[1].Method)
		require.Equal(t, "/provider/v1/responses", upstream.requests[1].URL.Path)

		strict, _ := newTestContext()
		strict.Request = strict.Request.WithContext(context.WithValue(strict.Request.Context(), whitelistProbeGuardKey{}, &whitelistProbeGuard{}))
		require.NoError(t, svc.testModelRoutedAccountConnection(strict, account, "vendor/responses-only", "hi"))
		synctest.Wait()
		require.Len(t, upstream.requests, 3, "strict test reuses the verified directory without a new GET")
		require.Equal(t, http.MethodPost, upstream.requests[2].Method)
		require.Equal(t, "/provider/v1/responses", upstream.requests[2].URL.Path)
	})
}

func TestWhitelistModelRoutedProtocolUsesSavedRulesWithoutDirectory(t *testing.T) {
	account := commandCodeTestAccount(603)
	account.Credentials["api_base_urls"] = map[string]any{APIProtocolChatCompletions: "http://cc-whitelist-pinned.example/provider/v1"}
	account.Credentials["api_protocol"] = APIProtocolAnthropic
	actual, known := resolveWhitelistModelProtocol(t.Context(), account, "vendor/model")
	require.True(t, known)
	require.Equal(t, APIProtocolAnthropic, actual)

	account.Credentials["api_protocol"] = APIProtocolAdaptive
	account.Credentials[protocolRulesCredentialKey] = []any{map[string]any{"pattern": "vendor/model", "protocol": APIProtocolResponses}}
	actual, known = resolveWhitelistModelProtocol(t.Context(), account, "vendor/model")
	require.True(t, known)
	require.Equal(t, APIProtocolResponses, actual)
	_, known = resolveWhitelistModelProtocol(t.Context(), account, "unconfigured/model")
	require.False(t, known, "dynamic provider with no matching saved rule or verified directory is unconfirmed")

	static := &Account{ID: 604, Platform: PlatformOpenCodeGo, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "synthetic-key", "api_protocol": APIProtocolAdaptive}}
	actual, known = resolveWhitelistModelProtocol(t.Context(), static, "grok-4.6")
	require.True(t, known, "a statically routed provider does not depend on a model directory")
	require.Equal(t, static.resolveModelRoutedProtocol("grok-4.6"), actual)
}
