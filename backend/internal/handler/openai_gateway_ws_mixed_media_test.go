//go:build unit && !red_old

package handler

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func TestOpenAIResponsesWebSocket_MixedImagesPermissionOnLaterTurn(t *testing.T) {
	for _, standard := range []bool{false, true} {
		modeName := "simple"
		if standard {
			modeName = "standard"
		}
		t.Run(modeName, func(t *testing.T) {
			for _, ingress := range []string{service.OpenAIWSIngressModePassthrough, service.OpenAIWSIngressModeDedicated} {
				t.Run(ingress, func(t *testing.T) {
					group := wsAllowlistGroup(false)
					group.AllowImageGeneration = true
					tc := openAIResponsesWSUsageLogCase{
						firstPayload:            `{"type":"response.create","model":"gpt-5.4","input":"ordinary text","stream":false}`,
						secondPayload:           `{"type":"response.create","model":"gpt-5.4","input":"draw","tools":[{"type":"image_generation"}],"stream":false}`,
						ingressMode:             ingress,
						mixedVideoCapabilities:  []string{"media_multi_endpoint", "videos", "chat_completions"},
						secondTurnCloseExpected: true,
						secondTurnErrorMessage:  "does not have image generation enabled",
						closeReason:             "does not have image generation enabled",
						group:                   group,
						standardMode:            standard,
					}
					if ingress == service.OpenAIWSIngressModePassthrough {
						tc.closeReason = "generation rejected before forwarding"
					}
					if standard {
						repo := newWSGroupPricingAPIKeyRepoStub(1)
						repo.group.AllowImageGeneration = true
						repo.apiKey.User.Balance = 100
						tc.group = &repo.group
						tc.apiKeyService = newWSGroupPricingAPIKeyService(repo)
						tc.apiKeyCredential = wsGroupPricingKey
						tc.standardBillingCache = &preOutputRecoveryBillingCache{newHandlerInflightCache(100)}
						tc.standardBillingRepo = &compatStreamUsageBillingRepo{}
					}
					runOpenAIResponsesWebSocketUsageLogCase(t, tc)
				})
			}
		})
	}
}
