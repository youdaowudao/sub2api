//go:build integration && !red_old

package repository

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type handoffBlockSettings struct{ service.SettingRepository }

func (*handoffBlockSettings) GetValue(context.Context, string) (string, error) {
	return `{"duration_hours":6}`, nil
}

func TestUserAccountBlockWorkerHandoffReadsAuthoritativeRedis(t *testing.T) {
	ctx := context.Background()
	t.Setenv("SUB2API_WORKER", "1")
	prefix := fmt.Sprintf("it:handoff-block:%d:", time.Now().UnixNano())
	t.Cleanup(func() {
		require.NoError(t, integrationRedis.Del(ctx, prefix+userAccountBlockHash).Err())
	})
	newCache := func() service.UserAccountBlockCache {
		opts := *integrationRedis.Options()
		client := redis.NewClient(&opts)
		client.AddHook(prefixHook{prefix: prefix})
		t.Cleanup(func() { require.NoError(t, client.Close()) })
		return NewUserAccountBlockCache(client)
	}
	settings := service.NewSettingService(&handoffBlockSettings{}, &config.Config{})
	blue := service.NewUserAccountBlockService(newCache(), settings)
	green := service.NewUserAccountBlockService(newCache(), settings)
	require.NoError(t, green.ReloadAfterPredecessors(ctx))
	_, err := blue.Block(ctx, 1, 9)
	require.NoError(t, err)
	_, err = blue.Block(ctx, 1, 10)
	require.NoError(t, err)
	require.Empty(t, green.BlockedAccountIDs(1))
	require.NoError(t, green.ReloadAfterPredecessors(ctx))
	require.Equal(t, map[int64]struct{}{9: {}, 10: {}}, green.BlockedAccountIDs(1))
	require.Empty(t, green.BlockedAccountIDs(2))
	require.NoError(t, green.Unblock(ctx, 1, 9))
	require.NotContains(t, green.BlockedAccountIDs(1), int64(9))
	require.Contains(t, blue.BlockedAccountIDs(1), int64(9))
	require.NoError(t, blue.ReloadAfterPredecessors(ctx))
	require.NotContains(t, blue.BlockedAccountIDs(1), int64(9))
}

func TestLocalImageWorkerHandoffUsesPersistedDirectoryAndRedisResult(t *testing.T) {
	ctx := context.Background()
	repo := NewSettingRepository(testEntClient(t))
	const settingKey = "image_storage_config"
	prior, err := repo.GetValue(ctx, settingKey)
	if err != nil {
		require.ErrorIs(t, err, service.ErrSettingNotFound)
	}
	hadPrior := err == nil
	t.Cleanup(func() {
		if hadPrior {
			require.NoError(t, repo.Set(ctx, settingKey, prior))
		} else {
			require.NoError(t, repo.Delete(ctx, settingKey))
		}
	})
	require.NoError(t, repo.Delete(ctx, settingKey))

	var encoded bytes.Buffer
	require.NoError(t, png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	cfg := &config.Config{ImageStorage: config.ImageStorageConfig{LocalMaxBytes: int64(encoded.Len())}}
	first, second := filepath.Join(t.TempDir(), "first"), filepath.Join(t.TempDir(), "second")
	save := func(settings *service.ImageStorageSettingService, dir string) {
		t.Helper()
		raw, err := json.Marshal(map[string]any{
			"enabled": true,
			"image_storage_patch": map[string]string{
				"mode": "local", "local_dir": dir, "local_base_url": "https://api.example.test",
			},
		})
		require.NoError(t, err)
		var input service.ImageStorageSettings
		require.NoError(t, json.Unmarshal(raw, &input))
		_, err = settings.Update(ctx, input)
		require.NoError(t, err)
	}
	blue := service.ProvideImageStorageSettingService(repo, nil, nil, ProvideImageStorageFactory(), cfg)
	t.Cleanup(blue.StopLocalStorageBackground)
	save(blue, first)
	store := NewImageTaskStore(integrationRedis)
	blueTasks := service.ProvideImageTaskService(store, blue, cfg)
	binding, err := blueTasks.ResolveForSubmit()
	require.NoError(t, err)
	defer binding.Release()
	owner := service.ImageTaskOwner{UserID: 1, APIKeyID: 1}
	task, err := blueTasks.CreateBound(ctx, owner, binding)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, integrationRedis.Del(ctx, imageTaskKey(task.ID)).Err()) })

	t.Setenv("SUB2API_WORKER", "1")
	t.Setenv("SUB2API_SKIP_STARTUP_SLOT_CLEANUP", "1")
	t.Setenv("SUB2API_PREDECESSOR_NOTICE", "1")
	green := service.ProvideImageStorageSettingService(repo, nil, nil, ProvideImageStorageFactory(), cfg)
	t.Cleanup(green.StopLocalStorageBackground)
	greenTasks := service.ProvideImageTaskService(store, green, cfg)
	require.Eventually(t, func() bool {
		_, err := greenTasks.ResolveForSubmit()
		return err == service.ErrImageTaskHandover
	}, time.Second, 10*time.Millisecond)

	save(green, second)
	_, err = greenTasks.ResolveForSubmit()
	require.ErrorIs(t, err, service.ErrImageTaskHandover)
	raw, err := json.Marshal(map[string]any{"data": []map[string]string{{"b64_json": base64.StdEncoding.EncodeToString(encoded.Bytes())}}})
	require.NoError(t, err)
	require.NoError(t, blueTasks.CompleteBound(ctx, task.ID, 200, raw, binding))
	binding.Release()
	blue.StopLocalStorageBackground()
	require.NoError(t, green.ReloadAfterPredecessors(ctx))
	_, err = greenTasks.ResolveForSubmit()
	require.ErrorIs(t, err, service.ErrImageTaskUnavailable, "the preceding worker filled the shared capacity")
	view, err := greenTasks.Get(ctx, owner, task.ID)
	require.NoError(t, err)
	require.Equal(t, service.ImageTaskStatusCompleted, view.Status)
	link, err := url.Parse(view.ImageURL)
	require.NoError(t, err)
	download, err := greenTasks.OpenLocalResult(ctx, task.ID, "0", link.Query().Get("token"))
	require.NoError(t, err)
	actual, err := io.ReadAll(download.Reader)
	require.NoError(t, err)
	require.NoError(t, download.Reader.Close())
	require.Equal(t, encoded.Bytes(), actual)
}
