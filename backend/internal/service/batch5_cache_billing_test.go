//go:build unit

package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestBatch5AutoCacheForwardUsageAndBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, adapter := range []string{"anthropic", "native"} {
		for _, stream := range []bool{false, true} {
			for _, cached := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/stream=%t/cached=%t", adapter, stream, cached), func(t *testing.T) {
					usage := `{"input_tokens":100,"output_tokens":10}`
					if cached {
						usage = `{"input_tokens":100,"output_tokens":10,"cache_read_input_tokens":40,"cache_creation_input_tokens":50,"cache_creation":{"ephemeral_5m_input_tokens":20,"ephemeral_1h_input_tokens":30}}`
					}
					payload := "event: message_start\ndata: " + `{"type":"message_start","message":{"id":"msg_batch5","type":"message","role":"assistant","model":"claude-sonnet-4","content":[],"usage":` + usage + "}}\n\n" +
						"event: content_block_start\ndata: " + `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` + "\n\n" +
						"event: content_block_delta\ndata: " + `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"done"}}` + "\n\n" +
						"event: content_block_stop\ndata: " + `{"type":"content_block_stop","index":0}` + "\n\n" +
						"event: message_delta\ndata: " + `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":10}}` + "\n\n" +
						"event: message_stop\ndata: " + `{"type":"message_stop"}` + "\n\n" +
						"event: message_stop\ndata: " + `{"type":"message_stop"}` + "\n\n"
					upstream := &httpUpstreamRecorder{resp: &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"text/event-stream"}, "X-Request-Id": []string{"batch5-cache"}},
						Body:       io.NopCloser(strings.NewReader(payload)),
					}}
					// No stream_options.include_usage: billing must still use upstream usage.
					body := []byte(fmt.Sprintf(`{"model":"claude-sonnet-4","messages":[{"role":"user","content":"hi"}],"stream":%t}`, stream))
					recorder := httptest.NewRecorder()
					c, _ := gin.CreateTestContext(recorder)
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(string(body)))
					cfg := rawChatCompletionsTestConfig()
					cfg.Default.RateMultiplier = 1
					prices := newTestBillingServiceWithPrices(map[string]*ModelPricing{
						"claude-sonnet-4": {
							InputPricePerToken: 0.001, OutputPricePerToken: 0.002,
							CacheReadPricePerToken: 0.0001, CacheCreationPricePerToken: 0.002,
							CacheCreation5mPrice: 0.002, CacheCreation1hPrice: 0.004,
							SupportsCacheBreakdown: true,
						},
					})
					usageRepo := &openAIRecordUsageLogRepoStub{inserted: true}
					billingRepo := &batch5BalanceBillingRepo{balance: 1, seen: make(map[string]bool)}
					key, user := &APIKey{ID: 501}, &User{ID: 601}
					if adapter == "anthropic" {
						account := &Account{ID: 701, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "synthetic-key"}}
						svc := newGatewayRecordUsageServiceWithBillingRepoForTest(usageRepo, billingRepo, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{})
						svc.cfg, svc.httpUpstream, svc.billingService = cfg, upstream, prices
						result, err := svc.ForwardAsChatCompletions(context.Background(), c, account, body, nil)
						require.NoError(t, err)
						require.Equal(t, 100, result.Usage.InputTokens)
						require.NoError(t, svc.RecordUsage(context.Background(), &RecordUsageInput{Result: result, APIKey: key, User: user, Account: account}))
					} else {
						account := nativeAnthropicTestAccount()
						svc := newOpenAIRecordUsageServiceWithBillingRepoForTest(usageRepo, billingRepo, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{}, nil)
						svc.cfg, svc.httpUpstream, svc.billingService = cfg, upstream, prices
						// The existing CN-provider billing guard requires an explicit
						// operator price for a Claude-named model on this native route.
						groupID := int64(11)
						key.GroupID = &groupID
						key.Group = &Group{ID: groupID, Platform: account.Platform, RateMultiplier: 1, ModelPricing: []ChannelModelPricing{{
							Platform: account.Platform, Models: []string{"claude-sonnet-4"}, BillingMode: BillingModeToken,
							InputPrice: float64Ptr(0.001), OutputPrice: float64Ptr(0.002), CacheReadPrice: float64Ptr(0.0001),
							CacheWritePrice: float64Ptr(0.002), CacheWrite1hPrice: float64Ptr(0.004),
						}}}
						svc.resolver = NewModelPricingResolver(nil, prices)
						result, err := svc.forwardChatCompletionsViaNativeAnthropic(context.Background(), c, account, body, "")
						require.NoError(t, err)
						wantTotal := 100
						if cached {
							wantTotal = 190
						}
						require.Equal(t, wantTotal, result.Usage.InputTokens)
						require.NoError(t, svc.RecordUsage(context.Background(), &OpenAIRecordUsageInput{Result: result, APIKey: key, User: user, Account: account}))
					}
					require.Equal(t, `{"type":"ephemeral"}`, gjson.GetBytes(upstream.lastBody, "cache_control").Raw)
					// RecordUsage is called once above. The token and cost assertions
					// prove repeated terminal frames did not inflate parsed usage;
					// handler task-submission count is outside this service fixture.
					require.Len(t, billingRepo.cmds, 1)
					require.Equal(t, 1, usageRepo.calls)
					log := usageRepo.lastLog
					require.Equal(t, 100, log.InputTokens)
					require.Equal(t, 10, log.OutputTokens)
					wantCost := 0.12
					if cached {
						require.Equal(t, 40, log.CacheReadTokens)
						require.Equal(t, 50, log.CacheCreationTokens)
						require.Equal(t, 20, log.CacheCreation5mTokens)
						require.Equal(t, 30, log.CacheCreation1hTokens)
						require.InDelta(t, 0.16, log.CacheCreationCost, 1e-12)
						require.InDelta(t, 0.004, log.CacheReadCost, 1e-12)
						wantCost = 0.284
					} else {
						require.Zero(t, log.CacheReadTokens)
						require.Zero(t, log.CacheCreationTokens)
					}
					require.InDelta(t, wantCost, log.TotalCost, 1e-12)
					require.InDelta(t, wantCost, log.ActualCost, 1e-12)
					require.InDelta(t, wantCost, billingRepo.cmds[0].BalanceCost, 1e-12)
					require.InDelta(t, 1-wantCost, billingRepo.balance, 1e-12)
				})
			}
		}
	}
}

func TestBatch5AutoCacheUsesFinalMappedModel(t *testing.T) {
	for _, adapter := range []string{"anthropic", "native"} {
		for _, target := range []string{"glm-4.7", "claude-sonnet-4"} {
			t.Run(adapter+"/"+target, func(t *testing.T) {
				body := []byte(`{"model":"client-model","messages":[{"role":"user","content":"hi"}],"stream":true}`)
				upstream := chatMetaStreamUpstream()
				account := nativeAnthropicTestAccount()
				account.Credentials["model_mapping"] = map[string]any{"client-model": target}
				var err error
				if adapter == "anthropic" {
					account.Platform = PlatformAnthropic
					svc := &GatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
					_, err = svc.ForwardAsChatCompletions(context.Background(), chatMetaContext(body), account, body, nil)
				} else {
					svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
					_, err = svc.forwardChatCompletionsViaNativeAnthropic(context.Background(), chatMetaContext(body), account, body, "")
				}
				require.NoError(t, err)
				require.Equal(t, target, gjson.GetBytes(upstream.lastBody, "model").String())
				require.Equal(t, strings.Contains(target, "claude"), gjson.GetBytes(upstream.lastBody, "cache_control").Exists())
			})
		}
	}
}
