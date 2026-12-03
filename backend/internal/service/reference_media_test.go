//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type referenceFixtureRepo struct {
	ReferenceMediaRepository
	mu           sync.Mutex
	cfg          ReferenceMediaConfig
	b            *ReferenceMediaBatch
	usage        ReferenceMediaUsage
	now          time.Time
	writes       int
	configWrites int
}

func (r *referenceFixtureRepo) Reserve(_ context.Context, owner ReferenceMediaOwner, id string, build func(ReferenceMediaConfig, *ReferenceMediaBatch, ReferenceMediaUsage, time.Time) (*ReferenceMediaBatch, error)) (*ReferenceMediaBatch, ReferenceMediaConfig, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, err := build(r.cfg, r.b, r.usage, r.now)
	if err != nil {
		return nil, r.cfg, err
	}
	if r.b == nil {
		r.b = b
		r.writes++
	}
	return cloneReferenceFixture(r.b), r.cfg, nil
}
func cloneReferenceFixture(b *ReferenceMediaBatch) *ReferenceMediaBatch {
	raw, _ := json.Marshal(b)
	var copy ReferenceMediaBatch
	_ = json.Unmarshal(raw, &copy)
	return &copy
}
func (r *referenceFixtureRepo) ReadBatch(_ context.Context, owner ReferenceMediaOwner, id string) (*ReferenceMediaBatch, ReferenceMediaConfig, time.Time, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.b == nil || r.b.ID != id || r.b.KeyID != owner.KeyID || r.b.UserID != owner.UserID {
		return nil, r.cfg, r.now, ErrReferenceMediaNotFound
	}
	return cloneReferenceFixture(r.b), r.cfg, r.now, nil
}
func (r *referenceFixtureRepo) Merge(_ context.Context, owner ReferenceMediaOwner, id string, _ bool, merge func(*ReferenceMediaBatch, ReferenceMediaConfig, time.Time) (bool, error)) (*ReferenceMediaBatch, ReferenceMediaConfig, time.Time, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.b.ID != id || r.b.KeyID != owner.KeyID || r.b.UserID != owner.UserID {
		return nil, r.cfg, r.now, ErrReferenceMediaNotFound
	}
	b := cloneReferenceFixture(r.b)
	changed, err := merge(b, r.cfg, r.now)
	if err != nil {
		return cloneReferenceFixture(r.b), r.cfg, r.now, err
	}
	if changed {
		r.b = b
		r.writes++
	}
	return cloneReferenceFixture(r.b), r.cfg, r.now, nil
}
func (r *referenceFixtureRepo) SaveConfig(_ context.Context, fn func(ReferenceMediaConfig, bool) (ReferenceMediaConfig, error)) (ReferenceMediaConfig, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cfg, err := fn(r.cfg, r.b != nil && r.b.CleanedAt == nil)
	if err == nil {
		r.cfg = cfg
		r.configWrites++
	}
	return cfg, err
}

func (r *referenceFixtureRepo) ReadConfig(context.Context) (ReferenceMediaConfig, error) {
	return r.cfg, nil
}
func (r *referenceFixtureRepo) AdminRead(context.Context) (ReferenceMediaConfig, ReferenceMediaUsage, error) {
	return r.cfg, r.usage, nil
}

type referenceFixtureStore struct {
	mu                 sync.Mutex
	objects            map[string]ReferenceMediaObject
	failed             map[string]bool
	heads              map[string]int
	putCount, getCount int
	bucketHeads        int
	bucketErr          error
}

func (s *referenceFixtureStore) PresignPut(_ context.Context, it ReferenceMediaItem, _ time.Duration) (*ReferenceMediaPut, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.putCount++
	return &ReferenceMediaPut{Method: "PUT", URL: "https://synthetic.r2.cloudflarestorage.com/" + it.ObjectKey, Headers: map[string]string{"If-None-Match": "*", "Content-Type": it.ContentType}}, nil
}
func (s *referenceFixtureStore) PresignGet(_ context.Context, key string, _ time.Duration) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.getCount++
	return "https://synthetic.r2.cloudflarestorage.com/" + key + "?X-Amz-Signature=synthetic", nil
}
func (s *referenceFixtureStore) Head(_ context.Context, key string) (ReferenceMediaObject, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.heads[key]++
	if s.failed[key] {
		return ReferenceMediaObject{}, false, errors.New("fixture unknown")
	}
	o, ok := s.objects[key]
	return o, ok, nil
}
func (s *referenceFixtureStore) Delete(context.Context, []string) (map[string]bool, error) {
	return nil, errors.New("not requested")
}
func (s *referenceFixtureStore) HeadBucket(context.Context) error {
	s.bucketHeads++
	return s.bucketErr
}

type referenceFixtureEncryptor struct{}

func (referenceFixtureEncryptor) Encrypt(v string) (string, error) { return "fixture:" + v, nil }
func (referenceFixtureEncryptor) Decrypt(v string) (string, error) {
	return strings.TrimPrefix(v, "fixture:"), nil
}
func newReferenceFixture(t *testing.T) (*ReferenceMediaService, *referenceFixtureRepo, *referenceFixtureStore, ReferenceMediaOwner, ReferenceMediaCreate) {
	t.Helper()
	cfg := DefaultReferenceMediaConfig()
	cfg.Enabled = true
	cfg.Endpoint = "https://synthetic.r2.cloudflarestorage.com"
	cfg.Bucket = "fixture"
	cfg.AccessKeyID = "synthetic"
	cfg.SecretAccessKey = "fixture:synthetic"
	repo := &referenceFixtureRepo{cfg: cfg, now: time.Now()}
	store := &referenceFixtureStore{objects: map[string]ReferenceMediaObject{}, failed: map[string]bool{}, heads: map[string]int{}}
	svc := NewReferenceMediaService(repo, referenceFixtureEncryptor{}, &BackupService{encryptionKeyConfigured: true}, func(context.Context, ReferenceMediaConfig) (ReferenceMediaStore, error) { return store, nil })
	return svc, repo, store, ReferenceMediaOwner{UserID: 1, KeyID: 2, GroupID: 3}, ReferenceMediaCreate{ClientBatchID: "fixture", Files: []ReferenceMediaFile{{SizeBytes: 220000000, ContentType: "video/mp4"}, {SizeBytes: 60000000, ContentType: "audio/wav"}}}
}
func TestReferenceMediaQuotaBoundaries(t *testing.T) {
	cfg := DefaultReferenceMediaConfig()
	video := ReferenceMediaFile{SizeBytes: 220000000, ContentType: "video/mp4"}
	audio := ReferenceMediaFile{SizeBytes: 60000000, ContentType: "audio/wav"}
	for _, f := range []ReferenceMediaFile{video, audio} {
		require.NoError(t, validateReferenceMediaQuota(cfg, []ReferenceMediaFile{f}, f.SizeBytes, ReferenceMediaUsage{}))
		f.SizeBytes++
		require.Equal(t, 413, ReferenceMediaFailure(validateReferenceMediaQuota(cfg, []ReferenceMediaFile{f}, f.SizeBytes, ReferenceMediaUsage{}), "create").Status)
	}
	files := make([]ReferenceMediaFile, 20)
	for i := range files {
		if i < 10 {
			files[i] = video
		} else {
			files[i] = audio
		}
	}
	_, sum, err := normalizeReferenceMediaCreate(&ReferenceMediaCreate{ClientBatchID: "fixture", Files: files})
	require.NoError(t, err)
	require.Equal(t, int64(2800000000), sum)
	require.NoError(t, validateReferenceMediaQuota(cfg, files, sum, ReferenceMediaUsage{}))
	batch := make([]ReferenceMediaFile, 14)
	for i := range batch {
		batch[i] = video
	}
	batch[13].SizeBytes = 140000000
	require.NoError(t, validateReferenceMediaQuota(cfg, batch, 3000000000, ReferenceMediaUsage{}))
	batch[13].SizeBytes++
	require.Equal(t, 413, ReferenceMediaFailure(validateReferenceMediaQuota(cfg, batch, 3000000001, ReferenceMediaUsage{}), "create").Status)
	for _, usage := range []ReferenceMediaUsage{
		{UserBytes: cfg.MaxUserBytes - video.SizeBytes, SiteBytes: cfg.MaxUserBytes - video.SizeBytes},
		{SiteBytes: cfg.MaxSiteBytes - video.SizeBytes},
		{UserItems: cfg.MaxUserItems - 1, SiteItems: cfg.MaxUserItems - 1},
		{SiteItems: cfg.MaxSiteItems - 1},
	} {
		require.NoError(t, validateReferenceMediaQuota(cfg, []ReferenceMediaFile{video}, video.SizeBytes, usage))
	}
	for _, usage := range []ReferenceMediaUsage{
		{UserBytes: cfg.MaxUserBytes - video.SizeBytes + 1}, {SiteBytes: cfg.MaxSiteBytes - video.SizeBytes + 1},
		{UserItems: cfg.MaxUserItems}, {SiteItems: cfg.MaxSiteItems}, {BlockedUser: true},
	} {
		require.Equal(t, 429, ReferenceMediaFailure(validateReferenceMediaQuota(cfg, []ReferenceMediaFile{video}, video.SizeBytes, usage), "create").Status)
	}
	_, _, err = normalizeReferenceMediaCreate(&ReferenceMediaCreate{ClientBatchID: "fixture", Files: append(files, video)})
	require.Error(t, err)
	for _, n := range []int64{0, -1, ReferenceMediaMaxSafeInteger + 1} {
		_, _, err = normalizeReferenceMediaCreate(&ReferenceMediaCreate{ClientBatchID: "fixture", Files: []ReferenceMediaFile{{SizeBytes: n, ContentType: "video/mp4"}}})
		require.Error(t, err)
	}
}
func TestReferenceMediaCreateConfirmAndRestore(t *testing.T) {
	ctx := context.Background()
	svc, repo, store, owner, in := newReferenceFixture(t)
	created, err := svc.Create(ctx, owner, in)
	require.NoError(t, err)
	require.Len(t, created.Files, 2)
	require.NotNil(t, created.Files[0].Put)
	require.Empty(t, created.Files[0].GetURL)
	replay, err := svc.Create(ctx, owner, in)
	require.NoError(t, err)
	require.Equal(t, created.BatchID, replay.BatchID)
	require.Equal(t, 1, repo.writes)
	different := in
	different.Files = append([]ReferenceMediaFile(nil), in.Files...)
	different.Files[0].SizeBytes--
	_, err = svc.Create(ctx, owner, different)
	require.Equal(t, 409, ReferenceMediaFailure(err, "create").Status)
	a, b := repo.b.Items[0], repo.b.Items[1]
	store.objects[a.ObjectKey] = ReferenceMediaObject{Size: a.SizeBytes, ContentType: a.ContentType}
	store.failed[b.ObjectKey] = true
	part, err := svc.Complete(ctx, owner, created.BatchID, ReferenceMediaComplete{})
	require.Equal(t, 503, ReferenceMediaFailure(err, "complete").Status)
	require.Equal(t, "confirmed", part.Files[0].State)
	require.Equal(t, "unknown", part.Files[1].State)
	require.Nil(t, part.Files[1].Put)
	require.Empty(t, part.Files[0].GetURL)
	require.Equal(t, 0, store.getCount)
	store.failed[b.ObjectKey] = false
	// Preserve the old confirmed item when recovering another.
	owner.GroupID = 99
	pending, err := svc.Complete(ctx, owner, created.BatchID, ReferenceMediaComplete{UploadIDs: []string{b.UploadID}})
	require.NoError(t, err)
	require.NotNil(t, pending.Files[1].Put)
	require.Equal(t, 1, store.heads[a.ObjectKey])
	store.objects[b.ObjectKey] = ReferenceMediaObject{Size: b.SizeBytes, ContentType: b.ContentType}
	ready, err := svc.Complete(ctx, owner, created.BatchID, ReferenceMediaComplete{})
	require.NoError(t, err)
	require.Equal(t, "ready", ready.State)
	require.NotEmpty(t, ready.Files[0].GetURL)
	require.NotEmpty(t, ready.Files[1].GetURL)
	heads := store.heads[b.ObjectKey]
	repo.cfg.Enabled = false
	ready, err = svc.Complete(ctx, owner, created.BatchID, ReferenceMediaComplete{})
	require.NoError(t, err)
	require.NotEmpty(t, ready.Files[1].GetURL)
	require.Equal(t, heads, store.heads[b.ObjectKey])
	owner.KeyID++
	_, err = svc.Complete(ctx, owner, created.BatchID, ReferenceMediaComplete{})
	require.ErrorIs(t, err, ErrReferenceMediaNotFound)
}
func TestReferenceMediaRenewAndTerminal(t *testing.T) {
	ctx := context.Background()
	svc, repo, store, owner, in := newReferenceFixture(t)
	created, err := svc.Create(ctx, owner, in)
	require.NoError(t, err)
	it := repo.b.Items[0]
	repo.b.Items[0].PutExpiresAt = time.Now().Add(-time.Minute)
	oldExpiry := repo.b.Items[0].PutExpiresAt
	noRenew, err := svc.Complete(ctx, owner, created.BatchID, ReferenceMediaComplete{UploadIDs: []string{it.UploadID}})
	require.NoError(t, err)
	require.Nil(t, noRenew.Files[0].Put)
	require.True(t, oldExpiry.Equal(repo.b.Items[0].PutExpiresAt))
	withRenew, err := svc.Complete(ctx, owner, created.BatchID, ReferenceMediaComplete{UploadIDs: []string{it.UploadID}, RenewUploadIDs: []string{it.UploadID}})
	require.NoError(t, err)
	require.NotNil(t, withRenew.Files[0].Put)
	require.Equal(t, it.ObjectKey, repo.b.Items[0].ObjectKey)
	require.True(t, repo.b.Items[0].PutExpiresAt.After(oldExpiry))
	store.objects[it.ObjectKey] = ReferenceMediaObject{Size: it.SizeBytes + 1, ContentType: it.ContentType}
	failed, err := svc.Complete(ctx, owner, created.BatchID, ReferenceMediaComplete{})
	require.Equal(t, 409, ReferenceMediaFailure(err, "complete").Status)
	require.Equal(t, "rejected", failed.State)
	for _, f := range failed.Files {
		require.Nil(t, f.Put)
		require.Empty(t, f.GetURL)
	}
	n := store.heads[it.ObjectKey]
	_, err = svc.Complete(ctx, owner, created.BatchID, ReferenceMediaComplete{})
	require.Equal(t, 409, ReferenceMediaFailure(err, "complete").Status)
	require.Equal(t, n, store.heads[it.ObjectKey])
}
func TestReferenceMediaAdminPreservesActiveTarget(t *testing.T) {
	svc, repo, _, owner, in := newReferenceFixture(t)
	ctx := context.Background()
	_, err := svc.Create(ctx, owner, in)
	require.NoError(t, err)
	update := repo.cfg
	update.SecretAccessKey = ""
	update.Enabled = false
	update.MaxVideoBytes = 1
	saved, err := svc.AdminSave(ctx, update)
	require.NoError(t, err)
	require.False(t, saved.Config.Enabled)
	require.Empty(t, saved.Config.SecretAccessKey)
	require.True(t, saved.SecretConfigured)
	require.Equal(t, int64(220000000), repo.b.Items[0].SizeBytes)
	update = saved.Config
	update.Bucket = "other"
	update.SecretAccessKey = "ignored-synthetic"
	saved, err = svc.AdminSave(ctx, update)
	require.NoError(t, err)
	require.Equal(t, "fixture", repo.cfg.Bucket)
	require.Equal(t, "fixture:synthetic", repo.cfg.SecretAccessKey)
	update = saved.Config
	update.Revision--
	_, err = svc.AdminSave(ctx, update)
	require.Equal(t, 409, ReferenceMediaFailure(err, "settings").Status)
}
func TestReferenceMediaSignedURLRedaction(t *testing.T) {
	raw := "https://synthetic.r2.cloudflarestorage.com/reference-media/file?X-Amz-Credential=synthetic&X-Amz-Signature=synthetic"
	out, _, _ := sanitizeAndTrimJSONPayload([]byte(`{"videos":["`+raw+`","https://ordinary.example.invalid/movie?x=y"]}`), 4096)
	require.NotContains(t, out, "X-Amz-Signature")
	require.Contains(t, out, "ordinary.example.invalid")
	require.NotContains(t, sanitizeUpstreamErrorMessage("read failed "+raw), "synthetic")
	require.Equal(t, "ordinary diagnostic", redactReferenceMediaSignedURLs("ordinary diagnostic"))
}

type referenceCleanupFixtureRepo struct {
	ReferenceMediaRepository
	cfg     ReferenceMediaConfig
	batches []*ReferenceMediaBatch
	results []ReferenceMediaLease
}

func (r *referenceCleanupFixtureRepo) ClaimDue(context.Context) ([]*ReferenceMediaBatch, ReferenceMediaConfig, error) {
	return r.batches, r.cfg, nil
}
func (r *referenceCleanupFixtureRepo) FinishCleanup(_ context.Context, result []ReferenceMediaLease) error {
	r.results = result
	return nil
}

type referenceCleanupFixtureStore struct {
	ReferenceMediaStore
	keys    []string
	deleted map[string]bool
}

func (s *referenceCleanupFixtureStore) Delete(_ context.Context, keys []string) (map[string]bool, error) {
	s.keys = append([]string(nil), keys...)
	return s.deleted, nil
}
func TestReferenceMediaCleanupOnlyReleasesEntireConfirmedBatch(t *testing.T) {
	ctx := context.Background()
	svc, repo, _, owner, in := newReferenceFixture(t)
	_, err := svc.Create(ctx, owner, in)
	require.NoError(t, err)
	one := cloneReferenceFixture(repo.b)
	other := cloneReferenceFixture(repo.b)
	other.ID = "other"
	other.TargetFingerprint = "wrong-target"
	foreign := cloneReferenceFixture(repo.b)
	foreign.ID = "foreign"
	foreign.Items[0].ObjectKey = "other-prefix/fixture"
	repo.cfg.Enabled = false
	cleanup := &referenceCleanupFixtureRepo{cfg: repo.cfg, batches: []*ReferenceMediaBatch{one, other, foreign}}
	store := &referenceCleanupFixtureStore{deleted: map[string]bool{one.Items[0].ObjectKey: true}}
	svc = NewReferenceMediaService(cleanup, referenceFixtureEncryptor{}, &BackupService{encryptionKeyConfigured: true}, func(context.Context, ReferenceMediaConfig) (ReferenceMediaStore, error) { return store, nil })
	svc.cleanupOnce(ctx)
	require.ElementsMatch(t, []string{one.Items[0].ObjectKey, one.Items[1].ObjectKey}, store.keys)
	require.Len(t, cleanup.results, 3)
	for _, r := range cleanup.results {
		require.False(t, r.Success)
	}
	store.deleted[one.Items[1].ObjectKey] = true
	svc.cleanupOnce(ctx)
	require.True(t, cleanup.results[0].Success)
	require.False(t, cleanup.results[1].Success)
	require.False(t, cleanup.results[2].Success)
}

type delayedReferenceHeadStore struct {
	ReferenceMediaStore
	mu      sync.Mutex
	first   bool
	entered chan struct{}
	release chan struct{}
}

func (s *delayedReferenceHeadStore) Head(ctx context.Context, key string) (ReferenceMediaObject, bool, error) {
	s.mu.Lock()
	first := !s.first
	s.first = true
	s.mu.Unlock()
	if first {
		close(s.entered)
		select {
		case <-s.release:
			return ReferenceMediaObject{}, false, nil
		case <-ctx.Done():
			return ReferenceMediaObject{}, false, ctx.Err()
		}
	}
	return s.ReferenceMediaStore.Head(ctx, key)
}
func TestReferenceMediaLateConfirmationCannotUndoVerifiedObject(t *testing.T) {
	ctx := context.Background()
	_, repo, store, owner, in := newReferenceFixture(t)
	in.Files = in.Files[:1]
	delay := &delayedReferenceHeadStore{ReferenceMediaStore: store, entered: make(chan struct{}), release: make(chan struct{})}
	svc := NewReferenceMediaService(repo, referenceFixtureEncryptor{}, &BackupService{encryptionKeyConfigured: true}, func(context.Context, ReferenceMediaConfig) (ReferenceMediaStore, error) { return delay, nil })
	created, err := svc.Create(ctx, owner, in)
	require.NoError(t, err)
	it := repo.b.Items[0]
	type result struct {
		value *ReferenceMediaResult
		err   error
	}
	late := make(chan result, 1)
	go func() {
		r, e := svc.Complete(ctx, owner, created.BatchID, ReferenceMediaComplete{})
		late <- result{r, e}
	}()
	select {
	case <-delay.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("no initial HEAD")
	}
	store.mu.Lock()
	store.objects[it.ObjectKey] = ReferenceMediaObject{Size: it.SizeBytes, ContentType: it.ContentType}
	store.mu.Unlock()
	first, err := svc.Complete(ctx, owner, created.BatchID, ReferenceMediaComplete{})
	require.NoError(t, err)
	require.Equal(t, "ready", first.State)
	persisted := *repo.b.Items[0].ConfirmedAt
	putCount := store.putCount
	close(delay.release)
	out := <-late
	require.NoError(t, out.err)
	require.Equal(t, "ready", out.value.State)
	require.Nil(t, out.value.Files[0].Put)
	require.True(t, persisted.Equal(*repo.b.Items[0].ConfirmedAt))
	require.Equal(t, putCount, store.putCount)
}

type referenceUnknownCommitRepo struct {
	ReferenceMediaRepository
	unknownReserve, unknownMerge bool
}

func (r *referenceUnknownCommitRepo) Reserve(ctx context.Context, owner ReferenceMediaOwner, id string, build func(ReferenceMediaConfig, *ReferenceMediaBatch, ReferenceMediaUsage, time.Time) (*ReferenceMediaBatch, error)) (*ReferenceMediaBatch, ReferenceMediaConfig, error) {
	b, c, e := r.ReferenceMediaRepository.Reserve(ctx, owner, id, build)
	if e == nil && r.unknownReserve {
		return nil, c, errors.New("fixture commit result unknown")
	}
	return b, c, e
}
func (r *referenceUnknownCommitRepo) Merge(ctx context.Context, owner ReferenceMediaOwner, id string, renew bool, merge func(*ReferenceMediaBatch, ReferenceMediaConfig, time.Time) (bool, error)) (*ReferenceMediaBatch, ReferenceMediaConfig, time.Time, error) {
	b, c, n, e := r.ReferenceMediaRepository.Merge(ctx, owner, id, renew, merge)
	if e == nil && r.unknownMerge {
		return nil, c, n, errors.New("fixture commit result unknown")
	}
	return b, c, n, e
}
func TestReferenceMediaUnknownCommitDoesNotIssuePermit(t *testing.T) {
	ctx := context.Background()
	_, repo, store, owner, in := newReferenceFixture(t)
	in.Files = in.Files[:1]
	faults := &referenceUnknownCommitRepo{ReferenceMediaRepository: repo, unknownReserve: true}
	svc := NewReferenceMediaService(faults, referenceFixtureEncryptor{}, &BackupService{encryptionKeyConfigured: true}, func(context.Context, ReferenceMediaConfig) (ReferenceMediaStore, error) { return store, nil })
	out, err := svc.Create(ctx, owner, in)
	require.Error(t, err)
	require.Nil(t, out)
	require.Zero(t, store.putCount)
	require.NotNil(t, repo.b)
	faults.unknownReserve = false
	created, err := svc.Create(ctx, owner, in)
	require.NoError(t, err)
	require.Equal(t, repo.b.ID, created.BatchID)
	require.Equal(t, 1, repo.writes)
	it := repo.b.Items[0]
	store.objects[it.ObjectKey] = ReferenceMediaObject{Size: it.SizeBytes, ContentType: it.ContentType}
	faults.unknownMerge = true
	out, err = svc.Complete(ctx, owner, created.BatchID, ReferenceMediaComplete{})
	require.Error(t, err)
	require.Empty(t, out.Files[0].GetURL)
	require.Nil(t, out.Files[0].Put)
	require.Zero(t, store.getCount)
	require.NotNil(t, repo.b.Items[0].ConfirmedAt)
	faults.unknownMerge = false
	ready, err := svc.Complete(ctx, owner, created.BatchID, ReferenceMediaComplete{})
	require.NoError(t, err)
	require.Equal(t, "ready", ready.State)
	require.Equal(t, 1, store.heads[it.ObjectKey])
}
func TestReferenceMediaMixedMismatchTakesPrecedenceAndDisableRecovery(t *testing.T) {
	ctx := context.Background()
	t.Run("mixed", func(t *testing.T) {
		svc, repo, store, owner, in := newReferenceFixture(t)
		created, e := svc.Create(ctx, owner, in)
		require.NoError(t, e)
		a, b := repo.b.Items[0], repo.b.Items[1]
		store.objects[a.ObjectKey] = ReferenceMediaObject{Size: a.SizeBytes + 1, ContentType: a.ContentType}
		store.failed[b.ObjectKey] = true
		count := store.putCount
		out, e := svc.Complete(ctx, owner, created.BatchID, ReferenceMediaComplete{})
		require.Equal(t, 409, ReferenceMediaFailure(e, "complete").Status)
		require.Equal(t, "rejected", out.State)
		require.Equal(t, count, store.putCount)
		require.Zero(t, store.getCount)
		for _, f := range out.Files {
			require.Nil(t, f.Put)
			require.Empty(t, f.GetURL)
		}
	})
	t.Run("disabled_partial", func(t *testing.T) {
		svc, repo, store, owner, in := newReferenceFixture(t)
		created, e := svc.Create(ctx, owner, in)
		require.NoError(t, e)
		a, b := repo.b.Items[0], repo.b.Items[1]
		repo.cfg.Enabled = false
		repo.b.Items[1].PutExpiresAt = time.Now().Add(-time.Minute)
		old := repo.b.Items[1].PutExpiresAt
		store.objects[a.ObjectKey] = ReferenceMediaObject{Size: a.SizeBytes, ContentType: a.ContentType}
		count := store.putCount
		out, e := svc.Complete(ctx, owner, created.BatchID, ReferenceMediaComplete{RenewUploadIDs: []string{b.UploadID}})
		require.NoError(t, e)
		require.Equal(t, "confirmed", out.Files[0].State)
		require.Nil(t, out.Files[1].Put)
		require.True(t, old.Equal(repo.b.Items[1].PutExpiresAt))
		require.Equal(t, count, store.putCount)
		store.objects[b.ObjectKey] = ReferenceMediaObject{Size: b.SizeBytes, ContentType: b.ContentType}
		out, e = svc.Complete(ctx, owner, created.BatchID, ReferenceMediaComplete{})
		require.NoError(t, e)
		require.Equal(t, "ready", out.State)
		require.NotEmpty(t, out.Files[0].GetURL)
	})
}
func TestReferenceMediaAdminSharedConnectionOnly(t *testing.T) {
	ctx := context.Background()
	svc, repo, store, _, _ := newReferenceFixture(t)
	in := repo.cfg
	in.SecretAccessKey = "synthetic-replacement"
	in.Bucket = "ignored"
	saved, e := svc.AdminSave(ctx, in)
	require.NoError(t, e)
	require.Equal(t, "fixture:synthetic", repo.cfg.SecretAccessKey)
	require.Equal(t, "fixture", repo.cfg.Bucket)
	require.Empty(t, saved.Config.Bucket)
	require.Empty(t, saved.Config.SecretAccessKey)
	require.True(t, saved.SecretConfigured)
	view, e := svc.AdminGet(ctx)
	require.NoError(t, e)
	require.True(t, view.SecretConfigured)
	require.Empty(t, view.Config.SecretAccessKey)
	writes := repo.configWrites
	svc.factory = func(_ context.Context, cfg ReferenceMediaConfig) (ReferenceMediaStore, error) {
		require.Equal(t, "fixture", cfg.Bucket)
		require.Equal(t, "synthetic", cfg.SecretAccessKey)
		return store, nil
	}
	view.Config.Bucket = "ignored"
	view.Config.SecretAccessKey = "ignored"
	require.NoError(t, svc.AdminTest(ctx, view.Config))
	require.Equal(t, 1, store.bucketHeads)
	require.Equal(t, writes, repo.configWrites)
	store.bucketErr = errors.New("synthetic connection unavailable")
	require.Error(t, svc.AdminTest(ctx, view.Config))
	require.Equal(t, 2, store.bucketHeads)
	require.Equal(t, writes, repo.configWrites)
}

func TestReferenceMediaSharedDeploymentAndLegacySettings(t *testing.T) {
	fallback := config.ImageStorageConfig{
		Endpoint: "https://synthetic.r2.cloudflarestorage.com", Bucket: "deployed",
		Region: "auto", Prefix: "common/", AccessKeyID: "fixture",
		SecretAccessKey: "synthetic", ForcePathStyle: true,
	}
	deploymentRecord := `{"s3_from_deployment":true,"image_storage_mode":"local","video_storage_enabled":false}`
	for _, raw := range []*string{nil, &deploymentRecord} {
		cfg, err := ResolveReferenceMediaConfig(`{"enabled":true}`, raw, "", fallback)
		require.NoError(t, err)
		require.Equal(t, "deployed", cfg.Bucket)
		require.Equal(t, "common/videos", cfg.Prefix)
		require.True(t, cfg.deploymentSecret)
		svc := &ReferenceMediaService{}
		decoded, err := svc.decryptConfig(cfg)
		require.NoError(t, err)
		require.Equal(t, "synthetic", decoded.SecretAccessKey)
		body, err := json.Marshal(cfg.StoredRecord())
		require.NoError(t, err)
		require.NotContains(t, string(body), "secret_access_key")
		require.NotContains(t, string(body), "force_path_style")
	}
	legacy := `{"enabled":true,"endpoint":"https://legacy.r2.cloudflarestorage.com","region":"auto","bucket":"legacy","prefix":"reference-media","access_key_id":"fixture","secret_access_key":"fixture:synthetic","force_path_style":false}`
	malformed := "{malformed"
	cfg, err := ResolveReferenceMediaConfig(legacy, &malformed, "", fallback)
	require.NoError(t, err)
	require.False(t, cfg.Enabled)
	require.True(t, cfg.legacyConnection)
	require.False(t, cfg.ForcePathStyle)
	body, err := json.Marshal(cfg.StoredRecord())
	require.NoError(t, err)
	reopened, err := ResolveReferenceMediaConfig(string(body), &malformed, "", fallback)
	require.NoError(t, err)
	require.Equal(t, cfg.TargetFingerprint(), reopened.TargetFingerprint())
	require.False(t, reopened.ForcePathStyle)
}

func TestReferenceSharedConnectionComparisonKeepsUnchangedDeploymentSwitches(t *testing.T) {
	fallback := videoYAMLFixture()
	svc, _, _ := newImageStorageFixture(t, fallback)
	values := settingsFromConfig(fallback)
	values.SecretAccessKey = "enc:" + fallback.SecretAccessKey
	values.VideoStorageEnabled = !fallback.VideoStorageEnabled
	next := &imageStorageRecord{imageStorageValues: imageStorageValues(*values)}
	require.False(t, svc.sharedConnectionChanged(nil, next))
	next.Prefix = "different/"
	require.True(t, svc.sharedConnectionChanged(nil, next))
	next.Prefix = fallback.Prefix
	next.SecretAccessKey = "enc:changed"
	require.True(t, svc.sharedConnectionChanged(nil, next))
}
