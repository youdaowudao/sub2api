//go:build unit && !red_old

package handler

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/securityaudit"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type handlerQueueStore struct {
	videoRelayHandlerStore
	sources service.VideoRelayQueueSources
}

func (r *handlerQueueStore) ClaimQueue(context.Context) (*service.VideoRelayTask, error) {
	if r.task.QueuedPayload == nil {
		return nil, nil
	}
	now := time.Now()
	lease := now.Add(service.VideoRelayTrackingLease)
	r.task.TrackingStartedAt, r.task.TrackingLease, r.task.NextCheckAt, r.task.QueuePending = now, &lease, &lease, true
	claimed := r.task
	return &claimed, nil
}
func (r *handlerQueueStore) FinishQueue(context.Context, *service.VideoRelayTask, time.Duration, bool) error {
	return nil
}
func (r *handlerQueueStore) AcquireQueueSend(_ context.Context, claim *service.VideoRelayTask, authorize func(*service.VideoRelayQueueSources) error) (*service.VideoRelayTask, error) {
	r.sources.Now = time.Now()
	if err := authorize(&r.sources); err != nil {
		return nil, err
	}
	if claim.TrackingLease == nil || r.task.QueuedPayload == nil || r.task.SentAt != nil {
		return nil, service.ErrVideoRelayLeaseLost
	}
	now := time.Now()
	r.task.SentAt = &now
	r.task.QueuedPayload = nil
	r.task.TrackingLease = nil
	r.task.QueuePending = false
	marked := r.task
	return &marked, nil
}

func TestVideoRelayAcceptedBodyMatchesAuditAndRealSender(t *testing.T) {
	for _, fields := range []string{`,"images":["https://fixture.test/reference.png"]`, `,"input_reference":"HTTPS://fixture.test/reference.png"`} {
		t.Run(fields, func(t *testing.T) {
			posts := make(chan map[string]any, 2)
			var blockReply atomic.Bool
			resume := make(chan struct{})
			releaseReply := sync.OnceFunc(func() { close(resume) })
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, http.MethodPost, r.Method)
				require.Equal(t, "/v1/videos", r.URL.Path)
				var body map[string]any
				require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				posts <- body
				if blockReply.Load() {
					select {
					case <-resume:
					case <-r.Context().Done():
						return
					}
				}
				w.Header().Set("X-Oneapi-Request-Id", "fixture-request")
				_, _ = io.WriteString(w, `{"id":"fixture-task","status":"queued"}`)
			}))
			defer provider.Close()
			defer releaseReply()
			cfg := &config.Config{RunMode: config.RunModeStandard}
			cfg.Security.URLAllowlist.AllowPrivateHosts = true
			cfg.Security.URLAllowlist.AllowInsecureHTTP = true
			cfg.Gateway.ImageConcurrency.Enabled = true
			cfg.Gateway.ImageConcurrency.MaxConcurrentRequests = 1
			price := 0.1
			group := &service.Group{ID: 21, Status: service.StatusActive, Platform: service.PlatformOpenAI, AllowImageGeneration: true, RateMultiplier: 1, ModelPricing: []service.ChannelModelPricing{{Models: []string{"public-video"}, BillingMode: service.BillingModeVideo, PerRequestPrice: &price}}}
			account := &service.Account{ID: 41, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 1, GroupIDs: []int64{group.ID}, Credentials: map[string]any{
				"base_url": provider.URL, "api_key": "local-simulator", "model_mapping": map[string]any{"public-video": "mapped-video"}, "openai_capabilities": []any{"videos"}, "openai_videos": map[string]any{"resolutions": []any{"480p"}, "min_seconds": 5, "max_seconds": 30, "default_seconds": 5}}}
			user := &service.User{ID: 71, Balance: 10, Status: service.StatusActive, Concurrency: 1}
			key := &service.APIKey{ID: 81, UserID: user.ID, User: user, GroupID: &group.ID, Group: group, Status: service.StatusActive}
			billing := service.NewBillingService(cfg, nil)
			cache := service.NewBillingCacheService(nil, &videoRelayHandlerUsers{user: user}, nil, nil, nil, nil, cfg, nil)
			defer cache.Stop()
			accountAcquires, userAcquires := 0, 0
			slots := &concurrencyCacheMock{acquireUserSlotFn: func(context.Context, int64, int, string) (bool, error) { userAcquires++; return true, nil }, acquireAccountSlotFn: func(context.Context, int64, int, string) (bool, error) { accountAcquires++; return true, nil }}
			concurrency := service.NewConcurrencyService(slots)
			gateway := service.NewOpenAIGatewayService(&videoRelayHandlerAccounts{account: account}, nil, nil, nil, nil, nil, nil, cfg, nil, concurrency, billing, nil, cache, repository.NewHTTPUpstream(cfg), nil, nil, nil, service.NewModelPricingResolver(nil, billing), nil, nil, nil, nil)
			audit := &videoRelayHandlerAudit{}
			g := NewOpenAIGatewayHandler(gateway, concurrency, cache, &service.APIKeyService{}, nil, nil, nil, nil, cfg)
			g.securityAuditCoordinator = securityaudit.NewCoordinator(audit, nil)
			repo := &handlerQueueStore{sources: service.VideoRelayQueueSources{User: user, Key: key, Group: group, Account: account, BoundAccount: true}}
			relay := service.NewVideoRelayService(repo, gateway, nil)
			h := NewVideoRelayHandler(relay, g)
			response := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(response)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(`{"model":"public-video","prompt":"Waves","seconds":30`+fields+`}`))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set(string(middleware2.ContextKeyAPIKey), key)
			c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: user.ID, Concurrency: 1})
			h.Submit(c)
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			require.Contains(t, response.Body.String(), `"status":"queued"`)
			require.Empty(t, posts)
			require.Zero(t, accountAcquires)
			require.Equal(t, 1, userAcquires)
			require.EqualValues(t, 1, slots.releaseUserCalled)
			require.Nil(t, repo.task.SentAt)
			require.Equal(t, service.VideoRelayHeld, repo.task.BillingState)
			require.Len(t, audit.requests, 1)
			var auditBody struct {
				Images []struct {
					URL string `json:"image_url"`
				} `json:"images"`
			}
			require.NoError(t, json.Unmarshal(audit.requests[0].Body, &auditBody))
			require.Len(t, auditBody.Images, 1)
			claim, err := repo.ClaimQueue(context.Background())
			require.NoError(t, err)
			require.NotNil(t, claim)
			tracker := service.NewVideoRelayTracker(relay)
			require.Same(t, gateway.ImageGenerationLimiter(), g.imageLimiter)
			// Simulate the existing image entry using the real shared limiter.
			occupy, ok := g.acquireImageGenerationSlot(c, false)
			require.True(t, ok)
			require.NotNil(t, occupy)
			tracker.ProcessQueueClaim(context.Background(), claim)
			require.Empty(t, posts)
			require.Nil(t, repo.task.SentAt)
			require.Zero(t, accountAcquires)
			occupy()
			// Conversely an actual sender holding its slot prevents the old
			// image entry from gaining a separate allowance.
			blockReply.Store(true)
			done := make(chan struct{})
			go func() { tracker.ProcessQueueClaim(context.Background(), claim); close(done) }()
			var payload map[string]any
			select {
			case payload = <-posts:
			case <-time.After(5 * time.Second):
				t.Fatal("sender did not obtain the freed image slot")
			}
			competitor, _ := gin.CreateTestContext(httptest.NewRecorder())
			competitor.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
			unexpected, allowed := g.acquireImageGenerationSlot(competitor, false)
			if unexpected != nil {
				unexpected()
			}
			require.False(t, allowed)
			releaseReply()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("sender did not finish")
			}
			require.Empty(t, posts, "one authorization must make exactly one POST")
			require.Equal(t, []any{auditBody.Images[0].URL}, payload["images"])
			require.Equal(t, "mapped-video", payload["model"])
			require.Equal(t, "30", payload["seconds"])
			require.Equal(t, "480p", payload["resolution"])
			require.Equal(t, "fixture-task", repo.task.UpstreamTaskID)
			require.Equal(t, 1, accountAcquires)
			require.Equal(t, 2, userAcquires)
			require.EqualValues(t, 1, slots.releaseAccountCalled)
			require.EqualValues(t, 2, slots.releaseUserCalled)
			require.Nil(t, repo.task.QueuedPayload)
		})
	}
}
