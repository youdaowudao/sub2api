package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

const videoRelayStorageColumns = `,COALESCE(storage_state,''),storage_due_at,COALESCE(storage_key,''),COALESCE(storage_target,''),
	storage_size,COALESCE(storage_version,''),storage_attempts,COALESCE(storage_error,'')`

func scanVideoRelayStorageTask(row interface{ Scan(...any) error }, claim bool) (*service.VideoRelayTask, error) {
	var storage service.VideoRelayTask
	fields := []any{&storage.StorageState, &storage.StorageDueAt, &storage.StorageKey, &storage.StorageTarget,
		&storage.StorageSize, &storage.StorageVersion, &storage.StorageAttempts, &storage.StorageError, &storage.StorageReadAt}
	if claim {
		fields = append(fields, &storage.StorageMayTransfer)
	}
	task, err := scanVideoRelayTask(row, fields...)
	if err != nil {
		return nil, err
	}
	task.StorageState, task.StorageDueAt, task.StorageKey, task.StorageTarget = storage.StorageState, storage.StorageDueAt, storage.StorageKey, storage.StorageTarget
	task.StorageSize, task.StorageVersion, task.StorageAttempts, task.StorageError = storage.StorageSize, storage.StorageVersion, storage.StorageAttempts, storage.StorageError
	task.StorageReadAt, task.StorageMayTransfer = storage.StorageReadAt, storage.StorageMayTransfer
	return task, nil
}

func (r *videoRelayRepository) ClaimVideoStorage(ctx context.Context, target string, enabled bool) (*service.VideoRelayTask, error) {
	task, err := scanVideoRelayStorageTask(r.db.QueryRowContext(ctx, `
		WITH clk AS MATERIALIZED (SELECT clock_timestamp() AS at),
		picked AS MATERIALIZED (
			SELECT t.task_id, clk.at,
				(t.storage_state='pending' AND $2::boolean AND t.storage_target=$1
				 AND t.settled_at+interval '12 hours'>clk.at AND t.storage_attempts<5) AS may_transfer
			FROM video_relay_tasks t CROSS JOIN clk
			WHERE t.storage_due_at<=clk.at AND t.billing_state='charged'
				AND t.storage_state IN ('pending','stored','failed')
			ORDER BY t.storage_due_at,t.task_id LIMIT 1 FOR NO KEY UPDATE OF t SKIP LOCKED
		), claimed AS (
			UPDATE video_relay_tasks t
			SET storage_due_at=p.at+interval '30 minutes',
				storage_attempts=t.storage_attempts+CASE WHEN p.may_transfer THEN 1 ELSE 0 END
			FROM picked p WHERE t.task_id=p.task_id
			RETURNING t.*,p.at AS claim_at,p.may_transfer
		)
		SELECT `+videoRelayColumns+videoRelayStorageColumns+`,claim_at,may_transfer FROM claimed`, target, enabled), true)
	if errors.Is(err, service.ErrVideoRelayNotFound) {
		return nil, nil
	}
	return task, err
}

const videoStorageLeasePredicate = `task_id=$1 AND storage_state=$2 AND storage_key=$3 AND storage_target=$4
	AND storage_due_at=$5 AND storage_due_at>clock_timestamp()`

func (r *videoRelayRepository) PrepareVideoStoragePut(ctx context.Context, task *service.VideoRelayTask, size int64) (bool, error) {
	if task.StorageDueAt == nil || task.StorageState != service.VideoStoragePending || !task.StorageMayTransfer || size <= 0 || size > 512*1024*1024 {
		return false, nil
	}
	result, err := r.db.ExecContext(ctx, `UPDATE video_relay_tasks SET storage_size=$6
		WHERE `+videoStorageLeasePredicate+` AND settled_at+interval '12 hours'>clock_timestamp()`,
		task.TaskID, task.StorageState, task.StorageKey, task.StorageTarget, task.StorageDueAt, size)
	return videoStorageUpdated(result, err)
}

func (r *videoRelayRepository) FinishVideoStorage(ctx context.Context, task *service.VideoRelayTask, finish service.VideoRelayStorageFinish) (bool, error) {
	if task.StorageDueAt == nil {
		return false, nil
	}
	result, err := r.db.ExecContext(ctx, `
		UPDATE video_relay_tasks SET storage_state=$6,storage_error=NULLIF($7,''),storage_version=NULLIF($8,''),
			storage_due_at=CASE WHEN $9::boolean THEN clock_timestamp()+interval '1 hour' ELSE $10::timestamptz END
		WHERE `+videoStorageLeasePredicate, task.TaskID, task.StorageState, task.StorageKey, task.StorageTarget, task.StorageDueAt,
		finish.State, finish.Reason, finish.Version, finish.RetryCleanup, finish.DueAt)
	return videoStorageUpdated(result, err)
}

func videoStorageUpdated(result sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

var _ service.VideoRelayStorageRepository = (*videoRelayRepository)(nil)
