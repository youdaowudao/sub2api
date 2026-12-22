//go:build integration && !red_old

package repository

import "github.com/Wei-Shaw/sub2api/internal/service"

func (s *GroupRepoSuite) TestImage8KPriceLifecycle() {
	paid, free := 0.3402, 0.0
	group := &service.Group{
		Name: "image-8k-tier", Platform: service.PlatformGemini,
		Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard,
		RateMultiplier: 1, ImagePrice8K: &paid,
	}
	s.Require().NoError(s.repo.Create(s.ctx, group))
	got, err := s.repo.GetByIDLite(s.ctx, group.ID)
	s.Require().NoError(err)
	s.Require().Equal(&paid, got.ImagePrice8K)

	duplicate := *group
	duplicate.ID = 0
	duplicate.Name = "image-8k-tier-copy"
	s.Require().NoError(s.repo.CreateFromSource(s.ctx, &duplicate, group.ID))
	got, err = s.repo.GetByID(s.ctx, duplicate.ID)
	s.Require().NoError(err)
	s.Require().Equal(&paid, got.ImagePrice8K)

	for _, price := range []*float64{&free, nil} {
		group.ImagePrice8K = price
		s.Require().NoError(s.repo.Update(s.ctx, group))
		got, err := s.repo.GetByIDLite(s.ctx, group.ID)
		s.Require().NoError(err)
		s.Require().Equal(price, got.ImagePrice8K)
	}
}
