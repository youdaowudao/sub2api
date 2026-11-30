//go:build integration && !red_old

package repository

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (s *AccountRepoSuite) TestAccountFullAccessBindsExistingGroupsNormally() {
	g1 := mustCreateGroup(s.T(), s.client, &service.Group{Name: "account-full-g1"})
	g2 := mustCreateGroup(s.T(), s.client, &service.Group{Name: "account-full-g2"})
	account := mustCreateAccount(s.T(), s.client, &service.Account{Name: "account-full-fixture"})
	mustBindAccountToGroup(s.T(), s.client, account.ID, g1.ID, 1)

	ctx := adminaccess.WithPrincipal(s.ctx, &adminaccess.Principal{Policy: adminaccess.Policy{AccountFullAccess: true}})
	ctx = adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(ctx))
	s.Require().NoError(s.repo.BindGroups(ctx, account.ID, []int64{g2.ID}))
	groups, err := s.repo.GetGroups(s.ctx, account.ID)
	s.Require().NoError(err)
	s.Require().Len(groups, 1)
	s.Require().Equal(g2.ID, groups[0].ID)
}
