//go:build integration && !red_old

package repository

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func storageFixtureAccepted(t *testing.T, repo service.VideoRelayRepository, hold float64) *service.VideoRelayTask {
	t.Helper()
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, hold)
	require.NoError(t, repo.Reserve(ctx, &task))
	sent, err := repo.AcquireSend(ctx, &task)
	require.NoError(t, err)
	accepted, err := repo.RecordSubmission(ctx, sent, "storage-fixture-request", "storage-fixture-video")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(context.Background(), "DELETE FROM video_relay_tasks WHERE task_id=$1", task.TaskID)
		require.NoError(t, err)
	})
	return accepted
}

func TestVideoRelayStorageSettlementAndLease(t *testing.T) {
	ctx := context.Background()
	db2 := videoRelayIndependentDB(t)
	repo := NewVideoRelayRepository(integrationDB)
	other := NewVideoRelayRepository(db2)
	worker := repo.(service.VideoRelayStorageRepository)
	worker2 := other.(service.VideoRelayStorageRepository)
	for _, hold := range []float64{5, 0} {
		task := storageFixtureAccepted(t, repo, hold)
		binding := &service.VideoRelayStorageBinding{Key: "private/videos/" + strings.TrimPrefix(task.TaskID, "video_") + ".mp4", Target: strings.Repeat("a", 64)}
		change := service.VideoRelaySettlement{Completed: true, AccountType: service.AccountTypeAPIKey, StorageBinding: binding}
		// Exercise failure on the very UPDATE that would attach the storage
		// marker, not a second transaction after charging.
		_, err := db2.ExecContext(ctx, "ALTER TABLE video_relay_tasks ADD CONSTRAINT video_storage_fixture_rollback CHECK (task_id <> "+pq.QuoteLiteral(task.TaskID)+" OR storage_state IS NULL)")
		require.NoError(t, err)
		_, result, settleErr := repo.Settle(ctx, task, change)
		_, err = db2.ExecContext(ctx, "ALTER TABLE video_relay_tasks DROP CONSTRAINT video_storage_fixture_rollback")
		require.NoError(t, err)
		require.Error(t, settleErr)
		require.Nil(t, result)
		held, err := repo.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
		require.NoError(t, err)
		require.Equal(t, service.VideoRelayHeld, held.BillingState)
		require.Empty(t, held.StorageState)
		assertVideoRelayFunds(t, db2, *task, 10-hold, hold, 0)

		_, result, err = repo.Settle(ctx, task, change)
		require.NoError(t, err)
		require.True(t, result.Applied)
		stored, err := repo.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
		require.NoError(t, err)
		require.Equal(t, service.VideoStoragePending, stored.StorageState)
		require.Equal(t, binding.Key, stored.StorageKey)
		require.Equal(t, binding.Target, stored.StorageTarget)
		require.NotNil(t, stored.SettledAt)
		require.Equal(t, *stored.SettledAt, *stored.StorageDueAt)
		require.Zero(t, stored.StorageAttempts)
		require.Nil(t, stored.StorageSize)
		assertVideoRelayFunds(t, db2, *task, 10-hold, 0, 1)

		change.StorageBinding = &service.VideoRelayStorageBinding{Key: "unrelated", Target: "different"}
		_, result, err = other.Settle(ctx, task, change)
		require.NoError(t, err)
		require.Nil(t, result)

		// Enabled/target do not gate cleaning an existing object, but they
		// do gate the attempt counter and any new transfer.
		disabled, err := worker.ClaimVideoStorage(ctx, binding.Target, false)
		require.NoError(t, err)
		require.NotNil(t, disabled)
		require.Equal(t, task.TaskID, disabled.TaskID)
		require.False(t, disabled.StorageMayTransfer)
		require.Zero(t, disabled.StorageAttempts)
		ok, err := worker.PrepareVideoStoragePut(ctx, disabled, 24)
		require.NoError(t, err)
		require.False(t, ok)
		now := disabled.StorageReadAt
		ok, err = worker.FinishVideoStorage(ctx, disabled, service.VideoRelayStorageFinish{State: service.VideoStoragePending, DueAt: &now, Reason: "disabled"})
		require.NoError(t, err)
		require.True(t, ok)

		type outcome struct {
			task *service.VideoRelayTask
			err  error
		}
		start, done := make(chan struct{}), make(chan outcome, 2)
		for _, w := range []service.VideoRelayStorageRepository{worker, worker2} {
			go func(w service.VideoRelayStorageRepository) {
				<-start
				got, err := w.ClaimVideoStorage(ctx, binding.Target, true)
				done <- outcome{got, err}
			}(w)
		}
		close(start)
		var claims []*service.VideoRelayTask
		for range 2 {
			got := <-done
			require.NoError(t, got.err)
			if got.task != nil {
				claims = append(claims, got.task)
			}
		}
		require.Len(t, claims, 1)
		old := claims[0]
		require.Equal(t, task.TaskID, old.TaskID)
		require.True(t, old.StorageMayTransfer)
		require.Equal(t, 1, old.StorageAttempts)
		require.InDelta(t, 30*time.Minute.Seconds(), old.StorageDueAt.Sub(old.StorageReadAt).Seconds(), 0.01)

		// Force a lease expiry in this isolated row, acquire it from the
		// other DB connection, and keep the persisted PUT intent.
		ok, err = worker.PrepareVideoStoragePut(ctx, old, 24)
		require.NoError(t, err)
		require.True(t, ok)
		_, err = db2.ExecContext(ctx, "UPDATE video_relay_tasks SET storage_due_at=clock_timestamp()-interval '1 second' WHERE task_id=$1", task.TaskID)
		require.NoError(t, err)
		fresh, err := worker2.ClaimVideoStorage(ctx, binding.Target, true)
		require.NoError(t, err)
		require.NotNil(t, fresh)
		require.Equal(t, 2, fresh.StorageAttempts)
		require.NotNil(t, fresh.StorageSize)
		require.Equal(t, int64(24), *fresh.StorageSize)
		ok, err = worker.PrepareVideoStoragePut(ctx, old, 25)
		require.NoError(t, err)
		require.False(t, ok)
		ok, err = worker.FinishVideoStorage(ctx, old, service.VideoRelayStorageFinish{State: service.VideoStorageFailed})
		require.NoError(t, err)
		require.False(t, ok)
		expiry := fresh.SettledAt.Add(service.VideoRelayRetention)
		ok, err = worker2.FinishVideoStorage(ctx, fresh, service.VideoRelayStorageFinish{State: service.VideoStorageStored, DueAt: &expiry, Version: "fixture-version"})
		require.NoError(t, err)
		require.True(t, ok)
		ready, err := repo.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
		require.NoError(t, err)
		require.Equal(t, service.VideoStorageStored, ready.StorageState)
		require.Equal(t, expiry, *ready.StorageDueAt)
		require.Equal(t, "fixture-version", ready.StorageVersion)
		require.Equal(t, binding.Key, ready.StorageKey)
		assertVideoRelayFunds(t, db2, *task, 10-hold, 0, 1)

		// Cleanup remains eligible when disabled; no new transfer is counted.
		_, err = db2.ExecContext(ctx, "UPDATE video_relay_tasks SET settled_at=clock_timestamp()-interval '169 hours',storage_due_at=clock_timestamp()-interval '1 second' WHERE task_id=$1", task.TaskID)
		require.NoError(t, err)
		cleanup, err := worker.ClaimVideoStorage(ctx, binding.Target, false)
		require.NoError(t, err)
		require.NotNil(t, cleanup)
		require.Equal(t, service.VideoStorageStored, cleanup.StorageState)
		require.False(t, cleanup.StorageMayTransfer)
		require.Equal(t, 2, cleanup.StorageAttempts)
		ok, err = worker.FinishVideoStorage(ctx, cleanup, service.VideoRelayStorageFinish{State: service.VideoStorageStored, Reason: "cleanup_failed", Version: cleanup.StorageVersion, RetryCleanup: true})
		require.NoError(t, err)
		require.True(t, ok)
		var delay float64
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT EXTRACT(EPOCH FROM storage_due_at-clock_timestamp()) FROM video_relay_tasks WHERE task_id=$1", task.TaskID).Scan(&delay))
		require.InDelta(t, 3600, delay, 3)
	}
}

func TestVideoRelayStorageUnmanagedAndRefundNoBinding(t *testing.T) {
	ctx := context.Background()
	repo := NewVideoRelayRepository(integrationDB)
	legacy := storageFixtureAccepted(t, repo, 0)
	_, result, err := repo.Settle(ctx, legacy, service.VideoRelaySettlement{Completed: true})
	require.NoError(t, err)
	require.True(t, result.Applied)
	refunded := storageFixtureAccepted(t, repo, 5)
	binding := &service.VideoRelayStorageBinding{Key: "not-to-be-created", Target: "not-to-be-used"}
	_, result, err = repo.Settle(ctx, refunded, service.VideoRelaySettlement{FailureReason: service.VideoRelayUpstreamFailed, StorageBinding: binding})
	require.NoError(t, err)
	require.True(t, result.Applied)
	_, result, err = repo.Settle(ctx, refunded, service.VideoRelaySettlement{Completed: true, StorageBinding: binding})
	require.NoError(t, err)
	require.Nil(t, result)
	for _, task := range []*service.VideoRelayTask{legacy, refunded} {
		var state, key sql.NullString
		var due sql.NullTime
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT storage_state,storage_key,storage_due_at FROM video_relay_tasks WHERE task_id=$1", task.TaskID).Scan(&state, &key, &due))
		require.False(t, state.Valid)
		require.False(t, key.Valid)
		require.False(t, due.Valid)
	}
	assertVideoRelayFunds(t, integrationDB, *refunded, 10, 0, 0)
}
