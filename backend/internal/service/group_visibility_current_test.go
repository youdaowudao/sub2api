//go:build unit && !red_old

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func visiblePublicPlazaGroup(g *Group) bool { return !g.IsExclusive }

func testGroupVisibility(t *testing.T, svc *APIKeyService, subscriptions map[int64]struct{}) (map[int64]struct{}, bool, error) {
	t.Helper()
	visible, err := svc.GetUserGroupVisibility(context.Background(), 1)
	if subscriptions != nil {
		require.Equal(t, subscriptions, visible.Subscriptions)
	}
	return visible.Allowed, visible.Restricted, err
}
