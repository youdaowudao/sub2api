//go:build !red_old

package handler

import (
	"context"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAsyncImageFinalAccountEvidenceDoesNotUsePreviousAttempt(t *testing.T) {
	for _, auth := range []bool{false, true} {
		name := "local"
		if auth {
			name = "account_auth"
		}
		t.Run(name, func(t *testing.T) {
			setupOpsErrorLogTestQueue(t, 4)
			ops := service.NewOpsService(&ingressRejectOpsRepo{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			store := &asyncImageMemoryStore{tasks: map[string]*service.ImageTaskRecord{}}
			h := NewAsyncImageHandler(service.NewImageTaskServiceWithUploader(store, nil, time.Hour, time.Minute), &OpenAIGatewayHandler{opsService: ops})
			h.execute = func(_ string, c *gin.Context) {
				setOpsRequestContext(c, "fixture-model", false)
				setOpsSelectedAccount(c, 636)
				events := []*service.OpsUpstreamErrorEvent{{AccountID: 636, UpstreamStatusCode: 503, UpstreamRequestID: "earlier-provider-id", Message: "earlier failed"}}
				setOpsSelectedAccount(c, 637)
				if auth {
					events = append(events, &service.OpsUpstreamErrorEvent{AccountID: 637, Stage: string(service.GatewayFailureStageAccountAuth), Message: "account authentication failed"})
				}
				c.Set(service.OpsUpstreamErrorsKey, events)
				c.JSON(http.StatusBadGateway, gin.H{"error": gin.H{"type": "api_error", "message": "task failed"}})
			}
			router := gin.New()
			router.Use(func(c *gin.Context) {
				groupID := int64(8)
				c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{ID: 9, UserID: 7, GroupID: &groupID, Group: &service.Group{ID: 8, Platform: service.PlatformOpenAI, AllowImageGeneration: true}})
				c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 7})
				c.Next()
			})
			router.POST("/v1/images/generations/async", h.Submit)
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/v1/images/generations/async", strings.NewReader(`{"model":"gpt-image-1","prompt":"draw"}`))
			req.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(w, req)
			require.Equal(t, http.StatusAccepted, w.Code)
			id := gjson.Get(w.Body.String(), "task_id").String()
			require.NotEmpty(t, id)
			select {
			case logged := <-opsErrorLogQueue:
				stored, err := store.Get(context.Background(), id)
				require.NoError(t, err)
				require.Equal(t, "not_sent", stored.Dispatch)
				require.Empty(t, logged.entry.AsyncTask.ObservedRequestID)
				require.Nil(t, logged.entry.UpstreamStatusCode)
				if auth {
					require.Equal(t, "account_auth", logged.entry.ErrorPhase)
					require.EqualValues(t, 637, *logged.entry.AccountID)
					require.EqualValues(t, 637, *stored.AccountID)
				} else {
					require.Equal(t, "internal", logged.entry.ErrorPhase)
					require.Nil(t, logged.entry.AccountID)
					require.Nil(t, stored.AccountID)
				}
			case <-time.After(time.Second):
				t.Fatal("missing final image failure")
			}
		})
	}
}

func TestAsyncErrorSkipMonitoringRequiresCurrentAttempt(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	meta := service.NewOpsAsyncTask("image", "fixture-task", "generation")
	meta.Dispatch = "sent"
	meta.UpstreamObservedAtMs = 2000
	entry := service.OpsAsyncFailure(meta, 400, "request", "content rejected")
	account := int64(636)
	entry.AccountID = &account
	c.Set(service.OpsUpstreamErrorsKey, []*service.OpsUpstreamErrorEvent{{AccountID: 636, AtUnixMs: 2001, SkipMonitoring: true}})
	require.True(t, shouldSkipAsyncTaskFailure(c, entry))
	c.Set(service.OpsUpstreamErrorsKey, []*service.OpsUpstreamErrorEvent{{AccountID: 635, AtUnixMs: 2001, SkipMonitoring: true}})
	require.False(t, shouldSkipAsyncTaskFailure(c, entry))
	c.Set(service.OpsUpstreamErrorsKey, []*service.OpsUpstreamErrorEvent{{AccountID: 636, AtUnixMs: 1999, SkipMonitoring: true}})
	require.False(t, shouldSkipAsyncTaskFailure(c, entry))
}
