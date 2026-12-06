package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestGroupProbeRequestsUseReasonableBudget(t *testing.T) {
	for _, tc := range []struct{ platform, protocol, field, prefix string }{
		{service.PlatformAnthropic, "messages", "max_tokens", "/v1/messages"},
		{service.PlatformOpenAI, "responses", "max_output_tokens", "/v1/responses"},
		{service.PlatformComposite, "chat_completions", "max_tokens", "/v1/chat/completions"},
		{service.PlatformGemini, "gemini", "generationConfig.maxOutputTokens", "/v1beta/models/text-model:generateContent"},
		{service.PlatformAntigravity, "messages", "max_tokens", "/antigravity/v1/messages"},
		{service.PlatformAntigravity, "gemini", "generationConfig.maxOutputTokens", "/antigravity/v1beta/models/text-model:generateContent"},
	} {
		t.Run(tc.platform+"/"+tc.protocol, func(t *testing.T) {
			path, _, body, err := fixedGroupProbeRequest(&service.Group{Platform: tc.platform}, "text-model", tc.protocol, "synthetic-session")
			require.NoError(t, err)
			require.Equal(t, tc.prefix, path)
			require.EqualValues(t, 4096, gjson.GetBytes(body, tc.field).Int())
			require.Contains(t, string(body), `"hi"`)
			require.False(t, gjson.GetBytes(body, "thinking").Exists())
			require.False(t, gjson.GetBytes(body, "reasoning").Exists())
		})
	}
}

func TestGroupProbeOutcomeExplainsIncompleteResponse(t *testing.T) {
	for _, tc := range []struct{ name, protocol, body, reason string }{
		{"chat budget", "chat_completions", `{"choices":[{"message":{"content":""},"finish_reason":"length"}]}`, "输出上限"},
		{"messages budget", "messages", `{"content":[],"stop_reason":"max_tokens"}`, "输出上限"},
		{"responses budget", "responses", `{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"}}`, "输出上限"},
		{"gemini budget", "gemini", `{"candidates":[{"content":{"parts":[]},"finishReason":"MAX_TOKENS"}]}`, "输出上限"},
		{"chat filter", "chat_completions", `{"choices":[{"message":{},"finish_reason":"content_filter"}]}`, "内容策略"},
		{"messages refusal", "messages", `{"content":[],"stop_reason":"refusal"}`, "内容策略"},
		{"responses filter", "responses", `{"status":"incomplete","incomplete_details":{"reason":"content_filter"}}`, "内容策略"},
		{"gemini filter", "gemini", `{"promptFeedback":{"blockReason":"SAFETY"}}`, "内容策略"},
		{"chat empty", "chat_completions", `{"choices":[{"message":{"content":""},"finish_reason":"stop"}]}`, "文本回答"},
		{"messages thinking", "messages", `{"content":[{"type":"thinking","thinking":"synthetic"}],"stop_reason":"end_turn"}`, "思考"},
		{"responses empty", "responses", `{"status":"completed","output":[]}`, "文本回答"},
		{"gemini thinking", "gemini", `{"candidates":[{"content":{"parts":[{"thought":true,"text":"synthetic"}]},"finishReason":"STOP"}]}`, "思考"},
		{"unknown end", "gemini", `{"candidates":[{"content":{"parts":[]},"finishReason":"OTHER"}]}`, "OTHER"},
		{"invalid JSON", "gemini", `not-json`, "格式无法解析"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writer := newGroupProbeWriter(context.Background())
			_, _ = writer.Write([]byte(tc.body))
			result := groupProbeOutcome(writer, []service.GroupProbeAttempt{{Sequence: 1, AccountID: 1, Status: "forward_complete", HTTPStatus: 200}}, true, tc.protocol)
			require.Equal(t, "incomplete", result.Status)
			require.Contains(t, result.Error, tc.reason)
			if tc.reason == "输出上限" {
				require.Contains(t, result.Error, "4096")
			}
			require.NotContains(t, result.Error, "No complete text response")
		})
	}
}

func TestGroupProbeOutcomePreservesSuccessWithAdditionalMetadata(t *testing.T) {
	for _, tc := range []struct{ protocol, body string }{
		{"chat_completions", `{"choices":[{"message":{"content":"hi","refusal":"extra"},"finish_reason":"stop"}]}`},
		{"messages", `{"content":[{"type":"text","text":"hi"},{"type":"refusal","refusal":"extra"}],"stop_reason":"end_turn"}`},
		{"responses", `{"status":"completed","output":[{"content":[{"type":"output_text","text":"hi"},{"type":"refusal","refusal":"extra"}]}]}`},
		{"gemini", `{"candidates":[{"content":{"parts":[{"thought":true,"text":"synthetic"},{"text":"hi"}]},"finishReason":"STOP"}]}`},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			writer := newGroupProbeWriter(context.Background())
			_, _ = writer.Write([]byte(tc.body))
			result := groupProbeOutcome(writer, []service.GroupProbeAttempt{{Sequence: 1, AccountID: 1, Status: "forward_complete"}}, true, tc.protocol)
			require.Equal(t, "success", result.Status)
			require.Empty(t, result.Error)
		})
	}
}

func TestGroupProbeOutcomeKeepsFailureAndReportsCaptureLimit(t *testing.T) {
	writer := newGroupProbeWriter(context.Background())
	_, _ = writer.Write([]byte(strings.Repeat("x", 65<<10)))
	row := service.GroupProbeAttempt{Sequence: 1, AccountID: 7, UpstreamModel: "actual", Status: "forward_complete"}
	result := groupProbeOutcome(writer, []service.GroupProbeAttempt{row}, true, "gemini")
	require.Equal(t, "incomplete", result.Status)
	require.Contains(t, result.Error, "超过本次测试可核对的大小")
	row.Status, row.HTTPStatus, row.Error = "failed", 404, "upstream has no account supporting this model"
	result = groupProbeOutcome(writer, []service.GroupProbeAttempt{row}, true, "gemini")
	require.Equal(t, "failure", result.Status)
	require.Equal(t, row.Error, result.Error)
	require.Equal(t, row.AccountID, result.AccountID)
	require.Equal(t, row.UpstreamModel, result.UpstreamModel)
}

func TestGroupProbeOutcomeHidesUntrustedErrorEnvelopeDetails(t *testing.T) {
	writer := newGroupProbeWriter(context.Background())
	_, _ = writer.Write([]byte(`{"error":{"message":"quota exceeded at https://private.example.invalid/path?key=synthetic-query access_token=synthetic-access api_key=synthetic-key Authorization: Bearer synthetic-bearer"}}`))
	result := groupProbeOutcome(writer, []service.GroupProbeAttempt{{Sequence: 1, AccountID: 1, Status: "forward_complete"}}, true, "gemini")
	require.Equal(t, "incomplete", result.Status)
	require.Contains(t, result.Error, "上游响应包含错误信息")
	require.NotContains(t, result.Error, "quota exceeded")
	for _, secret := range []string{"private.example.invalid", "synthetic-query", "synthetic-access", "synthetic-key", "synthetic-bearer"} {
		require.NotContains(t, result.Error, secret)
	}
}

func TestGroupProbeOutcomeDoesNotDisplayStructuredDiagnosticFields(t *testing.T) {
	private := `{"text":"synthetic-private-body","headers":{"x-private":"synthetic-private-header"}}`
	encoded, err := json.Marshal(private)
	require.NoError(t, err)
	for _, tc := range []struct{ name, protocol, body string }{
		{"error message", "gemini", `{"error":{"message":` + private + `}}`},
		{"chat end", "chat_completions", `{"choices":[{"finish_reason":` + private + `}]}`},
		{"messages end", "messages", `{"content":[],"stop_reason":` + private + `}`},
		{"responses incomplete", "responses", `{"status":"incomplete","incomplete_details":{"reason":` + private + `}}`},
		{"responses completed details", "responses", `{"status":"completed","incomplete_details":{"reason":` + private + `}}`},
		{"responses status", "responses", `{"status":` + private + `}`},
		{"responses output status", "responses", `{"status":"completed","output":[{"status":` + private + `}]}`},
		{"gemini end", "gemini", `{"candidates":[{"finishReason":` + private + `}]}`},
		{"gemini block", "gemini", `{"promptFeedback":{"blockReason":` + private + `}}`},
	} {
		for _, shape := range []struct{ name, value string }{
			{"object", private}, {"serialized object", string(encoded)}, {"free text", `"synthetic-private-body with synthetic-private-header"`},
		} {
			t.Run(tc.name+"/"+shape.name, func(t *testing.T) {
				writer := newGroupProbeWriter(context.Background())
				_, _ = writer.Write([]byte(strings.ReplaceAll(tc.body, private, shape.value)))
				result := groupProbeOutcome(writer, []service.GroupProbeAttempt{{Sequence: 1, AccountID: 1, Status: "forward_complete"}}, true, tc.protocol)
				require.Equal(t, "incomplete", result.Status)
				require.NotEmpty(t, result.Error)
				require.NotContains(t, result.Error, "synthetic-private-body")
				require.NotContains(t, result.Error, "synthetic-private-header")
			})
		}

	}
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
