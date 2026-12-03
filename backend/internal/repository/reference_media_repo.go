package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

type referenceMediaRepository struct {
	db       *sql.DB
	fallback config.ImageStorageConfig
}

func NewReferenceMediaRepository(db *sql.DB) service.ReferenceMediaRepository {
	return &referenceMediaRepository{db: db}
}

func ProvideReferenceMediaRepository(db *sql.DB, cfg *config.Config) service.ReferenceMediaRepository {
	return &referenceMediaRepository{db: db, fallback: cfg.ImageStorage}
}

const referenceMediaConfigSQL = `COALESCE((SELECT value FROM settings WHERE key='reference_media_config'),'')`

// Keep one result/roundtrip. The JSON text match only decides whether to
// fetch the backup row; actual source selection is in the Go decoder. Do not
// cast a malformed image setting to JSON in SQL: old independent batches
// still need to confirm and clean up.
const referenceMediaSharedConfigSQL = `(SELECT json_build_array(` + referenceMediaConfigSQL + `,
    img.value,
    CASE WHEN COALESCE(img.value,'') ~* '"reuse_backup_s3"[[:space:]]*:[[:space:]]*true[[:space:]]*[,}]'
         AND COALESCE(img.value,'') !~* '"s3_from_deployment"[[:space:]]*:[[:space:]]*true[[:space:]]*[,}]'
    THEN COALESCE((SELECT value FROM settings WHERE key='backup_s3_config'),'') ELSE '' END)::text
FROM (SELECT 1) seed LEFT JOIN settings img ON img.key='image_storage_config')`

func (r *referenceMediaRepository) decodeConfig(raw string) (service.ReferenceMediaConfig, error) {
	var values [3]*string
	if err := json.Unmarshal([]byte(raw), &values); err != nil || values[0] == nil || values[2] == nil {
		return service.ReferenceMediaConfig{}, errors.New("reference media settings could not be decoded")
	}
	return service.ResolveReferenceMediaConfig(*values[0], values[1], *values[2], r.fallback)
}

const referenceMediaLockSQL = `SELECT pg_try_advisory_xact_lock(hashtextextended('reference-media-admission-v1',0))`

func referenceMediaLock(ctx context.Context, tx *sql.Tx) error {
	var acquired bool
	if err := tx.QueryRowContext(ctx, referenceMediaLockSQL).Scan(&acquired); err != nil {
		return err
	}
	if !acquired {
		return service.ErrReferenceMediaBusy
	}
	return nil
}
func referenceMediaDecodeBatch(raw []byte) (*service.ReferenceMediaBatch, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var b service.ReferenceMediaBatch
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil, err
	}
	return &b, nil
}
func (r *referenceMediaRepository) Reserve(ctx context.Context, owner service.ReferenceMediaOwner, clientID string, build func(service.ReferenceMediaConfig, *service.ReferenceMediaBatch, service.ReferenceMediaUsage, time.Time) (*service.ReferenceMediaBatch, error)) (*service.ReferenceMediaBatch, service.ReferenceMediaConfig, error) {
	var cfg service.ReferenceMediaConfig
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, cfg, err
	}
	defer func() { _ = tx.Rollback() }()
	if err = referenceMediaLock(ctx, tx); err != nil {
		return nil, cfg, err
	}
	var raw string
	if err = tx.QueryRowContext(ctx, `SELECT `+referenceMediaSharedConfigSQL).Scan(&raw); err != nil {
		return nil, cfg, err
	}
	cfg, err = r.decodeConfig(raw)
	if err != nil {
		return nil, cfg, err
	}
	var existingRaw []byte
	var usage service.ReferenceMediaUsage
	var now time.Time
	// In a single roundtrip, recover a prior batch and calculate capacity
	// from all still-reserved rows, including expired but undeleted objects.
	err = tx.QueryRowContext(ctx, `
SELECT (SELECT to_jsonb(b) FROM reference_media_batches b WHERE b.user_id=$1 AND b.api_key_id=$2 AND b.client_batch_id=$3),
    COALESCE(sum(total_bytes),0),COALESCE(sum(item_count),0),
    COALESCE(sum(total_bytes) FILTER (WHERE user_id=$1),0),
    COALESCE(sum(item_count) FILTER (WHERE user_id=$1),0),
    COALESCE(bool_or(user_id=$1 AND EXISTS (
       SELECT 1 FROM jsonb_array_elements(items) it
       WHERE (it->>'actual_size')::bigint > (it->>'size_bytes')::bigint
    )),false), clock_timestamp()
FROM reference_media_batches WHERE cleaned_at IS NULL`, owner.UserID, owner.KeyID, clientID).Scan(&existingRaw, &usage.SiteBytes, &usage.SiteItems, &usage.UserBytes, &usage.UserItems, &usage.BlockedUser, &now)
	if err != nil {
		return nil, cfg, err
	}
	existing, err := referenceMediaDecodeBatch(existingRaw)
	if err != nil {
		return nil, cfg, err
	}
	b, err := build(cfg, existing, usage, now)
	if err != nil {
		return nil, cfg, err
	}
	if existing == nil {
		items, e := json.Marshal(b.Items)
		if e != nil {
			return nil, cfg, e
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO reference_media_batches(id,user_id,api_key_id,group_id,client_batch_id,files_digest,items,total_bytes,item_count,target_fingerprint,created_at,upload_before,read_until,cleanup_due_at)
VALUES($1,$2,$3,$4,$5,$6,$7::jsonb,$8,$9,$10,$11,$12,$13,$14)`, b.ID, b.UserID, b.KeyID, b.GroupID, b.ClientBatchID, b.FilesDigest, string(items), b.TotalBytes, b.ItemCount, b.TargetFingerprint, b.CreatedAt, b.UploadBefore, b.ReadUntil, b.CleanupDueAt)
		if err != nil {
			return nil, cfg, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, cfg, err
	}
	return b, cfg, nil
}

type referenceMediaQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (r *referenceMediaRepository) referenceMediaReadBatch(ctx context.Context, q referenceMediaQueryer, owner service.ReferenceMediaOwner, id string, lock bool) (*service.ReferenceMediaBatch, service.ReferenceMediaConfig, time.Time, error) {
	var raw []byte
	var config string
	var now time.Time
	query := `SELECT to_jsonb(b),` + referenceMediaSharedConfigSQL + `,clock_timestamp() FROM reference_media_batches b WHERE id=$1 AND user_id=$2 AND api_key_id=$3`
	if lock {
		query += ` FOR UPDATE OF b`
	}
	err := q.QueryRowContext(ctx, query, id, owner.UserID, owner.KeyID).Scan(&raw, &config, &now)
	if errors.Is(err, sql.ErrNoRows) {
		err = service.ErrReferenceMediaNotFound
	}
	if err != nil {
		return nil, service.ReferenceMediaConfig{}, now, err
	}
	cfg, err := r.decodeConfig(config)
	if err != nil {
		return nil, cfg, now, err
	}
	b, err := referenceMediaDecodeBatch(raw)
	return b, cfg, now, err
}
func (r *referenceMediaRepository) ReadBatch(ctx context.Context, owner service.ReferenceMediaOwner, id string) (*service.ReferenceMediaBatch, service.ReferenceMediaConfig, time.Time, error) {
	return r.referenceMediaReadBatch(ctx, r.db, owner, id, false)
}
func (r *referenceMediaRepository) Merge(ctx context.Context, owner service.ReferenceMediaOwner, id string, renew bool, merge func(*service.ReferenceMediaBatch, service.ReferenceMediaConfig, time.Time) (bool, error)) (*service.ReferenceMediaBatch, service.ReferenceMediaConfig, time.Time, error) {
	var cfg service.ReferenceMediaConfig
	var now time.Time
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, cfg, now, err
	}
	defer func() { _ = tx.Rollback() }()
	if renew {
		if err = referenceMediaLock(ctx, tx); err != nil {
			return nil, cfg, now, err
		}
	}
	b, cfg, now, err := r.referenceMediaReadBatch(ctx, tx, owner, id, true)
	if err != nil {
		return nil, cfg, now, err
	}
	changed, err := merge(b, cfg, now)
	if err != nil {
		return b, cfg, now, err
	}
	if changed {
		items, e := json.Marshal(b.Items)
		if e != nil {
			return nil, cfg, now, e
		}
		if _, err = tx.ExecContext(ctx, `UPDATE reference_media_batches SET items=$2::jsonb WHERE id=$1`, b.ID, string(items)); err != nil {
			return nil, cfg, now, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, cfg, now, err
	}
	return b, cfg, now, nil
}
func (r *referenceMediaRepository) ReadConfig(ctx context.Context) (service.ReferenceMediaConfig, error) {
	var raw string
	if err := r.db.QueryRowContext(ctx, `SELECT `+referenceMediaSharedConfigSQL).Scan(&raw); err != nil {
		return service.ReferenceMediaConfig{}, err
	}
	return r.decodeConfig(raw)
}
func (r *referenceMediaRepository) AdminRead(ctx context.Context) (service.ReferenceMediaConfig, service.ReferenceMediaUsage, error) {
	var usage service.ReferenceMediaUsage
	var raw string
	err := r.db.QueryRowContext(ctx, `SELECT `+referenceMediaSharedConfigSQL+`,
COALESCE(sum(total_bytes),0), COALESCE(sum(item_count),0),count(*),
COALESCE(sum((SELECT COALESCE(sum((it->>'size_bytes')::bigint),0) FROM jsonb_array_elements(items) it WHERE it->>'confirmed_at' IS NOT NULL)),0),
COALESCE(sum((SELECT count(*) FROM jsonb_array_elements(items) it WHERE it->>'confirmed_at' IS NOT NULL)),0),
count(*) FILTER (WHERE EXISTS (SELECT 1 FROM jsonb_array_elements(items) it WHERE COALESCE(it->>'rejected','') <> ''))
FROM reference_media_batches WHERE cleaned_at IS NULL`).Scan(&raw, &usage.SiteBytes, &usage.SiteItems, &usage.ActiveBatches, &usage.ConfirmedBytes, &usage.ConfirmedItems, &usage.AnomalyBatches)
	if err != nil {
		return service.ReferenceMediaConfig{}, usage, err
	}
	cfg, err := r.decodeConfig(raw)
	return cfg, usage, err
}
func (r *referenceMediaRepository) SaveConfig(ctx context.Context, save func(service.ReferenceMediaConfig, bool) (service.ReferenceMediaConfig, error)) (service.ReferenceMediaConfig, error) {
	var cfg service.ReferenceMediaConfig
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return cfg, err
	}
	defer func() { _ = tx.Rollback() }()
	if err = referenceMediaLock(ctx, tx); err != nil {
		return cfg, err
	}
	var raw string
	if err = tx.QueryRowContext(ctx, `SELECT `+referenceMediaSharedConfigSQL).Scan(&raw); err != nil {
		return cfg, err
	}
	old, err := r.decodeConfig(raw)
	if err != nil {
		return cfg, err
	}
	var active bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM reference_media_batches WHERE cleaned_at IS NULL)`).Scan(&active); err != nil {
		return cfg, err
	}
	cfg, err = save(old, active)
	if err != nil {
		return cfg, err
	}
	body, err := json.Marshal(cfg.StoredRecord())
	if err != nil {
		return cfg, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES('reference_media_config',$1,NOW())
ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value,updated_at=NOW()`, string(body))
	if err != nil {
		return cfg, err
	}
	return cfg, tx.Commit()
}
func (r *referenceMediaRepository) ClaimDue(ctx context.Context) ([]*service.ReferenceMediaBatch, service.ReferenceMediaConfig, error) {
	// A short, non-overlapping lease is recorded in cleanup_due_at. A later
	// claimant cannot be retired by an earlier, delayed deletion response.
	rows, err := r.db.QueryContext(ctx, `WITH due AS (
SELECT id FROM reference_media_batches WHERE cleaned_at IS NULL AND cleanup_due_at <= clock_timestamp()
AND read_until<=clock_timestamp() ORDER BY cleanup_due_at LIMIT 32 FOR UPDATE SKIP LOCKED
), claimed AS (
UPDATE reference_media_batches b SET cleanup_due_at = clock_timestamp()+INTERVAL '2 minutes'
FROM due WHERE b.id=due.id RETURNING b.*
)
SELECT to_jsonb(claimed),`+referenceMediaSharedConfigSQL+` FROM claimed`)
	var cfg service.ReferenceMediaConfig
	if err != nil {
		return nil, cfg, err
	}
	defer func() { _ = rows.Close() }()
	var batches []*service.ReferenceMediaBatch
	for rows.Next() {
		var data []byte
		var raw string
		if err = rows.Scan(&data, &raw); err != nil {
			return nil, cfg, err
		}
		cfg, err = r.decodeConfig(raw)
		if err != nil {
			return nil, cfg, err
		}
		b, err := referenceMediaDecodeBatch(data)
		if err != nil {
			return nil, cfg, err
		}
		batches = append(batches, b)
	}
	return batches, cfg, rows.Err()
}
func (r *referenceMediaRepository) FinishCleanup(ctx context.Context, results []service.ReferenceMediaLease) error {
	type item struct {
		ID      string    `json:"id"`
		Lease   time.Time `json:"lease"`
		Success bool      `json:"success"`
	}
	list := make([]item, 0, len(results))
	for _, x := range results {
		list = append(list, item{x.Batch.ID, x.Batch.CleanupDueAt, x.Success})
	}
	data, err := json.Marshal(list)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `UPDATE reference_media_batches b SET
cleaned_at=CASE WHEN v.success THEN clock_timestamp() ELSE NULL END,
cleanup_due_at=CASE WHEN v.success THEN b.cleanup_due_at ELSE clock_timestamp()+INTERVAL '1 hour' END,
cleanup_error=CASE WHEN v.success THEN '' ELSE 'storage deletion not confirmed' END
FROM jsonb_to_recordset($1::jsonb) AS v(id text,lease timestamptz,success boolean)
WHERE b.id=v.id AND b.cleaned_at IS NULL AND b.cleanup_due_at=v.lease`, string(data))
	return err
}
func (r *referenceMediaRepository) PurgeHistory(ctx context.Context) error {
	_, err := r.db.ExecContext(ctx, `WITH setting AS (SELECT `+referenceMediaConfigSQL+` AS raw),
 cap AS (
 SELECT CASE WHEN raw = '' THEN 2000::bigint
 ELSE GREATEST(2000::bigint, 2*COALESCE((raw::jsonb->>'max_site_items')::bigint,1000)) END AS n FROM setting
), due AS (
 SELECT id FROM reference_media_batches WHERE cleaned_at <= clock_timestamp()-INTERVAL '7 days'
 ORDER BY cleaned_at LIMIT (SELECT n FROM cap) FOR UPDATE SKIP LOCKED
)
DELETE FROM reference_media_batches b USING due WHERE b.id=due.id`)
	return err
}
