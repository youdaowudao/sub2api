//go:build unit

package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// These regressions deliberately use the pre-existing conversion entry points,
// so RED exercises missing behavior rather than a newly introduced API.
func TestBatch3ToolResultPDFHistory(t *testing.T) {
	for _, multimodal := range []bool{false, true} {
		for _, final := range []bool{false, true} {
			name := "legacy"
			if multimodal {
				name = "multimodal"
			}
			if final {
				name += "/final"
			} else {
				name += "/intermediate"
			}
			t.Run(name, func(t *testing.T) {
				var messages []any
				require.NoError(t, json.Unmarshal([]byte(`[
					{"role":"assistant","content":[{"type":"tool_use","id":"read_pdf","name":"Read","input":{}}]},
					{"role":"user","content":[{"type":"tool_result","tool_use_id":"read_pdf","content":[
						{"type":"text","text":"PDF file read"},
						{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERi0xLjQK"}}
					]}]}
				]`), &messages))
				if !final {
					messages = append(messages, map[string]any{"role": "assistant", "content": "Read complete"})
				}
				contents, err := convertClaudeMessagesToGeminiContents(messages, map[string]string{}, multimodal)
				require.NoError(t, err)
				encoded, err := json.Marshal(contents)
				require.NoError(t, err)
				got := gjson.ParseBytes(encoded)
				require.Len(t, got.Array(), 3)
				require.Equal(t, "Read", got.Get("1.parts.0.functionResponse.name").String())
				require.Equal(t, "PDF file read", got.Get("1.parts.0.functionResponse.response.content").String())
				require.False(t, got.Get("1.parts.0.functionResponse.parts").Exists(), "PDF cannot occupy the image-only functionResponse.parts")
				pdfPath := "1.parts.1.inlineData"
				if final {
					require.Len(t, got.Get("1.parts").Array(), 1)
					require.Equal(t, "user", got.Get("2.role").String())
					pdfPath = "2.parts.0.inlineData"
				} else {
					require.Len(t, got.Get("1.parts").Array(), 2)
					require.Equal(t, "model", got.Get("2.role").String())
				}
				require.Equal(t, "application/pdf", got.Get(pdfPath+".mimeType").String())
				require.Equal(t, "JVBERi0xLjQK", got.Get(pdfPath+".data").String())
			})
		}
	}
}

func TestBatch3ToolResultOrderErrorAndSignature(t *testing.T) {
	var messages []any
	require.NoError(t, json.Unmarshal([]byte(`[
		{"role":"assistant","content":[
			{"type":"thinking","thinking":"private","signature":"do-not-forward-thinking-signature"},
			{"type":"tool_use","id":"a","name":"Read","input":{"file":"a"},"signature":"existing-tool-signature"},
			{"type":"tool_use","id":"b","name":"Read","input":{"file":"b"}}
		]},
		{"role":"assistant","content":[{"type":"thinking","thinking":"discarded turn","signature":"discarded-signature"}]},
		{"role":"user","content":[
			{"type":"tool_result","tool_use_id":"unknown1","content":"unknown first"},
			{"type":"text","text":"keep this position"},
			{"type":"tool_result","tool_use_id":"b","content":"B failed","is_error":true},
			{"type":"tool_result","tool_use_id":"unknown2","content":"unknown second"},
			{"type":"tool_result","tool_use_id":"a","content":"A succeeded"}
		]},
		{"role":"assistant","content":"done"}
	]`), &messages))
	contents, err := convertClaudeMessagesToGeminiContents(messages, map[string]string{}, true)
	require.NoError(t, err)
	encoded, err := json.Marshal(contents)
	require.NoError(t, err)
	got := gjson.ParseBytes(encoded)
	require.Len(t, got.Get("0.parts").Array(), 2, "thinking blocks remain discarded")
	require.Equal(t, "existing-tool-signature", got.Get("0.parts.0.thoughtSignature").String())
	require.Equal(t, geminiDummyThoughtSignature, got.Get("0.parts.1.thoughtSignature").String())
	require.NotContains(t, string(encoded), "do-not-forward-thinking-signature")
	require.Equal(t, "A succeeded", got.Get("1.parts.0.functionResponse.response.content").String())
	require.Equal(t, "keep this position", got.Get("1.parts.1.text").String())
	require.Equal(t, "B failed", got.Get("1.parts.2.functionResponse.response.error").String())
	require.False(t, got.Get("1.parts.2.functionResponse.response.content").Exists())
	require.Equal(t, "unknown first", got.Get("1.parts.3.functionResponse.response.content").String())
	require.Equal(t, "unknown second", got.Get("1.parts.4.functionResponse.response.content").String())
}

func TestBatch3AntigravityGeminiPDFSharedConverter(t *testing.T) {
	body := []byte(`{"model":"gemini-4-hydrogen","max_tokens":64,"messages":[
		{"role":"user","content":"read PDF"},
		{"role":"assistant","content":[{"type":"tool_use","id":"pdf","name":"Read","input":{}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"pdf","content":[
			{"type":"text","text":"PDF file read"},
			{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERi0xLjQK"}}
		]}]}
	]}`)
	var req antigravity.ClaudeRequest
	require.NoError(t, json.Unmarshal(body, &req))
	svc := &AntigravityGatewayService{}
	converted, err := svc.buildAntigravityCompatGeminiBody(context.Background(), body, &req, "synthetic-project", "gemini-4-hydrogen")
	require.NoError(t, err)
	contents := gjson.GetBytes(converted, "request.contents").Array()
	require.Len(t, contents, 4)
	require.Equal(t, "Read", contents[2].Get("parts.0.functionResponse.name").String())
	require.False(t, contents[2].Get("parts.0.functionResponse.parts").Exists())
	require.Equal(t, "user", contents[3].Get("role").String())
	require.Equal(t, "application/pdf", contents[3].Get("parts.0.inlineData.mimeType").String())
	require.Equal(t, "JVBERi0xLjQK", contents[3].Get("parts.0.inlineData.data").String())
}
