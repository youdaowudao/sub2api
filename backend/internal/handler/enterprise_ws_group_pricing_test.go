//go:build !red_old

package handler

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestEnterpriseTurnRestrictions(t *testing.T) {
	conn, latestWith := wsBillingKeyFixture()
	t.Run("enterprise restrictions survive a group change", func(t *testing.T) {
		enterprise := *conn
		enterprise.User = &service.User{ID: 9, EnterpriseID: 9, Concurrency: 50}
		got := refreshOpenAIWSTurnBillingAPIKey(context.Background(), wsTurnAPIKeyLookupFunc(func(context.Context, string) (*service.APIKey, error) {
			return latestWith(func(k *service.APIKey) {
				k.GroupID = nil
				k.User.EnterpriseID = 9
				k.User.EnterpriseAPIRestricted = true
				k.User.Concurrency = 0
			}), nil
		}), &enterprise)
		require.True(t, got.User.EnterpriseAPIRestricted)
		require.True(t, got.User.HasNoEnterpriseSlots())
		require.Same(t, enterprise.Group, got.Group)
		require.False(t, enterprise.User.EnterpriseAPIRestricted)
	})
}
