//go:build unit

package handler

import "github.com/Wei-Shaw/sub2api/internal/service"

// Keep the existing HTTP compatibility tests using their original helper names.
// The current and RED baseline service packages both expose these helpers.
func mayContainCodexCallOutputCandidate(body []byte, toolNames ...string) bool {
	return service.MayContainCodexCallOutputCandidate(body, toolNames...)
}

func normalizeCodexCallOutputBootstrap(body []byte, isCandidate func(map[string]any) bool, allowHistoricalContext bool) ([]byte, bool) {
	return service.NormalizeCodexCallOutputBootstrap(body, isCandidate, allowHistoricalContext)
}

func isCodexAutomationCandidate(item map[string]any) bool {
	return service.IsCodexAutomationCandidate(item)
}
