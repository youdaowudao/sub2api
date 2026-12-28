//go:build unit && !red_old

package handler

import (
	"net/http"
	"strings"
	"testing"

	budget "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestCompositeResponsesBodyFixOverloadDoesNotFailover(t *testing.T) {
	account := poolKimiResponsesAccount(42151, 41011, 0)
	account.Platform = service.PlatformDeepseek
	// Schedule a native model directly. An alias would require a separate
	// full-body model patch and could reject the rollback control as well.
	account.Credentials["model_mapping"] = map[string]any{"deepseek-chat": "deepseek-chat"}
	h := newCompositePoolMessagesHarness(t, []*service.Account{account})
	ops := service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, h.handler.openAIGatewayService, nil, nil, nil)
	h.openAIUpstream.respond = func(compositePoolUpstreamCall, int) *http.Response {
		return openAIResponsesOKResponse("deepseek-chat", 13, 8)
	}
	body := `{"model":"deepseek-chat","instructions":"use tools","stream":false,"input":[{"type":"message","role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,` + strings.Repeat("A", 1<<20) + `"}]}],"tools":[{"type":"custom","name":"edit"}]}`

	for _, enabled := range []bool{true, false} {
		revision := int64(1)
		if !enabled {
			revision++
		}
		ops.PublishRequestBodyFixes(service.RequestBodyFixes{HTTPTools: enabled, Revision: revision})
		c, rec := h.newRequest(t, "/v1/responses", body, service.PlatformAnthropic, service.PlatformDeepseek)

		raw := []byte(body)
		b := budget.NewBodyMemoryBudget(int64(len(raw)) + (384 << 10))
		ctx, release := budget.WithRequestBodyMemoryBudget(c.Request.Context(), b)
		defer release()
		require.NoError(t, budget.ReserveRequestBodyMemory(ctx, int64(len(raw))))
		c.Request = c.Request.WithContext(ctx)
		c.Request.Body = budget.NewPrereadBody(raw)
		h.handler.Responses(c)
		if enabled {
			require.Equal(t, http.StatusServiceUnavailable, rec.Code)
			require.Equal(t, "1", rec.Header().Get("Retry-After"))
			require.Contains(t, rec.Body.String(), "service_unavailable")
			require.Empty(t, h.openAIUpstream.snapshot())
			require.Empty(t, h.gwUpstream.snapshot())
			require.Empty(t, h.usageRepo.snapshot())

		} else {
			require.Equal(t, http.StatusOK, rec.Code, "rollback response: %s", gjson.Get(rec.Body.String(), "error.type").String())
			require.Len(t, h.openAIUpstream.snapshot(), 1)
			require.Equal(t, "function", gjson.GetBytes(h.openAIUpstream.snapshot()[0].Body, "tools.0.type").String(), "control must use the same client-tool rewrite")
			require.Len(t, h.usageRepo.snapshot(), 1)
		}
		release()
		require.Zero(t, b.Snapshot().Used)
	}
}
