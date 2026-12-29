//go:build unit && !red_old

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEnterpriseProfileKeepsPersonalEditing(t *testing.T) {
	for _, role := range []string{EnterpriseAdmin, EnterpriseMember} {
		repo := &mockUserRepo{getByIDUser: &User{ID: 8, EnterpriseID: 7, EnterpriseRole: role}}
		svc := NewUserService(repo, nil, nil, nil)
		name := "new-name"
		updated, err := svc.UpdateProfile(context.Background(), 8, UpdateProfileRequest{Username: &name})
		require.NoError(t, err)
		require.Equal(t, name, updated.Username)
		enabled := true
		updated, err = svc.UpdateProfile(context.Background(), 8, UpdateProfileRequest{BalanceNotifyEnabled: &enabled})
		require.NoError(t, err)
		require.True(t, updated.BalanceNotifyEnabled)
		threshold := 50.0
		updated, err = svc.UpdateProfile(context.Background(), 8, UpdateProfileRequest{BalanceNotifyThreshold: &threshold})
		require.NoError(t, err)
		require.Equal(t, &threshold, updated.BalanceNotifyThreshold)
	}
}
