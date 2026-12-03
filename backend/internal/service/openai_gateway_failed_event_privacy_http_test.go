//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	httpPrivacyError      = `{"type":"invalid_request_error","code":"misalignment_policy_violation","message":"This request was blocked by our safety systems.","misalignment":{"detailed_explanation":"synthetic private project summary"},"param":"input"}`
	httpPrivacyCleanError = `{"type":"invalid_request_error","code":"misalignment_policy_violation","message":"This request was blocked by our safety systems.","param":"input"}`
	httpPrivacyUsage      = `{"input_tokens":13,"output_tokens":5,"total_tokens":18}`
)

// Exercise the existing HTTP streaming handlers, including the same usage and
// first-output accounting that consumes the legacy (not privacy-stripped) data.
func TestOpenAIHTTPStreamingFailedResponseStripsSafetyReviewDetails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, lane := range []string{"native", "passthrough"} {
		t.Run(lane, func(t *testing.T) {
			tests := []struct {
				name, eventType, payload, want string
				synthesized                    bool
			}{
				{
					name:      "response_failed",
					eventType: "response.failed",
					payload:   `{"type":"response.failed","sequence_number":3,"response":{"id":"resp_privacy","object":"response","created_at":1700000000,"status":"failed","error":` + httpPrivacyError + `,"instructions":"legacy private instructions","usage":{"input_tokens":99,"output_tokens":9}},"usage":` + httpPrivacyUsage + `}`,
					want:      `{"type":"response.failed","sequence_number":3,"response":{"id":"resp_privacy","object":"response","created_at":1700000000,"status":"failed","error":` + httpPrivacyCleanError + `},"usage":` + httpPrivacyUsage + `}`,
				},
				{
					name:      "response_failed_without_type",
					eventType: "response.failed",
					payload:   `{"sequence_number":3,"response":{"id":"resp_privacy","object":"response","created_at":1700000000,"status":"failed","error":` + httpPrivacyError + `},"usage":` + httpPrivacyUsage + `}`,
					want:      `{"sequence_number":3,"response":{"id":"resp_privacy","object":"response","created_at":1700000000,"status":"failed","error":` + httpPrivacyCleanError + `},"usage":` + httpPrivacyUsage + `}`,
				},
				{
					name:      "clean_unchanged",
					eventType: "response.failed",
					payload:   `{"type":"response.failed", "response":{"id":"resp_privacy","created_at":1700000000,"status":"failed","error":` + httpPrivacyCleanError + `},"usage":` + httpPrivacyUsage + `}`,
					want:      `{"type":"response.failed", "response":{"id":"resp_privacy","created_at":1700000000,"status":"failed","error":` + httpPrivacyCleanError + `},"usage":` + httpPrivacyUsage + `}`,
				},
				{
					name:        "error",
					eventType:   "error",
					payload:     `{"type":"error","sequence_number":3,"error":` + httpPrivacyError + `,"usage":` + httpPrivacyUsage + `}`,
					want:        `{"type":"error","sequence_number":3,"error":` + httpPrivacyCleanError + `,"usage":` + httpPrivacyUsage + `}`,
					synthesized: lane == "passthrough",
				},
				{
					name:        "error_without_type",
					eventType:   "error",
					payload:     `{"sequence_number":3,"error":` + httpPrivacyError + `,"usage":` + httpPrivacyUsage + `}`,
					want:        `{"sequence_number":3,"error":` + httpPrivacyCleanError + `,"usage":` + httpPrivacyUsage + `}`,
					synthesized: lane == "passthrough",
				},
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					const delta = `{"type":"response.output_text.delta","response_id":"resp_privacy","delta":"hello"}`
					stream := "data: " + delta + "\n\nevent: " + tt.eventType + "\ndata: " + tt.payload + "\n\n"
					resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(stream))}
					rec := httptest.NewRecorder()
					c, _ := gin.CreateTestContext(rec)
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
					svc := &OpenAIGatewayService{cfg: &config.Config{}, toolCorrector: NewCodexToolCorrector()}
					account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
					var usage *OpenAIUsage
					var firstTokenMs *int
					var err error
					if lane == "native" {
						var result *openaiStreamingResult
						result, err = svc.handleStreamingResponse(context.Background(), resp, c, account, time.Now(), "gpt-5", "gpt-5")
						require.NotNil(t, result)
						usage, firstTokenMs = result.usage, result.firstTokenMs
					} else {
						var result *openaiStreamingResultPassthrough
						result, err = svc.handleStreamingResponsePassthrough(context.Background(), resp, c, account, time.Now(), "gpt-5", "gpt-5")
						require.NotNil(t, result)
						usage, firstTokenMs = result.usage, result.firstTokenMs
					}
					require.Error(t, err)
					require.Contains(t, err.Error(), "This request was blocked by our safety systems.")
					require.NotNil(t, firstTokenMs)
					require.NotNil(t, usage)
					require.Equal(t, 13, usage.InputTokens)
					require.Equal(t, 5, usage.OutputTokens)
					require.Equal(t, http.StatusOK, rec.Code)
					require.Contains(t, rec.Body.String(), "data: "+delta+"\n")
					require.NotContains(t, rec.Body.String(), "synthetic private project summary")
					require.NotContains(t, rec.Body.String(), `"misalignment":`)
					require.NotContains(t, rec.Body.String(), "legacy private instructions")
					if tt.synthesized {
						// OpenAI passthrough suppresses bare errors and emits its existing
						// terminal summary at EOF. This is a compatibility case, not RED.
						require.NotContains(t, rec.Body.String(), "event: error\n")
						require.Contains(t, rec.Body.String(), "event: response.failed\n")
						var final string
						for _, line := range strings.Split(rec.Body.String(), "\n") {
							if data, ok := extractOpenAISSEDataLine(line); ok && gjson.Get(data, "type").String() == "response.failed" {
								final = data
							}
						}
						require.Equal(t, "failed", gjson.Get(final, "response.status").String())
						require.Equal(t, "misalignment_policy_violation", gjson.Get(final, "response.error.code").String())
						require.Equal(t, "This request was blocked by our safety systems.", gjson.Get(final, "response.error.message").String())
						return
					}
					require.Contains(t, rec.Body.String(), "event: "+tt.eventType+"\n")
					wantLine := "data: " + tt.want + "\n"
					require.Contains(t, rec.Body.String(), wantLine)
				})
			}
		})
	}
}

// Direct JSON responses, not the existing SSE-to-JSON terminal error path.
func TestOpenAINativeAndPassthroughNonStreamingFailedResponseStripsSafetyReviewDetails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, lane := range []string{"native", "passthrough"} {
		t.Run(lane, func(t *testing.T) {
			for _, tt := range []struct {
				name, body, want string
			}{
				{
					name: "failed",
					body: `{"id":"resp_privacy","object":"response","created_at":1700000000,"status":"failed","error":` + httpPrivacyError + `,"usage":` + httpPrivacyUsage + `}`,
					want: `{"id":"resp_privacy","object":"response","created_at":1700000000,"status":"failed","error":` + httpPrivacyCleanError + `,"usage":` + httpPrivacyUsage + `}`,
				},
				{
					name: "clean_failed",
					body: `{"id":"resp_privacy","object":"response","created_at":1700000000,"status":"failed","error":` + httpPrivacyCleanError + `,"usage":` + httpPrivacyUsage + `}`,
					want: `{"id":"resp_privacy","object":"response","created_at":1700000000,"status":"failed","error":` + httpPrivacyCleanError + `,"usage":` + httpPrivacyUsage + `}`,
				},
				{
					name: "completed",
					body: `{"id":"resp_privacy","object":"response","created_at":1700000000,"status":"completed","output":[],"usage":` + httpPrivacyUsage + `}`,
					want: `{"id":"resp_privacy","object":"response","created_at":1700000000,"status":"completed","output":[],"usage":` + httpPrivacyUsage + `}`,
				},
			} {
				t.Run(tt.name, func(t *testing.T) {
					resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(tt.body))}
					rec := httptest.NewRecorder()
					c, _ := gin.CreateTestContext(rec)
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
					svc := &OpenAIGatewayService{cfg: &config.Config{}, toolCorrector: NewCodexToolCorrector()}
					account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
					var usage *OpenAIUsage
					var responseID string
					if lane == "native" {
						result, err := svc.handleNonStreamingResponse(context.Background(), resp, c, account, "gpt-5", "gpt-5")
						require.NoError(t, err)
						require.NotNil(t, result)
						usage, responseID = result.usage, result.responseID
					} else {
						result, err := svc.handleNonStreamingResponsePassthrough(context.Background(), resp, c, account, "gpt-5", "gpt-5")
						require.NoError(t, err)
						require.NotNil(t, result)
						usage, responseID = result.usage, result.responseID
					}
					require.NotNil(t, usage)
					require.Equal(t, 13, usage.InputTokens)
					require.Equal(t, 5, usage.OutputTokens)
					require.Equal(t, "resp_privacy", responseID)
					require.Equal(t, http.StatusOK, rec.Code)
					require.Equal(t, tt.want, rec.Body.String())
				})
			}
		})
	}
}

// Ordinary HTTP 4xx responses use their existing structured error paths, not
// the successful HTTP transport's Responses failed-object sanitizer.
func TestOpenAIOrdinaryHTTPErrorEnvelopeUnchangedByFailurePrivacy(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, lane := range []string{"native", "passthrough"} {
		t.Run(lane, func(t *testing.T) {
			const payload = `{"error":{"type":"invalid_request_error","code":"invalid_parameter","message":"Invalid parameter","param":"max_output_tokens"}}`
			resp := &http.Response{StatusCode: http.StatusBadRequest, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(payload))}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			svc := &OpenAIGatewayService{cfg: &config.Config{}, toolCorrector: NewCodexToolCorrector()}
			account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
			req := []byte(`{"model":"gpt-5","input":"hello"}`)
			if lane == "native" {
				_, err := svc.handleErrorResponse(context.Background(), resp, c, account, req)
				require.Error(t, err)
				require.JSONEq(t, payload, rec.Body.String())
			} else {
				err := svc.handleErrorResponsePassthrough(context.Background(), resp, c, account, req, []byte(payload))
				require.Error(t, err)
				require.JSONEq(t, `{"error":{"type":"upstream_error","message":"Upstream request failed"}}`, rec.Body.String())
			}
			require.Equal(t, http.StatusBadRequest, rec.Code)
		})
	}
}
