package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/setting"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *settingRepository) CompareAndSetAutoCooldown(ctx context.Context, base int64, params service.AutoCooldownParams) (string, error) {
	payload, err := json.Marshal(params)
	if err != nil {
		return "", err
	}
	query := `WITH policy AS (SELECT clock_timestamp() AS effective_at)
INSERT INTO settings (key,value,updated_at)
SELECT $1,($2::jsonb || jsonb_build_object('revision',$3::bigint+1,'effective_at',effective_at))::text,effective_at
FROM policy
WHERE $3::bigint=0
ON CONFLICT (key) DO NOTHING RETURNING value`
	if base > 0 {
		query = `WITH policy AS (SELECT clock_timestamp() AS effective_at)
UPDATE settings AS s
SET value=($2::jsonb || jsonb_build_object('revision',$3::bigint+1,'effective_at',policy.effective_at))::text,
    updated_at=policy.effective_at
FROM policy
WHERE s.key=$1 AND s.value::jsonb->>'revision'=($3::bigint)::text
RETURNING s.value`
	}
	var raw string
	err = scanSingleRow(ctx, r.client, query, []any{service.SettingKeyAutoUpstreamCooldown, string(payload), base}, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", service.ErrAutoCooldownConflict
	}
	return raw, err
}

// Store just the requested switch. A concurrent change on another admin page
// must never silently re-enable an optimization that was just turned off.
func (r *settingRepository) CompareAndSetRequestBodyFixes(ctx context.Context, base int64, field string, enabled bool) (service.RequestBodyFixes, error) {
	const initial = `INSERT INTO settings (key,value,updated_at)
 VALUES ($1,(jsonb_build_object('revision',1,'ws_bridge_tool_detection',false,'http_tool_rewrite',false)
              || jsonb_build_object($2::text,$3::boolean))::text, NOW())
 ON CONFLICT (key) DO NOTHING RETURNING value`
	const update = `UPDATE settings
 SET value=(value::jsonb || jsonb_build_object($2::text,$3::boolean,'revision',$4::bigint+1))::text,updated_at=NOW()
 WHERE key=$1 AND value::jsonb->>'revision'=($4::bigint)::text
 AND jsonb_typeof(value::jsonb->'ws_bridge_tool_detection')='boolean'
 AND jsonb_typeof(value::jsonb->'http_tool_rewrite')='boolean'
 RETURNING value`
	query := initial
	args := []any{service.SettingKeyRequestBodyFixes, field, enabled}
	if base != 0 {
		query = update
		args = append(args, base)
	}
	var raw string
	var result service.RequestBodyFixes
	err := scanSingleRow(ctx, r.client, query, args, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return result, service.ErrRequestBodyFixConflict
	}
	if err != nil {
		return result, err
	}
	err = json.Unmarshal([]byte(raw), &result)
	return result, err
}

func (r *settingRepository) CompareAndSetKey403Policy(ctx context.Context, base int64, mode string) (service.Key403Policy, error) {
	policy := service.Key403Policy{Mode: mode, Revision: base + 1}
	payload, err := json.Marshal(policy)
	if err != nil {
		return service.Key403Policy{}, err
	}
	query := `INSERT INTO settings (key,value,updated_at) VALUES ($1,$2,NOW())
ON CONFLICT (key) DO NOTHING RETURNING value`
	args := []any{service.SettingKeyOpenAIKey403Policy, string(payload)}
	if base != 0 {
		query = `UPDATE settings SET value=$2, updated_at=NOW()
WHERE key=$1 AND value::jsonb->>'revision'=($3::bigint)::text RETURNING value`
		args = append(args, base)
	}
	var raw string
	err = scanSingleRow(ctx, r.client, query, args, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return service.Key403Policy{}, service.ErrKey403Conflict
	}
	if err != nil {
		return service.Key403Policy{}, err
	}
	err = json.Unmarshal([]byte(raw), &policy)
	return policy, err
}

// SetContentModerationConfig holds live group rows until the setting is written.
// Deletion takes FOR UPDATE on the group before cleaning this setting, so both
// operations follow the same lock order: groups, then settings.
func (r *settingRepository) SetContentModerationConfig(ctx context.Context, value string, groupIDs []int64) error {
	tx, err := r.client.Tx(ctx)
	if err != nil && !errors.Is(err, ent.ErrTxStarted) {
		return err
	}
	client := r.client
	if err == nil {
		defer func() { _ = tx.Rollback() }()
		client = tx.Client()
	}
	if err := lockLiveGroups(ctx, client, groupIDs); err != nil {
		return err
	}
	now := time.Now()
	if err := client.Setting.Create().SetKey(service.SettingKeyContentModerationConfig).
		SetValue(value).SetUpdatedAt(now).OnConflictColumns(setting.FieldKey).
		UpdateNewValues().Exec(ctx); err != nil {
		return err
	}
	if tx != nil {
		return tx.Commit()
	}
	return nil
}

type settingRepository struct {
	client *ent.Client
}

func NewSettingRepository(client *ent.Client) service.SettingRepository {
	return &settingRepository{client: client}
}

func (r *settingRepository) Get(ctx context.Context, key string) (*service.Setting, error) {
	m, err := r.client.Setting.Query().Where(setting.KeyEQ(key)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, service.ErrSettingNotFound
		}
		return nil, err
	}
	return &service.Setting{
		ID:        m.ID,
		Key:       m.Key,
		Value:     m.Value,
		UpdatedAt: m.UpdatedAt,
	}, nil
}

func (r *settingRepository) GetValue(ctx context.Context, key string) (string, error) {
	setting, err := r.Get(ctx, key)
	if err != nil {
		return "", err
	}
	return setting.Value, nil
}

func (r *settingRepository) Set(ctx context.Context, key, value string) error {
	now := time.Now()
	return r.client.Setting.
		Create().
		SetKey(key).
		SetValue(value).
		SetUpdatedAt(now).
		OnConflictColumns(setting.FieldKey).
		UpdateNewValues().
		Exec(ctx)
}

// CompareAndSetImageStorageConfig prevents a stale or late save from
// replacing an already confirmed revision.
func (r *settingRepository) CompareAndSetImageStorageConfig(ctx context.Context, previous *time.Time, revision time.Time, value string) (bool, error) {
	return compareAndSetImageStorageConfig(ctx, r.client, previous, revision, value)
}

func compareAndSetImageStorageConfig(ctx context.Context, client *ent.Client, previous *time.Time, revision time.Time, value string) (bool, error) {
	const key = "image_storage_config"
	query := `INSERT INTO settings (key, value, updated_at) VALUES ($1, $2, $3) ON CONFLICT (key) DO NOTHING`
	args := []any{key, value, revision}
	if previous != nil {
		query = `UPDATE settings SET value = $2, updated_at = $3 WHERE key = $1 AND updated_at = $4`
		args = append(args, *previous)
	}
	result, err := client.ExecContext(ctx, query, args...)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// CompareAndSetRegistrationIPBlacklist preserves changes committed since the
// caller read the list. A nil previous value means the key did not exist.
func (r *settingRepository) CompareAndSetRegistrationIPBlacklist(ctx context.Context, previous *string, value string) (bool, error) {
	const key = service.SettingKeyRegistrationIPBlacklist
	query := `INSERT INTO settings (key, value, updated_at) VALUES ($1, $2, $3) ON CONFLICT (key) DO NOTHING`
	args := []any{key, value, time.Now()}
	if previous != nil {
		query = `UPDATE settings SET value = $2, updated_at = $3 WHERE key = $1 AND value = $4`
		args = append(args, *previous)
	}
	result, err := r.client.ExecContext(ctx, query, args...)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// CompareAndSetCheckinConfig prevents a stale admin form overwriting another page's edits.
func (r *settingRepository) CompareAndSetCheckinConfig(ctx context.Context, previous *string, value string) (bool, error) {
	const key = service.SettingKeyCheckinConfig
	query := `INSERT INTO settings (key, value, updated_at) VALUES ($1, $2, $3) ON CONFLICT (key) DO NOTHING`
	args := []any{key, value, time.Now()}
	if previous != nil {
		query = `UPDATE settings SET value = $2, updated_at = $3 WHERE key = $1 AND value = $4`
		args = append(args, *previous)
	}
	result, err := r.client.ExecContext(ctx, query, args...)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// ReplaceExistingAdminAPIKey 原子轮换仍存在的旧版管理员密钥。
// 受影响行数为零表示密钥已被删除或不存在，绝不能通过 upsert 重新创建。
func (r *settingRepository) ReplaceExistingAdminAPIKey(ctx context.Context, value string) (bool, error) {
	n, err := r.client.Setting.Update().
		Where(setting.KeyEQ(service.SettingKeyAdminAPIKey), setting.ValueNEQ("")).
		SetValue(value).
		SetUpdatedAt(time.Now()).
		Save(ctx)
	if err != nil {
		return false, err
	}
	return n == 1, nil
}

func (r *settingRepository) GetMultiple(ctx context.Context, keys []string) (map[string]string, error) {
	if len(keys) == 0 {
		return map[string]string{}, nil
	}
	settings, err := r.client.Setting.Query().Where(setting.KeyIn(keys...)).All(ctx)
	if err != nil {
		return nil, err
	}

	result := make(map[string]string)
	for _, s := range settings {
		result[s.Key] = s.Value
	}
	return result, nil
}

func (r *settingRepository) SetMultiple(ctx context.Context, settings map[string]string) error {
	if len(settings) == 0 {
		return nil
	}

	now := time.Now()
	builders := make([]*ent.SettingCreate, 0, len(settings))
	for key, value := range settings {
		builders = append(builders, r.client.Setting.Create().SetKey(key).SetValue(value).SetUpdatedAt(now))
	}
	return r.client.Setting.
		CreateBulk(builders...).
		OnConflictColumns(setting.FieldKey).
		UpdateNewValues().
		Exec(ctx)
}

func (r *settingRepository) GetAll(ctx context.Context) (map[string]string, error) {
	settings, err := r.client.Setting.Query().All(ctx)
	if err != nil {
		return nil, err
	}

	result := make(map[string]string)
	for _, s := range settings {
		result[s.Key] = s.Value
	}
	return result, nil
}

func (r *settingRepository) Delete(ctx context.Context, key string) error {
	_, err := r.client.Setting.Delete().Where(setting.KeyEQ(key)).Exec(ctx)
	return err
}
