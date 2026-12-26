//go:build unit && !red_old

package handler

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type interactionsHandlerUpstream struct {
	service.HTTPUpstream
	mu         sync.Mutex
	accountIDs []int64
	respBody   string
}

func (u *interactionsHandlerUpstream) Do(req *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	if req.Body != nil {
		_, _ = io.ReadAll(req.Body)
	}
	u.mu.Lock()
	u.accountIDs = append(u.accountIDs, accountID)
	body := u.respBody
	u.mu.Unlock()
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}, nil
}

func (u *interactionsHandlerUpstream) calledAccounts() []int64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]int64(nil), u.accountIDs...)
}

type interactionStickyKey struct {
	groupID int64
	session string
}

type interactionStickyCache struct {
	service.GatewayCache
	bindings map[interactionStickyKey]int64
}

func (c *interactionStickyCache) GetSessionAccountID(_ context.Context, groupID int64, key string) (int64, error) {
	if account := c.bindings[interactionStickyKey{groupID, key}]; account > 0 {
		return account, nil
	}
	return 0, service.ErrStickySessionNotFound
}

func (c *interactionStickyCache) SetSessionAccountID(_ context.Context, groupID int64, key string, accountID int64, _ time.Duration) error {
	c.bindings[interactionStickyKey{groupID, key}] = accountID
	return nil
}

func (c *interactionStickyCache) RefreshSessionTTL(context.Context, int64, string, time.Duration) error {
	return nil
}

func (c *interactionStickyCache) DeleteSessionAccountID(_ context.Context, groupID int64, key string) error {
	delete(c.bindings, interactionStickyKey{groupID, key})
	return nil
}

func (c *interactionStickyCache) CompareAndBindSessionAccountID(_ context.Context, groupID int64, key string, accountID int64, replaceable []int64, _ time.Duration) (bool, error) {
	k := interactionStickyKey{groupID, key}
	if current := c.bindings[k]; current != 0 && current != accountID && !slices.Contains(replaceable, current) {
		return false, nil
	}
	c.bindings[k] = accountID
	return true, nil
}

func (c *interactionStickyCache) CompareAndRollbackSessionAccountID(_ context.Context, groupID int64, key string, expected, restore int64, _ time.Duration) (bool, error) {
	k := interactionStickyKey{groupID, key}
	if c.bindings[k] != expected {
		return false, nil
	}
	if restore == 0 {
		delete(c.bindings, k)
	} else {
		c.bindings[k] = restore
	}
	return true, nil
}

func TestGeminiV1BetaInteractions_SkipsCodeAssistOAuthAndBills8K(t *testing.T) {
	cache := &interactionStickyCache{bindings: make(map[interactionStickyKey]int64)}
	env := newCachedBillingEnvWithGatewayCache(t, 500, nil, cache, 901, 902)
	env.group.AllowImageGeneration = true
	// Account 901 has higher priority (smaller Priority value) but is Code Assist OAuth (with project_id).
	env.accounts[901].Type = service.AccountTypeOAuth
	env.accounts[901].Priority = 0
	env.accounts[901].Credentials = map[string]any{"project_id": "code-assist-proj"}

	// Account 902 is a standard Gemini API Key account.
	env.accounts[902].Type = service.AccountTypeAPIKey
	env.accounts[902].Priority = 1
	env.accounts[902].Credentials = map[string]any{
		"api_key":  "gemini-key-902",
		"base_url": "https://generativelanguage.googleapis.com",
	}

	upstream := &interactionsHandlerUpstream{
		respBody: `{
			"id": "v1_int_sticky_902",
			"object": "interaction",
			"model": "gemini-nano-banana-3",
			"status": "completed",
			"outputs": [
				{"type": "image", "mime_type": "image/svg+xml", "data": "PHN2Zz48L3N2Zz4="},
				{"type": "image", "mime_type": "image/png", "data": "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="}
			],
			"usage": {"total_input_tokens": 40, "total_output_tokens": 2500}
		}`,
	}
	env.h.geminiCompatService = service.NewGeminiMessagesCompatService(
		&cachedBillingAccountRepo{accounts: env.accounts},
		nil, nil, nil, nil, nil, upstream, nil, &config.Config{},
	)

	const initialBody = `{"model":"models/gemini-nano-banana-3","input":"logo","response_format":{"type":"image","image_size":"8K"}}`
	initialKey := buildGeminiInteractionSessionKey(env.apiKey.ID, "gemini-nano-banana-3", []byte(initialBody))
	cache.bindings[interactionStickyKey{env.group.ID, initialKey}] = 901
	rec := env.serve(
		http.MethodPost,
		"/v1beta/interactions",
		initialBody,
		nil,
		env.h.GeminiV1BetaInteractions,
	)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, []int64{902}, upstream.calledAccounts(), "Code Assist OAuth account must be skipped without upstream call")

	totals := env.waitForUsage(t, 1)
	require.InDelta(t, 0.3402, totals[0], 1e-6, "SVG+PNG preview at 8K should bill 1 image at Nano Banana 3 8K default rate")
	logEntry := env.usage.first()
	require.Equal(t, 1, logEntry.ImageCount)
	require.NotNil(t, logEntry.ImageSize)
	require.Equal(t, service.ImageBillingSize8K, *logEntry.ImageSize)

	next := geminiInteractionStickyKey(env.apiKey.ID, "v1_int_sticky_902")
	require.EqualValues(t, 902, cache.bindings[interactionStickyKey{env.group.ID, initialKey}])
	require.EqualValues(t, 902, cache.bindings[interactionStickyKey{env.group.ID, next}])
	require.Zero(t, cache.bindings[interactionStickyKey{env.group.ID, geminiInteractionStickyKey(env.apiKey.ID+1, "v1_int_sticky_902")}])
	// A different now-compatible higher-priority account must not steal the
	// previous interaction's already-established session.
	env.accounts[901].Type = service.AccountTypeAPIKey
	env.accounts[901].Credentials = map[string]any{"api_key": "gemini-key-901"}
	rec = env.serve(http.MethodPost, "/v1beta/interactions",
		`{"model":"gemini-nano-banana-3","input":"continue","previous_interaction_id":"v1_int_sticky_902","response_format":{"type":"image","image_size":"8K"}}`,
		nil, env.h.GeminiV1BetaInteractions)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, []int64{902, 902}, upstream.calledAccounts())
	require.Len(t, env.waitForUsage(t, 2), 2)
}

func TestGeminiV1BetaInteractions_OnlyIncompatibleAccountsReturns400(t *testing.T) {
	env := newCachedBillingEnv(t, 500, 901)
	env.group.AllowImageGeneration = true
	env.accounts[901].Type = service.AccountTypeOAuth
	env.accounts[901].Credentials = map[string]any{"project_id": "code-assist-only"}

	upstream := &interactionsHandlerUpstream{respBody: `{}`}
	env.h.geminiCompatService = service.NewGeminiMessagesCompatService(
		&cachedBillingAccountRepo{accounts: env.accounts},
		nil, nil, nil, nil, nil, upstream, nil, &config.Config{},
	)

	rec := env.serve(
		http.MethodPost,
		"/v1beta/interactions",
		`{"model":"gemini-2.5-flash","input":"hello"}`,
		nil,
		env.h.GeminiV1BetaInteractions,
	)

	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "No compatible Gemini accounts available for Interactions API")
	require.Empty(t, upstream.calledAccounts())
}

func TestNativeGeminiGroundingReservationIntent(t *testing.T) {
	cfg := &config.Config{}
	cfg.Billing.InflightReservation.Enabled = true
	billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	for _, tc := range []struct {
		body string
		want int
	}{
		{`{"tools":[{"googleSearch":{}}]}`, 1},
		{`{"tools":[{"functionDeclarations":[]},{"google_search":{}},{"googleSearch":{}}]}`, 1},
		{`{"tools":[{"googleSearch":null}]}`, 0},
		{`{"tools":[{"functionDeclarations":[{"name":"googleSearch"}]}]}`, 0},
		{`{"contents":[]}`, 0},
	} {
		body := []byte(tc.body)
		req := geminiGenerateContentInflightEstimate(billing, "gemini-3-flash-preview", body)
		require.Equal(t, tc.want, req.SearchCalls)
		require.Equal(t, tc.want > 0, req.GeminiGrounding)
		require.Zero(t, geminiInflightEstimate(billing, req.Model, body).SearchCalls, "Interactions has separate settlement")
		require.Zero(t, geminiGenerateContentInflightEstimate(nil, req.Model, body).SearchCalls)
	}
}

func TestGeminiInflightEstimateKnownImageModelWithoutSize(t *testing.T) {
	cfg := &config.Config{}
	cfg.Billing.InflightReservation.Enabled = true
	billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	const model = "gemini-nano-banana-3"
	body := []byte(`{"model":"gemini-nano-banana-3","input":"draw"}`)
	native := geminiInflightEstimate(billing, model, body)
	require.True(t, native.ImageEndpoint)
	require.True(t, native.ImageOutput)
	require.Empty(t, native.ImageSize)

	compat := geminiCompatInflightEstimate(newInflightTestGinContext(), billing, &service.Group{Platform: service.PlatformGemini}, model, body)
	require.True(t, compat.GeminiCompatible)
	require.True(t, compat.ImageOutput)
	require.Empty(t, compat.ImageSize)

	text := geminiInflightEstimate(billing, "gemini-2.5-flash", []byte(`{"model":"gemini-2.5-flash","input":"hello"}`))
	require.False(t, text.ImageOutput)
	require.Empty(t, text.ImageSize)
}
