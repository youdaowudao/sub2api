//go:build unit && !red_old && (linux || darwin || freebsd || netbsd || openbsd)

package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

// Backup and image rows have distinct database revisions in production.
type workerStorageSettingsRepo struct {
	*stubSettingRepo
	backupRevision time.Time
}

func (r *workerStorageSettingsRepo) Get(ctx context.Context, key string) (*Setting, error) {
	if key != settingKeyBackupS3Config {
		return r.stubSettingRepo.Get(ctx, key)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reads++
	if r.readErr != nil {
		return nil, r.readErr
	}
	value, ok := r.values[key]
	if !ok {
		return nil, ErrSettingNotFound
	}
	return &Setting{Key: key, Value: value, UpdatedAt: r.backupRevision}, nil
}
func (r *workerStorageSettingsRepo) Set(ctx context.Context, key, value string) error {
	if key != settingKeyBackupS3Config {
		return r.stubSettingRepo.Set(ctx, key, value)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.values[key] = value
	revision := time.Now().UTC().Truncate(time.Microsecond)
	if !revision.After(r.backupRevision) {
		revision = r.backupRevision.Add(time.Microsecond)
	}
	r.backupRevision = revision
	return nil
}

type workerStorageClient struct{ storageServiceFixture }

func (*workerStorageClient) Save(context.Context, string, string, []byte) (string, error) {
	return "https://storage.example.test/image.png", nil
}
func newWorkerStorageSettings(t *testing.T, repo *workerStorageSettingsRepo, fallback config.ImageStorageConfig) (*ImageStorageSettingService, *[]*workerStorageClient) {
	t.Helper()
	cipher := reversibleEncryptor{}
	backup := NewBackupService(repo, &config.Config{Totp: config.TotpConfig{EncryptionKeyConfigured: true}}, cipher, nil, nil)
	var clients []*workerStorageClient
	factory := func(_ context.Context, _ *config.ImageStorageConfig) (ImageStorage, error) {
		c := &workerStorageClient{storageServiceFixture: storageServiceFixture{put: func(_ *os.File, _ int64, _ string) (string, error) { return "fixture-version", nil }}}
		clients = append(clients, c)
		return c, nil
	}
	settings := NewImageStorageSettingService(repo, cipher, backup, factory, fallback)
	t.Cleanup(settings.StopLocalStorage)
	return settings, &clients
}

type optionalStorageReadFixture struct {
	*stubSettingRepo
	slow  bool
	calls int
}

func (r *optionalStorageReadFixture) GetValue(ctx context.Context, key string) (string, error) {
	r.calls++
	if r.slow {
		<-ctx.Done()
		return "", ctx.Err()
	}
	return r.stubSettingRepo.GetValue(ctx, key)
}

type optionalStorageSettlementFixture struct {
	VideoRelayRepository
	deadline time.Time
	binding  *VideoRelayStorageBinding
}

func (r *optionalStorageSettlementFixture) Settle(ctx context.Context, task *VideoRelayTask, change VideoRelaySettlement) (*VideoRelayTask, *UsageBillingApplyResult, error) {
	r.deadline, _ = ctx.Deadline()
	r.binding = change.StorageBinding
	// Simulate a financial transaction consuming the remaining original
	// billing allowance. An expired context cannot commit the charge.
	time.Sleep(9 * time.Second)
	if err := ctx.Err(); err != nil {
		return task, nil, err
	}
	updated := *task
	updated.BillingState, updated.Status = VideoRelayCharged, VideoRelayStatusCompleted
	return &updated, &UsageBillingApplyResult{Applied: true}, nil
}

func TestSupervisedOptionalStoragePreservesSettlementBudget(t *testing.T) {
	t.Setenv("SUB2API_WORKER", "1")
	for _, scenario := range []string{"slow_read", "busy_load", "busy_state", "insufficient_budget", "fast"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				settingsRepo := &optionalStorageReadFixture{stubSettingRepo: newStubSettingRepo(), slow: scenario == "slow_read"}
				settings := NewImageStorageSettingService(settingsRepo, reversibleEncryptor{}, nil, func(context.Context, *config.ImageStorageConfig) (ImageStorage, error) {
					return &workerStorageClient{}, nil
				}, videoYAMLFixture())
				if scenario == "busy_load" {
					settings.videoLoadMu.Lock()
					defer settings.videoLoadMu.Unlock()
				} else if scenario == "busy_state" {
					settings.videoMu.Lock()
					defer settings.videoMu.Unlock()
				}
				parent := context.WithValue(context.Background(), videoRelayTrackingContextKey{}, true)
				work, cancel := context.WithTimeout(parent, videoRelayBusinessTTL)
				defer cancel()
				deadline, _ := work.Deadline()
				time.Sleep(videoRelayUpstreamTTL - time.Second)
				if scenario == "insufficient_budget" {
					time.Sleep(1500 * time.Millisecond)
				}
				repo := &optionalStorageSettlementFixture{}
				s := ProvideVideoRelayService(repo, nil, nil, settings)
				task := &VideoRelayTask{BillingState: VideoRelayHeld}
				done, result, err := s.settleVideoRelay(work, parent, task, VideoRelaySettlement{Completed: true})
				require.NoError(t, err)
				require.Equal(t, deadline, repo.deadline)
				require.True(t, result.Applied)
				require.Equal(t, VideoRelayCharged, done.BillingState)
				require.Equal(t, VideoRelayStatusCompleted, done.Status)
				if scenario == "fast" {
					require.NotNil(t, repo.binding)
					require.Equal(t, settings.VideoStorageSnapshot().Target, repo.binding.Target)
					require.Equal(t, 1, settingsRepo.calls)
				} else {
					require.Nil(t, repo.binding)
					if scenario == "slow_read" {
						require.Equal(t, 1, settingsRepo.calls)
					} else {
						require.Zero(t, settingsRepo.calls)
					}
				}
			})
		})
	}
}

func TestSupervisedStorageBindingReadsPeerBackupConfig(t *testing.T) {
	t.Setenv("SUB2API_WORKER", "1")
	ctx := context.Background()
	repo := &workerStorageSettingsRepo{stubSettingRepo: newStubSettingRepo()}
	blue, _ := newWorkerStorageSettings(t, repo, config.ImageStorageConfig{})
	green, _ := newWorkerStorageSettings(t, repo, config.ImageStorageConfig{})
	_, err := green.backup.UpdateS3Config(ctx, BackupS3Config{Bucket: "fixture-a", Endpoint: "https://storage.example.test", AccessKeyID: "synthetic-a", SecretAccessKey: "synthetic-one"})
	require.NoError(t, err)
	_, err = green.Update(ctx, ImageStorageSettings{Enabled: true, VideoStorageEnabled: true, ReuseBackupS3: true})
	require.NoError(t, err)
	green.StopLocalStorage()
	bound, err := blue.ResolveSubmission(ctx)
	require.NoError(t, err)
	defer bound.Release()
	oldClient := bound.uploader.storage
	reads := repo.reads
	warm, err := blue.ResolveSubmission(ctx)
	require.NoError(t, err)
	warm.Release()
	require.Same(t, oldClient, warm.uploader.storage)
	require.Equal(t, reads+2, repo.reads, "one image row and one inherited backup row, without a second backup read")
	video := ProvideVideoRelayService(nil, nil, nil, blue)
	first := video.storageBinding(ctx)
	require.NotNil(t, first)
	firstVideoClient := blue.VideoStorageSnapshot().Store.(*workerStorageClient)
	_, err = green.backup.UpdateS3Config(ctx, BackupS3Config{Bucket: "fixture-b", Endpoint: "https://storage.example.test", AccessKeyID: "synthetic-b", SecretAccessKey: "synthetic-two"})
	require.NoError(t, err)
	next, err := blue.ResolveSubmission(ctx)
	require.NoError(t, err)
	defer next.Release()
	require.NotSame(t, oldClient, next.uploader.storage)
	require.Same(t, oldClient, bound.uploader.storage, "accepted image binding stays on its captured client")
	target := video.storageBinding(ctx)
	require.NotNil(t, target)
	require.NotEqual(t, first.Target, target.Target)
	// A task already bound to the previous target cannot be deleted using
	// the new target or a stale client in the old worker.
	now := time.Now()
	oldTask := storageTaskFixture(now)
	oldTask.StorageState, oldTask.StorageTarget = VideoStorageStored, first.Target
	expired := now.Add(-VideoRelayRetention - time.Hour)
	oldTask.SettledAt = &expired
	cleanup := &storageRepoFixture{}
	video.ProcessStorageClaim(ctx, cleanup, oldTask, now)
	require.Len(t, cleanup.updates, 1)
	require.Equal(t, "target_changed", cleanup.updates[0].Reason)
	require.True(t, cleanup.updates[0].RetryCleanup)
	require.Zero(t, oldClient.(*workerStorageClient).deletes)
	require.Zero(t, firstVideoClient.deletes)
	_, err = green.Update(ctx, ImageStorageSettings{Enabled: true, VideoStorageEnabled: false, ReuseBackupS3: true})
	require.NoError(t, err)
	require.Nil(t, video.storageBinding(ctx))
	disabled, err := blue.LoadVideoStorage(ctx)
	require.NoError(t, err)
	require.False(t, disabled.Enabled)
	require.NotNil(t, disabled.Store)
	require.Equal(t, target.Target, disabled.Target, "prior stored objects retain their read/cleanup target")
}

type workerStoragePutInterleave struct {
	storageRepoFixture
	change func()
}

func (r *workerStoragePutInterleave) PrepareVideoStoragePut(ctx context.Context, task *VideoRelayTask, size int64) (bool, error) {
	ok, err := r.storageRepoFixture.PrepareVideoStoragePut(ctx, task, size)
	if ok && err == nil {
		r.change()
	}
	return ok, err
}

func TestSupervisedStoragePutChecksPeerPolicyAfterIntent(t *testing.T) {
	t.Setenv("SUB2API_WORKER", "1")
	for _, scenario := range []string{"disabled", "target_changed", "backup_rotated"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			repo := &workerStorageSettingsRepo{stubSettingRepo: newStubSettingRepo()}
			fallback := videoYAMLFixture()
			if scenario == "backup_rotated" {
				fallback = config.ImageStorageConfig{}
			}
			blue, clients := newWorkerStorageSettings(t, repo, fallback)
			green, _ := newWorkerStorageSettings(t, repo, fallback)
			if scenario == "backup_rotated" {
				_, err := green.backup.UpdateS3Config(ctx, BackupS3Config{Bucket: "fixture-bucket", Endpoint: "https://storage.example.test", AccessKeyID: "synthetic-ak", SecretAccessKey: "synthetic-old"})
				require.NoError(t, err)
				_, err = green.Update(ctx, ImageStorageSettings{VideoStorageEnabled: true, ReuseBackupS3: true})
				require.NoError(t, err)
			}
			snapshot, err := blue.LoadVideoStorage(ctx)
			require.NoError(t, err)
			require.True(t, snapshot.Enabled)
			oldClient := snapshot.Store.(*workerStorageClient)
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "video/mp4")
				w.Header().Set("Content-Length", strconv.Itoa(len(videoStorageFixtureMP4)))
				_, _ = w.Write(videoStorageFixtureMP4)
			}))
			defer provider.Close()
			cfg := &config.Config{}
			cfg.Security.URLAllowlist.AllowPrivateHosts = true
			cfg.Security.URLAllowlist.AllowInsecureHTTP = true
			cfg.Gateway.ConcurrencySlotTTLMinutes = 1
			account := &Account{ID: 10, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1, Credentials: map[string]any{"base_url": provider.URL, "api_key": "synthetic-fixture"}}
			s := ProvideVideoRelayService(nil, nil, nil, blue)
			s.gateway = &OpenAIGatewayService{cfg: cfg, accountRepo: storageFixtureAccountRepo{account: account}, httpUpstream: storageFixtureTransport{client: provider.Client()}, concurrencyService: NewConcurrencyService(videoRelayUnitSlots{release: func() {}})}
			route, err := s.gateway.videoRelayRoute(account)
			require.NoError(t, err)
			now := time.Now()
			task := storageTaskFixture(now)
			task.StorageSize = nil
			task.StorageTarget = snapshot.Target
			task.SiteFingerprint, task.CredentialFingerprint, task.RouteFingerprint = route.site, route.credential, route.fingerprint
			store := &workerStoragePutInterleave{storageRepoFixture: storageRepoFixture{prepare: true}, change: func() {
				if scenario == "backup_rotated" {
					_, err := green.backup.UpdateS3Config(ctx, BackupS3Config{Bucket: "fixture-bucket", Endpoint: "https://storage.example.test", AccessKeyID: "synthetic-ak", SecretAccessKey: "synthetic-new"})
					require.NoError(t, err)
					return
				}
				form, err := green.Get(ctx)
				require.NoError(t, err)
				if scenario == "disabled" {
					form.VideoStorageEnabled = false
				} else {
					form.Bucket = "other-fixture-bucket"
					form.SecretAccessKey = "synthetic-new"
				}
				_, err = green.Update(ctx, *form)
				require.NoError(t, err)
			}}
			s.ProcessStorageClaim(ctx, store, task, now, snapshot)
			require.Equal(t, 1, store.prepares)
			require.Zero(t, oldClient.puts)
			require.NotNil(t, task.StorageSize)
			require.Len(t, store.updates, 1)
			if scenario == "backup_rotated" {
				require.Equal(t, VideoStorageStored, store.updates[0].State)
				require.Equal(t, 1, (*clients)[len(*clients)-1].puts)
			} else {
				require.Equal(t, VideoStoragePending, store.updates[0].State)
				require.Equal(t, scenario, store.updates[0].Reason)
			}
		})
	}
}
