package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// These benign request representations match the existing local handler
// fixtures and media audit bodies. In particular they supplement generic
// extractor fixtures with the actual local representations.
func auditLocalEntryEquivalenceFixtures() []auditInputEquivalenceFixture {
	return []auditInputEquivalenceFixture{
		// openai_alpha_search_test.go: request accepted by the routing fixture.
		{name: "alpha_search", protocol: "openai_alpha_search", body: []byte(`{"id":"fixture-session","model":"synthetic-search","commands":{"search_query":[{"q":"Weather in Tokyo"}]}}`)},
		// openai_embeddings_test.go: existing batch request fields.
		{name: "embeddings", protocol: "openai_embeddings", body: []byte(`{"model":"synthetic-embedding","input":["hello","world"],"encoding_format":"float","dimensions":256}`)},
		{name: "video_relay", protocol: ContentModerationProtocolOpenAIImages, body: (VideoRelayRequest{Prompt: "Ocean waves"}).ModerationBody()},
		{name: "media", protocol: ContentModerationProtocolOpenAIImages, body: (GrokMediaRequestInfo{Prompt: "Describe a blue cup", InputImageURLs: []string{"data:image/png;base64,AA=="}}).ModerationBody()},
		// grok_audio.go prepares the ordinary Chat message representation.
		{name: "audio", protocol: ContentModerationProtocolOpenAIChat, body: []byte(`{"messages":[{"role":"user","content":"Good morning"}]}`)},
	}
}

func TestOfficialAuditLocalEntryRepresentations(t *testing.T) {
	for _, fixture := range auditLocalEntryEquivalenceFixtures() {
		t.Run(fixture.name, func(t *testing.T) {
			requireAuditInputEqual(t, legacyAuditExtractInput(fixture.protocol, fixture.body), ExtractContentModerationInput(fixture.protocol, fixture.body))
			require.Equal(t, legacyAuditExtractText(fixture.protocol, fixture.body), ExtractContentModerationText(fixture.protocol, fixture.body))
			require.Equal(t, legacyAuditExtractKeywordText(fixture.protocol, fixture.body), extractContentModerationKeywordText(fixture.protocol, fixture.body))
		})
	}
}
