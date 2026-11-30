//go:build integration

package repository

import (
	"context"
	"fmt"
	"testing"

	"github.com/Wei-Shaw/sub2api/ent/apikey"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// The original repository entry must reject a late binding even though the
// foreign key still points to a physical (soft-deleted) group row.
func TestAPIKeyBindingRejectsSoftDeletedGroup(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	user := mustCreateUser(t, client, &service.User{})
	group := mustCreateGroup(t, client, &service.Group{Name: fmt.Sprintf("test-late-binding-%d", user.ID), Platform: service.PlatformOpenAI, RateMultiplier: 1})
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM users WHERE id=$1", user.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM groups WHERE id=$1", group.ID)
	})
	repo := newAPIKeyRepositoryWithSQL(client, integrationDB)
	_, err := newGroupRepositoryWithSQL(client, integrationDB).DeleteCascade(ctx, group.ID)
	require.NoError(t, err)
	key := &service.APIKey{UserID: user.ID, GroupID: &group.ID, Key: "test-late-group-binding-" + user.Email, Name: "late binding", Status: service.StatusActive}
	err = repo.Create(ctx, key)
	require.ErrorIs(t, err, service.ErrGroupNotFound)
	count, err := client.APIKey.Query().Where(apikey.UserIDEQ(user.ID)).Count(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
}
