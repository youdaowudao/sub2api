//go:build integration && !red_old

package repository

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type workerBlockSettings struct{ service.SettingRepository }

func (*workerBlockSettings) GetValue(context.Context, string) (string, error) {
	return `{"duration_hours":6}`, nil
}

func TestUserAccountBlockSupervisedWorkersShareChangesAndRecoverReconnect(t *testing.T) {
	t.Setenv("SUB2API_WORKER", "1")
	ctx := context.Background()
	prefix := fmt.Sprintf("it:worker-block:%d:", time.Now().UnixNano())
	t.Cleanup(func() {
		require.NoError(t, integrationRedis.Del(ctx, prefix+userAccountBlockHash, prefix+userAccountBlockRevisionKey).Err())
	})
	newCache := func() *userAccountBlockCache {
		opts := *integrationRedis.Options()
		c := redis.NewClient(&opts)
		c.AddHook(prefixHook{prefix: prefix})
		t.Cleanup(func() { require.NoError(t, c.Close()) })
		return &userAccountBlockCache{rdb: c, sharedWorkers: true}
	}
	blueCache, greenCache := newCache(), newCache()
	settings := service.NewSettingService(&workerBlockSettings{}, &config.Config{})
	blue, green := service.NewUserAccountBlockService(blueCache, settings), service.NewUserAccountBlockService(greenCache, settings)
	ids := func(s *service.UserAccountBlockService) map[int64]struct{} {
		got, err := s.ReadBlockedAccountIDs(ctx, 1)
		require.NoError(t, err)
		return got
	}
	// Existing pre-upgrade record has no revision. The first snapshot must recover it.
	now := time.Now()
	expire := now.Add(8 * time.Second).Unix()
	require.NoError(t, integrationRedis.HSetEXWithArgs(ctx, prefix+userAccountBlockHash, &redis.HSetEXOptions{ExpirationType: redis.HSetEXExpirationEXAT, ExpirationVal: expire}, "1:9", fmt.Sprintf(`{"created_at":%d,"expires_at":%d}`, now.Unix(), expire)).Err())
	require.Contains(t, ids(green), int64(9))
	_, err := blue.Block(ctx, 1, 9)
	require.NoError(t, err)
	_, err = blue.Block(ctx, 1, 10)
	require.NoError(t, err)
	require.Len(t, ids(green), 2)
	require.Eventually(t, func() bool { return time.Now().Unix() >= expire }, 10*time.Second, 20*time.Millisecond)
	require.Contains(t, ids(green), int64(9))
	require.NoError(t, green.Unblock(ctx, 1, 9))
	require.NotContains(t, ids(blue), int64(9))
	// Losing the shared revision (e.g. after recovery) must force a new snapshot.
	require.NoError(t, integrationRedis.Del(ctx, prefix+userAccountBlockRevisionKey).Err())
	require.Contains(t, ids(green), int64(10))
	require.NoError(t, blue.Unblock(ctx, 1, 10))
	_, err = blue.Block(ctx, 1, 11)
	require.NoError(t, err)
	require.Equal(t, map[int64]struct{}{11: {}}, ids(green))
	other, err := green.ReadBlockedAccountIDs(ctx, 2)
	require.NoError(t, err)
	require.Empty(t, other)
}
