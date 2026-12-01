//go:build unit

package handler

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func retryCancellationAccounts() []service.Account {
	accounts := solToolsTestAccounts(true, true)
	for i := range accounts {
		accounts[i].Credentials["pool_mode"] = true
		accounts[i].Credentials["pool_mode_retry_count"] = 1
		accounts[i].Credentials["pool_mode_retry_status_codes"] = []any{float64(http.StatusForbidden)}
	}
	return accounts
}

func retryCancellationResponse() *http.Response {
	return &http.Response{
		StatusCode: http.StatusForbidden,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"fixture upstream error"}}`)),
	}
}

func setRetryCancellationAuth(c *gin.Context) {
	groupID := int64(3132)
	c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{
		ID: 99, GroupID: &groupID, User: &service.User{ID: 100},
		Group: &service.Group{ID: groupID, Platform: service.PlatformOpenAI, AllowMessagesDispatch: true},
	})
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 100, Concurrency: 0})
}

func TestOpenAISameAccountRetryCancellationDoesNotRecover(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name, path, body, retryMessage string
		handler                        func(*OpenAIGatewayHandler, *gin.Context)
	}{
		{"alpha_search", "/alpha/search", `{"id":"fixture-search","model":"public-alias","commands":{"search_query":[{"q":"fixture"}]}}`, "openai_alpha_search.same_account_retry", (*OpenAIGatewayHandler).AlphaSearch},
		{"chat_completions", "/v1/chat/completions", `{"model":"public-alias","messages":[{"role":"user","content":"hello"}],"stream":false}`, "openai_chat_completions.pool_mode_same_account_retry", (*OpenAIGatewayHandler).ChatCompletions},
		{"responses", "/v1/responses", `{"model":"public-alias","input":"hello","stream":false}`, "openai.pool_mode_same_account_retry", (*OpenAIGatewayHandler).Responses},
		{"messages", "/v1/messages", `{"model":"public-alias","messages":[{"role":"user","content":"hello"}],"max_tokens":16,"stream":false}`, "openai_messages.pool_mode_same_account_retry", (*OpenAIGatewayHandler).Messages},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupOpsErrorLogTestQueue(t, 2)
			ops := service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			upstream := newAstraProCapturedUpstream(retryCancellationResponse())
			h, _ := newSolToolsFailoverHandler(t, retryCancellationAccounts(), upstream)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			hits := 0
			// Cancel synchronously after the last pre-wait cancellation check.
			// Canceling in the transport instead would exercise an already fixed branch.
			log := zap.New(zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), zapcore.AddSync(io.Discard), zap.WarnLevel),
				zap.Hooks(func(entry zapcore.Entry) error {
					if entry.Message == tc.retryMessage {
						hits++
						cancel()
					}
					return nil
				}))
			router := gin.New()
			router.Use(OpsErrorLoggerMiddleware(ops))
			router.POST(tc.path, func(c *gin.Context) {
				setRetryCancellationAuth(c)
				if tc.name == "alpha_search" {
					// The separate HTTP-attempt history gap is deliberately not
					// repaired here; simulate existing upstream context to cover
					// the same false-recovery condition as the other endpoints.
					c.Set(service.OpsUpstreamErrorsKey, []*service.OpsUpstreamErrorEvent{{
						AccountID: 1, UpstreamStatusCode: http.StatusForbidden,
						Kind: "failover", Message: "fixture upstream error",
					}})
				}
				tc.handler(h, c)
			})
			req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body)).WithContext(logger.IntoContext(ctx, log))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			require.Equal(t, 1, hits, "must reach the actual same-account retry wait")
			_, accountIDs, _ := upstream.snapshot()
			require.Equal(t, []int64{1}, accountIDs, "no replay or switch after cancellation")
			require.Empty(t, rec.Body.String(), "client left before a response was committed")
			require.Equal(t, statusClientClosedRequest, rec.Code, "uncommitted cancellation must not appear successful")
			require.Equal(t, int64(1), OpsErrorLogQueueLength())
			job := <-opsErrorLogQueue
			require.Equal(t, statusClientClosedRequest, job.entry.StatusCode, "never record a recovered 2xx row")
			require.Equal(t, "upstream", job.entry.ErrorPhase)
			require.NotNil(t, job.entry.UpstreamStatusCode)
			require.Equal(t, http.StatusForbidden, *job.entry.UpstreamStatusCode)
		})
	}
}

func TestOpenAISameAccountRetryWithoutCancelStillRecovers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupOpsErrorLogTestQueue(t, 2)
	ops := service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	upstream := newAstraProCapturedUpstream(retryCancellationResponse(), &http.Response{
		StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(solToolsTestResponse)),
	})
	h, _ := newSolToolsFailoverHandler(t, retryCancellationAccounts(), upstream)
	router := gin.New()
	router.Use(OpsErrorLoggerMiddleware(ops))
	router.POST("/v1/responses", func(c *gin.Context) {
		setRetryCancellationAuth(c)
		h.Responses(c)
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(solToolsTestRequest(false)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	_, accountIDs, _ := upstream.snapshot()
	require.Equal(t, []int64{1, 1}, accountIDs)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "function_call")
	require.Equal(t, int64(1), OpsErrorLogQueueLength())
	require.Equal(t, http.StatusOK, (<-opsErrorLogQueue).entry.StatusCode)
}
