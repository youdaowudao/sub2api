//go:build unit && !red_old

package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var videoStorageFixtureMP4 = []byte{0, 0, 0, 24, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}

type storageServiceFixture struct {
	head                        func() (VideoStorageObject, error)
	open                        func(string) (VideoStorageObject, error)
	put                         func(*os.File, int64, string) (string, error)
	del                         func(string) error
	heads, opens, puts, deletes int
}

func (f *storageServiceFixture) PutFile(_ context.Context, _, marker string, file *os.File, size int64) (string, error) {
	f.puts++
	return f.put(file, size, marker)
}
func (f *storageServiceFixture) Head(_ context.Context, _ string) (VideoStorageObject, error) {
	f.heads++
	return f.head()
}
func (f *storageServiceFixture) Open(_ context.Context, _, _, span string) (VideoStorageObject, error) {
	f.opens++
	return f.open(span)
}
func (f *storageServiceFixture) Delete(_ context.Context, _, version string) error {
	f.deletes++
	return f.del(version)
}

type storageRepoFixture struct {
	prepare  bool
	prepares int
	size     int64
	updates  []VideoRelayStorageFinish
}

func (r *storageRepoFixture) ClaimVideoStorage(context.Context, string, bool) (*VideoRelayTask, error) {
	return nil, nil
}
func (r *storageRepoFixture) PrepareVideoStoragePut(_ context.Context, _ *VideoRelayTask, size int64) (bool, error) {
	r.prepares++
	r.size = size
	return r.prepare, nil
}
func (r *storageRepoFixture) FinishVideoStorage(_ context.Context, _ *VideoRelayTask, f VideoRelayStorageFinish) (bool, error) {
	r.updates = append(r.updates, f)
	return true, nil
}
func storageTaskFixture(now time.Time) *VideoRelayTask {
	settled := now.Add(-time.Hour)
	lease := now.Add(30 * time.Minute)
	size := int64(len(videoStorageFixtureMP4))
	return &VideoRelayTask{TaskID: "video_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", UserID: 7, APIKeyID: 8, GroupID: 9, AccountID: 10,
		Status: VideoRelayStatusCompleted, BillingState: VideoRelayCharged, UpstreamTaskID: "fixture-movie",
		SettledAt: &settled, StorageReadAt: now, StorageState: VideoStoragePending, StorageDueAt: &lease,
		StorageKey: "prefix/videos/fixture.mp4", StorageTarget: "fixture-target", StorageSize: &size,
		StorageAttempts: 1, StorageMayTransfer: true}
}
func storageServiceForFixture(f *storageServiceFixture, enabled bool) *VideoRelayService {
	setting := &ImageStorageSettingService{}
	setting.videoSnapshot.Store(&VideoStorageSnapshot{Target: "fixture-target", Prefix: "prefix/", Enabled: enabled, Store: f})
	return ProvideVideoRelayService(nil, nil, nil, setting)
}
func storageFixtureObject(t *VideoRelayTask) VideoStorageObject {
	return VideoStorageObject{Status: http.StatusOK, Length: *t.StorageSize, ContentType: "video/mp4", Marker: videoStorageMarker(t), SizeMetadata: strconv.FormatInt(*t.StorageSize, 10)}
}
func TestVideoRelayStorageBindingAndRetryContract(t *testing.T) {
	f := &storageServiceFixture{}
	s := storageServiceForFixture(f, false)
	require.Nil(t, s.storageBinding())
	s.storage.videoSnapshot.Store(&VideoStorageSnapshot{Target: "fixture-target", Prefix: "prefix/", Enabled: true, Store: f})
	a, b := s.storageBinding(), s.storageBinding()
	require.NotNil(t, a)
	require.NotNil(t, b)
	require.NotEqual(t, a.Key, b.Key)
	require.Regexp(t, `^prefix/videos/[0-9a-f]{32}\.mp4$`, a.Key)
	require.Equal(t, "fixture-target", a.Target)
	now := time.Now()
	task := storageTaskFixture(now)
	task.StorageAttempts = 5
	last := storagePendingResult(task, now, "upload_failed", true)
	require.Equal(t, VideoStoragePending, last.State)
	require.Equal(t, *task.StorageDueAt, *last.DueAt)
	final := storagePendingResult(task, now, "head_failed", false)
	require.Equal(t, VideoStorageFailed, final.State)
	require.NotNil(t, final.DueAt)
	task.StorageSize = nil
	require.Nil(t, storagePendingResult(task, now, "route_unavailable", false).DueAt)
}
func TestVideoRelayStorageReconcileAndCleanup(t *testing.T) {
	for _, scenario := range []string{"head-ok", "head-owner", "head-size", "head-length", "expired", "cleanup-ok", "cleanup-retry", "cleanup-version", "no-intent", "target-change"} {
		t.Run(scenario, func(t *testing.T) {
			now := time.Now()
			task := storageTaskFixture(now)
			repo := &storageRepoFixture{}
			object := storageFixtureObject(task)
			object.Version = "fixture-version"
			f := &storageServiceFixture{head: func() (VideoStorageObject, error) { return object, nil }, del: func(string) error { return nil }}
			s := storageServiceForFixture(f, false) // reads, reconciliation and cleanup survive disable
			switch scenario {
			case "head-owner":
				object.Marker = "different"
			case "head-size":
				object.SizeMetadata = "100"
			case "head-length":
				object.Length++
			case "expired":
				expired := now.Add(-169 * time.Hour)
				task.SettledAt = &expired
			case "cleanup-ok", "cleanup-retry", "cleanup-version", "no-intent":
				task.StorageState = VideoStorageFailed
				task.StorageVersion = "fixture-version"
				f.del = func(version string) error {
					require.Equal(t, "fixture-version", version)
					if scenario == "cleanup-retry" {
						return errors.New("fixture unavailable")
					}
					if scenario == "cleanup-version" {
						return ErrVideoStorageVersionUnknown
					}
					return nil
				}
				if scenario == "no-intent" {
					task.StorageSize = nil
				}
			case "target-change":
				task.StorageTarget = "other"
			}
			s.ProcessStorageClaim(context.Background(), repo, task, now)
			require.Len(t, repo.updates, 1)
			result := repo.updates[0]
			require.Zero(t, repo.prepares)
			require.Zero(t, f.puts)
			switch scenario {
			case "head-ok":
				require.Equal(t, VideoStorageStored, result.State)
				require.Equal(t, "fixture-version", result.Version)
				require.Equal(t, task.SettledAt.Add(VideoRelayRetention), *result.DueAt)
			case "head-owner":
				require.Equal(t, VideoStorageFailed, result.State)
				require.Equal(t, "object_conflict", result.Reason)
				require.Nil(t, result.DueAt)
			case "head-size", "head-length":
				require.Equal(t, VideoStoragePending, result.State)
				require.Equal(t, "head_failed", result.Reason)
			case "expired":
				require.Zero(t, f.heads)
				require.Equal(t, VideoStorageFailed, result.State)
				require.NotNil(t, result.DueAt)
			case "cleanup-ok":
				require.Equal(t, 1, f.deletes)
				require.Equal(t, VideoStorageFailed, result.State)
				require.Nil(t, result.DueAt)
			case "cleanup-retry":
				require.Equal(t, 1, f.deletes)
				require.True(t, result.RetryCleanup)
				require.Equal(t, "cleanup_failed", result.Reason)
			case "cleanup-version":
				require.Equal(t, 1, f.deletes)
				require.Nil(t, result.DueAt)
				require.Equal(t, "version_unknown", result.Reason)
			case "no-intent":
				require.Zero(t, f.deletes)
				require.Nil(t, result.DueAt)
			case "target-change":
				require.Zero(t, f.heads)
				require.Zero(t, f.deletes)
				require.Equal(t, "target_changed", result.Reason)
			}
		})
	}
}

func TestVideoRelayStoredReadRangeMetadataAndLimiter(t *testing.T) {
	now := time.Now()
	task := storageTaskFixture(now)
	task.StorageState = VideoStorageStored
	object := storageFixtureObject(task)
	f := &storageServiceFixture{}
	f.open = func(span string) (VideoStorageObject, error) {
		o := object
		data := videoStorageFixtureMP4
		if span != "" {
			require.Equal(t, "bytes=0-11", span)
			o.Status = http.StatusPartialContent
			o.ContentRange = fmt.Sprintf("bytes 0-11/%d", len(data))
			o.Length = 12
			data = data[:12]
		}
		o.Body = io.NopCloser(bytes.NewReader(data))
		return o, nil
	}
	s := storageServiceForFixture(f, false)
	deadline := task.downloadDeadline(now)
	span, err := parseVideoRelayRange("bytes=0-11")
	require.NoError(t, err)
	part, failure := s.downloadStored(context.Background(), task, span, deadline)
	require.Nil(t, failure)
	require.NotNil(t, part)
	require.Equal(t, http.StatusPartialContent, part.Status)
	data, err := io.ReadAll(part.Reader)
	require.NoError(t, err)
	require.Equal(t, videoStorageFixtureMP4[:12], data)
	part.Close()
	bad, err := parseVideoRelayRange("bytes=1000-")
	require.NoError(t, err)
	_, failure = s.downloadStored(context.Background(), task, bad, deadline)
	require.Equal(t, http.StatusRequestedRangeNotSatisfiable, failure.Status)
	require.Equal(t, 1, f.opens)
	object.Marker = "different"
	got, failure := s.downloadStored(context.Background(), task, span, deadline)
	require.Nil(t, got)
	require.Nil(t, failure) // eligible original-route fallback
	object = storageFixtureObject(task)
	object.SizeMetadata = "different"
	got, failure = s.downloadStored(context.Background(), task, span, deadline)
	require.Nil(t, got)
	require.Nil(t, failure)
	object = storageFixtureObject(task)
	require.Zero(t, s.storageDownloads.total)
	var active []*VideoRelayDownload
	for range 4 {
		got, failure = s.downloadStored(context.Background(), task, nil, deadline)
		require.Nil(t, failure)
		require.NotNil(t, got)
		active = append(active, got)
		task.APIKeyID++ // same user across keys
	}
	before := f.opens
	_, failure = s.downloadStored(context.Background(), task, nil, deadline)
	require.Equal(t, http.StatusTooManyRequests, failure.Status)
	require.Equal(t, before, f.opens)
	for _, d := range active {
		d.Close()
		d.Close()
	}
	require.Zero(t, s.storageDownloads.total)
	active = nil
	for i := int64(1); i <= 64; i++ {
		task.UserID = i
		download, failure := s.downloadStored(context.Background(), task, nil, deadline)
		require.Nil(t, failure)
		require.NotNil(t, download)
		active = append(active, download)
	}
	before = f.opens
	task.UserID = 65
	_, failure = s.downloadStored(context.Background(), task, nil, deadline)
	require.Equal(t, http.StatusTooManyRequests, failure.Status)
	require.Equal(t, before, f.opens)
	for _, download := range active {
		download.Close()
	}
	require.Empty(t, s.storageDownloads.users)
	_, failure = s.downloadStored(context.Background(), task, nil, time.Now().Add(-time.Second))
	require.Equal(t, http.StatusGone, failure.Status)
	f.open = func(string) (VideoStorageObject, error) {
		time.Sleep(25 * time.Millisecond)
		return VideoStorageObject{}, errors.New("fixture interrupted")
	}
	_, failure = s.downloadStored(context.Background(), task, nil, time.Now().Add(5*time.Millisecond))
	require.NotNil(t, failure)
	require.Equal(t, http.StatusGone, failure.Status)
	require.Zero(t, s.storageDownloads.total)
}

type storageFixtureAccountRepo struct {
	AccountRepository
	account *Account
}

func (r storageFixtureAccountRepo) GetVideoRelayAccount(context.Context, int64) (*Account, error) {
	return r.account, nil
}
func (r storageFixtureAccountRepo) GetByID(context.Context, int64) (*Account, error) {
	return r.account, nil
}

type storageFixtureTransport struct {
	HTTPUpstream
	client *http.Client
	check  func(*http.Request)
}

func (r storageFixtureTransport) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	if r.check != nil {
		r.check(req)
	}
	return r.client.Do(req)
}

func TestVideoRelayStorageCopiesCompleteMediaBeforePutAndHonorsCAS(t *testing.T) {
	var calls atomic.Int32
	var released bool
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "video/mp4", r.Header.Get("Accept"))
		assert.Empty(t, r.Header.Get("Range"))
		assert.Equal(t, "identity", r.Header.Get("Accept-Encoding"))
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Length", strconv.Itoa(len(videoStorageFixtureMP4)))
		_, _ = w.Write(videoStorageFixtureMP4)
	}))
	defer provider.Close()
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.AllowPrivateHosts = true
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	cfg.Gateway.ConcurrencySlotTTLMinutes = 1
	account := &Account{ID: 10, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1,
		Credentials: map[string]any{"base_url": provider.URL, "api_key": "isolated-fixture"}}
	s := storageServiceForFixture(&storageServiceFixture{}, true)
	s.gateway = &OpenAIGatewayService{cfg: cfg, accountRepo: storageFixtureAccountRepo{account: account}, httpUpstream: storageFixtureTransport{client: provider.Client(), check: func(req *http.Request) {
		deadline, ok := req.Context().Deadline()
		require.True(t, ok)
		require.Positive(t, time.Until(deadline))
		require.LessOrEqual(t, time.Until(deadline), 50*time.Second)
	}},
		concurrencyService: NewConcurrencyService(videoRelayUnitSlots{release: func() { released = true }})}
	route, err := s.gateway.videoRelayRoute(account)
	require.NoError(t, err)
	claim := func() (*VideoRelayTask, time.Time) {
		now := time.Now()
		task := storageTaskFixture(now)
		task.StorageSize = nil
		task.SiteFingerprint, task.CredentialFingerprint, task.RouteFingerprint = route.site, route.credential, route.fingerprint
		return task, now
	}
	f := &storageServiceFixture{put: func(file *os.File, size int64, marker string) (string, error) {
		require.True(t, released, "slot must be released before S3")
		require.NotEmpty(t, marker)
		b, err := io.ReadAll(file)
		require.NoError(t, err)
		require.Equal(t, videoStorageFixtureMP4, b)
		require.Equal(t, int64(len(b)), size)
		return "fixture-version", nil
	}}
	s.storage.videoSnapshot.Store(&VideoStorageSnapshot{Target: "fixture-target", Enabled: true, Store: f})
	task, now := claim()
	repo := &storageRepoFixture{prepare: true}
	s.ProcessStorageClaim(context.Background(), repo, task, now)
	require.Equal(t, int32(1), calls.Load())
	require.Equal(t, 1, repo.prepares)
	require.Equal(t, 1, f.puts)
	require.Len(t, repo.updates, 1)
	require.Equal(t, VideoStorageStored, repo.updates[0].State)
	task, now = claim()
	repo = &storageRepoFixture{}
	s.ProcessStorageClaim(context.Background(), repo, task, now)
	require.Equal(t, int32(2), calls.Load())
	require.Equal(t, 1, repo.prepares)
	require.Equal(t, 1, f.puts)
	require.Empty(t, repo.updates)
}

func TestVideoStorageTempLengthAndCleanup(t *testing.T) {
	file, closeFile, err := openVideoStorageTemp()
	require.NoError(t, err)
	name := file.Name()
	size, reason := copyVideoStorageFile(context.Background(), file, bytes.NewReader(videoStorageFixtureMP4), -1)
	require.Equal(t, int64(len(videoStorageFixtureMP4)), size)
	require.Empty(t, reason)
	closeFile()
	_, err = os.Stat(name)
	require.ErrorIs(t, err, os.ErrNotExist)
	_, reason = copyVideoStorageFile(context.Background(), io.Discard, bytes.NewReader(videoStorageFixtureMP4), int64(len(videoStorageFixtureMP4))+1)
	require.Equal(t, "media_invalid", reason)
	_, reason = copyVideoStorageFile(context.Background(), io.Discard, strings.NewReader("tiny"), -1)
	require.Equal(t, "media_invalid", reason)
}

type storageDelaySlots struct {
	ConcurrencyCache
	delay   time.Duration
	release func()
}

func (s storageDelaySlots) AcquireAccountSlot(context.Context, int64, int, string) (bool, error) {
	time.Sleep(s.delay)
	return true, nil
}
func (s storageDelaySlots) ReleaseAccountSlot(context.Context, int64, string) error {
	s.release()
	return nil
}

func TestVideoRelayStorageOriginalSlotCrossesCutoff(t *testing.T) {
	var calls atomic.Int32
	var released bool
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { calls.Add(1); w.WriteHeader(http.StatusOK) }))
	defer provider.Close()
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.AllowPrivateHosts = true
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	account := &Account{ID: 10, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1, Credentials: map[string]any{"base_url": provider.URL, "api_key": "isolated-fixture"}}
	s := NewVideoRelayService(nil, &OpenAIGatewayService{cfg: cfg, accountRepo: storageFixtureAccountRepo{account: account}, httpUpstream: storageFixtureTransport{client: provider.Client()},
		concurrencyService: NewConcurrencyService(storageDelaySlots{delay: 350 * time.Millisecond, release: func() { released = true }})}, nil)
	route, err := s.gateway.videoRelayRoute(account)
	require.NoError(t, err)
	task := storageTaskFixture(time.Now())
	task.SiteFingerprint, task.CredentialFingerprint, task.RouteFingerprint = route.site, route.credential, route.fingerprint
	_, failure := s.downloadOwned(context.Background(), nil, task, nil, true, time.Now().Add(250*time.Millisecond))
	require.NotNil(t, failure)
	require.Equal(t, http.StatusGone, failure.Status)
	require.True(t, released)
	require.Zero(t, calls.Load())
}

func TestVideoRelayStorageHEADCrossesCutoffKeepsEvidence(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		now := time.Now()
		task := storageTaskFixture(now)
		settled := now.Add(-VideoRelayRetention + 250*time.Millisecond)
		task.SettledAt = &settled
		response := storageFixtureObject(task)
		response.Version = "known-fixture-version"
		if conflict {
			response.Marker = "unrelated"
		}
		f := &storageServiceFixture{head: func() (VideoStorageObject, error) { time.Sleep(350 * time.Millisecond); return response, nil }}
		s := storageServiceForFixture(f, false)
		repo := &storageRepoFixture{}
		s.ProcessStorageClaim(context.Background(), repo, task, now)
		require.Len(t, repo.updates, 1)
		finished := repo.updates[0]
		require.Equal(t, VideoStorageFailed, finished.State)
		require.Equal(t, response.Version, finished.Version)
		if conflict {
			require.Equal(t, "object_conflict", finished.Reason)
			require.Nil(t, finished.DueAt)
		} else {
			require.NotNil(t, finished.DueAt)
		}
		require.Zero(t, f.deletes)
	}
}

type videoStorageSizedReader struct{ remaining int64 }

func (r *videoStorageSizedReader) Read(p []byte) (int, error) {
	if r.remaining == 0 {
		return 0, io.EOF
	}
	n := min(int64(len(p)), r.remaining)
	r.remaining -= n
	return int(n), nil
}

type storageCancelReader struct {
	cancel context.CancelFunc
	read   bool
}

func (r *storageCancelReader) Read(p []byte) (int, error) {
	if r.read {
		return 0, io.EOF
	}
	r.read = true
	n := copy(p, videoStorageFixtureMP4)
	r.cancel()
	return n, nil
}

func TestVideoRelayStorageRejectsOverLimitAndCanceledRead(t *testing.T) {
	_, reason := copyVideoStorageFile(context.Background(), io.Discard, &videoStorageSizedReader{remaining: videoStorageMaxSize + 1}, -1)
	require.Equal(t, "too_large", reason)
	ctx, cancel := context.WithCancel(context.Background())
	file, cleanup, err := openVideoStorageTemp()
	require.NoError(t, err)
	name := file.Name()
	_, reason = copyVideoStorageFile(ctx, file, &storageCancelReader{cancel: cancel}, -1)
	require.Equal(t, "route_unavailable", reason)
	cleanup()
	_, err = os.Stat(name)
	require.ErrorIs(t, err, os.ErrNotExist)
}
