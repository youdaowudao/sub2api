package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestAsyncImageFailureIsRecordedOnceAfterAcceptance(t *testing.T) {
	setupOpsErrorLogTestQueue(t, 4)
	ops := service.NewOpsService(&ingressRejectOpsRepo{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	store := &asyncImageMemoryStore{tasks: make(map[string]*service.ImageTaskRecord)}
	h := NewAsyncImageHandler(service.NewImageTaskServiceWithUploader(store, nil, time.Hour, time.Minute), &OpenAIGatewayHandler{opsService: ops})
	h.execute = func(_ string, c *gin.Context) {
		setOpsRequestContext(c, "fixture-model", false)
		setOpsSelectedAccount(c, 636)
		service.SetOpsUpstreamModel(c, "fixture-mapped")
		c.Set(service.OpsUpstreamErrorsKey, []*service.OpsUpstreamErrorEvent{{AccountID: 636, UpstreamStatusCode: 504, UpstreamRequestID: "fixture-provider-id", Message: "provider timed out"}})
		c.JSON(http.StatusGatewayTimeout, gin.H{"error": gin.H{"type": "result_unknown", "message": "provider timed out"}})
	}
	router := gin.New()
	router.Use(OpsErrorLoggerMiddleware(ops), func(c *gin.Context) {
		groupID := int64(8)
		c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{ID: 9, UserID: 7, GroupID: &groupID, Group: &service.Group{ID: groupID, Platform: service.PlatformOpenAI, AllowImageGeneration: true}})
		c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 7})
		c.Next()
	})
	router.POST("/v1/images/generations/async", h.Submit)
	router.GET("/v1/images/tasks/:task_id", h.Get)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/images/generations/async", strings.NewReader(`{"model":"fixture-model","prompt":"draw"}`)))
	require.Equal(t, http.StatusAccepted, w.Code)
	id := gjson.Get(w.Body.String(), "task_id").String()
	require.NotEmpty(t, id)
	require.Eventually(t, func() bool {
		row, err := store.Get(context.Background(), id)
		return err == nil && row.Status == service.ImageTaskStatusFailed
	}, time.Second, time.Millisecond)
	var job opsErrorLogJob
	select {
	case job = <-opsErrorLogQueue:
	case <-time.After(time.Second):
		t.Fatal("accepted asynchronous task failed without an ops error record")
	}
	require.Equal(t, http.StatusGatewayTimeout, job.entry.StatusCode)
	require.NotNil(t, job.entry.AccountID)
	require.EqualValues(t, 636, *job.entry.AccountID)
	require.NotNil(t, job.entry.GroupID)
	require.EqualValues(t, 8, *job.entry.GroupID)
	for range 3 {
		poll := httptest.NewRecorder()
		router.ServeHTTP(poll, httptest.NewRequest(http.MethodGet, "/v1/images/tasks/"+id, nil))
		require.Equal(t, http.StatusOK, poll.Code)
	}
	select {
	case <-opsErrorLogQueue:
		t.Fatal("polling duplicated the terminal error")
	default:
	}
}
