//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/stretchr/testify/require"
)

func TestHandoffAccountSelectionReadsOnlyMemory(t *testing.T) {
	t.Setenv("SUB2API_WORKER", "1")
	const a, b = int64(951), int64(952)
	ctx := WithUserAccountBlockUserID(context.WithValue(context.Background(), ctxkey.ForcePlatform, PlatformAnthropic), 1)
	cache := &userAccountBlockMemoryCache{}
	settings := NewSettingService(&panelRateLimitSettingRepo{values: map[string]string{"user_account_block_settings": `{"duration_hours":6}`}}, &config.Config{})
	blue, green := NewUserAccountBlockService(cache, settings), NewUserAccountBlockService(cache, settings)
	require.NoError(t, blue.ReloadAfterPredecessors(ctx))
	require.NoError(t, green.ReloadAfterPredecessors(ctx))
	accounts := []Account{
		{ID: a, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Priority: 1},
		{ID: b, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Priority: 2},
	}
	gateway := &GatewayService{accountRepo: stubOpenAIAccountRepo{accounts: accounts}, cache: &stickyGatewayCacheHotpathStub{}, cfg: &config.Config{RunMode: config.RunModeStandard}}
	gateway.SetUserAccountBlockService(green)
	selectID := func(want int64) {
		got, err := gateway.SelectAccountWithLoadAwareness(ctx, nil, "", "", nil, "", 0)
		require.NoError(t, err)
		require.NotNil(t, got)
		require.Equal(t, want, got.Account.ID)
	}
	selectID(a)
	_, err := blue.Block(ctx, 1, a)
	require.NoError(t, err)
	selectID(a)
	require.Equal(t, 2, cache.readCalls)
	require.NoError(t, green.ReloadAfterPredecessors(ctx))
	selectID(b)
	cache.readErr = errors.New("synthetic Redis unavailable")
	selectID(b)
	require.Equal(t, 3, cache.readCalls)
	require.NoError(t, green.Unblock(ctx, 1, a))
	selectID(a)
	require.Equal(t, 3, cache.readCalls)
}

func TestLocalImageHandoffInventoriesLateFilesBeforeAdmission(t *testing.T) {
	ctx := context.Background()
	data := localTestPNG(t)
	first, second, third := filepath.Join(t.TempDir(), "first"), filepath.Join(t.TempDir(), "second"), filepath.Join(t.TempDir(), "third")
	repo := newStubSettingRepo()
	cfg := config.ImageStorageConfig{LocalMaxBytes: int64(len(data))}
	blue := NewImageStorageSettingService(repo, nil, nil, nil, cfg)
	t.Cleanup(blue.StopLocalStorageBackground)
	require.NoError(t, saveLocalImageSettings(t, blue, first, "https://old-api.example.test", true))
	blueTasks := ProvideImageTaskService(&imageTaskMemoryStore{}, blue, nil)
	blueBinding, err := blueTasks.ResolveForSubmit()
	require.NoError(t, err)
	defer blueBinding.Release()
	owner := ImageTaskOwner{UserID: 1, APIKeyID: 1}
	blueTask, err := blueTasks.CreateBound(ctx, owner, blueBinding)
	require.NoError(t, err)

	green := NewImageStorageSettingService(repo, nil, nil, nil, cfg)
	green.handoffPending = true
	t.Cleanup(green.StopLocalStorageBackground)
	green.imageDirectoryRound(ctx)
	greenTasks := ProvideImageTaskService(&imageTaskMemoryStore{}, green, nil)
	_, err = greenTasks.ResolveForSubmit()
	require.ErrorIs(t, err, ErrImageTaskHandover)
	require.NoError(t, saveLocalImageSettings(t, green, second, "https://new-api.example.test", false))
	require.NoError(t, saveLocalImageSettings(t, green, third, "https://third-api.example.test", false))
	_, err = greenTasks.ResolveForSubmit()
	require.ErrorIs(t, err, ErrImageTaskHandover)
	require.NoError(t, blueTasks.CompleteBound(ctx, blueTask.ID, 200, localTestResult(t, data), blueBinding))
	blueBinding.Release()
	blue.StopLocalStorageBackground()

	// Force one inventory failure after the old worker exits. It must neither
	// authorize a new local task nor discard the old directory index.
	badFile := filepath.Join(third, "unexpected-entry")
	require.NoError(t, os.WriteFile(badFile, []byte("fixture"), 0600))
	require.NoError(t, green.ReloadAfterPredecessors(ctx))
	_, err = greenTasks.ResolveForSubmit()
	require.ErrorIs(t, err, ErrImageTaskUnavailable)
	require.FileExists(t, filepath.Join(first, blueTask.ID, "0.png"))
	repo.mu.Lock()
	before := repo.reads
	repo.mu.Unlock()
	require.NoError(t, os.Remove(badFile))
	green.imageDirectoryRound(ctx)
	repo.mu.Lock()
	after := repo.reads
	repo.mu.Unlock()
	require.Equal(t, before, after, "inventory failure recovery must not query settings")
	_, err = greenTasks.ResolveForSubmit()
	require.ErrorIs(t, err, ErrImageTaskUnavailable, "late file consumes the entire shared quota")
	view, err := blueTasks.Get(ctx, owner, blueTask.ID)
	require.NoError(t, err)
	peerDownloads := ProvideImageTaskService(blueTasks.store, green, nil)
	link, err := url.Parse(view.ImageURL)
	require.NoError(t, err)
	download, err := peerDownloads.OpenLocalResult(ctx, blueTask.ID, "0", link.Query().Get("token"))
	require.NoError(t, err)
	actual, err := io.ReadAll(download.Reader)
	require.NoError(t, err)
	require.NoError(t, download.Reader.Close())
	require.Equal(t, data, actual)

	expired := time.Now().Add(-2 * time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(first, blueTask.ID), expired, expired))
	green.imageDirectoryRound(ctx)
	require.NoDirExists(t, filepath.Join(first, blueTask.ID))
	binding, err := greenTasks.ResolveForSubmit()
	require.NoError(t, err)
	defer binding.Release()
	require.Equal(t, third, binding.uploader.localStore.root)
}

type handoffStatsSettingsRepo struct {
	panelRateLimitSettingRepo
	reads int
}

func (r *handoffStatsSettingsRepo) GetMultiple(ctx context.Context, keys []string) (map[string]string, error) {
	r.reads++
	return r.panelRateLimitSettingRepo.GetMultiple(ctx, keys)
}

func TestHandoffVideoStatisticsSettingsReuseLocalResults(t *testing.T) {
	t.Setenv("SUB2API_WORKER", "1")
	ctx := context.Background()
	repo := &handoffStatsSettingsRepo{}
	blue, green := NewSettingService(repo, &config.Config{}), NewSettingService(repo, &config.Config{})
	config := VideoSuccessSource{URL: "https://stats.example.test/data", Enabled: true, ShowCounts: true}
	require.NoError(t, blue.SaveVideoSuccessSource(ctx, config))
	require.NoError(t, green.ReloadAfterPredecessors(ctx))
	old := green.videoSuccessSnapshot()
	old.feed = map[string][]VideoSuccessRecord{"existing": {{Scope: "model"}}}
	green.videoSuccess.current.Store(&old)
	config.ShowCounts = false
	require.NoError(t, blue.SaveVideoSuccessSource(ctx, config))
	view, err := green.GetVideoSuccessSource()
	require.NoError(t, err)
	require.True(t, view.ShowCounts)
	require.Equal(t, 1, repo.reads)
	require.NoError(t, green.ReloadAfterPredecessors(ctx))
	view, err = green.GetVideoSuccessSource()
	require.NoError(t, err)
	require.False(t, view.ShowCounts)
	require.Equal(t, old.feed, green.videoSuccessSnapshot().feed)
	require.Equal(t, 2, repo.reads)
}

type handoffStalledWriteRepo struct {
	panelRateLimitSettingRepo
	committed chan struct{}
	resume    chan struct{}
}

func (r *handoffStalledWriteRepo) SetMultiple(ctx context.Context, values map[string]string) error {
	err := r.panelRateLimitSettingRepo.SetMultiple(ctx, values)
	close(r.committed)
	<-r.resume
	return err
}

func TestHandoffSettingsWaitForLocalSaveBeforeReading(t *testing.T) {
	ctx := context.Background()
	repo := &handoffStalledWriteRepo{committed: make(chan struct{}), resume: make(chan struct{})}
	cfg := &config.Config{}
	cfg.SetForwardedClientIPSettings(false, []string{})
	settings := NewSettingService(repo, cfg)
	saved := make(chan error, 1)
	go func() {
		saved <- settings.UpdateSettings(ctx, &SystemSettings{
			APIKeyACLTrustForwardedIP: true, ForwardedClientIPHeaders: []string{"X-Original-IP"},
		})
	}()
	select {
	case <-repo.committed:
	case <-time.After(time.Second):
		t.Fatal("local admin write did not commit")
	}
	defer func() {
		select {
		case <-repo.resume:
		default:
			close(repo.resume)
		}
	}()
	// The retiring peer commits a newer value before its process exits.
	require.NoError(t, repo.panelRateLimitSettingRepo.SetMultiple(ctx, map[string]string{
		SettingKeyAPIKeyACLTrustForwardedIP: "false", SettingKeyForwardedClientIPHeaders: `["X-Other-IP"]`,
	}))
	reloaded := make(chan error, 1)
	go func() { reloaded <- settings.ReloadAfterPredecessors(ctx) }()
	select {
	case <-reloaded:
		t.Fatal("handoff must wait for the local save publication")
	case <-time.After(20 * time.Millisecond):
	}
	close(repo.resume)
	require.NoError(t, <-saved)
	require.NoError(t, <-reloaded)
	confirmed := cfg.ForwardedClientIPSettings()
	require.False(t, confirmed.TrustForwardedIP)
	require.Equal(t, []string{"X-Other-Ip"}, confirmed.Headers)
}

func TestHandoffLocalImagesDoNotDependOnInvalidVideoBackup(t *testing.T) {
	ctx := context.Background()
	repo := newStubSettingRepo()
	root := filepath.Join(t.TempDir(), "images")
	// A confirmed local configuration remains valid even when optional
	// video storage refers to a missing backup connection.
	record := imageStorageRecord{Mode: imageStorageLocal, LocalDir: root, LocalBaseURL: "https://api.example.test",
		imageStorageValues: imageStorageValues(ImageStorageSettings{Enabled: true, VideoStorageEnabled: true, ReuseBackupS3: true})}
	raw, err := json.Marshal(record)
	require.NoError(t, err)
	require.NoError(t, repo.Set(ctx, settingKeyImageStorageConfig, string(raw)))
	settings := NewImageStorageSettingService(repo, nil, nil, nil, config.ImageStorageConfig{LocalMaxBytes: 1 << 20})
	settings.handoffPending = true
	t.Cleanup(settings.StopLocalStorageBackground)
	require.NoError(t, settings.ReloadAfterPredecessors(ctx))
	binding, err := settings.ResolveSubmission()
	require.NoError(t, err)
	defer binding.Release()
	require.True(t, binding.IsLocal())
	require.Nil(t, settings.VideoStorageSnapshot())
}

type handoffSettlementRepo struct {
	VideoRelayRepository
	binding *VideoRelayStorageBinding
}

func (r *handoffSettlementRepo) Settle(ctx context.Context, task *VideoRelayTask, change VideoRelaySettlement) (*VideoRelayTask, *UsageBillingApplyResult, error) {
	r.binding = change.StorageBinding
	updated := *task
	updated.BillingState, updated.Status = VideoRelayCharged, VideoRelayStatusCompleted
	return &updated, &UsageBillingApplyResult{Applied: true}, ctx.Err()
}

func TestHandoffFinancialCompletionKeepsValidSnapshotOnReadFailure(t *testing.T) {
	ctx := context.Background()
	settings, repo, _ := newImageStorageFixture(t, videoYAMLFixture())
	settings.handoffPending = true
	t.Cleanup(settings.StopLocalStorageBackground)
	snapshot, err := settings.LoadVideoStorage(ctx)
	require.NoError(t, err)
	require.True(t, snapshot.Enabled)

	repo.mu.Lock()
	repo.readErr = errors.New("synthetic temporarily unavailable database")
	repo.mu.Unlock()
	require.Error(t, settings.ReloadAfterPredecessors(ctx))
	require.Same(t, snapshot, settings.VideoStorageSnapshot())

	funds := &handoffSettlementRepo{}
	relay := ProvideVideoRelayService(funds, nil, nil, settings)
	done := make(chan error, 1)
	settings.videoMu.Lock()
	go func() {
		task := &VideoRelayTask{BillingState: VideoRelayHeld}
		_, _, err := relay.settleVideoRelay(ctx, ctx, task, VideoRelaySettlement{Completed: true})
		done <- err
	}()
	var settlementErr error
	select {
	case settlementErr = <-done:
		settings.videoMu.Unlock()
	case <-time.After(time.Second):
		settings.videoMu.Unlock()
		t.Fatal("financial settlement waited for the configuration publication lock")
	}
	require.NoError(t, settlementErr)
	require.NotNil(t, funds.binding)
	require.Equal(t, snapshot.Target, funds.binding.Target)
}

type handoffBackupRepo struct {
	*stubSettingRepo
	backupReadErr error
}

func (r *handoffBackupRepo) GetValue(ctx context.Context, key string) (string, error) {
	if key == settingKeyBackupS3Config && r.backupReadErr != nil {
		return "", r.backupReadErr
	}
	return r.stubSettingRepo.GetValue(ctx, key)
}

func handoffBackupService(repo SettingRepository) *BackupService {
	return NewBackupService(repo, &config.Config{Totp: config.TotpConfig{EncryptionKeyConfigured: true}}, reversibleEncryptor{}, nil, nil)
}

func saveHandoffBackup(t *testing.T, backup *BackupService, bucket string) {
	t.Helper()
	_, err := backup.UpdateS3Config(context.Background(), BackupS3Config{
		Endpoint: "https://backup.example.test", Region: "auto", Bucket: bucket,
		AccessKeyID: "fixture-ak", SecretAccessKey: "fixture-sk",
	})
	require.NoError(t, err)
}

func TestHandoffReconcilesCommittedUnconfirmedImageAndVideoSave(t *testing.T) {
	ctx := context.Background()
	repo := &lateImageStorageRepo{stubSettingRepo: newStubSettingRepo()}
	backup := handoffBackupService(repo)
	saveHandoffBackup(t, backup, "first-backup")
	fallback := videoYAMLFixture()
	fallback.VideoStorageEnabled = false
	settings := NewImageStorageSettingService(repo, reversibleEncryptor{}, backup, func(context.Context, *config.ImageStorageConfig) (ImageStorage, error) {
		return &recordingStorage{}, nil
	}, fallback)
	settings.handoffPending = true
	t.Cleanup(settings.StopLocalStorageBackground)
	before, err := settings.LoadVideoStorage(ctx)
	require.NoError(t, err)
	require.False(t, before.Enabled)
	root := filepath.Join(t.TempDir(), "images")
	_, err = settings.Update(ctx, ImageStorageSettings{
		Enabled: true, VideoStorageEnabled: true, ReuseBackupS3: true,
		ImageStoragePatch: &ImageStorageSelection{Mode: imageStorageLocal, LocalDir: root, LocalBaseURL: "https://api.example.test"},
	})
	require.ErrorContains(t, err, "could not be confirmed")
	applied, err := repo.apply()
	require.NoError(t, err)
	require.True(t, applied)
	require.NotNil(t, settings.pendingWrite)
	require.NoError(t, settings.ReloadAfterPredecessors(ctx))
	require.Nil(t, settings.pendingWrite)
	after := settings.VideoStorageSnapshot()
	require.True(t, after.Enabled)
	binding, err := settings.ResolveSubmission()
	require.NoError(t, err)
	defer binding.Release()
	require.Equal(t, root, binding.uploader.localStore.root)
	saveHandoffBackup(t, backup, "second-backup")
	require.Nil(t, settings.VideoStorageSnapshot())
	latest, err := settings.LoadVideoStorage(ctx)
	require.NoError(t, err)
	require.True(t, latest.Enabled, "backup invalidation must not reload the unconfirmed write's old configuration")
	require.NotEqual(t, after.Target, latest.Target)
}

func TestHandoffS3KeepsUploaderThroughBackupReadFailure(t *testing.T) {
	ctx := context.Background()
	repo := &handoffBackupRepo{stubSettingRepo: newStubSettingRepo()}
	backup := handoffBackupService(repo)
	saveHandoffBackup(t, backup, "backup-bucket")
	fallback := videoYAMLFixture()
	fallback.Enabled = true
	settings := NewImageStorageSettingService(repo, reversibleEncryptor{}, backup, func(context.Context, *config.ImageStorageConfig) (ImageStorage, error) {
		return &recordingStorage{}, nil
	}, fallback)
	settings.handoffPending = true
	t.Cleanup(settings.StopLocalStorageBackground)
	old, err := settings.ResolveSubmission()
	require.NoError(t, err)
	raw, err := json.Marshal(ImageStorageSettings{Enabled: true, VideoStorageEnabled: true, ReuseBackupS3: true})
	require.NoError(t, err)
	require.NoError(t, repo.Set(ctx, settingKeyImageStorageConfig, string(raw)))

	repo.backupReadErr = errors.New("temporary backup settings read failure")
	require.Error(t, settings.ReloadAfterPredecessors(ctx))
	unchanged, err := settings.ResolveSubmission()
	require.NoError(t, err)
	require.Same(t, old.uploader, unchanged.uploader)
	repo.backupReadErr = nil
	require.NoError(t, settings.ReloadAfterPredecessors(ctx))
	newBinding, err := settings.ResolveSubmission()
	require.NoError(t, err)
	require.NotSame(t, old.uploader, newBinding.uploader)
	require.True(t, settings.VideoStorageSnapshot().Enabled)
}

func TestHandoffDiscardsClientBuiltBeforeConcurrentBackupSave(t *testing.T) {
	ctx := context.Background()
	repo := newStubSettingRepo()
	backup := handoffBackupService(repo)
	saveHandoffBackup(t, backup, "first-backup")
	settings := NewImageStorageSettingService(repo, reversibleEncryptor{}, backup, func(context.Context, *config.ImageStorageConfig) (ImageStorage, error) {
		return &recordingStorage{}, nil
	}, videoYAMLFixture())
	settings.handoffPending = true
	t.Cleanup(settings.StopLocalStorageBackground)
	old, err := settings.LoadVideoStorage(ctx)
	require.NoError(t, err)
	raw, err := json.Marshal(ImageStorageSettings{Enabled: true, VideoStorageEnabled: true, ReuseBackupS3: true})
	require.NoError(t, err)
	require.NoError(t, repo.Set(ctx, settingKeyImageStorageConfig, string(raw)))
	entered, release := make(chan struct{}), make(chan struct{})
	var first bool = true
	settings.factory = func(ctx context.Context, _ *config.ImageStorageConfig) (ImageStorage, error) {
		if first {
			first = false
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return &recordingStorage{}, nil
	}
	done := make(chan error, 1)
	go func() { done <- settings.ReloadAfterPredecessors(ctx) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("handoff did not enter client construction")
	}
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	saveHandoffBackup(t, backup, "second-backup")
	require.Same(t, old, settings.VideoStorageSnapshot(), "independent existing snapshot remains usable")
	close(release)
	require.Error(t, <-done)
	require.Same(t, old, settings.VideoStorageSnapshot())
	require.NoError(t, settings.ReloadAfterPredecessors(ctx))
	require.NotEqual(t, old.Target, settings.VideoStorageSnapshot().Target)
	require.Equal(t, "second-backup", settings.videoClientCfg.Bucket)
}

type handoffUnconfirmedRepo struct {
	*handoffBackupRepo
	loseWrite bool
}

func (r *handoffUnconfirmedRepo) CompareAndSetImageStorageConfig(ctx context.Context, previous *time.Time, revision time.Time, value string) (bool, error) {
	written, err := r.stubSettingRepo.CompareAndSetImageStorageConfig(ctx, previous, revision, value)
	if written && r.loseWrite {
		r.loseWrite = false
		return false, errors.New("committed settings reply lost")
	}
	return written, err
}

func TestHandoffReconcilesLocalSaveAfterPartialInventorySuccess(t *testing.T) {
	ctx := context.Background()
	repo := &handoffUnconfirmedRepo{handoffBackupRepo: &handoffBackupRepo{stubSettingRepo: newStubSettingRepo()}}
	backup := handoffBackupService(repo)
	saveHandoffBackup(t, backup, "backup-bucket")
	first, second := filepath.Join(t.TempDir(), "first"), filepath.Join(t.TempDir(), "second")
	initial := imageStorageRecord{Mode: imageStorageLocal, LocalDir: first, LocalBaseURL: "https://api.example.test",
		imageStorageValues: imageStorageValues(ImageStorageSettings{Enabled: true, VideoStorageEnabled: true, ReuseBackupS3: true, Prefix: "initial/"})}
	raw, err := json.Marshal(initial)
	require.NoError(t, err)
	require.NoError(t, repo.Set(ctx, settingKeyImageStorageConfig, string(raw)))
	settings := NewImageStorageSettingService(repo, reversibleEncryptor{}, backup, func(context.Context, *config.ImageStorageConfig) (ImageStorage, error) {
		return &recordingStorage{}, nil
	}, config.ImageStorageConfig{LocalMaxBytes: 1 << 20})
	settings.handoffPending = true
	t.Cleanup(settings.StopLocalStorageBackground)
	repo.backupReadErr = errors.New("temporary backup read failure")
	require.Error(t, settings.ReloadAfterPredecessors(ctx))
	inFlight, err := settings.ResolveSubmission()
	require.NoError(t, err)
	defer inFlight.Release()
	require.Equal(t, first, inFlight.uploader.localStore.root)

	repo.loseWrite = true
	_, err = settings.Update(ctx, ImageStorageSettings{
		Enabled: true, VideoStorageEnabled: true, ReuseBackupS3: true, Prefix: "updated/",
		ImageStoragePatch: &ImageStorageSelection{Mode: imageStorageLocal, LocalDir: second, LocalBaseURL: "https://api.example.test"},
	})
	require.ErrorContains(t, err, "could not be confirmed")
	repo.backupReadErr = nil
	require.NoError(t, settings.ReloadAfterPredecessors(ctx))
	require.Nil(t, settings.pendingWrite)
	current, err := settings.ResolveSubmission()
	require.NoError(t, err)
	defer current.Release()
	require.Equal(t, second, current.uploader.localStore.root)
	require.Equal(t, first, inFlight.uploader.localStore.root)
	require.DirExists(t, first)
	require.Equal(t, "updated/", settings.VideoStorageSnapshot().Prefix)
	saveHandoffBackup(t, backup, "updated-backup")
	snapshot, err := settings.LoadVideoStorage(ctx)
	require.NoError(t, err)
	require.True(t, snapshot.Enabled)
	require.Equal(t, "updated/", snapshot.Prefix)
}

func TestHandoffSnapshotRejectsEarlierLoaderCompletion(t *testing.T) {
	ctx := context.Background()
	repo := newStubSettingRepo()
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	settings := NewImageStorageSettingService(repo, reversibleEncryptor{}, nil, func(ctx context.Context, _ *config.ImageStorageConfig) (ImageStorage, error) {
		if calls.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return &recordingStorage{}, nil
	}, videoYAMLFixture())
	settings.handoffPending = true
	t.Cleanup(settings.StopLocalStorageBackground)
	older := make(chan error, 1)
	go func() { _, err := settings.LoadVideoStorage(ctx); older <- err }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("earlier loader did not start")
	}
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	require.NoError(t, repo.Set(ctx, settingKeyImageStorageConfig, `{"video_storage_enabled":true,"endpoint":"https://storage.example.test","region":"auto","bucket":"new-bucket","access_key_id":"fixture-ak","secret_access_key":"enc:fixture-sk","prefix":"new/"}`))
	require.NoError(t, settings.ReloadAfterPredecessors(ctx))
	current := settings.VideoStorageSnapshot()
	require.True(t, current.Enabled)
	require.Equal(t, "new/", current.Prefix)
	close(release)
	require.Error(t, <-older)
	require.Same(t, current, settings.VideoStorageSnapshot())
}

func TestHandoffReconcilesLocalToS3AfterPartialInventorySuccess(t *testing.T) {
	ctx := context.Background()
	repo := &handoffUnconfirmedRepo{handoffBackupRepo: &handoffBackupRepo{stubSettingRepo: newStubSettingRepo()}}
	backup := handoffBackupService(repo)
	saveHandoffBackup(t, backup, "backup-bucket")
	root := filepath.Join(t.TempDir(), "local")
	initial := imageStorageRecord{Mode: imageStorageLocal, LocalDir: root, LocalBaseURL: "https://api.example.test",
		imageStorageValues: imageStorageValues(ImageStorageSettings{Enabled: true, VideoStorageEnabled: true, ReuseBackupS3: true})}
	raw, err := json.Marshal(initial)
	require.NoError(t, err)
	require.NoError(t, repo.Set(ctx, settingKeyImageStorageConfig, string(raw)))
	settings := NewImageStorageSettingService(repo, reversibleEncryptor{}, backup,
		func(context.Context, *config.ImageStorageConfig) (ImageStorage, error) {
			return &recordingStorage{}, nil
		}, config.ImageStorageConfig{LocalMaxBytes: 1 << 20})
	settings.handoffPending = true
	t.Cleanup(settings.StopLocalStorageBackground)
	repo.backupReadErr = errors.New("temporary backup read failure")
	require.Error(t, settings.ReloadAfterPredecessors(ctx))
	original, err := settings.ResolveSubmission()
	require.NoError(t, err)
	defer original.Release()
	require.True(t, original.IsLocal())

	repo.loseWrite = true
	_, err = settings.Update(ctx, ImageStorageSettings{
		Enabled: true, VideoStorageEnabled: true, ReuseBackupS3: true,
		ImageStoragePatch: &ImageStorageSelection{Mode: imageStorageS3},
	})
	require.ErrorContains(t, err, "could not be confirmed")
	// The row is committed, but its new uploader must not be published
	// before the backup credentials can actually be read.
	require.Error(t, settings.ReloadAfterPredecessors(ctx))
	stillLocal, err := settings.ResolveSubmission()
	require.NoError(t, err)
	defer stillLocal.Release()
	require.Same(t, original.uploader, stillLocal.uploader)
	repo.backupReadErr = nil
	require.NoError(t, settings.ReloadAfterPredecessors(ctx))
	current, err := settings.ResolveSubmission()
	require.NoError(t, err)
	defer current.Release()
	require.False(t, current.IsLocal())
	require.NotNil(t, current.uploader)
	require.Nil(t, settings.pendingWrite)
	require.Equal(t, root, original.uploader.localStore.root)
	require.DirExists(t, root)
	require.True(t, settings.VideoStorageSnapshot().Enabled)
}

func TestSettingsWritePublishesOnlyPresentForwardedIPKeys(t *testing.T) {
	ctx := context.Background()
	repo := &panelRateLimitSettingRepo{values: map[string]string{
		SettingKeyAPIKeyACLTrustForwardedIP: "true",
		SettingKeyForwardedClientIPHeaders:  `["X-Old-IP"]`,
	}}
	cfg := &config.Config{}
	cfg.SetForwardedClientIPSettings(true, []string{"X-Old-IP"})
	s := NewSettingService(repo, cfg)
	require.NoError(t, s.UpdateSettingsOmitting(ctx, &SystemSettings{ForwardedClientIPHeaders: []string{"X-New-IP"}}, OmittedSettingKeys{
		SettingKeyAPIKeyACLTrustForwardedIP: {},
	}))
	require.True(t, cfg.ForwardedClientIPSettings().TrustForwardedIP)
	require.Equal(t, []string{"X-New-Ip"}, cfg.ForwardedClientIPSettings().Headers)
	require.NoError(t, s.UpdateSettingsOmitting(ctx, &SystemSettings{}, OmittedSettingKeys{
		SettingKeyForwardedClientIPHeaders: {},
	}))
	require.False(t, cfg.ForwardedClientIPSettings().TrustForwardedIP)
	require.Equal(t, []string{"X-New-Ip"}, cfg.ForwardedClientIPSettings().Headers)
}
