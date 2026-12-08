package service

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// The real upstream shape is flat, not response.failed or a nested error object.
const nativeHTTP2StreamFailureFrame = "event: error\ndata: " + `{"type":"error","sequence_number":0,"code":"upstream_http2_stream_error","message":"Upstream HTTP/2 stream failed","param":null}` + "\n\n"

func TestOpenAINativeHTTP2StreamErrorAfterOutputAttribution(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, rec := newKeepaliveForwardContext()
	svc := newKeepaliveForwardService(0)
	// Synchronous read (the fixture sets all timeouts/keepalive intervals to
	// zero) commits a complete text event before processing the error frame.
	stream := recoveryCreatedFrame + recoveryTextFrame + nativeHTTP2StreamFailureFrame
	_, err := runRecoveryHTTPStream(svc, c, &Account{
		ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
	}, io.NopCloser(strings.NewReader(stream)), false)
	require.Error(t, err)
	var failover *UpstreamFailoverError
	require.False(t, errors.As(err, &failover), "replaying committed output is not safe")
	require.Equal(t, http.StatusOK, rec.Code)
	out := rec.Body.String()
	require.Contains(t, out, "hello")
	require.Contains(t, out, nativeHTTP2StreamFailureFrame)
	require.Equal(t, 1, strings.Count(out, "upstream_http2_stream_error"))
	require.NotContains(t, out, "response.failed")
	rawEvents, ok := c.Get(OpsUpstreamErrorsKey)
	require.True(t, ok)
	events, ok := rawEvents.([]*OpsUpstreamErrorEvent)
	require.True(t, ok)
	require.Len(t, events, 1)
	require.NotNil(t, events[0])
	require.EqualValues(t, 1, events[0].AccountID)
	require.Equal(t, http.StatusBadGateway, events[0].UpstreamStatusCode)
	require.Equal(t, "stream_failed_after_output", events[0].Kind)
	require.Equal(t, "Upstream HTTP/2 stream failed", events[0].Message)
	require.Equal(t, "upstream_http2_stream_error_after_output", events[0].Reason)
	require.Empty(t, events[0].Detail, "error reason remains queryable regardless of body logging")
}

func TestOpenAINativeHTTP2StreamErrorLegacyBoundaries(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const before = "upstream_http2_stream_error_before_output"
	const after = "upstream_http2_stream_error_after_output"
	const code = "upstream_http2_stream_error"
	frame := func(payload string) string { return "event: error\ndata: " + payload + "\n\n" }

	for _, tc := range []struct {
		name, prefix, failure, accountType string
		passthrough, queueHeartbeat        bool
		failover                           bool
		reason                             string
		status                             int
	}{
		{name: "created", prefix: recoveryCreatedFrame, failure: nativeHTTP2StreamFailureFrame, failover: true, reason: before, status: 502},
		{name: "data_only", failure: strings.TrimPrefix(nativeHTTP2StreamFailureFrame, "event: error\n"), failover: true, reason: before, status: 502},
		{name: "relay_and_heartbeat", prefix: relayReadyFrame + recoveryCreatedFrame + upstreamKeepaliveEvent, queueHeartbeat: true, failure: nativeHTTP2StreamFailureFrame, failover: true, reason: before, status: 502},
		{name: "text", prefix: recoveryTextFrame, failure: nativeHTTP2StreamFailureFrame, reason: after},
		{name: "reasoning", prefix: `data: {"type":"response.reasoning_summary_text.delta","delta":"reasoning"}` + "\n\n", failure: nativeHTTP2StreamFailureFrame, reason: after},
		{name: "tool", prefix: `data: {"type":"response.function_call_arguments.delta","delta":"{}"}` + "\n\n", failure: nativeHTTP2StreamFailureFrame, reason: after},
		{name: "unknown_event", prefix: `data: {"type":"unknown.event"}` + "\n\n", failure: nativeHTTP2StreamFailureFrame, reason: after},
		{name: "relay_extra_member", prefix: `data: {"type":"response.relay_ready","sequence_number":0}` + "\n\n", failure: nativeHTTP2StreamFailureFrame, reason: after},
		{name: "oauth", accountType: AccountTypeOAuth, failure: nativeHTTP2StreamFailureFrame},
		{name: "passthrough", passthrough: true, failure: nativeHTTP2StreamFailureFrame},
		{name: "other_code", failure: strings.ReplaceAll(nativeHTTP2StreamFailureFrame, code, "upstream_stream_read_error")},
		{name: "message_without_code", failure: frame(`{"type":"error","message":"Upstream HTTP/2 stream failed"}`)},
		{name: "encrypted", failure: `data: {"type":"response.failed","response":{"error":{"type":"invalid_request_error","code":"invalid_encrypted_content","message":"invalid encrypted content"}}}` + "\n\n"},
		{name: "missing_type", failure: frame(`{"code":"upstream_http2_stream_error","message":"Upstream HTTP/2 stream failed"}`)},
		{name: "duplicate_type", failure: strings.ReplaceAll(nativeHTTP2StreamFailureFrame, `"type":"error"`, `"type":"error","type":"error"`)},
		{name: "duplicate_code", failure: strings.ReplaceAll(nativeHTTP2StreamFailureFrame, `"code":"upstream_http2_stream_error"`, `"code":"upstream_http2_stream_error","code":"upstream_http2_stream_error"`)},
		{name: "nested_error", failure: strings.ReplaceAll(nativeHTTP2StreamFailureFrame, `"param":null`, `"error":null`)},
		{name: "nested_response_error", failure: strings.ReplaceAll(nativeHTTP2StreamFailureFrame, `"param":null`, `"response":{"error":null}`)},
		{name: "conflicting_event", failure: strings.ReplaceAll(nativeHTTP2StreamFailureFrame, "event: error", "event: response.failed")},
		{name: "invalid_json", failure: strings.ReplaceAll(nativeHTTP2StreamFailureFrame, `"param":null}`, `"param":null,}`)},
		{name: "context_window_veto", failure: strings.ReplaceAll(nativeHTTP2StreamFailureFrame, "Upstream HTTP/2 stream failed", "Your input exceeds the context window of this model.")},
		{name: "business_policy_veto", failure: strings.ReplaceAll(nativeHTTP2StreamFailureFrame, "Upstream HTTP/2 stream failed", "This operation is not allowed")},
		{name: "non_502_semantic_429_uses_old_rule", failure: strings.ReplaceAll(nativeHTTP2StreamFailureFrame, `"param":null`, `"status_code":429`), failover: true, status: 429},
		{name: "old_temporary_error", failure: frame(`{"type":"error","code":"other_code","message":"temporary error"}`), failover: true, status: 502},
		{name: "old_capacity_shed", failure: frame(`{"type":"error","error":{"code":"server_is_overloaded","message":"Our servers are currently overloaded. Please try again later."}}`), failover: true, status: 503},
		{name: "target_code_but_capacity_shed_message", failure: strings.ReplaceAll(nativeHTTP2StreamFailureFrame, "Upstream HTTP/2 stream failed", "Our servers are currently overloaded. Please try again later."), failover: true, status: 503},
		{name: "old_failed_rule", failure: recoveryFailedFrame, failover: true, status: 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, rec := newKeepaliveForwardContext()
			if tc.queueHeartbeat {
				writeRecoveryQueueHeartbeat(t, c)
			}
			accountType := tc.accountType
			if accountType == "" {
				accountType = AccountTypeAPIKey
			}
			account := &Account{ID: 1, Platform: PlatformOpenAI, Type: accountType, Credentials: map[string]any{"pool_mode": true}}
			svc := newKeepaliveForwardService(0)
			_, err := runRecoveryHTTPStream(svc, c, account, io.NopCloser(strings.NewReader(tc.prefix+tc.failure)), tc.passthrough)
			require.Error(t, err)
			var failover *UpstreamFailoverError
			require.Equal(t, tc.failover, errors.As(err, &failover))
			if tc.failover {
				require.Equal(t, tc.status, failover.StatusCode)
				if tc.status == http.StatusServiceUnavailable {
					require.True(t, failover.RequestScopedTransient)
					require.True(t, failover.RetryableOnSameAccount)
				}
				if tc.reason == before {
					require.False(t, failover.SafeToFailoverAfterWrite)
					require.False(t, failover.RetryableOnSameAccount, "default pool retry status excludes 502")
					require.NotNil(t, failover.StreamFailedFrame)
					require.Contains(t, string(failover.StreamFailedFrame.Payload), code)
					if tc.queueHeartbeat {
						require.Equal(t, queueHeartbeatFrame+upstreamKeepaliveEvent, rec.Body.String())
					} else {
						require.Empty(t, rec.Body.String())
					}
				}
			}
			raw, _ := c.Get(OpsUpstreamErrorsKey)
			events, _ := raw.([]*OpsUpstreamErrorEvent)
			if tc.reason != "" {
				require.Len(t, events, 1)
				require.Equal(t, tc.reason, events[0].Reason)
				require.Equal(t, http.StatusBadGateway, events[0].UpstreamStatusCode)
				require.Empty(t, events[0].Detail)
				if tc.reason == after {
					require.Contains(t, rec.Body.String(), tc.prefix)
					require.Equal(t, 1, strings.Count(rec.Body.String(), code))
					require.Equal(t, "stream_failed_after_output", events[0].Kind)
				}
			} else {
				for _, event := range events {
					require.NotContains(t, event.Reason, code, "legacy behavior must not gain target attribution")
				}
			}
		})
	}
}
