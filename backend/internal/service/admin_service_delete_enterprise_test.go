//go:build unit && !red_old

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAdminService_EnterpriseOwnerGuard(t *testing.T) {
	repo := &userRepoStub{user: &User{ID: 7, Role: RoleUser, EnterpriseID: 7, EnterpriseRole: EnterpriseOwner}}
	svc := &adminServiceImpl{userRepo: repo}
	ctx := context.Background()
	require.ErrorContains(t, svc.DeleteUser(ctx, 7), "整家公司停用")
	require.Empty(t, repo.deletedIDs)
	_, err := svc.UpdateUser(ctx, 7, &UpdateUserInput{Status: StatusDisabled})
	require.ErrorContains(t, err, "整家公司停用")
	require.Empty(t, repo.deletedIDs)
}
