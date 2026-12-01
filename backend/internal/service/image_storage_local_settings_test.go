//go:build unit && !red_old

package service

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestLocalImageSettingsStrictCachedResolution(t *testing.T) {
	cfg := config.ImageStorageConfig{Enabled: true,
		LocalDir:     filepath.Join(t.TempDir(), "async-images"),
		LocalBaseURL: "https://api.example.test", LocalMaxBytes: 1 << 20,
		MaxDownloadByte: 987,
	}
	repo := newStubSettingRepo()
	factoryCalls := 0
	settings := ProvideImageStorageSettingService(repo, nil, nil, func(context.Context, *config.ImageStorageConfig) (ImageStorage, error) {
		factoryCalls++
		return nil, errors.New("S3 must not be initialized")
	}, &config.Config{ImageStorage: cfg})
	t.Cleanup(settings.StopLocalStorage)
	svc := ProvideImageTaskService(&imageTaskMemoryStore{}, settings)
	binding, err := svc.ResolveForSubmit()
	require.NoError(t, err)
	require.True(t, binding.IsLocal())
	require.Equal(t, int64(987), binding.uploader.maxDownloadBytes)
	require.Equal(t, 1, repo.reads)
	_, err = svc.ResolveForSubmit()
	require.NoError(t, err)
	require.Equal(t, 1, repo.reads)

	// Existing stored settings take precedence over the YAML fallback.
	_, err = settings.Update(context.Background(), ImageStorageSettings{Enabled: false, ReuseBackupS3: true})
	require.NoError(t, err)
	_, err = svc.ResolveForSubmit()
	require.ErrorIs(t, err, ErrImageTasksDisabled)
	_, err = settings.Update(context.Background(), ImageStorageSettings{Enabled: true, ReuseBackupS3: true, MaxDownloadBytes: 321})
	require.NoError(t, err)
	binding, err = svc.ResolveForSubmit()
	require.NoError(t, err)
	require.Equal(t, int64(321), binding.uploader.maxDownloadBytes)
	require.Equal(t, 3, repo.reads)
	repo.readErr = errors.New("synthetic database read failure")
	settings.Invalidate()
	_, err = svc.ResolveForSubmit()
	require.ErrorIs(t, err, ErrImageTaskUnavailable)
	_, err = svc.ResolveForSubmit()
	require.ErrorIs(t, err, ErrImageTaskUnavailable)
	require.Equal(t, 4, repo.reads)
	require.Zero(t, factoryCalls)
}

func TestLocalImageSettingsInvalidDoesNotFallBackToS3(t *testing.T) {
	repo := newStubSettingRepo()
	calls := 0
	settings := ProvideImageStorageSettingService(repo, nil, nil, func(context.Context, *config.ImageStorageConfig) (ImageStorage, error) {
		calls++
		return &recordingStorage{}, nil
	}, &config.Config{ImageStorage: config.ImageStorageConfig{
		Enabled: true, LocalDir: "relative", LocalBaseURL: "https://api.example.test", LocalMaxBytes: 1024,
		Bucket: "test", AccessKeyID: "synthetic", SecretAccessKey: "synthetic",
	}})
	t.Cleanup(settings.StopLocalStorage)
	svc := ProvideImageTaskService(&imageTaskMemoryStore{}, settings)
	_, err := svc.ResolveForSubmit()
	require.ErrorIs(t, err, ErrImageTaskUnavailable)
	require.Zero(t, calls)
}
