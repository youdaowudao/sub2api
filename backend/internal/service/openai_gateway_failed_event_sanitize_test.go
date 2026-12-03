//go:build unit && !red_old

package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestSanitizeOpenAIResponseFailedEventStripsSafetyReviewDetails(t *testing.T) {
	payload := []byte(`{"type":"response.failed","sequence_number":3,"response":{"id":"resp_1","status":"failed","error":{"type":"invalid_request_error","code":"misalignment_policy_violation","message":"This request was blocked by our safety systems.","misalignment":{"detailed_explanation":"another user's private project summary","steer":{"message":"another user's private instruction"}}}}}`)

	out, changed := stripOpenAISafetyReviewDetailsForClientEvent(payload, "response.failed")
	require.True(t, changed)
	require.False(t, gjson.GetBytes(out, "response.error.misalignment").Exists())
	require.Equal(t, "misalignment_policy_violation", gjson.GetBytes(out, "response.error.code").String())
	require.Equal(t, "This request was blocked by our safety systems.", gjson.GetBytes(out, "response.error.message").String())
	require.NotContains(t, string(out), "another user's private")
}

func TestSanitizeOpenAIErrorEventStripsSafetyReviewDetails(t *testing.T) {
	payload := []byte(`{"type":"error","sequence_number":3,"error":{"type":"invalid_request_error","code":"misalignment_policy_violation","message":"This request was blocked by our safety systems.","misalignment":{"detailed_explanation":"another user's private project summary"}}}`)

	out, changed := stripOpenAISafetyReviewDetailsForClientEvent(payload, "error")
	require.True(t, changed)
	require.False(t, gjson.GetBytes(out, "error.misalignment").Exists())
	require.Equal(t, "misalignment_policy_violation", gjson.GetBytes(out, "error.code").String())
	require.Equal(t, "This request was blocked by our safety systems.", gjson.GetBytes(out, "error.message").String())
	require.NotContains(t, string(out), "another user's private")
}

func TestSanitizeOpenAIFailedEventWithoutReviewDetailsIsUnchanged(t *testing.T) {
	payload := []byte(`{"type":"response.failed","response":{"status":"failed","error":{"type":"server_error","code":"upstream_error","message":"Upstream response failed"}}}`)

	out, changed := stripOpenAISafetyReviewDetailsForClientEvent(payload, "response.failed")
	require.False(t, changed)
	require.Equal(t, payload, out)
}

const misalignmentFailedFrame = `{"type":"response.failed","sequence_number":3,"response":{"id":"resp_1","status":"failed","error":{"type":"invalid_request_error","code":"misalignment_policy_violation","message":"blocked","misalignment":{"detailed_explanation":"another user's private project summary"}}}}`
const misalignmentErrorFrame = `{"type":"error","error":{"type":"invalid_request_error","code":"misalignment_policy_violation","message":"blocked","misalignment":{"detailed_explanation":"another user's private project summary"}}}`

func TestStripOpenAISafetyReviewDetailsForClient(t *testing.T) {
	for _, tt := range []struct{ name, in, codePath string }{
		{"response_failed", misalignmentFailedFrame, "response.error.code"},
		{"error", misalignmentErrorFrame, "error.code"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			payload := []byte(tt.in)
			out, changed := stripOpenAISafetyReviewDetailsForClient(payload)
			require.Equal(t, tt.in, string(payload))
			require.True(t, changed)
			require.NotContains(t, string(out), "misalignment\":")
			require.NotContains(t, string(out), "private project summary")
			require.Equal(t, "misalignment_policy_violation", gjson.GetBytes(out, tt.codePath).String())
			require.Equal(t, "blocked", gjson.GetBytes(out, strings.Replace(tt.codePath, "code", "message", 1)).String())
		})
	}

	// Frames without the field, or of other event types, stay byte-identical.
	for _, in := range []string{
		`{"type":"response.failed","response":{"status":"failed","error":{"code":"x","message":"m"}}}`,
		`{"type":"response.output_text.delta","delta":"misalignment","error":{"misalignment":{"a":1}}}`,
		`not json misalignment`,
	} {
		out, changed := stripOpenAISafetyReviewDetailsForClient([]byte(in))
		require.False(t, changed)
		require.Equal(t, in, string(out))
	}
}

func TestStripOpenAISafetyReviewDetailsFromFailedResponseForClient(t *testing.T) {
	failed := `{"id":"resp_1","status":"failed","error":{"code":"c","message":"m","misalignment":{"x":1}}}`
	payload := []byte(failed)
	out := stripOpenAISafetyReviewDetailsFromFailedResponseForClient(payload)
	require.Equal(t, failed, string(payload))
	require.False(t, gjson.GetBytes(out, "error.misalignment").Exists())
	require.Equal(t, "c", gjson.GetBytes(out, "error.code").String())
	require.Equal(t, "m", gjson.GetBytes(out, "error.message").String())

	for _, in := range []string{
		`{"id":"resp_1","status":"failed","error":{"code":"c","message":"m"}}`,
		`{"id":"resp_1","status":"completed","output":[{"text":"misalignment"}],"error":{"misalignment":1}}`,
		`{"error":{"code":"invalid_parameter","message":"Invalid parameter"}}`,
	} {
		require.Equal(t, in, string(stripOpenAISafetyReviewDetailsFromFailedResponseForClient([]byte(in))))
	}
}

func TestStripOpenAISafetyReviewDetailsPreservesOtherFields(t *testing.T) {
	input := `{"type":"error","error":{"code":"c","message":"m","misalignment":{"detail":"synthetic private"},"param":"input"},"response":{"id":"resp_1","error":{"code":"c","message":"m","misalignment":{"detail":"synthetic private"}}},"usage":{"input_tokens":5},"extra":{"x":1}}`
	want := `{"type":"error","error":{"code":"c","message":"m","param":"input"},"response":{"id":"resp_1","error":{"code":"c","message":"m"}},"usage":{"input_tokens":5},"extra":{"x":1}}`
	payload := []byte(input)
	out, changed := stripOpenAISafetyReviewDetailsForClient(payload)
	require.True(t, changed)
	require.Equal(t, input, string(payload))
	require.JSONEq(t, want, string(out))
}

// SSE data lines may omit "type"; the event: line names the event and the
// HTTP SSE path passes that resolved type in.
func TestSanitizeOpenAIFailedEventWithoutTypeFieldStripsSafetyReviewDetails(t *testing.T) {
	failed := []byte(`{"response":{"status":"failed","error":{"code":"misalignment_policy_violation","message":"blocked","misalignment":{"detailed_explanation":"another user's private project summary"}}}}`)
	out, changed := stripOpenAISafetyReviewDetailsForClientEvent(failed, "response.failed")
	require.True(t, changed)
	require.False(t, gjson.GetBytes(out, "response.error.misalignment").Exists())
	require.Equal(t, "blocked", gjson.GetBytes(out, "response.error.message").String())

	errEvent := []byte(`{"error":{"code":"misalignment_policy_violation","message":"blocked","misalignment":{"detailed_explanation":"another user's private project summary"}}}`)
	out, changed = stripOpenAISafetyReviewDetailsForClientEvent(errEvent, "error")
	require.True(t, changed)
	require.False(t, gjson.GetBytes(out, "error.misalignment").Exists())
	require.NotContains(t, string(out), "another user's private")
}

// An explicit recognized failure with private details cannot be returned
// unchanged if the JSON edit is unreliable. Keep only the safe failure shape.
func TestOpenAISafetyReviewFailureSummary(t *testing.T) {
	for _, tt := range []struct {
		name, eventType, input, want string
	}{
		{
			name:      "error",
			eventType: "error",
			input:     `{"type":"error","sequence_number":8,"error":{"type":"invalid_request_error","code":"policy_violation","message":"blocked","status":403,"status_code":"403","param":"input","misalignment":{"detail":"synthetic private details"},"other":{"secret":"synthetic unknown"}}, "extra":{"unknown":1}}`,
			want:      `{"type":"error","sequence_number":8,"error":{"type":"invalid_request_error","code":"policy_violation","message":"blocked","status":403,"status_code":"403","param":"input"}}`,
		},
		{
			name:      "error_with_root_fields",
			eventType: "error",
			input:     `{"type":"error","sequence_number":8,"response_id":"resp_8","code":"policy_violation","message":"blocked","status":"failed","status_code":403,"param":null,"error":{"code":"policy_violation","message":"blocked","misalignment":{"detail":"synthetic private details"}},"extra":{"unknown":1}}`,
			want:      `{"type":"error","sequence_number":8,"response_id":"resp_8","code":"policy_violation","message":"blocked","status":"failed","status_code":403,"param":null,"error":{"code":"policy_violation","message":"blocked"}}`,
		},
		{
			name:      "response_failed",
			eventType: "response.failed",
			input:     `{"sequence_number":9,"response":{"id":"resp_9","object":"response","created_at":1700000000,"model":"gpt-5","status":"failed","error":{"type":"invalid_request_error","code":"policy_violation","message":"blocked","param":null,"misalignment":{"detail":"synthetic private details"}},"usage":{"input_tokens":13},"extra":{}}}`,
			want:      `{"type":"response.failed","sequence_number":9,"response":{"id":"resp_9","object":"response","created_at":1700000000,"model":"gpt-5","status":"failed","error":{"type":"invalid_request_error","code":"policy_violation","message":"blocked","param":null}}}`,
		},
		{
			name:  "bare_response",
			input: `{"id":"resp_9","object":"response","created_at":1700000000,"model":"gpt-5","status":"failed","error":{"code":"policy_violation","message":{"detail":"synthetic unknown"},"param":{"private":"synthetic unknown"},"type":"invalid_request_error","misalignment":{"detail":"synthetic private details"}},"usage":{"input_tokens":13}}`,
			want:  `{"id":"resp_9","object":"response","created_at":1700000000,"model":"gpt-5","status":"failed","error":{"code":"policy_violation","type":"invalid_request_error","message":"Upstream response failed"}}`,
		},
		{
			name:      "response_failed_root_error",
			eventType: "response.failed",
			input:     `{"type":"response.failed","sequence_number":9,"error":{"code":"policy_violation","message":"blocked","misalignment":{"detail":"synthetic private details"}},"response":{"id":"resp_9","status":"failed"}}`,
			want:      `{"type":"response.failed","sequence_number":9,"error":{"code":"policy_violation","message":"blocked"},"response":{"id":"resp_9","status":"failed"}}`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			payload := []byte(tt.input)
			require.JSONEq(t, tt.want, string(buildOpenAISafetyReviewFailureSummary(payload, tt.eventType)))
			require.Equal(t, tt.input, string(payload))
			// The failure object and its private field are already identifiable,
			// but trailing invalid JSON makes a reliable edit impossible.
			malformed := []byte(tt.input + " [")
			require.False(t, gjson.ValidBytes(malformed))
			require.True(t, gjson.GetBytes(malformed, "error.misalignment").Exists() || gjson.GetBytes(malformed, "response.error.misalignment").Exists())
			var got []byte
			if tt.eventType == "" {
				got = stripOpenAISafetyReviewDetailsFromFailedResponseForClient(malformed)
			} else {
				var changed bool
				got, changed = stripOpenAISafetyReviewDetailsForClientEvent(malformed, tt.eventType)
				require.True(t, changed)
			}
			require.JSONEq(t, tt.want, string(got))
			require.Equal(t, tt.input+" [", string(malformed))
		})
	}
}
