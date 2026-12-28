//go:build unit && !red_old

package handler

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestCompositePoolMessagesAndResponsesKeepaliveFailover(t *testing.T) {
	t.Run("messages_delegated_switches_account_after_ping", func(t *testing.T) {
		for _, tt := range []struct {
			name  string
			count int
		}{
			{name: "switches account", count: 2},
			{name: "exhausted ends with error event", count: 1},
		} {
			t.Run(tt.name, func(t *testing.T) {
				var accounts []*service.Account
				for _, account := range preContentAccounts(tt.count) {
					account.Credentials["base_url"] = "https://upstream.example"
					account.AccountGroups = []service.AccountGroup{{AccountID: account.ID, GroupID: 41011}}
					accounts = append(accounts, &account)
				}
				h := newCompositePoolMessagesHarness(t, accounts)
				h.group.AllowMessagesDispatch = true
				h.handler.cfg.Gateway.StreamKeepaliveInterval = 1
				h.openAIUpstream.respond = func(_ compositePoolUpstreamCall, index int) *http.Response {
					if index == 0 {
						return chatKeepaliveStallThenEnd(preContentHandlerFailed)
					}
					return preContentSSEResponse(io.NopCloser(strings.NewReader(preContentHandlerSuccess)))
				}
				c, rec := h.newRequest(t, "/v1/messages",
					`{"model":"gpt-5.4","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hello"}]}`,
					service.PlatformAnthropic, service.PlatformOpenAI)
				h.handler.Messages(c)

				body := rec.Body.String()
				require.Len(t, h.openAIUpstream.snapshot(), tt.count, "body: %q", body)
				require.Contains(t, body, "event: ping")
				requireNoBareJSONLine(t, body)
				if tt.count > 1 {
					require.Contains(t, body, "answer from second account")
					require.NotContains(t, body, "event: error")
					return
				}
				require.Contains(t, body, "event: error")
			})
		}
	})

	t.Run("responses_delegated_switches_and_exhausted_emits_sse", func(t *testing.T) {
		for _, tt := range []struct {
			name  string
			count int
		}{
			{name: "switches account", count: 2},
			{name: "exhausted ends with response.failed", count: 1},
		} {
			t.Run(tt.name, func(t *testing.T) {
				var accounts []*service.Account
				for _, account := range preContentAccounts(tt.count) {
					account.Credentials["base_url"] = "https://upstream.example"
					account.AccountGroups = []service.AccountGroup{{AccountID: account.ID, GroupID: 41011}}
					accounts = append(accounts, &account)
				}
				h := newCompositePoolMessagesHarness(t, accounts)
				h.handler.cfg.Gateway.StreamKeepaliveInterval = 1
				h.openAIUpstream.respond = func(_ compositePoolUpstreamCall, index int) *http.Response {
					if index == 0 {
						return chatKeepaliveStallThenEnd(preContentHandlerFailed)
					}
					return preContentSSEResponse(io.NopCloser(strings.NewReader(preContentHandlerSuccess)))
				}
				c, rec := h.newRequest(t, "/v1/responses",
					`{"model":"gpt-5.4","stream":true,"input":"hello"}`,
					service.PlatformAnthropic, service.PlatformOpenAI)
				h.handler.Responses(c)

				body := rec.Body.String()
				require.Len(t, h.openAIUpstream.snapshot(), tt.count, "body: %q", body)
				require.True(t, strings.HasPrefix(body, ":\n\n") || strings.HasPrefix(body, ": keepalive\n\n"), "body: %q", body)
				requireNoBareJSONLine(t, body)
				if tt.count > 1 {
					require.Contains(t, body, "answer from second account")
					require.NotContains(t, body, "event: response.failed")
					return
				}
				require.Contains(t, body, "event: response.failed")
			})
		}
	})

	t.Run("streaming_aware_helpers_emit_sse_when_stream_started", func(t *testing.T) {
		h := &GatewayHandler{}

		recCC := httptest.NewRecorder()
		cCC, _ := gin.CreateTestContext(recCC)
		cCC.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		cCC.Header("Content-Type", "text/event-stream")
		_, _ = cCC.Writer.Write([]byte(":\n\n"))
		h.chatCompletionsStreamingAwareError(cCC, http.StatusServiceUnavailable, "api_error", "No available accounts", true)
		requireNoBareJSONLine(t, recCC.Body.String())
		require.Contains(t, recCC.Body.String(), `"No available accounts"`)

		recRes := httptest.NewRecorder()
		cRes, _ := gin.CreateTestContext(recRes)
		cRes.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		cRes.Header("Content-Type", "text/event-stream")
		_, _ = cRes.Writer.Write([]byte(":\n\n"))
		h.responsesStreamingAwareError(cRes, http.StatusServiceUnavailable, "api_error", "No available accounts", true)
		requireNoBareJSONLine(t, recRes.Body.String())
		require.Contains(t, recRes.Body.String(), "event: response.failed")
		require.Contains(t, recRes.Body.String(), `"No available accounts"`)
	})

	t.Run("error_responses_after_committed_slot_wait_ping_emit_sse_across_endpoints", func(t *testing.T) {
		h := &GatewayHandler{}

		// /v1/chat/completions direct chatCompletionsErrorResponse after user-slot ping
		recCC := httptest.NewRecorder()
		cCC, _ := gin.CreateTestContext(recCC)
		cCC.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		cCC.Header("Content-Type", "text/event-stream")
		_, _ = cCC.Writer.Write([]byte(":\n\n"))
		h.chatCompletionsErrorResponse(cCC, http.StatusForbidden, "billing_error", "insufficient balance")
		requireNoBareJSONLine(t, recCC.Body.String())
		require.Contains(t, recCC.Body.String(), `data: {"error":`)
		require.Contains(t, recCC.Body.String(), `"insufficient balance"`)

		// /v1/responses direct responsesErrorResponse after user-slot ping
		recRes := httptest.NewRecorder()
		cRes, _ := gin.CreateTestContext(recRes)
		cRes.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		cRes.Header("Content-Type", "text/event-stream")
		_, _ = cRes.Writer.Write([]byte(":\n\n"))
		h.responsesErrorResponse(cRes, http.StatusForbidden, "billing_error", "insufficient balance")
		requireNoBareJSONLine(t, recRes.Body.String())
		require.Contains(t, recRes.Body.String(), "event: response.failed\n")
		require.Contains(t, recRes.Body.String(), `"insufficient balance"`)

		// /v1/messages direct errorResponse after user-slot ping
		recMsg := httptest.NewRecorder()
		cMsg, _ := gin.CreateTestContext(recMsg)
		cMsg.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		cMsg.Header("Content-Type", "text/event-stream")
		_, _ = cMsg.Writer.Write([]byte("event: ping\ndata: {\"type\":\"ping\"}\n\n"))
		h.errorResponse(cMsg, http.StatusForbidden, "permission_error", "This group does not allow /v1/messages dispatch")
		requireNoBareJSONLine(t, recMsg.Body.String())
		require.Contains(t, recMsg.Body.String(), "event: error\n")
		require.Contains(t, recMsg.Body.String(), `"This group does not allow /v1/messages dispatch"`)
	})
}
