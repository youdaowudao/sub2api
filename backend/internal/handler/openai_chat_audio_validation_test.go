//go:build unit

package handler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/model"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestChatAudioValidationHandlerSchedulerBoundary(t *testing.T) {
	gin.SetMode(gin.TestMode)
	settingsService := service.NewSettingService(&contentModerationHandlerSettingRepo{}, &config.Config{})
	settings, err := settingsService.GetAllSettings(context.Background())
	require.NoError(t, err)
	originalSchedulerEnabled := settings.OpenAIAdvancedSchedulerEnabled
	t.Cleanup(func() {
		settings.OpenAIAdvancedSchedulerEnabled = originalSchedulerEnabled
		require.NoError(t, settingsService.UpdateSettings(context.Background(), settings))
	})
	for _, platform := range []string{service.PlatformOpenAI, service.PlatformGrok} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%t", platform, stream), func(t *testing.T) {
				settings.OpenAIAdvancedSchedulerEnabled = true
				require.NoError(t, settingsService.UpdateSettings(context.Background(), settings))
				handler, repo, upstream, _, cleanup := newGrokCredentialFailoverHandler(t, "first_402")
				defer cleanup()
				for index := range repo.accounts {
					repo.accounts[index].Platform = platform
				}
				recorder := httptest.NewRecorder()
				cache := &concurrencyCacheMock{
					acquireUserSlotFn:    func(context.Context, int64, int, string) (bool, error) { return !stream || recorder.Flushed, nil },
					acquireAccountSlotFn: func(context.Context, int64, int, string) (bool, error) { return true, nil },
				}
				handler.concurrencyHelper = NewConcurrencyHelper(service.NewConcurrencyService(cache), SSEPingFormatComment, time.Millisecond)
				groupID := int64(901)
				apiKey := &service.APIKey{ID: 902, GroupID: &groupID, User: &service.User{ID: 903, Status: service.StatusActive}, Group: &service.Group{ID: groupID, Platform: platform, Status: service.StatusActive}}
				setupOpsErrorLogTestQueue(t, 4)
				ops := service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
				router := gin.New()
				router.Use(OpsErrorLoggerMiddleware(ops))
				router.Use(func(ginContext *gin.Context) {
					ginContext.Set(string(middleware.ContextKeyAPIKey), apiKey)
					if stream && platform == service.PlatformGrok {
						// The previous attempt must not own this turn's local validation error.
						ginContext.Set(service.OpsUpstreamErrorsKey, []*service.OpsUpstreamErrorEvent{{
							UpstreamStatusCode: http.StatusServiceUnavailable, Message: "earlier attempt failed",
						}})
					}
					ginContext.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 903, Concurrency: 1})
				})
				router.POST("/v1/chat/completions", handler.ChatCompletions)
				model := "gpt-5"
				if platform == service.PlatformGrok {
					model = "grok-4.5"
				}
				body := fmt.Sprintf(`{"model":%q,"stream":%t,"prompt_cache_key":"audio-boundary-session","messages":[{"role":"user","content":[{"type":"input_audio","input_audio":{"data":"YXVkaW8=","format":"wav"}}]}]}`, model, stream)
				if platform == service.PlatformGrok {
					body = strings.Replace(body, `"type":"input_audio"`, `"type":"input_audio","type":"text","text":"hidden"`, 1)
				}
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body)).WithContext(ctx)
				router.ServeHTTP(recorder, request)
				require.Empty(t, upstream.hits)
				require.Greater(t, len(opsErrorLogQueue), 0)
				entry := (<-opsErrorLogQueue).entry
				require.Equal(t, http.StatusBadRequest, entry.StatusCode)
				require.Equal(t, "invalid_request_error", entry.ErrorType)
				require.Equal(t, "request", entry.ErrorPhase)
				require.Equal(t, "client", entry.ErrorOwner)
				require.Equal(t, stream, entry.Stream)
				if stream {
					require.Nil(t, entry.UpstreamStatusCode)
					require.Nil(t, entry.UpstreamErrorsJSON)
				}
				if stream && platform == service.PlatformGrok {
					// Only the earlier, genuine failure can have its own telemetry row.
					require.Len(t, opsErrorLogQueue, 1)
					previous := (<-opsErrorLogQueue).entry
					require.Equal(t, http.StatusOK, previous.StatusCode)
					require.Equal(t, "upstream", previous.ErrorPhase)
					require.Contains(t, previous.ErrorMessage, "earlier attempt failed")
				}
				require.Len(t, opsErrorLogQueue, 0)
				require.Contains(t, recorder.Body.String(), "input_audio")
				metrics := handler.gatewayService.SnapshotOpenAIAccountSchedulerMetrics()
				require.Positive(t, metrics.SelectTotal)
				require.Zero(t, metrics.RuntimeStatsAccountCount, "local validation must not update scheduler EWMA")
				if stream {
					require.True(t, recorder.Flushed)
					require.Equal(t, http.StatusOK, recorder.Code)
					require.True(t, strings.HasPrefix(recorder.Body.String(), ":\n\n"))
					require.Contains(t, recorder.Body.String(), "data: {\"error\":")
					require.True(t, strings.HasSuffix(recorder.Body.String(), "\n\n"))
				} else {
					require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
					require.Equal(t, "invalid_request_error", gjson.Get(recorder.Body.String(), "error.type").String())
				}
			})
		}
	}
}

// Exercise the real Chat failover loop: the first account sends the native
// request, the second rejects the same request during Responses conversion.
func TestChatInputAudioHTTP400AfterNative503(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, skip := range []bool{false, true} {
		t.Run(fmt.Sprintf("skip=%t", skip), func(t *testing.T) {
			setupOpsErrorLogTestQueue(t, 4)
			handler, repo, upstream, _, cleanup := newGrokCredentialFailoverHandler(t, "nil_provider")
			defer cleanup()
			accounts := preContentAccounts(2)
			for i := range accounts {
				accounts[i].Extra = map[string]any{"openai_responses_supported": i != 0}
				accounts[i].Credentials["base_url"] = "https://upstream.example"
			}
			repo.accounts = accounts
			upstream.failureStatus = map[int64]int{accounts[0].ID: http.StatusServiceUnavailable}
			rule := &model.ErrorPassthroughRule{
				ID: 1, Name: "first attempt", Enabled: true, MatchMode: model.MatchModeAny,
				ErrorCodes: []int{http.StatusServiceUnavailable}, Platforms: []string{service.PlatformOpenAI},
				PassthroughCode: true, PassthroughBody: true, SkipMonitoring: skip,
			}
			handler.errorPassthroughService = service.NewErrorPassthroughService(&errorPassthroughRepoStub{
				rules: []*model.ErrorPassthroughRule{rule},
			}, nil)
			groupID := int64(911)
			apiKey := &service.APIKey{
				ID: 912, GroupID: &groupID, User: &service.User{ID: 913, Status: service.StatusActive},
				Group: &service.Group{ID: groupID, Platform: service.PlatformOpenAI, Status: service.StatusActive},
			}
			router := gin.New()
			router.Use(OpsErrorLoggerMiddleware(service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)))
			var attempts []*service.OpsUpstreamErrorEvent
			var selected int64
			router.Use(func(c *gin.Context) {
				c.Set(string(middleware.ContextKeyAPIKey), apiKey)
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: apiKey.User.ID, Concurrency: 1})
				c.Next()
				value, _ := c.Get(service.OpsUpstreamErrorsKey)
				attempts, _ = value.([]*service.OpsUpstreamErrorEvent)
				selected = c.GetInt64(opsAccountIDKey)
			})
			router.POST("/v1/chat/completions", handler.ChatCompletions)
			const payload = `{"model":"gpt-5","messages":[{"role":"user","content":[{"type":"input_audio","input_audio":{"data":"YXVkaW8=","format":"wav"}}]}]}`
			req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(payload))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			require.Equal(t, "invalid_request_error", gjson.Get(rec.Body.String(), "error.type").String())
			require.Contains(t, rec.Body.String(), "input_audio")
			require.False(t, gjson.Get(rec.Body.String(), "error.code").Exists())
			require.Equal(t, []int64{accounts[0].ID}, upstream.accountHits())
			require.Equal(t, accounts[1].ID, selected)
			require.Len(t, attempts, 1)
			require.Equal(t, accounts[0].ID, attempts[0].AccountID)
			require.Equal(t, http.StatusServiceUnavailable, attempts[0].UpstreamStatusCode)
			require.Equal(t, skip, attempts[0].SkipMonitoring)

			require.Len(t, opsErrorLogQueue, 1)
			entry := (<-opsErrorLogQueue).entry
			require.Equal(t, http.StatusBadRequest, entry.StatusCode)
			require.Equal(t, "invalid_request_error", entry.ErrorType)
			require.Equal(t, "request", entry.ErrorPhase)
			require.Equal(t, "client", entry.ErrorOwner)
			require.False(t, entry.Stream)
			require.Nil(t, entry.AccountID)
			require.Empty(t, entry.UpstreamEndpoint)
			require.Empty(t, entry.UpstreamModel)
			require.Nil(t, entry.UpstreamStatusCode)
			require.Nil(t, entry.UpstreamErrorMessage)
			require.Nil(t, entry.UpstreamErrorDetail)
			require.Nil(t, entry.UpstreamErrorsJSON)
			require.Empty(t, entry.UpstreamErrors)
			require.Nil(t, entry.UpstreamLatencyMs)
		})
	}
}

// An upstream 400 can share both the request scope and the user-visible error
// type. Its own rule and evidence must still apply, even with identical text.
func TestChatOtherHTTP400KeepsPassthroughMonitoring(t *testing.T) {
	for _, skip := range []bool{false, true} {
		t.Run(fmt.Sprintf("skip=%t", skip), func(t *testing.T) {
			setupOpsErrorLogTestQueue(t, 2)
			router := gin.New()
			router.Use(OpsErrorLoggerMiddleware(service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)))
			router.POST("/v1/chat/completions", func(c *gin.Context) {
				service.MarkOpsRequestScopedError(c, "invalid_request_error")
				c.Set(service.OpsUpstreamErrorsKey, []*service.OpsUpstreamErrorEvent{
					{UpstreamStatusCode: http.StatusBadRequest, Message: "invalid input_audio", SkipMonitoring: skip},
				})
				c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "message": "invalid input_audio"}})
			})
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil))
			require.Equal(t, http.StatusBadRequest, rec.Code)
			if skip {
				require.Len(t, opsErrorLogQueue, 0)
				return
			}
			require.Len(t, opsErrorLogQueue, 1)
			entry := (<-opsErrorLogQueue).entry
			require.NotNil(t, entry.UpstreamStatusCode)
			require.Equal(t, http.StatusBadRequest, *entry.UpstreamStatusCode)
			require.NotNil(t, entry.UpstreamErrorsJSON)
		})
	}
}
