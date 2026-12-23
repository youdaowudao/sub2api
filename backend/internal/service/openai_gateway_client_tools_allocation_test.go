package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestResponsesClientToolPreflightAllocation(t *testing.T) {
	// Isolate TotalAlloc from other tests' background workers.
	const childEnv = "SUB2API_RESPONSES_TOOL_ALLOC_CHILD"
	if os.Getenv(childEnv) != "1" {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		executable, err := os.Executable()
		require.NoError(t, err)
		cmd := exec.CommandContext(ctx, executable, "-test.v", "-test.run=^"+regexp.QuoteMeta(t.Name())+"$", "-test.count=1")
		cmd.Env = append(os.Environ(), childEnv+"=1")
		output, err := cmd.CombinedOutput()
		t.Logf("isolated allocation results:\n%s", output)
		require.NoError(t, err)
		return
	}

	gin.SetMode(gin.TestMode)
	const imageBytes = 8 << 20
	image := "data:image/png;base64," + strings.Repeat("AQID", imageBytes/4)
	for _, custom := range []bool{false, true} {
		name := "plain"
		if custom {
			name = "codex_custom"
		}
		t.Run(name, func(t *testing.T) {
			var request strings.Builder
			_, _ = request.WriteString(`{"model":"gpt-5.4","stream":false,"input":[{"type":"message","role":"user","content":[{"type":"input_image","image_url":"`)
			_, _ = request.WriteString(image)
			_, _ = request.WriteString(`"},{"type":"input_image","image_url":"`)
			_, _ = request.WriteString(image)
			_, _ = request.WriteString(`"}]}`)
			if custom {
				// Codex rust-v0.179.0 apply_patch_spec.rs uses custom/freeform grammar/lark.
				// The synthetic grammar keeps the same format and patch delimiters.
				_, _ = request.WriteString(`,{"type":"custom_tool_call","call_id":"old_call","name":"exec","input":"pwd"},{"type":"custom_tool_call_output","call_id":"old_call","output":"/tmp"}],"tools":[{"type":"custom","name":"exec","format":{"type":"text"}},{"type":"custom","name":"apply_patch","format":{"type":"grammar","syntax":"lark","definition":"start: \"*** Begin Patch\" LF add_hunk+ \"*** End Patch\" LF?\nadd_hunk: \"*** Add File: \" /.+/ LF (\"+\" /.*/ LF)+\n%import common.LF"}}]}`)
			} else {
				_, _ = request.WriteString(`]}`)
			}
			body := []byte(request.String())
			measure := func(action func()) uint64 {
				runtime.GC()
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				action()
				runtime.ReadMemStats(&after)
				return after.TotalAlloc - before.TotalAlloc
			}
			var needed bool
			preflightBytes := measure(func() { needed = needsOpenAIResponsesClientToolAdaptation(body) })
			require.Equal(t, custom, needed)
			var adaptErr error
			var adaptedHasMapping bool
			var adapted []byte
			adaptBytes := measure(func() {
				out, mapping, err := adaptOpenAIResponsesClientTools(body)
				adapted, adaptErr = out, err
				adaptedHasMapping = hasOpenAIResponsesClientToolMapping(mapping)
			})
			require.NoError(t, adaptErr)
			require.Equal(t, custom, adaptedHasMapping)
			if !custom {
				require.Same(t, &body[0], &adapted[0])
			}
			adapted = nil

			response := `{"id":"resp_tools","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1}}`
			if custom {
				response = `{"id":"resp_tools","status":"completed","output":[{"type":"function_call","id":"i1","call_id":"c1","name":"exec","arguments":"{\"input\":\"pwd\"}"},{"type":"function_call","id":"i2","call_id":"c2","name":"apply_patch","arguments":"{\"input\":\"*** Begin Patch\\n*** Add File: example.txt\\n+fixture\\n*** End Patch\"}"}],"usage":{"input_tokens":1,"output_tokens":1}}`
			}
			upstream := &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(response)),
			}}
			svc := openAIClientToolsTestService(upstream)
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
			c.Request.Header.Set("User-Agent", CodexCanonicalUserAgent())
			c.Request.Header.Set("originator", "codex_cli_rs")
			account := &Account{ID: 5659, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test-key"}}
			var result *OpenAIForwardResult
			var err error
			forwardBytes := measure(func() {
				result, err = svc.forwardOpenAIPassthrough(context.Background(), c, account, body, body, "gpt-5.4", false, nil, false, time.Now())
			})
			t.Logf("body=%d preflight_total_alloc=%d adaptation_total_alloc=%d forward_total_alloc=%d (includes fake upstream body copies)", len(body), preflightBytes, adaptBytes, forwardBytes)
			require.NoError(t, err)
			require.NotNil(t, result)
			require.Len(t, upstream.requests, 1)
			wire := gjson.Parse(string(upstream.lastBody))
			require.True(t, wire.Get("input.0.content.0.image_url").String() == image)
			require.True(t, wire.Get("input.0.content.1.image_url").String() == image)
			if custom {
				assertOpenAIClientToolsLowered(t, upstream.lastBody)
				require.Equal(t, "function_call", wire.Get("input.1.type").String())
				require.Equal(t, "function_call_output", wire.Get("input.2.type").String())
				require.Equal(t, "/tmp", wire.Get("input.2.output").String())
				output := gjson.Parse(recorder.Body.String())
				require.Equal(t, "custom_tool_call", output.Get("output.0.type").String())
				require.Equal(t, "pwd", output.Get("output.0.input").String())
				require.Equal(t, "custom_tool_call", output.Get("output.1.type").String())
				require.Equal(t, "*** Begin Patch\n*** Add File: example.txt\n+fixture\n*** End Patch", output.Get("output.1.input").String())
			} else {
				require.True(t, bytes.Equal(body, upstream.lastBody), "plain request changed on the wire")
			}
			// The predicate only inspects the original bytes. Even when a tool
			// requires adaptation, the predicate itself must not allocate P.
			require.Less(t, preflightBytes, uint64(len(body)/2))
		})
	}
}

func TestResponsesClientToolPreflightTypeRecognition(t *testing.T) {
	for _, tt := range []struct {
		raw  string
		want bool
	}{
		{`{}`, false},
		{`{"input":[{"type":"input_text","text":"{\"type\":\"custom\"}"}]}`, false},
		{`{"tools":[{"type":"namespace","tools":[{"type":"cu\u0073tom","name":"exec"}]}]}`, true},
		{`{"input":[{"type":"tool_search_output"}]}`, true},
		{`{"input":[{"type":"custom_tool_call_output"}]}`, true},
		{"", false},
	} {
		require.Equal(t, tt.want, needsOpenAIResponsesClientToolAdaptation([]byte(tt.raw)), tt.raw)
	}
}
