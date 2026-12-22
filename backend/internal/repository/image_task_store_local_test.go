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

// Old task records were emitted by json.Marshal with this field order. Optional
// upload/deadline fields must not change their serialized CAS expectation.
func TestImageTaskStoreCompletesLegacyRecord(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	ctx := context.Background()
	id := "imgtask_0123456789abcdef0123456789abcdef"
	owner := service.ImageTaskOwner{UserID: 9007199254740993, APIKeyID: 9007199254740995}
	legacy := `{"id":"` + id + `","user_id":9007199254740993,"api_key_id":9007199254740995,"status":"processing","created_at":100,"expires_at":86500,"storage_kind":"local"}`
	require.NoError(t, rdb.Set(ctx, imageTaskKey(id), legacy, time.Hour).Err())
	store := NewImageTaskStore(rdb)
	before, err := store.Get(ctx, id)
	require.NoError(t, err)
	require.Equal(t, owner.UserID, before.UserID)
	require.Equal(t, owner.APIKeyID, before.APIKeyID)
	claim := *before
	claim.UploadClaim = "synthetic-claim"
	claim.UploadUntil = time.Now().Add(time.Minute).UnixMilli()
	won, err := store.CompareAndSwap(ctx, before, &claim, 0)
	require.NoError(t, err)
	require.True(t, won)
	require.Equal(t, time.Hour, mr.TTL(imageTaskKey(id)))
	terminal := claim
	terminal.UploadClaim, terminal.UploadUntil = "", 0
	terminal.Status = service.ImageTaskStatusCompleted
	terminal.ExpiresAt = time.Now().Add(7 * time.Minute).Unix()
	terminal.Result = []byte(`{"data":[{"url":"https://image.example.test/result.png"}]}`)
	won, err = store.CompareAndSwap(ctx, &claim, &terminal, 7*time.Minute)
	require.NoError(t, err)
	require.True(t, won)
	require.Equal(t, 7*time.Minute, mr.TTL(imageTaskKey(id)))
	svc := service.NewImageTaskService(store)
	view, err := svc.Get(ctx, owner, id)
	require.NoError(t, err)
	require.Equal(t, terminal.Status, view.Status)
	require.Equal(t, "https://image.example.test/result.png", view.ImageURL)
}
