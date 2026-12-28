package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func requireBridgeHistoryCompleted(t *testing.T, o bridgeHistoryTestObservation, ids ...string) {
	t.Helper()
	require.Len(t, o.events, len(ids))
	for i, id := range ids {
		require.Equal(t, "response.completed", gjson.GetBytes(o.events[i], "type").String())
		require.Equal(t, id, gjson.GetBytes(o.events[i], "response.id").String())
	}
}

func TestOpenAIWSHTTPBridgeHistoryLineagePreservesResetAndDependency(t *testing.T) {
	const stale = "known-invalid-lineage"
	first := `{"type":"response.create","model":"gpt-5.1","store":false,"prompt_cache_key":"lineage-fixture","input":[{"type":"message","role":"user","content":"lineage-first-input"}]}`
	invalid := `{"type":"compaction","id":"cmp_old","encrypted_content":"known-invalid-lineage"}`
	firstOutput := "[" + invalid + "," + bridgeHistoryTestMessage("msg_first", "lineage-first-output") + "]"
	for _, dependent := range []bool{false, true} {
		name := "independent"
		previous := ""
		if dependent {
			name = "dependent"
			previous = `"previous_response_id":"resp_first",`
		}
		t.Run(name, func(t *testing.T) {
			second := `{"type":"response.create","model":"gpt-5.1","store":false,` + previous +
				`"input":[{"type":"compaction","id":"cmp_current","encrypted_content":"known-invalid-lineage"},{"type":"reasoning","encrypted_content":"fresh-lineage-cipher","summary":[]},{"type":"message","role":"user","content":"lineage-current"}]}`
			var session string
			var recorded bool
			o := runBudgetedBridgeHistory(t, []string{first, second, bridgeHistoryTestFrame("resp_second", "lineage-next")},
				bridgeHistoryTestResponses(
					bridgeReplayCompleted("resp_first", firstOutput),
					bridgeReplayCompleted("resp_second", "["+bridgeHistoryTestMessage("msg_second", "lineage-current-output")+"]"),
					bridgeReplayCompleted("resp_next", "[]"),
				), bridgeHistoryTestOptions{budgetBytes: 64 << 20, makeHooks: func(s *OpenAIGatewayService, c *gin.Context, _ *httputil.BodyMemoryBudget) *OpenAIWSIngressHooks {
					return &OpenAIWSIngressHooks{AfterTurn: func(turn int, _ *OpenAIForwardResult, _ error) {
						if turn == 1 {
							session = c.GetString(openAIWSIngressSessionHashContextKey)
							groupID := getOpenAIGroupIDFromContext(c)
							digest := openAIEncryptedContentDigest(stale)
							s.getOpenAIWSStateStore().MarkSessionInvalidEncryptedContent(groupID, "sess:9011:"+session, []string{digest}, s.openAIWSSessionStickyTTL())
							_, recorded = s.getOpenAIWSStateStore().GetSessionInvalidEncryptedContentDigests(groupID, "sess:9011:"+session)[digest]
						}
					}}
				}})
			require.NoError(t, o.err)
			require.NoError(t, o.clientErr)
			require.NotEmpty(t, session)
			require.True(t, recorded)
			requireBridgeHistoryCompleted(t, o, "resp_first", "resp_second", "resp_next")
			require.Len(t, o.bodies, 3)
			for _, body := range o.bodies[1:] {
				input := gjson.GetBytes(body, "input").Raw
				require.NotContains(t, input, stale)
				require.Contains(t, input, "fresh-lineage-cipher")
				require.Contains(t, input, "lineage-current")
				if dependent {
					require.Contains(t, input, "lineage-first-input")
					require.Contains(t, input, "lineage-first-output")
				} else {
					require.NotContains(t, input, "lineage-first-input")
					require.NotContains(t, input, "lineage-first-output")
				}
			}
			require.Contains(t, string(o.bodies[2]), "lineage-current-output")
			require.Contains(t, string(o.bodies[2]), "lineage-next")
			requireBridgeHistoryTestReleased(t, o)
		})
	}
}

// Establish the capacity ordering with the real replay owners and helpers before
// constraining the live bridge. The fixed margin admits stripping at half that
// margin, but not coverage before release. No estimated RSS or cost is used.
func requireBridgeHistoryStripBeforeCoverageWindow(t *testing.T, items []string, payload []byte, invalid map[string]struct{}, margin int64) {
	t.Helper()
	budget := httputil.NewBodyMemoryBudget(64 << 20)
	defer func() {
		require.Zero(t, budget.Snapshot().Used, "isolated capacity probe refunds all owners")
		require.Zero(t, budget.Snapshot().WSUsed)
	}()
	ctx, release := httputil.WithRequestBodyMemoryBudget(context.Background(), budget)
	defer release()
	ctx, releaseWS, err := httputil.BeginWSRequestBodyMemory(ctx, bridgeHistoryTestReadLimit)
	require.NoError(t, err)
	defer releaseWS()
	history, err := newWSMemoryReplay(ctx, len(items), true)
	require.NoError(t, err)
	defer history.drop()
	for _, raw := range items {
		body, owner, copyErr := httputil.CloneWSBody(ctx, []byte(raw))
		require.NoError(t, copyErr)
		history.appendView(body, owner)
		owner.Drop()
	}
	baseline := budget.Snapshot().WSUsed
	require.True(t, budget.SetLimit(2*(baseline+margin)))
	_, err = AnalyzeWSBodyToolCoverage(ctx, payload)
	require.ErrorIs(t, err, httputil.ErrRequestBodyMemoryBudget, "coverage first exceeds the remaining margin")
	require.Equal(t, baseline, budget.Snapshot().WSUsed, "failed coverage refunds its temporary owners")

	require.True(t, budget.SetLimit(2*(baseline+margin/2)))
	_, owner, stripped, err := stripWSMemoryInvalidFrame(ctx, payload, invalid)
	defer owner.Drop()
	require.NoError(t, err)
	require.Zero(t, stripped, "the constrained turn has no current invalid encrypted item")
	next, err := stripWSMemoryReplay(ctx, history, invalid)
	require.NoError(t, err)
	defer next.drop()
	history.drop()
	require.Empty(t, next.items)
	cleaned := budget.Snapshot().WSUsed
	released := baseline - cleaned
	require.Greater(t, released, int64(0))

	require.True(t, budget.SetLimit(2*(baseline+margin-1)))
	coverage, err := AnalyzeWSBodyToolCoverage(ctx, payload)
	require.NoError(t, err, "coverage fits strictly below the post-cleanup margin plus released history")
	require.True(t, coverage.HasFunctionCallOutput)
	require.True(t, coverage.ContextCoversAllCallIDs)
	require.Equal(t, cleaned, budget.Snapshot().WSUsed)
	t.Logf("WS cleanup ordering: stripping fits in %d bytes, pre-cleanup coverage exceeds %d bytes, cleanup returns %d bytes, post-cleanup coverage fits below %d bytes",
		margin/2, margin, released, margin+released)
}

func TestOpenAIWSHTTPBridgeHistoryDependentCleanupPrecedesCoverage(t *testing.T) {
	const margin int64 = 256 << 10
	cipher := strings.Repeat("x", 8<<10)
	// Use separately owned items: large aggregate reclaim, but small
	// per-item strip peak. The reclaimed headroom also covers the later
	// ordinary compatibility/forwarding passes in the live fixture.
	const count = 256
	items := make([]string, count)
	for i := range items {
		items[i] = fmt.Sprintf(`{"type":"compaction","id":"cmp_%d","encrypted_content":%q}`, i, cipher)
	}
	// Each ID contains a real escaped character (not merely an alternative
	// spelling of an ASCII rune), so JSON re-encoding retains the escape.
	// Accumulated coverage materialization exceeds the constrained margin.
	tools := make([]string, 0, 64)
	for i := 0; i < 32; i++ {
		id := fmt.Sprintf("call_%d\\fixture", i)
		tools = append(tools,
			fmt.Sprintf(`{"type":"function_call","call_id":%q,"name":"inspect","arguments":"{}"}`, id),
			fmt.Sprintf(`{"type":"function_call_output","call_id":%q,"output":"ok"}`, id))
	}
	second := `{"type":"response.create","model":"gpt-5.1","store":false,"previous_response_id":"resp_first","input":[` + strings.Join(tools, ",") + "]}"
	digest := openAIEncryptedContentDigest(cipher)
	requireBridgeHistoryStripBeforeCoverageWindow(t, items, []byte(second), map[string]struct{}{digest: {}}, margin)

	first := `{"type":"response.create","model":"gpt-5.1","store":false,"prompt_cache_key":"capacity-lineage-fixture","input":[{"type":"message","role":"user","content":"lineage-keep-first"}]}`
	var constrained, recorded bool
	var beforeConstraint int64
	o := runBudgetedBridgeHistory(t, []string{first, second}, bridgeHistoryTestResponses(
		bridgeReplayCompleted("resp_first", "["+strings.Join(items, ",")+"]"),
		bridgeReplayCompleted("resp_second", "[]"),
	), bridgeHistoryTestOptions{budgetBytes: 64 << 20, makeHooks: func(s *OpenAIGatewayService, c *gin.Context, budget *httputil.BodyMemoryBudget) *OpenAIWSIngressHooks {
		return &OpenAIWSIngressHooks{
			AfterTurn: func(turn int, _ *OpenAIForwardResult, _ error) {
				if turn == 1 {
					session := c.GetString(openAIWSIngressSessionHashContextKey)
					groupID := getOpenAIGroupIDFromContext(c)
					s.getOpenAIWSStateStore().MarkSessionInvalidEncryptedContent(groupID, "sess:9011:"+session, []string{digest}, s.openAIWSSessionStickyTTL())
					_, recorded = s.getOpenAIWSStateStore().GetSessionInvalidEncryptedContentDigests(groupID, "sess:9011:"+session)[digest]
				}
			},
			BeforeTurn: func(turn int) error {
				if turn == 2 {
					beforeConstraint = budget.Snapshot().WSUsed
					constrained = budget.SetLimit(2 * (beforeConstraint + margin))
				}
				return nil
			},
		}
	}})
	require.NoError(t, o.err)
	require.NoError(t, o.clientErr)
	require.True(t, recorded)
	require.True(t, constrained)
	require.GreaterOrEqual(t, beforeConstraint, int64(count*len(cipher)), "live history actually owns the old output bodies")
	require.Zero(t, o.after.WSDenied, "the actual old ordering avoids budget denial at this margin")
	requireBridgeHistoryCompleted(t, o, "resp_first", "resp_second")
	require.Len(t, o.bodies, 2)
	input := gjson.GetBytes(o.bodies[1], "input")
	require.NotContains(t, input.Raw, cipher)
	require.Contains(t, input.Raw, "lineage-keep-first")
	for i := 0; i < 32; i++ {
		id := fmt.Sprintf("call_%d\\fixture", i)
		foundCall, foundOutput := false, false
		for _, item := range input.Array() {
			if item.Get("call_id").String() != id {
				continue
			}
			foundCall = foundCall || item.Get("type").String() == "function_call"
			foundOutput = foundOutput || item.Get("type").String() == "function_call_output"
		}
		require.True(t, foundCall, "dependent call context %s retained", id)
		require.True(t, foundOutput, "dependent call output %s retained", id)
	}
	requireBridgeHistoryTestReleased(t, o)
}

func TestOpenAIWSHTTPBridgeHistoryResetWithoutBudget(t *testing.T) {
	o := runBudgetedBridgeHistory(t, []string{
		bridgeHistoryTestFrame("", "unbudgeted-first-input"),
		bridgeHistoryTestFrame("", "unbudgeted-reset-input"),
		bridgeHistoryTestFrame("resp_reset", "unbudgeted-next-input"),
	}, bridgeHistoryTestResponses(
		bridgeReplayCompleted("resp_first", "["+bridgeHistoryTestMessage("msg_first", "unbudgeted-first-output")+"]"),
		bridgeReplayCompleted("resp_reset", "["+bridgeHistoryTestMessage("msg_reset", "unbudgeted-reset-output")+"]"),
		bridgeReplayCompleted("resp_next", "[]"),
	), bridgeHistoryTestOptions{})
	require.NoError(t, o.err)
	require.NoError(t, o.clientErr)
	requireBridgeHistoryCompleted(t, o, "resp_first", "resp_reset", "resp_next")
	require.Len(t, o.bodies, 3)
	for _, body := range o.bodies[1:] {
		require.NotContains(t, string(body), "unbudgeted-first")
		require.Contains(t, string(body), "unbudgeted-reset-input")
	}
	require.Contains(t, string(o.bodies[2]), "unbudgeted-reset-output")
	require.Contains(t, string(o.bodies[2]), "unbudgeted-next-input")
	require.Zero(t, o.after.Limit)
	require.Zero(t, o.after.WSDenied)
	requireBridgeHistoryTestReleased(t, o)
}

func TestOpenAIWSHTTPBridgeHistoryIndependentLaterTurnRetriesOnlyCurrent(t *testing.T) {
	responses := bridgeHistoryTestResponses(
		bridgeReplayCompleted("resp_first", "["+bridgeHistoryTestMessage("msg_first", "retry-first-output")+"]"),
		bridgeReplayCompleted("resp_second", "["+bridgeHistoryTestMessage("msg_second", "retry-current-output")+"]"),
		bridgeReplayCompleted("resp_third", "[]"),
	)
	responses = []*http.Response{responses[0], {
		StatusCode: http.StatusTooManyRequests,
		Header:     http.Header{"Retry-After": []string{"60"}},
		Body:       io.NopCloser(strings.NewReader(`{"error":{"type":"usage_limit_reached","message":"The usage limit has been reached"}}`)),
	}, responses[1], responses[2]}
	var failedTurn error
	o := runBudgetedBridgeHistory(t, []string{
		bridgeHistoryTestFrame("", "retry-first-input"),
		bridgeHistoryTestFrame("", "retry-current-input"),
		bridgeHistoryTestFrame("resp_second", "retry-next-input"),
	}, responses, bridgeHistoryTestOptions{budgetBytes: 64 << 20, retry: true, makeHooks: func(_ *OpenAIGatewayService, _ *gin.Context, _ *httputil.BodyMemoryBudget) *OpenAIWSIngressHooks {
		return &OpenAIWSIngressHooks{AfterTurn: func(turn int, _ *OpenAIForwardResult, err error) {
			if turn == 2 {
				failedTurn = err
			}
		}}
	}})
	require.NoError(t, o.err)
	require.NoError(t, o.clientErr)
	var failover *UpstreamFailoverError
	require.ErrorAs(t, failedTurn, &failover)
	requireBridgeHistoryCompleted(t, o, "resp_first", "resp_second", "resp_third")
	require.Len(t, o.bodies, 4)
	require.NotEmpty(t, o.retryBody)
	for _, body := range [][]byte{o.bodies[1], o.retryBody, o.bodies[2], o.bodies[3]} {
		require.NotContains(t, string(body), "retry-first")
		require.Contains(t, string(body), "retry-current-input")
	}
	require.Contains(t, string(o.bodies[0]), "retry-first-input")
	require.JSONEq(t, gjson.GetBytes(o.bodies[1], "input").Raw, gjson.GetBytes(o.bodies[2], "input").Raw)
	require.Contains(t, string(o.bodies[3]), "retry-current-output")
	require.Contains(t, string(o.bodies[3]), "retry-next-input")
	requireBridgeHistoryTestReleased(t, o)
}

func TestOpenAIWSHTTPBridgeHistoryReleasedBeforeForwardAbort(t *testing.T) {
	rejected := errors.New("fixture before-forward rejected")
	var afterTurns []int
	o := runBudgetedBridgeHistory(t, []string{
		bridgeHistoryTestFrame("", "abort-first-input"),
		bridgeHistoryTestFrame("", "abort-current-input"),
		bridgeHistoryTestFrame("", "abort-never-sent"),
	}, bridgeHistoryTestResponses(
		bridgeReplayCompleted("resp_first", "["+bridgeHistoryTestMessage("msg_first", "abort-old-output")+"]"),
		bridgeReplayCompleted("resp_unexpected", "[]"),
	), bridgeHistoryTestOptions{budgetBytes: 64 << 20, makeHooks: func(_ *OpenAIGatewayService, _ *gin.Context, _ *httputil.BodyMemoryBudget) *OpenAIWSIngressHooks {
		return &OpenAIWSIngressHooks{
			BeforeForward: func(turn int, _ []byte, _ string) error {
				if turn == 2 {
					return rejected
				}
				return nil
			},
			AfterTurn: func(turn int, _ *OpenAIForwardResult, _ error) {
				afterTurns = append(afterTurns, turn)
			},
		}
	}})
	require.ErrorIs(t, o.err, rejected)
	require.Error(t, o.clientErr)
	requireBridgeHistoryCompleted(t, o, "resp_first")
	require.Len(t, o.bodies, 1)
	require.Equal(t, []int{1}, afterTurns)
	require.Contains(t, o.beforeForward, 2)
	require.NotContains(t, o.beforeTurn, 3)
	require.Empty(t, o.retryBody)
	requireBridgeHistoryTestReleased(t, o)
}

type bridgeHistoryTestFirstRead struct {
	io.Reader
	once   sync.Once
	before func()
}

func (r *bridgeHistoryTestFirstRead) Read(p []byte) (int, error) {
	r.once.Do(r.before)
	return r.Reader.Read(p)
}

// The attempt is already sent and billed when its lifecycle events are staged.
// Losing the staging copy may cost the silent account switch, never the reply.
func TestOpenAIWSHTTPBridgeDeliversWhenFirstOutputCannotBeStaged(t *testing.T) {
	const created = "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_stage\"}}\n\n"
	const delta = "data: {\"type\":\"response.output_text.delta\",\"delta\":\"visible\"}\n\n"
	const overloaded = "data: {\"type\":\"response.failed\",\"response\":{\"id\":\"resp_stage\",\"status\":\"failed\",\"error\":{\"code\":\"server_is_overloaded\",\"message\":\"Our servers are currently overloaded. Please try again later.\"}}}\n\n"
	inProgress := fmt.Sprintf("data: {\"type\":\"response.in_progress\",\"response\":{\"id\":\"resp_stage\",\"instructions\":%q}}\n\n", strings.Repeat("i", 128<<10))
	succeeds := inProgress + delta + bridgeReplayCompleted("resp_stage", "[]")
	remembered := inProgress + delta + bridgeReplayCompleted("resp_stage", "["+bridgeHistoryTestMessage("msg_stage", "visible")+"]")
	delivered := []string{"response.created", "response.in_progress", "response.output_text.delta", "response.completed"}
	small := func(used int64) int64 { return 2 * (used + 8<<10) }
	none := func(int64) int64 { return 2 }
	for _, tc := range []struct {
		name   string
		limit  func(used int64) int64 // nil keeps the original budget
		staged string                 // handled before the limit applies
		rest   string
		want   []string
	}{
		// The list grows, but the large second event cannot be copied. The
		// connection then serves another turn that still knows this reply.
		{"clone", small, created, remembered, append(delivered[:4:4], "response.completed")},
		// The list cannot be allocated at all, or cannot grow past one event.
		{"grow", none, "", created + succeeds, delivered},
		{"grow_after_staged", none, created, succeeds, delivered},
		{"upstream_failure", small, created, inProgress + overloaded,
			[]string{"response.created", "response.in_progress", "response.failed"}},
		// With memory available the attempt still fails over unseen.
		{"quota_available", nil, created, inProgress + overloaded, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var budget *httputil.BodyMemoryBudget
			limited := tc.limit == nil
			responses := bridgeHistoryTestResponses(tc.staged + tc.rest)
			if tc.limit != nil {
				// Runs when the rest is first read: the request was sent, and the
				// blank line after a staged event is only taken once it is handled.
				rest := &bridgeHistoryTestFirstRead{Reader: strings.NewReader(tc.rest), before: func() {
					limited = budget.SetLimit(tc.limit(budget.Snapshot().WSUsed))
				}}
				responses[0].Body = io.NopCloser(io.MultiReader(strings.NewReader(tc.staged), rest))
			}
			var turns []int
			var turnErr error
			var usage OpenAIUsage
			var requestID, terminal string
			var metered bool
			frames, wantTurns := []string{bridgeHistoryTestFrame("", "stage-input")}, []int{1}
			if tc.name == "clone" {
				frames, wantTurns = append(frames, bridgeHistoryTestFrame("resp_stage", "stage-next")), []int{1, 2}
				responses = append(responses, bridgeHistoryTestResponses(bridgeReplayCompleted("resp_next", "[]"))...)
			}
			// prewarmProbe only makes the client record every event.
			o := runBudgetedBridgeHistory(t, frames, responses,
				bridgeHistoryTestOptions{budgetBytes: 64 << 20, prewarmProbe: true, makeHooks: func(_ *OpenAIGatewayService, _ *gin.Context, b *httputil.BodyMemoryBudget) *OpenAIWSIngressHooks {
					budget = b
					return &OpenAIWSIngressHooks{AfterTurn: func(turn int, result *OpenAIForwardResult, err error) {
						turns = append(turns, turn)
						if turn != 1 {
							return
						}
						turnErr = err
						if result != nil {
							usage, requestID, metered = result.Usage, result.RequestID, result.WSBridgeMeteredError
							terminal = result.UpstreamTerminalEvent
						}
						if tc.name == "clone" {
							b.SetLimit(64 << 20)
						}
					}}
				}})
			require.True(t, limited)
			require.Equal(t, wantTurns, turns)
			require.Len(t, o.bodies, len(wantTurns))
			requireBridgeHistoryTestReleased(t, o)
			var types []string
			for _, event := range o.allEvents {
				types = append(types, gjson.GetBytes(event, "type").String())
			}
			require.Equal(t, tc.want, types)
			var failover *UpstreamFailoverError
			if tc.limit == nil {
				require.ErrorAs(t, o.err, &failover)
				require.Zero(t, o.after.WSDenied)
				return
			}
			require.NoError(t, o.clientErr)
			require.NoError(t, turnErr)
			require.False(t, errors.As(o.err, &failover))
			require.Positive(t, o.after.WSDenied)
			require.Equal(t, "resp_stage", requestID)
			require.False(t, metered, "a delivered turn settles like any other")
			require.Equal(t, tc.want[min(3, len(tc.want)-1)], terminal)
			if tc.name == "upstream_failure" {
				last := string(o.allEvents[len(o.allEvents)-1])
				require.Contains(t, last, `"code":"server_error"`)
				require.NotContains(t, last, "server_is_overloaded")
				return
			}
			require.True(t, gjson.GetBytes(o.allEvents[1], "response.instructions").String() == strings.Repeat("i", 128<<10))
			require.Equal(t, "visible", gjson.GetBytes(o.allEvents[2], "delta").String())
			require.Equal(t, "resp_stage", gjson.GetBytes(o.allEvents[3], "response.id").String())
			require.EqualValues(t, 1, usage.InputTokens)
			require.EqualValues(t, 1, usage.OutputTokens)
			if tc.name == "clone" {
				require.NoError(t, o.err)
				for _, text := range []string{"stage-input", "visible", "stage-next"} {
					require.Contains(t, string(o.bodies[1]), text)
				}
			}
		})
	}
}

func TestOpenAIWSHTTPBridgeHistoryRealCapacityFailuresAfterTerminal(t *testing.T) {
	for _, phase := range []string{"collector", "combine"} {
		t.Run(phase, func(t *testing.T) {
			var budget *httputil.BodyMemoryBudget
			var constrained bool
			var limitUsed int64
			var afterTurns []int
			var historyErr, turnErr error
			var replayReady bool
			var usage OpenAIUsage
			var responseID, terminal string
			constrain := func() {
				limitUsed = budget.Snapshot().WSUsed
				constrained = budget.SetLimit(2 * limitUsed)
			}
			responses := bridgeHistoryTestResponses(
				bridgeReplayCompleted("resp_first", "["+bridgeHistoryTestMessage("msg_first", "capacity-old-output")+"]"),
				bridgeReplayCompleted("resp_second", "["+bridgeHistoryTestMessage("msg_second", strings.Repeat("z", 128<<10))+"]"),
				bridgeReplayCompleted("resp_unexpected", "[]"),
			)
			if phase == "collector" {
				// This runs only upon reading the actual upstream response body,
				// after the request construction/sending path has completed.
				// The collector's positive CloneWSBody reservation will fail.
				responses[1].Body = io.NopCloser(&bridgeHistoryTestFirstRead{Reader: responses[1].Body, before: constrain})
			}
			o := runBudgetedBridgeHistory(t, []string{
				bridgeHistoryTestFrame("", "capacity-first-input"),
				bridgeHistoryTestFrame("", "capacity-current-input"),
				bridgeHistoryTestFrame("resp_second", "capacity-never-sent"),
			}, responses, bridgeHistoryTestOptions{budgetBytes: 64 << 20, makeHooks: func(_ *OpenAIGatewayService, _ *gin.Context, b *httputil.BodyMemoryBudget) *OpenAIWSIngressHooks {
				budget = b
				return &OpenAIWSIngressHooks{AfterTurn: func(turn int, result *OpenAIForwardResult, err error) {
					afterTurns = append(afterTurns, turn)
					if turn != 2 {
						return
					}
					turnErr = err
					if result == nil {
						return
					}
					historyErr = result.wsHistoryMemoryErr
					replayReady = result.wsReplayMemory != nil && len(result.wsReplayMemory.items) > 0
					usage = result.Usage
					responseID = result.ResponseID
					terminal = result.UpstreamTerminalEvent
					if phase == "combine" {
						// The full, successfully collected replay is still owned.
						// Holding current replay does not charge again, but the new
						// combined header array's positive reservation must fail.
						constrain()
					}
				}}
			}})
			require.True(t, constrained)
			require.Positive(t, limitUsed)
			require.NoError(t, turnErr, "actual upstream terminal completed before history failure")
			if phase == "collector" {
				require.ErrorIs(t, historyErr, httputil.ErrRequestBodyMemoryBudget)
				require.False(t, replayReady)
			} else {
				require.NoError(t, historyErr)
				require.True(t, replayReady)
			}
			require.Equal(t, "resp_second", responseID)
			require.Equal(t, "response.completed", terminal)
			require.EqualValues(t, 1, usage.InputTokens)
			require.EqualValues(t, 1, usage.OutputTokens)
			require.Equal(t, []int{1, 2}, afterTurns)
			require.ErrorIs(t, o.err, httputil.ErrRequestBodyMemoryBudget)
			var closeErr *OpenAIWSClientCloseError
			require.ErrorAs(t, o.err, &closeErr)
			require.Equal(t, coderws.StatusTryAgainLater, closeErr.StatusCode())
			var failover *UpstreamFailoverError
			require.False(t, errors.As(o.err, &failover))
			require.Empty(t, o.retryBody)
			require.Error(t, o.clientErr)
			requireBridgeHistoryCompleted(t, o, "resp_first", "resp_second")
			require.Len(t, o.bodies, 2)
			require.NotContains(t, o.beforeTurn, 3)
			require.Positive(t, o.after.WSDenied)
			requireBridgeHistoryTestReleased(t, o)
		})
	}
}
