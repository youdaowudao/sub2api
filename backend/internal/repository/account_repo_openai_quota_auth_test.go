//go:build !red_old

package repository

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAccountRepository_SetOpenAIOAuthErrorIfCredentialsUnchanged(t *testing.T) {
	for _, affected := range []int64{0, 1} {
		exec := &recordingSQLExecutor{result: rowsAffectedResult(affected)}
		repo := newAccountRepositoryWithSQL(nil, exec, nil)
		proxyID := int64(17)
		applied, err := repo.SetOpenAIOAuthErrorIfCredentialsUnchanged(context.Background(), 42,
			map[string]any{"access_token": "observed"}, &proxyID, "revoked")
		require.NoError(t, err)
		require.Equal(t, affected == 1, applied)
		require.Len(t, exec.execQueries, 1)
		sql := normalizeSQLWhitespace(exec.execQueries[0])
		require.Contains(t, sql, "schedulable = FALSE")
		require.Contains(t, sql, "a.status = $6")
		require.Contains(t, sql, "a.credentials = $7::jsonb")
		require.Contains(t, sql, "a.proxy_id IS NOT DISTINCT FROM $8")
		require.Contains(t, sql, "INSERT INTO scheduler_outbox")
		require.Contains(t, sql, "FROM updated")
		require.Equal(t, []any{service.StatusError, "revoked", int64(42), service.PlatformOpenAI,
			service.AccountTypeOAuth, service.StatusActive, `{"access_token":"observed"}`, &proxyID,
			service.SchedulerOutboxEventAccountChanged}, exec.execArgs[0])
	}
}
