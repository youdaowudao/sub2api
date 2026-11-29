//go:build unit && !red_old

package handler

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestGrokSubmitSkipsRelayOnlyCardBeforeMatchingLegacyWildcard(t *testing.T) {
	for _, priced := range []bool{true, false} {
		cache := &grokVideoReservationCache{handlerInflightCache: newHandlerInflightCache(10)}
		cfg := &config.Config{RunMode: config.RunModeStandard}
		cfg.Billing.InflightReservation = config.InflightReservationConfig{Enabled: true, TTLSeconds: 60}
		h, slots, bindings, upstream := newGrokMediaSlotHandlerWithBilling(t, false, false, cfg, cache)
		c, w := grokMediaSlotContext(context.Background(), true)
		key, _ := middleware2.GetAPIKeyFromContext(c)
		key.User.Balance = 10
		key.Group.RateMultiplier = 1
		price := 0.1
		legacyTier := "480p"
		if priced {
			legacyTier = "720p"
		}
		key.Group.ModelPricing = []service.ChannelModelPricing{
			{Models: []string{"grok-imagine-video"}, BillingMode: service.BillingModeVideo, VideoRules: []service.VideoRelayPriceRule{{Resolution: "720p", MinSeconds: 5, MaxSeconds: 10, Unit: service.VideoRelayPricePerItem, Price: &price}}},
			{Models: []string{"grok-imagine-*"}, BillingMode: service.BillingModeVideo, Intervals: []service.PricingInterval{{TierLabel: legacyTier, PerRequestPrice: &price}}},
		}
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(`{"model":"grok-imagine-video","prompt":"test","resolution":"720p","duration":6}`))
		c.Request.Header.Set("Content-Type", "application/json")
		h.GrokVideoGeneration(c)
		slots.assertReleased(t)
		if priced {
			require.Equal(t, 200, w.Code, w.Body.String())
			require.Equal(t, 1, upstream.calls)
			require.Len(t, bindings.pending, 1)
		} else {
			require.Equal(t, 400, w.Code, w.Body.String())
			require.Zero(t, upstream.calls)
			require.Zero(t, cache.attempts)
			require.Empty(t, bindings.pending)
		}
	}
}

func TestSeedanceSubmitIgnoresValidRelayRuleCard(t *testing.T) {
	h, slots, bindings, upstream := newGrokMediaSlotHandler(t, false, false, service.PlatformOpenAI)
	c, w := grokMediaSlotContext(context.Background(), true)
	key, _ := middleware2.GetAPIKeyFromContext(c)
	key.Group.Platform = service.PlatformOpenAI
	price := 1.0
	key.Group.ModelPricing = []service.ChannelModelPricing{{Platform: service.PlatformOpenAI, Models: []string{"doubao-seedance"}, BillingMode: service.BillingModeVideo,
		VideoRules: []service.VideoRelayPriceRule{{Resolution: "1440p", MinSeconds: 10, MaxSeconds: 10, Unit: service.VideoRelayPricePerItem, Price: &price}}}}
	upstream.call = func(*http.Request, int64) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"id":"seedance-fixture","status":"queued"}`))}, nil
	}
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v3/contents/generations/tasks", strings.NewReader(`{"model":"doubao-seedance","content":[{"type":"text","text":"waves"}]}`))
	c.Request.Header.Set("Content-Type", "application/json")
	h.SeedanceTasks(c)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Equal(t, 1, upstream.calls)
	require.Len(t, bindings.pending, 1)
	slots.assertReleased(t)
}
