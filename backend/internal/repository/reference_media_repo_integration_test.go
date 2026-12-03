//go:build integration && !red_old

package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/server/routes"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type referencePGEncryptor struct{}

func (referencePGEncryptor) Encrypt(v string) (string, error) { return "fixture:" + v, nil }
func (referencePGEncryptor) Decrypt(v string) (string, error) {
	return strings.TrimPrefix(v, "fixture:"), nil
}

type referencePGStore struct {
	service.ReferenceMediaStore
	mu                sync.Mutex
	objects           map[string]service.ReferenceMediaObject
	puts, heads, gets int
}

func (s *referencePGStore) PresignPut(_ context.Context, it service.ReferenceMediaItem, _ time.Duration) (*service.ReferenceMediaPut, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.puts++
	return &service.ReferenceMediaPut{Method: "PUT", URL: "https://synthetic.r2.cloudflarestorage.com/" + it.ObjectKey, Headers: map[string]string{"Content-Type": it.ContentType, "If-None-Match": "*"}}, nil
}
func (s *referencePGStore) PresignGet(_ context.Context, key string, _ time.Duration) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gets++
	return "https://synthetic.r2.cloudflarestorage.com/" + key + "?X-Amz-Signature=synthetic", nil
}
func (s *referencePGStore) Head(_ context.Context, key string) (service.ReferenceMediaObject, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.heads++
	o, ok := s.objects[key]
	return o, ok, nil
}
func newReferencePGService(repo service.ReferenceMediaRepository, store *referencePGStore) *service.ReferenceMediaService {
	enc := referencePGEncryptor{}
	backup := service.NewBackupService(nil, &config.Config{Totp: config.TotpConfig{EncryptionKeyConfigured: true}}, enc, nil, nil)
	return service.NewReferenceMediaService(repo, enc, backup, func(context.Context, service.ReferenceMediaConfig) (service.ReferenceMediaStore, error) {
		return store, nil
	})
}
func referencePGConfig() service.ReferenceMediaConfig {
	c := service.DefaultReferenceMediaConfig()
	c.Enabled = true
	return c
}
func seedReferencePGSharedStorage(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	_, err := integrationDB.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at)
VALUES('image_storage_config','{"endpoint":"https://synthetic.r2.cloudflarestorage.com","region":"auto","bucket":"fixture","prefix":"shared/","access_key_id":"synthetic","secret_access_key":"fixture:synthetic","force_path_style":true}',NOW())
ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value,updated_at=NOW()`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(ctx, `DELETE FROM settings WHERE key='image_storage_config'`)
		require.NoError(t, err)
	})
}

func referencePGFiles(n int, size int64, ct string) []service.ReferenceMediaFile {
	files := make([]service.ReferenceMediaFile, n)
	for i := range files {
		files[i] = service.ReferenceMediaFile{SizeBytes: size, ContentType: ct}
	}
	return files
}

func TestReferenceMediaRepositoryReservationAndCleanup(t *testing.T) {
	ctx := context.Background()
	r := NewReferenceMediaRepository(integrationDB)
	tag := uuid.NewString()
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM reference_media_batches WHERE client_batch_id LIKE $1`, tag+"%")
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM settings WHERE key='reference_media_config'`)
	})
	cfg := service.DefaultReferenceMediaConfig()
	cfg.MaxSiteBytes = 4000000000
	cfg.MaxUserBytes = 4000000000
	cfg.MaxSiteItems = 1000
	_, err := r.SaveConfig(ctx, func(old service.ReferenceMediaConfig, active bool) (service.ReferenceMediaConfig, error) {
		require.False(t, active)
		return cfg, nil
	})
	require.NoError(t, err)
	owner := service.ReferenceMediaOwner{UserID: 201, KeyID: 301, GroupID: 401}
	tooFull := errors.New("fixture capacity")
	reserve := func(id string) (*service.ReferenceMediaBatch, error) {
		b, _, err := r.Reserve(ctx, owner, id, func(c service.ReferenceMediaConfig, existing *service.ReferenceMediaBatch, u service.ReferenceMediaUsage, now time.Time) (*service.ReferenceMediaBatch, error) {
			if existing != nil {
				return existing, nil
			}
			if u.SiteBytes > c.MaxSiteBytes-3000000000 {
				return nil, tooFull
			}
			b := &service.ReferenceMediaBatch{ID: uuid.NewString(), UserID: owner.UserID, KeyID: owner.KeyID, GroupID: owner.GroupID, ClientBatchID: id, FilesDigest: "fixture", TotalBytes: 3000000000, ItemCount: 14, TargetFingerprint: c.TargetFingerprint(), CreatedAt: now, UploadBefore: now.Add(16 * time.Hour), ReadUntil: now.Add(24 * time.Hour), CleanupDueAt: now.Add(24 * time.Hour)}
			for j := 0; j < 14; j++ {
				size := int64(220000000)
				if j == 13 {
					size = 140000000
				}
				uid := uuid.NewString()
				b.Items = append(b.Items, service.ReferenceMediaItem{UploadID: uid, ObjectKey: "reference-media/" + uid, ReferenceMediaFile: service.ReferenceMediaFile{SizeBytes: size, ContentType: "video/mp4"}, PutExpiresAt: now.Add(15 * time.Minute)})
			}
			return b, nil
		})
		return b, err
	}
	type outcome struct {
		b   *service.ReferenceMediaBatch
		err error
	}
	out := make(chan outcome, 4)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("%s-%d", tag, i)
			for j := 0; j < 20; j++ {
				b, err := reserve(id)
				if errors.Is(err, service.ErrReferenceMediaBusy) {
					time.Sleep(30 * time.Millisecond)
					continue
				}
				out <- outcome{b, err}
				return
			}
			out <- outcome{nil, service.ErrReferenceMediaBusy}
		}(i)
	}
	wg.Wait()
	close(out)
	var first *service.ReferenceMediaBatch
	for x := range out {
		if x.err == nil {
			require.Nil(t, first)
			first = x.b
		} else {
			require.ErrorIs(t, x.err, tooFull)
		}
	}
	require.NotNil(t, first)
	b, err := reserve(first.ClientBatchID)
	require.NoError(t, err)
	require.Equal(t, first.ID, b.ID)
	_, usage, err := r.AdminRead(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(3000000000), usage.SiteBytes)
	require.Equal(t, int64(14), usage.SiteItems)
	_, _, _, err = r.ReadBatch(ctx, service.ReferenceMediaOwner{UserID: owner.UserID, KeyID: 999}, b.ID)
	require.ErrorIs(t, err, service.ErrReferenceMediaNotFound)
	newOwner := owner
	newOwner.GroupID++
	b, _, _, err = r.ReadBatch(ctx, newOwner, b.ID)
	require.NoError(t, err)
	require.Equal(t, first.ID, b.ID)
	b, _, _, err = r.Merge(ctx, newOwner, b.ID, false, func(b *service.ReferenceMediaBatch, c service.ReferenceMediaConfig, now time.Time) (bool, error) {
		b.Items[0].ConfirmedAt = &now
		s := b.Items[0].SizeBytes
		b.Items[0].ActualSize = &s
		return true, nil
	})
	require.NoError(t, err)
	require.NotNil(t, b.Items[0].ConfirmedAt)
	_, usage, err = r.AdminRead(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(220000000), usage.ConfirmedBytes)
	// Age only this synthetic fixture. Expiration does not release capacity.
	_, err = integrationDB.ExecContext(ctx, `UPDATE reference_media_batches SET created_at=NOW()-INTERVAL '25 hours',upload_before=NOW()-INTERVAL '9 hours',read_until=NOW()-INTERVAL '1 hour',cleanup_due_at=NOW()-INTERVAL '1 hour' WHERE id=$1`, b.ID)
	require.NoError(t, err)
	_, usage, err = r.AdminRead(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(3000000000), usage.SiteBytes)
	claimed, _, err := r.ClaimDue(ctx)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	oldLease := *claimed[0]
	require.NoError(t, r.FinishCleanup(ctx, []service.ReferenceMediaLease{{Batch: claimed[0], Success: false}}))
	_, usage, err = r.AdminRead(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(3000000000), usage.SiteBytes)
	_, err = integrationDB.ExecContext(ctx, `UPDATE reference_media_batches SET cleanup_due_at=NOW()-INTERVAL '1 second' WHERE id=$1`, b.ID)
	require.NoError(t, err)
	claimed, _, err = r.ClaimDue(ctx)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	require.NoError(t, r.FinishCleanup(ctx, []service.ReferenceMediaLease{{Batch: &oldLease, Success: true}}))
	_, usage, err = r.AdminRead(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(3000000000), usage.SiteBytes)
	require.NoError(t, r.FinishCleanup(ctx, []service.ReferenceMediaLease{{Batch: claimed[0], Success: true}}))
	_, usage, err = r.AdminRead(ctx)
	require.NoError(t, err)
	require.Zero(t, usage.SiteBytes)
	// Daily purge must handle more than the former 256-row cap and leave
	// recently cleaned records intact. No real object bytes are involved.
	_, err = integrationDB.ExecContext(ctx, `INSERT INTO reference_media_batches(id,user_id,api_key_id,group_id,client_batch_id,files_digest,items,total_bytes,item_count,target_fingerprint,created_at,upload_before,read_until,cleaned_at,cleanup_due_at)
SELECT $1||'-history-'||n,201,301,401,$1||'-history-'||n,'fixture',jsonb_build_array(jsonb_build_object('upload_id','fixture','size_bytes',1)),1,1,'fixture',NOW()-INTERVAL '10 days',NOW()-INTERVAL '9 days 8 hours',NOW()-INTERVAL '9 days',NOW()-INTERVAL '8 days',NOW()-INTERVAL '9 days'
FROM generate_series(1,1000) n`, tag)
	require.NoError(t, err)
	require.NoError(t, r.PurgeHistory(ctx))
	var count int
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM reference_media_batches WHERE client_batch_id LIKE $1`, tag+"%").Scan(&count))
	require.Equal(t, 1, count)
	_, err = r.SaveConfig(ctx, func(c service.ReferenceMediaConfig, _ bool) (service.ReferenceMediaConfig, error) {
		c.MaxSiteItems = 1500
		return c, nil
	})
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `INSERT INTO reference_media_batches(id,user_id,api_key_id,group_id,client_batch_id,files_digest,items,total_bytes,item_count,target_fingerprint,created_at,upload_before,read_until,cleaned_at,cleanup_due_at)
SELECT $1||'-raised-'||n,201,301,401,$1||'-raised-'||n,'fixture',jsonb_build_array(jsonb_build_object('upload_id','fixture','size_bytes',1)),1,1,'fixture',NOW()-INTERVAL '10 days',NOW()-INTERVAL '9 days 8 hours',NOW()-INTERVAL '9 days',CASE WHEN n=2501 THEN NULL ELSE NOW()-INTERVAL '8 days' END,NOW()-INTERVAL '9 days'
FROM generate_series(1,2501) n`, tag)
	require.NoError(t, err)
	require.NoError(t, r.PurgeHistory(ctx))
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM reference_media_batches WHERE client_batch_id LIKE $1`, tag+"%").Scan(&count))
	require.Equal(t, 2, count, "2500 old cleaned rows removed, recent and uncleaned stay")
}

func TestReferenceMediaRealAPIKeyChainDefaultsDisabled(t *testing.T) {
	seedReferencePGSharedStorage(t)
	ctx := context.Background()
	client := testEntClient(t)
	tag := uuid.NewString()
	// Upload authorization has no upstream account or generation task. Use
	// only the user, group and Key fixtures it needs, so later scheduler
	// membership tests cannot observe an unrelated schedulable account.
	fixtureUser := mustCreateUser(t, client, &service.User{Email: "reference-owner-" + tag + "@example.invalid", Balance: 10})
	fixtureGroup := mustCreateGroup(t, client, &service.Group{Name: "reference-video-" + tag, Platform: service.PlatformOpenAI})
	fixtureKey := mustCreateApiKey(t, client, &service.APIKey{UserID: fixtureUser.ID, GroupID: &fixtureGroup.ID, Key: "synthetic-" + uuid.NewString(), Name: "fixture"})

	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM reference_media_batches WHERE client_batch_id LIKE $1`, tag+"%")
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM settings WHERE key='reference_media_config'`)
	})
	pricing := json.RawMessage(`[{"platform":"openai","billing_mode":"video","models":["fixture-video"],"per_request_price":0.1}]`)
	require.NoError(t, client.Group.UpdateOneID(fixtureGroup.ID).SetAllowImageGeneration(true).SetModelPricing(pricing).Exec(ctx))
	userRepo := NewUserRepository(client, integrationDB)
	groupRepo := NewGroupRepository(client, integrationDB)
	keyRepo := NewAPIKeyRepository(client, integrationDB)
	key, err := keyRepo.GetByID(ctx, fixtureKey.ID)
	require.NoError(t, err)
	noVideoGroup := mustCreateGroup(t, client, &service.Group{Name: "no-video-" + tag, Platform: service.PlatformOpenAI})
	makeKey := func(user, group int64, state string) *service.APIKey {
		return mustCreateApiKey(t, client, &service.APIKey{UserID: user, GroupID: &group, Status: state, Key: "synthetic-" + uuid.NewString(), Name: "fixture"})
	}
	noVideo := makeKey(fixtureUser.ID, noVideoGroup.ID, service.StatusActive)
	disabled := makeKey(fixtureUser.ID, fixtureGroup.ID, service.StatusAPIKeyDisabled)
	restricted := makeKey(fixtureUser.ID, fixtureGroup.ID, service.StatusActive)
	require.NoError(t, client.APIKey.UpdateOneID(restricted.ID).SetIPWhitelist([]string{"203.0.113.8"}).Exec(ctx))
	otherKey := makeKey(fixtureUser.ID, fixtureGroup.ID, service.StatusActive)
	otherUser := mustCreateUser(t, client, &service.User{Email: "reference-other-" + tag + "@example.invalid", Balance: 10})
	foreign := makeKey(otherUser.ID, fixtureGroup.ID, service.StatusActive)
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(ctx, `DELETE FROM api_keys WHERE user_id IN ($1,$2)`, fixtureUser.ID, otherUser.ID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, `DELETE FROM users WHERE id IN ($1,$2)`, fixtureUser.ID, otherUser.ID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, `DELETE FROM groups WHERE id IN ($1,$2)`, fixtureGroup.ID, noVideoGroup.ID)
		require.NoError(t, err)
	})
	cfg := &config.Config{RunMode: config.RunModeStandard, Gateway: config.GatewayConfig{MaxBodySize: 1024 * 1024, TextMaxBodySize: 1024 * 1024}}
	keys := service.NewAPIKeyService(keyRepo, userRepo, groupRepo, nil, nil, nil, cfg)
	repo := NewReferenceMediaRepository(integrationDB)
	store := &referencePGStore{objects: map[string]service.ReferenceMediaObject{}}
	media := newReferencePGService(repo, store)
	r := gin.New()
	r.Use(middleware.CORS(config.CORSConfig{}))
	routes.RegisterGatewayRoutes(r, &handler.Handlers{Gateway: &handler.GatewayHandler{}, OpenAIGateway: &handler.OpenAIGatewayHandler{}, AsyncImage: handler.NewAsyncImageHandler(nil, nil), ReferenceMedia: handler.NewReferenceMediaHandler(media, &service.OpenAIGatewayService{})}, middleware.NewAPIKeyAuthMiddleware(keys, nil, cfg), keys, nil, nil, nil, nil, cfg)
	request := func(k, path, ct, body string) *httptest.ResponseRecorder {
		q := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		q.RemoteAddr = "198.51.100.9:1234"
		q.Header.Set("Content-Type", ct)
		q.Header.Set("Origin", "https://synthetic-browser.example")
		if k != "" {
			q.Header.Set("Authorization", "Bearer "+k)
		} else {
			q.Header.Set("Cookie", "session=synthetic")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, q)
		return w
	}
	createPath := "/v1/media/uploads"
	body := `{"client_batch_id":"` + tag + `","files":[{"size_bytes":10,"content_type":"video/mp4"}]}`
	w := request(key.Key, createPath, "application/json", body)
	require.Equal(t, 503, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "storage_unavailable")
	_, err = media.AdminSave(ctx, referencePGConfig())
	require.NoError(t, err)
	for _, path := range []string{createPath, createPath + "/fixture/complete"} {
		input := body
		if path != createPath {
			input = "{}"
		}
		for _, tc := range []struct {
			key    string
			status int
		}{{"", 401}, {"synthetic-invalid", 401}, {disabled.Key, 401}, {restricted.Key, 403}, {noVideo.Key, 403}} {
			w := request(tc.key, path, "application/json", input)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			require.Equal(t, "*", w.Header().Get("Access-Control-Allow-Origin"))
		}
	}
	w = request(key.Key, createPath, "video/mp4", body)
	require.Equal(t, 400, w.Code)
	var rows int
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM reference_media_batches WHERE client_batch_id LIKE $1`, tag+"%").Scan(&rows))
	require.Zero(t, rows)
	w = request(key.Key, createPath, "application/json", body)
	require.Equal(t, 200, w.Code, w.Body.String())
	var result service.ReferenceMediaResult
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	require.NotEmpty(t, result.BatchID)
	require.NotNil(t, result.Files[0].Put)
	require.Empty(t, result.Files[0].GetURL)
	b, _, _, err := repo.ReadBatch(ctx, service.ReferenceMediaOwner{UserID: fixtureUser.ID, KeyID: key.ID}, result.BatchID)
	require.NoError(t, err)
	item := b.Items[0]
	store.objects[item.ObjectKey] = service.ReferenceMediaObject{Size: item.SizeBytes, ContentType: item.ContentType}
	completePath := createPath + "/" + result.BatchID + "/complete"
	for _, other := range []*service.APIKey{otherKey, foreign} {
		w = request(other.Key, completePath, "application/json", "{}")
		require.Equal(t, 404, w.Code, w.Body.String())
	}
	require.Zero(t, store.heads)
	w = request(key.Key, completePath, "application/json", "{}")
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"state":"ready"`)
	require.Contains(t, w.Body.String(), "get_url")
	require.Equal(t, 1, store.heads)
	var balance, frozen float64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT balance,frozen_balance FROM users WHERE id=$1`, fixtureUser.ID).Scan(&balance, &frozen))
	require.Equal(t, float64(10), balance)
	require.Zero(t, frozen)
	for _, query := range []string{`SELECT count(*) FROM usage_logs WHERE api_key_id=$1`, `SELECT count(*) FROM video_relay_tasks WHERE api_key_id=$1`} {
		require.NoError(t, integrationDB.QueryRowContext(ctx, query, key.ID).Scan(&rows))
		require.Zero(t, rows)
	}
}

func TestReferenceMediaProductionQuotaWithPG(t *testing.T) {
	seedReferencePGSharedStorage(t)
	ctx := context.Background()
	repo := NewReferenceMediaRepository(integrationDB)
	store := &referencePGStore{objects: map[string]service.ReferenceMediaObject{}}
	svc := newReferencePGService(repo, store)
	otherSvc := newReferencePGService(NewReferenceMediaRepository(videoRelayIndependentDB(t)), store)
	tag := uuid.NewString()
	view, err := svc.AdminSave(ctx, referencePGConfig())
	require.NoError(t, err)
	clear := func(t *testing.T) {
		t.Helper()
		_, e := integrationDB.ExecContext(ctx, `DELETE FROM reference_media_batches WHERE client_batch_id LIKE $1`, tag+"%")
		require.NoError(t, e)
	}
	t.Cleanup(func() {
		clear(t)
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM settings WHERE key='reference_media_config'`)
	})
	seq := 0
	create := func(s *service.ReferenceMediaService, owner service.ReferenceMediaOwner, files []service.ReferenceMediaFile) (*service.ReferenceMediaResult, error) {
		seq++
		return s.Create(ctx, owner, service.ReferenceMediaCreate{ClientBatchID: fmt.Sprintf("%s-%d", tag, seq), Files: files})
	}
	owner := func(u, k int64) service.ReferenceMediaOwner {
		return service.ReferenceMediaOwner{UserID: u, KeyID: k, GroupID: 1}
	}
	fullBatch := referencePGFiles(14, 220000000, "video/mp4")
	fullBatch[13].SizeBytes = 140000000
	t.Run("precise_file_and_batch_items", func(t *testing.T) {
		for _, f := range []service.ReferenceMediaFile{{SizeBytes: 220000000, ContentType: "video/mp4"}, {SizeBytes: 60000000, ContentType: "audio/wav"}} {
			_, e := create(svc, owner(300, 1), []service.ReferenceMediaFile{f})
			require.NoError(t, e)
			f.SizeBytes++
			_, e = create(svc, owner(300, 1), []service.ReferenceMediaFile{f})
			require.Equal(t, 413, service.ReferenceMediaFailure(e, "create").Status)
		}
		_, e := create(svc, owner(300, 1), referencePGFiles(21, 1, "audio/wav"))
		require.Equal(t, 413, service.ReferenceMediaFailure(e, "create").Status)
		_, u, e := repo.AdminRead(ctx)
		require.NoError(t, e)
		require.Equal(t, int64(280000000), u.SiteBytes)
		require.Equal(t, int64(2), u.ActiveBatches)
		clear(t)
	})
	t.Run("precise_user_site_bytes_across_keys_and_users", func(t *testing.T) {
		first, e := create(svc, owner(301, 1), fullBatch)
		require.NoError(t, e)
		require.NotEmpty(t, first.BatchID)
		over := append([]service.ReferenceMediaFile(nil), fullBatch...)
		over[13].SizeBytes++
		_, e = create(svc, owner(302, 2), over)
		require.Equal(t, 413, service.ReferenceMediaFailure(e, "create").Status)
		_, e = create(svc, owner(301, 2), referencePGFiles(5, 200000000, "video/mp4"))
		require.NoError(t, e)
		_, e = create(svc, owner(301, 3), referencePGFiles(1, 1, "audio/wav"))
		require.Equal(t, 429, service.ReferenceMediaFailure(e, "create").Status)
		_, e = create(svc, owner(302, 4), fullBatch)
		require.NoError(t, e)
		_, e = create(svc, owner(302, 5), referencePGFiles(5, 180000000, "video/mp4"))
		require.NoError(t, e)
		_, e = create(svc, owner(303, 6), referencePGFiles(1, 100000000, "video/mp4"))
		require.NoError(t, e)
		_, e = create(svc, owner(303, 6), referencePGFiles(1, 1, "audio/wav"))
		require.Equal(t, 429, service.ReferenceMediaFailure(e, "create").Status)
		_, u, e := repo.AdminRead(ctx)
		require.NoError(t, e)
		require.Equal(t, int64(8000000000), u.SiteBytes)
		require.Equal(t, int64(5), u.ActiveBatches)
		update := view.Config
		update.MaxUserBytes = 1
		update.SecretAccessKey = ""
		view, e = svc.AdminSave(ctx, update)
		require.NoError(t, e)
		_, u, e = repo.AdminRead(ctx)
		require.NoError(t, e)
		require.Equal(t, int64(8000000000), u.SiteBytes)
		b, _, _, e := repo.ReadBatch(ctx, owner(301, 1), first.BatchID)
		require.NoError(t, e)
		require.Equal(t, int64(3000000000), b.TotalBytes)
		replay, e := svc.Create(ctx, owner(301, 1), service.ReferenceMediaCreate{ClientBatchID: b.ClientBatchID, Files: fullBatch})
		require.NoError(t, e)
		require.Equal(t, first.BatchID, replay.BatchID)
		_, e = create(svc, owner(301, 1), referencePGFiles(1, 1, "audio/wav"))
		require.Equal(t, 429, service.ReferenceMediaFailure(e, "create").Status)
		clear(t)
		update = view.Config
		update.MaxUserBytes = 4000000000
		view, e = svc.AdminSave(ctx, update)
		require.NoError(t, e)
	})
	t.Run("precise_count_limits", func(t *testing.T) {
		for k := int64(1); k <= 3; k++ {
			_, e := create(svc, owner(401, k), referencePGFiles(20, 1, "audio/wav"))
			require.NoError(t, e)
		}
		_, e := create(svc, owner(401, 4), referencePGFiles(1, 1, "audio/wav"))
		require.Equal(t, 429, service.ReferenceMediaFailure(e, "create").Status)
		for i := int64(0); i < 47; i++ {
			_, e = create(svc, owner(500+i, 100+i), referencePGFiles(20, 1, "audio/wav"))
			require.NoError(t, e)
		}
		_, e = create(svc, owner(999, 999), referencePGFiles(1, 1, "audio/wav"))
		require.Equal(t, 429, service.ReferenceMediaFailure(e, "create").Status)
		_, u, e := repo.AdminRead(ctx)
		require.NoError(t, e)
		require.Equal(t, int64(1000), u.SiteItems)
		require.Equal(t, int64(50), u.ActiveBatches)
		clear(t)
	})
	t.Run("isolated_anomaly", func(t *testing.T) {
		first, e := create(svc, owner(601, 1), referencePGFiles(1, 10, "video/mp4"))
		require.NoError(t, e)
		b, _, _, e := repo.ReadBatch(ctx, owner(601, 1), first.BatchID)
		require.NoError(t, e)
		store.objects[b.Items[0].ObjectKey] = service.ReferenceMediaObject{Size: 11, ContentType: "video/mp4"}
		_, e = svc.Complete(ctx, owner(601, 1), first.BatchID, service.ReferenceMediaComplete{})
		require.Equal(t, 409, service.ReferenceMediaFailure(e, "complete").Status)
		_, e = create(svc, owner(601, 2), referencePGFiles(1, 1, "audio/wav"))
		require.Equal(t, 429, service.ReferenceMediaFailure(e, "create").Status)
		_, e = create(svc, owner(602, 3), referencePGFiles(1, 1, "audio/wav"))
		require.NoError(t, e)
		clear(t)
	})
	t.Run("two_connections_reserve_last_capacity", func(t *testing.T) {
		_, e := create(svc, owner(701, 1), fullBatch)
		require.NoError(t, e)
		_, e = create(svc, owner(702, 2), referencePGFiles(10, 200000000, "video/mp4"))
		require.NoError(t, e)
		out := make(chan error, 2)
		var wg sync.WaitGroup
		for i, serviceInstance := range []*service.ReferenceMediaService{svc, otherSvc} {
			wg.Add(1)
			go func(i int, s *service.ReferenceMediaService) {
				defer wg.Done()
				in := service.ReferenceMediaCreate{ClientBatchID: fmt.Sprintf("%s-race-%d", tag, i), Files: append([]service.ReferenceMediaFile(nil), fullBatch...)}
				for j := 0; j < 20; j++ {
					_, e := s.Create(ctx, owner(703+int64(i), int64(i)+3), in)
					if errors.Is(e, service.ErrReferenceMediaBusy) {
						time.Sleep(30 * time.Millisecond)
						continue
					}
					out <- e
					return
				}
				out <- service.ErrReferenceMediaBusy
			}(i, serviceInstance)
		}
		wg.Wait()
		close(out)
		ok, rejected := 0, 0
		for e := range out {
			if e == nil {
				ok++
			} else {
				require.Equal(t, 429, service.ReferenceMediaFailure(e, "create").Status)
				rejected++
			}
		}
		require.Equal(t, 1, ok)
		require.Equal(t, 1, rejected)
		_, u, e := repo.AdminRead(ctx)
		require.NoError(t, e)
		require.Equal(t, int64(8000000000), u.SiteBytes)
		require.Equal(t, int64(3), u.ActiveBatches)
	})
}
