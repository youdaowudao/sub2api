//go:build integration && !red_old

package repository

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type enterpriseSettingsFixture struct{ service.SettingRepository }

type enterpriseUpstream struct {
	calls int
}

func (u *enterpriseUpstream) Do(_ *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	u.calls++
	const body = `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-4.5","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":12000000,"output_tokens":0}}`
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func (u *enterpriseUpstream) DoWithTLS(req *http.Request, proxy string, id int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxy, id, concurrency)
}

func (enterpriseSettingsFixture) GetMultiple(_ context.Context, _ []string) (map[string]string, error) {
	return map[string]string{
		service.SettingKeyRegistrationEnabled: "true", service.SettingKeyRegistrationRepeatIPVerifyEnabled: "false", service.SettingKeyRegistrationOverseasVerifyEnabled: "false",
		service.SettingKeyAuthSourceDefaultLinuxDoGrantOnFirstBind: "true", service.SettingKeyAuthSourceDefaultLinuxDoBalance: "10",
	}, nil
}

func (enterpriseSettingsFixture) GetValue(_ context.Context, key string) (string, error) {
	if key == service.SettingKeyDefaultPlatformQuotas {
		return `{"openai":{"weekly":12.34}}`, nil
	}
	if key == service.SettingKeyDefaultBalance {
		return "120", nil
	}
	return "", service.ErrSettingNotFound
}

func TestEnterpriseEnrollmentAndPermissions(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	repo := newUserRepositoryWithSQL(client, integrationDB)
	configData := &config.Config{JWT: config.JWTConfig{Secret: "enterprise-test-only-fixture", ExpireHour: 1}}
	settings := service.NewSettingService(enterpriseSettingsFixture{}, configData)
	quota := NewUserPlatformQuotaServiceAdapter(NewUserPlatformQuotaRepository(client))
	auth := service.NewAuthService(client, repo, nil, nil, configData, settings, nil, nil, nil, nil, nil, nil, quota)
	rdb := testRedis(t)
	cache := NewBillingCache(rdb)
	users := service.NewUserService(repo, nil, nil, cache)
	tag := fmt.Sprintf("enterprise-%d", time.Now().UnixNano())
	email := func(n int) string { return fmt.Sprintf("%s-%d@example.com", tag, n) }
	create := func(n int) service.EnterpriseIdentity {
		account := &service.User{Email: email(n), Role: service.RoleUser, Status: service.StatusActive, Balance: 123.45, Concurrency: 5}
		require.NoError(t, account.SetPassword("example-password"))
		require.NoError(t, repo.Create(ctx, account))
		actor := service.EnterpriseIdentity{UserID: account.ID}
		_, err := users.OpenEnterprise(ctx, actor, "Example", "wrong", "")
		require.ErrorIs(t, err, service.ErrEnterprisePassword)
		_, err = users.OpenEnterprise(ctx, actor, "Example", "example-password", "")
		require.NoError(t, err)
		actor.CompanyID = actor.UserID
		actor.Role = service.EnterpriseOwner
		_, err = users.OpenEnterprise(ctx, actor, "Other", "example-password", "")
		require.NoError(t, err)
		return actor
	}
	t.Cleanup(func() {
		for _, query := range []string{
			`DELETE FROM usage_logs WHERE request_id LIKE $1 OR user_id IN (SELECT id FROM users WHERE email LIKE $1)`,
			`DELETE FROM redeem_codes WHERE code LIKE $1`,
			`DELETE FROM usage_billing_dedup WHERE request_id LIKE $1 OR api_key_id IN (SELECT id FROM api_keys WHERE user_id IN (SELECT id FROM users WHERE email LIKE $1))`,
			`DELETE FROM user_group_rate_multipliers WHERE user_id IN (SELECT id FROM users WHERE email LIKE $1)`,
			`DELETE FROM user_allowed_groups WHERE user_id IN (SELECT id FROM users WHERE email LIKE $1)`,
			`DELETE FROM api_keys WHERE user_id IN (SELECT id FROM users WHERE email LIKE $1)`,
			`DELETE FROM groups WHERE name LIKE $1`,
			`DELETE FROM accounts WHERE name LIKE $1`,
			`DELETE FROM user_platform_quotas WHERE user_id IN (SELECT id FROM users WHERE email LIKE $1)`,
			`DELETE FROM enterprise_invitations WHERE enterprise_id IN (SELECT id FROM users WHERE email LIKE $1)`,
			`DELETE FROM enterprise_members WHERE user_id IN (SELECT id FROM users WHERE email LIKE $1)`,
			`UPDATE users SET enterprise_id=NULL,enterprise_role=NULL WHERE email LIKE $1`,
			`DELETE FROM enterprises WHERE owner_id IN (SELECT id FROM users WHERE email LIKE $1)`,
			`DELETE FROM users WHERE email LIKE $1`,
		} {
			_, err := integrationDB.ExecContext(ctx, query, tag+"%")
			require.NoError(t, err)
		}
	})
	owner := create(1)
	other := create(2)
	t.Run("company_names", func(t *testing.T) {
		account := &service.User{Email: email(4010), Role: service.RoleUser, Status: service.StatusActive, Concurrency: 5}
		require.NoError(t, account.SetPassword("example-password"))
		require.NoError(t, repo.Create(ctx, account))
		full := tag + "-full"
		short := tag + "-short%_"
		opening, err := users.OpenEnterprise(ctx, service.EnterpriseIdentity{UserID: account.ID}, full, "example-password", " "+short+" ")
		require.NoError(t, err)
		require.Equal(t, full, opening.Name)
		require.Equal(t, short, opening.ShortName)
		actor := service.EnterpriseIdentity{UserID: account.ID, CompanyID: account.ID, Role: service.EnterpriseOwner}
		summary, err := repo.EnterpriseSummary(ctx, actor)
		require.NoError(t, err)
		require.Equal(t, short, summary.ShortName)
		_, profile, err := auth.Login(service.WithEnterpriseStatus(ctx), account.Email, "example-password")
		require.NoError(t, err)
		require.Equal(t, full, profile.EnterpriseName)
		require.Equal(t, short, profile.EnterpriseShortName)
		page := pagination.PaginationParams{Page: 1, PageSize: 20}
		for _, term := range []string{full, short} {
			found, result, err := repo.ListWithFilters(ctx, page, service.UserListFilters{Search: term, SearchCompany: true})
			require.NoError(t, err)
			require.Len(t, found, 1)
			require.EqualValues(t, 1, result.Total)
			require.Equal(t, account.ID, found[0].ID)
			require.Equal(t, full, found[0].EnterpriseName)
			require.Equal(t, short, found[0].EnterpriseShortName)
		}
		require.NoError(t, repo.RenameEnterprise(ctx, actor, full+"-renamed", nil))
		summary, err = repo.EnterpriseSummary(ctx, actor)
		require.NoError(t, err)
		require.Equal(t, short, summary.ShortName)
		empty := " "
		require.NoError(t, repo.RenameEnterprise(ctx, actor, full, &empty))
		summary, err = repo.EnterpriseSummary(ctx, actor)
		require.NoError(t, err)
		require.Empty(t, summary.ShortName)
	})
	t.Run("member_defaults", func(t *testing.T) {
		company := create(400)
		link, err := users.SaveEnterpriseInvitation(ctx, company, service.EnterpriseInvitationSettings{Uses: 3, Hours: 1}, false)
		require.NoError(t, err)
		join := func(n int) service.EnterpriseIdentity {
			_, user, err := auth.RegisterEmail(ctx, email(n), "fixture-password", "", "", "", "", link.Code, service.OAuthRegistrationCaptcha{})
			require.NoError(t, err)
			return service.EnterpriseIdentity{UserID: user.ID, CompanyID: company.CompanyID, Role: service.EnterpriseMember}
		}
		manager := join(401)
		initial, err := repo.EnterpriseMembers(ctx, company, service.EnterprisePage{Page: 1, Size: 20})
		require.NoError(t, err)
		require.Equal(t, 100.0, initial.SiteDaily)
		require.Equal(t, 3000.0, initial.SiteTotal)
		require.Nil(t, initial.MemberDefaults.Daily)
		require.Nil(t, initial.MemberDefaults.Total)
		require.True(t, initial.Items[1].Monthly)
		require.Equal(t, initial.SiteDaily, *initial.Items[1].Daily)
		require.Equal(t, initial.SiteTotal, *initial.Items[1].Total)

		// The header uses the signed-in account's own day, including held funds.
		headerCtx := service.WithEnterpriseStatus(ctx)
		_, signedIn, err := auth.Login(headerCtx, email(401), "fixture-password")
		require.NoError(t, err)
		require.Equal(t, initial.Name, signedIn.EnterpriseName)
		require.NotNil(t, signedIn.EnterpriseDaily)
		require.Equal(t, 100.0, *signedIn.EnterpriseDaily.Limit)
		ownerProfile, err := repo.GetByID(headerCtx, company.UserID)
		require.NoError(t, err)
		require.Equal(t, initial.Name, ownerProfile.EnterpriseName)
		require.Nil(t, ownerProfile.EnterpriseDaily)
		_, err = integrationDB.ExecContext(ctx, `UPDATE enterprise_members SET daily_start=current_date, daily_used=2.125, held=1.5 WHERE user_id=$1`, manager.UserID)
		require.NoError(t, err)
		profile, err := repo.GetByID(headerCtx, manager.UserID)
		require.NoError(t, err)
		require.Equal(t, 2.125, profile.EnterpriseDaily.Used)
		require.Equal(t, 1.5, profile.EnterpriseDaily.Held)
		_, err = integrationDB.ExecContext(ctx, `UPDATE enterprise_members SET daily_start=current_date-1 WHERE user_id=$1`, manager.UserID)
		require.NoError(t, err)
		profile, err = repo.GetByID(headerCtx, manager.UserID)
		require.NoError(t, err)
		require.Zero(t, profile.EnterpriseDaily.Used)
		require.Equal(t, 1.5, profile.EnterpriseDaily.Held)

		zero := 0.0
		policy := service.EnterpriseMemberDefaults{Daily: &zero, Monthly: true, Concurrency: 4, Groups: []int64{}}
		require.ErrorIs(t, repo.SaveEnterpriseMemberDefaults(ctx, manager, policy), service.ErrEnterpriseForbidden)
		require.NoError(t, repo.ChangeEnterpriseRole(ctx, company, manager.UserID, service.EnterpriseAdmin))
		manager.Role = service.EnterpriseAdmin
		foreign := manager
		foreign.CompanyID = other.CompanyID
		require.ErrorIs(t, repo.SaveEnterpriseMemberDefaults(ctx, foreign, policy), service.ErrEnterpriseForbidden)
		require.NoError(t, repo.SaveEnterpriseMemberDefaults(ctx, manager, policy))
		employee := join(402)
		quota, err := repo.EnterpriseQuota(ctx, employee.UserID)
		require.NoError(t, err)
		require.True(t, quota.Exceeded)
		page, err := repo.EnterpriseMembers(ctx, manager, service.EnterprisePage{Page: 1, Size: 20})
		require.NoError(t, err)
		require.Equal(t, policy, page.MemberDefaults)
		require.Equal(t, 100.0, *page.Items[1].Daily)
		require.Equal(t, 0.0, *page.Items[2].Daily)
		require.Equal(t, 3000.0, *page.Items[2].Total)
		require.Equal(t, 4, page.Items[2].Effective)
		require.Equal(t, []int64{}, page.Items[2].Groups)

		policy.Groups = []int64{-1}
		require.ErrorIs(t, repo.SaveEnterpriseMemberDefaults(ctx, company, policy), service.ErrEnterpriseGroup)
		policy.Groups = nil
		policy.Concurrency = page.Limit + 1
		require.ErrorIs(t, repo.SaveEnterpriseMemberDefaults(ctx, company, policy), service.ErrEnterpriseCapacity)
		monthly := 123.45
		require.NoError(t, repo.SaveEnterpriseMemberDefaults(ctx, company, service.EnterpriseMemberDefaults{Total: &monthly, Monthly: true}))
		next := join(403)
		spending, err := repo.EnterpriseSpending(ctx, next.UserID)
		require.NoError(t, err)
		require.Equal(t, 100.0, *spending.Daily)
		require.Equal(t, monthly, *spending.Total)
		quota, err = repo.EnterpriseQuota(ctx, employee.UserID)
		require.NoError(t, err)
		require.True(t, quota.Exceeded)
	})
	t.Run("admin_group_access", func(t *testing.T) {
		company := create(404)
		invitation, err := users.SaveEnterpriseInvitation(ctx, company, service.EnterpriseInvitationSettings{Uses: 2, Hours: 1}, false)
		require.NoError(t, err)
		join := func(n int) int64 {
			_, user, err := auth.RegisterEmail(ctx, email(n), "fixture-password", "", "", "", "", invitation.Code, service.OAuthRegistrationCaptcha{})
			require.NoError(t, err)
			return user.ID
		}
		manager, employee := join(405), join(406)
		require.NoError(t, repo.ChangeEnterpriseRole(ctx, company, manager, service.EnterpriseAdmin))
		private := mustCreateGroup(t, client, &service.Group{Name: tag + "-admin-scope", IsExclusive: true, RateMultiplier: 1})
		public := mustCreateGroup(t, client, &service.Group{Name: tag + "-admin-public", RateMultiplier: 1})
		require.NoError(t, repo.AddGroupToAllowedGroups(ctx, company.UserID, private.ID))
		_, err = integrationDB.ExecContext(ctx, "UPDATE users SET restrict_public_groups=true WHERE id=$1", company.UserID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, "UPDATE enterprise_members SET group_ids=ARRAY[]::bigint[] WHERE user_id=$1", employee)
		require.NoError(t, err)

		// A filtered page only contains the manager. The owner is on another page.
		page := pagination.PaginationParams{Page: 1, PageSize: 1}
		filters := service.UserListFilters{SearchCompany: true, Search: email(405)}
		listed, _, err := repo.ListWithFilters(ctx, page, filters)
		require.NoError(t, err)
		require.Len(t, listed, 1)
		require.Equal(t, manager, listed[0].ID)
		require.Empty(t, listed[0].AllowedGroups)
		require.True(t, listed[0].CanUseKeyGroup(private))
		require.False(t, listed[0].CanUseKeyGroup(public))
		require.Nil(t, listed[0].EnterpriseKeyAccess.MemberGroups)
		filters.SearchCompany = false
		personal, _, err := repo.ListWithFilters(ctx, page, filters)
		require.NoError(t, err)
		require.Nil(t, personal[0].EnterpriseKeyAccess)

		page.PageSize = 10
		filters = service.UserListFilters{CompanyID: company.UserID, GroupName: private.Name}
		staff, total, err := repo.ListWithFilters(ctx, page, filters)
		require.NoError(t, err)
		require.Equal(t, int64(2), total.Total)
		require.Len(t, staff, 2)
		require.ElementsMatch(t, []int64{company.UserID, manager}, []int64{staff[0].ID, staff[1].ID})
		// A free-text search also finds explicitly granted public groups.
		require.NoError(t, repo.AddGroupToAllowedGroups(ctx, company.UserID, public.ID))
		filters.GroupName = tag + "-admin-pub"
		staff, total, err = repo.ListWithFilters(ctx, page, filters)
		require.NoError(t, err)
		require.Equal(t, int64(2), total.Total)
		require.Len(t, staff, 2)
		require.ElementsMatch(t, []int64{company.UserID, manager}, []int64{staff[0].ID, staff[1].ID})
		filters.GroupName = ""
		staff, _, err = repo.ListWithFilters(ctx, page, filters)
		require.NoError(t, err)
		require.Len(t, staff, 3)
		for i := range staff {
			row := &staff[i]
			if row.ID == employee {
				require.Equal(t, []int64{}, row.EnterpriseKeyAccess.MemberGroups)
				require.False(t, row.CanUseKeyGroup(private))
				require.False(t, row.CanUseKeyGroup(public))
			}
			if row.ID == company.UserID {
				require.Nil(t, row.EnterpriseKeyAccess)
				require.True(t, row.CanUseKeyGroup(private))
				require.True(t, row.CanUseKeyGroup(public))
			}
		}
	})
	t.Run("personal_round_trip", func(t *testing.T) {
		solo := create(9)
		personal := service.EnterpriseIdentity{UserID: solo.UserID}
		first, err := repo.EnterpriseSummary(ctx, solo)
		require.NoError(t, err)
		short := tag + "-short"
		require.NoError(t, repo.RenameEnterprise(ctx, solo, tag+"-solo", &short))
		link, err := users.SaveEnterpriseInvitation(ctx, solo, service.EnterpriseInvitationSettings{Uses: 1, Hours: 24}, false)
		require.NoError(t, err)
		key := mustCreateApiKey(t, client, &service.APIKey{UserID: solo.UserID, Key: tag + "-solo"})
		keyHash := fmt.Sprintf("%x", sha256.Sum256([]byte(key.Key)))
		clear := func() {
			_, err := integrationDB.ExecContext(ctx, "DELETE FROM auth_cache_invalidation_outbox WHERE cache_key=$1", keyHash)
			require.NoError(t, err)
		}
		t.Cleanup(clear)
		account := mustCreateAccount(t, client, &service.Account{Name: tag + "-solo", Type: service.AccountTypeAPIKey, Platform: service.PlatformAnthropic})
		ledger := NewUsageBillingRepository(client, integrationDB)
		codes := NewRedeemCodeRepository(client)
		redeem := service.NewRedeemService(codes, repo, nil, nil, nil, client, nil, nil)
		record := func(actor service.EnterpriseIdentity, suffix string, amount float64) {
			id := tag + "-" + suffix
			code := &service.RedeemCode{Code: id, Type: service.RedeemTypeBalance, Value: amount, Status: service.StatusUnused}
			require.NoError(t, codes.Create(ctx, code))
			_, err := redeem.RedeemForActor(ctx, actor, id)
			require.NoError(t, err)
			paid, err := ledger.Apply(ctx, &service.UsageBillingCommand{UserID: solo.UserID, PayerID: actor.CompanyID, APIKeyID: key.ID, RequestID: id, BalanceCost: amount})
			require.NoError(t, err)
			require.True(t, paid.Applied)
			_, err = integrationDB.ExecContext(ctx, `INSERT INTO usage_logs(user_id,api_key_id,account_id,request_id,model,actual_cost,billing_type,created_at)
			 VALUES($1,$2,$3,$4,'fixture',$5,0,clock_timestamp())`, solo.UserID, key.ID, account.ID, id, amount)
			require.NoError(t, err)
		}
		record(solo, "a", 100)
		on, off := true, false
		require.NoError(t, repo.SaveEnterpriseControls(ctx, solo.UserID, service.EnterpriseControlChange{OwnerAPIDisabled: &on}))
		_, err = users.RestorePersonal(ctx, solo)
		require.ErrorIs(t, err, service.ErrEnterpriseRestricted)
		require.NoError(t, repo.SaveEnterpriseControls(ctx, solo.UserID, service.EnterpriseControlChange{OwnerAPIDisabled: &off}))
		_, err = integrationDB.ExecContext(ctx, "UPDATE users SET balance_notify_enabled=false WHERE id=$1", solo.UserID)
		require.NoError(t, err)
		clear()
		enabled, err := users.RestorePersonal(ctx, solo)
		require.NoError(t, err)
		require.False(t, enabled)
		u, err := repo.GetUserForAPIKey(ctx, solo.UserID)
		require.NoError(t, err)
		require.Zero(t, u.EnterpriseID)
		require.Empty(t, u.EnterpriseRole)
		require.False(t, u.BalanceNotifyEnabled)
		require.Equal(t, 5, u.Concurrency)
		require.Equal(t, 123.45, u.Balance)
		var events int
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*) FROM auth_cache_invalidation_outbox WHERE cache_key=$1", keyHash).Scan(&events))
		require.Equal(t, 1, events)
		found, _, err := repo.ListWithFilters(ctx, pagination.PaginationParams{Page: 1, PageSize: 20}, service.UserListFilters{Search: tag + "-solo", SearchCompany: true})
		require.NoError(t, err)
		require.Len(t, found, 1)
		require.Equal(t, tag+"-solo", found[0].EnterpriseName)
		require.Empty(t, found[0].EnterpriseRole)
		record(personal, "b", 500)
		opening, err := users.OpenEnterprise(ctx, personal, "Other", "example-password", "Changed")
		require.NoError(t, err)
		require.Equal(t, tag+"-solo", opening.Name)
		require.Equal(t, short, opening.ShortName)
		require.False(t, opening.NotifyEnabled)
		restored, err := repo.GetByID(ctx, solo.UserID)
		require.NoError(t, err)
		require.False(t, restored.BalanceNotifyEnabled)
		_, _, err = auth.CheckEnterpriseInvitation(ctx, link.Code)
		require.ErrorIs(t, err, service.ErrEnterpriseInvitation)
		record(solo, "c", 20)
		again, err := repo.EnterpriseSummary(ctx, solo)
		require.NoError(t, err)
		require.Equal(t, tag+"-solo", again.Name)
		require.Equal(t, first.CreatedAt, again.CreatedAt)
		require.Equal(t, 123.45, *again.Balance)
		filter := service.EnterpriseReportFilter{Start: time.Now().Add(-time.Hour), Cutoff: time.Now().Add(time.Hour), Page: 1, Size: 20}
		finance, err := repo.EnterpriseFinance(ctx, solo, filter)
		require.NoError(t, err)
		var report struct {
			Income, Cost float64
			Total        int
		}
		require.NoError(t, json.Unmarshal(finance, &report))
		require.Equal(t, 120.0, report.Income)
		require.Equal(t, 120.0, report.Cost)
		require.Equal(t, 2, report.Total)
		usage, err := repo.EnterpriseUsage(ctx, solo, filter, false)
		require.NoError(t, err)
		var stats struct {
			Total struct {
				Cost     float64
				Requests int
			}
		}
		require.NoError(t, json.Unmarshal(usage, &stats))
		require.Equal(t, 120.0, stats.Total.Cost)
		require.Equal(t, 2, stats.Total.Requests)
		_, err = users.RestorePersonal(ctx, solo)
		require.NoError(t, err)
		_, err = users.OpenEnterprise(ctx, personal, "Other", "example-password", "")
		require.NoError(t, err)
	})
	t.Run("blacklist_and_restore_serialize", func(t *testing.T) {
		solo := create(10)
		start := make(chan struct{})
		saved := make(chan error, 1)
		go func() {
			<-start
			_, err := users.RestorePersonal(ctx, solo)
			saved <- err
		}()
		close(start)
		affected, err := repo.BatchDisableUsers(ctx, []int64{solo.UserID})
		require.NoError(t, err)
		require.Equal(t, []int64{solo.UserID}, affected)
		restoreErr := <-saved
		user, err := repo.GetByID(ctx, solo.UserID)
		require.NoError(t, err)
		if restoreErr == nil {
			require.Empty(t, user.EnterpriseRole)
			require.Equal(t, service.StatusDisabled, user.Status)
		} else {
			require.ErrorIs(t, restoreErr, service.ErrEnterpriseRestricted)
			control, err := repo.EnterpriseControls(ctx, solo.UserID)
			require.NoError(t, err)
			require.True(t, control.OwnerAPIDisabled)
		}
	})
	summary, err := repo.EnterpriseSummary(ctx, owner)
	require.NoError(t, err)
	require.Equal(t, "Example", summary.Name)
	require.Equal(t, 123.45, *summary.Balance)
	require.Equal(t, 500, *summary.Remaining)
	link, err := users.SaveEnterpriseInvitation(ctx, owner, service.EnterpriseInvitationSettings{Uses: 1, Hours: 24}, false)
	require.NoError(t, err)
	require.NoError(t, repo.RenameEnterprise(ctx, owner, "Renamed", nil))
	_, name, err := auth.CheckEnterpriseInvitation(ctx, link.Code)
	require.NoError(t, err)
	require.Equal(t, "Renamed", name)
	type result struct {
		user *service.User
		err  error
	}
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for _, n := range []int{3, 4} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, user, err := auth.RegisterEmail(ctx, email(n), "fixture-password", "", "", "", "", link.Code, service.OAuthRegistrationCaptcha{})
			results <- result{user, err}
		}()
	}
	wg.Wait()
	close(results)
	var joined *service.User
	for result := range results {
		if result.err != nil {
			require.ErrorIs(t, result.err, service.ErrEnterpriseInvitation)
			continue
		}
		require.Nil(t, joined)
		joined = result.user
	}
	require.NotNil(t, joined)
	require.Equal(t, service.EnterpriseMember, joined.EnterpriseRole)
	_, err = users.RestorePersonal(ctx, owner)
	require.ErrorIs(t, err, service.ErrEnterpriseHasMembers)
	require.Zero(t, joined.Balance)
	t.Run("admin_company_search", func(t *testing.T) {
		companyName := fmt.Sprintf("公司-%d_%%", owner.UserID)
		require.NoError(t, repo.RenameEnterprise(ctx, owner, companyName, nil))
		defer func() { require.NoError(t, repo.RenameEnterprise(ctx, owner, "Renamed", nil)) }()
		params := pagination.PaginationParams{Page: 1, PageSize: 20, SortBy: "created_at", SortOrder: "desc"}
		filters := service.UserListFilters{Search: companyName, SearchCompany: true}
		found, page, err := repo.ListWithFilters(ctx, params, filters)
		require.NoError(t, err)
		require.Equal(t, int64(2), page.Total)
		require.Len(t, found, 2)
		require.Equal(t, owner.UserID, found[0].ID)
		require.Equal(t, joined.ID, found[1].ID)
		companies, _, err := repo.ListWithFilters(ctx, params, service.UserListFilters{Search: companyName, SearchCompany: true, CompanyList: true})
		require.NoError(t, err)
		require.Len(t, companies, 1)
		require.NotNil(t, companies[0].CompanyInfo)
		require.Equal(t, int64(1), companies[0].CompanyInfo.Members)
		staff, _, err := repo.ListWithFilters(ctx, params, service.UserListFilters{CompanyID: owner.UserID})
		require.NoError(t, err)
		require.Len(t, staff, 2)
		require.Equal(t, owner.UserID, staff[0].ID)
		require.Equal(t, joined.ID, staff[1].ID)
		require.Equal(t, companyName, found[0].EnterpriseName)
		filters.SearchCompany = false
		found, _, err = repo.ListWithFilters(ctx, params, filters)
		require.NoError(t, err)
		require.Empty(t, found)
	})
	limit, err := quota.GetByUserPlatform(ctx, joined.ID, service.PlatformOpenAI)
	require.NoError(t, err)
	require.NotNil(t, limit)
	require.NotNil(t, limit.WeeklyLimitUSD)
	require.Equal(t, 12.34, *limit.WeeklyLimitUSD)
	member := service.EnterpriseIdentity{UserID: joined.ID, CompanyID: owner.UserID, Role: service.EnterpriseMember}
	_, enabled, err := settings.ResolveAuthSourceGrantSettings(ctx, "linuxdo", true)
	require.NoError(t, err)
	require.True(t, enabled)
	require.NoError(t, auth.ApplyProviderDefaultSettingsOnFirstBind(ctx, member.UserID, "linuxdo"))
	afterBind, err := repo.GetByID(ctx, member.UserID)
	require.NoError(t, err)
	require.Zero(t, afterBind.Balance)
	require.Equal(t, joined.Concurrency, afterBind.Concurrency)
	summary, err = repo.EnterpriseSummary(ctx, member)
	require.NoError(t, err)
	require.Nil(t, summary.Balance)
	require.Nil(t, summary.Remaining)
	require.Empty(t, summary.OwnerEmail)
	require.Equal(t, 50, summary.Self.Effective)
	members, err := repo.EnterpriseMembers(ctx, owner, service.EnterprisePage{Page: 1, Size: 20})
	require.NoError(t, err)
	require.Equal(t, int64(2), members.Total)
	require.Equal(t, "Renamed", members.Name)
	require.Equal(t, 450, members.Remaining)
	t.Run("controls", func(t *testing.T) {
		limit, def := int32(500), int32(501)
		err := repo.SaveEnterpriseControls(ctx, owner.UserID, service.EnterpriseControlChange{Limit: &limit, MemberDefault: &def})
		require.ErrorIs(t, err, service.ErrEnterpriseCapacity)
		require.ErrorContains(t, err, "还差 1 个")
		controls, err := repo.EnterpriseControls(ctx, owner.UserID)
		require.NoError(t, err)
		require.Equal(t, 450, controls.Remaining)
		require.Equal(t, 50, controls.MemberDefault)
		require.ErrorIs(t, repo.Delete(ctx, owner.UserID), service.ErrUserNotFound)
		require.ErrorIs(t, repo.SetEnterpriseMemberSuspended(ctx, other, member.UserID, true), service.ErrEnterpriseForbidden)
		require.ErrorIs(t, repo.SetEnterpriseMemberSuspended(ctx, owner, owner.UserID, true), service.ErrEnterpriseForbidden)
		require.NoError(t, repo.SetEnterpriseMemberSuspended(ctx, owner, member.UserID, true))
		disabled, err := repo.GetByID(ctx, member.UserID)
		require.NoError(t, err)
		require.False(t, disabled.IsActive())
		controls, err = repo.EnterpriseControls(ctx, owner.UserID)
		require.NoError(t, err)
		require.Equal(t, 450, controls.Remaining)
		require.NoError(t, repo.SetEnterpriseMemberSuspended(ctx, owner, member.UserID, false))
		require.NoError(t, repo.SetEnterpriseMemberSuspended(ctx, owner, member.UserID, true))
		candidates, err := repo.ListActiveUsersByEmailAliasProbeKeys(ctx, emailBlacklistProbeKeys(disabled.Email))
		require.NoError(t, err)
		require.Len(t, candidates, 1)
		require.Equal(t, member.UserID, candidates[0].ID)
		affected, err := repo.BatchDisableUsers(ctx, []int64{candidates[0].ID, owner.UserID})
		require.NoError(t, err)
		require.ElementsMatch(t, []int64{member.UserID, owner.UserID}, affected)
		disabled.Status = service.StatusActive
		require.NoError(t, repo.Update(ctx, disabled, service.UserUpdateFields{Status: true}))
		require.False(t, disabled.IsActive())
		require.NoError(t, repo.SetEnterpriseMemberSuspended(ctx, owner, member.UserID, false))
		require.NoError(t, repo.SetEnterpriseMemberSuspended(ctx, owner, member.UserID, true))
		_, err = repo.BatchDisableUsers(ctx, []int64{member.UserID})
		require.NoError(t, err)
		require.NoError(t, repo.SetEnterpriseMemberSuspended(ctx, owner, member.UserID, false))
		disabled, err = repo.GetByID(ctx, member.UserID)
		require.NoError(t, err)
		require.False(t, disabled.IsActive())
		require.ErrorIs(t, repo.SetEnterpriseMemberSuspended(ctx, owner, member.UserID, false), service.ErrEnterpriseForbidden)
		require.NoError(t, repo.SetEnterpriseMemberSuspended(ctx, owner, member.UserID, true))
		disabled.Status = service.StatusActive
		require.NoError(t, repo.Update(ctx, disabled, service.UserUpdateFields{Status: true}))
		require.False(t, disabled.IsActive())
		require.NoError(t, repo.SetEnterpriseMemberSuspended(ctx, owner, member.UserID, false))
		current, err := repo.GetByID(ctx, owner.UserID)
		require.NoError(t, err)
		require.True(t, current.IsActive())
		controls, err = repo.EnterpriseControls(ctx, owner.UserID)
		require.NoError(t, err)
		require.True(t, controls.OwnerAPIDisabled)
		off := false
		require.NoError(t, repo.SaveEnterpriseControls(ctx, owner.UserID, service.EnterpriseControlChange{OwnerAPIDisabled: &off}))
	})
	t.Run("login_policy", func(t *testing.T) {
		before, err := repo.GetByID(ctx, member.UserID)
		require.NoError(t, err)
		require.NoError(t, auth.CheckEnterpriseLogin(ctx, before))
		require.NoError(t, repo.SetEnterpriseLoginRequired(ctx, owner.UserID, true))
		after, err := repo.GetByID(ctx, member.UserID)
		require.NoError(t, err)
		require.Equal(t, before.TokenVersion+1, after.TokenVersion)
		state, err := repo.GetByID(service.WithEnterpriseStatus(ctx), member.UserID)
		require.NoError(t, err)
		require.True(t, state.EnterpriseLoginRequired)
		require.ErrorIs(t, auth.CheckEnterpriseLogin(ctx, after), service.ErrEnterpriseLoginRequired)
		_, err = auth.GenerateTokenPair(ctx, after, "")
		require.ErrorIs(t, err, service.ErrEnterpriseLoginRequired)
		_, _, err = auth.LoginOrRegisterOAuth(ctx, after.Email, "Example")
		require.ErrorIs(t, err, service.ErrEnterpriseLoginRequired)
		require.NoError(t, repo.SetEnterpriseLoginRequired(ctx, owner.UserID, false))
		require.NoError(t, auth.CheckEnterpriseLogin(ctx, after))
		restored, err := repo.GetByID(ctx, member.UserID)
		require.NoError(t, err)
		require.Equal(t, after.TokenVersion, restored.TokenVersion)
		state, err = repo.GetByID(service.WithEnterpriseStatus(ctx), member.UserID)
		require.NoError(t, err)
		require.False(t, state.EnterpriseLoginRequired)
	})
	_, err = users.SaveEnterpriseMember(ctx, other, member.UserID, service.EnterpriseSettings{})
	require.ErrorIs(t, err, service.ErrEnterpriseForbidden)
	_, err = users.SaveEnterpriseMember(ctx, owner, member.UserID, service.EnterpriseSettings{Concurrency: 501})
	require.ErrorIs(t, err, service.ErrEnterpriseCapacity)
	total := 19.0
	daily := 2.0
	_, err = users.SaveEnterpriseMember(ctx, owner, member.UserID, service.EnterpriseSettings{Total: &total, Daily: &daily, Concurrency: 500})
	require.NoError(t, err)
	summary, err = repo.EnterpriseSummary(ctx, owner)
	require.NoError(t, err)
	require.Zero(t, *summary.Remaining)
	encoded, err := json.Marshal(summary)
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"remaining":0`)
	require.Zero(t, summary.Self.Effective)
	require.Equal(t, 123.45, *summary.Balance)
	summary, err = repo.EnterpriseSummary(ctx, member)
	require.NoError(t, err)
	require.Equal(t, total, *summary.Self.Total)
	require.True(t, summary.Self.Monthly)
	require.NoError(t, repo.ChangeEnterpriseRole(ctx, owner, member.UserID, service.EnterpriseAdmin))
	member.Role = service.EnterpriseAdmin
	t.Run("manager_permissions", func(t *testing.T) {
		require.True(t, owner.Manager())
		require.True(t, member.Manager())
		require.True(t, owner.Owner())
		require.False(t, member.Owner())
		_, err := users.SaveEnterpriseMember(ctx, member, owner.UserID, service.EnterpriseSettings{})
		require.ErrorIs(t, err, service.ErrEnterpriseForbidden)
		_, err = users.SaveEnterpriseMember(ctx, member, member.UserID, service.EnterpriseSettings{})
		require.ErrorIs(t, err, service.ErrEnterpriseForbidden)
		_, err = users.SaveEnterpriseMember(ctx, owner, member.UserID, service.EnterpriseSettings{Total: &total, Daily: &daily, Concurrency: 500})
		require.NoError(t, err)
		require.NoError(t, repo.RenameEnterprise(ctx, member, "由企业管理员修改", nil))
		current, err := repo.EnterpriseSummary(ctx, owner)
		require.NoError(t, err)
		require.Equal(t, "由企业管理员修改", current.Name)
		require.NoError(t, repo.RenameEnterprise(ctx, owner, "Renamed", nil))
		foreign := member
		foreign.CompanyID = other.CompanyID
		require.ErrorIs(t, repo.RenameEnterprise(ctx, foreign, "Other", nil), service.ErrEnterpriseForbidden)
		require.ErrorIs(t, repo.SetEnterpriseMemberSuspended(ctx, member, owner.UserID, true), service.ErrEnterpriseForbidden)
		require.ErrorIs(t, repo.ChangeEnterpriseRole(ctx, member, owner.UserID, service.EnterpriseMember), service.ErrEnterpriseForbidden)
		_, err = users.RestorePersonal(ctx, member)
		require.ErrorIs(t, err, service.ErrEnterpriseForbidden)
		link, err := users.SaveEnterpriseInvitation(ctx, owner, service.EnterpriseInvitationSettings{Uses: 1, Hours: 24}, false)
		require.NoError(t, err)
		links, err := repo.EnterpriseInvitations(ctx, member, service.EnterprisePage{Page: 1, Size: 5, Status: "active"})
		require.NoError(t, err)
		require.Equal(t, link.ID, links.Items[0].ID)
		require.False(t, links.Items[0].CanRevoke)
		require.ErrorIs(t, repo.RevokeEnterpriseInvitation(ctx, member, link.ID), service.ErrEnterpriseForbidden)
		_, _, err = auth.CheckEnterpriseInvitation(ctx, link.Code)
		require.NoError(t, err)
		require.NoError(t, repo.RevokeEnterpriseInvitation(ctx, owner, link.ID))
	})
	adminLink, err := users.SaveEnterpriseInvitation(ctx, member, service.EnterpriseInvitationSettings{Uses: 2, Hours: 24}, false)
	require.NoError(t, err)
	_, _, err = auth.RegisterEmail(ctx, email(5), "fixture-password", "", "", "", "", adminLink.Code, service.OAuthRegistrationCaptcha{})
	require.ErrorIs(t, err, service.ErrEnterpriseCapacity)
	_, err = repo.GetByEmail(ctx, email(5))
	require.ErrorIs(t, err, service.ErrUserNotFound)
	require.NoError(t, repo.ChangeEnterpriseRole(ctx, owner, member.UserID, service.EnterpriseMember))
	require.ErrorIs(t, repo.RenameEnterprise(ctx, member, "Stale", nil), service.ErrEnterpriseForbidden)
	_, _, err = auth.CheckEnterpriseInvitation(ctx, adminLink.Code)
	require.ErrorIs(t, err, service.ErrEnterpriseInvitation)
	_, err = users.SaveEnterpriseInvitation(ctx, member, service.EnterpriseInvitationSettings{Uses: 1, Hours: 24}, false)
	require.ErrorIs(t, err, service.ErrEnterpriseForbidden)
	require.NoError(t, repo.ChangeEnterpriseRole(ctx, owner, member.UserID, service.EnterpriseAdmin))
	_, _, err = auth.CheckEnterpriseInvitation(ctx, adminLink.Code)
	require.ErrorIs(t, err, service.ErrEnterpriseInvitation)
	require.ErrorIs(t, repo.ChangeEnterpriseRole(ctx, member, other.UserID, service.EnterpriseAdmin), service.ErrEnterpriseForbidden)
	t.Run("admin_redeems_for_company", func(t *testing.T) {
		codes := NewRedeemCodeRepository(client)
		redeem := service.NewRedeemService(codes, repo, nil, nil, nil, client, nil, nil)
		value, err := service.GenerateRedeemCode()
		require.NoError(t, err)
		code := &service.RedeemCode{Code: value, Type: service.RedeemTypeBalance, Value: 5, Status: service.StatusUnused}
		require.NoError(t, codes.Create(ctx, code))
		t.Cleanup(func() { require.NoError(t, codes.Delete(ctx, code.ID)) })
		_, err = redeem.RedeemForActor(ctx, service.EnterpriseIdentity{UserID: member.UserID, CompanyID: owner.UserID, Role: service.EnterpriseMember}, code.Code)
		require.ErrorIs(t, err, service.ErrEnterpriseForbidden)
		_, err = redeem.RedeemForActor(ctx, member, code.Code)
		require.NoError(t, err)
		_, err = redeem.RedeemForActor(ctx, member, code.Code)
		require.ErrorIs(t, err, service.ErrRedeemCodeUsed)
		var payer, operator int64
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT used_by,operator_id FROM redeem_codes WHERE id=$1", code.ID).Scan(&payer, &operator))
		require.Equal(t, owner.UserID, payer)
		require.Equal(t, member.UserID, operator)
		wallet, err := repo.GetByID(ctx, owner.UserID)
		require.NoError(t, err)
		require.Equal(t, 128.45, wallet.Balance)
		staff, err := repo.GetByID(ctx, member.UserID)
		require.NoError(t, err)
		require.Zero(t, staff.Balance)
		_, err = integrationDB.ExecContext(ctx, "UPDATE users SET balance=123.45 WHERE id=$1", owner.UserID)
		require.NoError(t, err)
	})

	t.Run("key_access_and_gateway", func(t *testing.T) {
		cfg := &config.Config{}
		cfg.APIKeyAuth.L2TTLSeconds = 60
		cfg.Billing.InflightReservation.Enabled = true
		groupRepo := NewGroupRepository(client, integrationDB)
		keys := service.NewAPIKeyService(NewAPIKeyRepository(client, integrationDB), repo, groupRepo,
			NewUserSubscriptionRepository(client), nil, NewAPIKeyCache(rdb), cfg)
		public := mustCreateGroup(t, client, &service.Group{Name: tag + "-public", RateMultiplier: 1})
		subscription := mustCreateGroup(t, client, &service.Group{Name: tag + "-subscription", RateMultiplier: 1, SubscriptionType: service.SubscriptionTypeSubscription})
		private := mustCreateGroup(t, client, &service.Group{Name: tag + "-private", RateMultiplier: 1, IsExclusive: true})
		otherGroup := mustCreateGroup(t, client, &service.Group{Name: tag + "-other", RateMultiplier: 1, IsExclusive: true})
		ownerKey := mustCreateApiKey(t, client, &service.APIKey{UserID: owner.UserID, Key: tag + "-owner", GroupID: &public.ID})
		memberKey := mustCreateApiKey(t, client, &service.APIKey{UserID: member.UserID, Key: tag + "-member", GroupID: &public.ID})
		subKey := mustCreateApiKey(t, client, &service.APIKey{UserID: member.UserID, Key: tag + "-subscription-key", GroupID: &subscription.ID})
		rates := NewUserGroupRateRepository(integrationDB)
		companyRate, staffRate := 0.5, 0.9
		require.NoError(t, rates.SyncUserGroupRates(ctx, owner.UserID, map[int64]*float64{public.ID: &companyRate, private.ID: &companyRate}))
		require.NoError(t, rates.SyncUserGroupRates(ctx, member.UserID, map[int64]*float64{public.ID: &staffRate}))
		hash := func(key *service.APIKey) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(key.Key))) }
		clear := func() {
			_, err := integrationDB.ExecContext(ctx, `DELETE FROM auth_cache_invalidation_outbox WHERE cache_key IN ($1,$2)`, hash(ownerKey), hash(memberKey))
			require.NoError(t, err)
		}
		t.Cleanup(clear)
		count := func(key *service.APIKey) int {
			var n int
			require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM auth_cache_invalidation_outbox WHERE cache_key=$1`, hash(key)).Scan(&n))
			return n
		}
		load := func(key *service.APIKey) *service.APIKey {
			loaded, err := keys.GetByKey(ctx, key.Key)
			require.NoError(t, err)
			return loaded
		}
		t.Run("company_and_owner_controls", func(t *testing.T) {
			on, off := true, false
			clear()
			require.NoError(t, repo.SaveEnterpriseControls(ctx, owner.UserID, service.EnterpriseControlChange{OwnerAPIDisabled: &on}))
			require.Equal(t, 1, count(ownerKey))
			require.Zero(t, count(memberKey))
			require.True(t, load(ownerKey).User.EnterpriseAPIRestricted)
			require.False(t, load(memberKey).User.EnterpriseAPIRestricted)
			clear()
			require.NoError(t, repo.SaveEnterpriseControls(ctx, owner.UserID, service.EnterpriseControlChange{CompanyDisabled: &on}))
			require.Equal(t, 1, count(ownerKey))
			require.Equal(t, 1, count(memberKey))
			keys.InvalidateAuthCacheByKey(ctx, memberKey.Key)
			require.True(t, load(memberKey).User.EnterpriseAPIRestricted)
			require.True(t, load(memberKey).User.EnterpriseAPIRestricted)
			require.NoError(t, repo.SaveEnterpriseControls(ctx, owner.UserID, service.EnterpriseControlChange{CompanyDisabled: &off}))
			keys.InvalidateAuthCacheByKey(ctx, memberKey.Key)
			require.False(t, load(memberKey).User.EnterpriseAPIRestricted)
			keys.InvalidateAuthCacheByKey(ctx, ownerKey.Key)
			require.True(t, load(ownerKey).User.EnterpriseAPIRestricted)
			require.NoError(t, repo.SaveEnterpriseControls(ctx, owner.UserID, service.EnterpriseControlChange{OwnerAPIDisabled: &off}))
			keys.InvalidateAuthCacheByKey(ctx, ownerKey.Key)
			require.False(t, load(ownerKey).User.EnterpriseAPIRestricted)
			clear()
		})
		require.Zero(t, load(ownerKey).User.Concurrency)
		require.Equal(t, 500, load(memberKey).User.Concurrency)
		require.True(t, load(memberKey).User.CanUseKeyGroup(public))
		require.False(t, load(memberKey).User.CanUseKeyGroup(private))
		require.False(t, load(memberKey).User.CanUseKeyGroup(subscription))
		require.True(t, load(ownerKey).User.CanUseKeyGroup(subscription))
		_, err := keys.Create(ctx, member.UserID, service.CreateAPIKeyRequest{Name: "subscription", GroupID: &subscription.ID})
		require.ErrorIs(t, err, service.ErrGroupNotAllowed)
		_, err = keys.Create(ctx, member.UserID, service.CreateAPIKeyRequest{Name: "denied", GroupID: &private.ID})
		require.ErrorIs(t, err, service.ErrGroupNotAllowed)
		clear()
		_, err = integrationDB.ExecContext(ctx, `INSERT INTO user_allowed_groups(user_id,group_id) VALUES ($1,$2),($1,$3)`, owner.UserID, private.ID, otherGroup.ID)
		require.NoError(t, err)
		require.Equal(t, 1, count(memberKey))
		keys.InvalidateAuthCacheByKey(ctx, memberKey.Key)
		require.True(t, load(memberKey).User.CanUseKeyGroup(private))
		available, err := keys.GetAvailableGroups(ctx, member.UserID)
		require.NoError(t, err)
		require.Contains(t, groupIDsForEnterpriseTest(available), private.ID)
		require.NotContains(t, groupIDsForEnterpriseTest(available), subscription.ID)
		visible, prices, err := keys.MemberGroupPrices(ctx, member.UserID, owner.UserID)
		require.NoError(t, err)
		require.Contains(t, visible, private.ID)
		require.NotContains(t, visible, subscription.ID)
		require.Equal(t, companyRate, prices[public.ID])
		require.Equal(t, companyRate, prices[private.ID])
		viewer := service.WithMemberKeyViewer(ctx, member.UserID, owner.UserID)
		updated, err := keys.Update(viewer, memberKey.ID, member.UserID, service.UpdateAPIKeyRequest{GroupID: &private.ID})
		require.NoError(t, err)
		require.Equal(t, private.ID, updated.Group.ID)
		imported, err := keys.GetByID(service.WithSelectedImport(viewer, member.UserID, private.ID), memberKey.ID)
		require.NoError(t, err)
		require.NotNil(t, imported.Group)
		require.Equal(t, private.ID, imported.Group.ID)
		require.True(t, load(memberKey).User.CanUseKeyGroup(private))
		_, err = keys.Update(ctx, memberKey.ID, member.UserID, service.UpdateAPIKeyRequest{GroupID: &public.ID})
		require.NoError(t, err)
		clear()
		empty := []int64{}
		_, err = users.SaveEnterpriseMember(ctx, owner, member.UserID, service.EnterpriseSettings{Daily: &daily, Total: &total, Concurrency: 500, Groups: &empty})
		require.NoError(t, err)
		require.Equal(t, 1, count(memberKey))
		require.Zero(t, count(ownerKey))
		keys.InvalidateAuthCacheByKey(ctx, memberKey.Key)
		require.False(t, load(memberKey).User.CanUseKeyGroup(public))
		require.False(t, load(memberKey).User.CanUseKeyGroup(nil))
		detail, err := keys.GetByID(viewer, memberKey.ID)
		require.NoError(t, err)
		require.Equal(t, public.ID, *detail.GroupID)
		require.Nil(t, detail.Group)
		imported, err = keys.GetByID(service.WithSelectedImport(viewer, member.UserID, public.ID), memberKey.ID)
		require.NoError(t, err)
		require.Nil(t, imported.Group)
		for _, order := range []string{"created_at", "current_concurrency"} {
			list, _, err := keys.List(viewer, member.UserID, pagination.PaginationParams{Page: 1, PageSize: 20, SortBy: order}, service.APIKeyListFilters{})
			require.NoError(t, err)
			require.Len(t, list, 2)
			for _, k := range list {
				require.Nil(t, k.Group)
			}
		}
		title := "renamed"
		updated, err = keys.Update(viewer, memberKey.ID, member.UserID, service.UpdateAPIKeyRequest{Name: &title})
		require.NoError(t, err)
		require.Nil(t, updated.Group)
		unbound := *load(memberKey)
		unbound.GroupID = nil
		require.ErrorIs(t, NewAPIKeyRepository(client, integrationDB).Update(ctx, &unbound, service.APIKeyUpdateFields{GroupID: true}), service.ErrEnterpriseGroup)
		stillBound, err := NewAPIKeyRepository(client, integrationDB).GetByID(ctx, memberKey.ID)
		require.NoError(t, err)
		require.Equal(t, public.ID, *stillBound.GroupID)
		_, err = keys.Update(ctx, memberKey.ID, member.UserID, service.UpdateAPIKeyRequest{GroupID: &private.ID})
		require.ErrorIs(t, err, service.ErrGroupNotAllowed)
		clear()
		groups := []int64{public.ID}
		_, err = users.SaveEnterpriseMember(ctx, owner, member.UserID, service.EnterpriseSettings{Daily: &daily, Total: &total, Concurrency: 0, Groups: &groups})
		require.NoError(t, err)
		require.Equal(t, 1, count(memberKey))
		require.Equal(t, 1, count(ownerKey))
		keys.InvalidateAuthCacheByKey(ctx, ownerKey.Key)
		keys.InvalidateAuthCacheByKey(ctx, memberKey.Key)
		require.Equal(t, 450, load(ownerKey).User.Concurrency)
		require.Equal(t, 50, load(memberKey).User.Concurrency)
		require.True(t, load(memberKey).User.CanUseKeyGroup(public))
		require.False(t, load(memberKey).User.CanUseKeyGroup(private))
		_, err = keys.GetByID(service.WithSelectedImport(viewer, member.UserID, private.ID), memberKey.ID)
		require.ErrorIs(t, err, service.ErrAPIKeyNotFound)
		detail, err = keys.GetByID(viewer, memberKey.ID)
		require.NoError(t, err)
		require.Equal(t, public.ID, detail.Group.ID)
		visible, prices, err = keys.MemberGroupPrices(ctx, member.UserID, owner.UserID)
		require.NoError(t, err)
		require.NotContains(t, visible, private.ID)
		require.NotContains(t, prices, private.ID)
		require.Equal(t, companyRate, prices[public.ID])
		subGroups := []int64{subscription.ID}
		_, err = users.SaveEnterpriseMember(ctx, owner, member.UserID, service.EnterpriseSettings{Groups: &subGroups})
		require.ErrorIs(t, err, service.ErrEnterpriseGroup)
		clear()
		limit := 15.0
		_, err = users.SaveEnterpriseMember(ctx, owner, member.UserID, service.EnterpriseSettings{Daily: &limit, Total: &total, Concurrency: 50})
		require.NoError(t, err)
		require.Zero(t, count(memberKey))
		require.Zero(t, count(ownerKey))
		_, err = integrationDB.ExecContext(ctx, `UPDATE users SET restrict_public_groups=true WHERE id=$1`, owner.UserID)
		require.NoError(t, err)
		require.Equal(t, 1, count(memberKey))
		keys.InvalidateAuthCacheByKey(ctx, memberKey.Key)
		require.False(t, load(memberKey).User.CanUseKeyGroup(public))
		_, err = integrationDB.ExecContext(ctx, `INSERT INTO user_allowed_groups(user_id,group_id) VALUES ($1,$2)`, owner.UserID, public.ID)
		require.NoError(t, err)
		keys.InvalidateAuthCacheByKey(ctx, memberKey.Key)
		require.True(t, load(memberKey).User.CanUseKeyGroup(public))
		clear()
		// A management transaction can change the policy and replace the
		// allowed groups in separate statements, but only queues a Key once.
		tx, err := integrationDB.BeginTx(ctx, nil)
		require.NoError(t, err)
		defer tx.Rollback()
		_, err = tx.ExecContext(ctx, `UPDATE users SET restrict_public_groups=false WHERE id=$1`, owner.UserID)
		require.NoError(t, err)
		_, err = tx.ExecContext(ctx, `DELETE FROM user_allowed_groups WHERE user_id=$1 AND group_id=$2`, owner.UserID, public.ID)
		require.NoError(t, err)
		_, err = tx.ExecContext(ctx, `INSERT INTO user_allowed_groups(user_id,group_id) VALUES ($1,$2)`, owner.UserID, public.ID)
		require.NoError(t, err)
		require.NoError(t, tx.Commit())
		require.Equal(t, 1, count(memberKey))
		require.Equal(t, 1, count(ownerKey))
		clear()
		_, err = integrationDB.ExecContext(ctx, `UPDATE users SET deleted_at=now() WHERE id=$1`, owner.UserID)
		require.NoError(t, err)
		clear()
		_, err = integrationDB.ExecContext(ctx, `UPDATE users SET deleted_at=NULL WHERE id=$1`, owner.UserID)
		require.NoError(t, err)
		require.Equal(t, 1, count(ownerKey))
		require.Equal(t, 1, count(memberKey))
		clear()
		_, err = integrationDB.ExecContext(ctx, `UPDATE users SET deleted_at=now() WHERE id=$1`, member.UserID)
		require.NoError(t, err)
		require.Equal(t, 1, count(ownerKey))
		keys.InvalidateAuthCacheByKey(ctx, ownerKey.Key)
		require.Equal(t, 500, load(ownerKey).User.Concurrency)
		_, err = integrationDB.ExecContext(ctx, `UPDATE users SET deleted_at=NULL WHERE id=$1`, member.UserID)
		require.NoError(t, err)
		keys.InvalidateAuthCacheByKey(ctx, ownerKey.Key)
		require.Equal(t, 450, load(ownerKey).User.Concurrency)
		keys.InvalidateAuthCacheByKey(ctx, memberKey.Key)
		clear()
		_, err = integrationDB.ExecContext(ctx, `UPDATE users SET balance=1000 WHERE id=$1`, owner.UserID)
		require.NoError(t, err)
		require.NoError(t, cache.SetUserBalance(ctx, owner.UserID, 1000))
		billing := service.NewBillingCacheService(cache, repo, nil, NewAPIKeyRepository(client, integrationDB), nil, nil, cfg, nil)
		t.Cleanup(billing.Stop)
		account := mustCreateAccount(t, client, &service.Account{
			Name: tag + "-account", Type: service.AccountTypeAPIKey, Platform: service.PlatformAnthropic,
			Credentials: map[string]any{"api_key": "fixture-only"}, Extra: map[string]any{"anthropic_passthrough": true},
		})
		mustBindAccountToGroup(t, client, account.ID, public.ID, 1)
		upstream := &enterpriseUpstream{}
		slots := service.NewConcurrencyService(NewConcurrencyCache(rdb, 30, 30))
		gateway := service.NewGatewayService(
			NewAccountRepository(client, integrationDB, nil), groupRepo, NewUsageLogRepository(client, integrationDB), NewUsageBillingRepository(client, integrationDB),
			repo, nil, rates, NewGatewayCache(rdb), cfg, nil, slots, service.NewBillingService(cfg, nil), nil, billing, nil, upstream, &service.DeferredService{},
			nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		)
		h := handler.NewGatewayHandler(gateway, nil, nil, nil, users, slots, billing, nil, keys, nil, nil, nil, nil, cfg, nil)
		router := gin.New()
		router.POST("/v1/messages", gin.HandlerFunc(middleware.NewAPIKeyAuthMiddleware(keys, nil, cfg)), h.Messages)
		router.POST("/v1beta/models/fixture", middleware.APIKeyAuthGoogle(keys, cfg), func(c *gin.Context) {
			key, ok := middleware.GetAPIKeyFromContext(c)
			require.True(t, ok)
			require.Zero(t, key.User.Balance)
			if err := billing.CheckBillingEligibility(c.Request.Context(), key.User, key, key.Group, nil, ""); err != nil {
				require.ErrorIs(t, err, service.ErrEnterpriseQuotaExceeded)
				c.Status(http.StatusTooManyRequests)
				return
			}
			c.Status(http.StatusOK)
		})
		request := func(path string, key *service.APIKey, expected int, message string) {
			t.Helper()
			recorder := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"model":"claude-opus-4.5","max_tokens":16,"messages":[{"role":"user","content":"hello"}]}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("x-api-key", key.Key)
			router.ServeHTTP(recorder, req)
			require.Equal(t, expected, recorder.Code, "gateway %s", path)
			if message != "" {
				require.Contains(t, recorder.Body.String(), message)
			}
		}
		request("/v1/messages", subKey, http.StatusForbidden, "企业或成员授权范围")
		request("/v1beta/models/fixture", subKey, http.StatusForbidden, "企业或成员授权范围")
		request("/v1beta/models/fixture", memberKey, http.StatusOK, "")
		request("/v1/messages", memberKey, http.StatusOK, "msg_1")
		request("/v1/messages", memberKey, http.StatusTooManyRequests, "个人额度已用完")
		request("/v1beta/models/fixture", memberKey, http.StatusTooManyRequests, "")
		require.Equal(t, 1, upstream.calls)
		require.Zero(t, count(memberKey))
		wallet, err := repo.GetByID(ctx, owner.UserID)
		require.NoError(t, err)
		require.Equal(t, 970.0, wallet.Balance)
		spending, err := repo.EnterpriseSpending(ctx, member.UserID)
		require.NoError(t, err)
		require.Equal(t, 30.0, spending.DailyUsed)
		require.Equal(t, 30.0, spending.TotalUsed)
		filter := service.EnterpriseReportFilter{Start: time.Now().Add(-24 * time.Hour), Cutoff: time.Now().Add(time.Minute), Person: member.UserID, Size: 1, Page: 1}
		asAdmin, err := repo.EnterpriseUsage(ctx, member, filter, false)
		require.NoError(t, err)
		_, err = repo.EnterpriseFinance(ctx, member, filter)
		require.NoError(t, err)
		raw, err := repo.EnterpriseUsage(ctx, owner, filter, false)
		require.NoError(t, err)
		require.JSONEq(t, string(asAdmin), string(raw))
		var report struct {
			Total struct {
				Cost     float64
				Requests int
			}
			Keys []struct {
				ID   int64
				Cost float64
			}
		}
		require.NoError(t, json.Unmarshal(raw, &report))
		require.Equal(t, 30.0, report.Total.Cost)
		require.Equal(t, 1, report.Total.Requests)
		require.NotEmpty(t, report.Keys)
		require.Equal(t, 30.0, report.Keys[0].Cost)
		require.NotContains(t, string(raw), memberKey.Key)
		filter.Group = public.ID
		_, err = integrationDB.ExecContext(ctx, "UPDATE api_keys SET group_id=$1 WHERE id=$2", private.ID, memberKey.ID)
		require.NoError(t, err)
		historical, err := repo.EnterpriseUsage(ctx, owner, filter, false)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(historical, &report))
		require.Len(t, report.Keys, 1)
		require.Equal(t, 30.0, report.Keys[0].Cost)
		_, err = integrationDB.ExecContext(ctx, "UPDATE api_keys SET group_id=$1 WHERE id=$2", public.ID, memberKey.ID)
		require.NoError(t, err)
		filter.Key = memberKey.ID
		raw, err = repo.EnterpriseUsage(ctx, owner, filter, true)
		require.NoError(t, err)
		var records []struct {
			UserID int64
			Cost   float64
		}
		require.NoError(t, json.Unmarshal(raw, &records))
		require.Len(t, records, 1)
		require.Equal(t, member.UserID, records[0].UserID)
		require.Equal(t, 30.0, records[0].Cost)
		filter.Person = other.UserID
		raw, err = repo.EnterpriseUsage(ctx, owner, filter, true)
		require.NoError(t, err)
		require.JSONEq(t, "[]", string(raw))
		raw, err = repo.EnterpriseFinance(ctx, owner, filter)
		require.NoError(t, err)
		var walletReport struct{ Balance, Cost float64 }
		require.NoError(t, json.Unmarshal(raw, &walletReport))
		require.Equal(t, 970.0, walletReport.Balance)
		require.Equal(t, 30.0, walletReport.Cost)
		limited := mustCreateApiKey(t, client, &service.APIKey{UserID: member.UserID, GroupID: &public.ID, Quota: 10, RateLimit1d: 20})
		_, err = integrationDB.ExecContext(ctx, `UPDATE api_keys SET quota_used=9, usage_1d=3, window_1d_start=NOW() WHERE id=$1`, limited.ID)
		require.NoError(t, err)
		usage, err := repo.EnterpriseKeyUsage(ctx, member.UserID, limited.ID)
		require.NoError(t, err)
		require.Equal(t, *spending, usage.Spending)
		require.Equal(t, 10.0, usage.Quota)
		require.Equal(t, 9.0, usage.Windows.QuotaUsed)
		require.Equal(t, 3.0, usage.Windows.EffectiveUsage1d())
		_, err = repo.EnterpriseKeyUsage(ctx, owner.UserID, limited.ID)
		require.Error(t, err)
		var actual float64
		require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT actual_cost FROM usage_logs WHERE user_id=$1 AND api_key_id=$2 AND account_id=$3`, member.UserID, memberKey.ID, account.ID).Scan(&actual))
		require.Equal(t, 30.0, actual)
		cfg.RunMode = config.RunModeSimple
		request("/v1/messages", subKey, http.StatusForbidden, "企业或成员授权范围")
		request("/v1/messages", memberKey, http.StatusOK, "msg_1")
		cfg.SimpleModeKeyRateLimitEnabled = true
		_, err = integrationDB.ExecContext(ctx, `UPDATE api_keys SET usage_1d=20 WHERE id=$1`, limited.ID)
		require.NoError(t, err)
		request("/v1/messages", limited, http.StatusTooManyRequests, service.ErrAPIKeyRateLimit1dExceeded.Message)
		cfg.SimpleModeKeyRateLimitEnabled = false
		require.Equal(t, 2, upstream.calls)
		cfg.RunMode = config.RunModeStandard
		wallet, err = repo.GetByID(ctx, owner.UserID)
		require.NoError(t, err)
		require.Equal(t, 970.0, wallet.Balance)
		spending, err = repo.EnterpriseSpending(ctx, member.UserID)
		require.NoError(t, err)
		require.Equal(t, 30.0, spending.TotalUsed)
		require.Equal(t, 30.0, spending.DailyUsed)
		// Return to the original fixture for the charge and failure subtests.
		_, err = integrationDB.ExecContext(ctx, `UPDATE users SET balance=123.45, restrict_public_groups=false WHERE id=$1`, owner.UserID)
		require.NoError(t, err)
		_, err = users.SaveEnterpriseMember(ctx, owner, member.UserID, service.EnterpriseSettings{})
		require.NoError(t, err)
		var follow []int64
		_, err = users.SaveEnterpriseMember(ctx, owner, member.UserID, service.EnterpriseSettings{Total: &total, Daily: &daily, Concurrency: 500, Groups: &follow})
		require.NoError(t, err)
	})

	t.Run("shared_wallet_and_quota", func(t *testing.T) {
		configData.APIKeyAuth.L2TTLSeconds = 60
		keys := NewAPIKeyRepository(client, integrationDB)
		keyService := service.NewAPIKeyService(keys, repo, nil, nil, nil, NewAPIKeyCache(rdb), configData)
		newKey := func(name string) *service.APIKey {
			key := mustCreateApiKey(t, client, &service.APIKey{UserID: member.UserID, Key: tag + "-" + name})
			// Read twice to exercise both the database projection and the cached snapshot.
			var loaded *service.APIKey
			for i := 0; i < 2; i++ {
				var err error
				loaded, err = keyService.GetByKey(ctx, key.Key)
				require.NoError(t, err)
				require.Equal(t, owner.UserID, loaded.User.BalancePayerID())
				require.Equal(t, member.UserID, loaded.User.ID)
				require.Zero(t, loaded.User.Balance)
			}
			return loaded
		}
		a, b := newKey("a"), newKey("b")
		reads := &countedEnterpriseQuotaRepo{userRepository: repo}
		billing := service.NewBillingCacheService(cache, reads, nil, nil, nil, nil, configData, nil)
		t.Cleanup(billing.Stop)
		require.NoError(t, cache.SetUserBalance(ctx, owner.UserID, 123.45))
		admit := func(key *service.APIKey) error {
			return billing.CheckBillingEligibility(ctx, key.User, key, nil, nil, "")
		}
		quotaCache := cache.(service.EnterpriseQuotaCache)
		require.NoError(t, quotaCache.InvalidateEnterpriseQuota(ctx, member.UserID))
		require.NoError(t, admit(a))
		require.NoError(t, admit(b))
		require.Equal(t, int32(1), reads.calls.Load())
		// A concurrency-only change must not replace the existing decision.
		ttlBefore, err := rdb.PTTL(ctx, enterpriseQuotaKey(member.UserID)).Result()
		require.NoError(t, err)
		sameDaily := daily + 0.000000001
		_, err = users.SaveEnterpriseMember(ctx, owner, member.UserID, service.EnterpriseSettings{Daily: &sameDaily, Total: &total, Concurrency: 49})
		require.NoError(t, err)
		ttlAfter, err := rdb.PTTL(ctx, enterpriseQuotaKey(member.UserID)).Result()
		require.NoError(t, err)
		require.LessOrEqual(t, ttlAfter, ttlBefore)

		ledger := NewUsageBillingRepository(client, integrationDB)
		charge := func(key *service.APIKey, id string, cost float64) *service.UsageBillingCommand {
			return &service.UsageBillingCommand{UserID: member.UserID, PayerID: owner.UserID, APIKeyID: key.ID, RequestID: tag + "-" + id, BalanceCost: cost}
		}
		first := charge(a, "first", 1)
		result, err := ledger.Apply(ctx, first)
		require.NoError(t, err)
		require.True(t, result.Applied)
		require.False(t, result.EnterpriseQuotaExhausted)
		batch := []*service.UsageBillingCommand{first, charge(b, "zero", 0), charge(a, "second", 0.6), charge(b, "third", 0.6)}
		outcomes, err := ledger.ApplyBatch(ctx, batch)
		require.NoError(t, err)
		require.False(t, outcomes[0].Result.Applied)
		require.False(t, outcomes[2].Result.EnterpriseQuotaExhausted)
		require.True(t, outcomes[3].Result.EnterpriseQuotaExhausted)
		require.Equal(t, 121.25, *outcomes[3].Result.NewBalance)
		require.NoError(t, quotaCache.InvalidateEnterpriseQuota(ctx, member.UserID))
		require.ErrorIs(t, admit(b), service.ErrEnterpriseQuotaExceeded)
		require.ErrorIs(t, admit(a), service.ErrEnterpriseQuotaExceeded)
		require.Equal(t, int32(2), reads.calls.Load())
		spending, err := repo.EnterpriseSpending(ctx, member.UserID)
		require.NoError(t, err)
		require.Equal(t, 2.2, spending.DailyUsed)
		require.Equal(t, 2.2, spending.TotalUsed)
		require.Zero(t, *spending.Remaining())
		summary, err := repo.EnterpriseSummary(ctx, member)
		require.NoError(t, err)
		require.Equal(t, spending.DailyUsed, summary.Self.DailyUsed)
		require.Equal(t, spending.TotalUsed, summary.Self.TotalUsed)
		wallet, err := repo.GetByID(ctx, member.UserID)
		require.NoError(t, err)
		require.Zero(t, wallet.Balance)

		daily := 5.0
		saved, err := users.SaveEnterpriseMember(ctx, owner, member.UserID, service.EnterpriseSettings{Daily: &daily, Total: &total})
		require.NoError(t, err)
		require.Equal(t, 2.2, saved.DailyUsed)
		require.Equal(t, 2.2, saved.TotalUsed)
		require.NoError(t, admit(b))
		require.Equal(t, int32(2), reads.calls.Load())
		spending, err = repo.EnterpriseSpending(ctx, member.UserID)
		require.NoError(t, err)
		require.Equal(t, 2.8, *spending.Remaining())
		zero := 0.0
		_, err = users.SaveEnterpriseMember(ctx, owner, member.UserID, service.EnterpriseSettings{Daily: &zero})
		require.NoError(t, err)
		require.ErrorIs(t, admit(a), service.ErrEnterpriseQuotaExceeded)
		_, err = users.SaveEnterpriseMember(ctx, owner, member.UserID, service.EnterpriseSettings{})
		require.NoError(t, err)
		require.NoError(t, admit(a))
		result, err = ledger.Apply(ctx, charge(a, "unlimited", 1))
		require.NoError(t, err)
		require.False(t, result.EnterpriseQuotaExhausted)
		spending, err = repo.EnterpriseSpending(ctx, member.UserID)
		require.NoError(t, err)
		require.Nil(t, spending.Remaining())
		require.Zero(t, spending.DailyUsed)
		require.Zero(t, spending.TotalUsed)

		t.Run("concurrent_refill_and_expiration", func(t *testing.T) {
			require.NoError(t, quotaCache.InvalidateEnterpriseQuota(ctx, member.UserID))
			start := make(chan struct{})
			results := make(chan error, 100)
			for range 100 {
				go func() {
					<-start
					results <- admit(b)
				}()
			}
			close(start)
			var granted int
			for range 100 {
				if err := <-results; err == nil {
					granted++
				} else {
					require.ErrorIs(t, err, service.ErrEnterpriseQuotaUnavailable)
				}
			}
			require.Positive(t, granted)
			require.Equal(t, int32(3), reads.calls.Load())
			ttl, err := rdb.PTTL(ctx, enterpriseQuotaKey(member.UserID)).Result()
			require.NoError(t, err)
			require.Positive(t, ttl)
			require.LessOrEqual(t, ttl, time.Minute)
		})

		t.Run("periods_and_retry", func(t *testing.T) {
			_, err := users.SaveEnterpriseMember(ctx, owner, member.UserID, service.EnterpriseSettings{Daily: &daily, Total: &total})
			require.NoError(t, err)
			_, err = integrationDB.ExecContext(ctx, `UPDATE enterprise_members SET daily_start=current_date-1,
				total_start=(date_trunc('month',current_date)-interval '1 month')::date, daily_used=5, total_used=19 WHERE user_id=$1`, member.UserID)
			require.NoError(t, err)
			spending, err := repo.EnterpriseSpending(ctx, member.UserID)
			require.NoError(t, err)
			require.Zero(t, spending.DailyUsed)
			require.Zero(t, spending.TotalUsed)
			results := make(chan error, 2)
			for _, key := range []*service.APIKey{a, b} {
				go func() {
					_, err := ledger.Apply(ctx, charge(key, "concurrent", 1.5))
					results <- err
				}()
			}
			for range 2 {
				require.NoError(t, <-results)
			}
			spending, err = repo.EnterpriseSpending(ctx, member.UserID)
			require.NoError(t, err)
			require.Equal(t, 3.0, spending.DailyUsed)
			require.Equal(t, 3.0, spending.TotalUsed)
			ownerWallet, err := repo.GetByID(ctx, owner.UserID)
			require.NoError(t, err)
			require.Equal(t, 117.25, ownerWallet.Balance)
			otherCharge := charge(a, "wrong-company", 1)
			otherCharge.PayerID = other.UserID
			_, err = ledger.Apply(ctx, otherCharge)
			require.Error(t, err)
			otherWallet, err := repo.GetByID(ctx, other.UserID)
			require.NoError(t, err)
			require.Equal(t, 123.45, otherWallet.Balance)
		})

		t.Run("old_tokens_cannot_reopen_quota", func(t *testing.T) {
			require.NoError(t, quotaCache.InvalidateEnterpriseQuota(ctx, member.UserID))
			reserved, err := quotaCache.ReserveEnterpriseQuota(ctx, member.UserID, "load:old", 5*time.Second, false)
			require.NoError(t, err)
			require.True(t, reserved)
			require.NoError(t, quotaCache.InvalidateEnterpriseQuota(ctx, member.UserID))
			reserved, err = quotaCache.ReserveEnterpriseQuota(ctx, member.UserID, "save:new", 15*time.Second, true)
			require.NoError(t, err)
			require.True(t, reserved)
			published, err := quotaCache.PublishEnterpriseQuota(ctx, member.UserID, "load:old", service.EnterpriseQuotaAllowed, time.Minute)
			require.NoError(t, err)
			require.False(t, published)
			require.ErrorIs(t, admit(a), service.ErrEnterpriseQuotaUnavailable)
			require.NoError(t, quotaCache.InvalidateEnterpriseQuota(ctx, member.UserID))
			published, err = quotaCache.PublishEnterpriseQuota(ctx, member.UserID, "save:new", service.EnterpriseQuotaAllowed, time.Minute)
			require.NoError(t, err)
			require.False(t, published)
			_, state, err := quotaCache.EnterpriseAdmission(ctx, owner.UserID, member.UserID)
			require.NoError(t, err)
			require.Empty(t, state)
		})

		t.Run("late_charge_keeps_new_period", func(t *testing.T) {
			// Simulate a newer statement advancing the row while the older
			// charge waited on the shared wallet. The month and day are independent.
			_, err := integrationDB.ExecContext(ctx, `UPDATE enterprise_members SET daily_start=current_date+1,
				total_start=(date_trunc('month',current_date)+interval '1 month')::date,
				daily_used=0.5, total_used=1 WHERE user_id=$1`, member.UserID)
			require.NoError(t, err)
			_, err = ledger.Apply(ctx, charge(a, "late", 1.2))
			require.NoError(t, err)
			latest, err := repo.EnterpriseSpending(ctx, member.UserID)
			require.NoError(t, err)
			require.Equal(t, 0.5, latest.DailyUsed)
			require.Equal(t, 1.0, latest.TotalUsed)
			manual := false
			_, err = users.SaveEnterpriseMember(ctx, owner, member.UserID, service.EnterpriseSettings{Total: &total, Monthly: &manual})
			require.NoError(t, err)
			_, err = integrationDB.ExecContext(ctx, `UPDATE enterprise_members SET total_start=current_date-40 WHERE user_id=$1`, member.UserID)
			require.NoError(t, err)
			_, err = ledger.Apply(ctx, charge(a, "manual", 1.2))
			require.NoError(t, err)
			latest, err = repo.EnterpriseSpending(ctx, member.UserID)
			require.NoError(t, err)
			require.Equal(t, 2.2, latest.TotalUsed)
		})

		t.Run("two_members_and_overdraft", func(t *testing.T) {
			invite, err := users.SaveEnterpriseInvitation(ctx, owner, service.EnterpriseInvitationSettings{Uses: 1, Hours: 24}, false)
			require.NoError(t, err)
			_, second, err := auth.RegisterEmail(ctx, email(6), "fixture-password", "", "", "", "", invite.Code, service.OAuthRegistrationCaptcha{})
			require.NoError(t, err)
			_, err = users.SaveEnterpriseMember(ctx, owner, second.ID, service.EnterpriseSettings{Daily: &daily})
			require.NoError(t, err)
			staff := service.EnterpriseIdentity{UserID: second.ID, CompanyID: owner.UserID, Role: service.EnterpriseMember}
			filter := service.EnterpriseReportFilter{Start: time.Now().Add(-time.Hour), Cutoff: time.Now(), Page: 1, Size: 10}
			_, err = repo.EnterpriseUsage(ctx, staff, filter, false)
			require.ErrorIs(t, err, service.ErrEnterpriseForbidden)
			_, err = repo.EnterpriseFinance(ctx, staff, filter)
			require.ErrorIs(t, err, service.ErrEnterpriseForbidden)
			secondKey := mustCreateApiKey(t, client, &service.APIKey{UserID: second.ID, Key: tag + "-second-member"})
			secondCharge := charge(secondKey, "second-member", 5)
			secondCharge.UserID = second.ID
			_, err = integrationDB.ExecContext(ctx, `UPDATE users SET balance_notify_enabled=true,balance_notify_threshold=CASE WHEN id=$1 THEN 110 WHEN id=$2 THEN 3 ELSE 1 END WHERE id IN ($1,$2,$3)`, owner.UserID, member.UserID, second.ID)
			require.NoError(t, err)
			batch, err := ledger.ApplyBatch(ctx, []*service.UsageBillingCommand{charge(a, "admin-batch", 3), secondCharge})
			require.NoError(t, err)
			require.False(t, batch[0].Result.EnterpriseQuotaExhausted)
			require.True(t, batch[1].Result.EnterpriseQuotaExhausted)
			require.Equal(t, 106.85, *batch[1].Result.NewBalance)
			require.Nil(t, batch[0].Result.EnterpriseAlert)
			alert := batch[1].Result.EnterpriseAlert
			require.NotNil(t, alert)
			require.True(t, alert.Company)
			require.Equal(t, owner.UserID, alert.CompanyID)
			require.NotEmpty(t, alert.Members)
			firstUsage, err := repo.EnterpriseSpending(ctx, member.UserID)
			require.NoError(t, err)
			require.Equal(t, 5.2, firstUsage.TotalUsed)
			secondUsage, err := repo.EnterpriseSpending(ctx, second.ID)
			require.NoError(t, err)
			require.Equal(t, 5.0, secondUsage.DailyUsed)
			overdraft := charge(a, "overdraft", 110)
			paid, err := ledger.Apply(ctx, overdraft)
			require.NoError(t, err)
			require.True(t, paid.BalanceOverdrafted)
			require.True(t, paid.EnterpriseQuotaExhausted)
			require.Equal(t, -3.15, *paid.NewBalance)
			retry, err := ledger.Apply(ctx, overdraft)
			require.NoError(t, err)
			require.False(t, retry.Applied)
			firstUsage, err = repo.EnterpriseSpending(ctx, member.UserID)
			require.NoError(t, err)
			require.Equal(t, 115.2, firstUsage.TotalUsed)
		})

		t.Run("manual_limit_keeps_spending", func(t *testing.T) {
			manual := false
			// Removing the limit and setting it again must not reset accumulated spending.
			_, err := users.SaveEnterpriseMember(ctx, owner, member.UserID, service.EnterpriseSettings{})
			require.NoError(t, err)
			saved, err := users.SaveEnterpriseMember(ctx, owner, member.UserID, service.EnterpriseSettings{Total: &total, Monthly: &manual})
			require.NoError(t, err)
			require.Equal(t, 115.2, saved.TotalUsed)
			require.Zero(t, *saved.Remaining())
			_, state, err := quotaCache.EnterpriseAdmission(ctx, owner.UserID, member.UserID)
			require.NoError(t, err)
			require.Equal(t, service.EnterpriseQuotaExceeded, state)
			higher := 200.0
			saved, err = users.SaveEnterpriseMember(ctx, owner, member.UserID, service.EnterpriseSettings{Total: &higher, Monthly: &manual})
			require.NoError(t, err)
			require.Equal(t, 115.2, saved.TotalUsed)
			require.Equal(t, 84.8, *saved.Remaining())
			_, state, err = quotaCache.EnterpriseAdmission(ctx, owner.UserID, member.UserID)
			require.NoError(t, err)
			require.Equal(t, service.EnterpriseQuotaAllowed, state)
		})
	})
}

type countedEnterpriseQuotaRepo struct {
	*userRepository
	calls atomic.Int32
}

func groupIDsForEnterpriseTest(groups []service.Group) []int64 {
	ids := make([]int64, 0, len(groups))
	for _, group := range groups {
		ids = append(ids, group.ID)
	}
	return ids
}

func (r *countedEnterpriseQuotaRepo) EnterpriseQuota(ctx context.Context, id int64) (service.EnterpriseQuotaState, error) {
	r.calls.Add(1)
	return r.userRepository.EnterpriseQuota(ctx, id)
}
