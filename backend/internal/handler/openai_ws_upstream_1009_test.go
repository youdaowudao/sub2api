package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOpenAIWSPassthroughPeer1009NotLocalReadLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	peerDone := make(chan error, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := coderws.Accept(w, r, nil)
		if err != nil {
			peerDone <- err
			return
		}
		defer func() { _ = conn.CloseNow() }()
		// The remote peer genuinely rejects the request while reading it, with
		// its own limit, well below the gateway's configured client read limit.
		conn.SetReadLimit(256)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _, err = conn.Read(ctx)
		peerDone <- err
	}))
	defer upstream.Close()
	h := newOpenAIWSPassthroughHandlerHarness(t, upstream.URL)
	before, err := h.handler.gatewayService.WSIngressRuntimeStatus()
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	payload := []byte(`{"type":"response.create","model":"gpt-5.1","stream":true,"input":[{"role":"user","content":[{"type":"input_text","text":"` + strings.Repeat("a", 16<<10) + `"}]}]}`)
	require.NoError(t, h.clientConn.Write(ctx, coderws.MessageText, payload))
	_, _, err = h.clientConn.Read(ctx)
	require.Equal(t, coderws.StatusMessageTooBig, coderws.CloseStatus(err))
	select {
	case err := <-peerDone:
		require.ErrorIs(t, err, coderws.ErrMessageTooBig)
	case <-ctx.Done():
		t.Fatal("upstream did not reject the message")
	}
	select {
	case <-h.handlerDone:
	case <-ctx.Done():
		t.Fatal("gateway did not release the websocket")
	}
	after, err := h.handler.gatewayService.WSIngressRuntimeStatus()
	require.NoError(t, err)
	require.Equal(t, before.MessageSizeClosesTotal, after.MessageSizeClosesTotal, "peer limit must not count against local ingress size metrics")
	require.Zero(t, after.OpenConnections)
	require.Zero(t, after.BudgetUsedBytes)
}
