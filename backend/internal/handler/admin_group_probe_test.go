package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestGroupProbeDefaultProtocolsAndFixedRequests(t *testing.T) {
	cases := []struct{ platform, protocol, path string }{
		{service.PlatformOpenAI, groupProbeResponses, "/v1/responses"},
		{service.PlatformAnthropic, groupProbeMessages, "/v1/messages"},
		{service.PlatformGemini, groupProbeGemini, "/v1beta/models/text-model:generateContent"},
		{service.PlatformAntigravity, groupProbeMessages, "/antigravity/v1/messages"},
		{service.PlatformComposite, groupProbeChat, "/v1/chat/completions"},
		{service.PlatformDeepseek, groupProbeChat, "/v1/chat/completions"},
	}
	for _, tc := range cases {
		t.Run(tc.platform, func(t *testing.T) {
			group := &service.Group{Platform: tc.platform}
			protocol, err := groupProbeProtocol(group, "")
			require.NoError(t, err)
			require.Equal(t, tc.protocol, protocol)
			path, _, body, err := fixedGroupProbeRequest(group, "text-model", protocol, "admin-probe-session")
			require.NoError(t, err)
			require.Equal(t, tc.path, path)
			require.True(t, json.Valid(body))
			require.Contains(t, string(body), `"hi"`)
			require.False(t, gjson.GetBytes(body, "tools").Exists())
			require.False(t, gjson.GetBytes(body, "previous_response_id").Exists())
			require.False(t, gjson.GetBytes(body, "cachedContent").Exists())
		})
	}
	_, err := groupProbeProtocol(&service.Group{Platform: service.PlatformComposite}, "custom-url")
	require.Error(t, err)
	_, _, _, err = fixedGroupProbeRequest(&service.Group{Platform: service.PlatformGemini}, "abc:delete", groupProbeGemini, "probe")
	require.Error(t, err)
	_, _, _, err = fixedGroupProbeRequest(&service.Group{Platform: service.PlatformComposite}, "gpt-image-1", groupProbeResponses, "probe")
	require.Error(t, err)
}

func TestGroupProbeDirectoryNormalization(t *testing.T) {
	models, err := normalizeGroupProbeCatalogue(service.PlatformComposite, groupProbeChat, []byte(`{"data":[{"id":"public-text"},{"id":"private-media-alias","video":{"prices":[123]}},{"id":"*"},{"id":"public-text"}]}`))
	require.NoError(t, err)
	require.Len(t, models, 3)
	require.True(t, models[0].Testable)
	require.False(t, models[1].Testable)
	require.Equal(t, "media", models[1].Reason)
	require.False(t, models[2].Testable)
	models, err = normalizeGroupProbeCatalogue(service.PlatformGemini, groupProbeGemini, []byte(`{"models":[{"name":"models/text","supportedGenerationMethods":["generateContent"]},{"name":"models/embedding","supportedGenerationMethods":["embedContent"]}]}`))
	require.NoError(t, err)
	require.Equal(t, "text", models[0].ID)
	require.True(t, models[0].Testable)
	require.False(t, models[1].Testable)
}

func TestGroupProbeTerminalRequiresActualPathAndText(t *testing.T) {
	writer := newGroupProbeWriter(context.Background())
	_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"hi"},"finish_reason":"stop"}]}`))
	attempts := []service.GroupProbeAttempt{{Sequence: 1, AccountID: 1, UpstreamModel: "alias-a", Status: "failed"}, {Sequence: 2, AccountID: 2, UpstreamModel: "alias-b", Status: "forward_complete"}}
	out := groupProbeOutcome(writer, attempts, true, groupProbeChat)
	require.Equal(t, "switch_success", out.Status)
	require.Equal(t, int64(2), out.AccountID)
	require.Equal(t, "alias-b", out.UpstreamModel)
	require.Equal(t, "incomplete", groupProbeOutcome(writer, attempts, false, groupProbeChat).Status)
	require.Equal(t, "incomplete", groupProbeOutcome(writer, nil, true, groupProbeChat).Status)
	empty := newGroupProbeWriter(context.Background())
	_, _ = empty.Write([]byte(`{"choices":[{"message":{"content":""}}]}`))
	require.Equal(t, "incomplete", groupProbeOutcome(empty, attempts, true, groupProbeChat).Status)
	denied := newGroupProbeWriter(context.Background())
	denied.WriteHeader(http.StatusForbidden)
	_, _ = denied.Write([]byte(`{"error":{"message":"Customer security audit applies"}}`))
	require.Equal(t, "not_applicable", groupProbeOutcome(denied, nil, true, groupProbeChat).Status)
}

func TestGroupProbeTerminalProtocolCompletion(t *testing.T) {
	cases := []struct {
		protocol  string
		completed string
		invalid   []string
	}{
		{groupProbeChat, `{"choices":[{"message":{"content":"text"},"finish_reason":"stop"}]}`, []string{
			`{"choices":[{"message":{"content":"text"}}]}`, `{"choices":[{"message":{"content":"text"},"finish_reason":"length"}]}`, `{"choices":[{"message":{"content":"text"},"finish_reason":"content_filter"}]}`,
		}},
		{groupProbeMessages, `{"type":"message","content":[{"type":"text","text":"text"}],"stop_reason":"end_turn"}`, []string{
			`{"content":[{"type":"text","text":"text"}],"stop_reason":"max_tokens"}`, `{"content":[{"type":"text","text":"text"}],"stop_reason":null}`, `{"content":[{"type":"thinking","text":"thought"}],"stop_reason":"end_turn"}`,
		}},
		{groupProbeResponses, `{"status":"completed","output":[{"type":"message","status":"completed","content":[{"type":"output_text","text":"text"}]}]}`, []string{
			`{"status":"incomplete","output_text":"text"}`, `{"status":"cancelled","output_text":"text"}`, `{"status":"failed","output_text":"text"}`, `{"status":"completed","output":[{"status":"incomplete","content":[{"type":"output_text","text":"text"}]}]}`,
		}},
		{groupProbeGemini, `{"candidates":[{"content":{"parts":[{"text":"text"}]},"finishReason":"STOP"}]}`, []string{
			`{"candidates":[{"content":{"parts":[{"text":"text"}]},"finishReason":"MAX_TOKENS"}]}`, `{"candidates":[{"content":{"parts":[{"text":"text"}]},"finishReason":"SAFETY"}]}`, `{"candidates":[{"content":{"parts":[{"text":"thought","thought":true}]},"finishReason":"STOP"}]}`,
		}},
	}
	for _, tc := range cases {
		t.Run(tc.protocol, func(t *testing.T) {
			require.True(t, groupProbeCompleteText([]byte(tc.completed), tc.protocol))
			for _, invalid := range tc.invalid {
				require.False(t, groupProbeCompleteText([]byte(invalid), tc.protocol), invalid)
			}
		})
	}
}

// The effective composite-native platform context is the same as the public
// /v1beta/models middleware, including its fallback and actual error status.
func TestGroupProbeCompositeGeminiDirectoryMatchesRealCustomerListing(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		body   string
	}{
		{"native listing", http.StatusOK, `{"models":[{"name":"models/gemini-native","supportedGenerationMethods":["generateContent"]}]}`},
		{"existing scope fallback", http.StatusForbidden, `{"error":"insufficient authentication scopes"}`},
		{"upstream failure", http.StatusTooManyRequests, `{"error":"rate limited"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			id := int64(46)
			group := &service.Group{ID: id, Platform: service.PlatformComposite, Status: service.StatusActive, Hydrated: true}
			repo := &geminiAllowlistAccountRepoStub{gatewayModelsAccountRepoStub: gatewayModelsAccountRepoStub{byGroup: map[int64][]service.Account{id: {
				{ID: 1, Platform: service.PlatformGemini, Type: service.AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test"}},
			}}}}
			upstream := &geminiMixedModelsUpstream{status: tt.status, body: tt.body}
			h := &GatewayHandler{geminiCompatService: service.NewGeminiMessagesCompatService(repo, nil, nil, nil, nil, nil, upstream, nil, &config.Config{})}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			ctx := service.WithResolvedTargetPlatform(context.WithValue(context.Background(), ctxkey.Group, group), service.PlatformGemini)
			c.Request = httptest.NewRequest(http.MethodGet, "/v1beta/models", nil).WithContext(ctx)
			c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{GroupID: &id, Group: group})
			h.GeminiV1BetaListModels(c)
			result, err := h.GroupTestCatalogue(context.Background(), group, groupProbeGemini)
			if rec.Code != http.StatusOK {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			public, err := normalizeGroupProbeCatalogue(group.Platform, groupProbeGemini, rec.Body.Bytes())
			require.NoError(t, err)
			require.Equal(t, public, result.Models)
			require.NotEmpty(t, result.Models)
		})
	}
}
