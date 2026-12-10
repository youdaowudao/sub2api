package httputil

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestResponsesUploadFailureMessage(t *testing.T) {
	const advice = " 请求超过大小上限。请保留原会话和截图，在新会话用文字摘要继续。"
	const timeout = "Timed out reading request body"
	for _, tc := range []struct {
		status        int
		message, want string
	}{
		{http.StatusRequestTimeout, timeout, timeout + " 上传超时。若反复发生，请保留原会话和截图，在新会话用文字摘要继续。"},
		{http.StatusRequestEntityTooLarge, "Request body is too large", "Request body is too large" + advice},
		{http.StatusRequestEntityTooLarge, "Request body too large, limit is 12MB", "Request body too large, limit is 12MB" + advice},
		{http.StatusRequestEntityTooLarge, "Request body too large, limit is 9B", "Request body too large, limit is 9B" + advice},
		{http.StatusRequestEntityTooLarge, "Request body too large, limit is 0B", "Request body too large, limit is 0B"},
		{http.StatusRequestEntityTooLarge, "Request body too large, limit is 14GB", "Request body too large, limit is 14GB"},
		{http.StatusRequestEntityTooLarge, "Request payload is too large", "Request payload is too large"},
		{StatusClientClosedRequest, timeout, timeout},
		{http.StatusServiceUnavailable, timeout, timeout},
	} {
		got := ResponsesUploadFailureMessage(tc.status, tc.message)
		require.Equal(t, tc.want, got)
		require.Equal(t, got, ResponsesUploadFailureMessage(tc.status, got))
	}
}
