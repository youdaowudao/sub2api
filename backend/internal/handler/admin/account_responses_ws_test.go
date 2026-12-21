//go:build unit && !red_old

package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestAccountHandlerResponsesWSDirectUpgradeDoesNotRecoverAccount(t *testing.T) {
	gin.SetMode(gin.TestMode)
	observed := make(chan []byte, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" || r.Method != http.MethodGet ||
			r.Header.Get("OpenAI-Beta") != "responses_websockets=2026-02-06" ||
			r.Header.Get("Authorization") != "Bearer fixture-only" {
			t.Errorf("unexpected WS upgrade: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		conn, err := coderws.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		kind, payload, err := conn.Read(ctx)
		if err != nil || kind != coderws.MessageText {
			t.Errorf("read response.create: %v", err)
			return
		}
		observed <- payload
		if err := conn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.completed","response":{"id":"resp_fixture","status":"completed"}}`)); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	cfg := &config.Config{}
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	account := &service.Account{ID: 1, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusError,
		Credentials: map[string]any{"api_key": "fixture-only", "base_url": server.URL}}
	repo := &accountAlphaSearchHandlerRepo{account: account}
	upstream := &accountAlphaSearchHandlerTransport{}
	svc := service.NewAccountTestService(repo, nil, nil, nil, nil, upstream, cfg, nil)
	svc.SetOpenAIGatewayService(service.NewOpenAIGatewayService(repo, nil, nil, nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil, upstream, nil, nil, nil, nil, nil, nil, nil, nil))
	h := &AccountHandler{accountTestService: svc, rateLimitService: service.NewRateLimitService(repo, nil, cfg, nil, nil)}
	router := gin.New()
	router.POST("/api/v1/admin/accounts/:id/test", h.Test)
	call := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/accounts/1/test", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)
		return rec
	}
	for _, invalid := range []string{
		`{"mode":"responses_ws","model_id":"m","test_concurrency":1}`,
		`{"mode":" RESPONSES_WS ","model_id":"m","mapping_target":"target"}`,
		`{"mode":"responses_ws","model_id":"m","prompt":"not the fixed test"}`,
	} {
		require.Equal(t, http.StatusBadRequest, call(invalid).Code)
	}
	require.Zero(t, repo.reads)

	rec := call(`{"mode":"responses_ws","model_id":"mock-model"}`)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"success":true`)
	require.Contains(t, rec.Body.String(), "WS 握手成功")
	select {
	case payload := <-observed:
		require.Equal(t, "response.create", gjson.GetBytes(payload, "type").String())
		require.Equal(t, "mock-model", gjson.GetBytes(payload, "model").String())
		require.Equal(t, "false", gjson.GetBytes(payload, "store").Raw)
	default:
		t.Fatal("no upstream WebSocket request received")
	}
	require.Equal(t, 1, repo.reads)
	require.Zero(t, repo.clears)
	require.Zero(t, upstream.calls)

	// HTTP 200 with Responses-shaped output is not a successful WS upgrade.
	httpOnly := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Error("unexpected HTTP generation request")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"type\":\"response.completed\",\"response\":{\"id\":\"http_fixture\"}}\n\n"))
	}))
	defer httpOnly.Close()
	account.Credentials["base_url"] = httpOnly.URL
	rec = call(`{"mode":"responses_ws","model_id":"mock-model"}`)
	require.Contains(t, rec.Body.String(), `"type":"error"`)
	require.NotContains(t, rec.Body.String(), `"success":true`)
	require.Equal(t, 2, repo.reads)
	require.Zero(t, repo.clears)
	require.Zero(t, upstream.calls)
}
