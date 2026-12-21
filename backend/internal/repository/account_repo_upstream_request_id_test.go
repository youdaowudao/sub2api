//go:build !red_old

package repository

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestUpstreamRequestIDDetectionSaveFailureRetriesFirstDecision(t *testing.T) {
	client, mock := newOllamaCloudUsageRepositoryTestClient(t)
	repo := newAccountRepositoryWithSQL(client, nil, nil)
	account := &service.Account{ID: 12}
	first := map[string]any{"checked": true, "header": "X-Client-Request-ID"}
	update := regexp.QuoteMeta("UPDATE accounts")
	mock.ExpectExec(update).
		WithArgs(int64(12), "null", sqlmock.AnyArg(), "").
		WillReturnError(errors.New("fixture temporary database failure"))
	saved, err := repo.SaveUpstreamRequestIDDetection(context.Background(), account, first)
	require.Error(t, err)
	require.Nil(t, saved)
	later := map[string]any{"checked": true, "header": "X-Oneapi-Request-Id"}
	// Normal requests during recovery do not issue writes or select a new header.
	saved, err = repo.SaveUpstreamRequestIDDetection(context.Background(), account, later)
	require.NoError(t, err)
	require.Nil(t, saved)

	key := upstreamRequestIDAttemptKey{accountID: account.ID, expected: "null"}
	raw, ok := repo.upstreamRequestIDAttempts.Load(key)
	require.True(t, ok)
	attempt, ok := raw.(upstreamRequestIDAttempt)
	require.True(t, ok)
	attempt.retryAt = time.Now().Add(-time.Second)
	repo.upstreamRequestIDAttempts.Store(key, attempt)
	mock.ExpectExec(update).
		WithArgs(int64(12), "null", `{"checked":true,"header":"X-Client-Request-ID"}`, "").
		WillReturnResult(sqlmock.NewResult(0, 1))
	saved, err = repo.SaveUpstreamRequestIDDetection(context.Background(), account, later)
	require.NoError(t, err)
	require.Equal(t, first, saved)
	saved, err = repo.SaveUpstreamRequestIDDetection(context.Background(), account, later)
	require.NoError(t, err)
	require.Equal(t, first, saved)
	require.NoError(t, mock.ExpectationsWereMet())
}
