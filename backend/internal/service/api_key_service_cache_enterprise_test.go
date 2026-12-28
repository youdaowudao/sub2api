//go:build unit && !red_old

package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestEnterpriseReconnectEvictsOnlyWatchedKeys(t *testing.T) {
	ctx := context.Background()
	restricted := false
	calls := 0
	repo := &authRepoStub{getByKeyForAuth: func(context.Context, string) (*APIKey, error) {
		calls++
		return &APIKey{ID: 21, UserID: 3, Status: StatusActive, User: &User{ID: 3, EnterpriseID: 3, Status: StatusActive, EnterpriseAPIRestricted: restricted}}, nil
	}}
	cfg := &config.Config{APIKeyAuth: config.APIKeyAuthCacheConfig{L1Size: 1000, L1TTLSeconds: 60}}
	svc := NewAPIKeyService(repo, nil, nil, nil, nil, &authCacheStub{}, cfg)
	first, err := svc.GetByKey(ctx, "fixture")
	require.NoError(t, err)
	svc.authCacheL1.Wait()
	changed, unwatch := svc.WatchEnterpriseKey(first)
	defer unwatch()
	restricted = true
	svc.authSubscriptionReady()
	require.Equal(t, 1, calls)
	select {
	case <-changed:
	default:
		t.Fatal("reconnect did not notify the active connection")
	}
	latest, err := svc.GetByKey(ctx, "fixture")
	require.NoError(t, err)
	require.True(t, latest.User.EnterpriseAPIRestricted)
	require.Equal(t, 2, calls)
}
