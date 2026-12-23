package service

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Finish the synthetic read by cancelling with the existing preemption reason.
// No external upstream or second real connection is used.
type bridgeMeteredPreemptBody struct {
	prefix *strings.Reader
	cancel context.CancelCauseFunc
}

func (b *bridgeMeteredPreemptBody) Read(p []byte) (int, error) {
	if b.prefix.Len() > 0 {
		return b.prefix.Read(p)
	}
	b.cancel(errOpenAIWSSessionPreempted)
	return 0, context.Canceled
}
func (*bridgeMeteredPreemptBody) Close() error { return nil }

func TestOpenAIWSHTTPBridgePreemptedAfterMeteredResultCallsAfterTurnOnce(t *testing.T) {
	for _, tc := range []struct {
		name, tail, audit string
		metered           bool
	}{
		{name: "without_usage"},
		{name: "with_usage", metered: true},
		{name: "undelivered_image", tail: `{"type":"response.output_item.done","item":{"type":"image_generation_call","id":"image_fixture","status":"completed","result":"dGVzdA=="}}`},
		{name: "undelivered_cyber", audit: ContentModerationActionCyberPolicy, tail: `{"type":"error","error":{"code":"cyber_policy","message":"synthetic policy rejection"},"usage":{"input_tokens":7,"output_tokens":2}}`},
		{name: "undelivered_safety", audit: ContentModerationActionOpenAISafety, tail: `{"type":"error","error":{"code":"content_policy_violation","message":"synthetic safety rejection"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			timeoutCtx, stop := context.WithTimeout(context.Background(), 15*time.Second)
			defer stop()
			ctx, cancel := context.WithCancelCause(timeoutCtx)
			defer cancel(nil)

			const id = "resp_synthetic_preempt"
			prefix := ""
			if tc.audit == "" {
				prefix = "data: {\"type\":\"response.created\",\"response\":{\"id\":\"" + id + "\",\"status\":\"in_progress\"}}\n\n"
			}
			prefix += "data: {\"type\":\"response.output_text.delta\",\"delta\":\"ordinary partial answer\"}\n\n"
			if tc.metered {
				prefix += "data: {\"type\":\"response.in_progress\",\"response\":{\"id\":\"" + id + "\",\"usage\":{\"input_tokens\":7,\"output_tokens\":2}}}\n\n"
			}
			if tc.tail != "" {
				delta := "data: " + `{"type":"response.output_text.delta","delta":"` + strings.Repeat("x", 64<<10) + `"}` + "\n\n"
				prefix += strings.Repeat(delta, 256) +
					"data: " + tc.tail + "\n\n"
			}
			upstream := &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       &bridgeMeteredPreemptBody{prefix: strings.NewReader(prefix), cancel: cancel},
			}}
			cfg := &config.Config{}
			cfg.Gateway.OpenAIWS.Enabled = true
			cfg.Gateway.OpenAIWS.APIKeyEnabled = true
			cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
			cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
			cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 3
			cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 3
			if tc.tail != "" {
				cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 1
			}
			svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream, openaiWSResolver: NewOpenAIWSProtocolResolver(cfg), openaiWSStateStore: NewOpenAIWSStateStore(nil)}
			account := &Account{ID: 45, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1, Status: StatusActive, Schedulable: true,
				Extra: map[string]any{"openai_apikey_responses_websockets_v2_mode": OpenAIWSIngressModeHTTPBridge}}
			type observed struct {
				result *OpenAIForwardResult
				err    error
			}
			type outcome struct {
				err, settlementErr error
				turns              []observed
			}
			const imagePrice = 0.04
			price := imagePrice
			usageRepo := &openAIRecordUsageLogRepoStub{inserted: true}
			billingRepo := &openAIRecordUsageBillingRepoStub{}
			settlement := newOpenAIRecordUsageServiceWithBillingRepoForTest(usageRepo, billingRepo, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{}, nil)
			var moderation *ContentModerationService
			moderationRepo := &contentModerationTestRepo{}
			if tc.audit != "" {
				moderation = NewContentModerationService(&contentModerationTestSettingRepo{values: map[string]string{
					SettingKeyRiskControlEnabled: "true",
				}}, moderationRepo, nil, nil, nil, nil, nil, nil)
				t.Cleanup(moderation.Stop)
			}
			done := make(chan outcome, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := coderws.Accept(w, r, nil)
				if err != nil {
					done <- outcome{err: err}
					return
				}
				defer func() { _ = conn.CloseNow() }()
				_, first, err := conn.Read(timeoutCtx)
				if err != nil {
					done <- outcome{err: err}
					return
				}
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = r.Clone(ctx)
				var turns []observed
				var settlementErr error
				hooks := &OpenAIWSIngressHooks{ClientLifecycleContext: timeoutCtx, AfterTurn: func(_ int, result *OpenAIForwardResult, err error) {
					turns = append(turns, observed{result: result, err: err})
					if moderation != nil {
						if mark := GetOpsCyberPolicy(c); mark != nil {
							moderation.RecordCyberPolicyEvent(timeoutCtx, CyberPolicyRecordInput{
								Model: "gpt-5.6-sol", UpstreamMessage: mark.Message, UpstreamBody: mark.Body,
								UpstreamInTok: mark.UpstreamInTok, UpstreamOutTok: mark.UpstreamOutTok,
							})
							settlement.RecordCyberPolicyUsageLog(timeoutCtx, CyberPolicyUsageInput{
								RequestID: "synthetic_policy_bill", Model: "gpt-5.6-sol", Account: account,
								APIKey:      &APIKey{ID: 2, User: &User{ID: 1}, GroupID: i64p(3), Group: &Group{ID: 3, RateMultiplier: 1}},
								InputTokens: mark.UpstreamInTok, OutputTokens: mark.UpstreamOutTok,
							})
						} else if mark := GetOpsOpenAISafety(c); mark != nil {
							moderation.RecordOpenAISafetyEvent(timeoutCtx, OpenAISafetyRecordInput{
								Model: "gpt-5.6-sol", Category: mark.Category, UpstreamMessage: mark.Message,
							})
						}
					}
					if tc.tail != "" && result != nil && result.ImageCount > 0 {
						settlementErr = settlement.RecordUsage(timeoutCtx, &OpenAIRecordUsageInput{
							Result: result, Account: account, User: &User{ID: 1},
							APIKey: &APIKey{ID: 2, GroupID: i64p(3), Group: &Group{
								ID: 3, RateMultiplier: 1, ImagePrice1K: &price, ImagePrice2K: &price, ImagePrice4K: &price,
							}},
						})
					}
				}}
				err = svc.ProxyResponsesWebSocketFromClient(ctx, c, conn, account, "fixture-token", first, hooks)
				done <- outcome{err: err, settlementErr: settlementErr, turns: turns}
			}))
			defer server.Close()
			var dial *coderws.DialOptions
			if tc.tail != "" {
				transport := &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
					conn, err := (&net.Dialer{}).DialContext(ctx, network, address)
					if err != nil {
						return nil, err
					}
					tcpConn, ok := conn.(*net.TCPConn)
					if !ok {
						_ = conn.Close()
						return nil, errors.New("slow WebSocket client fixture requires a TCP connection")
					}
					if err := tcpConn.SetReadBuffer(4096); err != nil {
						_ = conn.Close()
						return nil, err
					}
					return conn, nil
				}}
				defer transport.CloseIdleConnections()
				dial = &coderws.DialOptions{HTTPClient: &http.Client{Transport: transport}, CompressionMode: coderws.CompressionDisabled}
			}
			conn, _, err := coderws.Dial(timeoutCtx, "ws"+strings.TrimPrefix(server.URL, "http"), dial)
			require.NoError(t, err)
			defer func() { _ = conn.CloseNow() }()
			require.NoError(t, conn.Write(timeoutCtx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.6-sol","input":"hello"}`)))
			if tc.tail == "" {
				for {
					_, _, readErr := conn.Read(timeoutCtx)
					if readErr != nil {
						require.False(t, errors.Is(readErr, context.DeadlineExceeded))
						break
					}
				}
			}
			select {
			case got := <-done:
				require.True(t, IsOpenAIWSSessionPreemptedError(got.err))
				if tc.tail != "" {
					require.Len(t, got.turns, 1)
					require.ErrorIs(t, got.turns[0].err, errOpenAIWSSessionPreempted)
					require.ErrorIs(t, got.turns[0].err, context.DeadlineExceeded)
					require.NotNil(t, got.turns[0].result)
					switch tc.audit {
					case ContentModerationActionCyberPolicy, ContentModerationActionOpenAISafety:
						require.False(t, got.turns[0].result.WSBridgeMeteredError)
						audit := moderationRepo.snapshotLogs()
						require.Len(t, audit, 1)
						require.Equal(t, tc.audit, audit[0].Action)
						if tc.audit == ContentModerationActionCyberPolicy {
							require.Equal(t, 1, billingRepo.calls)
							require.InDelta(t, 95e-6, billingRepo.lastCmd.BalanceCost, 1e-12)
							require.Equal(t, 1, usageRepo.calls)
							require.Equal(t, RequestTypeCyberBlocked, usageRepo.lastLog.RequestType)
						} else {
							require.Zero(t, billingRepo.calls)
							require.Zero(t, usageRepo.calls)
						}
						return
					}
					require.Equal(t, 1, got.turns[0].result.ImageCount)
					require.NoError(t, got.settlementErr)
					require.Equal(t, 1, billingRepo.calls)
					require.InDelta(t, imagePrice, billingRepo.lastCmd.BalanceCost, 1e-12)
					require.Equal(t, 1, usageRepo.calls)
					require.Equal(t, 1, usageRepo.lastLog.ImageCount)
				} else if tc.metered {
					require.Len(t, got.turns, 1)
					require.Error(t, got.turns[0].err)
					require.NotNil(t, got.turns[0].result)
					require.Equal(t, id, got.turns[0].result.RequestID)
					require.Equal(t, 7, got.turns[0].result.Usage.InputTokens)
					require.Equal(t, 2, got.turns[0].result.Usage.OutputTokens)
				} else {
					require.Empty(t, got.turns)
				}
			case <-timeoutCtx.Done():
				t.Fatal(timeoutCtx.Err())
			}
		})
	}
}

var _ io.ReadCloser = (*bridgeMeteredPreemptBody)(nil)
