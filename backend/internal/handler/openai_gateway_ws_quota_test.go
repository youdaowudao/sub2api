//go:build unit && !red_old

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Real ingress handshake and client close, using existing local lease stub.
// The user budget is shared between distinct API keys, and the one-shot
// transport hint is isolated to the rejected key and explicit thread.
func TestWSIngressQuotaFallbackAndConcurrencyFollow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var acquired, maxConnections atomic.Int32
	cache := &concurrencyCacheMock{acquireIngressLeaseFn: func(_ context.Context, _ int64, max int, _ string) (bool, error) {
		acquired.Add(1)
		maxConnections.Store(int32(max))
		return true, nil
	}}
	h := newOpenAIHandlerForPreviousResponseIDValidation(t, cache)
	h.cfg = &config.Config{RunMode: config.RunModeSimple}
	h.cfg.Gateway.OpenAIWS.ClientReadLimitBytes = 64 << 10
	h.cfg.Gateway.OpenAIWS.ClientFirstMessageTimeoutSeconds = 10
	h.cfg.Gateway.OpenAIWS.MaxIngressConnectionsPerAPIKey = 64
	h.cfg.Gateway.OpenAIWS.KeyConnectionFollowUserConcurrency = true
	budget := pkghttputil.NewBodyMemoryBudgetWithLimits(8<<20, 4<<20, 200<<10, 300<<10)
	router := gin.New()
	router.Use(middleware.RequestBodyLimit(64<<10, budget))
	router.GET("/v1/responses", func(c *gin.Context) {
		keyID, _ := strconv.ParseInt(c.GetHeader("X-Fixture-Key"), 10, 64)
		userID, _ := strconv.ParseInt(c.GetHeader("X-Fixture-User"), 10, 64)
		key := &service.APIKey{ID: keyID, User: &service.User{ID: userID, Status: service.StatusActive}, Group: wsAllowlistGroup(true, "gpt-5.1")}
		c.Set(string(middleware.ContextKeyAPIKey), key)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: userID, Concurrency: 500})
		h.ResponsesWebSocket(c)
	})
	done := make(chan struct{}, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { router.ServeHTTP(w, r); done <- struct{}{} }))
	defer srv.Close()
	dial := func(key, user, thread string) (*coderws.Conn, *http.Response, error) {
		return coderws.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/v1/responses", &coderws.DialOptions{HTTPHeader: http.Header{"X-Fixture-Key": {key}, "X-Fixture-User": {user}, "Thread-Id": {thread}}})
	}
	closeSocket := func(conn *coderws.Conn) { require.NoError(t, conn.CloseNow()); wsBodyBudgetWaitDone(t, done) }
	open := func(key, user, thread string) *coderws.Conn {
		conn, resp, err := dial(key, user, thread)
		require.NoError(t, err)
		require.Equal(t, 101, resp.StatusCode)
		return conn
	}
	conn := open("101", "201", "thread-a")
	require.EqualValues(t, 500, maxConnections.Load())
	// Valid JSON; a long selected model's actual matcher scratch exhausts S.
	payload := []byte(`{"type":"response.create","model":"` + strings.Repeat("A", 8<<10) + `","input":"hello"}`)
	require.NoError(t, conn.Write(ctx, coderws.MessageText, payload))
	_, _, err := conn.Read(ctx)
	require.Equal(t, coderws.StatusTryAgainLater, coderws.CloseStatus(err))
	_ = conn.CloseNow()
	wsBodyBudgetWaitDone(t, done)
	require.Zero(t, budget.Snapshot().Used)

	closeSocket(open("102", "201", "thread-a"))
	closeSocket(open("101", "201", "thread-b"))
	beforeLeases, beforeDenials := acquired.Load(), budget.Snapshot().WSDenied
	conn, resp, err := dial("101", "201", "thread-a")
	require.Error(t, err)
	require.Nil(t, conn)
	require.NotNil(t, resp)
	require.Equal(t, http.StatusUpgradeRequired, resp.StatusCode)
	wsBodyBudgetWaitDone(t, done)
	require.Equal(t, beforeLeases, acquired.Load())
	require.Equal(t, beforeDenials, budget.Snapshot().WSDenied)
	closeSocket(open("101", "201", "thread-a"))

	first := open("101", "201", "one")
	defer first.CloseNow()
	second := open("102", "201", "two")
	defer second.CloseNow()
	beforeLeases = acquired.Load()
	conn, resp, err = dial("103", "201", "three")
	require.Error(t, err)
	require.Nil(t, conn)
	require.NotNil(t, resp)
	require.Equal(t, http.StatusUpgradeRequired, resp.StatusCode)
	wsBodyBudgetWaitDone(t, done)
	require.Equal(t, beforeLeases, acquired.Load())
	closeSocket(open("104", "202", "other-user"))
	closeSocket(first)
	closeSocket(second)
	require.Zero(t, budget.Snapshot().Used)
}
