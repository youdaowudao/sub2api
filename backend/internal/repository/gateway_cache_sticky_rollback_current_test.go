//go:build !red_old

package repository

import (
	"context"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestGatewayCacheCompareAndRollbackSessionAccountID(t *testing.T) {
	const (
		groupID     = int64(7)
		session     = "rollback-session"
		tentative   = int64(9499)
		original    = int64(9401)
		concurrent  = int64(8123)
		initialTTL  = 3 * time.Minute
		fallbackTTL = 10 * time.Minute
	)
	for _, tt := range []struct {
		name      string
		current   int64 // 0 = missing
		restore   int64 // 0 = delete
		wantActed bool
		wantValue int64 // 0 = expect missing
	}{
		{name: "matching tentative restores original", current: tentative, restore: original, wantActed: true, wantValue: original},
		{name: "matching tentative deletes when restore is zero", current: tentative, restore: 0, wantActed: true, wantValue: 0},
		{name: "concurrent rebind is left untouched on restore", current: concurrent, restore: original, wantActed: false, wantValue: concurrent},
		{name: "concurrent rebind is left untouched on delete", current: concurrent, restore: 0, wantActed: false, wantValue: concurrent},
		{name: "missing key is no-op", current: 0, restore: original, wantActed: false, wantValue: 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mr := miniredis.RunT(t)
			client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
			t.Cleanup(func() { _ = client.Close() })
			cache := NewGatewayCache(client)
			rollbackable, ok := cache.(service.GatewayStickySessionRollbackCache)
			require.True(t, ok, "the Redis cache must expose the rollback capability")
			ctx := context.Background()
			if tt.current != 0 {
				require.NoError(t, cache.SetSessionAccountID(ctx, groupID, session, tt.current, initialTTL))
			}

			acted, err := rollbackable.CompareAndRollbackSessionAccountID(ctx, groupID, session, tentative, tt.restore, fallbackTTL)
			require.NoError(t, err)
			require.Equal(t, tt.wantActed, acted)

			got, err := cache.GetSessionAccountID(ctx, groupID, session)
			if tt.wantValue == 0 {
				require.ErrorIs(t, err, service.ErrStickySessionNotFound)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.wantValue, got)
			ttl := mr.TTL(buildSessionKey(groupID, session))
			require.Greater(t, ttl, initialTTL-time.Minute, "restored or untouched key preserves remaining TTL")
			require.LessOrEqual(t, ttl, initialTTL)
		})
	}

	t.Run("restoring a persisted key without TTL applies fallbackTTL", func(t *testing.T) {
		mr := miniredis.RunT(t)
		client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = client.Close() })
		cache := NewGatewayCache(client)
		rollbackable, ok := cache.(service.GatewayStickySessionRollbackCache)
		require.True(t, ok)
		ctx := context.Background()
		key := buildSessionKey(groupID, session)
		require.NoError(t, mr.Set(key, "9499"))

		acted, err := rollbackable.CompareAndRollbackSessionAccountID(ctx, groupID, session, tentative, original, fallbackTTL)
		require.NoError(t, err)
		require.True(t, acted)

		got, err := cache.GetSessionAccountID(ctx, groupID, session)
		require.NoError(t, err)
		require.Equal(t, original, got)
		ttl := mr.TTL(key)
		require.Greater(t, ttl, fallbackTTL-time.Minute)
		require.LessOrEqual(t, ttl, fallbackTTL)
	})
}
