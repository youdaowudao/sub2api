//go:build unit && !red_old

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	budget "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Apply one version through the same periodic settings loader as a live instance.
func testToolFixGateway(t *testing.T, ws, http bool) (*OpenAIGatewayService, *OpsService) {
	t.Helper()
	gateway := &OpenAIGatewayService{}
	repo := &opsRuntimeRefreshRepo{values: map[string]string{}}
	repo.set(SettingKeyRequestBodyFixes, fmt.Sprintf(`{"revision":1,"ws_bridge_tool_detection":%t,"http_tool_rewrite":%t}`, ws, http))
	ops := &OpsService{settingRepo: repo, openAIGatewayService: gateway}
	require.NoError(t, ops.RefreshRuntimeSettings(context.Background()))
	return gateway, ops
}

func TestBodyFixRefreshAndIndependentRollback(t *testing.T) {
	gateway, ops := testToolFixGateway(t, true, false)
	require.Equal(t, RequestBodyFixes{WSBridge: true, Revision: 1}, gateway.requestBodyFixes())
	repo := ops.settingRepo.(*opsRuntimeRefreshRepo)
	ops.PublishRequestBodyFixes(RequestBodyFixes{HTTPTools: true, Revision: 2})
	require.NoError(t, ops.RefreshRuntimeSettings(context.Background()))
	require.Equal(t, RequestBodyFixes{HTTPTools: true, Revision: 2}, gateway.requestBodyFixes(), "old refresh overwrote the rollback")
	repo.set(SettingKeyRequestBodyFixes, `{"revision":3,"ws_bridge_tool_detection":true}`)
	require.NoError(t, ops.RefreshRuntimeSettings(context.Background()))
	require.EqualValues(t, 2, gateway.requestBodyFixes().Revision)
	repo.fail.Store(true)
	require.Error(t, ops.RefreshRuntimeSettings(context.Background()))
	require.True(t, gateway.requestBodyFixes().HTTPTools)
	repo.fail.Store(false)
	repo.set(SettingKeyRequestBodyFixes, `{"revision":3,"ws_bridge_tool_detection":false,"http_tool_rewrite":false}`)
	require.NoError(t, ops.RefreshRuntimeSettings(context.Background()))
	for range 100 {
		require.Equal(t, RequestBodyFixes{Revision: 3}, gateway.requestBodyFixes())
	}
	require.EqualValues(t, 5, repo.calls.Load())
	require.Equal(t, RequestBodyFixes{}, (&OpenAIGatewayService{}).requestBodyFixes())
}

func TestBridgeToolHintsPreserveOrdinaryAttachments(t *testing.T) {
	for _, text := range []string{"namespace", "custom_tool_call", "tool_search_call", `D:\upload`, `D:\\\upload`, `{"type":"custom_tool_call"}`} {
		t.Run(text, func(t *testing.T) {
			const imageBytes = 1 << 20
			image := strings.Repeat("A", imageBytes)
			caption, _ := json.Marshal(text)
			raw := []byte(`{"type":"response.create","model":"gpt-5.1","tools":[{"type":"custom","name":"edit"}],"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":` + string(caption) + `},{"type":"input_image","image_url":"` + image + `"}]}]}`)
			for _, enabled := range []bool{false, true} {
				// The socket keeps 1 MiB of first-frame credit. Hold the original,
				// prepared frame and splice output at once, plus 0.5 MiB of tool metadata.
				// The disabled decoder still exceeds the 4.5 MiB WS sub-limit.
				b := budget.NewBodyMemoryBudget(9 << 20)
				root, end := budget.WithRequestBodyMemoryBudget(context.Background(), b)
				defer end()
				ctx, release, err := budget.BeginWSRequestBodyMemory(root, 2<<20)
				require.NoError(t, err)
				defer release()
				original, err := budget.ReserveWSBodyMemoryOwner(ctx, int64(len(raw)))
				require.NoError(t, err)
				defer func() { original.Drop() }()
				gateway, _ := testToolFixGateway(t, enabled, false)
				chosen := gateway.requestBodyFixes().WSBridge
				out, owner, err := prepareOpenAIWSHTTPBridgeBodyWithMemory(ctx, &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}, raw, chosen)
				defer func() { owner.Drop() }()
				if err != nil {
					require.False(t, enabled)
					require.ErrorIs(t, err, budget.ErrRequestBodyMemoryBudget)
					continue
				}
				mem := newWSMaterializer(ctx)
				defer mem.close()
				mem.preciseTools = chosen
				out, _, err = adaptResponsesClientToolsForFunctionUpstreamWithMemory(out, "OpenAI", apicompat.ResponsesClientToolMapping{}, mem)
				if !enabled {
					require.ErrorIs(t, err, budget.ErrRequestBodyMemoryBudget)
					continue
				}
				require.NoError(t, err)
				require.Equal(t, text, gjson.GetBytes(out, "input.0.content.0.text").String())
				require.Equal(t, image, gjson.GetBytes(out, "input.0.content.1.image_url").String())
				require.Equal(t, "function", gjson.GetBytes(out, "tools.0.type").String())
				mem.close()
				owner.Drop()
				original.Drop()
				original = nil
				owner = nil
				release()
				require.Zero(t, b.Snapshot().Used)
			}
		})
	}
}

func TestResponsesRawInputStructureAndEscapes(t *testing.T) {
	for _, v := range []string{
		`{"type":"message","text":"namespace custom_tool_call tool_search_"}`,
		`{"type":"input_text","text":"D:\\upload"}`,
		`{"type":"message","text":"\\\\u1234"}`,
		`{"label":"{\"type\":\"tool_search_call\"}"}`,
		`{"type":"message","content":[{"namespace":"text only"}]}`,
	} {
		raw := []byte(v)
		require.True(t, json.Valid(raw))
		require.False(t, rawInputNeedsNormalization(raw, true) || rawInputHasTool(raw, true), v)
	}
	for _, v := range []string{
		`{"type":"message","text":"\u1234"}`,
		`{"type":"message","text":"\\\u1234"}`,
		`{"\u0074ype":"custom_tool_call"}`,
		`{"type":" custom_tool_call_output "}`,
		`{"type":"\ttool_search_call\n"}`,
		`[{"a":[[{"type":"tool_search_output"}]]}]`,
		`{"namespace":"name","type":"function_call"}`,
		`{"type":"function_call","x":[1,"namespace"],"namespace":"name"}`,
		`{"nested":{"type":"custom_tool_call"}}`,
	} {
		raw := []byte(v)
		require.True(t, json.Valid(raw))
		require.True(t, rawInputNeedsNormalization(raw, true) || rawInputHasTool(raw, true), v)
	}
	require.True(t, rawInputNeedsNormalization([]byte{0xff}, true))
}

func TestHTTPToolBodyParityAndRelease(t *testing.T) {
	const data = `{"type":"input_image","image_url":"`
	const tail = `","detail":"high"}`
	photo := data + strings.Repeat("A", 1<<20) + tail
	for label, input := range map[string]string{
		"plain":         `{"type":"message","content":[{"type":"input_text","text":"namespace tool_search_output D:\\upload"},` + photo + `]}`,
		"inside_output": `{"type":"custom_tool_call_output","call_id":"c","output":[{"type":"input_text","text":"namespace"},` + photo + `]}`,
		"nested":        `{"type":"message","history":[{"type":"custom_tool_call","name":"edit","input":"nested"}],"n":9007199254740993}`,
		"namespaced":    `{"type":"function_call","namespace":"fs","name":"read","arguments":"{}"}`,
		"escaped":       `{"ty\u0070e":"custom_tool_call","name":"edit","input":"\u4e2d"}`,
		"search":        `{"type":"tool_search_output","call_id":"s","tools":[{"type":"function","name":"read","parameters":{"type":"object"}}]}`,
		"duplicate":     `{"type":"message","text":"old","text":"last"}`,
		"scalar":        `"namespace"`,
	} {
		t.Run(label, func(t *testing.T) {
			body := []byte(`{"model":"gpt-5.4","tools":[{"type":"custom","name":"edit"},{"type":"tool_search"},{"type":"namespace","name":"fs","tools":[{"type":"function","name":"read","parameters":{"type":"object"}}]}],"input":[` + input + `]}`)
			old, want, err := adaptOpenAIResponsesClientTools(body)
			require.NoError(t, err)
			require.False(t, bytes.Equal(body, old))
			b := budget.NewBodyMemoryBudget(int64(len(body)) + (512 << 10))
			ctx, release := budget.WithRequestBodyMemoryBudget(context.Background(), b)
			defer release()
			gateway, ops := testToolFixGateway(t, false, true)
			request := &gin.Context{}
			for attempt := range 2 {
				got, mapping, finish, err := gateway.adaptRequestTools(ctx, request, body)
				require.NoError(t, err)
				require.JSONEq(t, string(old), string(got))
				require.Equal(t, want, mapping)
				require.GreaterOrEqual(t, b.Snapshot().Used, int64(len(got)))
				require.Zero(t, b.Snapshot().WSUsed)
				if len(body) > 1<<20 {
					require.True(t, bytes.Contains(got, []byte(photo)))
				}
				if attempt == 0 {
					ops.PublishRequestBodyFixes(RequestBodyFixes{Revision: 2})
				}
				finish.close()
				require.Zero(t, b.Snapshot().Used)
			}
			got, _, finish, err := gateway.adaptRequestTools(ctx, nil, body)
			require.NoError(t, err)
			finish.close()
			require.Equal(t, old, got)
			require.Zero(t, b.Snapshot().Used)
		})
	}
}

func TestHTTPToolRewriteRefundOnErrorAndNoChange(t *testing.T) {
	gateway, _ := testToolFixGateway(t, false, true)
	for _, sample := range []string{
		`{"tools":[{"type":"function","name":"x"},{"type":"custom","name":"x"}]}`,
		`{"tools":[{"type":"custom","name":"x"}]}{}`,
		`{"tools":[{"type":"custom","name":"x"}]}bad`,
	} {
		b := budget.NewBodyMemoryBudget(2 << 20)
		ctx, release := budget.WithRequestBodyMemoryBudget(context.Background(), b)
		_, _, done, err := gateway.adaptRequestTools(ctx, nil, []byte(sample))
		require.Error(t, err)
		done.close()
		require.Zero(t, b.Snapshot().Used)
		release()
	}
	ctx, cancel := context.WithCancel(context.Background())
	b := budget.NewBodyMemoryBudget(2 << 20)
	ctx, release := budget.WithRequestBodyMemoryBudget(ctx, b)
	defer release()
	cancel()
	_, _, finish, err := gateway.adaptRequestTools(ctx, nil, openAIClientToolsRequest(false))
	require.ErrorIs(t, err, context.Canceled)
	finish.close()
	require.Zero(t, b.Snapshot().Used)
}

// A streaming upstream can answer before request transmission completes.
// Model a locally replayed upload which outlives a failed attempt.
func TestHTTPToolRewriteRetainsOnlyActiveReaders(t *testing.T) {
	svc, _ := testToolFixGateway(t, false, true)
	b := budget.NewBodyMemoryBudget(32 << 20)
	ctx, release := budget.WithRequestBodyMemoryBudget(context.Background(), b)
	body := []byte(`{"instructions":"` + strings.Repeat("I", 128<<10) + `","input":[{"type":"message","role":"user","content":[{"type":"input_image","image_url":"` + strings.Repeat("A", 1<<20) + `"}]}],"tools":[{"type":"custom","name":"edit"}]}`)
	result, _, lease, err := svc.adaptRequestTools(ctx, nil, body)
	require.NoError(t, err)
	live := b.Snapshot().Used
	require.GreaterOrEqual(t, live, int64(len(result)))
	require.Less(t, live, int64(len(result))+(8<<10), "decoder scratch leaked into an upstream wait")
	req := &http.Request{}
	budget.SetReplayableRequestBody(req, result)
	lease.attach(req)
	extra, err := req.GetBody()
	require.NoError(t, err)
	require.Equal(t, live, b.Snapshot().Used)
	require.NoError(t, req.Body.Close())
	second := &http.Request{}
	budget.SetReplayableRequestBody(second, result)
	lease.attach(second)
	require.NoError(t, second.Body.Close())
	lease.close()
	release()
	require.EqualValues(t, len(result), b.Snapshot().Used)
	_, err = req.GetBody()
	require.Error(t, err)
	cloned, err := io.ReadAll(extra)
	require.NoError(t, err)
	require.Equal(t, result, cloned)
	require.NoError(t, extra.Close())
	require.NoError(t, extra.Close())
	require.Zero(t, b.Snapshot().Used)
}

type bodyFixDelayedSender struct {
	HTTPUpstream
	replay io.ReadCloser
}

func (u *bodyFixDelayedSender) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	defer req.Body.Close()
	reader, err := req.GetBody()
	if err != nil {
		return nil, err
	}
	u.replay = reader
	return nil, context.Canceled
}

func TestHTTPToolRewriteEarlyTransportFailureKeepsReplayCharged(t *testing.T) {
	svc := openAIClientToolsTestService(nil)
	late := &bodyFixDelayedSender{}
	svc.httpUpstream = late
	ops := &OpsService{openAIGatewayService: svc}
	ops.PublishRequestBodyFixes(RequestBodyFixes{HTTPTools: true, Revision: 1})
	b := budget.NewBodyMemoryBudget(4 << 20)
	ctx, done := budget.WithRequestBodyMemoryBudget(context.Background(), b)
	defer done()
	raw := openAIClientToolsRequest(false)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/responses", bytes.NewReader(raw))
	account := &Account{ID: 5, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test"}}
	_, err := svc.forwardOpenAIPassthrough(ctx, c, account, raw, raw, "gpt-5.4", false, nil, false, time.Now())
	require.Error(t, err)
	require.NotNil(t, late.replay)
	defer late.replay.Close()
	done()
	sent, err := io.ReadAll(late.replay)
	require.NoError(t, err)
	require.NotEmpty(t, sent)
	assertOpenAIClientToolsLowered(t, sent)
	// This scalar input uses the fixed JSON writer. Encode appends a newline
	// then slices it off. It remains in the backing array until Close.
	require.EqualValues(t, len(sent)+1, b.Snapshot().Used)
	require.NoError(t, late.replay.Close())
	require.Zero(t, b.Snapshot().Used)
}

func TestHTTPToolRewritePreservesFinalDeepSeekBody(t *testing.T) {
	body := deepSeekUserImageBody(`{"type":"input_image","image_url":"` + deepSeekInputImageDataURI + `"}`)
	body = append(body[:len(body)-1], `,"tools":[{"type":"custom","name":"patch"}]}`...)
	c := newDeepSeekChatFallbackContext(t, body)
	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body: io.NopCloser(bytes.NewReader([]byte(
			`{"id":"resp_ds_img","object":"response","model":"deepseek-flash","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":5,"output_tokens":2,"total_tokens":7}}`,
		))),
	}}
	svc := &OpenAIGatewayService{
		cfg:          deepSeekChatFallbackTestConfig(),
		httpUpstream: upstream,
	}

	ops := &OpsService{openAIGatewayService: svc}
	ops.PublishRequestBodyFixes(RequestBodyFixes{HTTPTools: true, Revision: 1})
	b := budget.NewBodyMemoryBudget(4 << 20)
	ctx, returnAll := budget.WithRequestBodyMemoryBudget(context.Background(), b)
	defer returnAll()
	c.Request = c.Request.WithContext(ctx)
	result, err := svc.Forward(ctx, c, deepSeekNativeResponsesImageAccount(), body)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, "https://api.deepseek.com/responses", upstream.lastReq.URL.String())
	require.Equal(t, deepSeekInputImageDataURI, gjson.GetBytes(upstream.lastBody, "input.0.content.1.image_url").String())
	require.False(t, gjson.GetBytes(upstream.lastBody, "input.0.content.1.url").Exists())
	require.Equal(t, "function", gjson.GetBytes(upstream.lastBody, "tools.0.type").String())
	require.Equal(t, "false", gjson.GetBytes(upstream.lastBody, "store").Raw)
	require.EqualValues(t, len(upstream.lastBody), upstream.lastReq.ContentLength)
	again, replayErr := upstream.lastReq.GetBody()
	require.NoError(t, replayErr)
	defer again.Close()
	copyBytes, replayErr := io.ReadAll(again)
	require.NoError(t, replayErr)
	require.Equal(t, upstream.lastBody, copyBytes)
	require.Zero(t, b.Snapshot().Used)
}
