//go:build !red_old

package dto

import (
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAdminUserEnterpriseGroupAccess(t *testing.T) {
	user := &service.User{ID: 42, EnterpriseID: 8, EnterpriseRole: service.EnterpriseMember,
		AllowedGroups: []int64{1}, EnterpriseKeyAccess: &service.EnterpriseKeyAccess{
			CompanyGroups: []int64{3}, MemberGroups: []int64{}, Restricted: true,
		}}
	admin, err := json.Marshal(UserFromServiceAdmin(user))
	require.NoError(t, err)
	require.Contains(t, string(admin), `"allowed_groups":[1]`)
	require.Contains(t, string(admin), `"member_groups":[]`)
	require.Contains(t, string(admin), `"company_groups":[3]`)
	require.Contains(t, string(admin), `"restricted":true`)
	ordinary, err := json.Marshal(UserFromService(user))
	require.NoError(t, err)
	require.NotContains(t, string(ordinary), "enterprise_group_access")
}
