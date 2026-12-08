//go:build unit && !red_old

package repository

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestWSHTTPBridgeCompressionRealWireAndDisconnectReleasesBudget(t *testing.T) {
	for _, encoding := range []string{"gzip", "zstd"} {
		t.Run(encoding, func(t *testing.T) {
			const readLimit = 1 << 20
			text := strings.Repeat("bridge payload ", 3000)
			wireBodies := make(chan []byte, 1)
			upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, encoding, r.Header.Get("Content-Encoding"))
				body, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				body = decodeCompression(t, encoding, body)
				wireBodies <- body
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_compressed\",\"model\":\"gpt-5.4\",\"output\":[],\"usage\":{\"input_tokens\":2,\"output_tokens\":1}}}\n\n")
			}))
			defer upstreamServer.Close()
			host, _, err := net.SplitHostPort(strings.TrimPrefix(upstreamServer.URL, "http://"))
			require.NoError(t, err)
			cfg := &config.Config{}
			cfg.Security.URLAllowlist.AllowInsecureHTTP = true
			cfg.Gateway.UpstreamGzipRequestHosts = []string{host}
			cfg.Gateway.OpenAIWS.Enabled = true
			cfg.Gateway.OpenAIWS.APIKeyEnabled = true
			cfg.Gateway.OpenAIWS.OAuthEnabled = true
			cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
			cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
			cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 3
			cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 3
			cfg.Gateway.OpenAIWS.ClientReadLimitBytes = readLimit
			account := &service.Account{ID: 31, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
				Status: service.StatusActive, Schedulable: true, Concurrency: 1,
				Credentials: map[string]any{"api_key": "synthetic", "base_url": upstreamServer.URL},
				Extra:       map[string]any{"openai_apikey_responses_websockets_v2_mode": service.OpenAIWSIngressModeHTTPBridge}}
			upstream, ok := NewHTTPUpstream(cfg).(*httpUpstreamService)
			require.True(t, ok)
			if encoding == "zstd" {
				account.Type = service.AccountTypeOAuth
				account.Credentials = map[string]any{"access_token": "synthetic"}
				account.Extra = map[string]any{"openai_oauth_responses_websockets_v2_mode": service.OpenAIWSIngressModeHTTPBridge, "codex_request_compression": true}
				base := &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(ctx, network, strings.TrimPrefix(upstreamServer.URL, "http://"))
				}}
				defer base.CloseIdleConnections()
				entry, err := upstream.getClientEntry("", account.ID, account.Concurrency, service.HTTPUpstreamProfileOpenAI, false, false)
				require.NoError(t, err)
				entry.client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					wire := req.Clone(req.Context())
					wire.URL.Scheme = "http"
					return base.RoundTrip(wire)
				})}
			}
			gateway := service.NewOpenAIGatewayService(nil, nil, nil, nil, nil, nil, nil,
				cfg, nil, nil, service.NewBillingService(cfg, nil), nil, nil, upstream,
				&service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
			defer gateway.CloseOpenAIWSPool()
			budget := pkghttputil.NewBodyMemoryBudget(16 << 20)
			finished := make(chan pkghttputil.BodyMemoryBudgetSnapshot, 1)
			bridge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				func() {
					ctx, release := pkghttputil.WithRequestBodyMemoryBudget(r.Context(), budget)
					defer release()
					ctx, releaseWS, err := pkghttputil.BeginWSRequestBodyMemory(ctx, readLimit)
					require.NoError(t, err)
					defer releaseWS()
					conn, err := coderws.Accept(w, r, nil)
					require.NoError(t, err)
					defer func() { _ = conn.CloseNow() }()
					conn.SetReadLimit(readLimit)
					_, first, owner, err := service.ReadOpenAIWSClientMessageWithBodyMemory(ctx, ctx, readLimit, conn, 3*time.Second, coderws.StatusGoingAway, "first frame timeout")
					require.NoError(t, err)
					defer owner.Drop()
					c, _ := gin.CreateTestContext(httptest.NewRecorder())
					c.Request = r.Clone(ctx)
					_ = gateway.ProxyResponsesWebSocketFromClient(pkghttputil.WithWSBodyMemorySource(ctx, owner), c, conn, account, "synthetic", first,
						&service.OpenAIWSIngressHooks{ClientLifecycleContext: ctx})
				}()
				finished <- budget.Snapshot()
			}))
			defer bridge.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			client, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(bridge.URL, "http"), nil)
			require.NoError(t, err)
			defer func() { _ = client.CloseNow() }()
			payload := []byte(`{"type":"response.create","model":"gpt-5.4","input":"` + text + `"}`)
			require.NoError(t, client.Write(ctx, coderws.MessageText, payload))
			for {
				_, event, err := client.Read(ctx)
				require.NoError(t, err)
				if gjson.GetBytes(event, "type").String() == "response.completed" {
					break
				}
			}
			body := <-wireBodies
			require.Equal(t, "gpt-5.4", gjson.GetBytes(body, "model").String())
			require.Contains(t, string(body), text)
			require.NotEqual(t, "response.create", gjson.GetBytes(body, "type").String())
			require.Positive(t, budget.Snapshot().WSUsed, "the connected bridge still owns its history")
			require.NoError(t, client.CloseNow())
			select {
			case final := <-finished:
				require.Zero(t, final.Used)
				require.Zero(t, final.WSUsed)
			case <-ctx.Done():
				t.Fatal("bridge did not release body owners after client disconnect")
			}
		})
	}
}
