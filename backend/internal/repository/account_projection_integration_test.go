//go:build integration && !red_old

package repository

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (s *GroupRepoSuite) TestPlazaSharedPoolProjection() {
	public, id := s.plazaAccountFixture()
	shared, _, err := s.repo.ListPlazaModelsWithSharedPool(s.ctx, []int64{public.ID}, []string{service.PlatformAnthropic})
	s.Require().NoError(err)
	s.Require().NotEmpty(shared[0])
	s.Require().Len(shared[public.ID], 1)
	s.Require().Equal(id, shared[public.ID][0].ID)
}

func (s *GroupRepoSuite) TestAssistantUsesCustomerRateWithoutChangingTheNormalGroup() {
	customer := mustCreateUser(s.T(), s.tx.Client(), &service.User{})
	g := &service.Group{Name: "assistant-rate", Platform: service.PlatformOpenAI, RateMultiplier: 4, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard}
	s.Require().NoError(s.repo.Create(s.ctx, g))
	_, err := s.tx.ExecContext(s.ctx, `INSERT INTO user_group_rate_multipliers(user_id,group_id,rate_multiplier) VALUES ($1,$2,1)`, customer.ID, g.ID)
	s.Require().NoError(err)
	projected, err := s.repo.ListActiveForAssistant(s.ctx, customer.ID)
	s.Require().NoError(err)
	for _, row := range projected {
		if row.ID == g.ID {
			s.Require().Equal(1.0, row.RateMultiplier)
			fresh, err := s.repo.GetByID(s.ctx, g.ID)
			s.Require().NoError(err)
			s.Require().Equal(4.0, fresh.RateMultiplier)
			return
		}
	}
	s.Fail("missing eligible group")
}

func (s *APIKeyRepoSuite) TestAssistantAppIsStoredOnCreationAndReturnedInTheExistingList() {
	owner := s.mustCreateUser("handoff@example.test")
	for _, purpose := range []string{"codex", "image"} {
		record := &service.APIKey{UserID: owner.ID, Key: "assistant-fixture-" + purpose, Name: "same name", Status: service.StatusActive, AssistantApp: purpose}
		s.Require().NoError(s.repo.Create(s.ctx, record))
	}
	rows, _, err := s.repo.ListByUserID(s.ctx, owner.ID, pagination.PaginationParams{Page: 1, PageSize: 10}, service.APIKeyListFilters{})
	s.Require().NoError(err)
	s.Require().Len(rows, 2)
	s.Require().ElementsMatch([]string{"codex", "image"}, []string{rows[0].AssistantApp, rows[1].AssistantApp})
}

func (s *UserRepoSuite) TestDeductRefundBalanceRequiresFullBalanceUnlessForced() {
	user := s.mustCreateUser(&service.User{Email: "refund-balance@test.com", Balance: 25})
	deducted, err := s.repo.DeductRefundBalance(s.ctx, user.ID, 100, false)
	s.Require().NoError(err)
	s.Require().Zero(deducted)
	got, err := s.repo.GetByID(s.ctx, user.ID)
	s.Require().NoError(err)
	s.Require().Equal(25.0, got.Balance)

	deducted, err = s.repo.DeductRefundBalance(s.ctx, user.ID, 100, true)
	s.Require().NoError(err)
	s.Require().Equal(25.0, deducted)
	got, err = s.repo.GetByID(s.ctx, user.ID)
	s.Require().NoError(err)
	s.Require().Zero(got.Balance)
}
