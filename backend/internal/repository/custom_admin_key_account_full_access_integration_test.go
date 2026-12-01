//go:build integration && !red_old

package repository

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// Use the project's CI integration database, not the optional
// SCOPED_ADMIN_TEST_DSN tests, to exercise the real RETURNING/scan path.
func TestAccountFullAccessPolicyUpdatePreservesAuditBeforeValue(t *testing.T) {
	ctx := context.Background()
	user := mustCreateUser(t, testEntClient(t), &service.User{Role: service.RoleAdmin})
	settings := service.NewSettingService(nil, nil)
	settings.SetScopedAdminKeyRepository(NewScopedAdminKeyRepository(integrationDB))
	input := service.ScopedAdminKeyInput{
		Name: "account-full-access-fixture", Enabled: true, ConfirmAccountFullAccess: true,
		Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"accounts.full"}, AllGroups: true, IncludeUngrouped: true, AccountTypes: []string{"oauth", "setup-token", "apikey", "upstream", "bedrock", "service_account"}}}},
	}
	key, item, err := settings.CreateScopedAdminKey(ctx, input, user.ID)
	require.NoError(t, err)
	id := item.ID
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(context.Background(), "DELETE FROM scoped_admin_api_keys WHERE id=$1", id)
		require.NoError(t, err)
	})
	require.True(t, item.Policy.HasAccountFullScope())
	require.False(t, item.ConfirmAccountFullAccess)
	input.ConfirmAccountFullAccess = false
	input.Policy.Rules = nil
	input.ClientExpectedUpdatedAt = &item.UpdatedAt
	item, err = settings.UpdateScopedAdminKey(ctx, id, input)
	require.NoError(t, err)
	require.True(t, item.PreviousAccountFullAccess, "RETURNING must preserve the effective previous policy for audit")
	require.False(t, item.Policy.HasAccountFullScope())
	authenticated, err := settings.AuthenticateScopedAdminKey(ctx, key, "192.0.2.1")
	require.NoError(t, err)
	require.False(t, authenticated.Policy.HasAccountFullScope())
	require.False(t, authenticated.PreviousAccountFullAccess, "audit-only before value must not be persisted")
}
