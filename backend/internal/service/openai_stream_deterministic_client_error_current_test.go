//go:build !red_old

package service

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestIsOpenAIStreamDeterministicClientError_GuardsProviderAndTransientErrors(t *testing.T) {
	cases := []struct {
		name    string
		payload string
		msg     string
		want    bool
	}{
		{
			name:    "capacity_shed_with_invalid_request_type_stays_non_client",
			payload: `{"type":"response.failed","error":{"type":"invalid_request_error","message":"Selected model is at capacity. Please try a different model."}}`,
			msg:     "Selected model is at capacity. Please try a different model.",
			want:    false,
		},
		{
			name:    "server_is_overloaded_with_status_400_stays_non_client",
			payload: `{"type":"error","status":400,"error":{"code":"server_is_overloaded","message":"Our servers are currently overloaded"}}`,
			msg:     "Our servers are currently overloaded",
			want:    false,
		},
		{
			name:    "rate_limit_with_invalid_request_type_stays_non_client",
			payload: `{"type":"response.failed","error":{"type":"invalid_request_error","code":"rate_limit_exceeded","message":"Rate limit reached"}}`,
			msg:     "Rate limit reached",
			want:    false,
		},
		{
			name:    "credential_auth_failure_stays_non_client",
			payload: `{"type":"error","status":401,"error":{"code":"invalid_api_key","message":"Incorrect API key"}}`,
			msg:     "Incorrect API key",
			want:    false,
		},
		{
			name:    "deactivated_workspace_stays_non_client",
			payload: `{"type":"error","error":{"type":"invalid_request_error","code":"deactivated_workspace","message":"Workspace deactivated"}}`,
			msg:     "Workspace deactivated",
			want:    false,
		},
		{
			name:    "unclassified_bare_error_stays_non_client",
			payload: `{"type":"error","error":{"message":"upstream rejected request"}}`,
			msg:     "upstream rejected request",
			want:    false,
		},
		{
			name:    "insufficient_quota_with_invalid_request_type_stays_non_client",
			payload: `{"type":"error","error":{"type":"invalid_request_error","code":"insufficient_quota","message":"You exceeded your current quota"}}`,
			msg:     "You exceeded your current quota",
			want:    false,
		},
		{
			name:    "billing_hard_limit_with_status_400_stays_non_client",
			payload: `{"type":"error","status":400,"error":{"code":"billing_hard_limit_reached","message":"Billing hard limit has been reached"}}`,
			msg:     "Billing hard limit has been reached",
			want:    false,
		},
		{
			name:    "usage_limit_reached_with_invalid_request_type_stays_non_client",
			payload: `{"type":"response.failed","error":{"type":"invalid_request_error","code":"usage_limit_reached","message":"Usage limit reached"}}`,
			msg:     "Usage limit reached",
			want:    false,
		},
		{
			name:    "model_not_found_with_invalid_request_type_stays_non_client",
			payload: `{"type":"error","error":{"type":"invalid_request_error","code":"model_not_found","message":"The model does not exist"}}`,
			msg:     "The model does not exist",
			want:    false,
		},
		{
			name:    "explicit_500_status_with_invalid_request_type_stays_non_client",
			payload: `{"type":"error","status":500,"error":{"type":"invalid_request_error","message":"internal error"}}`,
			msg:     "internal error",
			want:    false,
		},
		{
			name:    "explicit_402_status_with_invalid_request_type_stays_non_client",
			payload: `{"type":"error","status":402,"error":{"type":"invalid_request_error","message":"payment required"}}`,
			msg:     "payment required",
			want:    false,
		},
		{
			name:    "explicit_404_status_with_invalid_request_type_stays_non_client",
			payload: `{"type":"error","status":404,"error":{"type":"invalid_request_error","message":"not found"}}`,
			msg:     "not found",
			want:    false,
		},
		{
			name:    "unauthorized_message_under_invalid_request_type_stays_non_client",
			payload: `{"type":"error","error":{"type":"invalid_request_error","message":"Unauthorized: token expired"}}`,
			msg:     "Unauthorized: token expired",
			want:    false,
		},
		{
			name:    "retryable_temporary_error_with_status_400_stays_non_client",
			payload: `{"type":"error","status":400,"error":{"message":"Temporary upstream error, please try again"}}`,
			msg:     "Temporary upstream error, please try again",
			want:    false,
		},
		{
			name:    "server_error_code_with_status_400_stays_non_client",
			payload: `{"type":"error","status":400,"error":{"code":"server_error","message":"something went wrong"}}`,
			msg:     "something went wrong",
			want:    false,
		},
		{
			name:    "json_object_validation_is_client_error",
			payload: `{"type":"error","error":{"type":"invalid_request_error","message":"Response input messages must contain the word 'json' in some form to use 'text.format' of type 'json_object'."}}`,
			msg:     "Response input messages must contain the word 'json' in some form to use 'text.format' of type 'json_object'.",
			want:    true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, isOpenAIStreamDeterministicClientError([]byte(tc.payload), tc.msg))
		})
	}

	// Retryable bare error with status=400 must keep failing over.
	retryable400 := []byte(`{"type":"error","status":400,"error":{"message":"Temporary upstream error, please try again"}}`)
	require.True(t, openAIStreamErrorEventShouldFailover(retryable400, "Temporary upstream error, please try again"))
}

// 裸 error 帧走的是更保守的那个分类器：只有正向识别为瞬时才换号。
// 这条用例证明两种终止事件确实被分派到了各自的判定，而不是共用一个。
