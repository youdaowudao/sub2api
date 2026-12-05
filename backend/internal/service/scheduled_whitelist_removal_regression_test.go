package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func manualRemovalRegressionFixture() (*Account, *WhitelistBatchState) {
	a := &Account{ID: 9, Platform: PlatformGemini, Type: AccountTypeAPIKey,
		Credentials: map[string]any{
			"model_mapping":       map[string]any{"gemini-good": "gemini-good", "gemini-bad": "gemini-bad", "gemini-unknown": "gemini-unknown"},
			"model_mapping_order": []any{"gemini-good", "gemini-bad", "gemini-unknown"},
		}, Extra: map[string]any{ScheduledWhitelistExtraKey: map[string]any{"scope_revision": "fixture-scope"}}}
	first := time.Now().Add(-3 * time.Minute)
	attempt := func(model, status string, at time.Time) WhitelistAttempt {
		return WhitelistAttempt{Model: model, Status: status, FinishedAt: at, WireProof: "synthetic-wire-proof"}
	}
	b := &WhitelistBatchState{RunID: "fixture-run", ScopeRevision: "fixture-scope", ConnectionProof: WhitelistConnectionProof(a),
		Models: []WhitelistModelResult{
			{Model: "gemini-good", Status: "success", Attempts: []WhitelistAttempt{attempt("gemini-good", "success", first)}},
			{Model: "gemini-bad", Status: "failure", Attempts: []WhitelistAttempt{attempt("gemini-bad", "failure", first), attempt("gemini-bad", "failure", first.Add(2*time.Minute))}},
			{Model: "gemini-unknown", Status: "unknown", Attempts: []WhitelistAttempt{{Model: "gemini-unknown", Status: "unknown", Error: "incomplete response", FinishedAt: first}}},
		}}
	return a, b
}

func TestManualWhitelistRemovalPreservesUnknownModels(t *testing.T) {
	a, b := manualRemovalRegressionFixture()
	remove, reason := ManualWhitelistRemovalModels(a, b)
	require.Empty(t, reason, "one incomplete result must not block confirmed removals")
	require.Equal(t, []string{"gemini-bad"}, remove)
	require.Equal(t, "unknown", b.Models[2].Status)
	require.Len(t, b.Models[2].Attempts, 1, "filtering must neither erase nor fabricate evidence")
}

func TestManualWhitelistRemovalStillRejectsUnfinishedModels(t *testing.T) {
	for _, state := range []string{"pending", "waiting_retry", "running"} {
		t.Run(state, func(t *testing.T) {
			a, b := manualRemovalRegressionFixture()
			b.Models[2].Status = state
			remove, reason := ManualWhitelistRemovalModels(a, b)
			require.Empty(t, remove)
			require.Equal(t, "incomplete", reason)
		})
	}
}
