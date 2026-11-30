//go:build unit && !red_old

package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Native Gemini speech is deliberately not translated into OpenAI speech.
// Exercise the original JSON gateway and actual token usage calculation, not
// merely the new endpoint or the image detector in isolation.
func TestGeminiNativeAudioJSONUsesOriginalTokenBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const model = "gemini-fixture-tts"
	requestBody := []byte(`{"contents":[{"role":"user","parts":[{"text":"fixture"}]}],"generationConfig":{"responseModalities":["AUDIO"]}}`)
	responseBody := `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"audio/wav","data":"AAEC"}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":30,"totalTokenCount":40,"candidatesTokensDetails":[{"modality":"AUDIO","tokenCount":30}]}}`
	upstream := &queuedHTTPUpstreamStub{responses: []*http.Response{{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(responseBody)),
	}}}
	compat := &GeminiMessagesCompatService{
		httpUpstream: upstream, cfg: &config.Config{}, tokenProvider: &GeminiTokenProvider{},
	}
	ctx, recorder := newAntigravityCompatContext(http.MethodPost, "/v1beta/models/"+model+":generateContent", requestBody)
	account := geminiSignalTestAccount()
	result, err := compat.ForwardNative(context.Background(), ctx, account, model, "generateContent", false, requestBody)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, responseBody, recorder.Body.String())
	require.Len(t, upstream.requestBodies, 1)
	require.Equal(t, "AUDIO", gjson.GetBytes(upstream.requestBodies[0], "generationConfig.responseModalities.0").String())
	require.Equal(t, 10, result.Usage.InputTokens)
	require.Equal(t, 30, result.Usage.OutputTokens, "AUDIO detail is a breakdown of the total candidate tokens, not extra units")
	require.Zero(t, result.Usage.ImageOutputTokens)
	require.Zero(t, result.ImageCount)
	require.Nil(t, result.AudioUsage, "native Gemini uses token usage, not Grok character accounting")

	usageRepo := &openAIRecordUsageLogRepoStub{inserted: true}
	userRepo := &openAIRecordUsageUserRepoStub{}
	billing := newGatewayRecordUsageServiceForTest(usageRepo, userRepo, &openAIRecordUsageSubRepoStub{})
	billing.resolver = NewModelPricingResolver(nil, billing.billingService)
	groupID := int64(77)
	apiKey := &APIKey{ID: 10, GroupID: &groupID, Group: &Group{
		ID: groupID, Platform: PlatformGemini, Status: StatusActive, Hydrated: true, RateMultiplier: 0.5,
		ModelPricing: []ChannelModelPricing{{
			Models: []string{model}, BillingMode: BillingModeToken,
			InputPrice: testPtrFloat64(0.05), OutputPrice: testPtrFloat64(0.1),
		}},
	}}
	require.NoError(t, billing.RecordUsage(context.Background(), &RecordUsageInput{
		Result: result, APIKey: apiKey, User: &User{ID: 20}, Account: account,
	}))
	log := usageRepo.lastLog
	require.NotNil(t, log)
	require.Equal(t, 10, log.InputTokens)
	require.Equal(t, 30, log.OutputTokens)
	require.Equal(t, string(BillingModeToken), optionalStringValue(log.BillingMode))
	require.Zero(t, log.ImageCount)
	require.Zero(t, log.ImageOutputTokens)
	require.Zero(t, log.VideoCount)
	require.Nil(t, log.MediaType)
	require.InDelta(t, 3.5, log.TotalCost, 1e-12)
	require.InDelta(t, 1.75, log.ActualCost, 1e-12)
	require.InDelta(t, 1.75, userRepo.lastAmount, 1e-12)
}
