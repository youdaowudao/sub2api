//go:build integration && !red_old

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestKey403PolicyRequiresCurrentRevision(t *testing.T) {
	ctx := context.Background()
	repo := NewSettingRepository(testEntClient(t))
	svc := service.NewSettingService(repo, &config.Config{})
	t.Cleanup(func() { _ = repo.Delete(ctx, service.SettingKeyOpenAIKey403Policy) })
	for _, tc := range []struct {
		base     int64
		mode     string
		conflict bool
	}{
		{0, "temp_only", false}, {0, "escalate", true}, {1, "escalate", false}, {1, "temp_only", true},
	} {
		result, err := svc.UpdateKey403Policy(ctx, tc.base, tc.mode)
		current, readErr := svc.GetAllSettings(ctx)
		require.NoError(t, readErr)
		saved := current.UpstreamFailureRules.OpenAI403
		require.NotNil(t, saved)
		require.Equal(t, tc.base+1, saved.Revision)
		if tc.conflict {
			require.ErrorIs(t, err, service.ErrKey403Conflict)
			require.NotEqual(t, tc.mode, saved.Mode)
		} else {
			require.NoError(t, err)
			require.Equal(t, tc.mode, result.Mode)
			require.Equal(t, result.View(), *saved)
		}
	}
}

func TestKey403CounterStillUsesFirstHitWindow(t *testing.T) {
	ctx := context.Background()
	rdb := testRedis(t)
	cache := NewOpenAI403CounterCache(rdb)
	count, err := cache.IncrementOpenAI403Count(ctx, 123, 180)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	key := openAI403CounterPrefix + "123"
	require.Greater(t, rdb.TTL(ctx, key).Val(), 179*time.Minute)
	require.True(t, rdb.Expire(ctx, key, time.Minute).Val())
	count, err = cache.IncrementOpenAI403Count(ctx, 123, 180)
	require.NoError(t, err)
	require.EqualValues(t, 2, count)
	remaining, err := rdb.TTL(ctx, key).Result()
	require.NoError(t, err)
	require.Positive(t, remaining)
	require.LessOrEqual(t, remaining, time.Minute)
}
