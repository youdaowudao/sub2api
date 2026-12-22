package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const wsExpReadLimit = 8 << 20

type wsExpCall struct {
	header http.Header
	length int64
	body   []byte
}

// wsExpReply scripts one upstream attempt. handle, when set, replaces the
// default "read the whole body, close it, answer" behaviour.
type wsExpReply struct {
	status int
	stream string
	handle func(req *http.Request) ([]byte, error)
}

type wsExpUpstream struct {
	mu      sync.Mutex
	t       *testing.T
	replies []wsExpReply
	calls   []wsExpCall
	onCall  func(call int)
}

func (u *wsExpUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	u.mu.Lock()
	index := len(u.calls)
	u.calls = append(u.calls, wsExpCall{header: req.Header.Clone(), length: req.ContentLength})
	var reply wsExpReply
	if index < len(u.replies) {
		reply = u.replies[index]
	}
	u.mu.Unlock()

	var body []byte
	var err error
	if reply.handle != nil {
		body, err = reply.handle(req)
	} else {
		body, err = io.ReadAll(req.Body)
		_ = req.Body.Close()
		if err == nil {
			// A replay of the body must produce the same bytes.
			again, openErr := req.GetBody()
			if openErr != nil {
				err = openErr
			} else {
				second, readErr := io.ReadAll(again)
				_ = again.Close()
				if readErr != nil || string(second) != string(body) {
					u.t.Errorf("GetBody differs from Body: %v", readErr)
				}
			}
		}
	}
	u.mu.Lock()
	u.calls[index].body = body
	u.mu.Unlock()
	if u.onCall != nil {
		u.onCall(index)
	}
	if err != nil {
		return nil, err
	}
	status := reply.status
	if status == 0 {
		status = http.StatusOK
	}
	contentType := "text/event-stream"
	if status >= 400 {
		contentType = "application/json"
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{contentType}},
		Body: io.NopCloser(strings.NewReader(reply.stream))}, nil
}

func (u *wsExpUpstream) DoWithTLS(req *http.Request, proxyURL string, accountID int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, concurrency)
}

type wsExpTurn struct {
	Turn   int
	Billed bool
	Failed bool
	Model  string
	Effort string
	Input  int
	Output int
}

type wsExpRun struct {
	calls     []wsExpCall
	events    []string
	forwards  []int    // bytes reported to the billing reservation hook
	paths     []string // "full" or "seg", one per forwarded turn
	turns     []wsExpTurn
	retryBody string
	err       string
	peak      map[int]int64
	after     httputil.BodyMemoryBudgetSnapshot
}

type wsExpOptions struct {
	budgetBytes int64
	replies     []wsExpReply
	budget      *httputil.BodyMemoryBudget
	onCall      func(call int)
	// cancel is closed to make the client drop its socket mid-turn.
	cancel chan struct{}
}

func wsExpSetMode(t *testing.T, mode string) {
	t.Helper()
	saved := wsBridgeExperiment
	t.Cleanup(func() { wsBridgeExperiment = saved })
	wsBridgeExperiment = wsBridgeExperimentFlags{copyMode: mode}
}

func wsExpCompleted(id, output string) string {
	return fmt.Sprintf("data: {\"type\":\"response.completed\",\"response\":{\"id\":%q,\"output\":%s,\"usage\":{\"input_tokens\":3,\"output_tokens\":2}}}\n\n", id, output)
}

// runWSExp drives the real ingress entry point with the handler's budget and
// source-owner contract.
func runWSExp(t *testing.T, mode string, frames []string, opts wsExpOptions) wsExpRun {
	t.Helper()
	wsExpSetMode(t, mode)
	return runWSExpCurrentFlags(t, frames, opts)
}

func runWSExpCurrentFlags(t *testing.T, frames []string, opts wsExpOptions) wsExpRun {
	t.Helper()
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.Enabled = false
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	cfg.Gateway.MaxLineSize = wsExpReadLimit
	cfg.Gateway.OpenAIWS.Enabled = true
	cfg.Gateway.OpenAIWS.APIKeyEnabled = true
	cfg.Gateway.OpenAIWS.OAuthEnabled = true
	cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
	cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
	cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 15
	cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 15
	cfg.Gateway.OpenAIWS.ClientReadLimitBytes = wsExpReadLimit
	budget := opts.budget
	if budget == nil {
		size := opts.budgetBytes
		if size == 0 {
			size = 256 << 20
		}
		budget = httputil.NewBodyMemoryBudget(size)
	}
	upstream := &wsExpUpstream{t: t, replies: opts.replies, onCall: opts.onCall}
	svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream, cache: &stubGatewayCache{},
		openaiWSResolver: NewOpenAIWSProtocolResolver(cfg), toolCorrector: NewCodexToolCorrector()}
	account := &Account{ID: 9021, Name: "bridge-experiment", Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "test-key"},
		Extra:       map[string]any{"openai_apikey_responses_websockets_v2_mode": OpenAIWSIngressModeHTTPBridge},
		Concurrency: 1, Status: StatusActive, Schedulable: true}

	done := make(chan wsExpRun, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		run := wsExpRun{peak: map[int]int64{}}
		defer func() {
			run.calls = upstream.calls
			run.after = budget.Snapshot()
			done <- run
		}()
		ctx, release := httputil.WithRequestBodyMemoryBudget(r.Context(), budget)
		defer release()
		ctx, releaseWS, err := httputil.BeginWSRequestBodyMemory(ctx, wsExpReadLimit)
		if err != nil {
			run.err = err.Error()
			return
		}
		defer releaseWS()
		conn, err := coderws.Accept(w, r, nil)
		if err != nil {
			run.err = err.Error()
			return
		}
		defer func() { _ = conn.CloseNow() }()
		conn.SetReadLimit(wsExpReadLimit)
		_, first, source, err := ReadOpenAIWSClientMessageWithBodyMemory(ctx, ctx, wsExpReadLimit,
			conn, 15*time.Second, coderws.StatusGoingAway, "test first frame timeout")
		defer source.Drop()
		if err != nil {
			run.err = err.Error()
			return
		}
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = r.Clone(ctx)
		defer ReleaseOpenAIWSHTTPBridgeToolMemory(c)
		hooks := &OpenAIWSIngressHooks{
			BeforeTurn: func(int) error { budget.ResetWSPeak(); return nil },
			BeforeForward: func(_ int, payload []byte, _ string) error {
				run.forwards = append(run.forwards, len(payload))
				run.paths = append(run.paths, "full")
				return nil
			},
			BeforeForwardSized: func(_ int, skeleton []byte, bodyBytes int, _ string) error {
				require.Equal(t, "[]", gjson.GetBytes(skeleton, "input").Raw)
				run.forwards = append(run.forwards, bodyBytes)
				run.paths = append(run.paths, "seg")
				return nil
			},
			AfterTurn: func(turn int, result *OpenAIForwardResult, turnErr error) {
				run.peak[turn] = budget.WSPeak()
				record := wsExpTurn{Turn: turn, Failed: turnErr != nil}
				if result != nil {
					// Same rule as the handler's usage submission.
					record.Billed = turnErr == nil || result.WSBridgeMeteredError
					record.Model = result.Model
					record.Input, record.Output = result.Usage.InputTokens, result.Usage.OutputTokens
					if result.ReasoningEffort != nil {
						record.Effort = *result.ReasoningEffort
					}
				}
				run.turns = append(run.turns, record)
			},
		}
		proxyErr := svc.ProxyResponsesWebSocketFromClient(httputil.WithWSBodyMemorySource(ctx, source),
			c, conn, account, "test-key", first, hooks)
		retry, owner, retryCurrentTurn := TakeOpenAIWSCurrentTurnRetryBody(proxyErr)
		defer owner.Drop()
		if retryCurrentTurn && len(retry) > 0 {
			run.retryBody = string(retry)
			next := *account
			next.ID++
			proxyErr = svc.ProxyResponsesWebSocketFromClient(httputil.WithWSBodyMemorySource(ctx, owner),
				c, conn, &next, "test-key", retry, hooks)
			_, nextOwner, _ := TakeOpenAIWSCurrentTurnRetryBody(proxyErr)
			nextOwner.Drop()
		}
		if proxyErr != nil {
			run.err = proxyErr.Error()
		}
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	client, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	require.NoError(t, err)
	defer func() { _ = client.CloseNow() }()
	client.SetReadLimit(wsExpReadLimit)
	if opts.cancel != nil {
		stop := make(chan struct{})
		defer close(stop)
		go func() {
			select {
			case <-opts.cancel:
				_ = client.CloseNow()
			case <-stop:
			}
		}()
	}
	var events []string
	var clientErr error
conversation:
	for _, frame := range frames {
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
			events = append(events, typ+"|"+gjson.GetBytes(event, "response.id").String()+"|"+
				gjson.GetBytes(event, "response.output").Raw+"|"+gjson.GetBytes(event, "error.code").String())
			if typ == "error" {
				break conversation
			}
			if isOpenAIWSTerminalEvent(typ) {
				break
			}
		}
	}
	if clientErr == nil {
		_ = client.Close(coderws.StatusNormalClosure, "done")
	}
	select {
	case run := <-done:
		run.events = events
		return run
	case <-ctx.Done():
		t.Fatal("bridge conversation did not finish")
		return wsExpRun{}
	}
}

func requireWSExpEqual(t *testing.T, off, got wsExpRun) {
	t.Helper()
	require.Equal(t, off.err, got.err)
	require.Len(t, got.calls, len(off.calls))
	for i := range off.calls {
		require.Equal(t, string(off.calls[i].body), string(got.calls[i].body), "upstream body %d", i)
		require.Equal(t, off.calls[i].length, got.calls[i].length, "Content-Length %d", i)
		require.Equal(t, int64(len(got.calls[i].body)), got.calls[i].length, "declared length %d", i)
		require.Equal(t, off.calls[i].header, got.calls[i].header, "headers %d", i)
	}
	require.Equal(t, off.events, got.events)
	require.Equal(t, off.forwards, got.forwards)
	require.Equal(t, off.turns, got.turns)
	require.Equal(t, off.retryBody, got.retryBody)
	require.Zero(t, got.after.Used, "ledger must return to zero")
	require.Zero(t, got.after.WSUsed)
}

func wsExpFrame(previousID, extra, input string) string {
	previous := ""
	if previousID != "" {
		previous = fmt.Sprintf(`"previous_response_id":%q,`, previousID)
	}
	return fmt.Sprintf(`{"type":"response.create","model":"gpt-5.1","store":false,%s%s"input":%s}`, previous, extra, input)
}

func wsExpUser(text string) string {
	quoted, _ := json.Marshal(text)
	return `{"type":"message","role":"user","content":` + string(quoted) + `}`
}

const wsExpAssistant = `{"type":"message","id":"msg_a","role":"assistant","content":[{"type":"output_text","text":"answer <&>"}]}`

type wsExpCase struct {
	name string
	// extra is inserted into every frame's top level.
	extra string
	// inputs are the input arrays of the three turns.
	inputs [3]string
	// output is the first turn's upstream output array.
	output string
	// seg lists stream3's path for turns two and three.
	seg [2]bool
}

func wsExpCases() []wsExpCase {
	second := "[" + wsExpUser("second") + "]"
	third := "[" + wsExpUser("third") + "]"
	plain := "[" + wsExpUser("seed") + "]"
	answer := "[" + wsExpAssistant + "]"
	both := [2]bool{true, true}
	custom := `"tools":[{"type":"custom","name":"apply_patch"}],`
	lite := `"client_metadata":{"` + responsesLiteWSMetadataKey + `":"true"},`
	return []wsExpCase{
		{name: "text", inputs: [3]string{plain, second, third}, output: answer, seg: both},
		{name: "image", inputs: [3]string{
			`[{"type":"message","role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,` + strings.Repeat("A", 70000) + `"}]}]`,
			second, third}, output: answer, seg: both},
		{name: "custom_tool_call", extra: custom, inputs: [3]string{plain,
			`[{"type":"custom_tool_call_output","call_id":"call_1","output":"patched <ok>"}]`, third},
			output: `[{"type":"custom_tool_call","id":"ctc_1","call_id":"call_1","name":"apply_patch","input":"*** patch"}]`, seg: both},
		{name: "custom_tool_output_parts", extra: custom, inputs: [3]string{plain,
			`[{"type":"custom_tool_call_output","id":"ctco_1","call_id":"call_1","output":[{"type":"input_text","text":"<>&"},{"type":"input_image","image_url":"data:image/png;base64,AAAA"}]}]`, third},
			output: `[{"type":"custom_tool_call","id":"ctc_1","call_id":"call_1","name":"apply_patch","input":"x"}]`, seg: both},
		{name: "tool_search", extra: `"tools":[{"type":"tool_search"}],`, inputs: [3]string{plain,
			`[{"type":"tool_search_output","call_id":"call_s","tools":[{"type":"function","name":"run","parameters":{"type":"object"}}]}]`, third},
			output: `[{"type":"tool_search_call","id":"tsc_1","call_id":"call_s","execution":"client","arguments":{"query":"run"}}]`, seg: both},
		{name: "namespace", extra: `"tools":[{"type":"namespace","name":"collaboration","tools":[{"type":"function","name":"send_message","parameters":{"type":"object"}}]}],`,
			inputs: [3]string{plain, `[{"type":"function_call_output","call_id":"call_n","output":"sent"}]`, third},
			output: `[{"type":"function_call","id":"fc_n","call_id":"call_n","namespace":"collaboration","name":"send_message","arguments":"{}"}]`, seg: both},
		{name: "unicode_and_escapes", inputs: [3]string{
			`[{"type":"message","role":"user","content":"\u0041 中文 😀 \n \" \\ <a>&"}]`, second, third},
			output: `[{"type":"message","id":"msg_u","role":"assistant","content":[{"type":"output_text","text":"\u4e2d <&>"}]}]`, seg: both},
		{name: "invalid_utf8", inputs: [3]string{"[" + `{"type":"message","role":"user","content":"bad ` + string([]byte{0xff}) + ` end"}` + "]", second, third}, output: answer},
		{name: "duplicate_keys", inputs: [3]string{
			`[{"type":"message","role":"user","content":[{"type":"input_text","text":"first","text":"last"}]}]`, second, third}, output: answer},
		{name: "empty_input", inputs: [3]string{plain, "[]", third}, output: answer, seg: both},
		{name: "effort_update", extra: `"reasoning":{"effort":"low"},`, inputs: [3]string{plain,
			`[{"type":"configuration_update","reasoning":{"effort":"high"}},` + wsExpUser("second") + "]", third}, output: answer, seg: both},
		{name: "lite_parallel_false", extra: lite + `"parallel_tool_calls":false,`, inputs: [3]string{plain, second, third}, output: answer, seg: both},
		// The ingress already sets parallel_tool_calls=false for Lite frames,
		// so the bridge has nothing left to re-encode.
		{name: "lite_without_parallel_field", extra: lite, inputs: [3]string{plain, second, third}, output: answer, seg: both},
		{name: "compaction_trigger_last_then_history", inputs: [3]string{plain,
			`[` + wsExpUser("second") + `,{"type":"compaction_trigger"}]`, third}, output: answer, seg: [2]bool{true, false}},
		{name: "replay_normalization", inputs: [3]string{
			`[{"type":"message","role":"user","id":"bad_id","call_id":"drop_me","content":"seed"},{"type":"item_reference","id":"rs_ref"}]`, second, third},
			output: `[{"type":"reasoning","id":"rs_1","encrypted_content":"fixture-cipher","summary":null,"content":[{"type":"reasoning_text","text":"private"}]},` +
				`{"type":"reasoning","id":"rs_2","summary":[]},` + wsExpAssistant + `]`, seg: both},
	}
}

func (tc wsExpCase) frames() []string {
	return []string{
		wsExpFrame("", tc.extra, tc.inputs[0]),
		wsExpFrame("resp_1", tc.extra, tc.inputs[1]),
		wsExpFrame("resp_2", tc.extra, tc.inputs[2]),
	}
}

func (tc wsExpCase) replies() []wsExpReply {
	return []wsExpReply{
		{stream: wsExpCompleted("resp_1", tc.output)},
		{stream: wsExpCompleted("resp_2", "["+wsExpAssistant+"]")},
		{stream: wsExpCompleted("resp_3", "[]")},
	}
}

func TestWSBridgeCopyModeMatrix(t *testing.T) {
	for _, tc := range wsExpCases() {
		t.Run(tc.name, func(t *testing.T) {
			off := runWSExp(t, wsBridgeCopyModeOff, tc.frames(), wsExpOptions{replies: tc.replies()})
			t.Logf("off: calls=%d err=%q paths=%v", len(off.calls), off.err, off.paths)
			require.Zero(t, off.after.Used)
			for _, mode := range []string{wsBridgeCopyModeDrop2, wsBridgeCopyModeStream3} {
				t.Run(mode, func(t *testing.T) {
					got := runWSExp(t, mode, tc.frames(), wsExpOptions{replies: tc.replies()})
					requireWSExpEqual(t, off, got)
					var want []string
					for i := range got.paths {
						if mode == wsBridgeCopyModeStream3 && i > 0 && i < 3 && tc.seg[i-1] {
							want = append(want, "seg")
						} else {
							want = append(want, "full")
						}
					}
					require.Equal(t, want, got.paths)
				})
			}
			// The fixtures meant to exercise a continuation must reach upstream
			// three times and bill each completed turn once.
			if tc.name != "invalid_utf8" && tc.name != "duplicate_keys" {
				require.Empty(t, off.err)
				require.Len(t, off.calls, 3)
				require.Len(t, off.turns, 3)
				for _, turn := range off.turns {
					require.True(t, turn.Billed)
					require.False(t, turn.Failed)
				}
			}
		})
	}
}

// Compare the three modes for one upstream behaviour. script is rebuilt for
// every run because replies may carry state.
func runWSExpModes(t *testing.T, script func() wsExpOptions, check func(t *testing.T, mode string, run wsExpRun)) {
	t.Helper()
	tc := wsExpCases()[0]
	var off wsExpRun
	for _, mode := range []string{wsBridgeCopyModeOff, wsBridgeCopyModeDrop2, wsBridgeCopyModeStream3} {
		t.Run(mode, func(t *testing.T) {
			run := runWSExp(t, mode, tc.frames(), script())
			require.Zero(t, run.after.Used, "ledger must return to zero")
			if mode == wsBridgeCopyModeOff {
				off = run
			} else {
				requireWSExpEqual(t, off, run)
			}
			check(t, mode, run)
		})
	}
}

func TestWSBridgeCopyModeRejectedFieldRetry(t *testing.T) {
	tc := wsExpCases()[0]
	tc.extra = `"max_output_tokens":77,`
	rejection := `{"error":{"code":"unsupported_parameter","message":"Unsupported parameter: max_output_tokens","param":"max_output_tokens"}}`
	var off wsExpRun
	for _, mode := range []string{wsBridgeCopyModeOff, wsBridgeCopyModeDrop2, wsBridgeCopyModeStream3} {
		t.Run(mode, func(t *testing.T) {
			run := runWSExp(t, mode, tc.frames(), wsExpOptions{replies: []wsExpReply{
				{stream: wsExpCompleted("resp_1", tc.output)},
				{status: http.StatusBadRequest, stream: rejection},
				{stream: wsExpCompleted("resp_2", "["+wsExpAssistant+"]")},
				{stream: wsExpCompleted("resp_3", "[]")},
			}})
			require.Zero(t, run.after.Used)
			require.Empty(t, run.err)
			require.Len(t, run.calls, 4)
			require.True(t, gjson.GetBytes(run.calls[1].body, "max_output_tokens").Exists())
			require.False(t, gjson.GetBytes(run.calls[2].body, "max_output_tokens").Exists())
			if mode == wsBridgeCopyModeOff {
				off = run
			} else {
				requireWSExpEqual(t, off, run)
			}
		})
	}
}

// The upstream rejects a segmented turn with 400 while the quota has no room to
// join the full body: the client must still get that 400, not a memory close.
func TestWSBridgeCopyModeRejectedFieldWithoutQuota(t *testing.T) {
	const limit = int64(64 << 20)
	budget := httputil.NewBodyMemoryBudgetWithLimits(limit, limit, limit, limit)
	extra := `"max_output_tokens":77,`
	frames := []string{
		wsExpFrame("", extra, "["+wsExpUser(strings.Repeat("h", 1<<20))+"]"),
		wsExpFrame("resp_1", extra, "["+wsExpUser("second")+"]"),
	}
	var release []func()
	var fillErr error
	run := runWSExp(t, wsBridgeCopyModeStream3, frames, wsExpOptions{
		budget: budget,
		replies: []wsExpReply{
			{stream: wsExpCompleted("resp_1", "["+wsExpAssistant+"]")},
			{status: http.StatusBadRequest, stream: `{"error":{"code":"unsupported_parameter","message":"Unsupported parameter: max_output_tokens","param":"max_output_tokens"}}`},
		},
		onCall: func(call int) {
			if call != 1 {
				return
			}
			base, releaseBase := httputil.WithRequestBodyMemoryBudget(context.Background(), budget)
			ctx, releaseWS, err := httputil.BeginWSRequestBodyMemory(base, 1024, 77)
			if err != nil {
				releaseBase()
				fillErr = err
				return
			}
			release = append(release, releaseWS, releaseBase)
			snapshot := budget.Snapshot()
			fillErr = httputil.ReserveRequestBodyMemory(ctx, snapshot.WSLimit-snapshot.WSUsed-(256<<10))
		},
	})
	for _, fn := range release {
		fn()
	}
	require.NoError(t, fillErr)
	require.Len(t, run.calls, 2, "no rewrite may be sent")
	require.Equal(t, []string{"full", "seg"}, run.paths)
	require.Contains(t, run.err, "upstream http bridge error: status=400")
	require.NotEmpty(t, run.events)
	require.True(t, strings.HasPrefix(run.events[len(run.events)-1], "error|"), "client got %q", run.events)
	require.Zero(t, budget.Snapshot().Used)
}

func TestWSBridgeCopyModeRateLimitAccountSwitch(t *testing.T) {
	script := func() wsExpOptions {
		return wsExpOptions{replies: []wsExpReply{
			{stream: wsExpCompleted("resp_1", "["+wsExpAssistant+"]")},
			{status: http.StatusTooManyRequests, stream: `{"error":{"type":"rate_limit_error","message":"rate limited"}}`},
			{stream: wsExpCompleted("resp_2", "["+wsExpAssistant+"]")},
			{stream: wsExpCompleted("resp_3", "[]")},
		}}
	}
	runWSExpModes(t, script, func(t *testing.T, _ string, run wsExpRun) {
		require.NotEmpty(t, run.retryBody, "the turn must be rebuilt for the next account")
		require.GreaterOrEqual(t, len(run.calls), 3)
	})
}

// The transport abandons a partly read body and opens it again.
func TestWSBridgeCopyModeReopenBody(t *testing.T) {
	script := func() wsExpOptions {
		return wsExpOptions{replies: []wsExpReply{
			{stream: wsExpCompleted("resp_1", "["+wsExpAssistant+"]")},
			{stream: wsExpCompleted("resp_2", "["+wsExpAssistant+"]"), handle: func(req *http.Request) ([]byte, error) {
				head := make([]byte, 40)
				if _, err := io.ReadFull(req.Body, head); err != nil {
					return nil, err
				}
				_ = req.Body.Close()
				again, err := req.GetBody()
				if err != nil {
					return nil, err
				}
				defer func() { _ = again.Close() }()
				return io.ReadAll(again)
			}},
			{stream: wsExpCompleted("resp_3", "[]")},
		}}
	}
	runWSExpModes(t, script, func(t *testing.T, _ string, run wsExpRun) {
		require.Empty(t, run.err)
		require.Len(t, run.calls, 3)
	})
}

// The transport fails after sending part of the body.
func TestWSBridgeCopyModeSendFailure(t *testing.T) {
	script := func() wsExpOptions {
		return wsExpOptions{replies: []wsExpReply{
			{stream: wsExpCompleted("resp_1", "["+wsExpAssistant+"]")},
			{handle: func(req *http.Request) ([]byte, error) {
				body, err := io.ReadAll(req.Body)
				_ = req.Body.Close()
				if err != nil {
					return nil, err
				}
				return body, context.Canceled
			}},
		}}
	}
	runWSExpModes(t, script, func(t *testing.T, _ string, run wsExpRun) {
		require.NotEmpty(t, run.err)
		require.Len(t, run.calls, 2)
		require.Len(t, run.turns, 2)
		require.False(t, run.turns[1].Billed)
	})
}

// The client goes away while the body is still being sent; the attempt is
// drained for usage and the body stays intact.
func TestWSBridgeCopyModeClientCancelDuringSend(t *testing.T) {
	tc := wsExpCases()[0]
	var offBody string
	for _, mode := range []string{wsBridgeCopyModeOff, wsBridgeCopyModeDrop2, wsBridgeCopyModeStream3} {
		t.Run(mode, func(t *testing.T) {
			cancel := make(chan struct{})
			run := runWSExp(t, mode, tc.frames()[:2], wsExpOptions{cancel: cancel, replies: []wsExpReply{
				{stream: wsExpCompleted("resp_1", tc.output)},
				{stream: wsExpCompleted("resp_2", "[]"), handle: func(req *http.Request) ([]byte, error) {
					head := make([]byte, 40)
					if _, err := io.ReadFull(req.Body, head); err != nil {
						return nil, err
					}
					close(cancel)
					time.Sleep(200 * time.Millisecond)
					rest, err := io.ReadAll(req.Body)
					_ = req.Body.Close()
					return append(head, rest...), err
				}},
			}})
			require.Zero(t, run.after.Used)
			require.Len(t, run.calls, 2)
			require.Equal(t, int64(len(run.calls[1].body)), run.calls[1].length)
			require.Len(t, run.turns, 2)
			require.True(t, run.turns[1].Billed)
			if mode == wsBridgeCopyModeOff {
				offBody = string(run.calls[1].body)
			} else {
				require.Equal(t, offBody, string(run.calls[1].body))
			}
		})
	}
}

// Upstream answers before reading; the transport finishes reading after the
// whole conversation has returned.
func TestWSBridgeCopyModeResponseBeforeBodyRead(t *testing.T) {
	tc := wsExpCases()[0]
	var offBody string
	for _, mode := range []string{wsBridgeCopyModeOff, wsBridgeCopyModeDrop2, wsBridgeCopyModeStream3} {
		t.Run(mode, func(t *testing.T) {
			budget := httputil.NewBodyMemoryBudget(256 << 20)
			var late io.ReadCloser
			run := runWSExp(t, mode, tc.frames()[:2], wsExpOptions{budget: budget, replies: []wsExpReply{
				{stream: wsExpCompleted("resp_1", tc.output)},
				{stream: wsExpCompleted("resp_2", "[]"), handle: func(req *http.Request) ([]byte, error) {
					late = req.Body
					return nil, nil
				}},
			}})
			require.Empty(t, run.err)
			require.NotNil(t, late)
			if mode == wsBridgeCopyModeStream3 {
				require.Positive(t, budget.Snapshot().WSUsed, "an open reader keeps the fragments charged")
			}
			body, err := io.ReadAll(late)
			require.NoError(t, err)
			require.NoError(t, late.Close())
			require.Zero(t, budget.Snapshot().Used)
			if mode == wsBridgeCopyModeOff {
				offBody = string(body)
			} else {
				require.Equal(t, offBody, string(body))
			}
		})
	}
}

// Ledger shares of one connection's history P, built up by increments.
func TestWSBridgeCopyModeLedger(t *testing.T) {
	const turns = 10
	for _, variant := range []struct{ name, extra string }{
		{name: "messages"},
		{name: "with_tools", extra: `"tools":[{"type":"custom","name":"apply_patch"}],`},
	} {
		t.Run(variant.name, func(t *testing.T) {
			frames := []string{wsExpFrame("", variant.extra, "["+wsExpUser("seed")+"]")}
			replies := []wsExpReply{{stream: wsExpCompleted("resp_1", "["+wsExpAssistant+"]")}}
			for turn := 2; turn <= turns; turn++ {
				text := "last"
				if turn < turns {
					text = strings.Repeat("h", 512<<10)
				}
				frames = append(frames, wsExpFrame(fmt.Sprintf("resp_%d", turn-1), variant.extra, "["+wsExpUser(text)+"]"))
				replies = append(replies, wsExpReply{stream: wsExpCompleted(fmt.Sprintf("resp_%d", turn), "["+wsExpAssistant+"]")})
			}
			var off wsExpRun
			for _, mode := range []string{wsBridgeCopyModeOff, wsBridgeCopyModeDrop2, wsBridgeCopyModeStream3} {
				t.Run(mode, func(t *testing.T) {
					budget := httputil.NewBodyMemoryBudget(256 << 20)
					var waiting int64
					run := runWSExp(t, mode, frames, wsExpOptions{budget: budget, replies: replies, onCall: func(call int) {
						if call == turns-1 {
							waiting = budget.Snapshot().WSUsed
						}
					}})
					require.Empty(t, run.err)
					require.Len(t, run.calls, turns)
					p := float64(len(run.calls[turns-1].body))
					waitShare, peakShare := float64(waiting)/p, float64(run.peak[turns])/p
					t.Logf("ledger variant=%s mode=%s P=%.0f waiting=%.3fP peak=%.3fP", variant.name, mode, p, waitShare, peakShare)
					switch mode {
					case wsBridgeCopyModeOff:
						off = run
						require.GreaterOrEqual(t, waitShare, 2.8, "the baseline must show the three copies")
					case wsBridgeCopyModeDrop2:
						requireWSExpEqual(t, off, run)
						require.LessOrEqual(t, waitShare, 2.1)
						require.LessOrEqual(t, peakShare, 3.1)
					case wsBridgeCopyModeStream3:
						requireWSExpEqual(t, off, run)
						require.Equal(t, "seg", run.paths[turns-1])
						require.LessOrEqual(t, waitShare, 1.1)
						require.LessOrEqual(t, peakShare, 1.5)
					}
				})
			}
		})
	}
}

func TestWSBridgeStagePassthrough(t *testing.T) {
	// The first upstream event is metadata held back until real output; its
	// private copy does not fit in the connection quota.
	large := strings.Repeat("i", 5<<20)
	stream := `data: {"type":"response.created","response":{"id":"resp_1","instructions":"` + large + `"}}` + "\n\n" +
		`data: {"type":"response.output_text.delta","delta":"hello"}` + "\n\n" +
		wsExpCompleted("resp_1", "[]")
	frames := []string{wsExpFrame("", "", "["+wsExpUser("seed")+"]")}
	run := func(t *testing.T, passthrough bool) wsExpRun {
		wsExpSetMode(t, wsBridgeCopyModeOff)
		wsBridgeExperiment.stagePassthrough = passthrough
		return runWSExpCurrentFlags(t, frames, wsExpOptions{budgetBytes: 8 << 20, replies: []wsExpReply{{stream: stream}}})
	}
	eventTypes := func(run wsExpRun) []string {
		types := make([]string, 0, len(run.events))
		for _, event := range run.events {
			types = append(types, strings.SplitN(event, "|", 2)[0])
		}
		return types
	}
	t.Run("current_bills_without_delivering", func(t *testing.T) {
		got := run(t, false)
		require.Empty(t, eventTypes(got), "client received nothing")
		require.NotEmpty(t, got.err)
		require.Len(t, got.turns, 1)
		require.True(t, got.turns[0].Billed)
		require.Equal(t, 3, got.turns[0].Input)
		require.Zero(t, got.after.Used)
	})
	t.Run("passthrough_delivers_and_bills_once", func(t *testing.T) {
		got := run(t, true)
		require.Empty(t, got.err)
		require.Equal(t, []string{"response.created", "response.output_text.delta", "response.completed"}, eventTypes(got))
		require.Len(t, got.turns, 1)
		require.True(t, got.turns[0].Billed)
		require.False(t, got.turns[0].Failed)
		require.Zero(t, got.after.Used)
	})
}

func TestWSTotalQuotaHint(t *testing.T) {
	rejection := func(total, ws, connection int64) error {
		budget := httputil.NewBodyMemoryBudgetWithLimits(total, ws, connection, connection)
		root, done := httputil.WithRequestBodyMemoryBudget(context.Background(), budget)
		t.Cleanup(done)
		ctx, release, err := httputil.BeginWSRequestBodyMemory(root, 16)
		require.NoError(t, err)
		t.Cleanup(release)
		_, err = httputil.ReserveWSBodyMemoryOwner(ctx, 2000)
		require.True(t, errors.Is(err, httputil.ErrRequestBodyMemoryBudget))
		return err
	}
	total := rejection(1000, 100000, 100000)
	wsTotal := rejection(100000, 1000, 100000)
	connection := rejection(100000, 100000, 1000)
	wsExpSetMode(t, wsBridgeCopyModeOff)
	require.False(t, ShouldHintWSQuotaFallback(total))
	require.False(t, ShouldHintWSQuotaFallback(wsTotal))
	require.True(t, ShouldHintWSQuotaFallback(connection))
	wsBridgeExperiment.quotaHint = true
	require.True(t, ShouldHintWSQuotaFallback(total))
	require.True(t, ShouldHintWSQuotaFallback(wsTotal))
	require.True(t, ShouldHintWSQuotaFallback(connection))
	require.False(t, ShouldHintWSQuotaFallback(errors.New("other")))
}
