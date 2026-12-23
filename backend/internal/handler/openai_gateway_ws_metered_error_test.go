//go:build unit

package handler

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func wsMeteredErrorEvent(payload string) string { return "data: " + payload + "\n\n" }

func wsMeteredErrorStream(firstID string, usageEvent string) string {
	return wsMeteredErrorEvent(fmt.Sprintf(`{"type":"response.created","response":{"id":%q,"object":"response","status":"in_progress"}}`, firstID)) +
		wsMeteredErrorEvent(`{"type":"response.output_text.delta","delta":"ordinary partial answer"}`) +
		usageEvent
}

func wsMeteredErrorUsage(id string) string {
	return wsMeteredErrorEvent(fmt.Sprintf(`{"type":"response.in_progress","response":{"id":%q,"usage":{"input_tokens":12,"output_tokens":3}}}`, id))
}

// An ordinary authorized generation ends early after the upstream reported
// actual token usage. The client must still see failure, but the one bill must be recorded.
func TestOpenAIResponsesWebSocket_BridgeMeteredErrorBillsOnce(t *testing.T) {
	for _, tc := range []struct {
		name, firstID, usage, billID string
	}{
		{"confirmed_response", "resp_metered", wsMeteredErrorUsage("resp_metered") + wsMeteredErrorUsage("resp_metered"), "resp_metered"},
		{"event_then_confirmed", "", wsMeteredErrorEvent(`{"type":"response.in_progress","id":"evt_before_usage"}`) + wsMeteredErrorUsage("resp_later"), "resp_later"},
		{"top_level_response", "", wsMeteredErrorEvent(`{"type":"response.in_progress","object":"response","id":"resp_top","usage":{"input_tokens":12,"output_tokens":3}}`), "resp_top"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, bills, cache := runWSMeteredErrorBilling(t, wsMeteredErrorStream(tc.firstID, tc.usage), true, nil)
			require.Len(t, got.upstreamPayloads, 1)
			require.NotEqual(t, coderws.StatusNormalClosure, got.closeStatus)
			require.True(t, wsMeteredErrorHasEvent(got.clientEvents, "response.output_text.delta"))
			require.False(t, wsMeteredErrorHasEvent(got.clientEvents, "response.completed"))
			require.Len(t, got.logs, 1)
			require.Equal(t, tc.billID, got.logs[0].RequestID)
			require.Equal(t, 12, got.logs[0].InputTokens)
			require.Equal(t, 3, got.logs[0].OutputTokens)
			require.InDelta(t, 150e-6, got.logs[0].ActualCost, 1e-12)
			require.Len(t, bills, 1)
			require.Equal(t, tc.billID, bills[0].RequestID)
			require.Equal(t, int64(1801), bills[0].APIKeyID)
			require.Equal(t, int64(1701), bills[0].UserID)
			require.Equal(t, 12, bills[0].InputTokens)
			require.Equal(t, 3, bills[0].OutputTokens)
			require.InDelta(t, got.logs[0].ActualCost, bills[0].BalanceCost, 1e-10)
			require.Eventually(t, func() bool { return cache.count() == 0 }, time.Second, 10*time.Millisecond)
			cache.mu.Lock()
			balance := cache.balance
			cache.mu.Unlock()
			require.InDelta(t, 100.0-150e-6, balance, 1e-10)
		})
	}
}

func wsMeteredErrorHasEvent(events [][]byte, want string) bool {
	for _, event := range events {
		if gjson.GetBytes(event, "type").String() == want {
			return true
		}
	}
	return false
}

type wsMeteredError403Probe struct{ strikes, resets atomic.Int32 }

func (p *wsMeteredError403Probe) IncrementOpenAI403Count(context.Context, int64, int) (int64, error) {
	return int64(p.strikes.Add(1)), nil
}
func (p *wsMeteredError403Probe) ResetOpenAI403Count(context.Context, int64) error {
	p.resets.Add(1)
	return nil
}

func runWSMeteredErrorBilling(t *testing.T, stream string, withRepo bool, worker *service.UsageRecordWorkerPool) (openAIResponsesWSUsageLogResult, []*service.UsageBillingCommand, *wsLogicalTurnReservationProbe) {
	t.Helper()
	repo := newWSGroupPricingAPIKeyRepoStub(1)
	repo.apiKey.User.Balance = 100
	apiKeySvc := newWSGroupPricingAPIKeyService(repo)
	bills := &compatStreamUsageBillingRepo{}
	var billingRepo service.UsageBillingRepository
	if withRepo {
		billingRepo = bills
	}
	cache := &wsLogicalTurnReservationProbe{preOutputRecoveryBillingCache: &preOutputRecoveryBillingCache{newHandlerInflightCache(100)}}
	health := &wsMeteredError403Probe{}
	got := runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{
		firstPayload: wsGroupPricingFirst,
		ingressMode:  service.OpenAIWSIngressModeHTTPBridge,
		standardMode: true, standardInflight: true,
		apiKeyService: apiKeySvc, apiKeyCredential: wsGroupPricingKey,
		standardBillingCache: cache, standardBillingRepo: billingRepo, standardWorker: worker, standard403Counter: health,
		bridgeStream: stream, bridgeErrorProbe: true,
	})
	bills.mu.Lock()
	commands := append([]*service.UsageBillingCommand(nil), bills.commands...)
	bills.mu.Unlock()
	require.Zero(t, health.resets.Load(), "abnormal metered text is not a successful health observation")
	return got, commands, cache
}

func TestOpenAIResponsesWebSocket_BridgeMeteredErrorRequiresUsageAndResponseIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, stream string
		withRepo     bool
	}{
		{"no_usage", wsMeteredErrorStream("resp_nouse", ""), true},
		{"zero_usage", wsMeteredErrorStream("resp_zero", wsMeteredErrorEvent(`{"type":"response.in_progress","response":{"id":"resp_zero","usage":{"input_tokens":0,"output_tokens":0}}}`)), true},
		{"no_response_id", wsMeteredErrorStream("", wsMeteredErrorUsage("")), true},
		{"event_id_only", wsMeteredErrorStream("", wsMeteredErrorEvent(`{"type":"response.in_progress","id":"evt_usage","usage":{"input_tokens":12,"output_tokens":3}}`)), true},
		{"conflicting_response_ids", wsMeteredErrorStream("resp_one", wsMeteredErrorUsage("resp_two")), true},
		{"missing_billing_repo", wsMeteredErrorStream("resp_unavailable", wsMeteredErrorUsage("resp_unavailable")), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, bills, cache := runWSMeteredErrorBilling(t, tc.stream, tc.withRepo, nil)
			require.Len(t, got.upstreamPayloads, 1)
			require.True(t, wsMeteredErrorHasEvent(got.clientEvents, "response.output_text.delta"))
			require.False(t, wsMeteredErrorHasEvent(got.clientEvents, "response.completed"))
			require.Empty(t, bills)
			require.Empty(t, got.logs)
			require.Eventually(t, func() bool { return cache.count() == 0 }, time.Second, 10*time.Millisecond)
			cache.mu.Lock()
			balance := cache.balance
			cache.mu.Unlock()
			require.InDelta(t, 100.0, balance, 1e-12)
		})
	}
}

// newWSMeteredErrorFullWorker returns a pool that drops every further task.
func newWSMeteredErrorFullWorker(t *testing.T) *service.UsageRecordWorkerPool {
	t.Helper()
	worker := service.NewUsageRecordWorkerPoolWithOptions(service.UsageRecordWorkerPoolOptions{
		WorkerCount: 1, QueueSize: 1, TaskTimeout: time.Second, OverflowPolicy: "drop",
	})
	t.Cleanup(worker.Stop)
	started, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(release) })
	require.Equal(t, service.UsageRecordSubmitModeEnqueued, worker.Submit(func(context.Context) { close(started); <-release }))
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("worker did not start")
	}
	require.Equal(t, service.UsageRecordSubmitModeEnqueued, worker.Submit(func(context.Context) {}))
	return worker
}

func TestOpenAIResponsesWebSocket_BridgeMeteredErrorMandatoryBilling(t *testing.T) {
	worker := newWSMeteredErrorFullWorker(t)
	got, bills, cache := runWSMeteredErrorBilling(t, wsMeteredErrorStream("resp_queue", wsMeteredErrorUsage("resp_queue")), true, worker)
	require.Len(t, got.logs, 1)
	require.Len(t, bills, 1)
	require.Equal(t, "resp_queue", bills[0].RequestID)
	require.Eventually(t, func() bool { return cache.count() == 0 }, time.Second, 10*time.Millisecond)
}

// A client that stops reading runs into the real write timeout. The usage that
// arrives after it is still billed once. The account is judged only by what its
// upstream reported, never by the client.
func TestOpenAIResponsesWebSocket_BridgeSlowClientBillsOnce(t *testing.T) {
	const usage = `"usage":{"input_tokens":12,"output_tokens":3}`
	const policyFrame = `{"type":"error","error":{"code":"cyber_policy","message":"synthetic policy rejection"}}`
	const imagePrice = 0.04
	policy := wsMeteredErrorEvent(policyFrame)
	created := wsMeteredErrorEvent(`{"type":"response.created","response":{"id":"resp_slow","object":"response","status":"in_progress"}}`)
	completed := wsMeteredErrorEvent(`{"type":"response.completed","response":{"id":"resp_slow","status":"completed",` + usage + `}}`)
	image := wsMeteredErrorEvent(`{"type":"response.output_item.done","item":{"id":"img_slow","type":"image_generation_call","status":"completed","result":"dGVzdA=="}}`)
	failed := wsMeteredErrorEvent(`{"type":"response.failed","response":{"status":"failed","error":{"code":"generation_aborted","message":"synthetic upstream failure"}}}`)
	policyUsage := wsMeteredErrorEvent(`{"type":"response.in_progress","response":{"usage":{"input_tokens":100,"output_tokens":3}}}`)
	for _, tc := range []struct {
		name, tail                                                    string
		queueFull, omitCreated, noBill, upstreamFailed, credential403 bool
		images, input, cached                                         int
		cyber, policyBill, policyTerminal                             bool
		cost                                                          float64
	}{
		{name: "text", tail: completed, input: 12, cost: 150e-6},
		{name: "text_queue_full", tail: completed, queueFull: true, input: 12, cost: 150e-6},
		{name: "text_failed", tail: wsMeteredErrorEvent(`{"type":"response.failed","response":{"id":"resp_slow","status":"failed","error":{"code":"generation_aborted","message":"synthetic upstream failure"},` + usage + `}}`), upstreamFailed: true, input: 12, cost: 150e-6},
		{name: "failed_without_usage", tail: failed, upstreamFailed: true, noBill: true},
		{name: "failed_without_id", tail: wsMeteredErrorUsage("") + failed, omitCreated: true, upstreamFailed: true, noBill: true},
		{name: "failed_with_conflicting_ids", tail: wsMeteredErrorUsage("resp_other") + failed, upstreamFailed: true, noBill: true},
		{name: "image", tail: image + completed, images: 1, input: 12, cost: imagePrice},
		{name: "image_unfinished", tail: image + wsMeteredErrorUsage("resp_slow"), images: 1, input: 12, cost: imagePrice},
		{name: "policy", tail: wsMeteredErrorUsage("resp_slow") + policy, cyber: true, input: 12, cost: 150e-6},
		{name: "policy_then_completed", tail: policyUsage + policy + wsMeteredErrorEvent(`{"type":"response.completed","response":{"id":"resp_slow","status":"completed","usage":{"input_tokens":60,"output_tokens":3,"input_tokens_details":{"cached_tokens":48}}}}`), cyber: true, input: 12, cached: 48, cost: 174e-6},
		{name: "policy_image", tail: policy + image + completed, cyber: true, images: 1, input: 12, cost: imagePrice},
		{name: "policy_terminal_write", omitCreated: true, cyber: true, policyBill: true, policyTerminal: true, input: 12, cost: 150e-6},
		{name: "policy_no_id_then_403", tail: policyUsage + policy + wsMeteredErrorEvent(`{"type":"response.failed","response":{"status":"failed","error":{"type":"authentication_error","status_code":403,"code":"invalid_api_key","message":"synthetic credential refusal"}}}`), omitCreated: true, cyber: true, policyBill: true, credential403: true, input: 100, cost: 590e-6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sink, restore := captureHandlerStructuredLog(t)
			defer restore()
			service.EnableOpenAIAdvancedSchedulerStickyWeightedForTest(t)
			var worker *service.UsageRecordWorkerPool
			if tc.queueFull {
				worker = newWSMeteredErrorFullWorker(t)
			}
			expectedLogs := 0
			if tc.policyBill {
				expectedLogs = 1 // The policy settlement runs in the background.
			}
			repo := newWSGroupPricingAPIKeyRepoStub(1)
			repo.apiKey.User.Balance = 100
			price := imagePrice
			repo.group.ImagePrice1K = &price
			repo.group.ImagePrice2K = &price
			repo.group.ImagePrice4K = &price
			billing := &compatStreamUsageBillingRepo{}
			health := &wsMeteredError403Probe{}
			cache := &wsLogicalTurnReservationProbe{preOutputRecoveryBillingCache: &preOutputRecoveryBillingCache{newHandlerInflightCache(100)}}
			var moderation *service.ContentModerationService
			moderationRepo := &contentModerationHandlerTestRepo{}
			if tc.cyber {
				moderation = service.NewContentModerationService(&contentModerationHandlerSettingRepo{values: map[string]string{
					service.SettingKeyRiskControlEnabled: "true",
				}}, moderationRepo, nil, nil, nil, nil, nil, nil)
				t.Cleanup(moderation.Stop)
			}
			got := runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{
				firstPayload: wsGroupPricingFirst, secondPayload: wsGroupPricingSecond,
				ingressMode:  service.OpenAIWSIngressModeHTTPBridge,
				standardMode: true, standardInflight: true,
				apiKeyService: newWSGroupPricingAPIKeyService(repo), apiKeyCredential: wsGroupPricingKey,
				standardBillingCache: cache, standardBillingRepo: billing, standardWorker: worker, standard403Counter: health,
				bridgeSlowClient: true, bridgeIdleSeconds: 5, bridgeExpectedLogs: expectedLogs,
				bridgeModeration: moderation,
				bridgeServe: func(w http.ResponseWriter, _ *http.Request, _ int32) {
					if tc.policyTerminal {
						// The first client write is the rejection frame itself.
						terminal := `{"type":"response.failed","response":{"status":"failed","error":{"code":"cyber_policy","message":"synthetic policy rejection"},` + usage + `},"fixture_padding":"` + strings.Repeat("x", 8<<20) + `"}`
						_, _ = io.WriteString(w, wsMeteredErrorEvent(terminal))
						return
					}
					// More data than the client socket can hold, even with loopback.
					delta := wsMeteredErrorEvent(`{"type":"response.output_text.delta","delta":"` + strings.Repeat("x", 64<<10) + `"}`)
					if !tc.omitCreated {
						_, _ = io.WriteString(w, created)
					}
					for i := 0; i < 256; i++ {
						if _, err := io.WriteString(w, delta); err != nil {
							return
						}
					}
					_, _ = io.WriteString(w, tc.tail)
				},
			})
			require.Len(t, got.upstreamPayloads, 1, "the queued follow-up must not reach upstream")
			if tc.cyber {
				require.Eventually(t, func() bool { return len(moderationRepo.logSnapshot()) > 0 }, 3*time.Second, 10*time.Millisecond)
				audit := moderationRepo.logSnapshot()
				require.Len(t, audit, 1)
				require.Equal(t, service.ContentModerationActionCyberPolicy, audit[0].Action)
				require.True(t, audit[0].Flagged)
			}
			require.Eventually(t, func() bool { return cache.count() == 0 }, 3*time.Second, 10*time.Millisecond)
			billing.mu.Lock()
			commands := append([]*service.UsageBillingCommand(nil), billing.commands...)
			billing.mu.Unlock()
			require.True(t, sink.ContainsMessageAtLevel("openai.websocket_ingress_closed_normally", "info"), "the handler must finish through the client-close path")
			require.False(t, sink.ContainsMessageAtLevel("openai.websocket_proxy_failed", "warn"))

			switch {
			case tc.images > 0:
				cause, ok := sink.FieldValueForMessage("openai.websocket_partial_error_with_image_result", "error")
				require.True(t, ok)
				require.Contains(t, fmt.Sprint(cause), context.DeadlineExceeded.Error())
			case tc.noBill || tc.policyBill:
				require.True(t, sink.ContainsMessageAtLevel("client_write=write client websocket event", "error"))
				require.True(t, sink.ContainsMessageAtLevel(context.DeadlineExceeded.Error(), "error"))
			default:
				timeout, logged := sink.FieldValueForMessage("openai.ws_bridge_client_write_failed", "timeout")
				require.True(t, logged)
				require.Equal(t, true, timeout)
			}
			if tc.upstreamFailed {
				require.Equal(t, 1, got.scheduledAccounts)
				require.InDelta(t, 0.2, got.scheduleErrorRate, 1e-12, "a single failure sample")
				require.False(t, got.scheduleHasTTFT)
			} else {
				require.Zero(t, got.scheduledAccounts)
			}
			if tc.credential403 {
				require.Equal(t, int32(1), health.strikes.Load())
				require.Zero(t, health.resets.Load())
			}
			if tc.noBill {
				require.Empty(t, got.logs)
				require.Empty(t, commands)
				return
			}
			require.Len(t, got.logs, 1)
			require.Len(t, commands, 1)
			log := got.logs[0]
			require.Equal(t, tc.input, log.InputTokens)
			require.Equal(t, tc.cached, log.CacheReadTokens)
			require.Equal(t, 3, log.OutputTokens)
			require.Equal(t, tc.images, log.ImageCount)
			require.Equal(t, tc.cyber, log.RequestType == service.RequestTypeCyberBlocked)
			require.InDelta(t, tc.cost, log.ActualCost, 1e-12)
			require.InDelta(t, tc.cost, commands[0].BalanceCost, 1e-12)
			if tc.images == 0 && !tc.policyBill {
				require.Equal(t, "resp_slow", log.RequestID)
				require.Equal(t, "resp_slow", commands[0].RequestID)
			}
			cache.mu.Lock()
			balance := cache.balance
			cache.mu.Unlock()
			require.InDelta(t, 100.0-tc.cost, balance, 1e-10)
		})
	}
}

func TestOpenAIResponsesWebSocket_BridgeMeteredErrorPreservesExistingBills(t *testing.T) {
	for _, test := range []struct {
		name, stream string
		wantCyber    bool
		wantImage    int
	}{
		{"image", wsMeteredErrorStream("resp_image", wsMeteredErrorUsage("resp_image")) +
			wsMeteredErrorEvent(`{"type":"response.output_item.done","item":{"id":"img_ordinary","type":"image_generation_call","status":"completed","result":"dGVzdA=="}}`), false, 1},
		{"policy", wsMeteredErrorStream("resp_policy", wsMeteredErrorUsage("resp_policy")) +
			wsMeteredErrorEvent(`{"type":"error","error":{"code":"cyber_policy","message":"ordinary synthetic policy response"},"usage":{"input_tokens":12,"output_tokens":3}}`), true, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			repo := newWSGroupPricingAPIKeyRepoStub(1)
			repo.apiKey.User.Balance = 100
			svc := newWSGroupPricingAPIKeyService(repo)
			billing := &compatStreamUsageBillingRepo{}
			cache := &wsLogicalTurnReservationProbe{preOutputRecoveryBillingCache: &preOutputRecoveryBillingCache{newHandlerInflightCache(100)}}
			health := &wsMeteredError403Probe{}
			got := runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{
				firstPayload: wsGroupPricingFirst,
				ingressMode:  service.OpenAIWSIngressModeHTTPBridge,
				standardMode: true, standardInflight: true,
				apiKeyService: svc, apiKeyCredential: wsGroupPricingKey,
				standardBillingCache: cache, standardBillingRepo: billing, standard403Counter: health,
				bridgeStream: test.stream, bridgeErrorProbe: true, bridgeExpectedLogs: 1,
			})
			require.Len(t, got.logs, 1)
			require.Equal(t, test.wantImage, got.logs[0].ImageCount)
			require.Equal(t, test.wantCyber, got.logs[0].RequestType == service.RequestTypeCyberBlocked)
			require.Eventually(t, func() bool { return cache.count() == 0 }, time.Second, 10*time.Millisecond)
			billing.mu.Lock()
			commands := append([]*service.UsageBillingCommand(nil), billing.commands...)
			billing.mu.Unlock()
			require.Len(t, commands, 1, "preexisting partial image/policy path bills only once")
			require.Equal(t, 12, commands[0].InputTokens)
			require.Equal(t, 3, commands[0].OutputTokens)
			require.Positive(t, commands[0].BalanceCost)
			require.Equal(t, int32(1), health.resets.Load(), "pre-existing recorded-result health handling is unchanged")
		})
	}
}
