//go:build unit && !red_old

package service

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// TestResponsesPreOutputFailedAfterKeepaliveEmitsSSEForPassthroughRule verifies
// that once keepalive bytes have committed HTTP 200 text/event-stream, a
// pre-output response.failed matching an error passthrough rule emits a valid
// SSE response.failed frame instead of appending bare JSON onto the stream.
func TestResponsesPreOutputFailedAfterKeepaliveEmitsSSEForPassthroughRule(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// Non-failover response.failed payload (deterministic client error code).
	failedPayload := `{"type":"response.failed","sequence_number":1,"response":{"id":"resp_ka","status":"failed","error":{"type":"invalid_request_error","code":"invalid_prompt","message":"` + streamFailedInternalHint + `: rejected"}}}`
	stream := "event: response.created\n" +
		`data: {"type":"response.created","sequence_number":0,"response":{"id":"resp_ka","status":"in_progress"}}` + "\n\n" +
		"event: response.failed\n" +
		"data: " + failedPayload + "\n\n"

	for _, passthrough := range []bool{false, true} {
		name := "native"
		if passthrough {
			name = "passthrough"
		}
		t.Run(name, func(t *testing.T) {
			account := &Account{ID: 201, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
			rec, _, err := runStreamScenario(t, stream, account, passthrough, func(c *gin.Context) {
				bindCustomMessagePassthroughRule(c, PlatformOpenAI, streamFailedInternalHint, streamFailedCustomMessage, false)
				// Simulate a queue-wait or stream keepalive that already committed HTTP 200 SSE headers.
				c.Header("Content-Type", "text/event-stream")
				n, writeErr := c.Writer.Write([]byte(":\n\n"))
				require.NoError(t, writeErr)
				RecordOpenAIStreamKeepaliveBytes(c, n)
			})
			require.Error(t, err)
			require.Equal(t, http.StatusOK, rec.Code)
			require.Contains(t, rec.Header().Get("Content-Type"), "text/event-stream")

			body := rec.Body.String()
			require.True(t, strings.HasPrefix(body, ":\n\n"), "body: %q", body)
			for _, line := range strings.Split(body, "\n") {
				trimmed := strings.TrimSpace(line)
				require.False(t, strings.HasPrefix(trimmed, "{"), "bare JSON line appended to committed SSE stream: %q", body)
			}
			require.Equal(t, 1, countSSEEventFrames(body, "response.failed"), "body: %q", body)
			terminal := findSSEDataPayload(t, body, "response.failed")
			require.Equal(t, streamFailedCustomMessage, terminal.Get("response.error.message").String())
			require.NotContains(t, body, streamFailedInternalHint)
		})
	}
}

// TestPassthroughEOFResponseFailedSynthesisStopsKeepaliveBeforeWrite checks
// that EOF synthesis in handleStreamingResponsePassthrough stops the active
// keepalive goroutine before writing to the underlying ResponseWriter (verified
// cleanly under -race).
func TestPassthroughEOFResponseFailedSynthesisStopsKeepaliveBeforeWrite(t *testing.T) {
	gin.SetMode(gin.TestMode)

	pr, pw := io.Pipe()
	go func() {
		defer func() { _ = pw.Close() }()
		_, _ = io.WriteString(pw, "event: response.created\ndata: {\"type\":\"response.created\",\"sequence_number\":0,\"response\":{\"id\":\"resp_race\",\"status\":\"in_progress\"}}\n\n")
		time.Sleep(1150 * time.Millisecond)
		// Send bare error followed by immediate EOF so ensureResponseFailedTerminal synthesizes response.failed.
		_, _ = io.WriteString(pw, "event: error\ndata: {\"type\":\"error\",\"code\":\"invalid_prompt\",\"message\":\"blocked\"}\n\n")
	}()

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       pr,
	}
	svc := &OpenAIGatewayService{cfg: &config.Config{Gateway: config.GatewayConfig{
		MaxLineSize:             defaultMaxLineSize,
		StreamKeepaliveInterval: 1,
	}}}
	account := &Account{ID: 202, Platform: PlatformOpenAI, Type: AccountTypeOAuth}

	_, err := svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, account, time.Now(), "gpt-5.6", "gpt-5.6")
	require.Error(t, err)
	body := rec.Body.String()
	require.Contains(t, body, ":")
	require.Equal(t, 1, countSSEEventFrames(body, "response.failed"), "body: %q", body)
}

func TestResponsesGatewayQueueHeartbeatPreservesCommittedFailure(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		t.Run(map[bool]string{false: "native", true: "passthrough"}[passthrough], func(t *testing.T) {
			c, rec := newKeepaliveForwardContext()
			rule := newNonFailoverPassthroughRule(http.StatusBadRequest, "input exceeds the context window", http.StatusBadRequest, "")
			rule.Platforms = []string{PlatformOpenAI}
			rule.PassthroughBody = true
			rule.CustomMessage = nil
			rules := &ErrorPassthroughService{}
			rules.setLocalCache([]*model.ErrorPassthroughRule{rule})
			BindErrorPassthroughService(c, rules)
			c.Header("Content-Type", "text/event-stream")
			n, err := c.Writer.WriteString(queueHeartbeatFrame)
			require.NoError(t, err)
			RecordGatewayQueueHeartbeat(c, n)
			require.False(t, openAIHTTPStreamRecoveryOutputStarted(c, &Account{Platform: PlatformOpenAI}, false))
			require.True(t, openAIStreamClientOutputStarted(c, false))
			stream := recoveryCreatedFrame + "event: response.failed\ndata: {\"type\":\"response.failed\",\"response\":{\"error\":{\"type\":\"invalid_request_error\",\"code\":\"invalid_request_error\",\"message\":\"Your input exceeds the context window of this model.\"}}}\n\n"
			_, err = runRecoveryHTTPStream(newKeepaliveForwardService(0), c, &Account{ID: 1, Platform: PlatformOpenAI}, io.NopCloser(strings.NewReader(stream)), passthrough)
			require.Error(t, err)
			var failover *UpstreamFailoverError
			require.False(t, errors.As(err, &failover))
			val, ok := c.Get(OpsUpstreamErrorsKey)
			require.True(t, ok)
			events, ok := val.([]*OpsUpstreamErrorEvent)
			require.True(t, ok)
			require.NotEmpty(t, events)

			require.Equal(t, http.StatusOK, rec.Code)
			require.Contains(t, rec.Header().Get("Content-Type"), "text/event-stream")
			require.Contains(t, rec.Body.String(), "response.failed")
			require.Equal(t, 1, strings.Count(rec.Body.String(), `"type":"response.failed"`))
			require.Equal(t, 1, strings.Count(rec.Body.String(), "event: response.failed\n"))
			require.Contains(t, rec.Body.String(), `"code":"context_length_exceeded"`)
			require.Equal(t, "stream_failed", events[len(events)-1].Kind)
			for _, line := range strings.Split(rec.Body.String(), "\n") {
				require.False(t, strings.HasPrefix(line, "{"), "bare JSON in SSE: %q", line)
				if data, ok := extractOpenAISSEDataLine(line); ok {
					require.True(t, gjson.Valid(data), "invalid SSE data: %q", data)
				}
			}
		})
	}
}
