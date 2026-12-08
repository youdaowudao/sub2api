//go:build integration && !red_old

package repository

import (
	"context"
	"database/sql"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	dbaccount "github.com/Wei-Shaw/sub2api/ent/account"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func (s *AccountRepoSuite) TestAccountFullAccessBindsExistingGroupsNormally() {
	granted := mustCreateGroup(s.T(), s.client, &service.Group{Name: "account-full-granted"})
	other := mustCreateGroup(s.T(), s.client, &service.Group{Name: "account-full-other"})
	account := mustCreateAccount(s.T(), s.client, &service.Account{Name: "account-full-shared"})
	mustBindAccountToGroup(s.T(), s.client, account.ID, granted.ID, 1)
	mustBindAccountToGroup(s.T(), s.client, account.ID, other.ID, 19)

	ctx := adminaccess.WithPrincipal(s.ctx, &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{
		Permissions: []string{"accounts.full"}, GroupIDs: []int64{granted.ID}, AccountTypes: []string{account.Type}, Platforms: []string{account.Platform},
	}}}})
	ctx = adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(ctx))
	input := adminaccess.Account{ID: account.ID, Type: account.Type, Platform: account.Platform, GroupIDs: []int64{granted.ID, other.ID}}
	s.Require().NoError(s.repo.BindGroups(service.WithStandardAccountBinding(ctx, input, ""), account.ID, nil))
	updated, err := s.repo.GetByID(s.ctx, account.ID)
	s.Require().NoError(err)
	s.Require().Equal([]int64{other.ID}, updated.GroupIDs)
	s.Require().Len(updated.AccountGroups, 1)
	s.Require().Equal(19, updated.AccountGroups[0].Priority)
	s.Require().ErrorIs(service.StandardAccountAccess(ctx, updated), service.ErrAccountNotFound)
}

func (s *AccountRepoSuite) TestAccountFullAccessScopeAppliesBeforeCountAndMetricSort() {
	granted := mustCreateGroup(s.T(), s.client, &service.Group{Name: "metric-granted"})
	other := mustCreateGroup(s.T(), s.client, &service.Group{Name: "metric-other"})
	shared := mustCreateAccount(s.T(), s.client, &service.Account{Name: "metric-shared", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey})
	outside := mustCreateAccount(s.T(), s.client, &service.Account{Name: "metric-outside", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey})
	wrongType := mustCreateAccount(s.T(), s.client, &service.Account{Name: "metric-other-type", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth})
	mustBindAccountToGroup(s.T(), s.client, shared.ID, granted.ID, 1)
	mustBindAccountToGroup(s.T(), s.client, shared.ID, other.ID, 1)
	mustBindAccountToGroup(s.T(), s.client, outside.ID, other.ID, 1)
	mustBindAccountToGroup(s.T(), s.client, wrongType.ID, granted.ID, 1)

	ctx := adminaccess.WithPrincipal(s.ctx, &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{
		Permissions: []string{"accounts.full"}, GroupIDs: []int64{granted.ID}, AccountTypes: []string{shared.Type}, Platforms: []string{shared.Platform},
	}}}})
	ctx = adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(ctx))
	params := pagination.PaginationParams{Page: 1, PageSize: 1}
	accounts, page, err := s.repo.ListWithFilters(ctx, params, "", "", "", "", 0, "")
	s.Require().NoError(err)
	s.Require().Equal(int64(1), page.Total)
	s.Require().Len(accounts, 1)
	s.Require().Equal(shared.ID, accounts[0].ID)

	params.SortBy = "today_requests"
	for _, tc := range []struct{ group, locate int64 }{{}, {group: other.ID}, {locate: outside.ID}} {
		result, err := s.repo.ListWithMetricSort(ctx, params, "", "", "", "", tc.group, "", tc.locate, time.Now().Add(-time.Hour), time.Now())
		s.Require().NoError(err)
		if tc.group == 0 && tc.locate == 0 {
			s.Require().Equal(int64(1), result.Total)
			s.Require().Len(result.Accounts, 1)
			s.Require().Equal(shared.ID, result.Accounts[0].ID)
		} else {
			s.Require().Zero(result.Total)
			s.Require().Empty(result.Accounts)
		}
	}
}

func (s *AccountRepoSuite) TestAccountFullAccessFailedGroupBindingDoesNotCreateUngroupedAccount() {
	ctx := adminaccess.WithPrincipal(s.ctx, &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{
		Permissions: []string{"accounts.full"}, AllGroups: true, AccountTypes: []string{service.AccountTypeAPIKey},
	}}}})
	ctx = adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(ctx))
	admin := service.NewAdminService(nil, nil, nil, s.repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	const name = "must-not-persist-without-group"
	_, err := admin.CreateAccount(ctx, &service.CreateAccountInput{
		Name: name, Type: service.AccountTypeAPIKey, Platform: service.PlatformOpenAI,
		GroupIDs: []int64{9223372036854775807}, SkipMixedChannelCheck: true,
	})
	s.Require().Error(err)
	exists, err := s.client.Account.Query().Where(dbaccount.NameEQ(name)).Exist(s.ctx)
	s.Require().NoError(err)
	s.Require().False(exists)
}

func (s *AccountRepoSuite) TestStandardUsageRefreshRequiresScopeForAllCredentialGroupMembers() {
	granted := mustCreateGroup(s.T(), s.client, &service.Group{Name: "usage-granted"})
	other := mustCreateGroup(s.T(), s.client, &service.Group{Name: "usage-other"})
	ctx := adminaccess.WithPrincipal(s.ctx, &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{
		Permissions: []string{"accounts.full"}, GroupIDs: []int64{granted.ID}, AccountTypes: []string{service.AccountTypeAPIKey},
	}}}})
	ctx = adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(ctx))

	for _, tc := range []struct{ name, baseURL string }{
		{"ollama", "https://ollama.com/v1"}, {"opencode", "https://opencode.ai/zen/go/v1"},
	} {
		anchor := mustCreateAccount(s.T(), s.client, &service.Account{
			Name: tc.name + "-anchor", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
			Credentials: map[string]any{"api_key": tc.name + "-synthetic", "base_url": tc.baseURL},
		})
		mustBindAccountToGroup(s.T(), s.client, anchor.ID, granted.ID, 1)
		s.Require().NoError(s.repo.AuthorizeStandardUsageGroup(ctx, anchor))
		sibling := mustCreateAccount(s.T(), s.client, &service.Account{
			Name: tc.name + "-sibling", Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey,
			Credentials: map[string]any{"api_key": tc.name + "-synthetic", "base_url": tc.baseURL},
		})
		mustBindAccountToGroup(s.T(), s.client, sibling.ID, other.ID, 1)
		s.Require().ErrorIs(s.repo.AuthorizeStandardUsageGroup(ctx, anchor), service.ErrAccountNotFound)
		mustBindAccountToGroup(s.T(), s.client, sibling.ID, granted.ID, 1)
		s.Require().NoError(s.repo.AuthorizeStandardUsageGroup(ctx, anchor))
	}
}

func (s *AccountRepoSuite) TestAccountFullAccessNewBindingUsesChangedAccountType() {
	original := mustCreateGroup(s.T(), s.client, &service.Group{Name: "type-original"})
	added := mustCreateGroup(s.T(), s.client, &service.Group{Name: "type-added"})
	other := mustCreateGroup(s.T(), s.client, &service.Group{Name: "type-other"})
	account := mustCreateAccount(s.T(), s.client, &service.Account{
		Name: "scoped-type-change", Type: service.AccountTypeAPIKey, Platform: service.PlatformAnthropic,
	})
	mustBindAccountToGroup(s.T(), s.client, account.ID, original.ID, 1)
	mustBindAccountToGroup(s.T(), s.client, account.ID, other.ID, 19)
	ctx := adminaccess.WithPrincipal(s.ctx, &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{
		{Permissions: []string{"accounts.full"}, GroupIDs: []int64{original.ID}, AccountTypes: []string{service.AccountTypeAPIKey}, Platforms: []string{account.Platform}},
		{Permissions: []string{"accounts.full"}, GroupIDs: []int64{original.ID, added.ID}, AccountTypes: []string{service.AccountTypeOAuth}, Platforms: []string{account.Platform}},
	}}})
	ctx = adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(ctx))
	groups := &groupRepository{client: s.client, sql: s.repo.sql}
	admin := service.NewAdminService(nil, nil, groups, s.repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	groupIDs := []int64{original.ID, added.ID}
	updated, err := admin.UpdateAccount(ctx, account.ID, &service.UpdateAccountInput{
		Type: service.AccountTypeOAuth, GroupIDs: &groupIDs, SkipMixedChannelCheck: true,
	})
	s.Require().NoError(err)
	s.Require().Equal(service.AccountTypeOAuth, updated.Type)
	s.Require().ElementsMatch([]int64{original.ID, added.ID, other.ID}, updated.GroupIDs)
	for _, binding := range updated.AccountGroups {
		if binding.GroupID == other.ID {
			s.Require().Equal(19, binding.Priority)
		}
	}
}

func (s *AccountRepoSuite) TestAccountFullAccessLastGroupRemovalQueuesOneSchedulerUpdate() {
	group := mustCreateGroup(s.T(), s.client, &service.Group{Name: "last-scope-group"})
	account := mustCreateAccount(s.T(), s.client, &service.Account{Name: "last-scope-account"})
	mustBindAccountToGroup(s.T(), s.client, account.ID, group.ID, 1)
	ctx := adminaccess.WithPrincipal(s.ctx, &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{
		Permissions: []string{"accounts.full"}, GroupIDs: []int64{group.ID}, AccountTypes: []string{account.Type},
	}}}})
	ctx = adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(ctx))
	input := adminaccess.Account{ID: account.ID, Type: account.Type, Platform: account.Platform, GroupIDs: []int64{group.ID}}
	s.Require().NoError(s.repo.BindGroups(service.WithStandardAccountBinding(ctx, input, ""), account.ID, nil))
	s.Require().NoError(s.repo.BindGroups(service.WithStandardAccountBinding(ctx, input, ""), account.ID, nil)) // An already-cleared target must not queue another event.
	persisted, err := s.repo.GetByID(s.ctx, account.ID)
	s.Require().NoError(err)
	s.Require().Empty(persisted.GroupIDs)
	var count, expected int
	err = scanSingleRow(s.ctx, s.repo.sql, `
		SELECT COUNT(*), COUNT(*) FILTER (WHERE payload->'refresh_ungrouped' = 'true'::jsonb AND payload->'group_ids' = jsonb_build_array($3::bigint))
		FROM scheduler_outbox WHERE event_type = $1 AND account_id = $2
	`, []any{service.SchedulerOutboxEventAccountGroupsChanged, account.ID, group.ID}, &count, &expected)
	s.Require().NoError(err)
	s.Require().Equal(1, count)
	s.Require().Equal(1, expected)
}

type standardUnbindPublicationGate struct {
	sqlExecutor
	beforeFirst chan struct{}
	resumeFirst chan struct{}
	writes      atomic.Uint32
}

func (g *standardUnbindPublicationGate) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if len(args) > 0 && args[0] == service.SchedulerOutboxEventAccountGroupsChanged && g.writes.Add(1) == 1 {
		close(g.beforeFirst)
		select {
		case <-g.resumeFirst:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return g.sqlExecutor.ExecContext(ctx, query, args...)
}

func TestStandardAccountUnbindCommitsBeforePublishing(t *testing.T) {
	client := testEntClient(t)
	left := mustCreateGroup(t, client, &service.Group{Name: "scoped-unbind-left"})
	right := mustCreateGroup(t, client, &service.Group{Name: "scoped-unbind-right"})
	account := mustCreateAccount(t, client, &service.Account{Name: "scoped-unbind-concurrent"})
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM scheduler_outbox WHERE account_id = $1", account.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM account_groups WHERE account_id = $1", account.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM accounts WHERE id = $1", account.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM groups WHERE id IN ($1, $2)", left.ID, right.ID)
	})
	mustBindAccountToGroup(t, client, account.ID, left.ID, 1)
	mustBindAccountToGroup(t, client, account.ID, right.ID, 1)
	gate := &standardUnbindPublicationGate{
		sqlExecutor: integrationDB, beforeFirst: make(chan struct{}), resumeFirst: make(chan struct{}),
	}
	repo := newAccountRepositoryWithSQL(client, gate, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(gate.resumeFirst) }) }

	unbind := func(group int64) error {
		scope := adminaccess.WithPrincipal(ctx, &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{
			Permissions: []string{"accounts.full"}, GroupIDs: []int64{group}, AccountTypes: []string{account.Type},
		}}}})
		scope = adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(scope))
		resource := adminaccess.Account{ID: account.ID, Type: account.Type, Platform: account.Platform, GroupIDs: []int64{left.ID, right.ID}}
		return repo.BindGroups(service.WithStandardAccountBinding(scope, resource, ""), account.ID, nil)
	}
	first := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		first <- unbind(left.ID)
	}()
	defer func() {
		release()
		<-done
	}()
	select {
	case <-gate.beforeFirst:
	case err := <-first:
		t.Fatalf("first unbind reached completion without post-commit publication: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	afterFirst, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	require.Equal(t, []int64{right.ID}, afterFirst.GroupIDs)
	require.NoError(t, unbind(right.ID))
	afterSecond, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	require.Empty(t, afterSecond.GroupIDs)
	var visible int
	require.NoError(t, scanSingleRow(ctx, integrationDB, `
		SELECT COUNT(*) FROM scheduler_outbox
		WHERE account_id=$1 AND event_type=$2 AND payload->'refresh_ungrouped'='true'::jsonb
	`, []any{account.ID, service.SchedulerOutboxEventAccountGroupsChanged}, &visible))
	require.Equal(t, 1, visible, "the first visible event already follows both committed changes")
	release()
	require.NoError(t, <-first)
	require.EqualValues(t, 2, gate.writes.Load())
}

func (s *AccountRepoSuite) TestStandardCRSPreviewReadsActualIdentityAndLinkedScope() {
	granted := mustCreateGroup(s.T(), s.client, &service.Group{Name: "crs-granted", Platform: service.PlatformOpenAI})
	other := mustCreateGroup(s.T(), s.client, &service.Group{Name: "crs-outside", Platform: service.PlatformOpenAI})
	parent := mustCreateAccount(s.T(), s.client, &service.Account{
		Name: "crs-parent", Platform: service.PlatformOpenAI, Extra: map[string]any{"crs_account_id": "parent-map"},
	})
	shadow := mustCreateAccount(s.T(), s.client, &service.Account{Name: "crs-scope-shadow", Platform: service.PlatformOpenAI})
	s.Require().NoError(s.client.Account.UpdateOneID(shadow.ID).SetParentAccountID(parent.ID).SetQuotaDimension(dbaccount.QuotaDimensionSpark).Exec(s.ctx))
	mustBindAccountToGroup(s.T(), s.client, parent.ID, granted.ID, 1)
	mustBindAccountToGroup(s.T(), s.client, shadow.ID, other.ID, 1)
	for _, name := range []string{"crs-duplicate-one", "crs-duplicate-two"} {
		mustCreateAccount(s.T(), s.client, &service.Account{
			Name: name, Platform: service.PlatformOpenAI, Extra: map[string]any{"crs_account_id": "duplicate-map"},
		})
	}
	ctx := adminaccess.WithPrincipal(s.ctx, &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{
		Permissions: []string{"accounts.full"}, GroupIDs: []int64{granted.ID}, AccountTypes: []string{service.AccountTypeOAuth},
	}}}})
	ctx = adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(ctx))
	rows, err := s.repo.ListCRSAccountAccessResources(ctx)
	s.Require().NoError(err)
	s.Require().Equal(parent.ID, rows["parent-map"].ID)
	s.Require().True(rows["parent-map"].HasUnscopedShadow)
	duplicate, matched := rows["duplicate-map"]
	s.Require().True(matched)
	s.Require().Zero(duplicate.ID)

	mustBindAccountToGroup(s.T(), s.client, shadow.ID, granted.ID, 1)
	rows, err = s.repo.ListCRSAccountAccessResources(ctx)
	s.Require().NoError(err)
	s.Require().False(rows["parent-map"].HasUnscopedShadow)
}
