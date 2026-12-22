package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestobservation"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const beforeForwardMessage = "Client closed the connection before the request was forwarded 请求已收完，还没转发，客户端就断开了连接。"
const awaitingResponseMessage = "Client closed the connection while waiting for the response 请求已开始处理，还没拿到结果，客户端就断开了连接。"

func TestOpsClientClosedStage(t *testing.T) {
	for _, tc := range []struct {
		name, path, message                                                      string
		preread, account, upstream, attempt, upstreamError, ignore, responseBody bool
	}{
		{name: "before_forward", path: "/responses", preread: true, message: beforeForwardMessage},
		{name: "awaiting_upstream", path: "/v1/alpha/search", preread: true, account: true, upstream: true, message: awaitingResponseMessage},
		{name: "started_attempt", path: "/responses", account: true, attempt: true, message: awaitingResponseMessage},
		{name: "account_registered_zero", path: "/responses", preread: true, account: true},
		{name: "no_read_evidence", path: "/responses"},
		{name: "prior_upstream_error", path: "/responses", preread: true, account: true, upstream: true, upstreamError: true},
		{name: "ignored_before_forward", path: "/responses", preread: true, ignore: true},
		{name: "ignored_awaiting", path: "/responses", upstream: true, ignore: true},
		{name: "speech_before_forward", path: "/v1/audio/speech", preread: true, message: beforeForwardMessage},
		{name: "speech_awaiting", path: "/v1/audio/speech", account: true, upstream: true, message: awaitingResponseMessage},
		{name: "nonempty_response", path: "/responses", preread: true, upstream: true, responseBody: true, message: "context canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupOpsErrorLogTestQueue(t, 1)
			settings := `{"ignore_context_canceled":false}`
			if tc.ignore {
				settings = "{}"
			}
			ops := service.NewOpsService(nil, &opsAdvancedSettingsRepoStub{advanced: settings}, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			router := gin.New()
			router.Use(OpsErrorLoggerMiddleware(ops))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			router.POST(tc.path, middleware.RequestBodyLimit(1024), func(c *gin.Context) {
				if tc.preread {
					body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
					require.NoError(t, err)
					c.Request.Body = httputil.NewPrereadBody(body)
				}
				if tc.account {
					c.Set(opsAccountIDKey, int64(0))
				}
				if tc.upstream {
					service.SetOpsLatencyMs(c, service.OpsUpstreamLatencyMsKey, 131400)
				}
				if tc.attempt {
					requestobservation.FromRequest(c.Request).Attempt("http", 2)
				}
				if tc.upstreamError {
					c.Set(service.OpsUpstreamStatusCodeKey, 502)
				}
				cancel()
				if tc.responseBody {
					c.JSON(499, gin.H{"error": gin.H{"message": "context canceled", "type": "api_error"}})
					return
				}
				require.True(t, failoverClientGone(c))
			})
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader("{}")).WithContext(ctx))
			require.Equal(t, 499, rec.Code)
			if !tc.responseBody {
				require.Empty(t, rec.Body.String())
			}
			if tc.ignore {
				require.Empty(t, opsErrorLogQueue)
				return
			}
			require.Len(t, opsErrorLogQueue, 1)
			entry := (<-opsErrorLogQueue).entry
			require.Equal(t, tc.message, entry.ErrorMessage)
			if tc.upstreamError {
				require.Equal(t, "provider", entry.ErrorOwner)
				require.Equal(t, "upstream", entry.ErrorPhase)
			} else if tc.message == beforeForwardMessage || tc.message == awaitingResponseMessage {
				require.Equal(t, "client", entry.ErrorOwner)
				require.Equal(t, "request", entry.ErrorPhase)
				require.Equal(t, "invalid_request_error", entry.ErrorType)
				require.Equal(t, "client_request", entry.ErrorSource)
				require.Equal(t, "P3", entry.Severity)
				require.False(t, entry.IsBusinessLimited)
				require.Empty(t, entry.ErrorBody)
				if tc.upstream {
					require.NotNil(t, entry.UpstreamLatencyMs)
					require.EqualValues(t, 131400, *entry.UpstreamLatencyMs)
				}
				user := service.ToUserErrorRequest(&service.OpsErrorLog{Phase: entry.ErrorPhase, Type: entry.ErrorType, Message: entry.ErrorMessage})
				require.Equal(t, "invalid_request", user.Category)
				require.Equal(t, tc.message, user.Message)
				raw, err := json.Marshal(user)
				require.NoError(t, err)
				require.NotContains(t, string(raw), "upstream")
				require.NotContains(t, string(raw), "account_id")
			} else {
				require.Equal(t, "platform", entry.ErrorOwner)
				require.Equal(t, "P2", entry.Severity)
			}
		})
	}
}

// Coordinate the actual client disconnect with either a partial network read
// or the EOF returned by the underlying HTTP body.
type disconnectUploadReader struct {
	io.ReadCloser
	ctx      context.Context
	ready    chan struct{}
	atEOF    bool
	notified bool
}

func (r *disconnectUploadReader) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if !r.notified && ((!r.atEOF && n > 0) || (r.atEOF && err == io.EOF)) {
		r.notified = true
		close(r.ready)
		if r.atEOF {
			select {
			case <-r.ctx.Done():
			case <-time.After(5 * time.Second):
				return n, context.DeadlineExceeded
			}
		}
	}
	return n, err
}

func TestHTTPUploadClientClosedStage(t *testing.T) {
	for _, mode := range []string{"partial", "at_eof", "preread"} {
		for _, ignore := range []bool{false, true} {
			name := mode
			if ignore {
				name += "_ignored"
			}
			t.Run(name, func(t *testing.T) {
				setupOpsErrorLogTestQueue(t, 1)
				settings := `{"ignore_context_canceled":false}`
				if ignore {
					settings = "{}"
				}
				ops := service.NewOpsService(nil, &opsAdvancedSettingsRepoStub{advanced: settings}, nil, nil, nil, nil, nil, nil, nil, nil, nil)
				account := newPinnedCodexAccount(1, service.StatusActive, true, false)
				account.Concurrency = 0
				repo := &openAIWSFailoverHandlerAccountRepoStub{accounts: []service.Account{account}}
				cfg := &config.Config{RunMode: config.RunModeSimple}
				usage := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 4)}
				upstream := &openAIHTTPPassthroughFailoverUpstream{}
				billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
				t.Cleanup(billing.Stop)
				gateway := service.NewOpenAIGatewayService(repo, usage, nil, nil, nil, nil, nil, cfg,
					nil, nil, service.NewBillingService(cfg, nil), service.NewRateLimitService(repo, nil, cfg, nil, nil), billing, upstream,
					&service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
				h := NewOpenAIGatewayHandler(gateway, service.NewConcurrencyService(nil), billing, &service.APIKeyService{}, nil, nil, nil, nil, cfg)
				ready := make(chan struct{})
				finished := make(chan int, 1)
				var handlerReached, accountRegistered bool
				router := gin.New()
				router.Use(func(c *gin.Context) {
					c.Next()
					_, accountRegistered = c.Get(opsAccountIDKey)
					finished <- c.Writer.Status()
				}, OpsErrorLoggerMiddleware(ops))
				router.POST("/responses", middleware.RequestBodyLimit(1024), func(c *gin.Context) {
					if mode != "preread" {
						c.Request.Body = &disconnectUploadReader{ReadCloser: c.Request.Body, ctx: c.Request.Context(), ready: ready, atEOF: mode == "at_eof"}
					}
				}, middleware.RejectConflictingRequestFields(), func(c *gin.Context) {
					handlerReached = true
					if mode == "preread" {
						close(ready)
						select {
						case <-c.Request.Context().Done():
						case <-time.After(5 * time.Second):
							c.Status(http.StatusGatewayTimeout)
							return
						}
					}
					group := &service.Group{ID: 42, Platform: service.PlatformOpenAI}
					c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 1, GroupID: &group.ID, Group: group, User: &service.User{ID: 2}})
					c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 2})
					h.Responses(c)
				})
				server := httptest.NewServer(router)
				defer server.Close()
				conn, err := net.DialTimeout("tcp", server.Listener.Addr().String(), 2*time.Second)
				require.NoError(t, err)
				defer func() { _ = conn.Close() }()
				body := `{"model":"gpt-5.6-sol","input":"hello"}`
				length := len(body)
				if mode == "partial" {
					body = "{"
				}
				_, err = fmt.Fprintf(conn, "POST /responses HTTP/1.1\r\nHost: test\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", length, body)
				require.NoError(t, err)
				select {
				case <-ready:
				case <-time.After(5 * time.Second):
					t.Fatal("server did not reach the requested upload stage")
				}
				require.NoError(t, conn.Close())
				select {
				case status := <-finished:
					require.Equal(t, 499, status)
				case <-time.After(5 * time.Second):
					t.Fatal("server did not finish canceled request")
				}
				require.Equal(t, mode == "preread", handlerReached)
				require.False(t, accountRegistered)
				require.Empty(t, upstream.calls())
				require.Empty(t, usage.created)
				if ignore {
					require.Empty(t, opsErrorLogQueue)
					return
				}
				require.Len(t, opsErrorLogQueue, 1)
				entry := (<-opsErrorLogQueue).entry
				require.Equal(t, "client", entry.ErrorOwner)
				require.Equal(t, "P3", entry.Severity)
				require.NotNil(t, entry.RequestObservation)
				raw, err := json.Marshal(entry.RequestObservation)
				require.NoError(t, err)
				var upload struct {
					MS *int64 `json:"upload_ms"`
				}
				require.NoError(t, json.Unmarshal(raw, &upload))
				require.NotNil(t, upload.MS)
				if mode == "partial" {
					require.Contains(t, entry.ErrorMessage, "上传中断")
					require.Equal(t, "read_body", entry.RequestObservation.FailurePhase)
					require.NotNil(t, entry.RequestObservation.BytesRead)
					require.EqualValues(t, 1, *entry.RequestObservation.BytesRead)
				} else {
					require.Equal(t, beforeForwardMessage, entry.ErrorMessage)
					require.Empty(t, entry.RequestObservation.FailurePhase)
					require.Empty(t, entry.RequestObservation.FailureKind)
				}
			})
		}
	}
}
