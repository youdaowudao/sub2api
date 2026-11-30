//go:build !red_old

package repository

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAccountRepository_BalanceConditionalUpdateAndOutbox(t *testing.T) {
	account := &service.Account{
		ID:          42,
		Platform:    service.PlatformOpenAI,
		Type:        service.AccountTypeAPIKey,
		Status:      service.StatusActive,
		Schedulable: true,
		Credentials: map[string]any{"pool_mode": true, "api_key": "fixture"},
	}
	until := time.Now().Add(10 * time.Minute)
	for _, test := range []struct {
		name    string
		rows    int64
		applied bool
		calls   int
		err     error
	}{
		{name: "condition missed", rows: 0, calls: 1},
		{name: "winner", rows: 1, applied: true, calls: 2},
		{name: "update failed", err: errors.New("database unavailable"), calls: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			exec := &recordingSQLExecutor{result: rowsAffectedResult(test.rows), err: test.err}
			repo := newAccountRepositoryWithSQL(nil, exec, nil)
			applied, err := repo.SetBalanceTempUnschedulableIfEligible(context.Background(), account, until, "balance")
			require.ErrorIs(t, err, test.err)
			require.Equal(t, test.applied, applied)
			require.Len(t, exec.execQueries, test.calls)
			query := normalizeSQLWhitespace(exec.execQueries[0])
			require.Contains(t, query, "UPDATE accounts SET temp_unschedulable_until = $1, temp_unschedulable_reason = $2")
			require.Contains(t, query, "id = $3 AND deleted_at IS NULL")
			require.Contains(t, query, "status = $4 AND platform = $5 AND type = $6 AND schedulable IS TRUE")
			require.Contains(t, query, "parent_account_id IS NULL")
			require.Contains(t, query, "credentials = $7::jsonb")
			require.Contains(t, query, "temp_unschedulable_until IS NULL OR temp_unschedulable_until <= NOW()")
			require.NotContains(t, query, "fixture", "credentials must only be parameterized")
			require.NotContains(t, query, "scheduler_outbox", "preserve the old independent UPDATE and INSERT semantics")
			require.Equal(t, []any{until, "balance", account.ID, service.StatusActive, account.Platform, account.Type, `{"api_key":"fixture","pool_mode":true}`}, exec.execArgs[0])
			if applied {
				require.Contains(t, exec.execQueries[1], "INSERT INTO scheduler_outbox")
				require.Equal(t, service.SchedulerOutboxEventAccountChanged, exec.execArgs[1][0])
				require.Equal(t, &account.ID, exec.execArgs[1][1])
			}
		})
	}
}

func TestAccountRepository_BalanceOutboxFailureDoesNotUndoPause(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	mock.ExpectExec("UPDATE accounts").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO scheduler_outbox").WillReturnError(errors.New("outbox unavailable"))
	repo := newAccountRepositoryWithSQL(nil, db, nil)
	account := &service.Account{ID: 42, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Credentials: map[string]any{"pool_mode": true}}
	applied, err := repo.SetBalanceTempUnschedulableIfEligible(context.Background(), account, time.Now().Add(10*time.Minute), "balance")
	require.NoError(t, err)
	require.True(t, applied, "a durable account pause is not rolled back when outbox insertion fails")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAccountRepository_BalanceInvalidCredentialSnapshotDoesNotWrite(t *testing.T) {
	exec := &recordingSQLExecutor{}
	repo := newAccountRepositoryWithSQL(nil, exec, nil)
	account := &service.Account{Credentials: map[string]any{"invalid": func() {}}}
	applied, err := repo.SetBalanceTempUnschedulableIfEligible(context.Background(), account, time.Now(), "balance")
	require.Error(t, err)
	require.False(t, applied)
	require.Empty(t, strings.Join(exec.execQueries, ""))
}
