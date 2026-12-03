package repository

import (
	"context"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/ent"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func referenceMediaSettingBool(ctx context.Context, client *ent.Client, query string, args ...any) (bool, error) {
	rows, err := client.QueryContext(ctx, query, args...)
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return false, err
		}
		return false, errors.New("reference media setting check returned no result")
	}
	var value bool
	err = rows.Scan(&value)
	return value, err
}

// All potential target changes and admission take the same transaction lock.
// Query the current source inside the transaction, not a process-local cache.
// An old independent target is unaffected by edits to the shared connection.
func guardReferenceMediaConnection(ctx context.Context, client *ent.Client, backup, bucketOnly bool) error {
	acquired, err := referenceMediaSettingBool(ctx, client, referenceMediaLockSQL)
	if err != nil {
		return err
	}
	if !acquired {
		return service.ErrSharedMediaConnectionBusy
	}
	query := `SELECT EXISTS(SELECT 1 FROM reference_media_batches WHERE cleaned_at IS NULL)
AND COALESCE((SELECT value::jsonb->>'secret_access_key' FROM settings WHERE key='reference_media_config'),'') = ''`
	var args []any
	if backup {
		query += ` AND EXISTS(SELECT 1 FROM settings WHERE key='image_storage_config'
 AND COALESCE(value::jsonb->>'reuse_backup_s3','false')='true'
 AND COALESCE(value::jsonb->>'s3_from_deployment','false')<>'true'
 AND (NOT $1 OR COALESCE(value::jsonb->>'bucket','')=''))`
		args = append(args, bucketOnly)
	}
	active, err := referenceMediaSettingBool(ctx, client, query, args...)
	if err != nil {
		return err
	}
	if active {
		return service.ErrSharedMediaConnectionInUse
	}
	return nil
}

func (r *settingRepository) CompareAndSetSharedMediaStorageConfig(ctx context.Context, previous *time.Time, revision time.Time, value string) (bool, error) {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	if err := guardReferenceMediaConnection(ctx, client, false, false); err != nil {
		return false, err
	}
	written, err := compareAndSetImageStorageConfig(ctx, client, previous, revision, value)
	if err != nil || !written {
		return written, err
	}
	return true, tx.Commit()
}

// Every write that inherited an existing row uses its original value as a
// condition, even inside the guard (notably the explicit-media-bucket case).
func (r *settingRepository) SaveBackupS3Config(ctx context.Context, value string, inherit bool, previous *string, changed, bucketOnly bool) error {
	if !changed {
		return saveBackupStorageConfig(ctx, r.client, value, inherit, previous)
	}
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	if err := guardReferenceMediaConnection(ctx, client, true, bucketOnly); err != nil {
		return err
	}
	if err := saveBackupStorageConfig(ctx, client, value, inherit, previous); err != nil {
		return err
	}
	return tx.Commit()
}

func saveBackupStorageConfig(ctx context.Context, client *ent.Client, value string, inherit bool, previous *string) error {
	query := `INSERT INTO settings(key,value,updated_at) VALUES('backup_s3_config',$1,NOW()) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value,updated_at=EXCLUDED.updated_at`
	args := []any{value}
	if inherit {
		if previous == nil {
			query = `INSERT INTO settings(key,value,updated_at) VALUES('backup_s3_config',$1,NOW()) ON CONFLICT(key) DO NOTHING`
		} else {
			query = `UPDATE settings SET value=$1,updated_at=NOW() WHERE key='backup_s3_config' AND value=$2`
			args = append(args, *previous)
		}
	}
	result, err := client.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return infraerrors.Conflict("BACKUP_STORAGE_CHANGED", "存储设置已被修改，本次没有保存，请重新读取后再试。")
	}
	return nil
}
