package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const bridgeHistoryTestReadLimit = 8 << 20

type bridgeHistoryTestOptions struct {
	budgetBytes  int64
	makeHooks    func(*OpenAIGatewayService, *gin.Context, *httputil.BodyMemoryBudget) *OpenAIWSIngressHooks
	retry        bool
	prewarmProbe bool
	upstreamErr  error
}

type bridgeHistoryTestObservation struct {
	bodies        [][]byte
	events        [][]byte
	allEvents     [][]byte
	beforeTurn    map[int]int64
	beforeForward map[int]int64
	err           error
	clientErr     error
	retryBody     []byte
	after         httputil.BodyMemoryBudgetSnapshot
}

// Exercise the actual bridge loop with the handler's existing budget/source-owner
// contract. The server publishes its result only after all owned memory is
// released; assertions run on the test goroutine.
func runBudgetedBridgeHistory(t *testing.T, frames []string, responses []*http.Response, opts bridgeHistoryTestOptions) bridgeHistoryTestObservation {
	t.Helper()
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.Enabled = false
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	cfg.Gateway.MaxLineSize = bridgeHistoryTestReadLimit
	cfg.Gateway.OpenAIWS.Enabled = true
	cfg.Gateway.OpenAIWS.APIKeyEnabled = true
	cfg.Gateway.OpenAIWS.OAuthEnabled = true
	cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
	cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
	cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 15
	cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 15
	cfg.Gateway.OpenAIWS.ClientReadLimitBytes = bridgeHistoryTestReadLimit
	budget := httputil.NewBodyMemoryBudget(opts.budgetBytes)
	upstream := &httpUpstreamRecorder{responses: responses, err: opts.upstreamErr}
	svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream, cache: &stubGatewayCache{},
		openaiWSResolver: NewOpenAIWSProtocolResolver(cfg), toolCorrector: NewCodexToolCorrector()}
	account := &Account{ID: 9011, Name: "bridge-history", Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "test-key"},
		Extra:       map[string]any{"openai_apikey_responses_websockets_v2_mode": OpenAIWSIngressModeHTTPBridge},
		Concurrency: 1, Status: StatusActive, Schedulable: true}
	done := make(chan bridgeHistoryTestObservation, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		observation := bridgeHistoryTestObservation{beforeTurn: make(map[int]int64), beforeForward: make(map[int]int64)}
		defer func() {
			observation.bodies = upstream.bodies
			observation.after = budget.Snapshot()
			done <- observation
		}()
		ctx, release := httputil.WithRequestBodyMemoryBudget(r.Context(), budget)
		defer release()
		ctx, releaseWS, err := httputil.BeginWSRequestBodyMemory(ctx, bridgeHistoryTestReadLimit)
		if err != nil {
			observation.err = err
			return
		}
		defer releaseWS()
		conn, err := coderws.Accept(w, r, nil)
		if err != nil {
			observation.err = err
			return
		}
		defer func() { _ = conn.CloseNow() }()
		conn.SetReadLimit(bridgeHistoryTestReadLimit)
		_, first, source, err := ReadOpenAIWSClientMessageWithBodyMemory(ctx, ctx, bridgeHistoryTestReadLimit,
			conn, 15*time.Second, coderws.StatusGoingAway, "test first frame timeout")
		defer source.Drop()
		if err != nil {
			observation.err = err
			return
		}
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = r.Clone(ctx)
		defer ReleaseOpenAIWSHTTPBridgeToolMemory(c)
		hooks := &OpenAIWSIngressHooks{}
		if opts.makeHooks != nil {
			hooks = opts.makeHooks(svc, c, budget)
		}
		beforeTurn, beforeForward := hooks.BeforeTurn, hooks.BeforeForward
		hooks.BeforeTurn = func(turn int) error {
			observation.beforeTurn[turn] = budget.Snapshot().WSUsed
			if beforeTurn != nil {
				return beforeTurn(turn)
			}
			return nil
		}
		hooks.BeforeForward = func(turn int, payload []byte, model string) error {
			observation.beforeForward[turn] = budget.Snapshot().WSUsed
			if beforeForward != nil {
				return beforeForward(turn, payload, model)
			}
			return nil
		}
		observation.err = svc.ProxyResponsesWebSocketFromClient(httputil.WithWSBodyMemorySource(ctx, source),
			c, conn, account, "test-key", first, hooks)
		// Consume any retry owner exactly once, even when a test deliberately
		// does not execute the retry. The optional replacement uses that same owner.
		retry, owner, retryCurrentTurn := TakeOpenAIWSCurrentTurnRetryBody(observation.err)
		defer owner.Drop()
		if retryCurrentTurn {
			observation.retryBody = append([]byte(nil), retry...)
		}
		if opts.retry && retryCurrentTurn && len(retry) > 0 {
			next := *account
			next.ID++
			observation.err = svc.ProxyResponsesWebSocketFromClient(httputil.WithWSBodyMemorySource(ctx, owner),
				c, conn, &next, "test-key", retry, nil)
			_, nextOwner, _ := TakeOpenAIWSCurrentTurnRetryBody(observation.err)
			nextOwner.Drop()
		}
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	client, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	require.NoError(t, err)
	defer func() { _ = client.CloseNow() }()
	client.SetReadLimit(bridgeHistoryTestReadLimit)
	var events, allEvents [][]byte
	var clientErr error
conversation:
	for _, frame := range frames {
		if opts.prewarmProbe && len(events) > 0 {
			frame = strings.ReplaceAll(frame, "resp_fixture_previous", gjson.GetBytes(events[len(events)-1], "response.id").String())
		}
		if clientErr = client.Write(ctx, coderws.MessageText, []byte(frame)); clientErr != nil {
			break
		}
		for {
			var event []byte
			_, event, clientErr = client.Read(ctx)
			if clientErr != nil {
				break conversation
			}
			typ := gjson.GetBytes(event, "type").String()
			if opts.prewarmProbe {
				allEvents = append(allEvents, event)
			}
			if isOpenAIWSTerminalEvent(typ) || typ == "error" {
				events = append(events, event)
				if typ == "error" {
					break conversation
				}
				break
			}
		}
	}
	if clientErr == nil {
		_ = client.Close(coderws.StatusNormalClosure, "done")
	}
	select {
	case observation := <-done:
		observation.events, observation.allEvents, observation.clientErr = events, allEvents, clientErr
		return observation
	case <-ctx.Done():
		t.Fatal("budgeted bridge conversation did not finish")
		return bridgeHistoryTestObservation{}
	}
}

func bridgeHistoryTestResponses(streams ...string) []*http.Response {
	responses := make([]*http.Response, 0, len(streams))
	for _, stream := range streams {
		responses = append(responses, &http.Response{StatusCode: http.StatusOK,
			Header: http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:   io.NopCloser(strings.NewReader(stream))})
	}
	return responses
}

func bridgeHistoryTestFrame(previousID, text string) string {
	previous := ""
	if previousID != "" {
		previous = fmt.Sprintf(`"previous_response_id":%q,`, previousID)
	}
	return fmt.Sprintf(`{"type":"response.create","model":"gpt-5.1","store":false,%s"input":[{"type":"message","role":"user","content":%q}]}`, previous, text)
}

func bridgeHistoryTestMessage(id, text string) string {
	return fmt.Sprintf(`{"type":"message","id":%q,"role":"assistant","content":[{"type":"output_text","text":%q}]}`, id, text)
}

func requireBridgeHistoryTestReleased(t *testing.T, observation bridgeHistoryTestObservation) {
	t.Helper()
	require.Zero(t, observation.after.Used, "all test-owned resources returned to the budget")
	require.Zero(t, observation.after.WSUsed)
}

func TestOpenAIWSHTTPBridgeReleasesIndependentHistoryBeforeForward(t *testing.T) {
	const extra = 1 << 20
	const initial = "old-unique-output"
	run := func(dependent bool, large bool) bridgeHistoryTestObservation {
		text := initial
		if large {
			text += strings.Repeat("x", extra)
		}
		previous := ""
		if dependent {
			previous = "resp_first"
		}
		frames := []string{
			bridgeHistoryTestFrame("", "first-only-input"),
			bridgeHistoryTestFrame(previous, "second-only-input"),
			bridgeHistoryTestFrame("resp_second", "third-only-input"),
		}
		o := runBudgetedBridgeHistory(t, frames, bridgeHistoryTestResponses(
			bridgeReplayCompleted("resp_first", "["+bridgeHistoryTestMessage("msg_first", text)+"]"),
			bridgeReplayCompleted("resp_second", "["+bridgeHistoryTestMessage("msg_second", "second-only-output")+"]"),
			bridgeReplayCompleted("resp_third", "[]"),
		), bridgeHistoryTestOptions{budgetBytes: 256 << 20})
		require.NoError(t, o.err)
		require.NoError(t, o.clientErr)
		require.Len(t, o.events, 3)
		require.Len(t, o.bodies, 3)
		for i, id := range []string{"resp_first", "resp_second", "resp_third"} {
			require.Equal(t, "response.completed", gjson.GetBytes(o.events[i], "type").String())
			require.Equal(t, id, gjson.GetBytes(o.events[i], "response.id").String())
		}
		require.Contains(t, o.beforeTurn, 2)
		require.Contains(t, o.beforeForward, 2)
		requireBridgeHistoryTestReleased(t, o)
		for _, b := range o.bodies {
			require.False(t, gjson.GetBytes(b, "previous_response_id").Exists())
		}
		second, third := string(o.bodies[1]), string(o.bodies[2])
		require.Contains(t, second, "second-only-input")
		require.Contains(t, third, "third-only-input")
		require.Contains(t, third, "second-only-input")
		require.Contains(t, third, "second-only-output")
		if dependent {
			require.True(t, strings.Contains(second, text), "dependent second turn includes first output")
			require.True(t, strings.Contains(third, text), "dependent third turn includes first output")
		} else {
			require.NotContains(t, second, initial)
			require.NotContains(t, second, "first-only-input")
			require.NotContains(t, third, initial)
			require.NotContains(t, third, "first-only-input")
		}
		return o
	}
	small := run(false, false)
	large := run(false, true)
	require.GreaterOrEqual(t, large.beforeTurn[2]-small.beforeTurn[2], int64(extra),
		"the distinct large output must be held by old history before the independent turn's decision")
	dependentSmall := run(true, false)
	dependentLarge := run(true, true)
	require.GreaterOrEqual(t, dependentLarge.beforeForward[2]-dependentSmall.beforeForward[2], int64(extra),
		"an actual dependent turn must still retain the history it needs")
	// All fixture health and old-behavior preconditions are outside this
	// subtest: RED must report precisely this behavioral assertion failed,
	// not merely an unrelated failure of the parent conversation fixture.
	t.Run("independent_history_released", func(t *testing.T) {
		diff := large.beforeForward[2] - small.beforeForward[2]
		require.Less(t, diff, int64(extra/4), "old output must no longer be charged by the independent turn")
		require.Greater(t, diff, -int64(extra/4))
	})
}

func TestOpenAIWSHTTPBridgeCompactionHistory(t *testing.T) {
	const prev = `{"type":"message","role":"user","content":"compaction_trigger"}`
	const trigger = `{"type":"compaction_trigger"}`
	const update = `{"type":"configuration_update","reasoning":{"effort":"high"}}`
	const summary = `{"type":"compaction_summary","encrypted_content":"opaque"}`
	for _, tc := range []struct {
		name, output, want string
	}{
		{"no_result", "[]", "[" + prev + "]"},
		{"missing_cipher", `[{"type":"compaction"}]`, `[` + prev + `,{"type":"compaction"}]`},
		{"summary_and_update", "[" + summary + "," + update + "]", "[" + summary + "," + update + "]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := bridgeHistoryTestFrame("", "compaction_trigger")
			cmd := `{"type":"response.create","model":"gpt-5.1","store":false,"previous_response_id":"resp_first","input":[` + trigger + `]}`
			o := runBudgetedBridgeHistory(t, []string{first, cmd, bridgeHistoryTestFrame("resp_compact", "next")},
				bridgeHistoryTestResponses(bridgeReplayCompleted("resp_first", "[]"), bridgeReplayCompleted("resp_compact", tc.output), bridgeReplayCompleted("resp_next", "[]")),
				bridgeHistoryTestOptions{budgetBytes: 64 << 20})
			requireBridgeHistoryCompleted(t, o, "resp_first", "resp_compact", "resp_next")
			require.Len(t, o.bodies, 3)
			require.Equal(t, "compaction_trigger", gjson.GetBytes(o.bodies[1], "input.1.type").String())
			want := strings.TrimSuffix(tc.want, "]") + `,{"type":"message","role":"user","content":"next"}]`
			require.JSONEq(t, want, gjson.GetBytes(o.bodies[2], "input").Raw)
			requireBridgeHistoryTestReleased(t, o)
		})
	}
}
