//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type enterpriseSettingsFixture struct{ service.SettingRepository }

func (enterpriseSettingsFixture) GetMultiple(_ context.Context, _ []string) (map[string]string, error) {
	return map[string]string{service.SettingKeyRegistrationEnabled: "true", service.SettingKeyRegistrationRepeatIPVerifyEnabled: "false", service.SettingKeyRegistrationOverseasVerifyEnabled: "false"}, nil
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
	users := service.NewUserService(repo, nil, nil, nil)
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
	require.ErrorIs(t, users.SaveEnterpriseMember(ctx, other, member.UserID, service.EnterpriseSettings{}), service.ErrEnterpriseForbidden)
	require.ErrorIs(t, users.SaveEnterpriseMember(ctx, owner, member.UserID, service.EnterpriseSettings{Concurrency: 501}), service.ErrEnterpriseCapacity)
	total := 19.0
	daily := 2.0
	require.NoError(t, users.SaveEnterpriseMember(ctx, owner, member.UserID, service.EnterpriseSettings{Total: &total, Daily: &daily, Concurrency: 500}))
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
}
