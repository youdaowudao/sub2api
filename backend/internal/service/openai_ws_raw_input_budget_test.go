//go:build unit

package service

import (
	"context"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestWSBridgeOrdinaryHistoryFitsActualBodyBudget(t *testing.T) {
	// Five actual body copies fit; the former full decoder and encoder
	// required substantially more concurrent reserved storage.
	for _, stage := range []string{"rebuild", "prepare", "tools", "tool_image_output"} {
		t.Run(stage, func(t *testing.T) {
			const size = 1 << 20
			budgetBytes := int64(8 * size)
			if stage == "tool_image_output" {
				budgetBytes = 10 * size
			}
			budget := pkghttputil.NewBodyMemoryBudget(budgetBytes)
			root, done := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
			defer done()
			ctx, release, err := pkghttputil.BeginWSRequestBodyMemory(root, 2<<20)
			require.NoError(t, err)
			defer release()
			// First-read credit belongs to a real socket. For this direct
			// stage fixture we keep the credit and account source bytes.
			raw := []byte(`{"type":"response.create","model":"gpt-5.1","tools":[{"type":"custom","name":"fixture"}],"input":[{"type":"message","role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,` + strings.Repeat("A", size) + `"}]}]}`)
			imagePath := "input.0.content.0.image_url"
			if stage == "tool_image_output" {
				raw = []byte(`{"type":"response.create","model":"gpt-5.1","tools":[{"type":"custom","name":"fixture"}],"input":[{"type":"custom_tool_call","name":"fixture","call_id":"c","input":"read"},{"type":"custom_tool_call_output","id":"ctco_fixture","call_id":"c","output":[{"type":"input_image","image_url":"data:image/png;base64,` + strings.Repeat("A", size) + `"}]}]}`)
				imagePath = "input.1.output.0.image_url"
			}
			owner, err := pkghttputil.ReserveWSBodyMemoryOwner(ctx, int64(len(raw)))
			require.NoError(t, err)
			defer owner.Drop()
			var out []byte
			switch stage {
			case "rebuild":
				replay, extractErr := extractWSMemoryReplay(ctx, raw, owner)
				require.NoError(t, extractErr)
				defer replay.drop()
				items := replay.items
				var outputOwner *pkghttputil.WSBodyMemoryOwner
				out, outputOwner, err = setWSBodyInput(ctx, raw, items, true)
				defer outputOwner.Drop()
			case "prepare":
				var outputOwner *pkghttputil.WSBodyMemoryOwner
				out, outputOwner, err = prepareOpenAIWSHTTPBridgeBodyWithMemory(ctx, &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}, raw)
				defer outputOwner.Drop()
			case "tools", "tool_image_output":
				mem := newWSMaterializer(ctx)
				defer mem.close()
				out, _, err = adaptResponsesClientToolsForFunctionUpstreamWithMemory(raw, "OpenAI", apicompat.ResponsesClientToolMapping{}, mem)
			}
			require.NoError(t, err)
			require.Equal(t, size+len("data:image/png;base64,"), len(gjson.GetBytes(out, imagePath).Str))
			require.Equal(t, "gpt-5.1", gjson.GetBytes(out, "model").Str)
			if stage == "prepare" {
				require.True(t, gjson.GetBytes(out, "stream").Bool())
				require.False(t, gjson.GetBytes(out, "type").Exists())
			}
			if stage == "tool_image_output" {
				require.Equal(t, "function_call_output", gjson.GetBytes(out, "input.1.type").Str)
				require.False(t, gjson.GetBytes(out, "input.1.id").Exists())
				require.Equal(t, "c", gjson.GetBytes(out, "input.1.call_id").Str)
			}
			if stage == "tools" || stage == "tool_image_output" {
				require.Equal(t, "function", gjson.GetBytes(out, "tools.0.type").Str)
			}
		})
	}
}

// The production shared adapter is authoritative for tool protocol semantics.
// Comparing it with the bounded WS path catches changes in which history
// kinds are interpreted and which raw fragments can pass through.
func TestWSRawInputToolAndPrepareDifferential(t *testing.T) {
	ordinary := grokClientToolProtocolRequest(false)
	_, inherited, err := adaptResponsesClientToolsForFunctionUpstreamWithMapping(ordinary, "Grok", apicompat.ResponsesClientToolMapping{})
	require.NoError(t, err)
	cases := []struct {
		name    string
		raw     []byte
		mapping apicompat.ResponsesClientToolMapping
	}{
		{"existing_custom_search_namespace", ordinary, apicompat.ResponsesClientToolMapping{}},
		{"nested_and_escaped_type", []byte(`{"model":"gpt-5","tools":[{"type":"custom","name":"fixture"}],"input":[{"type":"message","content":[{"type":"input_image","image_url":"data:image/png;base64,AAAA"},{"nested":{"t\u0079pe":"custom_tool_call","name":"fixture","call_id":"c","input":"x"}}]},{"type":"custom_tool_call_output","call_id":"c","output":[{"type":"input_image","image_url":"data:image/png;base64,BBBB"}]}]}`), apicompat.ResponsesClientToolMapping{}},
		{"standard_tool_output", []byte(`{"model":"gpt-5","tools":[{"type":"custom","name":"fixture"}],"input":[{"type":"custom_tool_call_output","id":"ctco_id","call_id":"c","output":[{"type":"input_text","text":"<>&"},{"type":"input_image","image_url":"data:image/png;base64,AAAA"},{"type":"input_image","image_url":"data:image/png;base64,BBBB"},{"type":"input_file","file_id":"f"}]}]}`), apicompat.ResponsesClientToolMapping{}},
		{"nested_tool_output", []byte(`{"model":"gpt-5","tools":[{"type":"custom","name":"fixture"}],"input":[{"type":"custom_tool_call_output","call_id":"c","output":[{"type":"input_image","image_url":"data:image/png;base64,AAAA","nested":{"type":"custom_tool_call","name":"fixture","input":"x","call_id":"nested"}}]}]}`), apicompat.ResponsesClientToolMapping{}},
		{"nonstandard_tool_output", []byte(`{"model":"gpt-5","tools":[{"type":"custom","name":"fixture"}],"input":[{"type":"custom_tool_call_output","call_id":"c","output":[{"type":" input_image ","image_url":"x"},"mixed"]},{"type":"custom_tool_call_output","call_id":"d","output":[{"type":"input_image","image_url":"\u0041"}]}]}`), apicompat.ResponsesClientToolMapping{}},
		{"discovery", []byte(`{"model":"gpt-5","tools":[{"type":"tool_search"}],"input":[{"type":"tool_search_output","call_id":"c","tools":[{"type":"namespace","name":"fixture","tools":[{"type":"function","name":"run","parameters":{"type":"object"}}]}]}]}`), apicompat.ResponsesClientToolMapping{}},
		{"inherited", []byte(`{"model":"gpt-5","input":[{"type":"custom_tool_call","call_id":"c","name":"apply_patch","input":"x"},{"type":"function_call","call_id":"n","namespace":"collaboration","name":"send_message","arguments":"{}"}]}`), inherited},
		{"duplicate_key", []byte(`{"model":"gpt-5","tools":[{"type":"custom","name":"fixture"}],"input":[{"type":"message","content":[{"type":"input_text","text":"first","text":"last"}]},{"type":"custom_tool_call","name":"fixture","call_id":"c","input":"x"}]}`), apicompat.ResponsesClientToolMapping{}},
		{"unicode_replacement", []byte(`{"model":"gpt-5","tools":[{"type":"custom","name":"fixture"}],"input":[{"type":"message","content":"\uD800 ` + string([]byte{0xff}) + `"},{"type":"custom_tool_call","name":"fixture","call_id":"c","input":"x"}]}`), apicompat.ResponsesClientToolMapping{}},
		{"nonarray", []byte(`{"model":"gpt-5","input":"hello","reasoning":{"effort":"none"},"type":"response.create","generate":true,"previous_response_id":"resp_1"}`), apicompat.ResponsesClientToolMapping{}},
		{"error", []byte(`{"model":"gpt-5","tools":[{"type":"custom","name":"fixture"},{"type":"function","name":"fixture"}],"input":[]}`), apicompat.ResponsesClientToolMapping{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			budget := pkghttputil.NewBodyMemoryBudget(32 << 20)
			root, done := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
			defer done()
			ctx, release, err := pkghttputil.BeginWSRequestBodyMemory(root, 64<<10)
			require.NoError(t, err)
			defer release()
			source, err := pkghttputil.ReserveWSBodyMemoryOwner(ctx, int64(len(tc.raw)))
			require.NoError(t, err)
			defer func() { source.Drop() }()
			mem := newWSMaterializer(ctx)
			defer mem.close()
			want, wantMapping, wantErr := adaptResponsesClientToolsForFunctionUpstreamWithMapping(tc.raw, "OpenAI", tc.mapping)
			got, gotMapping, gotErr := adaptResponsesClientToolsForFunctionUpstreamWithMemory(tc.raw, "OpenAI", tc.mapping, mem)
			require.Equal(t, wantErr == nil, gotErr == nil)
			if wantErr != nil {
				require.Equal(t, wantErr.Error(), gotErr.Error())
			} else {
				require.JSONEq(t, string(want), string(got))
				require.Equal(t, wantMapping, gotMapping)
			}
			mem.close()
			account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
			want, err = prepareOpenAIWSHTTPBridgeBody(account, tc.raw)
			require.NoError(t, err)
			actual, owner, err := prepareOpenAIWSHTTPBridgeBodyWithMemory(ctx, account, tc.raw)
			require.NoError(t, err)
			require.JSONEq(t, string(want), string(actual))
			owner.Drop()
			source.Drop()
			source = nil
			release()
			require.Zero(t, budget.Snapshot().Used)
		})
	}
}
