//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

// recordingStorage also implements the private interface; config tests never
// perform object operations. The repository adapter test exercises real HTTP.
func (*recordingStorage) PutFile(context.Context, string, string, *os.File, int64) (string, error) {
	return "", nil
}
func (*recordingStorage) Head(context.Context, string) (VideoStorageObject, error) {
	return VideoStorageObject{}, nil
}
func (*recordingStorage) Open(context.Context, string, string, string) (VideoStorageObject, error) {
	return VideoStorageObject{}, nil
}
func (*recordingStorage) Delete(context.Context, string, string) error { return nil }

func videoYAMLFixture() config.ImageStorageConfig {
	return config.ImageStorageConfig{
		Endpoint: "https://storage.example.invalid/", Region: "auto",
		Bucket: "fixture-bucket", AccessKeyID: "fixture-ak", SecretAccessKey: "fixture-sk",
		Prefix: "images", VideoStorageEnabled: true,
	}
}

func TestVideoStorageYAMLFirstSaveAndIndependentSwitches(t *testing.T) {
	ctx := context.Background()
	fallback := videoYAMLFixture()
	fallback.VideoStorageEnabled = false
	svc, repo, built := newImageStorageFixture(t, fallback)
	require.Nil(t, svc.VideoStorageSnapshot())
	form, err := svc.Get(ctx)
	require.NoError(t, err)
	require.False(t, form.Enabled)
	require.False(t, form.VideoStorageEnabled)
	require.Empty(t, form.SecretAccessKey)
	require.True(t, svc.SecretConfigured(ctx))
	form.VideoStorageEnabled = true

	// Connection test can inherit the initial YAML secret for the current
	// target without storing a record or changing the live snapshot.
	require.NoError(t, svc.TestConnection(ctx, *form))
	require.Equal(t, fallback.SecretAccessKey, (*built)[0].SecretAccessKey)
	_, err = repo.GetValue(ctx, settingKeyImageStorageConfig)
	require.ErrorIs(t, err, ErrSettingNotFound)
	require.Nil(t, svc.VideoStorageSnapshot())

	saved, err := svc.Update(ctx, *form)
	require.NoError(t, err)
	require.True(t, saved.VideoStorageEnabled)
	require.False(t, saved.Enabled)
	require.Empty(t, saved.SecretAccessKey)
	raw, err := repo.GetValue(ctx, settingKeyImageStorageConfig)
	require.NoError(t, err)
	var db ImageStorageSettings
	require.NoError(t, json.Unmarshal([]byte(raw), &db))
	require.Equal(t, "enc:"+fallback.SecretAccessKey, db.SecretAccessKey)
	require.Equal(t, fallback.Bucket, db.Bucket)
	require.Equal(t, fallback.AccessKeyID, db.AccessKeyID)

	snapshot, err := svc.LoadVideoStorage(ctx)
	require.NoError(t, err)
	require.True(t, snapshot.Enabled)
	require.NotNil(t, snapshot.Store)
	require.Len(t, snapshot.Target, 64)
	require.Equal(t, "images/", snapshot.Prefix)
	_, imageEnabled := svc.resolve()
	require.False(t, imageEnabled)
	reads := repo.reads
	again, err := svc.LoadVideoStorage(ctx)
	require.NoError(t, err)
	require.Same(t, snapshot, again)
	require.Equal(t, reads, repo.reads, "warm reads must not resolve settings again")
	_, err = svc.backup.UpdateS3Config(ctx, BackupS3Config{Bucket: "fixture-backup", AccessKeyID: "backup-ak", SecretAccessKey: "backup-sk"})
	require.NoError(t, err)
	require.Same(t, snapshot, svc.VideoStorageSnapshot(), "unrelated backup settings do not revoke independent storage")

	// Disable the video switch without removing the existing object's target.
	saved.VideoStorageEnabled = false
	saved.Enabled = true
	_, err = svc.Update(ctx, *saved)
	require.NoError(t, err)
	require.Nil(t, svc.VideoStorageSnapshot())
	select {
	case <-svc.VideoStorageWake():
	default:
		t.Fatal("settings invalidate did not wake the storage worker")
	}
	raw, err = repo.GetValue(ctx, settingKeyImageStorageConfig)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal([]byte(raw), &db))
	require.Equal(t, "enc:"+fallback.SecretAccessKey, db.SecretAccessKey, "do not encrypt ciphertext twice")

	disabled, err := svc.LoadVideoStorage(ctx)
	require.NoError(t, err)
	require.False(t, disabled.Enabled)
	require.Equal(t, snapshot.Target, disabled.Target)
	require.NotNil(t, disabled.Store, "existing reads and deletes still need the target")
	_, imageEnabled = svc.resolve()
	require.True(t, imageEnabled)
}

func TestVideoStorageFirstYAMLSecretRejectsChangedTargetOrKey(t *testing.T) {
	for _, change := range []func(*ImageStorageSettings){
		func(x *ImageStorageSettings) { x.Endpoint = "https://other.example.invalid" },
		func(x *ImageStorageSettings) { x.Region = "other" },
		func(x *ImageStorageSettings) { x.Bucket = "other" },
		func(x *ImageStorageSettings) { x.AccessKeyID = "other" },
	} {
		ctx := context.Background()
		svc, repo, built := newImageStorageFixture(t, videoYAMLFixture())
		form, err := svc.Get(ctx)
		require.NoError(t, err)
		change(form)
		_, err = svc.Update(ctx, *form)
		require.Error(t, err)
		require.Error(t, svc.TestConnection(ctx, *form))
		_, err = repo.GetValue(ctx, settingKeyImageStorageConfig)
		require.ErrorIs(t, err, ErrSettingNotFound)
		require.Empty(t, *built)
	}
	svc, repo, _ := newImageStorageFixtureWithKey(t, videoYAMLFixture(), false)
	form, err := svc.Get(context.Background())
	require.NoError(t, err)
	_, err = svc.Update(context.Background(), *form)
	require.ErrorIs(t, err, ErrSecretEncryptionKeyNotConfigured)
	_, err = repo.GetValue(context.Background(), settingKeyImageStorageConfig)
	require.ErrorIs(t, err, ErrSettingNotFound)
}

type brokenVideoEncryptor struct{ reversibleEncryptor }

func (brokenVideoEncryptor) Encrypt(string) (string, error) {
	return "", errors.New("forced encryption failure")
}

func TestVideoStorageStrictReadsAndSaveFailuresDoNotFallBack(t *testing.T) {
	ctx := context.Background()
	svc, repo, built := newImageStorageFixture(t, videoYAMLFixture())
	form, err := svc.Get(ctx)
	require.NoError(t, err)
	repo.readErr = errors.New("settings unavailable")
	_, err = svc.Update(ctx, *form)
	require.Error(t, err)
	_, err = svc.LoadVideoStorage(ctx)
	require.Error(t, err)
	require.Nil(t, svc.VideoStorageSnapshot())
	require.Empty(t, repo.values)
	repo.readErr = nil

	require.NoError(t, repo.Set(ctx, settingKeyImageStorageConfig, "{broken"))
	_, err = svc.Update(ctx, *form)
	require.Error(t, err)
	_, err = svc.LoadVideoStorage(ctx)
	require.Error(t, err)
	require.Equal(t, "{broken", repo.values[settingKeyImageStorageConfig])

	bad := *form
	bad.SecretAccessKey = "not-a-valid-encrypted-value"
	data, err := json.Marshal(bad)
	require.NoError(t, err)
	require.NoError(t, repo.Set(ctx, settingKeyImageStorageConfig, string(data)))
	_, err = svc.LoadVideoStorage(ctx)
	require.Error(t, err, "unreadable stored credentials cannot activate video or fall back to YAML")
	require.Error(t, svc.TestConnection(ctx, *form), "the video test cannot reuse an unreadable credential")
	require.Nil(t, svc.VideoStorageSnapshot())
	require.Empty(t, *built)

	svc.encryptor = brokenVideoEncryptor{}
	form.SecretAccessKey = "replacement-secret"
	_, err = svc.Update(ctx, *form)
	require.Error(t, err)
	require.Equal(t, string(data), repo.values[settingKeyImageStorageConfig], "encryption failure preserves the record")
}

func TestVideoStorageIncompleteAndKeyLengthBounds(t *testing.T) {
	ctx := context.Background()
	svc, _, built := newImageStorageFixture(t, config.ImageStorageConfig{})
	_, err := svc.Update(ctx, ImageStorageSettings{VideoStorageEnabled: true, Bucket: "fixture-bucket"})
	require.NoError(t, err)
	snapshot, err := svc.LoadVideoStorage(ctx)
	require.NoError(t, err)
	require.NotNil(t, snapshot)
	require.False(t, snapshot.Enabled)
	require.Nil(t, snapshot.Store)
	require.Empty(t, *built)
	const suffix = "videos/0123456789abcdef0123456789abcdef.mp4"
	fallback := videoYAMLFixture()
	fallback.Prefix = strings.Repeat("a", 1024-len(suffix)-1) + "/"
	svc, _, _ = newImageStorageFixture(t, fallback)
	snapshot, err = svc.LoadVideoStorage(ctx)
	require.NoError(t, err)
	require.True(t, snapshot.Enabled)

	fallback.Prefix = strings.Repeat("界", 342) + "/"
	svc, _, _ = newImageStorageFixture(t, fallback)
	snapshot, err = svc.LoadVideoStorage(ctx)
	require.NoError(t, err)
	require.False(t, snapshot.Enabled, "limit is bytes, not rune count")
	require.NotNil(t, snapshot.Store, "existing object keys do not depend on the current prefix")
}

func TestVideoStorageInvalidateRejectsInFlightOldConfiguration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	svc, _, _ := newImageStorageFixture(t, videoYAMLFixture())
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	originalFactory := svc.factory
	svc.factory = func(ctx context.Context, _ *config.ImageStorageConfig) (ImageStorage, error) {
		close(started)
		select {
		case <-release:
			return &recordingStorage{}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	go func() {
		_, err := svc.LoadVideoStorage(ctx)
		done <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("old resolver did not reach client construction")
	}
	form, err := svc.Get(ctx)
	require.NoError(t, err)
	form.VideoStorageEnabled = false
	_, err = svc.Update(ctx, *form)
	require.NoError(t, err)
	close(release)
	require.Error(t, <-done)
	require.Nil(t, svc.VideoStorageSnapshot(), "stale load must not publish an old enabled snapshot")
	svc.factory = originalFactory
	current, err := svc.LoadVideoStorage(ctx)
	require.NoError(t, err)
	require.False(t, current.Enabled)
	require.NotNil(t, current.Store)
}

func TestVideoStorageBackupCredentialInvalidation(t *testing.T) {
	ctx := context.Background()
	svc, repo, built := newImageStorageFixture(t, config.ImageStorageConfig{})
	backup := BackupS3Config{
		Endpoint: "https://storage.example.invalid", Region: "auto",
		Bucket: "backup-bucket", AccessKeyID: "backup-ak", SecretAccessKey: "backup-sk",
	}
	seedBackupS3(t, repo, backup)
	_, err := svc.Update(ctx, ImageStorageSettings{VideoStorageEnabled: true, ReuseBackupS3: true, Bucket: "video-bucket"})
	require.NoError(t, err)
	first, err := svc.LoadVideoStorage(ctx)
	require.NoError(t, err)
	require.True(t, first.Enabled)
	require.Equal(t, "backup-sk", (*built)[0].SecretAccessKey)
	require.Equal(t, "video-bucket", (*built)[0].Bucket)

	backup.SecretAccessKey = "rotated-sk"
	_, err = svc.backup.UpdateS3Config(ctx, backup)
	require.NoError(t, err)
	require.Nil(t, svc.VideoStorageSnapshot(), "backup credentials changed the effective video configuration")
	second, err := svc.LoadVideoStorage(ctx)
	require.NoError(t, err)
	require.Equal(t, first.Target, second.Target)
	require.NotSame(t, first.Store, second.Store)
	require.Equal(t, "rotated-sk", (*built)[1].SecretAccessKey)

	svc.Invalidate()
	third, err := svc.LoadVideoStorage(ctx)
	require.NoError(t, err)
	require.Same(t, second.Store, third.Store, "an unchanged complete configuration reuses the client")
	require.Len(t, *built, 2)
	repo.readErr = errors.New("read failed")
	svc.Invalidate()
	_, err = svc.LoadVideoStorage(ctx)
	require.Error(t, err)
	require.Nil(t, svc.VideoStorageSnapshot())
}
