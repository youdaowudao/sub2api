package repository

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestSchedulerWhitelistProjectionKeepsOnlyPausedModelKeys(t *testing.T) {
	original := map[string]any{service.ScheduledWhitelistExtraKey: map[string]any{"scope_revision": "private-version", "paused": map[string]any{"a": map[string]any{"run_id": "private-run", "reason": "upstream complaint"}}}}
	projected := filterSchedulerExtra(original)
	expected := map[string]any{service.ScheduledWhitelistExtraKey: map[string]any{"paused": map[string]any{"a": true}}}
	require.Equal(t, expected, projected)
	require.Equal(t, expected, filterSchedulerExtra(projected), "reprojection must preserve the gate")
	account := &service.Account{Platform: service.PlatformGemini, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true,
		Credentials: map[string]any{"model_mapping": map[string]any{"a": "a", "b": "b"}}, Extra: projected}
	require.False(t, account.IsSchedulableForModelWithContext(context.Background(), "a"))
	require.True(t, account.IsSchedulableForModelWithContext(context.Background(), "b"))
}
