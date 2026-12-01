//go:build !red_old

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestLocalImageTaskRecordRoundTrip(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	store := NewImageTaskStore(rdb)
	completedAt := int64(100)
	task := &service.ImageTaskRecord{
		ID: "imgtask_0123456789abcdef0123456789abcdef", UserID: 7, APIKeyID: 9,
		StorageKind: "local", Status: service.ImageTaskStatusCompleted,
		CompletedAt: &completedAt, ResultExpiresAt: 3700,
		LocalResults: []service.LocalImageReference{{Key: "imgtask_0123456789abcdef0123456789abcdef/0.png", ContentType: "image/png", SizeBytes: 123, TokenHash: [32]byte{1, 2, 3}}},
		Result:       []byte(`{"data":[{"url":"https://api.example.test/image"}]}`),
	}
	require.NoError(t, store.Save(context.Background(), task, 24*time.Hour))
	got, err := store.Get(context.Background(), task.ID)
	require.NoError(t, err)
	require.Equal(t, task, got)
	require.Equal(t, 24*time.Hour, mr.TTL(imageTaskKey(task.ID)))
}
