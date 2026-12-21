package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIWSHTTPBridgePrewarmWithoutInput(t *testing.T) {
	for _, tc := range []struct {
		name   string
		budget int64
		input  string
	}{
		{"missing_input_budgeted", 64 << 20, ""},
		{"empty_input_budgeted", 64 << 20, `,"input":[]`},
		{"missing_input_unbudgeted", 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var store OpenAIWSStateStore
			var beforeRequests, afterTurns []int
			var afterResults []*OpenAIForwardResult
			var afterErrors []error
			o := runBudgetedBridgeHistory(t, []string{
				`{"type":"response.create","model":"gpt-5.1","generate":false` + tc.input + `}`,
				bridgeHistoryTestFrame("resp_fixture_previous", "next-user-input"),
			}, bridgeHistoryTestResponses(
				bridgeReplayCompleted("resp_real", "[]"),
				bridgeReplayCompleted("resp_unexpected", "[]"),
			), bridgeHistoryTestOptions{budgetBytes: tc.budget, prewarmProbe: true,
				makeHooks: func(s *OpenAIGatewayService, _ *gin.Context, _ *httputil.BodyMemoryBudget) *OpenAIWSIngressHooks {
					store = s.getOpenAIWSStateStore()
					return &OpenAIWSIngressHooks{
						BeforeRequest: func(turn int, _ []byte, _ string) error {
							beforeRequests = append(beforeRequests, turn)
							return nil
						},
						AfterTurn: func(turn int, result *OpenAIForwardResult, err error) {
							afterTurns = append(afterTurns, turn)
							afterResults = append(afterResults, result)
							afterErrors = append(afterErrors, err)
						},
					}
				}})
			require.NoError(t, o.err)
			require.NoError(t, o.clientErr)
			require.Len(t, o.allEvents, 3)
			created, completed := o.allEvents[0], o.allEvents[1]
			require.Equal(t, "response.created", gjson.GetBytes(created, "type").String())
			require.Equal(t, "response.completed", gjson.GetBytes(completed, "type").String())
			id := gjson.GetBytes(completed, "response.id").String()
			require.True(t, strings.HasPrefix(id, "resp_"))
			require.Equal(t, id, gjson.GetBytes(created, "response.id").String())
			require.Equal(t, "gpt-5.1", gjson.GetBytes(completed, "response.model").String())
			require.Empty(t, gjson.GetBytes(completed, "response.output").Array())
			require.Equal(t, int64(0), gjson.GetBytes(completed, "response.usage.total_tokens").Int())
			require.Equal(t, "resp_real", gjson.GetBytes(o.allEvents[2], "response.id").String())
			require.Len(t, o.bodies, 1)
			require.Contains(t, string(o.bodies[0]), "next-user-input")
			require.False(t, gjson.GetBytes(o.bodies[0], "generate").Exists())
			require.False(t, gjson.GetBytes(o.bodies[0], "previous_response_id").Exists())
			bound, err := store.GetResponseAccount(context.Background(), 0, id)
			require.NoError(t, err)
			require.Zero(t, bound, "a local prewarm ID is not an upstream response")
			require.Equal(t, []int{2}, beforeRequests)
			require.Equal(t, []int{1, 2}, afterTurns)
			require.Nil(t, afterResults[0])
			require.NotNil(t, afterResults[1])
			require.NoError(t, afterErrors[0])
			require.NoError(t, afterErrors[1])
			require.NotContains(t, o.beforeTurn, 1)
			require.NotContains(t, o.beforeForward, 1)
			require.Contains(t, o.beforeTurn, 2)
			require.Contains(t, o.beforeForward, 2)
			requireBridgeHistoryTestReleased(t, o)
		})
	}
}

func TestOpenAIWSHTTPBridgePrewarmKeepsReplayAndTools(t *testing.T) {
	o := runBudgetedBridgeHistory(t, []string{
		`{"type":"response.create","model":"gpt-5.1","generate":false,"tools":[{"type":"custom","name":"exec"}],"input":[{"role":"user","content":"prewarm-context"}]}`,
		bridgeHistoryTestFrame("resp_fixture_previous", "run pwd"),
		`{"type":"response.create","model":"gpt-5.1","generate":false,"previous_response_id":"resp_fixture_previous","input":[{"type":"custom_tool_call_output","call_id":"call_exec","output":"ok"}]}`,
		bridgeHistoryTestFrame("resp_fixture_previous", "continue"),
	}, bridgeHistoryTestResponses(
		bridgeReplayCompleted("resp_first_real", `[{"type":"function_call","id":"fc_exec","call_id":"call_exec","name":"exec","arguments":"{\"input\":\"pwd\"}"}]`),
		bridgeReplayCompleted("resp_second_real", "[]"),
		bridgeReplayCompleted("resp_unexpected_1", "[]"),
		bridgeReplayCompleted("resp_unexpected_2", "[]"),
	), bridgeHistoryTestOptions{budgetBytes: 64 << 20, prewarmProbe: true})
	require.NoError(t, o.err)
	require.NoError(t, o.clientErr)
	require.Len(t, o.events, 4)
	require.Len(t, o.bodies, 2)
	require.Equal(t, "custom_tool_call", gjson.GetBytes(o.events[1], "response.output.0.type").String())
	firstInput := gjson.GetBytes(o.bodies[0], "input").Array()
	require.Len(t, firstInput, 2)
	require.Equal(t, "prewarm-context", firstInput[0].Get("content").String())
	require.Contains(t, firstInput[1].Raw, "run pwd")
	for _, body := range o.bodies {
		require.Equal(t, "function", gjson.GetBytes(body, "tools.0.type").String())
		require.Equal(t, "exec", gjson.GetBytes(body, "tools.0.name").String())
		require.False(t, gjson.GetBytes(body, "previous_response_id").Exists())
		require.False(t, gjson.GetBytes(body, "generate").Exists())
	}
	require.Contains(t, string(o.bodies[1]), "call_exec")
	require.Contains(t, string(o.bodies[1]), "continue")
	require.Equal(t, 1, strings.Count(string(o.bodies[1]), "prewarm-context"))
	requireBridgeHistoryTestReleased(t, o)
}

func TestOpenAIWSHTTPBridgeFirstRequestAfterLocalPrewarmFailover(t *testing.T) {
	responses := []*http.Response{
		{StatusCode: http.StatusBadGateway, Header: http.Header{"Content-Type": []string{"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{"error":{"message":"temporary upstream failure","type":"server_error"}}`))},
		bridgeHistoryTestResponses(bridgeReplayCompleted("resp_retried", "[]"))[0],
	}
	o := runBudgetedBridgeHistory(t, []string{
		`{"type":"response.create","model":"gpt-5.1","generate":false,"input":[{"role":"user","content":"warm-context"}]}`,
		bridgeHistoryTestFrame("resp_fixture_previous", "actual-generation"),
	}, responses, bridgeHistoryTestOptions{budgetBytes: 64 << 20, prewarmProbe: true, retry: true})
	require.NoError(t, o.err)
	require.NoError(t, o.clientErr)
	require.Len(t, o.events, 2)
	require.Equal(t, "resp_retried", gjson.GetBytes(o.events[1], "response.id").String())
	require.Len(t, o.bodies, 2)
	require.NotEmpty(t, o.retryBody)
	require.Contains(t, string(o.retryBody), "actual-generation")
	require.Contains(t, string(o.retryBody), "warm-context")
	require.False(t, gjson.GetBytes(o.retryBody, "previous_response_id").Exists())
	require.NotEqual(t, gjson.False, gjson.GetBytes(o.retryBody, "generate").Type)
	for _, body := range o.bodies {
		require.Equal(t, 1, strings.Count(string(body), "warm-context"))
		require.Equal(t, 1, strings.Count(string(body), "actual-generation"))
	}
	requireBridgeHistoryTestReleased(t, o)
}

func TestOpenAIWSHTTPBridgeNormalizesStandaloneCodexContext(t *testing.T) {
	for _, tc := range []struct{ name, item, want string }{
		{"agent", `{"type":"function_call_output","namespace":"agent","name":"terminal_info","output":"terminal context"}`, "<external_terminal_info>terminal context</external_terminal_info>"},
		{"browser", `{"type":"function_call_output","namespace":"agent","name":"browser_tabs","output":"<in-app-browser-context source=\"ambient-ui-state\">Browser fixture</in-app-browser-context>"}`, `<external_browser_tabs><in-app-browser-context source="ambient-ui-state">Browser fixture</in-app-browser-context></external_browser_tabs>`},
		{"automation", `{"type":"function_call_output","namespace":"codex_app","name":"automation_update","output":"<heartbeat><automation_id>fixture</automation_id></heartbeat>"}`, "<heartbeat><automation_id>fixture</automation_id></heartbeat>"},
		{"delegation", `{"type":"function_call_output","namespace":"codex_tui","name":"create_thread","output":"<codex_delegation><source_thread_id>t</source_thread_id><input>task</input></codex_delegation>"}`, "<codex_delegation><source_thread_id>t</source_thread_id><input>task</input></codex_delegation>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := runBudgetedBridgeHistory(t, []string{
				`{"type":"response.create","model":"gpt-5.1","input":[` + tc.item + `]}`,
				`{"type":"response.create","model":"gpt-5.1","previous_response_id":"resp_ctx","input":[{"type":"function_call_output","call_id":"call_ctx","output":"real result"},` + tc.item + `]}`,
			}, bridgeHistoryTestResponses(
				bridgeReplayCompleted("resp_ctx", `[{"type":"function_call","id":"fc_ctx","call_id":"call_ctx","name":"example","arguments":"{}"}]`),
				bridgeReplayCompleted("resp_next", "[]"),
			), bridgeHistoryTestOptions{budgetBytes: 64 << 20})
			require.NoError(t, o.err)
			require.NoError(t, o.clientErr)
			require.Len(t, o.bodies, 2)
			first := gjson.GetBytes(o.bodies[0], "input.0")
			require.Equal(t, "message", first.Get("type").String())
			require.Equal(t, "user", first.Get("role").String())
			require.Equal(t, tc.want, first.Get("content.0.text").String())
			second := gjson.GetBytes(o.bodies[1], "input").Array()
			require.Len(t, second, 4)
			require.Equal(t, "function_call", second[1].Get("type").String())
			require.Equal(t, "call_ctx", second[2].Get("call_id").String())
			require.Equal(t, "real result", second[2].Get("output").String())
			require.Equal(t, "message", second[3].Get("type").String())
			require.Equal(t, tc.want, second[3].Get("content.0.text").String())
			requireBridgeHistoryTestReleased(t, o)
		})
	}
}

func TestOpenAIWSHTTPBridgeEmptyInputIsNotPrewarm(t *testing.T) {
	for _, extra := range []string{"", `,"generate":true`, `,"generate":"false"`} {
		t.Run(extra, func(t *testing.T) {
			o := runBudgetedBridgeHistory(t, []string{
				`{"type":"response.create","model":"gpt-5.1","input":[]` + extra + `}`,
			}, bridgeHistoryTestResponses(bridgeReplayCompleted("resp_actual", "[]")), bridgeHistoryTestOptions{budgetBytes: 64 << 20})
			require.NoError(t, o.err)
			require.NoError(t, o.clientErr)
			require.Len(t, o.bodies, 1)
			require.Equal(t, "resp_actual", gjson.GetBytes(o.events[0], "response.id").String())
			requireBridgeHistoryTestReleased(t, o)
		})
	}
}

func TestOpenAIWSHTTPBridgePrewarmLaterFrameAdmission(t *testing.T) {
	admissionErr := errors.New("admission refused")
	o := runBudgetedBridgeHistory(t, []string{
		bridgeHistoryTestFrame("", "actual-first"),
		`{"type":"response.create","model":"gpt-5.1","generate":false,"previous_response_id":"resp_real","input":[{"role":"user","content":"rejected"}]}`,
	}, bridgeHistoryTestResponses(bridgeReplayCompleted("resp_real", "[]")), bridgeHistoryTestOptions{budgetBytes: 64 << 20,
		makeHooks: func(*OpenAIGatewayService, *gin.Context, *httputil.BodyMemoryBudget) *OpenAIWSIngressHooks {
			return &OpenAIWSIngressHooks{BeforeRequest: func(turn int, _ []byte, _ string) error {
				if turn == 2 {
					return admissionErr
				}
				return nil
			}}
		}})
	require.ErrorIs(t, o.err, admissionErr)
	require.Len(t, o.bodies, 1)
	require.Len(t, o.events, 1)
	requireBridgeHistoryTestReleased(t, o)
}

func TestOpenAIWSHTTPBridgePrewarmFirstTransportFailureReplaysRealFrame(t *testing.T) {
	o := runBudgetedBridgeHistory(t, []string{
		`{"type":"response.create","model":"gpt-5.1","generate":false,"input":[{"role":"user","content":"warm-context"}]}`,
		bridgeHistoryTestFrame("resp_fixture_previous", "actual-generation"),
	}, nil, bridgeHistoryTestOptions{budgetBytes: 64 << 20, prewarmProbe: true,
		makeHooks: func(s *OpenAIGatewayService, _ *gin.Context, _ *httputil.BodyMemoryBudget) *OpenAIWSIngressHooks {
			s.httpUpstream.(*httpUpstreamRecorder).err = io.ErrUnexpectedEOF
			return &OpenAIWSIngressHooks{}
		}})
	// The fixture normally installs hooks even when a test does not need
	// callbacks; the two real-path assertions are the one local terminal and
	// the complete current-turn retry payload.
	var failover *UpstreamFailoverError
	require.ErrorAs(t, o.err, &failover)
	require.Len(t, o.events, 1)
	require.Len(t, o.bodies, 1)
	require.Contains(t, string(o.retryBody), "actual-generation")
	require.Contains(t, string(o.retryBody), "warm-context")
	require.False(t, gjson.GetBytes(o.retryBody, "previous_response_id").Exists())
	requireBridgeHistoryTestReleased(t, o)
}
