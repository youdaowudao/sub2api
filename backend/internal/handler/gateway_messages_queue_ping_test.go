//go:build unit && !red_old

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// pingedUserSlotCache grants the user slot once a queue ping has been written.
type pingedUserSlotCache struct {
	helperConcurrencyCacheStub
	rec *httptest.ResponseRecorder
}

func (s *pingedUserSlotCache) AcquireUserSlot(context.Context, int64, int, string) (bool, error) {
	return s.rec.Body.Len() > 0, nil
}

func TestGatewayMessagesErrorAfterQueuePing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	groupID := int64(1)
	group := &service.Group{ID: groupID, Hydrated: true, Platform: service.PlatformAnthropic, Status: service.StatusActive}
	account := &service.Account{
		ID: 4, Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey, Status: service.StatusActive,
		Schedulable: true, Concurrency: 1, AccountGroups: []service.AccountGroup{{AccountID: 4, GroupID: groupID}},
		Credentials: map[string]any{"api_key": "test-key"},
	}
	apiKey := &service.APIKey{
		ID: 2, UserID: 3, GroupID: &groupID, Group: group, Status: service.StatusActive,
		User: &service.User{ID: 3, Concurrency: 1, Balance: 100},
	}
	cfg := &config.Config{RunMode: config.RunModeSimple}
	billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	settings := service.NewSettingService(&staticHandlerSettingRepo{values: map[string]string{
		service.SettingKeyBetaPolicySettings: `{"rules":[{"beta_token":"blocked-beta","action":"block","scope":"all","error_message":"\u001b[31mask <admin> & retry"}]}`,
	}}, cfg)

	for _, tc := range []struct {
		name        string
		accounts    []*service.Account
		beta        string
		thinking    string
		wantType    string
		wantMessage string
	}{
		{"no available accounts", nil, "", "adaptive", "api_error", "No available accounts: "},
		{"unsupported settings", []*service.Account{account}, "", "disabled", "invalid_request_error", "claude-opus-5-5 requires adaptive thinking; omit thinking or use thinking.type=adaptive and output_config.effort"},
		{"blocked beta", []*service.Account{account}, "blocked-beta", "adaptive", "invalid_request_error", "\x1b[31mask <admin> & retry"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h := &GatewayHandler{
				gatewayService: service.NewGatewayService(
					nil, &fakeGroupRepo{group: group}, nil, nil, nil, nil, nil, nil, cfg,
					service.NewSchedulerSnapshotService(&fakeSchedulerCache{accounts: tc.accounts}, nil, nil, nil, nil),
					nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, settings, nil, nil, nil, nil, nil, nil,
				),
				billingCacheService: billing,
				concurrencyHelper: NewConcurrencyHelper(service.NewConcurrencyService(&pingedUserSlotCache{
					helperConcurrencyCacheStub: helperConcurrencyCacheStub{waitAllowed: true}, rec: rec,
				}), SSEPingFormatClaude, 5*time.Millisecond),
				maxAccountSwitches: 1,
				cfg:                cfg,
			}
			c, _ := gin.CreateTestContext(rec)
			body := `{"model":"claude-opus-5-5","max_tokens":64,"stream":true,"thinking":{"type":"` + tc.thinking + `"},"messages":[{"role":"user","content":"hi"}]}`
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(body))
			c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), ctxkey.Group, group))
			c.Request.Header.Set("anthropic-beta", tc.beta)
			c.Set(string(middleware.ContextKeyAPIKey), apiKey)
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: apiKey.UserID, Concurrency: 1})

			h.Messages(c)

			require.Equal(t, http.StatusOK, rec.Code)
			frames := strings.Split(strings.ReplaceAll(rec.Body.String(), string(SSEPingFormatClaude), ""), "\n\n")
			require.Len(t, frames, 2, "want one complete frame after the pings: %q", rec.Body.String())
			require.Empty(t, frames[1])
			event, data, _ := strings.Cut(frames[0], "\n")
			require.Equal(t, "error", strings.TrimSpace(strings.TrimPrefix(event, "event:")), rec.Body.String())
			payload := strings.TrimPrefix(data, "data:")
			require.True(t, gjson.Valid(payload), payload)
			require.NotContains(t, payload, `\u003c`)
			require.Equal(t, "error", gjson.Get(payload, "type").String())
			require.Equal(t, tc.wantType, gjson.Get(payload, "error.type").String())
			require.Contains(t, gjson.Get(payload, "error.message").String(), tc.wantMessage)
		})
	}
}

func TestGatewayQueueAndUpstreamHeartbeatFallback(t *testing.T) {
	t.Run("queue heartbeat excluded from OpenAI keepalive adjusted written size and messages fallback", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		c.Header("Content-Type", "text/event-stream")
		written, err := c.Writer.Write([]byte(SSEPingFormatClaude))
		require.NoError(t, err)
		recordGatewayStreamHeartbeat(c, written)

		require.Equal(t, -1, service.OpenAICompactKeepaliveAdjustedWrittenSize(c))
		require.True(t, gatewayStreamHasOnlyHeartbeats(c))

		// OpenAI Messages fallback must still emit an SSE error event after queue heartbeat only.
		h := &OpenAIGatewayHandler{}
		require.True(t, h.ensureAnthropicErrorResponse(c, true))
		require.Contains(t, w.Body.String(), "event: error\n")
		require.Contains(t, w.Body.String(), `"Upstream request failed"`)
	})

	t.Run("responses failover exhausted emits response.failed after OpenAI keepalive only", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		c.Header("Content-Type", "text/event-stream")
		written, err := c.Writer.Write([]byte(": keepalive\n\n"))
		require.NoError(t, err)
		service.RecordOpenAIStreamKeepaliveBytes(c, written)

		require.True(t, gatewayStreamHasOnlyHeartbeats(c))
		(&GatewayHandler{}).handleResponsesFailoverExhausted(c, &service.UpstreamFailoverError{StatusCode: http.StatusBadGateway}, true)
		require.Contains(t, w.Body.String(), "event: response.failed\n")
		require.Contains(t, w.Body.String(), "All available accounts exhausted")
	})

}
