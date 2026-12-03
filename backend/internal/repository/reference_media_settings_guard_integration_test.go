//go:build integration && !red_old

package repository

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestReferenceMediaSharedGuardAndSinglePolicy(t *testing.T) {
	ctx := context.Background()
	seedReferencePGSharedStorage(t)
	tag := uuid.NewString()
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(ctx, `DELETE FROM reference_media_batches WHERE client_batch_id=$1`, tag)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, `DELETE FROM settings WHERE key='reference_media_config'`)
		require.NoError(t, err)
	})
	repo := NewReferenceMediaRepository(integrationDB)
	store := &referencePGStore{objects: map[string]service.ReferenceMediaObject{}}
	media := newReferencePGService(repo, store)
	settings := NewSettingRepository(testEntClient(t))
	backup := service.NewBackupService(settings, &config.Config{Totp: config.TotpConfig{EncryptionKeyConfigured: true}}, referencePGEncryptor{}, nil, nil)
	image := service.NewImageStorageSettingService(settings, referencePGEncryptor{}, backup, nil, config.ImageStorageConfig{})
	t.Cleanup(image.StopLocalStorage)
	// Old clients may submit repeated entries; the existing settings stay the
	// only authority and independent secrets cannot be saved.
	in := referencePGConfig()
	in.Bucket, in.Prefix, in.SecretAccessKey = "ignored", "ignored", "ignored"
	view, err := media.AdminSave(ctx, in)
	require.NoError(t, err)
	require.Empty(t, view.Config.SecretAccessKey)
	raw, err := settings.GetValue(ctx, service.ReferenceMediaSettingKey)
	require.NoError(t, err)
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(raw), &fields))
	for _, key := range []string{"bucket", "prefix", "endpoint", "region", "access_key_id", "secret_access_key", "force_path_style"} {
		require.NotContains(t, fields, key)
	}
	owner := service.ReferenceMediaOwner{UserID: 801, KeyID: 802, GroupID: 803}
	result, err := media.Create(ctx, owner, service.ReferenceMediaCreate{ClientBatchID: tag, Files: referencePGFiles(1, 10, "video/mp4")})
	require.NoError(t, err)
	b, cfg, _, err := repo.ReadBatch(ctx, owner, result.BatchID)
	require.NoError(t, err)
	require.Equal(t, "fixture", cfg.Bucket)
	require.Equal(t, "shared/videos/"+result.Files[0].UploadID, b.Items[0].ObjectKey)

	// Saving independent switches remains possible while a batch is live.
	current, err := image.Get(ctx)
	require.NoError(t, err)
	require.False(t, current.VideoStorageEnabled)
	current.VideoStorageEnabled = true
	_, err = image.Update(ctx, *current)
	require.NoError(t, err)
	current.Bucket = "other"
	_, err = image.Update(ctx, *current)
	require.ErrorIs(t, err, service.ErrSharedMediaConnectionInUse)
	actual, err := image.Get(ctx)
	require.NoError(t, err)
	require.Equal(t, "fixture", actual.Bucket)
	require.True(t, actual.VideoStorageEnabled)

	view.Config.Enabled = false
	_, err = media.AdminSave(ctx, view.Config)
	require.NoError(t, err)
	store.objects[b.Items[0].ObjectKey] = service.ReferenceMediaObject{Size: 10, ContentType: "video/mp4"}
	confirmed, err := media.Complete(ctx, owner, result.BatchID, service.ReferenceMediaComplete{})
	require.NoError(t, err)
	require.NotEmpty(t, confirmed.Files[0].GetURL)

	// A concurrent applicant/settings writer taking the same lock prevents a
	// target-changing save before the existing CAS.
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	require.NoError(t, referenceMediaLock(ctx, tx))
	_, err = image.Update(ctx, *current)
	require.ErrorIs(t, err, service.ErrSharedMediaConnectionBusy)
	require.NoError(t, tx.Rollback())
	_, err = integrationDB.ExecContext(ctx, `UPDATE reference_media_batches SET cleaned_at=NOW() WHERE id=$1`, result.BatchID)
	require.NoError(t, err)
	_, err = image.Update(ctx, *current)
	require.NoError(t, err)
}

func TestReferenceMediaBackupInheritanceAndGuardCAS(t *testing.T) {
	ctx := context.Background()
	settings := NewSettingRepository(testEntClient(t)).(*settingRepository)
	tag := uuid.NewString()
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(ctx, `DELETE FROM reference_media_batches WHERE client_batch_id=$1`, tag)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, `DELETE FROM settings WHERE key IN ('image_storage_config','backup_s3_config','reference_media_config')`)
		require.NoError(t, err)
	})
	const imageRaw = `{"reuse_backup_s3":true,"bucket":"media","prefix":"common/","image_storage_mode":"local"}`
	const oldBackup = `{"endpoint":"https://old.r2.cloudflarestorage.com","region":"auto","bucket":"backups","prefix":"old/","access_key_id":"synthetic","secret_access_key":"fixture:synthetic","force_path_style":true}`
	const newBackup = `{"endpoint":"https://new.r2.cloudflarestorage.com","region":"auto","bucket":"backups","prefix":"new/","access_key_id":"synthetic","secret_access_key":"fixture:synthetic","force_path_style":true}`
	require.NoError(t, settings.Set(ctx, "image_storage_config", imageRaw))
	require.NoError(t, settings.Set(ctx, "backup_s3_config", oldBackup))
	require.NoError(t, settings.Set(ctx, "reference_media_config", `{"enabled":true}`))
	repo := NewReferenceMediaRepository(integrationDB)
	cfg, err := repo.ReadConfig(ctx)
	require.NoError(t, err)
	require.Equal(t, "media", cfg.Bucket)
	require.Equal(t, "common/videos", cfg.Prefix)
	require.Equal(t, "https://old.r2.cloudflarestorage.com", cfg.Endpoint)
	// Simulate a stale request whose preceding raw read happened before a
	// different administrator changed credentials/endpoint.
	require.NoError(t, settings.Set(ctx, "backup_s3_config", newBackup))
	svc := newReferencePGService(repo, &referencePGStore{objects: map[string]service.ReferenceMediaObject{}})
	owner := service.ReferenceMediaOwner{UserID: 901, KeyID: 902, GroupID: 903}
	res, err := svc.Create(ctx, owner, service.ReferenceMediaCreate{ClientBatchID: tag, Files: referencePGFiles(1, 10, "audio/wav")})
	require.NoError(t, err)
	require.NotEmpty(t, res.BatchID)
	old := oldBackup
	// Both no-lock prefix-only and guarded bucket-only saves must be CAS.
	require.Error(t, settings.SaveBackupS3Config(ctx, oldBackup, true, &old, false, false))
	require.Error(t, settings.SaveBackupS3Config(ctx, oldBackup, true, &old, true, true))
	actual, err := settings.GetValue(ctx, "backup_s3_config")
	require.NoError(t, err)
	require.Equal(t, newBackup, actual)

	backup := service.NewBackupService(settings, &config.Config{Totp: config.TotpConfig{EncryptionKeyConfigured: true}}, referencePGEncryptor{}, nil, nil)
	in, err := backup.GetS3Config(ctx)
	require.NoError(t, err)
	in.Prefix = "backup-only/"
	_, err = backup.UpdateS3Config(ctx, *in)
	require.NoError(t, err)
	in.Bucket = "backup-bucket-only"
	_, err = backup.UpdateS3Config(ctx, *in)
	require.NoError(t, err)
	in.Endpoint = "https://other.r2.cloudflarestorage.com"
	_, err = backup.UpdateS3Config(ctx, *in)
	require.ErrorIs(t, err, service.ErrSharedMediaConnectionInUse)
	actualCfg, err := repo.ReadConfig(ctx)
	require.NoError(t, err)
	require.Equal(t, "media", actualCfg.Bucket)
	require.Equal(t, "https://new.r2.cloudflarestorage.com", actualCfg.Endpoint)
}

func TestReferenceMediaLegacyDrainIgnoresBrokenSharedConfig(t *testing.T) {
	ctx := context.Background()
	settings := NewSettingRepository(testEntClient(t))
	tag := uuid.NewString()
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(ctx, `DELETE FROM reference_media_batches WHERE client_batch_id=$1`, tag)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, `DELETE FROM settings WHERE key IN ('image_storage_config','reference_media_config')`)
		require.NoError(t, err)
	})
	require.NoError(t, settings.Set(ctx, "image_storage_config", "{malformed"))
	require.NoError(t, settings.Set(ctx, "reference_media_config", `{"enabled":true,"endpoint":"https://legacy.r2.cloudflarestorage.com","region":"auto","bucket":"legacy","prefix":"reference-media","access_key_id":"synthetic","secret_access_key":"fixture:synthetic","force_path_style":true}`))
	repo := NewReferenceMediaRepository(integrationDB)
	store := &referencePGStore{objects: map[string]service.ReferenceMediaObject{}}
	svc := newReferencePGService(repo, store)
	owner := service.ReferenceMediaOwner{UserID: 601, KeyID: 602, GroupID: 603}
	cfg, err := repo.ReadConfig(ctx)
	require.NoError(t, err)
	require.False(t, cfg.Enabled)
	require.Equal(t, "legacy", cfg.Bucket)
	_, err = svc.Create(ctx, owner, service.ReferenceMediaCreate{ClientBatchID: tag, Files: referencePGFiles(1, 1, "audio/wav")})
	require.Error(t, err)
	// Reconstruct a real old reservation. The existing service's key and
	// fingerprint validation must keep confirming it on the original target.
	itemID := uuid.NewString()
	b, _, err := repo.Reserve(ctx, owner, tag, func(c service.ReferenceMediaConfig, _ *service.ReferenceMediaBatch, _ service.ReferenceMediaUsage, now time.Time) (*service.ReferenceMediaBatch, error) {
		return &service.ReferenceMediaBatch{
			ID: uuid.NewString(), UserID: owner.UserID, KeyID: owner.KeyID, GroupID: owner.GroupID, ClientBatchID: tag,
			FilesDigest: "fixture", TotalBytes: 1, ItemCount: 1, TargetFingerprint: c.TargetFingerprint(),
			Items:     []service.ReferenceMediaItem{{UploadID: itemID, ObjectKey: "reference-media/" + itemID, ReferenceMediaFile: service.ReferenceMediaFile{SizeBytes: 1, ContentType: "audio/wav"}, PutExpiresAt: now.Add(time.Minute)}},
			CreatedAt: now, UploadBefore: now.Add(16 * time.Hour), ReadUntil: now.Add(24 * time.Hour), CleanupDueAt: now.Add(24 * time.Hour),
		}, nil
	})
	require.NoError(t, err)
	store.objects[b.Items[0].ObjectKey] = service.ReferenceMediaObject{Size: 1, ContentType: "audio/wav"}
	confirmed, err := svc.Complete(ctx, owner, b.ID, service.ReferenceMediaComplete{})
	require.NoError(t, err)
	require.Contains(t, confirmed.Files[0].GetURL, "reference-media/")
	view, err := svc.AdminGet(ctx)
	require.NoError(t, err)
	view.Config.MaxSiteItems = 500
	view, err = svc.AdminSave(ctx, view.Config)
	require.NoError(t, err)
	view.Config.Enabled = true
	_, err = svc.AdminSave(ctx, view.Config)
	require.Error(t, err)
	_, err = integrationDB.ExecContext(ctx, `UPDATE reference_media_batches SET created_at=NOW()-INTERVAL '25 hours',upload_before=NOW()-INTERVAL '9 hours',read_until=NOW()-INTERVAL '1 hour',cleanup_due_at=NOW()-INTERVAL '1 minute' WHERE id=$1`, b.ID)
	require.NoError(t, err)
	claimed, cfg, err := repo.ClaimDue(ctx)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	require.Equal(t, "legacy", cfg.Bucket)
	require.NoError(t, repo.FinishCleanup(ctx, []service.ReferenceMediaLease{{Batch: claimed[0], Success: true}}))
	// Once drained the old credential is removed even if shared storage is
	// still invalid, by saving the disabled policy.
	view.Config.Enabled = false
	_, err = svc.AdminSave(ctx, view.Config)
	require.NoError(t, err)
	cfg, err = repo.ReadConfig(ctx)
	require.NoError(t, err)
	require.Empty(t, cfg.SecretAccessKey)
}

func TestReferenceMediaInvalidSharedRowDoesNotFallBack(t *testing.T) {
	ctx := context.Background()
	settings := NewSettingRepository(testEntClient(t))
	tag := uuid.NewString()
	require.NoError(t, settings.Delete(ctx, "image_storage_config"))
	require.NoError(t, settings.Set(ctx, "reference_media_config", `{"enabled":true}`))
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(ctx, `DELETE FROM reference_media_batches WHERE client_batch_id=$1`, tag)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, `DELETE FROM settings WHERE key IN ('image_storage_config','reference_media_config')`)
		require.NoError(t, err)
	})
	repo := ProvideReferenceMediaRepository(integrationDB, &config.Config{ImageStorage: config.ImageStorageConfig{
		Endpoint: "https://synthetic.r2.cloudflarestorage.com", Region: "auto",
		Bucket: "deployment", Prefix: "shared/", AccessKeyID: "fixture",
		SecretAccessKey: "synthetic", ForcePathStyle: true,
	}})
	cfg, err := repo.ReadConfig(ctx)
	require.NoError(t, err)
	require.Equal(t, "deployment", cfg.Bucket)
	require.NoError(t, settings.Set(ctx, "image_storage_config", ""))
	cfg, err = repo.ReadConfig(ctx)
	require.NoError(t, err)
	require.Empty(t, cfg.Bucket)
	require.Empty(t, cfg.SecretAccessKey)
	store := &referencePGStore{objects: map[string]service.ReferenceMediaObject{}}
	media := newReferencePGService(repo, store)
	_, err = media.AdminSave(ctx, referencePGConfig())
	require.Error(t, err)
	require.Error(t, media.AdminTest(ctx, referencePGConfig()))
	_, err = media.Create(ctx, service.ReferenceMediaOwner{UserID: 1, KeyID: 2, GroupID: 3}, service.ReferenceMediaCreate{ClientBatchID: tag, Files: referencePGFiles(1, 10, "video/mp4")})
	require.Error(t, err)
	require.Zero(t, store.puts)
}
