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
		require.ErrorIs(t, users.OpenEnterprise(ctx, actor, "Example", "wrong"), service.ErrEnterprisePassword)
		require.NoError(t, users.OpenEnterprise(ctx, actor, "Example", "example-password"))
		actor.CompanyID = actor.UserID
		actor.Role = service.EnterpriseOwner
		require.NoError(t, users.OpenEnterprise(ctx, actor, "Other", "example-password"))
		return actor
	}
	t.Cleanup(func() {
		for _, query := range []string{
			`DELETE FROM usage_logs WHERE request_id LIKE $1 OR user_id IN (SELECT id FROM users WHERE email LIKE $1)`,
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
	summary, err := repo.EnterpriseSummary(ctx, owner)
	require.NoError(t, err)
	require.Equal(t, "Example", summary.Name)
	require.Equal(t, 123.45, *summary.Balance)
	require.Equal(t, 500, *summary.Remaining)
	link, err := users.SaveEnterpriseInvitation(ctx, owner, service.EnterpriseInvitationSettings{Uses: 1, Hours: 24}, false)
	require.NoError(t, err)
	require.NoError(t, repo.RenameEnterprise(ctx, owner, "Renamed"))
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
	require.Zero(t, joined.Balance)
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
	adminLink, err := users.SaveEnterpriseInvitation(ctx, member, service.EnterpriseInvitationSettings{Uses: 2, Hours: 24}, false)
	require.NoError(t, err)
	_, _, err = auth.RegisterEmail(ctx, email(5), "fixture-password", "", "", "", "", adminLink.Code, service.OAuthRegistrationCaptcha{})
	require.ErrorIs(t, err, service.ErrEnterpriseCapacity)
	_, err = repo.GetByEmail(ctx, email(5))
	require.ErrorIs(t, err, service.ErrUserNotFound)
	require.NoError(t, repo.ChangeEnterpriseRole(ctx, owner, member.UserID, service.EnterpriseMember))
	_, _, err = auth.CheckEnterpriseInvitation(ctx, adminLink.Code)
	require.ErrorIs(t, err, service.ErrEnterpriseInvitation)
	_, err = users.SaveEnterpriseInvitation(ctx, member, service.EnterpriseInvitationSettings{Uses: 1, Hours: 24}, false)
	require.ErrorIs(t, err, service.ErrEnterpriseForbidden)
	require.NoError(t, repo.ChangeEnterpriseRole(ctx, owner, member.UserID, service.EnterpriseAdmin))
	_, _, err = auth.CheckEnterpriseInvitation(ctx, adminLink.Code)
	require.ErrorIs(t, err, service.ErrEnterpriseInvitation)
	require.ErrorIs(t, repo.ChangeEnterpriseRole(ctx, member, other.UserID, service.EnterpriseAdmin), service.ErrEnterpriseForbidden)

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
			secondKey := mustCreateApiKey(t, client, &service.APIKey{UserID: second.ID, Key: tag + "-second-member"})
			secondCharge := charge(secondKey, "second-member", 5)
			secondCharge.UserID = second.ID
			batch, err := ledger.ApplyBatch(ctx, []*service.UsageBillingCommand{charge(a, "admin-batch", 3), secondCharge})
			require.NoError(t, err)
			require.False(t, batch[0].Result.EnterpriseQuotaExhausted)
			require.True(t, batch[1].Result.EnterpriseQuotaExhausted)
			require.Equal(t, 106.85, *batch[1].Result.NewBalance)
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
