//go:build integration && !red_old

package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/server/routes"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type videoStorageEmptySettings struct{ service.SettingRepository }

func (videoStorageEmptySettings) Get(context.Context, string) (*service.Setting, error) {
	return nil, service.ErrSettingNotFound
}

func (videoStorageEmptySettings) GetValue(context.Context, string) (string, error) {
	return "", service.ErrSettingNotFound
}

type videoStorageSlowSettings struct {
	videoStorageEmptySettings
	slow  bool
	reads int
	limit time.Duration
}

func (s *videoStorageSlowSettings) GetValue(ctx context.Context, key string) (string, error) {
	if !s.slow {
		return s.videoStorageEmptySettings.GetValue(ctx, key)
	}
	s.reads++
	if deadline, ok := ctx.Deadline(); ok {
		s.limit = time.Until(deadline)
	}
	<-ctx.Done()
	return "", ctx.Err()
}

type storageCountedAccounts struct {
	service.AccountRepository
	read atomic.Int32
}

func (r *storageCountedAccounts) GetByID(ctx context.Context, id int64) (*service.Account, error) {
	r.read.Add(1)
	return r.AccountRepository.GetByID(ctx, id)
}
func (r *storageCountedAccounts) GetVideoRelayAccount(ctx context.Context, id int64) (*service.Account, error) {
	r.read.Add(1)
	return r.AccountRepository.(interface {
		GetVideoRelayAccount(context.Context, int64) (*service.Account, error)
	}).GetVideoRelayAccount(ctx, id)
}

type storageCountedSlots struct {
	service.ConcurrencyCache
	acquire, release, user atomic.Int32
}

func (r *storageCountedSlots) AcquireAccountSlot(ctx context.Context, id int64, limit int, request string) (bool, error) {
	r.acquire.Add(1)
	return r.ConcurrencyCache.AcquireAccountSlot(ctx, id, limit, request)
}
func (r *storageCountedSlots) ReleaseAccountSlot(ctx context.Context, id int64, request string) error {
	r.release.Add(1)
	return r.ConcurrencyCache.ReleaseAccountSlot(ctx, id, request)
}
func (r *storageCountedSlots) AcquireUserSlot(ctx context.Context, id int64, limit int, request string) (bool, error) {
	r.user.Add(1)
	return r.ConcurrencyCache.AcquireUserSlot(ctx, id, limit, request)
}
func (r *storageCountedSlots) ReleaseUserSlot(ctx context.Context, id int64, request string) error {
	r.user.Add(1)
	return r.ConcurrencyCache.ReleaseUserSlot(ctx, id, request)
}
func TestVideoRelayStorageRealMediaWorkerAndOwnerDownloads(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 0.5)
	clip := []byte{0, 0, 0, 24, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	const providerID = "completed-storage-fixture"
	var contentCalls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/videos":
			_ = json.NewEncoder(w).Encode(map[string]string{"id": providerID, "status": "queued"})
		case "/v1/videos/" + providerID:
			_ = json.NewEncoder(w).Encode(map[string]string{"id": providerID, "status": "completed", "delivery_status": "ready", "model": task.UpstreamModel})
		case "/v1/videos/" + providerID + "/content":
			contentCalls.Add(1)
			assert.Equal(t, "identity", r.Header.Get("Accept-Encoding"))
			w.Header().Set("Content-Type", "video/mp4")
			if r.Header.Get("Range") == "bytes=0-11" {
				w.Header().Set("Content-Length", "12")
				w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-11/%d", len(clip)))
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(clip[:12])
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(clip)))
			_, _ = w.Write(clip)
		default:
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	setupVideoRelayAuditRoute(t, task, provider.URL, "isolated-provider-fixture")
	client := testEntClient(t)
	accounts := NewAccountRepository(client, integrationDB, nil)
	account, err := accounts.GetByID(ctx, task.AccountID)
	require.NoError(t, err)
	account.Concurrency = 1
	require.NoError(t, accounts.Update(ctx, account))
	keys := NewAPIKeyRepository(client, integrationDB)
	key, err := keys.GetByID(ctx, task.APIKeyID)
	require.NoError(t, err)
	sameUserOtherKey := mustCreateApiKey(t, client, &service.APIKey{UserID: task.UserID, GroupID: &task.GroupID})
	other := newVideoRelayTask(t, 10, 0)
	repo := NewVideoRelayRepository(integrationDB)
	router := newVideoRelayAuditRouter(t, integrationDB, repo)
	router.cfg.Gateway.ConcurrencySlotTTLMinutes = 1
	accepted := videoRelayAuditRequest(router, key.Key, http.MethodPost, "/v1/videos", `{"model":"video-public","prompt":"fixture","seconds":5,"resolution":"480p"}`)
	var created struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(accepted.Body.Bytes(), &created))
	require.True(t, service.ValidVideoRelayTaskID(created.ID))
	task.TaskID = created.ID
	router.sendAccepted(t, accepted)
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(context.Background(), "DELETE FROM video_relay_tasks WHERE task_id=$1", task.TaskID)
		require.NoError(t, err)
	})

	var mu sync.Mutex
	var object []byte
	var objectKey, marker, sizeMetadata, badField, secondPath, secondMarker string
	var puts, heads, gets, deletes int
	var holdReads atomic.Bool
	entered := make(chan struct{}, 4)
	unblock := make(chan struct{})
	var releaseReads sync.Once
	defer releaseReads.Do(func() { close(unblock) })
	storageHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && holdReads.Load() {
			mu.Lock()
			gets++
			data, owner, size := append([]byte(nil), object...), marker, sizeMetadata
			if r.URL.Path == secondPath {
				owner = secondMarker
			}
			mu.Unlock()
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("x-amz-meta-sub2api-video-owner", owner)
			w.Header().Set("x-amz-meta-sub2api-video-size", size)
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			_, _ = w.Write(data[:12])
			w.(http.Flusher).Flush()
			entered <- struct{}{}
			select {
			case <-unblock:
			case <-r.Context().Done():
				return
			}
			_, _ = w.Write(data[12:])
			return
		}
		mu.Lock()
		defer mu.Unlock()
		assert.True(t, strings.HasPrefix(r.URL.Path, "/fixture-bucket/private/videos/"))
		assert.Empty(t, r.URL.Query().Get("X-Amz-Signature"))
		switch r.Method {
		case http.MethodPut:
			puts++
			assert.Equal(t, "video/mp4", r.Header.Get("Content-Type"))
			assert.Empty(t, r.Header.Get("x-amz-acl"))
			assert.Equal(t, int64(len(clip)), r.ContentLength)
			body, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.Equal(t, clip, body)
			object = body
			objectKey = r.URL.Path
			marker = r.Header.Get("x-amz-meta-sub2api-video-owner")
			sizeMetadata = r.Header.Get("x-amz-meta-sub2api-video-size")
			assert.Len(t, marker, 64)
			assert.Equal(t, strconv.Itoa(len(clip)), sizeMetadata)
			w.WriteHeader(http.StatusOK)
		case http.MethodHead, http.MethodGet:
			if r.Method == http.MethodHead {
				heads++
			} else {
				gets++
			}
			if object == nil || r.URL.Path != objectKey {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("x-amz-meta-sub2api-video-owner", marker)
			w.Header().Set("x-amz-meta-sub2api-video-size", sizeMetadata)
			if badField == "owner" {
				w.Header().Set("x-amz-meta-sub2api-video-owner", "unrelated")
			}
			if badField == "size" {
				w.Header().Set("x-amz-meta-sub2api-video-size", "1234")
			}
			if r.Header.Get("Range") == "bytes=0-11" {
				w.Header().Set("Content-Length", "12")
				w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-11/%d", len(object)))
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(object[:12])
				return
			}
			length := len(object)
			if badField == "length" {
				length++
			}
			if badField == "late" {
				time.Sleep(1200 * time.Millisecond)
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(length))
			w.WriteHeader(http.StatusOK)
			if r.Method == http.MethodGet {
				if badField == "truncated" {
					_, _ = w.Write(object[:64*1024])
					w.(http.Flusher).Flush()
					return
				}
				_, _ = w.Write(object)
			}
		case http.MethodDelete:
			deletes++
			assert.Equal(t, objectKey, r.URL.Path)
			object = nil
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer func() { releaseReads.Do(func() { close(unblock) }); storageHTTP.Close() }()
	settings := service.NewImageStorageSettingService(videoStorageEmptySettings{}, nil, nil, ProvideImageStorageFactory(), config.ImageStorageConfig{
		VideoStorageEnabled: true, Endpoint: storageHTTP.URL, Region: "auto", Bucket: "fixture-bucket", AccessKeyID: "isolated-fixture", SecretAccessKey: "isolated-fixture-secret", ForcePathStyle: true, Prefix: "private/",
	})
	snapshot, err := settings.LoadVideoStorage(ctx)
	require.NoError(t, err)
	require.NotNil(t, snapshot)
	require.True(t, snapshot.Enabled)
	// Count the real account repository and Redis-backed slot operations,
	// while delegating every call to the existing implementation.
	accountProbe := &storageCountedAccounts{AccountRepository: accounts}
	slotProbe := &storageCountedSlots{ConcurrencyCache: NewConcurrencyCache(router.redis, 1, 10)}
	concurrency := service.NewConcurrencyService(slotProbe)
	usersRepo := NewUserRepository(client, integrationDB)
	billingCache := service.NewBillingCacheService(NewBillingCache(router.redis), usersRepo, nil, keys, nil, nil, router.cfg, nil)
	t.Cleanup(billingCache.Stop)
	billing := service.NewBillingService(router.cfg, nil)
	gateway := service.NewOpenAIGatewayService(accountProbe, nil, nil, usersRepo, nil, nil, nil, router.cfg, nil, concurrency, billing, nil, billingCache, NewHTTPUpstream(router.cfg), nil, nil, nil, service.NewModelPricingResolver(nil, billing), nil, nil, nil, nil)
	originCounts := func() [4]int32 {
		return [4]int32{accountProbe.read.Load(), slotProbe.acquire.Load(), slotProbe.release.Load(), slotProbe.user.Load()}
	}
	relay := service.ProvideVideoRelayService(repo, gateway, nil, settings)
	videoHandler := handler.NewVideoRelayHandler(relay, &handler.OpenAIGatewayHandler{})
	engine := gin.New()
	engine.Use(middleware.Recovery(), middleware.SessionBindingContext(router.cfg))
	engine.GET("/v1/videos", router.auth, videoHandler.List)
	engine.GET("/v1/videos/:request_id", router.auth, videoHandler.Lookup)
	engine.GET("/v1/videos/:request_id/content", router.auth, videoHandler.Download)
	token, panelSettings, auth := registerVideoListJWT(t, router, repo)
	userService := service.NewUserService(NewUserRepository(client, integrationDB), nil, nil, nil)
	routes.RegisterUserRoutes(engine.Group("/api/v1"), &handler.Handlers{VideoRelay: videoHandler},
		middleware.NewJWTAuthMiddleware(auth, userService, panelSettings, nil), middleware.NewAuditLogMiddleware(nil), panelSettings, middleware.NewPanelRateLimiter(router.redis, panelSettings))

	apiPath := "/v1/videos/" + task.TaskID
	lookup := videoRelayAuditRequest(engine, key.Key, http.MethodGet, apiPath, "")
	require.Equal(t, http.StatusOK, lookup.Code, lookup.Body.String())
	managed, err := repo.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
	require.NoError(t, err)
	require.Equal(t, service.VideoStoragePending, managed.StorageState)
	require.NotEmpty(t, managed.StorageKey)
	require.Equal(t, snapshot.Target, managed.StorageTarget)
	require.Nil(t, managed.StorageSize)
	assertVideoRelayFunds(t, integrationDB, task, 9.5, 0, 1)

	worker := repo.(service.VideoRelayStorageRepository)
	process := func() {
		started := time.Now()
		claim, err := worker.ClaimVideoStorage(ctx, snapshot.Target, snapshot.Enabled)
		require.NoError(t, err)
		require.NotNil(t, claim)
		require.Equal(t, task.TaskID, claim.TaskID)
		relay.ProcessStorageClaim(ctx, worker, claim, started)
	}
	process()
	ready, err := repo.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
	require.NoError(t, err)
	require.Equal(t, service.VideoStorageStored, ready.StorageState)
	require.NotNil(t, ready.StorageSize)
	require.Equal(t, int64(len(clip)), *ready.StorageSize)
	require.Equal(t, int32(1), contentCalls.Load())
	mu.Lock()
	require.Equal(t, 1, puts)
	require.Zero(t, heads)
	mu.Unlock()
	// Real SDK HEAD rejection with each independently incorrect field.
	for _, field := range []string{"owner", "size", "length"} {
		mu.Lock()
		badField = field
		mu.Unlock()
		_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET storage_state='pending',storage_due_at=clock_timestamp(),storage_attempts=0,storage_error=NULL WHERE task_id=$1", task.TaskID)
		require.NoError(t, err)
		process()
		rejected, err := repo.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
		require.NoError(t, err)
		if field == "owner" {
			require.Equal(t, service.VideoStorageFailed, rejected.StorageState)
			require.Equal(t, "object_conflict", rejected.StorageError)
			require.Nil(t, rejected.StorageDueAt)
		} else {
			require.Equal(t, service.VideoStoragePending, rejected.StorageState)
			require.Equal(t, "head_failed", rejected.StorageError)
		}
		require.Equal(t, int32(1), contentCalls.Load())
	}
	mu.Lock()
	badField = ""
	require.Equal(t, 0, deletes)
	mu.Unlock()
	// Recreate the persisted PUT-intent state that a lost finish can leave.
	_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET storage_state='pending',storage_due_at=clock_timestamp(),storage_error=NULL WHERE task_id=$1", task.TaskID)
	require.NoError(t, err)
	process()
	ready, err = repo.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
	require.NoError(t, err)
	require.Equal(t, service.VideoStorageStored, ready.StorageState)
	require.Equal(t, int32(1), contentCalls.Load())
	mu.Lock()
	require.Equal(t, 1, puts)
	require.Equal(t, 4, heads)
	mu.Unlock()

	request := func(path, credential, span string) *httptest.ResponseRecorder {
		requestCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		r := httptest.NewRequest(http.MethodGet, path, nil).WithContext(requestCtx)
		r.Header.Set("Authorization", "Bearer "+credential)
		if span != "" {
			r.Header.Set("Range", span)
		}
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, r)
		return w
	}
	webPath := "/api/v1/user/video-tasks/" + task.TaskID + "/content"
	beforeStored := originCounts()
	ownerToken := token(task.UserID)
	// Actual managed Web/Admin list projection, and the original API shape.
	webList := decodeVideoListJSON(t, request("/api/v1/user/video-tasks?view=all&task_id="+task.TaskID, ownerToken, ""), true)
	webRow := webList["items"].([]any)[0].(map[string]any)
	require.Equal(t, "stored", webRow["retention_state"])
	require.Equal(t, float64(ready.SettledAt.Add(service.VideoRelayRetention).Unix()), webRow["retention_expires_at"])
	require.Equal(t, true, webRow["can_download"])
	apiList := decodeVideoListJSON(t, request("/v1/videos", key.Key, ""), false)
	require.Len(t, apiList["data"].([]any)[0].(map[string]any), 11)
	var apiSingle map[string]any
	require.NoError(t, json.Unmarshal(lookup.Body.Bytes(), &apiSingle))
	require.Len(t, apiSingle, 11)
	adminRows, _, err := repo.ListAdmin(ctx, service.VideoRelayAdminFilter{TaskID: task.TaskID}, 0, 10)
	require.NoError(t, err)
	require.Len(t, adminRows, 1)
	require.Equal(t, service.VideoStorageStored, *adminRows[0].StorageState)
	require.Equal(t, int64(len(clip)), *adminRows[0].StorageSize)
	require.False(t, adminRows[0].StorageExpired)
	scopedCtx := adminaccess.WithPrincipal(ctx, &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{GroupIDs: []int64{task.GroupID}, AccountTypes: []string{"apikey"}, Platforms: []string{"openai"}, Permissions: []string{"video_tasks.read"}}}}})
	scopedRow, err := repo.(*videoRelayRepository).GetScopedVideoTask(scopedCtx, task.TaskID, false)
	require.NoError(t, err)
	require.Equal(t, service.VideoStorageStored, *scopedRow.StorageState)
	require.Equal(t, int64(len(clip)), *scopedRow.StorageSize)
	require.Equal(t, task.AccountID, scopedRow.AccountID)
	require.Equal(t, task.GroupID, scopedRow.GroupID)
	scopedJSON, err := json.Marshal(scopedRow)
	require.NoError(t, err)
	require.NotContains(t, string(scopedJSON), ready.StorageKey)
	require.NotContains(t, string(scopedJSON), ready.StorageTarget)
	require.NotContains(t, string(scopedJSON), `"user_id"`)
	encodedAdmin, err := json.Marshal(adminRows)
	require.NoError(t, err)
	require.NotContains(t, string(encodedAdmin), ready.StorageKey)
	require.NotContains(t, string(encodedAdmin), ready.StorageTarget)
	require.NotContains(t, fmt.Sprint(webRow), ready.StorageKey)
	require.NotContains(t, fmt.Sprint(webRow), ready.StorageTarget)
	// A second owned committed fixture uses a different key and object. The
	// storage limiter must aggregate both API keys and the Web identity.
	second := task
	second.TaskID = videoRelayFixtureID()
	second.APIKeyID = sameUserOtherKey.ID
	insertVideoListFixture(t, second, videoListFixtureState{status: service.VideoRelayStatusCompleted, billing: service.VideoRelayCharged, amount: "0", upstreamID: "second-fixture", created: time.Now(), settled: ready.SettledAt})
	secondObjectKey := "private/videos/" + strings.TrimPrefix(second.TaskID, "video_") + ".mp4"
	_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET storage_state='stored',storage_size=$2,storage_key=$3,storage_target=$4,storage_due_at=$5 WHERE task_id=$1", second.TaskID, len(clip), secondObjectKey, snapshot.Target, ready.StorageDueAt)
	require.NoError(t, err)
	secondHash := sha256.Sum256([]byte(fmt.Sprintf("sub2api-video-storage-v1:%d:%s:%d:%s", len(second.TaskID), second.TaskID, len(secondObjectKey), secondObjectKey)))
	mu.Lock()
	secondPath = "/fixture-bucket/" + secondObjectKey
	secondMarker = hex.EncodeToString(secondHash[:])
	mu.Unlock()
	// Hold four real streams across both API keys and Web; the fifth is rejected before S3.
	holdReads.Store(true)
	responses := make(chan *httptest.ResponseRecorder, 4)
	for i := 0; i < 4; i++ {
		path, cred := webPath, ownerToken
		if i == 0 {
			path, cred = apiPath+"/content", key.Key
		}
		if i == 2 {
			path, cred = "/v1/videos/"+second.TaskID+"/content", sameUserOtherKey.Key
		}
		go func() { responses <- request(path, cred, "") }()
	}
	for range 4 {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("storage stream not admitted")
		}
	}
	mu.Lock()
	beforeLimit := gets
	mu.Unlock()
	require.Equal(t, http.StatusTooManyRequests, request(webPath, ownerToken, "").Code)
	mu.Lock()
	require.Equal(t, beforeLimit, gets)
	mu.Unlock()
	releaseReads.Do(func() { close(unblock) })
	holdReads.Store(false)
	for range 4 {
		select {
		case w := <-responses:
			require.Equal(t, http.StatusOK, w.Code)
			require.Equal(t, clip, w.Body.Bytes())
		case <-time.After(5 * time.Second):
			t.Fatal("held stream did not finish")
		}
	}
	for _, test := range []struct{ path, credential string }{
		{webPath, token(task.UserID)}, {apiPath + "/content", key.Key},
	} {
		w := request(test.path, test.credential, "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.Equal(t, clip, w.Body.Bytes())
		require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
		w = request(test.path, test.credential, "bytes=0-11")
		require.Equal(t, http.StatusPartialContent, w.Code, w.Body.String())
		require.Equal(t, clip[:12], w.Body.Bytes())
		w = request(test.path, test.credential, "bytes=99-")
		require.Equal(t, http.StatusRequestedRangeNotSatisfiable, w.Code)
		require.Equal(t, fmt.Sprintf("bytes */%d", len(clip)), w.Header().Get("Content-Range"))
	}
	require.Equal(t, http.StatusNotFound, request(webPath, token(other.UserID), "").Code)
	require.Equal(t, http.StatusNotFound, request(apiPath+"/content", sameUserOtherKey.Key, "").Code)
	require.Equal(t, int32(1), contentCalls.Load())
	require.Equal(t, beforeStored, originCounts(), "stored reads, ownership rejection and local limit must not read an account or acquire/release Redis slots")
	for _, field := range []string{"owner", "size"} {
		mu.Lock()
		badField = field
		mu.Unlock()
		w := request(webPath, token(task.UserID), "bytes=0-11")
		require.Equal(t, http.StatusPartialContent, w.Code, w.Body.String())
		require.Equal(t, clip[:12], w.Body.Bytes())
	}
	require.Equal(t, int32(3), contentCalls.Load(), "each invalid stored response falls back once")
	beforeLateOrigin := originCounts()
	require.Equal(t, [4]int32{beforeStored[0] + 2, beforeStored[1] + 2, beforeStored[2] + 2, beforeStored[3]}, beforeLateOrigin)
	mu.Lock()
	badField = "late"
	beforeLate := gets
	mu.Unlock()
	_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET settled_at=clock_timestamp()-interval '168 hours'+interval '1 second', storage_due_at=clock_timestamp()+interval '1 second' WHERE task_id=$1", task.TaskID)
	require.NoError(t, err)
	require.Equal(t, http.StatusGone, request(webPath, ownerToken, "").Code)
	require.Equal(t, int32(3), contentCalls.Load(), "a failed object response after cutoff cannot start the original route")
	require.Equal(t, beforeLateOrigin, originCounts(), "late S3 failure never reads an account or uses a slot")
	mu.Lock()
	require.Equal(t, beforeLate+1, gets)
	mu.Unlock()
	_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET settled_at=$2,storage_due_at=$3 WHERE task_id=$1", task.TaskID, ready.SettledAt, ready.StorageDueAt)
	require.NoError(t, err)
	largeClip := make([]byte, 128*1024)
	copy(largeClip, clip)
	_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET storage_size=$2 WHERE task_id=$1", task.TaskID, len(largeClip))
	require.NoError(t, err)
	mu.Lock()
	badField = "truncated"
	object = largeClip
	sizeMetadata = strconv.Itoa(len(largeClip))
	beforeTruncated := gets
	mu.Unlock()
	live := httptest.NewServer(engine)
	defer live.Close()
	req, err := http.NewRequest(http.MethodGet, live.URL+webPath, nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+ownerToken)
	resp, err := live.Client().Do(req)
	require.NoError(t, err, "the client must actually receive an opened stream")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	data, readErr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.Error(t, readErr)
	require.GreaterOrEqual(t, len(data), 12)
	require.LessOrEqual(t, len(data), 64*1024)
	require.Equal(t, largeClip[:len(data)], data)
	require.Equal(t, int32(3), contentCalls.Load(), "a stream failure must never append another origin")
	require.Equal(t, beforeLateOrigin, originCounts())
	mu.Lock()
	require.Equal(t, beforeTruncated+1, gets)
	badField = ""
	object = clip
	sizeMetadata = strconv.Itoa(len(clip))
	mu.Unlock()
	_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET storage_size=$2 WHERE task_id=$1", task.TaskID, len(clip))
	require.NoError(t, err)
	require.NoError(t, accounts.Delete(ctx, task.AccountID))
	require.NoError(t, keys.Delete(ctx, task.APIKeyID))
	w := request(webPath, token(task.UserID), "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, clip, w.Body.Bytes())
	require.Equal(t, int32(3), contentCalls.Load(), "stored content no longer needs the original account or key")

	_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET settled_at=clock_timestamp()-interval '169 hours',storage_due_at=clock_timestamp() WHERE task_id=$1", task.TaskID)
	require.NoError(t, err)
	mu.Lock()
	beforeGets := gets
	mu.Unlock()
	w = request(webPath, token(task.UserID), "")
	require.Equal(t, http.StatusGone, w.Code, w.Body.String())
	mu.Lock()
	require.Equal(t, beforeGets, gets)
	mu.Unlock()
	process()
	done, err := repo.(service.VideoRelayListRepository).GetByUser(ctx, task.TaskID, task.UserID)
	require.NoError(t, err)
	require.Equal(t, service.VideoStorageDeleted, done.StorageState)
	require.Nil(t, done.StorageDueAt)
	mu.Lock()
	require.Equal(t, 1, deletes)
	require.Nil(t, object)
	mu.Unlock()
	require.Equal(t, http.StatusGone, request(webPath, token(task.UserID), "").Code)
	assertVideoRelayFunds(t, integrationDB, task, 9.5, 0, 1)
}

func TestVideoRelayStorageOtherCompletionEntrypoints(t *testing.T) {
	ctx := context.Background()
	for _, entry := range []string{"background-status", "post-immediate", "background-storage-slow", "background-storage-no-budget"} {
		t.Run(entry, func(t *testing.T) {
			optional := entry == "background-storage-slow" || entry == "background-storage-no-budget"
			if optional {
				switch runtime.GOOS {
				case "linux", "darwin", "freebsd", "netbsd", "openbsd":
				default:
					t.Skip("supervised workers require Unix")
				}
				t.Setenv("SUB2API_WORKER", "1")
			}
			task := newVideoRelayTask(t, 10, 0.5)
			var objectCalls atomic.Int32
			storageHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				objectCalls.Add(1)
				w.WriteHeader(http.StatusServiceUnavailable)
			}))
			defer storageHTTP.Close()
			settingsRepo := &videoStorageSlowSettings{}
			settings := service.NewImageStorageSettingService(settingsRepo, nil, nil, ProvideImageStorageFactory(), config.ImageStorageConfig{
				VideoStorageEnabled: true, Endpoint: storageHTTP.URL, Region: "auto", Bucket: "fixture-bucket",
				AccessKeyID: "fixture", SecretAccessKey: "isolated-fixture", ForcePathStyle: true, Prefix: "private/",
			})
			snapshot, err := settings.LoadVideoStorage(ctx)
			require.NoError(t, err)
			require.True(t, snapshot.Enabled)
			const upstreamID = "completed-entry-fixture"
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost && entry != "post-immediate" {
					_ = json.NewEncoder(w).Encode(map[string]string{"id": upstreamID, "status": "queued"})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]string{"id": upstreamID, "status": "completed", "delivery_status": "ready", "model": task.UpstreamModel})
			}))
			defer provider.Close()
			setupVideoRelayAuditRoute(t, task, provider.URL, "isolated-entry-fixture")
			key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, task.APIKeyID)
			require.NoError(t, err)
			repo := NewVideoRelayRepository(integrationDB)
			router := newVideoRelayAuditRouter(t, integrationDB, repo)
			relay := service.ProvideVideoRelayService(repo, router.gateway, nil, settings)
			tracker := service.NewVideoRelayTracker(relay)
			accepted := videoRelayAuditRequest(router, key.Key, http.MethodPost, "/v1/videos", `{"model":"video-public","prompt":"fixture","seconds":5,"resolution":"480p"}`)
			require.Equal(t, http.StatusOK, accepted.Code, accepted.Body.String())
			var created struct {
				ID string `json:"id"`
			}
			require.NoError(t, json.Unmarshal(accepted.Body.Bytes(), &created))
			require.True(t, service.ValidVideoRelayTaskID(created.ID))
			task.TaskID = created.ID
			t.Cleanup(func() {
				_, err := integrationDB.ExecContext(ctx, "DELETE FROM video_relay_tasks WHERE task_id=$1", task.TaskID)
				require.NoError(t, err)
			})
			queue := repo.(service.VideoRelayQueueRepository)
			claim, err := queue.ClaimQueue(ctx)
			require.NoError(t, err)
			require.NotNil(t, claim)
			require.Equal(t, task.TaskID, claim.TaskID)
			tracker.ProcessQueueClaim(ctx, claim)
			if entry != "post-immediate" {
				pending, err := repo.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
				require.NoError(t, err)
				require.Equal(t, service.VideoRelayHeld, pending.BillingState)
				require.Empty(t, pending.StorageState)
				makeVideoRelayTaskDue(t, integrationDB, task.TaskID)
				statusClaim, err := repo.ClaimDue(ctx)
				require.NoError(t, err)
				require.NotNil(t, statusClaim)
				require.Equal(t, task.TaskID, statusClaim.TaskID)
				if optional {
					settingsRepo.slow = true
					budget := 13 * time.Second
					if entry == "background-storage-no-budget" {
						budget = 10 * time.Second
					}
					work, cancel := context.WithTimeout(ctx, budget)
					tracker.ProcessClaim(work, statusClaim)
					cancel()
				} else {
					tracker.ProcessClaim(ctx, statusClaim)
				}
			}
			done, err := repo.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
			require.NoError(t, err)
			require.Equal(t, service.VideoRelayCharged, done.BillingState)
			if optional {
				require.Equal(t, service.VideoRelayStatusCompleted, done.Status)
				require.Empty(t, done.StorageState)
				require.Empty(t, done.StorageKey)
				if entry == "background-storage-slow" {
					require.Equal(t, 1, settingsRepo.reads)
					require.Positive(t, settingsRepo.limit)
					require.LessOrEqual(t, settingsRepo.limit, time.Second)
				} else {
					require.Zero(t, settingsRepo.reads)
				}
			} else {
				require.Equal(t, service.VideoStoragePending, done.StorageState)
				require.Equal(t, *done.SettledAt, *done.StorageDueAt)
				require.Equal(t, snapshot.Target, done.StorageTarget)
				require.Regexp(t, `^private/videos/[0-9a-f]{32}\.mp4$`, done.StorageKey)
			}
			require.Zero(t, objectCalls.Load(), "settlement must not contact object storage")
			assertVideoRelayFunds(t, integrationDB, task, 9.5, 0, 1)
		})
	}
}

func TestVideoRelayStorageAdminProjectionAndExistingSettingsRoutes(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 0)
	now := time.Now()
	insertVideoListFixture(t, task, videoListFixtureState{status: service.VideoRelayStatusCompleted, billing: service.VideoRelayCharged, amount: "0", upstreamID: "stored-admin-fixture", created: now, settled: &now})
	key := "private/videos/" + strings.TrimPrefix(task.TaskID, "video_") + ".mp4"
	target := strings.Repeat("b", 64)
	_, err := integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET storage_state='stored',storage_key=$2,storage_target=$3,storage_size=24,storage_version='fixture-version',storage_due_at=settled_at+interval '168 hours' WHERE task_id=$1", task.TaskID, key, target)
	require.NoError(t, err)
	client := testEntClient(t)
	operator := mustCreateUser(t, client, &service.User{Email: "storage-admin-" + task.TaskID + "@example.invalid", Role: service.RoleAdmin})
	users := service.NewUserService(NewUserRepository(client, integrationDB), nil, nil, nil)
	authSettings := service.NewSettingService(NewSettingRepository(client), nil)
	cfg := &config.Config{RunMode: config.RunModeStandard, JWT: config.JWTConfig{Secret: "isolated-storage-admin-signing-fixture", ExpireHour: 1}}
	auth := service.NewAuthService(nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil)
	adminJWT, err := auth.GenerateToken(ctx, operator)
	require.NoError(t, err)
	normal, err := users.GetByID(ctx, task.UserID)
	require.NoError(t, err)
	normalJWT, err := auth.GenerateToken(ctx, normal)
	require.NoError(t, err)
	imageSettings := service.NewImageStorageSettingService(videoStorageEmptySettings{}, nil, nil, ProvideImageStorageFactory(), config.ImageStorageConfig{})
	repo := NewVideoRelayRepository(integrationDB)
	engine := gin.New()
	routes.RegisterAdminRoutes(engine.Group("/api/v1"), &handler.Handlers{
		Admin: &handler.AdminHandlers{VideoTask: admin.NewVideoTaskHandler(repo, nil, cfg), Backup: admin.NewBackupHandler(nil, nil, imageSettings), ReferenceMedia: admin.NewReferenceMediaAdminHandler(service.NewReferenceMediaService(NewReferenceMediaRepository(integrationDB), nil, nil, nil))},
	}, middleware.NewAdminAuthMiddleware(auth, users, authSettings, nil), middleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() }),
		middleware.StepUpAuthMiddleware(func(c *gin.Context) { c.AbortWithStatus(http.StatusLocked) }), nil, nil)
	request := func(method, path, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		return w
	}
	path := "/api/v1/admin/backups/image-storage"
	require.Equal(t, http.StatusForbidden, request(http.MethodGet, path, normalJWT, "").Code)
	get := request(http.MethodGet, path, adminJWT, "")
	require.Equal(t, http.StatusOK, get.Code, get.Body.String())
	require.Contains(t, get.Body.String(), `"video_storage_enabled":false`)
	require.Equal(t, http.StatusOK, request(http.MethodPost, path+"/test", adminJWT, `{}`).Code)
	require.Equal(t, http.StatusLocked, request(http.MethodPut, path, adminJWT, `{"video_storage_enabled":true}`).Code)
	referencePath := "/api/v1/admin/backups/reference-media"
	require.Equal(t, http.StatusForbidden, request(http.MethodGet, referencePath, normalJWT, "").Code)
	require.Equal(t, http.StatusForbidden, request(http.MethodPost, referencePath+"/test", normalJWT, "{}").Code)
	ref := request(http.MethodGet, referencePath, adminJWT, "")
	require.Equal(t, http.StatusOK, ref.Code, ref.Body.String())
	require.Contains(t, ref.Body.String(), `"max_video_bytes":220000000`)
	require.Equal(t, http.StatusLocked, request(http.MethodPut, referencePath, adminJWT, `{"enabled":true}`).Code)

	page := request(http.MethodGet, "/api/v1/admin/video-tasks?task_id="+task.TaskID, adminJWT, "")
	require.Equal(t, http.StatusOK, page.Code, page.Body.String())
	require.Contains(t, page.Body.String(), `"storage_state":"stored"`)
	require.Contains(t, page.Body.String(), `"storage_versioned":true`)
	require.Contains(t, page.Body.String(), `"storage_size":24`)
	require.NotContains(t, page.Body.String(), key)
	require.NotContains(t, page.Body.String(), target)
	require.NotContains(t, page.Body.String(), "fixture-version")
}
