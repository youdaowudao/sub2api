package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type auditInputEquivalenceFixture struct {
	name     string
	protocol string
	body     []byte
}

// All bodies and media references are local synthetic fixtures. The tests do
// not contact an engine or attempt to suspend any existing safety checks.
func auditInputEquivalenceFixtures() []auditInputEquivalenceFixture {
	const image = "data:image/png;base64,AA=="
	const image2 = "data:image/png;base64,AQ=="
	makeFixture := func(name, protocol, body string) auditInputEquivalenceFixture {
		return auditInputEquivalenceFixture{name: name, protocol: protocol, body: []byte(body)}
	}
	return []auditInputEquivalenceFixture{
		makeFixture("anthropic", ContentModerationProtocolAnthropicMessages, `{"model":"synthetic","messages":[{"role":"user","content":"hello"},{"role":"assistant","content":"hi"},{"role":"user","content":[{"type":"text","text":"Please draw a blue cup."},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AA=="}}]}]}`),
		makeFixture("anthropic_history", ContentModerationProtocolAnthropicMessages, `{"messages":[{"role":"user","content":"Good morning"},{"role":"assistant","content":"Good morning"},{"role":"user","content":[{"type":"text","text":"  A paper   airplane "}]},{"role":"system","content":"Use concise answers"}]}`),
		makeFixture("chat", ContentModerationProtocolOpenAIChat, `{"model":"synthetic","messages":[{"role":"user","content":[{"type":"text","text":"Describe these colors."},{"type":"image_url","image_url":{"url":"`+image+`"}},{"type":"image_url","image_url":{"url":"`+image2+`"}}]}]}`),
		makeFixture("chat_text", ContentModerationProtocolOpenAIChat, `{"messages":[{"role":"user","content":"蓝色 杯子"},{"role":"assistant","content":"A cup"},{"role":"user","content":"  绿色\n 玻璃 "}]}`),
		makeFixture("responses_string", ContentModerationProtocolOpenAIResponses, `{"model":"synthetic","input":"Make a paper airplane."}`),
		makeFixture("responses_array", ContentModerationProtocolOpenAIResponses, `{"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"A mountain landscape"},{"type":"input_image","image_url":"`+image+`"}]}]}`),
		makeFixture("responses_object", ContentModerationProtocolOpenAIResponses, `{"input":{"type":"message","role":"user","content":[{"type":"input_text","text":"A quiet garden"}]}}`),
		makeFixture("gemini", ContentModerationProtocolGemini, `{"contents":[{"role":"user","parts":[{"text":"Describe a cup"},{"inlineData":{"mimeType":"image/png","data":"AA=="}}]}]}`),
		makeFixture("images", ContentModerationProtocolOpenAIImages, `{"prompt":"Draw a blue cup","images":["`+image+`","`+image2+`"]}`),
		makeFixture("system_one", ContentModerationProtocolTypeSafeSystemOne, `{"model":"synthetic","questions":{"q1":{"type":"noul","instructions":"Describe a blue cup"}},"state":"A green bowl"}`),
		makeFixture("alpha_search", "synthetic_default", `{"query":"Weather in Tokyo","model":"synthetic"}`),
		makeFixture("embeddings", "synthetic_default", `{"input":["red","green","blue"],"model":"synthetic"}`),
		makeFixture("video", "synthetic_default", `{"prompt":"A rolling ball","video_url":"https://example.invalid/sample.mp4","model":"synthetic"}`),
		makeFixture("audio", "synthetic_default", `{"input":"A short reading of Hello","model":"synthetic"}`),
		makeFixture("media", "synthetic_default", `{"prompt":"A blue cup","images":["`+image+`"]}`),
		makeFixture("empty", ContentModerationProtocolOpenAIResponses, ""),
		makeFixture("empty_object", ContentModerationProtocolOpenAIChat, "{}"),
		makeFixture("invalid_json", ContentModerationProtocolGemini, `{"contents":[`),
		makeFixture("long_text", ContentModerationProtocolOpenAIResponses, `{"input":"`+strings.Repeat("blue cup ", 2048)+`"}`),
	}
}

func requireAuditInputEqual(t *testing.T, expected, actual ContentModerationInput) {
	t.Helper()
	require.Equal(t, expected, actual, "complete deterministic extraction must be unchanged")
	require.Equal(t, expected.Hash(), actual.Hash(), "existing deterministic digest must be unchanged")
}

func TestContentModerationInputOfficialEquivalence(t *testing.T) {
	for _, f := range auditInputEquivalenceFixtures() {
		t.Run(f.name, func(t *testing.T) {
			requireAuditInputEqual(t, legacyAuditExtractInput(f.protocol, f.body), ExtractContentModerationInput(f.protocol, f.body))
			require.Equal(t, legacyAuditExtractText(f.protocol, f.body), ExtractContentModerationText(f.protocol, f.body))
			require.Equal(t, legacyAuditExtractKeywordText(f.protocol, f.body), extractContentModerationKeywordText(f.protocol, f.body))
		})
	}
}

func FuzzContentModerationInputOfficialEquivalence(f *testing.F) {
	for _, fixture := range auditInputEquivalenceFixtures() {
		f.Add(fixture.protocol, fixture.body)
	}
	f.Fuzz(func(t *testing.T, protocol string, body []byte) {
		requireAuditInputEqual(t, legacyAuditExtractInput(protocol, body), ExtractContentModerationInput(protocol, body))
		require.Equal(t, legacyAuditExtractKeywordText(protocol, body), extractContentModerationKeywordText(protocol, body))
	})
}
