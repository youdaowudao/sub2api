//go:build unit

package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	budget "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Runs on the unmodified baseline too. Use the real ops refresh and the real
// forwarding boundary, so unaccounted copies are observable at the upstream.
func TestHTTPToolRewriteStopsBeforeSendingOverBudget(t *testing.T) {
	body := []byte(`{"model":"gpt-5.4","stream":false,"input":[{"type":"message","content":[{"type":"input_image","image_url":"data:image/png;base64,` + strings.Repeat("A", 256<<10) + `"}]}],"tools":[{"type":"custom","name":"apply_patch"}]}`)
	repo := newRuntimeSettingRepoStub()
	for _, enabled := range []bool{false, true, false} {
		upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"id":"resp_img","status":"completed","output":[],"usage":{}}`))}}
		svc := openAIClientToolsTestService(upstream)
		ops := &OpsService{settingRepo: repo, openAIGatewayService: svc}
		repo.values["gateway_request_body_fixes"] = `{"revision":1,"ws_bridge_tool_detection":false,"http_tool_rewrite":` + map[bool]string{true: "true", false: "false"}[enabled] + `}`
		require.NoError(t, ops.RefreshRuntimeSettings(context.Background()))
		b := budget.NewBodyMemoryBudget(int64(len(body)) + (128 << 10))
		ctx, release := budget.WithRequestBodyMemoryBudget(context.Background(), b)
		require.NoError(t, budget.ReserveRequestBodyMemory(ctx, int64(len(body))))
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/responses", bytes.NewReader(body))
		account := &Account{ID: 5, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test"}}
		_, err := svc.forwardOpenAIPassthrough(ctx, c, account, body, body, "gpt-5.4", false, nil, false, time.Now())
		if enabled {
			require.ErrorIs(t, err, budget.ErrRequestBodyMemoryBudget)
			require.Nil(t, upstream.lastReq)
		} else {
			require.NoError(t, err)
			require.NotEmpty(t, upstream.lastBody)
		}
		require.EqualValues(t, len(body), b.Snapshot().Used)
		release()
		require.Zero(t, b.Snapshot().Used)
	}
}
