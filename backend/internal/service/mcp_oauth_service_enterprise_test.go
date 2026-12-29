//go:build unit && !red_old

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEnterpriseMCPPrincipalFollowsAccountConversion(t *testing.T) {
	f := newMCPOAuthFixture(t)
	tokens := f.tokens(t)
	f.u.user.EnterpriseID = f.u.user.ID
	f.u.user.EnterpriseRole = EnterpriseOwner
	principal, err := f.s.Authenticate(context.Background(), tokens.AccessToken)
	require.NoError(t, err)
	require.Equal(t, f.u.user.ID, principal.EnterpriseID)
	require.Equal(t, EnterpriseOwner, principal.EnterpriseRole)
}
