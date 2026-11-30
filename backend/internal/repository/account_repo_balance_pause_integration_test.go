//go:build integration && !red_old

package repository

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestBalanceConditionalPauseConcurrentSingleWinner(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	account := mustCreateAccount(t, testEntClient(t), &service.Account{
		Name: "balance-concurrent", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{"pool_mode": true, "api_key": "fixture"},
	})
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM scheduler_outbox WHERE account_id = $1", account.ID)
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM accounts WHERE id = $1", account.ID)
	})
	repo := newAccountRepositoryWithSQL(integrationEntClient, integrationDB, nil)
	type outcome struct {
		applied bool
		err     error
		until   time.Time
		reason  string
	}
	const requests = 8
	start := make(chan struct{})
	results := make(chan outcome, requests)
	for i := 0; i < requests; i++ {
		go func(i int) {
			<-start
			until := time.Now().Add(10 * time.Minute).UTC().Truncate(time.Second)
			reason := fmt.Sprintf("concurrent-%d", i)
			applied, err := repo.SetBalanceTempUnschedulableIfEligible(ctx, account, until, reason)
			results <- outcome{applied: applied, err: err, until: until, reason: reason}
		}(i)
	}
	close(start)
	var winners []outcome
	for i := 0; i < requests; i++ {
		result := <-results
		require.NoError(t, result.err)
		if result.applied {
			winners = append(winners, result)
		}
	}
	require.Len(t, winners, 1)
	got, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	require.Equal(t, winners[0].reason, got.TempUnschedulableReason)
	require.NotNil(t, got.TempUnschedulableUntil)
	require.WithinDuration(t, winners[0].until, *got.TempUnschedulableUntil, time.Second)
	var outboxes int
	require.NoError(t, scanSingleRow(ctx, integrationDB, "SELECT COUNT(*) FROM scheduler_outbox WHERE account_id = $1", []any{account.ID}, &outboxes))
	require.Equal(t, 1, outboxes)
}

func (s *AccountRepoSuite) TestBalancePausePreservesOtherStatesAndExpiresAcrossGroups() {
	account := mustCreateAccount(s.T(), s.client, &service.Account{
		Name: "balance-expiry", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{"pool_mode": true, "api_key": "fixture"},
	})
	other := mustCreateAccount(s.T(), s.client, &service.Account{Name: "balance-other", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey})
	groups := []*service.Group{
		mustCreateGroup(s.T(), s.client, &service.Group{Name: "balance-group-1", Platform: service.PlatformOpenAI}),
		mustCreateGroup(s.T(), s.client, &service.Group{Name: "balance-group-2", Platform: service.PlatformOpenAI}),
	}
	for _, g := range groups {
		mustBindAccountToGroup(s.T(), s.client, account.ID, g.ID, 1)
		mustBindAccountToGroup(s.T(), s.client, other.ID, g.ID, 1)
	}
	cache := &schedulerCacheRecorder{}
	s.repo.schedulerCache = cache
	now := time.Now()
	until := now.Add(10 * time.Minute)
	applied, err := s.repo.SetBalanceTempUnschedulableIfEligible(s.ctx, account, until, "balance")
	s.Require().NoError(err)
	s.Require().True(applied)
	s.Require().Len(cache.setAccounts, 1)
	s.Require().Equal("balance", cache.setAccounts[0].TempUnschedulableReason)
	got, err := s.repo.GetByID(s.ctx, account.ID)
	s.Require().NoError(err)
	s.Require().False(got.IsSchedulable())
	s.Require().Equal(service.StatusActive, got.Status)
	s.Require().True(got.Schedulable)
	s.Require().Nil(got.RateLimitResetAt)
	s.Require().Nil(got.OverloadUntil)
	s.Require().Empty(got.ErrorMessage)
	for _, g := range groups {
		selected, err := s.repo.ListSchedulableByGroupID(s.ctx, g.ID)
		s.Require().NoError(err)
		s.Require().Len(selected, 1)
		s.Require().Equal(other.ID, selected[0].ID)
	}
	// Either shorter or longer winning cooldowns must retain their reason,
	// even for stale snapshots which do not know about those states.
	applied, err = s.repo.SetBalanceTempUnschedulableIfEligible(s.ctx, account, until.Add(time.Minute), "duplicate")
	s.Require().NoError(err)
	s.Require().False(applied)
	s.Require().Len(cache.setAccounts, 1)

	_, err = s.client.Account.UpdateOneID(account.ID).
		SetTempUnschedulableUntil(now.Add(-time.Minute)).Save(s.ctx)
	s.Require().NoError(err)
	for _, g := range groups {
		selected, err := s.repo.ListSchedulableByGroupID(s.ctx, g.ID)
		s.Require().NoError(err)
		s.Require().Len(selected, 2, "expiry restores the account to the ordinary selection path")
	}
	applied, err = s.repo.SetBalanceTempUnschedulableIfEligible(s.ctx, account, until, "still exhausted")
	s.Require().NoError(err)
	s.Require().True(applied)
	s.Require().Len(cache.setAccounts, 2)
	s.Require().Equal("still exhausted", cache.setAccounts[1].TempUnschedulableReason)
}

func (s *AccountRepoSuite) TestBalancePauseRejectsStaleAndIneligibleAccountSnapshots() {
	for _, tt := range []struct {
		name string
		sql  string
		args []any
	}{
		{"short existing rule", "UPDATE accounts SET temp_unschedulable_until=NOW()+INTERVAL '1 minute', temp_unschedulable_reason='manual' WHERE id=$1", nil},
		{"long existing rule", "UPDATE accounts SET temp_unschedulable_until=NOW()+INTERVAL '1 hour', temp_unschedulable_reason='manual' WHERE id=$1", nil},
		{"unschedulable", "UPDATE accounts SET schedulable=FALSE WHERE id=$1", nil},
		{"inactive", "UPDATE accounts SET status=$2 WHERE id=$1", []any{service.StatusError}},
		{"changed platform", "UPDATE accounts SET platform=$2 WHERE id=$1", []any{service.PlatformGemini}},
		{"changed type", "UPDATE accounts SET type=$2 WHERE id=$1", []any{service.AccountTypeOAuth}},
		{"changed credentials", "UPDATE accounts SET credentials=$2::jsonb WHERE id=$1", []any{`{"pool_mode":true,"api_key":"new-fixture"}`}},
		{"deleted", "UPDATE accounts SET deleted_at=NOW() WHERE id=$1", nil},
	} {
		s.Run(tt.name, func() {
			account := mustCreateAccount(s.T(), s.client, &service.Account{
				Name: "balance-stale-" + tt.name, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
				Credentials: map[string]any{"pool_mode": true, "api_key": "fixture"},
			})
			_, err := s.repo.sql.ExecContext(s.ctx, tt.sql, append([]any{account.ID}, tt.args...)...)
			s.Require().NoError(err)
			cache := &schedulerCacheRecorder{}
			s.repo.schedulerCache = cache
			applied, err := s.repo.SetBalanceTempUnschedulableIfEligible(s.ctx, account, time.Now().Add(10*time.Minute), "balance")
			s.Require().NoError(err)
			s.Require().False(applied)
			s.Require().Empty(cache.setAccounts)
			var outboxes int
			s.Require().NoError(scanSingleRow(s.ctx, s.repo.sql, "SELECT COUNT(*) FROM scheduler_outbox WHERE account_id = $1", []any{account.ID}, &outboxes))
			s.Require().Zero(outboxes)
			var reason string
			s.Require().NoError(scanSingleRow(s.ctx, s.repo.sql, "SELECT COALESCE(temp_unschedulable_reason, '') FROM accounts WHERE id = $1", []any{account.ID}, &reason))
			s.Require().NotEqual("balance", reason)
		})
	}
}
