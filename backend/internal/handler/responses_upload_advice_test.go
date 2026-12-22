package handler

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestResponsesUploadFailureNormalizedBodyLimit(t *testing.T) {
	const expectedMessage = "Request body too large, limit is 16B 请求超过大小上限。请保留原会话和截图，在新会话用文字摘要继续。"
	cfg := &config.Config{}
	cfg.Gateway.MaxBodySize = 16
	openAI := newOpenAIHandlerForPreviousResponseIDValidation(t, nil)
	openAI.cfg = cfg
	generic := &GatewayHandler{cfg: cfg}

	for _, tc := range []struct {
		name, field, phase, errorType, owner, source string
		handler                                      gin.HandlerFunc
	}{
		{"openai", "type", "request", "invalid_request_error", "client", "client_request", openAI.Responses},
		{"generic", "code", "internal", "api_error", "platform", "gateway", generic.Responses},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupOpsErrorLogTestQueue(t, 1)
			ops := service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			router := gin.New()
			router.Use(OpsErrorLoggerMiddleware(ops))
			router.POST("/v1/responses", func(c *gin.Context) {
				c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 1, User: &service.User{ID: 1}})
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 1, Concurrency: 1})
				// The raw JSON fits. Escaping the embedded tab adds five bytes.
				c.Request.Body = httputil.NewPrereadBody([]byte("{\"input\":\"x\t\"}"))
			}, tc.handler)

			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/responses", nil))
			require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
			require.JSONEq(t, "{\"error\":{\""+tc.field+"\":\"invalid_request_error\",\"message\":\""+expectedMessage+"\"}}", rec.Body.String())
			require.Equal(t, int64(1), OpsErrorLogQueueLength())
			job := <-opsErrorLogQueue
			require.Equal(t, "Request body too large, limit is 16B", job.entry.ErrorMessage)
			require.Equal(t, tc.phase, job.entry.ErrorPhase)
			require.Equal(t, tc.errorType, job.entry.ErrorType)
			require.Equal(t, tc.owner, job.entry.ErrorOwner)
			require.Equal(t, tc.source, job.entry.ErrorSource)
			require.JSONEq(t, rec.Body.String(), job.entry.ErrorBody)
		})
	}
}

func TestResponsesUploadFailureOpsMessage(t *testing.T) {
	const timedOut = "Timed out reading request body"
	const bilingual = timedOut + " 上传超时。若反复发生，请保留原会话和截图，在新会话用文字摘要继续。"
	const withProgress = timedOut + ` 上传超时：请求约 2 字节，[0-9]+ 秒内只收到 0 字节。若反复发生，请保留原会话和截图，在新会话用文字摘要继续。`

	for _, ignore := range []bool{false, true} {
		name, settings := "record-client-close", "{\"ignore_context_canceled\":false}"
		if ignore {
			name, settings = "ignore-client-close", "{}"
		}
		t.Run(name, func(t *testing.T) {
			setupOpsErrorLogTestQueue(t, 2)
			ops := service.NewOpsService(nil, &opsAdvancedSettingsRepoStub{advanced: settings}, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			require.Equal(t, ignore, ops.OpsAdvancedSettingsSnapshot().IgnoreContextCanceled)
			router := gin.New()
			router.Use(middleware.RequestLogger(), middleware.ClientRequestID(), OpsErrorLoggerMiddleware(ops))
			router.POST("/responses", middleware.RejectConflictingRequestFields(), func(c *gin.Context) {
				c.Status(http.StatusNoContent)
			})

			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/responses", strings.NewReader("{}")).WithContext(ctx))
			require.Equal(t, statusClientClosedRequest, rec.Code)
			require.Empty(t, rec.Body.String())
			cancelID := rec.Header().Get("X-Request-ID")
			require.NotEmpty(t, cancelID)
			if !ignore {
				require.Equal(t, int64(1), OpsErrorLogQueueLength())
				entry := (<-opsErrorLogQueue).entry
				require.Equal(t, cancelID, entry.RequestID)
				require.Equal(t, statusClientClosedRequest, entry.StatusCode)
				require.Equal(t, "internal", entry.ErrorPhase)
				require.Equal(t, "api_error", entry.ErrorType)
				require.Equal(t, "platform", entry.ErrorOwner)
				require.Equal(t, "gateway", entry.ErrorSource)
				require.Empty(t, entry.ErrorMessage)
			}
			require.Empty(t, opsErrorLogQueue)

			req := httptest.NewRequest(http.MethodPost, "/responses", strings.NewReader("{}"))
			req.Body = timeoutUploadBody{}
			rec = httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, http.StatusRequestTimeout, rec.Code)
			require.Regexp(t, withProgress, rec.Body.String())
			require.Equal(t, 1, len(opsErrorLogQueue))
			entry := (<-opsErrorLogQueue).entry
			timeoutID := rec.Header().Get("X-Request-ID")
			require.NotEmpty(t, timeoutID)
			require.NotEqual(t, cancelID, timeoutID)
			require.Equal(t, timeoutID, entry.RequestID)
			require.Equal(t, http.StatusRequestTimeout, entry.StatusCode)
			require.Equal(t, timedOut, entry.ErrorMessage)
			require.Equal(t, "invalid_request_error", entry.ErrorType)
			require.JSONEq(t, rec.Body.String(), entry.ErrorBody)

			rec = httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/responses", strings.NewReader("{}")))
			require.Equal(t, http.StatusNoContent, rec.Code)
			successID := rec.Header().Get("X-Request-ID")
			require.NotEmpty(t, successID)
			require.NotEqual(t, cancelID, successID)
			require.NotEqual(t, timeoutID, successID)
			require.Empty(t, opsErrorLogQueue)
		})
	}

	// An unrelated response can already contain the same text. It has no
	// request body failure marker and must keep its original Ops message.
	setupOpsErrorLogTestQueue(t, 1)
	ops := service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	router := gin.New()
	router.Use(OpsErrorLoggerMiddleware(ops))
	router.POST("/responses", func(c *gin.Context) {
		c.JSON(http.StatusRequestTimeout, gin.H{"error": gin.H{"type": "invalid_request_error", "message": bilingual}})
	})
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/responses", nil))
	require.Equal(t, int64(1), OpsErrorLogQueueLength())
	require.Equal(t, bilingual, (<-opsErrorLogQueue).entry.ErrorMessage)

	t.Run("original-status-must-match", func(t *testing.T) {
		setupOpsErrorLogTestQueue(t, 1)
		router := gin.New()
		router.Use(func(c *gin.Context) {
			c.Writer = uploadAdviceStatusOverride{c.Writer}
		}, OpsErrorLoggerMiddleware(ops))
		router.POST("/responses", middleware.RejectConflictingRequestFields(), func(c *gin.Context) {
			c.Status(http.StatusNoContent)
		})
		req := httptest.NewRequest(http.MethodPost, "/responses", strings.NewReader("{}"))
		req.Body = timeoutUploadBody{}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
		require.Equal(t, int64(1), OpsErrorLogQueueLength())
		require.Regexp(t, "^"+withProgress+"$", (<-opsErrorLogQueue).entry.ErrorMessage)
	})
}

func TestResponsesUploadProgressOpsRecord(t *testing.T) {
	const interruption = "Client closed the connection before the request body was received 上传中断：请求体还没传完，客户端已断开连接。"
	const timeout = "Timed out reading request body"
	const progress = `请求约 16 字节，[0-9]+ 秒内只收到 7 字节`

	for _, tc := range []struct {
		name   string
		path   string
		status int
		ignore bool
		atEOF  bool
	}{
		{name: "timeout", path: "/v1/responses", status: http.StatusRequestTimeout},
		{name: "client_disconnect", path: "/responses", status: statusClientClosedRequest},
		{name: "speech_client_disconnect", path: "/v1/audio/speech", status: statusClientClosedRequest},
		{name: "ignored_client_disconnect", path: "/responses", status: statusClientClosedRequest, ignore: true},
		{name: "client_disconnect_after_eof", path: "/responses", status: statusClientClosedRequest, atEOF: true},
		{name: "other_route_timeout", path: "/v1/images/edits", status: http.StatusRequestTimeout},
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
			router.POST(tc.path, middleware.RequestBodyLimit(1024), middleware.RejectConflictingRequestFields(), func(c *gin.Context) {
				c.Status(http.StatusNoContent)
			})

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			req := httptest.NewRequest(http.MethodPost, tc.path, nil).WithContext(ctx)
			req.ContentLength = 16
			body := &failingUploadBody{partial: strings.NewReader("partial"), err: context.DeadlineExceeded}
			if tc.status == statusClientClosedRequest {
				body.err = context.Canceled
				body.cancel = cancel
			}
			if tc.atEOF {
				req.ContentLength = -1
				body.err = io.EOF
			}
			req.Body = body
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			require.Equal(t, tc.status, rec.Code)
			if tc.status == statusClientClosedRequest {
				require.Empty(t, rec.Body.String())
			}
			if tc.ignore {
				require.Empty(t, opsErrorLogQueue)
				return
			}

			require.Len(t, opsErrorLogQueue, 1)
			entry := (<-opsErrorLogQueue).entry
			require.Equal(t, tc.status, entry.StatusCode)
			require.Equal(t, "request", entry.ErrorPhase)
			require.Equal(t, "invalid_request_error", entry.ErrorType)
			require.Equal(t, "client", entry.ErrorOwner)
			require.Equal(t, "client_request", entry.ErrorSource)
			require.Equal(t, "P3", entry.Severity)
			if tc.path == "/responses" || tc.path == "/v1/responses" {
				require.NotNil(t, entry.RequestObservation)
				raw, err := json.Marshal(entry.RequestObservation)
				require.NoError(t, err)
				var upload struct {
					MS *int64 `json:"upload_ms"`
				}
				require.NoError(t, json.Unmarshal(raw, &upload))
				require.NotNil(t, upload.MS)
				require.GreaterOrEqual(t, *upload.MS, int64(0))
				if tc.atEOF {
					require.Empty(t, entry.RequestObservation.FailurePhase)
					require.Empty(t, entry.RequestObservation.FailureKind)
				} else {
					require.Equal(t, "read_body", entry.RequestObservation.FailurePhase)
				}
			}
			switch tc.name {
			case "timeout":
				require.Regexp(t, timeout+" 上传超时："+progress+"。若反复发生，请保留原会话和截图，在新会话用文字摘要继续。", rec.Body.String())
				require.Equal(t, timeout, entry.ErrorMessage)
				require.Equal(t, rec.Body.String(), entry.ErrorBody)
			case "client_disconnect_after_eof":
				require.Equal(t, "Client closed the connection before the request was forwarded 请求已收完，还没转发，客户端就断开了连接。", entry.ErrorMessage)
				require.Empty(t, entry.ErrorBody)
			case "client_disconnect", "speech_client_disconnect":
				require.Equal(t, interruption, entry.ErrorMessage)
				require.Regexp(t, "^"+progress+"，随后连接断开。$", entry.ErrorBody)
			case "other_route_timeout":
				require.JSONEq(t, `{"error":{"type":"invalid_request_error","message":"Timed out reading request body"}}`, rec.Body.String())
				require.Equal(t, timeout, entry.ErrorMessage)
				require.Equal(t, rec.Body.String(), entry.ErrorBody)
			}
		})
	}
}

type failingUploadBody struct {
	partial *strings.Reader
	err     error
	cancel  context.CancelFunc
}

func (b *failingUploadBody) Read(p []byte) (int, error) {
	n, err := b.partial.Read(p)
	if err == io.EOF || (b.err == io.EOF && b.partial.Len() == 0) {
		if b.cancel != nil {
			b.cancel()
		}
		return n, b.err
	}
	return n, err
}

func (*failingUploadBody) Close() error { return nil }

type timeoutUploadBody struct{}

func (timeoutUploadBody) Read([]byte) (int, error) { return 0, context.DeadlineExceeded }
func (timeoutUploadBody) Close() error             { return nil }

type uploadAdviceStatusOverride struct{ gin.ResponseWriter }

func (w uploadAdviceStatusOverride) WriteHeader(status int) {
	if status == http.StatusRequestTimeout {
		status = http.StatusRequestEntityTooLarge
	}
	w.ResponseWriter.WriteHeader(status)
}
