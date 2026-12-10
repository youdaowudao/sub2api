//go:build unit && !red_old

package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAccountModelPreviewDoesNotUseOlderSharedCatalog(t *testing.T) {
	const model = "vendor/preview-model"
	const base = "https://preview-protocol-cache.example/provider/v1"
	account := commandCodeTestAccount(620)
	account.Credentials["api_base_urls"] = map[string]any{APIProtocolChatCompletions: base, APIProtocolResponses: base}

	catalogURL := buildOpenAIModelsURL(base)
	proof := modelProtocolCatalogConnectionProof(modelProtocolCatalogHeaders(account, catalogURL), "")
	upstreamModelProtocols.store(modelProtocolCatalogKey(account, catalogURL),
		map[string][]string{model: {APIProtocolChatCompletions}}, nil, time.Now(), proof)
	cached, known := resolveWhitelistModelProtocol(t.Context(), account, model)
	require.True(t, known)
	require.Equal(t, APIProtocolChatCompletions, cached)

	svc, upstream := adaptiveCNAccountTestService(account, adaptiveCNResponsesTestResponse())
	ctx, rec := newTestContext()
	err := svc.TestAccountConnection(ctx, account.ID, "", "", AccountTestModeDefault, AccountTestOptions{PreviewModel: model})
	require.Error(t, err)
	require.Contains(t, rec.Body.String(), `"code":"test_not_started"`)
	require.Empty(t, upstream.requests)

	ctx, rec = newTestContext()
	err = svc.TestAccountConnection(ctx, account.ID, "", "", AccountTestModeDefault, AccountTestOptions{
		PreviewModel: model, PreviewProtocol: APIProtocolResponses,
	})
	require.NoError(t, err)
	require.Len(t, upstream.requests, 1)
	require.Equal(t, base+"/responses", upstream.requests[0].URL.String())
	require.Contains(t, rec.Body.String(), `"success":true`)
}
