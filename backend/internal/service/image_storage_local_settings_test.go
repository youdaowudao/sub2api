//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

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
	require.Eventually(t, func() bool {
		settings.mu.Lock()
		defer settings.mu.Unlock()
		return settings.imageLoaded
	}, time.Second, 5*time.Millisecond)
	svc := ProvideImageTaskService(&imageTaskMemoryStore{}, settings, nil)
	binding, err := svc.ResolveForSubmit()
	require.NoError(t, err)
	require.True(t, binding.IsLocal())
	binding.Release()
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
	settings.imageDirectoryRound(context.Background())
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
	settings.imageDirectoryRound(context.Background())
	svc := ProvideImageTaskService(&imageTaskMemoryStore{}, settings, nil)
	_, err := svc.ResolveForSubmit()
	require.ErrorIs(t, err, ErrImageTaskUnavailable)
	require.Zero(t, calls)
}

func saveLocalImageSettings(t *testing.T, settings *ImageStorageSettingService, dir, origin string, enable bool) error {
	t.Helper()
	payload := map[string]any{
		"image_storage_patch": map[string]string{"mode": "local", "local_dir": dir, "local_base_url": origin},
	}
	if enable {
		payload["enabled"] = true
	}
	data, err := json.Marshal(payload)
	require.NoError(t, err)
	var input ImageStorageSettings
	require.NoError(t, json.Unmarshal(data, &input))
	_, err = settings.Update(context.Background(), input)
	return err
}

func chooseS3ForImages(t *testing.T, settings *ImageStorageSettingService) error {
	t.Helper()
	var input ImageStorageSettings
	require.NoError(t, json.Unmarshal([]byte(`{"image_storage_patch":{"mode":"s3"}}`), &input))
	_, err := settings.Update(context.Background(), input)
	return err
}

func TestImageStorageDirectoryChangeKeepsBoundWorkAndOldDownloads(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		name := "previous directory"
		if legacy {
			name = "legacy directory"
		}
		t.Run(name, func(t *testing.T) { testImageStorageDirectoryChange(t, legacy) })
	}
}

func testImageStorageDirectoryChange(t *testing.T, legacy bool) {
	t.Helper()
	ctx := context.Background()
	data := localTestPNG(t)
	first, second := filepath.Join(t.TempDir(), "first"), filepath.Join(t.TempDir(), "second")
	fallback := config.ImageStorageConfig{LocalMaxBytes: int64(len(data))}
	if legacy {
		fallback.LocalDir, fallback.LocalBaseURL = first, "https://old-api.example.test"
	}
	settings, repo, _ := newImageStorageFixture(t, fallback)
	t.Cleanup(settings.StopLocalStorage)
	require.NoError(t, saveLocalImageSettings(t, settings, first, "https://old-api.example.test", true))

	store := &countedLocalTaskStore{}
	tasks := ProvideImageTaskService(store, settings, &config.Config{ImageTaskResultTTLSeconds: 7200})
	owner := ImageTaskOwner{UserID: 1, APIKeyID: 1}
	bound, err := tasks.ResolveForSubmit()
	require.NoError(t, err)
	defer bound.Release()
	task, err := tasks.CreateBound(ctx, owner, bound)
	require.NoError(t, err)
	require.NoError(t, saveLocalImageSettings(t, settings, second, "https://new-api.example.test", false))
	next, err := tasks.ResolveForSubmit()
	require.NoError(t, err)
	require.Equal(t, second, next.uploader.localStore.root)
	require.Equal(t, "https://new-api.example.test", next.uploader.localBaseURL)
	next.Release()

	require.NoError(t, tasks.CompleteBound(ctx, task.ID, http.StatusOK, localTestResult(t, data), bound))
	bound.Release()
	completed, err := tasks.Get(ctx, owner, task.ID)
	require.NoError(t, err)
	require.Equal(t, ImageTaskStatusCompleted, completed.Status)
	require.Equal(t, *completed.CompletedAt+7200, completed.ExpiresAt)
	require.Equal(t, *completed.CompletedAt+3600, completed.ResultExpiresAt)
	link, err := url.Parse(completed.ImageURL)
	require.NoError(t, err)
	require.Equal(t, "https", link.Scheme)
	require.Equal(t, "old-api.example.test", link.Host)
	token := link.Query().Get("token")
	require.NotEmpty(t, token)
	require.FileExists(t, filepath.Join(first, task.ID, "0.png"))
	require.NoFileExists(t, filepath.Join(second, task.ID, "0.png"))
	_, err = tasks.ResolveForSubmit()
	require.ErrorIs(t, err, ErrImageTaskUnavailable, "the prior directory still counts against the common quota")
	settings.mu.Lock()
	users := settings.directories[localImageDirectoryID(second)].users
	settings.mu.Unlock()
	require.Zero(t, users, "availability rejection must unpin the directory")
	require.NoError(t, chooseS3ForImages(t, settings))
	_, err = tasks.ResolveForSubmit()
	require.ErrorIs(t, err, ErrImageTasksDisabled, "new tasks do not fall back to local when S3 lacks credentials")

	checkDownload := func(service *ImageTaskService) {
		t.Helper()
		gets := store.gets
		download, err := service.OpenLocalResult(ctx, task.ID, "0", token)
		require.NoError(t, err)
		defer download.Reader.Close()
		actual, err := io.ReadAll(download.Reader)
		require.NoError(t, err)
		require.Equal(t, data, actual)
		require.Equal(t, gets+1, store.gets)
	}
	checkDownload(tasks)
	directoryID := store.record.LocalDirectoryID
	require.NotEmpty(t, directoryID)
	if legacy {
		store.record.LocalDirectoryID = ""
		checkDownload(tasks)
	}
	settings.StopLocalStorage()
	restarted := NewImageStorageSettingService(repo, nil, nil, nil, config.ImageStorageConfig{LocalMaxBytes: int64(len(data))})
	restarted.imageDirectoryRound(ctx)
	restartedTasks := ProvideImageTaskService(store, restarted, nil)
	checkDownload(restartedTasks)
	store.record.LocalDirectoryID = directoryID
	checkDownload(restartedTasks)
	require.NoError(t, saveLocalImageSettings(t, restarted, second, "https://new-api.example.test", false))
	t.Cleanup(restarted.StopLocalStorage)
	_, err = ProvideImageTaskService(store, restarted, nil).ResolveForSubmit()
	require.ErrorIs(t, err, ErrImageTaskUnavailable, "restart restores the shared quota")
}

func TestImageStorageInvalidLocalSavePreservesCurrentSettings(t *testing.T) {
	ctx := context.Background()
	settings, repo, _ := newImageStorageFixture(t, config.ImageStorageConfig{})
	t.Cleanup(settings.StopLocalStorage)
	active := filepath.Join(t.TempDir(), "active")
	require.NoError(t, saveLocalImageSettings(t, settings, active, "https://api.example.test", true))
	before, err := repo.GetValue(ctx, settingKeyImageStorageConfig)
	require.NoError(t, err)

	probe := filepath.Join(t.TempDir(), "must-not-create")
	require.ErrorContains(t, saveLocalImageSettings(t, settings, probe, "https://api.example.test/v1", false), "HTTPS API download address")
	require.NoDirExists(t, probe)
	require.ErrorContains(t, saveLocalImageSettings(t, settings, probe, "https://[api.example.test]", false), "HTTPS API download address")
	require.ErrorContains(t, saveLocalImageSettings(t, settings, probe, "https://2001:db8::1", false), "HTTPS API download address")
	require.ErrorContains(t, saveLocalImageSettings(t, settings, probe, "https://256.0.0.1", false), "HTTPS API download address")
	require.NoDirExists(t, probe)
	require.ErrorContains(t, saveLocalImageSettings(t, settings, filepath.Join(active, "nested"), "https://api.example.test", false), "outside")
	require.NoDirExists(t, filepath.Join(active, "nested"))
	nonDedicated := t.TempDir()
	require.NoError(t, os.Chmod(nonDedicated, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(nonDedicated, "existing-data"), []byte("fixture"), 0o600))
	require.ErrorContains(t, saveLocalImageSettings(t, settings, nonDedicated, "https://api.example.test", false), "unexpected entry")
	after, err := repo.GetValue(ctx, settingKeyImageStorageConfig)
	require.NoError(t, err)
	require.Equal(t, before, after)
	binding, err := settings.ResolveSubmission()
	require.NoError(t, err)
	defer binding.Release()
	require.Equal(t, active, binding.uploader.localStore.root)
}

func TestChangingUnrestoredImageDirectoryDoesNotCreatePreviousDirectory(t *testing.T) {
	ctx := context.Background()
	previous := filepath.Join(t.TempDir(), "previous")
	next := filepath.Join(t.TempDir(), "next")
	row, err := json.Marshal(map[string]any{
		"enabled": true, "image_storage_mode": "local", "local_dir": previous, "local_base_url": "https://api.example.test",
	})
	require.NoError(t, err)
	settings, repo, _ := newImageStorageFixture(t, config.ImageStorageConfig{})
	t.Cleanup(settings.StopLocalStorage)
	require.NoError(t, repo.Set(ctx, settingKeyImageStorageConfig, string(row)))
	require.NoError(t, saveLocalImageSettings(t, settings, next, "https://api.example.test", false))
	require.NoDirExists(t, previous)
	binding, err := settings.ResolveSubmission()
	require.NoError(t, err)
	defer binding.Release()
	require.Equal(t, next, binding.uploader.localStore.root)
}

func TestLocalImageAddressAcceptsIPv6AndInternationalHosts(t *testing.T) {
	for input, expected := range map[string]string{
		"https://[2001:db8::1]/":     "https://[2001:db8::1]",
		"https://[2001:db8::1]:443/": "https://[2001:db8::1]:443",
		"https://ab--cd.example/":    "https://ab--cd.example",
		"https://例え.example/":        "https://xn--r8jz45g.example",
	} {
		got, err := normalizeLocalImageOrigin(input)
		require.NoError(t, err)
		require.Equal(t, expected, got)
	}
}

func TestImageStorageRejectsSymlinkAncestorForPreviouslyOpenedDirectory(t *testing.T) {
	settings, _, _ := newImageStorageFixture(t, config.ImageStorageConfig{})
	t.Cleanup(settings.StopLocalStorage)
	base := t.TempDir()
	parent := filepath.Join(base, "parent")
	dir := filepath.Join(parent, "results")
	require.NoError(t, saveLocalImageSettings(t, settings, dir, "https://api.example.test", true))

	moved := filepath.Join(base, "moved")
	require.NoError(t, os.Rename(parent, moved))
	require.NoError(t, os.Symlink(moved, parent))
	require.ErrorContains(t, saveLocalImageSettings(t, settings, dir, "https://other-api.example.test", false), "directory chain")
}

func TestImageStorageModeOnlyPreservesDeploymentS3AndLatestVideoSettings(t *testing.T) {
	ctx := context.Background()
	fallback := videoYAMLFixture()
	settings, repo, _ := newImageStorageFixtureWithKey(t, fallback, false)
	t.Cleanup(settings.StopLocalStorage)
	videoBefore, err := settings.LoadVideoStorage(ctx)
	require.NoError(t, err)
	require.True(t, videoBefore.Enabled)
	require.NoError(t, saveLocalImageSettings(t, settings, filepath.Join(t.TempDir(), "results"), "https://api.example.test", true))
	require.Same(t, videoBefore, settings.VideoStorageSnapshot())
	require.Empty(t, settings.videoWake)
	var invalid ImageStorageSettings
	require.Error(t, json.Unmarshal([]byte(`{"image_storage_patch":null}`), &invalid))
	require.Same(t, videoBefore, settings.VideoStorageSnapshot())
	raw, err := repo.GetValue(ctx, settingKeyImageStorageConfig)
	require.NoError(t, err)
	require.NotContains(t, raw, fallback.SecretAccessKey)
	require.Contains(t, raw, `"s3_from_deployment":true`)

	// An old client can update its existing fields while local is selected.
	config, selection, err := settings.GetWithSelection(ctx)
	require.NoError(t, err)
	require.Equal(t, "local", selection.Mode)
	require.True(t, config.Enabled)
	require.True(t, config.VideoStorageEnabled)
	config.VideoStorageEnabled = false
	_, err = settings.Update(ctx, *config)
	require.NoError(t, err)
	require.NoError(t, chooseS3ForImages(t, settings))
	restarted := NewImageStorageSettingService(repo, nil, nil, nil, fallback)
	stored, selection, err := restarted.GetWithSelection(ctx)
	require.NoError(t, err)
	require.Equal(t, "s3", selection.Mode)
	require.True(t, stored.Enabled)
	require.False(t, stored.VideoStorageEnabled)
	require.Equal(t, fallback.Bucket, stored.Bucket)
	require.True(t, restarted.SecretConfigured(ctx))
}

func TestImageStorageRecoversInitialReadWithoutLocalDirectories(t *testing.T) {
	ctx := context.Background()
	repo := newStubSettingRepo()
	repo.readErr = errors.New("test lookup unavailable")
	settings := NewImageStorageSettingService(repo, nil, nil, nil, config.ImageStorageConfig{})
	settings.managedStartup = true
	settings.imageDirectoryRound(ctx)
	settings.mu.Lock()
	needsRetry := settings.needsImageDirectoryWorkerLocked()
	settings.mu.Unlock()
	require.True(t, needsRetry)
	_, err := settings.ResolveSubmission()
	require.ErrorIs(t, err, ErrImageTaskUnavailable)

	repo.readErr = nil
	dir := filepath.Join(t.TempDir(), "persisted")
	raw, err := json.Marshal(map[string]any{
		"enabled": true, "image_storage_mode": "local", "local_dir": dir, "local_base_url": "https://api.example.test",
	})
	require.NoError(t, err)
	require.NoError(t, repo.Set(ctx, settingKeyImageStorageConfig, string(raw)))
	settings.imageDirectoryRound(ctx)
	settings.imageDirectoryRound(ctx)
	require.Equal(t, 2, repo.reads)
	binding, err := settings.ResolveSubmission()
	require.NoError(t, err)
	defer binding.Release()
	require.Equal(t, dir, binding.uploader.localStore.root)
}

type lateImageStorageRepo struct {
	*stubSettingRepo
	apply func() (bool, error)
}

func (r *lateImageStorageRepo) CompareAndSetImageStorageConfig(ctx context.Context, expected *time.Time, revision time.Time, value string) (bool, error) {
	if r.apply == nil {
		r.apply = func() (bool, error) {
			return r.stubSettingRepo.CompareAndSetImageStorageConfig(ctx, expected, revision, value)
		}
		return false, errors.New("late response fixture")
	}
	return r.stubSettingRepo.CompareAndSetImageStorageConfig(ctx, expected, revision, value)
}

func TestImageStorageReconcilesOrSupersedesLateSave(t *testing.T) {
	ctx := context.Background()
	for _, supersede := range []bool{false, true} {
		t.Run(map[bool]string{false: "reconcile", true: "supersede"}[supersede], func(t *testing.T) {
			repo := &lateImageStorageRepo{stubSettingRepo: newStubSettingRepo()}
			settings := NewImageStorageSettingService(repo, nil, nil, func(context.Context, *config.ImageStorageConfig) (ImageStorage, error) {
				return &recordingStorage{}, nil
			}, videoYAMLFixture())
			t.Cleanup(settings.StopLocalStorage)
			dir := filepath.Join(t.TempDir(), "results")
			data, err := json.Marshal(map[string]any{
				"enabled": true, "video_storage_enabled": false,
				"image_storage_patch": map[string]string{"mode": "local", "local_dir": dir, "local_base_url": "https://api.example.test"},
			})
			require.NoError(t, err)
			var input ImageStorageSettings
			require.NoError(t, json.Unmarshal(data, &input))
			_, err = settings.Update(ctx, input)
			require.ErrorContains(t, err, "could not be confirmed")
			_, before, err := settings.GetWithSelection(ctx)
			require.NoError(t, err)
			require.Equal(t, "s3", before.Mode, "the first read cannot rule out a late write")
			if supersede {
				require.NoError(t, chooseS3ForImages(t, settings))
			}
			applied, err := repo.apply()
			require.NoError(t, err)
			require.Equal(t, !supersede, applied)
			video, err := settings.LoadVideoStorage(ctx)
			require.NoError(t, err)
			require.True(t, video.Enabled, "a cold video load uses the previous snapshot until the write is confirmed")
			_, after, err := settings.GetWithSelection(ctx)
			require.NoError(t, err)
			if supersede {
				require.Equal(t, "s3", after.Mode)
				return
			}
			require.Equal(t, "local", after.Mode)
			confirmedVideo, err := settings.LoadVideoStorage(ctx)
			require.NoError(t, err)
			require.False(t, confirmedVideo.Enabled)
			binding, err := settings.ResolveSubmission()
			require.NoError(t, err)
			defer binding.Release()
			require.Equal(t, dir, binding.uploader.localStore.root)
		})
	}
}

type blockedBackupImageSettingsRepo struct {
	*stubSettingRepo
	started, resume chan struct{}
}

func (r *blockedBackupImageSettingsRepo) GetValue(ctx context.Context, key string) (string, error) {
	if key == settingKeyBackupS3Config {
		close(r.started)
		<-r.resume
	}
	return r.stubSettingRepo.GetValue(ctx, key)
}

func TestImageStorageOldDownloadDoesNotWaitForBackupCredentials(t *testing.T) {
	ctx := context.Background()
	repo := &blockedBackupImageSettingsRepo{
		stubSettingRepo: newStubSettingRepo(), started: make(chan struct{}), resume: make(chan struct{}),
	}
	defer close(repo.resume)
	seedBackupS3(t, repo.stubSettingRepo, BackupS3Config{Bucket: "fixture-bucket", AccessKeyID: "fixture-id", SecretAccessKey: "fixture-secret"})
	backup := NewBackupService(repo, &config.Config{}, reversibleEncryptor{}, nil, nil)
	settings := NewImageStorageSettingService(repo, reversibleEncryptor{}, backup, nil, config.ImageStorageConfig{})
	t.Cleanup(settings.StopLocalStorage)
	require.NoError(t, saveLocalImageSettings(t, settings, filepath.Join(t.TempDir(), "results"), "https://api.example.test", true))
	_, err := settings.Update(ctx, ImageStorageSettings{Enabled: true, ReuseBackupS3: true})
	require.NoError(t, err)
	store := &countedLocalTaskStore{}
	tasks := ProvideImageTaskService(store, settings, nil)
	owner := ImageTaskOwner{UserID: 1, APIKeyID: 1}
	binding, err := tasks.ResolveForSubmit()
	require.NoError(t, err)
	task, err := tasks.CreateBound(ctx, owner, binding)
	require.NoError(t, err)
	require.NoError(t, tasks.CompleteBound(ctx, task.ID, http.StatusOK, localTestResult(t, localTestPNG(t)), binding))
	binding.Release()
	complete, err := tasks.Get(ctx, owner, task.ID)
	require.NoError(t, err)
	token := localTestToken(t, complete.ImageURL)
	require.NoError(t, chooseS3ForImages(t, settings))
	go func() { _, _ = settings.ResolveSubmission() }()
	select {
	case <-repo.started:
	case <-time.After(2 * time.Second):
		t.Fatal("S3 resolver did not reach the backup setting")
	}

	result := make(chan error, 1)
	go func() {
		download, err := tasks.OpenLocalResult(ctx, task.ID, "0", token)
		if err == nil {
			err = download.Reader.Close()
		}
		result <- err
	}()
	select {
	case err := <-result:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("a local download waited for unrelated S3 settings")
	}
}
