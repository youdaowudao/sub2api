//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Exercise the actual API-key compatibility functions with an owned large
// input. The original decoder reserve is several times the image size; a
// small-envelope edit or a no-op must fit comfortably in this budget.
func TestWSNativeMemoryCompatibilityWithinBudget(t *testing.T) {
	image := `{"type":"message","role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,` + strings.Repeat("A", 1<<20) + `"}]}`
	account := passthroughLifecycleAccount()
	cfg := passthroughLifecycleConfig()
	type transform func([]byte, *wsMaterializer) ([]byte, bool, error)
	compatibility := func(body []byte, mem *wsMaterializer) ([]byte, bool, error) {
		return normalizeOpenAIResponsesWebSocketCompatibilityBodyWithConfig(cfg, body, account, false, mem)
	}
	compaction := func(body []byte, mem *wsMaterializer) ([]byte, bool, error) {
		return NormalizeCompactionTriggerInputOrder(body, mem)
	}
	schema := func(body []byte, mem *wsMaterializer) ([]byte, bool, error) {
		return normalizeOpenAIResponseFormatSchemasBody(body, mem)
	}
	reasoning := func(body []byte, mem *wsMaterializer) ([]byte, bool, error) {
		return normalizeOpenAIResponsesReasoningContentReplayWithMemory(body, mem)
	}
	for _, tc := range []struct {
		name, fields, before, after string
		run                         transform
		changed                     bool
	}{
		{name: "ordinary", run: compatibility},
		{name: "literal_trigger_instructions", fields: `,"instructions":"ordinary compaction_trigger documentation"`, run: compatibility},
		{name: "literal_trigger_input", before: `{"type":"message","role":"user","content":"compaction_trigger and compaction_trigger"},`, run: compatibility},
		{name: "escaped_ascii", fields: `,"instructions":"ordinary \u0041"`, run: compatibility},
		{name: "terminal_trigger", after: `,{"type":"compaction_trigger"}`, run: compatibility},
		{name: "no_op_schema", fields: `,"text":{"format":{"type":"json_schema","schema":{"type":"object","properties":{}}}}`, run: schema},
		{name: "real_compaction", before: `{"type":"compaction_trigger"},`, run: compaction, changed: true},
		{name: "real_compaction_escaped_type_and_valid_pair", fields: `,"instructions":"valid smile \ud83d\ude00"`, before: `{"type":"\u0063ompaction_trigger"},`, run: compaction, changed: true},
		{name: "real_schema", fields: `,"text":{"format":{"type":"json_schema","schema":{"properties":{"x":{"type":"array","uniqueItems":true}},"minProperties":1}}}`, run: schema, changed: true},
		{name: "both_schema_fields", fields: `,"text":{"format":{"type":"json_schema","schema":{"properties":{}}}},"response_format":{"type":"json_schema","json_schema":{"schema":{"items":{"type":"string","uniqueItems":true}}}}`, run: schema, changed: true},
		{name: "reasoning_content_escaped_key", before: `{"type":"reasoning","encrypted_content":"fixture","summary":[],"\u0063ontent":[{"type":"reasoning_text","text":"synthetic"}]},`, run: reasoning, changed: true},
		{name: "official_reasoning_replay", before: `{"type":"reasoning","summary":[],"encrypted_content":"fixture","content":[{"type":"reasoning_text","text":"synthetic"}]},`, run: compatibility, changed: true},
		{name: "reasoning_content", before: `{"type":"reasoning","id":"rs_fixture","summary":[],"encrypted_content":"fixture","content":[{"type":"reasoning_text","text":"synthetic"}]},`, run: reasoning, changed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(fmt.Sprintf(`{"type":"response.create","model":"gpt-5.1","store":false,"stream":true,"previous_response_id":"resp_fixture"%s,"input":[%s%s%s]}`, tc.fields, tc.before, image, tc.after))
			require.True(t, json.Valid(body))
			// The source owner represents the already received frame. This
			// isolates transformation memory from the separately tested read.
			budget := pkghttputil.NewBodyMemoryBudgetWithLimits(32<<20, 16<<20, 3<<20, 8<<20)
			root, releaseRoot := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
			defer releaseRoot()
			ctx, release, err := pkghttputil.BeginWSRequestBodyMemory(root, 4096, 1)
			require.NoError(t, err)
			defer release()
			raw, owner, err := pkghttputil.ReadWSBody(ctx, bytes.NewReader(body), int64(len(body)))
			require.NoError(t, err)
			defer owner.Drop()
			baseline := budget.Snapshot().WSUsed
			mem := newWSMaterializer(ctx)
			defer mem.close()
			out, changed, err := tc.run(raw, mem)
			require.NoError(t, err)
			require.NoError(t, mem.err)
			require.Equal(t, tc.changed, changed)
			require.Equal(t, body, raw, "the caller's body must remain immutable")
			if tc.name == "official_reasoning_replay" {
				require.False(t, gjson.GetBytes(out, "input.0.content").Exists())
				require.Equal(t, "fixture", gjson.GetBytes(out, "input.0.encrypted_content").String())
			}
			if !changed {
				require.Equal(t, body, out)
				require.Same(t, &raw[0], &out[0], "a no-op must borrow the identical source bytes")
				require.Less(t, budget.Snapshot().WSUsed-baseline, int64(len(body))/4)
			} else {
				// HTTP/no-budget implementation provides an independent existing
				// semantic reference, including order and json.Number precision.
				want, wantChanged, err := tc.run(raw, nil)
				require.NoError(t, err)
				require.True(t, wantChanged)
				var wantValue, gotValue map[string]any
				require.NoError(t, decodeOpenAIJSONUseNumber(want, &wantValue))
				require.NoError(t, decodeOpenAIJSONUseNumber(out, &gotValue))
				require.Equal(t, wantValue, gotValue)
			}
			mem.close()
			require.Equal(t, baseline, budget.Snapshot().WSUsed)
		})
	}
}

func TestWSNativeMemoryCompatibilityUnusualInput(t *testing.T) {
	// These fixtures exercise the pre-existing decode fallback. Preserve last
	// duplicate-key semantics, escape decoding, exact numbers, and parse errors.
	for _, tc := range []struct {
		name, body string
		run        func([]byte, *wsMaterializer) ([]byte, bool, error)
	}{
		{"duplicate schema", `{"text":{"format":{"type":"json_schema","schema":{"minProperties":1}}},"text":{"format":{"type":"json_schema","schema":{"type":"object","properties":{}}}}}`, func(b []byte, m *wsMaterializer) ([]byte, bool, error) {
			return normalizeOpenAIResponseFormatSchemasBody(b, m)
		}},
		{"nested duplicate schema", `{"text":{"format":{"type":"json_schema","schema":{"properties":{"x":{"type":"array","uniqueItems":true}},"properties":{"y":{"type":"string"}}}}},"metadata":{"k":1,"k":2}}`, func(b []byte, m *wsMaterializer) ([]byte, bool, error) {
			return normalizeOpenAIResponseFormatSchemasBody(b, m)
		}},
		{"escaped schema type", `{"text":{"format":{"type":"json_\u0073chema","schema":{"items":{"type":"string","uniqueItems":true}}}},"n":9007199254740993}`, func(b []byte, m *wsMaterializer) ([]byte, bool, error) {
			return normalizeOpenAIResponseFormatSchemasBody(b, m)
		}},
		{"duplicate reasoning content", `{"input":[{"type":"reasoning","content":[{"text":"first"}],"content":[]}]}`, func(b []byte, m *wsMaterializer) ([]byte, bool, error) {
			return normalizeOpenAIResponsesReasoningContentReplayWithMemory(b, m)
		}},
		{"reasoning escaped type", `{"input":[{"type":"\u0072easoning","content":[{"text":"first"}],"encrypted_content":"fixture","summary":[]}],"n":9007199254740993}`, func(b []byte, m *wsMaterializer) ([]byte, bool, error) {
			return normalizeOpenAIResponsesReasoningContentReplayWithMemory(b, m)
		}},
		{"reasoning malformed json", `{"input":[{"type":"reasoning","content":[{"text":"first"}]}],"n":`, func(b []byte, m *wsMaterializer) ([]byte, bool, error) {
			return normalizeOpenAIResponsesReasoningContentReplayWithMemory(b, m)
		}},
		{"schema unpaired surrogate", `{"text":{"format":{"type":"json_schema","schema":{"properties":{}}}},"content":"\ud800"}`, func(b []byte, m *wsMaterializer) ([]byte, bool, error) {
			return normalizeOpenAIResponseFormatSchemasBody(b, m)
		}},
		{"reasoning invalid UTF8", "{\"input\":[{\"type\":\"reasoning\",\"content\":[{\"text\":\"first\"}]}],\"text\":\"\xff\"}", func(b []byte, m *wsMaterializer) ([]byte, bool, error) {
			return normalizeOpenAIResponsesReasoningContentReplayWithMemory(b, m)
		}},
		{"compaction valid surrogate pair", `{"input":[{"type":"compaction_trigger"},{"type":"message","content":"\ud83d\ude00"}]}`, func(b []byte, m *wsMaterializer) ([]byte, bool, error) {
			return NormalizeCompactionTriggerInputOrder(b, m)
		}},
		{"duplicate compaction", `{"input":[{"type":"compaction_trigger"},{"type":"message"}],"meta":{"k":1,"k":2}}`, func(b []byte, m *wsMaterializer) ([]byte, bool, error) {
			return NormalizeCompactionTriggerInputOrder(b, m)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			budget := pkghttputil.NewBodyMemoryBudgetWithLimits(16<<20, 12<<20, 8<<20, 8<<20)
			root, releaseRoot := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
			defer releaseRoot()
			ctx, release, err := pkghttputil.BeginWSRequestBodyMemory(root, 4096, 1)
			require.NoError(t, err)
			defer release()
			body := []byte(tc.body)
			mem := newWSMaterializer(ctx)
			defer mem.close()
			out, changed, err := tc.run(body, mem)
			want, wantChanged, wantErr := tc.run(body, nil)
			require.Equal(t, wantErr != nil, err != nil)
			require.Equal(t, wantChanged, changed)
			if err != nil || !changed {
				require.Equal(t, want, out)
			} else {
				var wantValue, gotValue map[string]any
				require.NoError(t, decodeOpenAIJSONUseNumber(want, &wantValue))
				require.NoError(t, decodeOpenAIJSONUseNumber(out, &gotValue))
				require.Equal(t, wantValue, gotValue)
				if tc.name == "schema unpaired surrogate" {
					require.NotContains(t, string(out), `\ud800`)
				}
				if tc.name == "reasoning invalid UTF8" {
					require.True(t, utf8.Valid(out))
				}
			}
		})
	}
}

func TestWSNativeMemoryManyEscapedItemTypes(t *testing.T) {
	item := `{"type":"\u006dessage","role":"user","content":"x"}`
	for _, tc := range []struct {
		name    string
		prefix  string
		count   int
		limit   int64
		changed bool
		run     func([]byte, *wsMaterializer) ([]byte, bool, error)
	}{
		{"compaction no-op", "", 1000, 1 << 20, false, func(b []byte, m *wsMaterializer) ([]byte, bool, error) {
			return NormalizeCompactionTriggerInputOrder(b, m)
		}},
		{"reasoning rewrite", `{"type":" \u0072easoning ","content":[{"text":"fixture"}]},`, 1000, 1 << 20, true, func(b []byte, m *wsMaterializer) ([]byte, bool, error) {
			return normalizeOpenAIResponsesReasoningContentReplayWithMemory(b, m)
		}},
		{"api-key compatibility", "", 500, 6 << 20, false, func(b []byte, m *wsMaterializer) ([]byte, bool, error) {
			return normalizeOpenAIResponsesWebSocketCompatibilityBodyWithConfig(passthroughLifecycleConfig(), b, passthroughLifecycleAccount(), false, m)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"type":"response.create","model":"gpt-5.1","store":true,"input":[` + tc.prefix + strings.Repeat(item+",", tc.count-1) + item + `]}`)
			budget := pkghttputil.NewBodyMemoryBudgetWithLimits(32<<20, 16<<20, tc.limit, 16<<20)
			root, releaseRoot := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
			defer releaseRoot()
			ctx, release, err := pkghttputil.BeginWSRequestBodyMemory(root, 4096, 1)
			require.NoError(t, err)
			defer release()
			raw, owner, err := pkghttputil.CloneWSBody(ctx, body)
			require.NoError(t, err)
			defer owner.Drop()
			baseline := budget.Snapshot().WSUsed
			mem := newWSMaterializer(ctx)
			defer mem.close()
			out, changed, err := tc.run(raw, mem)
			require.NoError(t, err)
			require.NoError(t, mem.err)
			require.Equal(t, tc.changed, changed)
			if changed {
				want, wantChanged, err := tc.run(raw, nil)
				require.NoError(t, err)
				require.True(t, wantChanged)
				require.JSONEq(t, string(want), string(out))
			} else {
				require.Equal(t, raw, out)
			}
			mem.close()
			require.Equal(t, baseline, budget.Snapshot().WSUsed)
		})
	}
}

func TestWSNativeMemoryRequiredRewritesRespectBudget(t *testing.T) {
	for _, tc := range []struct {
		name, fields, prefix string
		run                  func([]byte, *wsMaterializer) ([]byte, bool, error)
	}{
		{"schema", `,"text":{"format":{"type":"json_schema","schema":{"properties":{}}}}`, "", func(b []byte, m *wsMaterializer) ([]byte, bool, error) {
			return normalizeOpenAIResponseFormatSchemasBody(b, m)
		}},
		{"reasoning", "", `{"type":"reasoning","content":[{"text":"fixture"}]},`, func(b []byte, m *wsMaterializer) ([]byte, bool, error) {
			return normalizeOpenAIResponsesReasoningContentReplayWithMemory(b, m)
		}},
		{"compaction", "", `{"type":"compaction_trigger"},`, func(b []byte, m *wsMaterializer) ([]byte, bool, error) {
			return NormalizeCompactionTriggerInputOrder(b, m)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"type":"response.create"` + tc.fields + `,"input":[` + tc.prefix + `{"type":"message","content":"` + strings.Repeat("A", 1<<20) + `"}]}`)
			// After the already-received source there is enough room for small
			// parsing work, but not the necessary independent edited body.
			budget := pkghttputil.NewBodyMemoryBudgetWithLimits(8<<20, 6<<20, int64(len(body))+(128<<10), 4<<20)
			root, releaseRoot := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
			defer releaseRoot()
			ctx, release, err := pkghttputil.BeginWSRequestBodyMemory(root, 4096, 1)
			require.NoError(t, err)
			defer release()
			raw, owner, err := pkghttputil.CloneWSBody(ctx, body)
			require.NoError(t, err)
			defer owner.Drop()
			baseline := budget.Snapshot().WSUsed
			mem := newWSMaterializer(ctx)
			defer mem.close()
			out, changed, err := tc.run(raw, mem)
			require.ErrorIs(t, err, pkghttputil.ErrRequestBodyMemoryBudget)
			require.False(t, changed)
			require.Equal(t, body, out)
			require.Equal(t, body, raw)
			mem.close()
			require.Equal(t, baseline, budget.Snapshot().WSUsed)
		})
	}
}
