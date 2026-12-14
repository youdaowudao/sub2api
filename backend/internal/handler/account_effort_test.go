//go:build unit && !red_old

package handler

import (
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAccountEffortFollowsSelectionGroup(t *testing.T) {
	const model = "gpt-6.3-astra"
	g1 := &service.Group{ID: 1, Platform: service.PlatformAnthropic}
	g2 := &service.Group{ID: 2, Platform: service.PlatformComposite, MaxReasoningEffort: "medium", MaxReasoningEffortOverLimit: "deny"}
	key := &service.APIKey{GroupID: &g1.ID, Group: g1}
	original := []byte(`{"model":"gpt-6.3-astra","reasoning_effort":"low"}`)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	service.RememberOpenAIEffortRequest(c, original, g1)
	_, ctx, _, _, _, _, changed := (&GatewayHandler{}).syncSelectionEffectiveGroup(c, key, key, c.Request.Context(), service.ChannelMappingResult{}, model, model, false, nil, &service.AccountSelectionResult{EffectiveGroup: g2})
	require.True(t, changed)
	a := &service.Account{ID: 42, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Extra: map[string]any{service.OpenAIEffortKey: []service.ReasoningEffortMapping{{From: "low", To: "max"}}}}
	_, err := (&service.OpenAIGatewayService{}).ForwardAsChatCompletions(ctx, c, a, []byte(`{"model":"gpt-6.3-astra","reasoning_effort":"medium"}`), "", "")
	require.True(t, service.IsReasoningEffortPolicyDenied(err))
	require.Equal(t, 403, c.Writer.Status())
}
