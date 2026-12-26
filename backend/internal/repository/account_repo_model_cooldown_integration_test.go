//go:build integration && !red_old

package repository

import (
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (s *AccountRepoSuite) TestSparkFallbackOnlyExtendsModelCooldown() {
	account := &service.Account{
		Name: "spark-cooldown", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
		Status: service.StatusActive, Schedulable: true, Concurrency: 1, Priority: 1,
		Credentials: map[string]any{}, Extra: map[string]any{},
	}
	s.Require().NoError(s.repo.Create(s.ctx, account))
	const scope = "gpt-5.3-codex-spark"
	now := time.Now().UTC().Truncate(time.Second)
	long := now.Add(7 * time.Hour)
	short := now.Add(time.Minute)
	s.Require().NoError(s.repo.SetModelRateLimit(s.ctx, account.ID, scope, long, "upstream"))
	check := func(want time.Time, reason string) {
		fresh, err := s.repo.GetByID(s.ctx, account.ID)
		s.Require().NoError(err)
		limits := fresh.Extra["model_rate_limits"].(map[string]any)
		current := limits[scope].(map[string]any)
		s.Require().Equal(want.Format(time.RFC3339), current["rate_limit_reset_at"])
		s.Require().Equal(reason, current["reason"])
	}
	s.Require().NoError(s.repo.SetModelRateLimitIfLater(s.ctx, account.ID, scope, short, "fallback"))
	check(long, "upstream")
	s.Require().NoError(s.repo.SetModelRateLimit(s.ctx, account.ID, scope, now.Add(-time.Minute), "expired"))
	s.Require().NoError(s.repo.SetModelRateLimitIfLater(s.ctx, account.ID, scope, short, "fallback"))
	check(short, "fallback")
}
