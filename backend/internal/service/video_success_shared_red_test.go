//go:build unit

package service

import (
	"context"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
	"sync"
	"testing"
	"time"
)

type sharedVideoSettingsFixture struct {
	SettingRepository
	mu      sync.Mutex
	row     *Setting
	readErr error
}

func (r *sharedVideoSettingsFixture) Get(_ context.Context, key string) (*Setting, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.readErr != nil {
		return nil, r.readErr
	}
	if r.row == nil || r.row.Key != key {
		return nil, ErrSettingNotFound
	}
	copy := *r.row
	return &copy, nil
}
func (r *sharedVideoSettingsFixture) CompareAndSetVideoSuccessConfig(_ context.Context, expected *time.Time, revision time.Time, value string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if (r.row != nil) != (expected != nil) || expected != nil && !r.row.UpdatedAt.Equal(*expected) {
		return false, nil
	}
	r.row = &Setting{Key: videoSuccessSettingKey, UpdatedAt: revision, Value: value}
	return true, nil
}

func (r *sharedVideoSettingsFixture) Set(_ context.Context, key, value string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.row = &Setting{Key: key, Value: value, UpdatedAt: time.Now()}
	return nil
}

func TestSupervisedVideoSuccessSettingsVisibleToPeer(t *testing.T) {
	t.Setenv("SUB2API_WORKER", "1")
	ctx := context.Background()
	repo := &sharedVideoSettingsFixture{}
	blue, green := NewSettingService(repo, &config.Config{}), NewSettingService(repo, &config.Config{})
	_, err := green.GetVideoSuccessSource()
	require.NoError(t, err)
	require.NoError(t, blue.SaveVideoSuccessSource(ctx, VideoSuccessSource{URL: "https://stats.example.test/feed", Enabled: true, ShowCounts: true}))
	view, err := green.GetVideoSuccessSource()
	require.NoError(t, err)
	require.True(t, view.Enabled)
	require.True(t, view.ShowCounts)
	require.Equal(t, "https://stats.example.test/feed", view.URL)
	require.NoError(t, blue.SaveVideoSuccessSource(ctx, VideoSuccessSource{}))
	view, err = green.GetVideoSuccessSource()
	require.NoError(t, err)
	require.False(t, view.Enabled)
	require.False(t, view.ShowCounts)
	require.Empty(t, view.URL)
}
