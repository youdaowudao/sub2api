//go:build unit

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

// Keep the shared slots busy so we can distinguish the local search queue
// from the user wait queue without contacting the upstream.
func TestAlphaSearchBurstAdmission(t *testing.T) {
	gin.SetMode(gin.TestMode)
	viper.Reset()
	t.Cleanup(viper.Reset)
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte("{}\n"), 0o600))
	t.Setenv("CONFIG_FILE", path)
	t.Setenv("GATEWAY_ALPHA_SEARCH_MAX_CONCURRENT_PER_USER", "")
	t.Setenv("GATEWAY_ALPHA_SEARCH_MAX_INFLIGHT_PER_USER", "")
	t.Setenv("GATEWAY_ALPHA_SEARCH_WAIT_TIMEOUT_SECONDS", "")
	cfg, err := config.LoadForBootstrap()
	require.NoError(t, err)
	cfg.RunMode = config.RunModeSimple

	for _, concurrency := range []int{5, 50} {
		synctest.Test(t, func(t *testing.T) {
			cache := &alphaSearchBusyUserCache{}
			h := NewOpenAIGatewayHandler(&service.OpenAIGatewayService{}, service.NewConcurrencyService(cache),
				&service.BillingCacheService{}, &service.APIKeyService{}, nil, nil, nil, nil, cfg)
			paths := []string{"/alpha/search", "/v1/alpha/search", "/backend-api/codex/alpha/search"}
			request := func(i int) *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, paths[i%len(paths)], strings.NewReader(`{"model":"gpt-5.6-sol","commands":{}}`))
				group := &service.Group{ID: 42, Platform: service.PlatformOpenAI}
				c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{ID: int64(i + 1), GroupID: &group.ID, Group: group, User: &service.User{ID: 2}})
				c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 2, Concurrency: concurrency})
				h.AlphaSearch(c)
				return rec
			}

			start := time.Now()
			done := make(chan *httptest.ResponseRecorder, 50)
			for i := range 50 {
				go func() { done <- request(i) }()
			}
			synctest.Wait()
			require.Empty(t, done, "all 50 searches must fit the local queue")
			require.Equal(t, int32(12), cache.waiting.Load())
			require.Equal(t, int32(concurrency), cache.limit.Load())
			overflow := request(50)
			require.Equal(t, http.StatusTooManyRequests, overflow.Code)
			require.Equal(t, "1", overflow.Header().Get("Retry-After"))
			require.Zero(t, time.Since(start))

			time.Sleep(15 * time.Second)
			synctest.Wait()
			require.Len(t, done, 38)
			for range 38 {
				rec := <-done
				require.Equal(t, http.StatusTooManyRequests, rec.Code)
				require.Equal(t, "1", rec.Header().Get("Retry-After"))
				require.Contains(t, rec.Body.String(), "Alpha search queue")
			}
			require.Equal(t, int32(12), cache.waiting.Load())
			time.Sleep(15 * time.Second)
			synctest.Wait()
			require.Len(t, done, 12)
			for range 12 {
				rec := <-done
				require.Equal(t, http.StatusTooManyRequests, rec.Code)
				require.NotContains(t, rec.Body.String(), "Alpha search queue")
			}
			require.Zero(t, cache.waiting.Load())
			require.Empty(t, h.alphaSearchLimiter.users)
		})
	}
}

type alphaSearchBusyUserCache struct {
	concurrencyCacheMock
	waiting atomic.Int32
	limit   atomic.Int32
}

func (c *alphaSearchBusyUserCache) AcquireUserSlot(_ context.Context, _ int64, limit int, _ string) (bool, error) {
	c.limit.Store(int32(limit))
	return false, nil
}

func (c *alphaSearchBusyUserCache) IncrementWaitCount(_ context.Context, _ int64, _ int) (bool, error) {
	c.waiting.Add(1)
	return true, nil
}

func (c *alphaSearchBusyUserCache) DecrementWaitCount(_ context.Context, _ int64) error {
	c.waiting.Add(-1)
	return nil
}
