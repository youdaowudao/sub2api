//go:build !red_old

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

type enterpriseRedeemUser struct{ UserRepository }

func (enterpriseRedeemUser) GetByID(context.Context, int64) (*User, error) {
	return &User{ID: 7, EnterpriseID: 7, EnterpriseRole: EnterpriseOwner}, nil
}

func TestEnterpriseSubscriptionRedeem(t *testing.T) {
	groupID := int64(9)
	repo := &redeemRejectRepo{code: RedeemCode{
		ID: 1, Code: "TRIAL-001", Type: RedeemTypeSubscription, Status: StatusUnused, GroupID: &groupID,
	}}
	s := NewRedeemService(repo, enterpriseRedeemUser{}, nil, nil, nil, nil, nil, nil)
	_, err := s.Redeem(context.Background(), 7, repo.code.Code)
	require.ErrorIs(t, err, ErrEnterpriseForbidden)
	require.False(t, repo.useCalled)
	require.Equal(t, StatusUnused, repo.code.Status)
}
