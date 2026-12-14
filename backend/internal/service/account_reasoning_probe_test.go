//go:build unit && !red_old

package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestAccountReasoningProbe(t *testing.T) {
	const model = "gpt-6.3-astra"
	const ok = `data: {"type":"response.completed","response":{"model":"gpt-6.3-astra","output":[{"type":"message","content":[{"type":"output_text","text":"hello"}]},{"type":"reasoning_deadline","deadline":"2099-01-01T00:00:00Z"}]}}` + "\n\n"
	for _, kind := range []string{AccountTypeAPIKey, AccountTypeOAuth} {
		a := &Account{ID: 7, Platform: PlatformOpenAI, Type: kind, Credentials: map[string]any{"api_key": "fixture-token", "access_token": "fixture-token", "model_mapping": map[string]any{model: "gpt-6.1-sol"}}, Extra: map[string]any{"openai_passthrough": true, OpenAIEffortKey: []ReasoningEffortMapping{{From: "disabled", To: "low"}}}}
		repo := &openAIAccountTestRepo{}
		repo.accountsByID = map[int64]*Account{7: a}
		u := &queuedHTTPUpstream{}
		for range 5 {
			u.responses = append(u.responses, newJSONResponse(200, ok))
		}
		svc := &AccountTestService{cfg: &config.Config{}, accountRepo: repo, httpUpstream: u}
		c, w := newTestContext()
		require.NoError(t, svc.TestAccountConnection(c, 7, model, "", "", AccountTestOptions{ReasoningProbe: "compare"}))
		count := 5
		if kind == AccountTypeOAuth {
			count = 4
		}
		require.Len(t, u.requests, count)
		require.Equal(t, count, strings.Count(w.Body.String(), "reasoning_probe_result"))
		require.Equal(t, count-2, strings.Count(w.Body.String(), `"status":"confirmed"`))
		for i, req := range u.requests {
			b, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.Equal(t, model, gjson.GetBytes(b, "model").Str)
			require.Equal(t, []string{"high", "max", "disabled", "high", ""}[i], gjson.GetBytes(b, "reasoning.effort").Str)
			if i == 3 {
				require.Equal(t, "disabled", gjson.GetBytes(b, "input.0.reasoning.effort").Str)
			}
			if i == 4 {
				require.Equal(t, "24h", gjson.GetBytes(b, "reasoning.experimental.persistent.deadline").Str)
				require.Equal(t, "clock", gjson.GetBytes(b, "tools.0.type").Str)
			}
		}
		require.Empty(t, repo.updatedExtra)
		require.Zero(t, repo.clearedErrorID)
	}
	for _, test := range []struct{ body, status string }{
		{strings.Replace(ok, model, "gpt-5.1", 1), "mismatch"},
		{strings.Replace(ok, "2099-", "2000-", 1), "unconfirmed"},
		{strings.Replace(ok, "reasoning_deadline", "clock_call", 1), "unconfirmed"},
		{strings.Replace(ok, `"model":"gpt-6.3-astra",`, "", 1), "unconfirmed"},
		{`data: {"type":"response.output_text.delta","delta":"reasoning_deadline"}`, "interrupted"},
		{`data: {"type":"response.failed","response":{"error":{"status":401,"message":"denied"}}}`, "auth"},
		{`data: {"type":"error","error":{"status":429,"message":"slow down"}}`, "limited"},
		{`data: {"type":"response.failed","response":{"error":{"param":"reasoning.effort","message":"unsupported value"}}}`, "rejected"},
		{`data: {"type":"error","message":"Invalid configuration_update reasoning.effort"}`, "rejected"},
	} {
		r := reasoningProbeResult{Model: model, Probe: "codex_update"}
		r.readStream(strings.NewReader(test.body), false)
		require.Equal(t, test.status, r.Status)
		require.Empty(t, r.Deadline)
	}
}

func TestAccountReasoningProbeStopsAndChat(t *testing.T) {
	a := &Account{ID: 5, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "fixture-token", "model_mapping": map[string]any{"gpt-6.3-astra": "gpt-6.1-sol"}}, Extra: map[string]any{"openai_passthrough": true, "openai_responses_supported": false}}
	u := &queuedHTTPUpstream{responses: []*http.Response{newJSONResponse(200, `data: {"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")}}
	repo := &openAIAccountTestRepo{}
	s := &AccountTestService{cfg: &config.Config{}, accountRepo: repo, httpUpstream: u}
	c, _ := newTestContext()
	require.Error(t, s.testReasoningProbe(c, a, "gpt-6.3-astra", "compare"))
	require.Empty(t, u.requests)
	c, w := newTestContext()
	require.NoError(t, s.testReasoningProbe(c, a, "gpt-6.3-astra", "high"))
	require.Len(t, u.requests, 1)
	require.Contains(t, w.Body.String(), `"status":"ok"`)
	b, err := io.ReadAll(u.requests[0].Body)
	require.NoError(t, err)
	require.Equal(t, "gpt-6.1-sol", gjson.GetBytes(b, "model").Str)
	require.Equal(t, "high", gjson.GetBytes(b, "reasoning_effort").Str)
	require.Contains(t, u.requests[0].URL.Path, "chat/completions")
	delete(a.Extra, "openai_responses_supported")
	for _, status := range []int{401, 429} {
		u.responses = []*http.Response{newJSONResponse(status, `{"error":{"message":"fixture-token"}}`)}
		c, w = newTestContext()
		require.NoError(t, s.testReasoningProbe(c, a, "gpt-6.3-astra", "compare"))
		require.Equal(t, 4, strings.Count(w.Body.String(), `"status":"skipped"`))
		require.NotContains(t, w.Body.String(), "fixture-token")
		require.Zero(t, repo.setErrorID)
		require.Zero(t, repo.rateLimitedID)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.Request = c.Request.WithContext(ctx)
	require.ErrorIs(t, s.testReasoningProbe(c, a, "gpt-6.3-astra", "compare"), context.Canceled)
	require.Len(t, u.requests, 3)
}

func TestAccountReasoningProbeCapabilities(t *testing.T) {
	const model = "gpt-6.3-astra"
	u := &queuedHTTPUpstream{}
	s := &AccountTestService{cfg: &config.Config{}, httpUpstream: u, accountRepo: &openAIAccountTestRepo{}}
	media := videoMultiCapabilityFixture([]string{"media_multi_endpoint", "videos", "images"})
	for _, probe := range []string{"high", "compare"} {
		c, _ := newTestContext()
		require.Error(t, s.testReasoningProbe(c, media, model, probe))
	}
	a := &Account{ID: 7, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "fixture-only"}}
	off := false
	a.SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{Models: map[string]UpstreamModelMetadata{model: {Reasoning: &off}}})
	c0, _ := newTestContext()
	require.Error(t, s.testReasoningProbe(c0, a, model, "high"))
	require.Empty(t, u.requests)
	a.SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{Models: map[string]UpstreamModelMetadata{model: {SupportedReasoningLevels: []string{"low", "high"}}}})
	c, _ := newTestContext()
	require.Error(t, s.testReasoningProbe(c, a, model, "max"))
	require.Empty(t, u.requests)
	for range 4 {
		u.responses = append(u.responses, newJSONResponse(200, `data: {"type":"response.completed","response":{"model":"gpt-6.3-astra","output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}]}}`+"\n\n"))
	}
	c, w := newTestContext()
	require.NoError(t, s.testReasoningProbe(c, a, model, "compare"))
	require.Len(t, u.requests, 4)
	require.NotContains(t, w.Body.String(), `"probe":"max"`)
}
