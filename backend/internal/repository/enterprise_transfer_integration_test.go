//go:build integration && !red_old

package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func TestEnterpriseTransferLimitsAndSettlement(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	repo := newUserRepositoryWithSQL(client, integrationDB)
	settings := NewSettingRepository(client)
	cfg := &config.Config{}
	quota := NewUserPlatformQuotaServiceAdapter(NewUserPlatformQuotaRepository(client))
	auth := service.NewAuthService(client, repo, nil, nil, cfg, service.NewSettingService(enterpriseSettingsFixture{}, cfg), nil, nil, nil, nil, nil, nil, quota)
	users := service.NewUserService(repo, settings, nil, NewBillingCache(testRedis(t)))
	tag := fmt.Sprintf("transfer-%d", time.Now().UnixNano())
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
	for _, key := range []string{service.SettingKeyEnterpriseTransferPersonalLimit, service.SettingKeyEnterpriseTransferCompanyLimit, service.SettingKeyEnterpriseMemberTotalLimit} {
		previous, err := settings.GetValue(ctx, key)
		if err == nil {
			t.Cleanup(func() { require.NoError(t, settings.Set(ctx, key, previous)) })
		} else {
			require.ErrorIs(t, err, service.ErrSettingNotFound)
			t.Cleanup(func() { require.NoError(t, settings.Delete(ctx, key)) })
		}
		require.NoError(t, settings.Delete(ctx, key))
	}
	create := func(n int, balance float64) *service.User {
		user := &service.User{Email: fmt.Sprintf("%s-%d@example.com", tag, n), Role: service.RoleUser, Status: service.StatusActive, Balance: balance}
		require.NoError(t, user.SetPassword("fixture-password"))
		require.NoError(t, repo.Create(ctx, user))
		return user
	}
	account := create(1, 20)
	owner := service.EnterpriseIdentity{UserID: account.ID, CompanyID: account.ID, Role: service.EnterpriseOwner}
	_, err := repo.OpenEnterprise(ctx, owner.UserID, "Test company", "fixture-password", "")
	require.NoError(t, err)
	link, err := users.SaveEnterpriseInvitation(ctx, owner, service.EnterpriseInvitationSettings{Uses: 5, Hours: 1}, false)
	require.NoError(t, err)
	preview := func(user *service.User) service.EnterpriseTransferPreview {
		result, err := auth.PreviewEnterpriseTransfer(ctx, user.ID, link.Code)
		require.NoError(t, err)
		return *result
	}
	submit := func(user *service.User, quote service.EnterpriseTransferPreview) (int64, error) {
		return auth.TransferEnterpriseUser(ctx, users, user, link.Code, "", quote, service.EnterpriseTransferAuthorization{Admin: true})
	}

	t.Run("site_owner_keeps_original_account", func(t *testing.T) {
		host := create(90, 0)
		quote := preview(host)
		site, err := NewPartnerRepository(client, cfg).CreateSite(ctx, host.ID, "test", map[string]string{})
		require.NoError(t, err)
		t.Cleanup(func() {
			for _, table := range []string{"partner_events", "partner_domains", "partner_wallets"} {
				_, err := integrationDB.ExecContext(ctx, "DELETE FROM "+table+" WHERE site_id=$1", site.ID)
				require.NoError(t, err)
			}
			_, err := integrationDB.ExecContext(ctx, "DELETE FROM partner_sites WHERE id=$1", site.ID)
			require.NoError(t, err)
		})
		_, err = auth.PreviewEnterpriseTransfer(ctx, host.ID, link.Code)
		require.ErrorIs(t, err, service.ErrEnterpriseTransferSite)
		_, err = submit(host, quote)
		require.ErrorIs(t, err, service.ErrEnterpriseTransferSite)
		kept, err := repo.GetByID(ctx, host.ID)
		require.NoError(t, err)
		require.Zero(t, kept.EnterpriseID)
	})
	first := create(2, 1.003)
	oldQuote := preview(first)
	require.Equal(t, "1", oldQuote.PersonalLimit.String())
	require.Equal(t, "10", oldQuote.CompanyLimit.String())
	_, err = submit(first, oldQuote)
	require.ErrorIs(t, err, service.ErrEnterpriseTransferBalance)
	require.NoError(t, settings.Set(ctx, service.SettingKeyEnterpriseTransferPersonalLimit, "1.5"))
	require.NoError(t, settings.Set(ctx, service.SettingKeyEnterpriseTransferCompanyLimit, "1.2"))
	quote := preview(first)
	require.Equal(t, "1.003", quote.Amount.String())
	daily := 23.5
	require.NoError(t, repo.SaveEnterpriseMemberDefaults(ctx, owner, service.EnterpriseMemberDefaults{Daily: &daily, Monthly: true}))
	require.NoError(t, settings.Set(ctx, service.SettingKeyEnterpriseMemberTotalLimit, "0"))
	_, err = submit(first, oldQuote)
	require.ErrorIs(t, err, service.ErrEnterpriseTransferChanged)
	_, err = repo.GetByID(ctx, first.ID)
	require.NoError(t, err)
	member, err := auth.TransferEnterpriseUser(ctx, users, first, link.Code, "", quote, service.EnterpriseTransferAuthorization{
		NewPassword: "fixture-new-password", EmailVerified: true,
	})
	require.NoError(t, err)
	require.NotEqual(t, first.ID, member)
	newAccount, err := repo.GetByEmail(ctx, first.Email)
	require.NoError(t, err)
	require.Equal(t, member, newAccount.ID)
	require.Equal(t, owner.UserID, newAccount.EnterpriseID)
	spending, err := repo.EnterpriseSpending(ctx, member)
	require.NoError(t, err)
	require.Equal(t, daily, *spending.Daily)
	require.Equal(t, 0.0, *spending.Total)
	state, err := repo.EnterpriseQuota(ctx, member)
	require.NoError(t, err)
	require.True(t, state.Exceeded)
	require.Zero(t, newAccount.Balance)
	require.True(t, newAccount.CheckPassword("fixture-new-password"))
	require.False(t, newAccount.CheckPassword("fixture-password"))
	limit, err := quota.GetByUserPlatform(ctx, member, service.PlatformOpenAI)
	require.NoError(t, err)
	require.NotNil(t, limit)
	require.NotNil(t, limit.WeeklyLimitUSD)
	require.Equal(t, 12.34, *limit.WeeklyLimitUSD)
	_, err = repo.GetByID(ctx, first.ID)
	require.ErrorIs(t, err, service.ErrUserNotFound)
	require.ErrorIs(t, repo.UpdateBalance(ctx, first.ID, 1), service.ErrUserNotFound)
	require.NoError(t, repo.RestoreRefundBalance(ctx, first.ID, 0.80))
	restored, err := repo.GetByIDIncludeDeleted(ctx, first.ID)
	require.NoError(t, err)
	require.Equal(t, 0.8, restored.Balance)
	require.NotNil(t, restored.DeletedAt)
	current, err := repo.GetByID(ctx, member)
	require.NoError(t, err)
	require.Zero(t, current.Balance)

	// Concurrent confirmations of the last 0.197 cannot both succeed.
	second, third := create(3, 0.8), create(4, 0.9)
	type result struct {
		member int64
		err    error
	}
	results := make(chan result, 2)
	for _, user := range []*service.User{second, third} {
		quote := preview(user)
		require.Equal(t, "0.197", quote.Amount.String())
		go func() {
			id, err := submit(user, quote)
			results <- result{id, err}
		}()
	}
	a, b := <-results, <-results
	if a.err != nil {
		a, b = b, a
	}
	require.NoError(t, a.err)
	require.ErrorIs(t, b.err, service.ErrEnterpriseTransferChanged)
	require.NoError(t, repo.Delete(ctx, a.member))
	next := create(5, 0.5)
	require.True(t, preview(next).Amount.IsZero())
	require.NoError(t, settings.Set(ctx, service.SettingKeyEnterpriseTransferCompanyLimit, "0"))
	require.True(t, preview(next).Amount.IsZero())
	require.NoError(t, settings.Set(ctx, service.SettingKeyEnterpriseTransferCompanyLimit, "2"))
	require.Equal(t, "0.5", preview(next).Amount.String())
	require.NoError(t, settings.Set(ctx, service.SettingKeyEnterpriseTransferPersonalLimit, "0"))
	_, err = submit(next, preview(next))
	require.ErrorIs(t, err, service.ErrEnterpriseTransferBalance)
	require.NoError(t, settings.Set(ctx, service.SettingKeyEnterpriseTransferPersonalLimit, "2"))
	negative := create(6, -0.25)
	require.True(t, preview(negative).Amount.IsZero())
	_, err = submit(negative, preview(negative))
	require.NoError(t, err)
	wallet, err := repo.GetByID(ctx, owner.UserID)
	require.NoError(t, err)
	require.Equal(t, 21.2, wallet.Balance)
	require.Zero(t, wallet.TotalRecharged)
	raw, err := repo.EnterpriseFinance(ctx, owner, service.EnterpriseReportFilter{Start: time.Now().Add(-time.Hour), Cutoff: time.Now().Add(time.Minute), Page: 1, Size: 10})
	require.NoError(t, err)
	var report struct {
		Income decimal.Decimal
		Items  []struct {
			Kind   string
			Amount decimal.Decimal
		}
	}
	require.NoError(t, json.Unmarshal(raw, &report))
	require.Equal(t, "1.2", report.Income.String())
	require.Len(t, report.Items, 2)
	require.Equal(t, "memberTransfer", report.Items[0].Kind)
	require.Equal(t, "0.197", report.Items[0].Amount.String())
}
