//go:build unit && !red_old

package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestCalculateOpenAIRecordUsageCost_ZeroImageGuardsAgainstUnmeasuredAndImageTokens(t *testing.T) {
	groupID := int64(8950)
	model := "gpt-image-2.5-sunburst"
	resolver := newOpenAIImageChannelPricingResolverForTest(t, groupID, model, 3)
	pricing := ChannelModelPricing{
		Models: []string{model}, BillingMode: BillingModeImage,
		PerRequestPrice: f64p(3), InputPrice: f64p(3e-6), OutputPrice: f64p(15e-6),
	}
	cache, ok := resolver.channelService.cache.Load().(*channelCache)
	require.True(t, ok)
	cache.pricingByGroupModel[channelModelKey{groupID: groupID, model: model}] = &pricing
	group := &Group{
		ID: groupID, Platform: PlatformOpenAI, Status: StatusActive, Hydrated: true,
		RateMultiplier: 1.3, ImageRateIndependent: true, ImageRateMultiplier: 1,
	}
	apiKey := &APIKey{ID: 1, GroupID: &groupID, Group: group}
	svc := &OpenAIGatewayService{billingService: resolver.billingService, resolver: resolver}

	t.Run("unmeasured_raw_chat_path_still_bills_one_image", func(t *testing.T) {
		result := &OpenAIForwardResult{
			Model:                model,
			ImageCount:           0,
			ImageCountUnmeasured: true,
		}
		cost, err := svc.calculateOpenAIRecordUsageCost(context.Background(), result, apiKey,
			[]string{model}, 1.3, 1, 1, 1, UsageTokens{InputTokens: 100, OutputTokens: 50}, "", boolPtr(false), false, time.Time{})
		require.NoError(t, err)
		require.Equal(t, string(BillingModeImage), cost.BillingMode)
		require.InDelta(t, 3, cost.TotalCost, 1e-12)
		require.InDelta(t, 3.9, cost.ActualCost, 1e-12)
	})

	t.Run("nonzero_image_output_tokens_never_waives_image_charge", func(t *testing.T) {
		result := &OpenAIForwardResult{
			Model:      model,
			ImageCount: 0,
		}
		cost, err := svc.calculateOpenAIRecordUsageCost(context.Background(), result, apiKey,
			[]string{model}, 1.3, 1, 1, 1, UsageTokens{InputTokens: 100, ImageOutputTokens: 256}, "", boolPtr(false), false, time.Time{})
		require.NoError(t, err)
		require.Equal(t, string(BillingModeImage), cost.BillingMode)
		require.InDelta(t, 3, cost.TotalCost, 1e-12)
		require.InDelta(t, 3.9, cost.ActualCost, 1e-12)
	})
}

func TestOpenAIWSPassthroughImageTracker_PerTurnAndTotalAccounting(t *testing.T) {
	tracker := newOpenAIWSPassthroughImageTracker()

	// Turn 1: 2 images (one with partial_images config echoed, one deduplicated across done+completed).
	tracker.Observe(coderws.MessageText, []byte(`{"type":"response.output_item.done","item":{"id":"img_a","type":"image_generation_call","status":"completed","partial_images":1,"size":"1024x1024","result":"AAA"}}`))
	tracker.Observe(coderws.MessageText, []byte(`{"type":"response.completed","response":{"id":"resp_1","output":[{"id":"img_a","type":"image_generation_call","status":"completed","size":"1024x1024","result":"AAA"},{"id":"img_b","type":"image_generation_call","status":"completed","size":"1536x1024","result":"BBB"}]}}`))
	c1, s1 := tracker.CompleteTurn()
	require.Equal(t, 2, c1)
	require.Equal(t, []string{"1024x1024", "1536x1024"}, s1)

	// Turn 2: text-only turn must report 0 images without bleeding Turn 1 counts.
	tracker.Observe(coderws.MessageText, []byte(`{"type":"response.completed","response":{"id":"resp_2","output":[{"id":"msg_1","type":"message","content":[{"type":"output_text","text":"hello"}]}]}}`))
	c2, s2 := tracker.CompleteTurn()
	require.Equal(t, 0, c2)
	require.Empty(t, s2)

	// Unfinished turn 3 emits one completed image item before disconnect.
	tracker.Observe(coderws.MessageText, []byte(`{"type":"response.output_item.done","item":{"id":"img_c","type":"image_generation_call","status":"completed","size":"1024x1024","result":"CCC"}}`))
	totalCount, totalSizes := tracker.Finish()
	require.Equal(t, 3, totalCount)
	require.Equal(t, []string{"1024x1024", "1536x1024", "1024x1024"}, totalSizes)
}

func TestOpenAICompatResponsesPaths_CountImageGenerationOutputs(t *testing.T) {
	sse := strings.Join([]string{
		`event: response.created`,
		`data: {"type":"response.created","response":{"id":"resp_img","model":"gpt-image-2.5-sunburst","status":"in_progress"}}`,
		``,
		`event: response.output_item.done`,
		`data: {"type":"response.output_item.done","output_index":0,"item":{"id":"img_1","type":"image_generation_call","status":"completed","size":"1024x1024","result":"iVBORw0KGgo="}}`,
		``,
		`event: response.completed`,
		`data: {"type":"response.completed","response":{"id":"resp_img","model":"gpt-image-2.5-sunburst","status":"completed","output":[{"id":"img_1","type":"image_generation_call","status":"completed","size":"1024x1024","result":"iVBORw0KGgo="}],"usage":{"input_tokens":20,"output_tokens":10}}}`,
		``,
		`data: [DONE]`,
		``,
	}, "\n")

	svc := &OpenAIGatewayService{}
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}

	newResp := func() *http.Response {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}, "X-Request-Id": []string{"req_img"}},
			Body:       io.NopCloser(strings.NewReader(sse)),
		}
	}

	t.Run("chat_buffered", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		res, err := svc.handleChatBufferedStreamingResponse(newResp(), c, account, "gpt-image-2.5-sunburst", "gpt-image-2.5-sunburst", "gpt-image-2.5-sunburst", time.Now())
		require.NoError(t, err)
		require.Equal(t, 1, res.ImageCount)
		require.Equal(t, []string{"1024x1024"}, res.ImageOutputSizes)
	})

	t.Run("chat_streaming", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		res, err := svc.handleChatStreamingResponse(newResp(), c, account, "gpt-image-2.5-sunburst", "gpt-image-2.5-sunburst", "gpt-image-2.5-sunburst", time.Now(), 64)
		require.NoError(t, err)
		require.Equal(t, 1, res.ImageCount)
		require.Equal(t, []string{"1024x1024"}, res.ImageOutputSizes)
	})

	t.Run("messages_buffered", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		res, err := svc.handleAnthropicBufferedStreamingResponse(newResp(), c, account, "gpt-image-2.5-sunburst", "gpt-image-2.5-sunburst", "gpt-image-2.5-sunburst", time.Now())
		require.NoError(t, err)
		require.Equal(t, 1, res.ImageCount)
		require.Equal(t, []string{"1024x1024"}, res.ImageOutputSizes)
	})

	t.Run("messages_streaming", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		res, err := svc.handleAnthropicStreamingResponse(newResp(), c, account, "gpt-image-2.5-sunburst", "gpt-image-2.5-sunburst", "gpt-image-2.5-sunburst", time.Now())
		require.NoError(t, err)
		require.Equal(t, 1, res.ImageCount)
		require.Equal(t, []string{"1024x1024"}, res.ImageOutputSizes)
	})

	t.Run("messages_chat_fallback_marks_image_count_unmeasured", func(t *testing.T) {
		cBuf, _ := gin.CreateTestContext(httptest.NewRecorder())
		cBuf.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		ccJSON := `{"id":"chatcmpl_1","object":"chat.completion","model":"gpt-image-2.5-sunburst","choices":[{"index":0,"message":{"role":"assistant","content":"![image](data:image/png;base64,iVBORw0KGgo=)"},"finish_reason":"stop"}],"usage":{"prompt_tokens":15,"completion_tokens":25,"total_tokens":40}}`
		respBuf := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}, "X-Request-Id": []string{"req_cc_buf"}},
			Body:       io.NopCloser(strings.NewReader(ccJSON)),
		}
		resBuf, err := svc.bufferChatCompletionsAsAnthropic(cBuf, respBuf, account, "gpt-image-2.5-sunburst", "gpt-image-2.5-sunburst", "gpt-image-2.5-sunburst", nil, nil, time.Now())
		require.NoError(t, err)
		require.True(t, resBuf.ImageCountUnmeasured)

		cStream, _ := gin.CreateTestContext(httptest.NewRecorder())
		cStream.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		ccSSE := "data: {\"id\":\"chatcmpl_2\",\"object\":\"chat.completion.chunk\",\"model\":\"gpt-image-2.5-sunburst\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"done\"},\"finish_reason\":null}]}\n\n" +
			"data: {\"id\":\"chatcmpl_2\",\"object\":\"chat.completion.chunk\",\"model\":\"gpt-image-2.5-sunburst\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5,\"total_tokens\":15}}\n\n" +
			"data: [DONE]\n\n"
		respStream := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}, "X-Request-Id": []string{"req_cc_stream"}},
			Body:       io.NopCloser(strings.NewReader(ccSSE)),
		}
		resStream, err := svc.streamChatCompletionsAsAnthropic(cStream, respStream, account, "gpt-image-2.5-sunburst", "gpt-image-2.5-sunburst", "gpt-image-2.5-sunburst", nil, nil, time.Now())
		require.NoError(t, err)
		require.True(t, resStream.ImageCountUnmeasured)
	})
}

func TestOpenAICompatUnknownImageCountKeepsRequestCharge(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const model = "gpt-image-2.5-sunburst"
	const upstreamJSON = `{"id":"chatcmpl_unmeasured","object":"chat.completion","model":"gpt-image-2.5-sunburst","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":7,"completion_tokens":5,"total_tokens":12}}`
	groupID := int64(8951)
	resolver := newOpenAIImageChannelPricingResolverForTest(t, groupID, model, 3)
	key := &APIKey{ID: 1, GroupID: &groupID, Group: &Group{ID: groupID, Hydrated: true, Platform: PlatformOpenAI}}
	for _, endpoint := range []string{"/v1/chat/completions", "/v1/responses"} {
		t.Run(endpoint, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, endpoint, nil)
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(upstreamJSON))}
			svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), resolver: resolver, billingService: resolver.billingService}
			var result *OpenAIForwardResult
			var err error
			if endpoint == "/v1/responses" {
				result, err = svc.bufferChatCompletionsAsResponses(c, resp, forceChatResponsesFallbackAccount(), model, nil, nil, false, nil, model, model, nil, nil, time.Now())
			} else {
				result, err = svc.bufferRawChatCompletions(c, resp, rawChatCompletionsTestAccount(), model, model, model, nil, nil, time.Now())
			}
			require.NoError(t, err)
			require.NotNil(t, result)
			require.True(t, result.ImageCountUnmeasured)
			require.Zero(t, result.ImageCount)
			require.Equal(t, 7, result.Usage.InputTokens)
			cost, err := svc.calculateOpenAIRecordUsageCost(context.Background(), result, key, []string{model}, 1.3, 1, 1, 1, result.Usage.billingUsageTokens(), "", boolPtr(false), false, time.Time{})
			require.NoError(t, err)
			require.InDelta(t, 3, cost.TotalCost, 1e-12)
			require.InDelta(t, 3.9, cost.ActualCost, 1e-12)
		})
	}
}
