//go:build !red_old

package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func requireOfficialCombinedAuditInputEqual(t *testing.T, protocol string, body []byte) {
	t.Helper()
	content, keywordText := extractContentModerationInputFast(protocol, body, true, true)
	requireAuditInputEqual(t, legacyAuditExtractInput(protocol, body), content)
	require.Equal(t, legacyAuditExtractKeywordText(protocol, body), keywordText,
		"both complete extraction results must match the old independent calls")
}

func TestContentModerationInputOfficialCombinedEquivalence(t *testing.T) {
	for _, f := range auditInputEquivalenceFixtures() {
		t.Run(f.name, func(t *testing.T) {
			requireOfficialCombinedAuditInputEqual(t, f.protocol, f.body)
		})
	}
	for _, f := range auditLocalEntryEquivalenceFixtures() {
		t.Run("local_"+f.name, func(t *testing.T) {
			requireOfficialCombinedAuditInputEqual(t, f.protocol, f.body)
		})
	}
}

func FuzzContentModerationInputOfficialCombinedEquivalence(f *testing.F) {
	for _, fixture := range append(auditInputEquivalenceFixtures(), auditLocalEntryEquivalenceFixtures()...) {
		f.Add(fixture.protocol, fixture.body)
	}
	f.Fuzz(func(t *testing.T, protocol string, body []byte) {
		requireOfficialCombinedAuditInputEqual(t, protocol, body)
	})
}

func TestContentModerationInputOfficialAllocations(t *testing.T) {
	// Fixed benign two-view fixture, constructed outside the allocation
	// window. No service, worker, log or mock is part of the measurement.
	image := "data:image/png;base64," + strings.Repeat("AAAA", 4096)
	text := strings.Repeat("Some blue cups on a table. ", 128)
	body := []byte(`{"messages":[{"role":"user","content":[{"type":"text","text":"` + text +
		`"},{"type":"image_url","image_url":{"url":"` + image + `"}}]}]}`)
	protocol := ContentModerationProtocolOpenAIChat
	var oldContent, combinedContent ContentModerationInput
	var oldKeyword, combinedKeyword, firstOnlyKeyword string
	oldBoth := testing.AllocsPerRun(20, func() {
		oldKeyword = legacyAuditExtractKeywordText(protocol, body)
		oldContent = legacyAuditExtractInput(protocol, body)
	})
	newBoth := testing.AllocsPerRun(20, func() {
		combinedContent, combinedKeyword = extractContentModerationInputFast(protocol, body, true, true)
	})
	oldFirstOnly := testing.AllocsPerRun(20, func() {
		firstOnlyKeyword = legacyAuditExtractKeywordText(protocol, body)
	})
	requireAuditInputEqual(t, oldContent, combinedContent)
	require.Equal(t, oldKeyword, combinedKeyword)
	require.Equal(t, oldKeyword, firstOnlyKeyword)
	require.LessOrEqual(t, newBoth, oldBoth, "complete two-view preparation should not allocate more objects on the fixed fixture")
	t.Logf("allocation counts (not bytes or peak/RSS): old two-view %.0f, new two-view %.0f, old first-only %.0f, new vs first-only %+.0f", oldBoth, newBoth, oldFirstOnly, newBoth-oldFirstOnly)
}
