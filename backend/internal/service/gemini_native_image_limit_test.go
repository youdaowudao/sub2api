//go:build unit && !red_old

package service

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGeminiNativeImageReadLimit(t *testing.T) {
	const mib = 1 << 20
	const textBody = `{"contents":[{"parts":[{"text":"hello"}]}]}`
	require.Equal(t, int64(200*mib), geminiImageReadLimit(128*mib, parseGeminiImageResponseReadMaxMiB(nil)))
	require.Equal(t, int64(220*mib), geminiImageReadLimit(220*mib, 200))
	for _, tc := range []struct {
		name, platform, action, body  string
		global, setting, limit, calls int
	}{
		{"modality", PlatformGemini, "generateContent", gemini8KBody, 512, 1, mib, 1},
		{"mapped model", PlatformGemini, "generateContent", textBody, 512, 1, mib, 1},
		{"larger global", PlatformGemini, "generateContent", gemini8KBody, mib + 128, 1, mib + 128, 1},
		{"disabled", PlatformGemini, "generateContent", gemini8KBody, 512, 0, 512, 1},
		{"no reader", PlatformGemini, "generateContent", gemini8KBody, 512, -1, 512, 0},
		{"text", PlatformGemini, "generateContent", textBody, 512, 1, 512, 0},
		{"count", PlatformGemini, "countTokens", gemini8KBody, 512, 1, 512, 0},
		{"antigravity", PlatformAntigravity, "generateContent", gemini8KBody, 512, 1, 512, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, n := range []int{tc.limit, tc.limit + 1} {
				response := geminiImageResponse(`{"text":"ok"}`)
				response += strings.Repeat(" ", n-len(response))
				svc, _ := newGeminiSkippedWriteService(http.StatusOK, response)
				svc.cfg.Gateway.UpstreamResponseReadMaxBytes = int64(tc.global)
				account := geminiDefaultPolicyAPIKeyAccount()
				account.Platform = tc.platform
				if tc.name == "mapped model" {
					account.Credentials["model_mapping"] = map[string]any{"nano-banana-3": "gemini-3-pro-image"}
				}
				c, rec := newGeminiNativeTestContext(t)
				calls := 0
				ctx := context.Background()
				if tc.setting >= 0 {
					ctx = WithGeminiImageResponseReadMaxMiB(ctx, func(context.Context) int { calls++; return tc.setting })
				}
				_, err := svc.ForwardNative(ctx, c, account, "nano-banana-3", tc.action, false, []byte(tc.body))
				require.Equal(t, tc.calls, calls)
				if n == tc.limit {
					require.NoError(t, err)
					require.Equal(t, http.StatusOK, rec.Code)
					require.Equal(t, response, rec.Body.String())
				} else {
					require.ErrorIs(t, err, ErrUpstreamResponseBodyTooLarge)
					require.Equal(t, http.StatusBadGateway, rec.Code)
				}
			}
		})
	}
}

func TestGeminiNativeImageReaderSkipsErrorResponse(t *testing.T) {
	svc, _ := newGeminiSkippedWriteService(http.StatusBadRequest, `{"error":{"code":400,"message":"bad input","status":"INVALID_ARGUMENT"}}`)
	ctx := WithGeminiImageResponseReadMaxMiB(context.Background(), func(context.Context) int { t.Fatal("unexpected settings read"); return 1 })
	_, err := svc.ForwardNative(ctx, newGeminiImageTestContext(t), geminiDefaultPolicyAPIKeyAccount(), "nano-banana-3", "generateContent", false, []byte(gemini8KBody))
	require.Error(t, err)
}

func TestGeminiNativeImageReaderSkipsStreamingUpstream(t *testing.T) {
	for _, oauth := range []bool{false, true} {
		account := geminiDefaultPolicyAPIKeyAccount()
		response := geminiImageResponse(`{"inlineData":{"mimeType":"image/png","data":"` + geminiTestPNG + `"}}`)
		action := "streamGenerateContent"
		if oauth {
			account.Type = AccountTypeOAuth
			account.Credentials = map[string]any{"access_token": "test", "project_id": "test-project"}
			response = `{"response":` + response + `}`
			action = "generateContent"
		}
		svc, stub := newGeminiSkippedWriteService(http.StatusOK, "data: "+response+"\n\n")
		svc.tokenProvider = &GeminiTokenProvider{}
		stub.response.Header.Set("Content-Type", "text/event-stream")
		ctx := WithGeminiImageResponseReadMaxMiB(context.Background(), func(context.Context) int { t.Fatal("unexpected settings read"); return 1 })
		result, err := svc.ForwardNative(ctx, newGeminiImageTestContext(t), account, "nano-banana-3", action, !oauth, []byte(gemini8KBody))
		require.NoError(t, err)
		require.Equal(t, "8K", result.ImageSize)
	}
}
