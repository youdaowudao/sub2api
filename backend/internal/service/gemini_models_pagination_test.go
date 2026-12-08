//go:build unit && !red_old

package service

import (
	"context"
	"github.com/stretchr/testify/require"
	"net/http"
	"strings"
	"testing"
)

func TestParseGeminiListModelsQuery(t *testing.T) {
	q, err := ParseGeminiListModelsQuery("", "")
	require.NoError(t, err)
	require.Equal(t, GeminiListModelsQuery{}, q)

	q, err = ParseGeminiListModelsQuery("0", "")
	require.NoError(t, err)
	require.Equal(t, GeminiListModelsQuery{PageSize: 0}, q)

	q, err = ParseGeminiListModelsQuery("1000", "Chttb2RlbHMvZ2VtaW5p+abc/def==")
	require.NoError(t, err)
	require.Equal(t, GeminiListModelsQuery{PageSize: 1000, PageToken: "Chttb2RlbHMvZ2VtaW5p+abc/def=="}, q)

	q, err = ParseGeminiListModelsQuery("", strings.Repeat("a", maxGeminiListModelsPageTokenLen))
	require.NoError(t, err)
	require.Len(t, q.PageToken, maxGeminiListModelsPageTokenLen)

	for _, badSize := range []string{"-1", "abc", "1.5", "10\n", " 10"} {
		_, err = ParseGeminiListModelsQuery(badSize, "")
		require.Error(t, err, "pageSize=%q", badSize)
	}
	for _, badToken := range []string{
		"tok\r\n",
		"tok\x00",
		"tok\x7f",
		strings.Repeat("a", maxGeminiListModelsPageTokenLen+1),
	} {
		_, err = ParseGeminiListModelsQuery("", badToken)
		require.Error(t, err, "pageToken len=%d", len(badToken))
	}
}

func TestForwardListModelsWithQuery_ForwardsPaginationParams(t *testing.T) {
	t.Run("forwards pageSize and base64 pageToken with proper encoding", func(t *testing.T) {
		upstream := &httpUpstreamRecorder{resp: vertexModelsJSONResponse(http.StatusOK, `{"models":[{"name":"models/gemini-2.5-pro"}]}`)}
		svc := newGeminiModelsEndpointsTestService(nil, upstream)
		account := &Account{ID: 261, Platform: PlatformGemini, Type: AccountTypeAPIKey, Credentials: map[string]any{
			"api_key":  "sk-pool",
			"base_url": "https://relay.example.com/proxy/",
		}}

		res, err := svc.ForwardListModelsWithQuery(context.Background(), account, GeminiListModelsQuery{
			PageSize:  1000,
			PageToken: "abc+/def==",
		})
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, res.StatusCode)
		require.Equal(t, "https://relay.example.com/proxy/v1beta/models?pageSize=1000&pageToken=abc%2B%2Fdef%3D%3D", upstream.lastReq.URL.String())
		require.Equal(t, "sk-pool", upstream.lastReq.Header.Get("x-goog-api-key"))
	})

	t.Run("merges with existing base_url query params and strips fragment", func(t *testing.T) {
		upstream := &httpUpstreamRecorder{resp: vertexModelsJSONResponse(http.StatusOK, `{"models":[]}`)}
		svc := newGeminiModelsEndpointsTestService(nil, upstream)
		account := &Account{ID: 262, Platform: PlatformGemini, Type: AccountTypeAPIKey, Credentials: map[string]any{
			"api_key":  "sk-pool",
			"base_url": "https://relay.example.com/gateway?tenant=alpha#frag",
		}}

		res, err := svc.ForwardListModelsWithQuery(context.Background(), account, GeminiListModelsQuery{PageSize: 50})
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, res.StatusCode)
		require.Equal(t, "https://relay.example.com/gateway/v1beta/models?pageSize=50&tenant=alpha", upstream.lastReq.URL.String())
	})

	t.Run("pageSize zero omits pageSize and leaves URL clean", func(t *testing.T) {
		upstream := &httpUpstreamRecorder{resp: vertexModelsJSONResponse(http.StatusOK, `{"models":[]}`)}
		svc := newGeminiModelsEndpointsTestService(nil, upstream)
		account := &Account{ID: 263, Platform: PlatformGemini, Type: AccountTypeAPIKey, Credentials: map[string]any{
			"api_key":  "sk-pool",
			"base_url": "https://relay.example.com",
		}}

		res, err := svc.ForwardListModelsWithQuery(context.Background(), account, GeminiListModelsQuery{PageSize: 0})
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, res.StatusCode)
		require.Equal(t, "https://relay.example.com/v1beta/models", upstream.lastReq.URL.String())
	})

	t.Run("rejects invalid direct query before hitting upstream", func(t *testing.T) {
		upstream := &httpUpstreamRecorder{}
		svc := newGeminiModelsEndpointsTestService(nil, upstream)
		account := &Account{ID: 264, Platform: PlatformGemini, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "sk-pool"}}

		_, err := svc.ForwardListModelsWithQuery(context.Background(), account, GeminiListModelsQuery{PageSize: -1})
		require.Error(t, err)
		_, err = svc.ForwardListModelsWithQuery(context.Background(), account, GeminiListModelsQuery{PageToken: "bad\n"})
		require.Error(t, err)
		require.Empty(t, upstream.requests)
	})

	t.Run("vertex service account ignores AI Studio pagination query", func(t *testing.T) {
		upstream := &httpUpstreamRecorder{resp: vertexModelsJSONResponse(http.StatusOK, `{"publisherModels":[{"name":"publishers/google/models/gemini-2.5-flash"}]}`)}
		svc := newGeminiModelsEndpointsTestService(nil, upstream)

		res, err := svc.ForwardListModelsWithQuery(context.Background(), vertexModelSyncTestAccount(nil), GeminiListModelsQuery{
			PageSize:  10,
			PageToken: "client-token",
		})
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, res.StatusCode)
		require.Equal(t, "https://us-central1-aiplatform.googleapis.com/v1beta1/publishers/google/models?pageSize=300", upstream.lastReq.URL.String())
	})
}
