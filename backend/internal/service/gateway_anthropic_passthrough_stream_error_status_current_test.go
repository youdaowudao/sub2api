//go:build unit && !red_old

package service

import (
	"github.com/stretchr/testify/require"
	"net/http"
	"testing"
)

func TestAnthropicPassthroughStreamErrorStatus(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		want    int
	}{
		{
			name:    "explicit_error_status_code",
			payload: `{"type":"error","error":{"status_code":503,"type":"api_error","message":"temporarily unavailable"}}`,
			want:    http.StatusServiceUnavailable,
		},
		{
			name:    "overloaded_error",
			payload: `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`,
			want:    529,
		},
		{
			name:    "rate_limit_concurrency_limit",
			payload: `{"type":"error","error":{"type":"rate_limit_error","code":"gateway_concurrency_limit","message":"Concurrency limit exceeded for account, please retry later"}}`,
			want:    http.StatusTooManyRequests,
		},
		{
			name:    "code_only_concurrency_limit",
			payload: `{"type":"error","error":{"code":"gateway_concurrency_limit","message":"busy"}}`,
			want:    http.StatusTooManyRequests,
		},
		{
			name:    "authentication_error",
			payload: `{"type":"error","error":{"type":"authentication_error","message":"invalid api key"}}`,
			want:    http.StatusUnauthorized,
		},
		{
			name:    "permission_error",
			payload: `{"type":"error","error":{"type":"permission_error","message":"forbidden"}}`,
			want:    http.StatusForbidden,
		},
		{
			name:    "billing_error",
			payload: `{"type":"error","error":{"type":"billing_error","message":"insufficient balance"}}`,
			want:    http.StatusPaymentRequired,
		},
		{
			name:    "not_found_error",
			payload: `{"type":"error","error":{"type":"not_found_error","message":"model not found"}}`,
			want:    http.StatusNotFound,
		},
		{
			name:    "request_too_large",
			payload: `{"type":"error","error":{"type":"request_too_large","message":"too large"}}`,
			want:    http.StatusRequestEntityTooLarge,
		},
		{
			name:    "invalid_request_error",
			payload: `{"type":"error","error":{"type":"invalid_request_error","message":"bad prompt"}}`,
			want:    http.StatusBadRequest,
		},
		{
			name:    "upstream_error_defaults_502",
			payload: `{"type":"error","error":{"type":"upstream_error","message":"Upstream access forbidden, please contact administrator"}}`,
			want:    http.StatusBadGateway,
		},
		{
			name:    "non_json_defaults_502",
			payload: `upstream broken`,
			want:    http.StatusBadGateway,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, anthropicPassthroughStreamErrorStatus([]byte(tc.payload)))
		})
	}
}
