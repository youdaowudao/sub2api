//go:build integration && !red_old

package repository

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestPartnerWalletRedemption(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	accounts := newUserRepositoryWithSQL(client, integrationDB)
	sites := NewPartnerRepository(client, &config.Config{})
	codes := NewRedeemCodeRepository(client)
	settings := NewSettingRepository(client)
	key := service.SettingKeyPartnerPolicy
	old, err := settings.Get(ctx, key)
	if err != nil {
		require.ErrorIs(t, err, service.ErrSettingNotFound)
	}
	exec := func(q string, params ...any) {
		t.Helper()
		_, err := integrationDB.ExecContext(ctx, q, params...)
		require.NoError(t, err)
	}
	t.Cleanup(func() {
		if old != nil {
			require.NoError(t, settings.Set(ctx, key, old.Value))
		} else {
			exec("DELETE FROM settings WHERE key=$1", key)
		}
	})
	require.NoError(t, settings.Set(ctx, key, `{"enabled":true}`))
	manager := service.NewPartnerService(sites, codes)
	redeem := service.NewRedeemService(codes, accounts, nil, nil, nil, client, nil, nil)
	owner := mustCreateUser(t, client, &service.User{})
	other := mustCreateUser(t, client, &service.User{})
	outsider := mustCreateUser(t, client, &service.User{})
	a, err := sites.CreateSite(ctx, owner.ID, "age", map[string]string{})
	require.NoError(t, err)
	b, err := sites.CreateSite(ctx, other.ID, "age", map[string]string{})
	require.NoError(t, err)
	t.Cleanup(func() {
		for _, table := range []string{"partner_wallet_entries", "partner_events", "partner_domains"} {
			exec("DELETE FROM "+table+" WHERE site_id IN ($1,$2)", a.ID, b.ID)
		}
		exec("DELETE FROM redeem_codes WHERE partner_site_id IN ($1,$2) OR used_by=$3 AND type=$4", a.ID, b.ID, owner.ID, service.RedeemTypePartnerStock)
		exec("DELETE FROM auth_identities WHERE user_id IN (SELECT id FROM users WHERE partner_site_id IN ($1,$2))", a.ID, b.ID)
		exec("DELETE FROM users WHERE partner_site_id IN ($1,$2)", a.ID, b.ID)
		exec("DELETE FROM partner_sites WHERE id IN ($1,$2)", a.ID, b.ID)
	})
	customer := func(site *service.PartnerSite) (context.Context, int64) {
		scope := service.WithPartnerHost(ctx, &service.PartnerHost{ID: site.ID, Enabled: true})
		u := &service.User{Email: "wallet-" + uuid.NewString() + "@example.invalid", Role: service.RoleUser, Status: service.StatusActive, Concurrency: 2}
		require.NoError(t, accounts.Create(scope, u))
		return scope, u.ID
	}
	scopeA, uid := customer(a)
	scopeB, uidB := customer(b)
	balance := func(scope context.Context, id int64) float64 {
		u, err := accounts.GetByID(scope, id)
		require.NoError(t, err)
		return u.Balance
	}
	book := func(want float64, entries int64) {
		snapshot, err := manager.Workspace(ctx, owner.ID, false)
		require.NoError(t, err)
		require.Equal(t, want, snapshot.Site.WalletBalance)
		rows, total, err := manager.WalletEntries(ctx, owner.ID, 0, 50)
		require.NoError(t, err)
		require.Equal(t, entries, total)
		sum := 0.0
		for i := len(rows) - 1; i >= 0; i-- {
			sum += rows[i].Amount
			require.Equal(t, sum, rows[i].After)
		}
		require.Equal(t, want, sum)
	}
	personal := balance(ctx, owner.ID)
	sumBefore, err := codes.SumPositiveBalanceByUser(ctx, owner.ID)
	require.NoError(t, err)
	for _, face := range []float64{0, -1, 0.000000001} {
		_, err = manager.IssueBalanceCodes(ctx, owner.ID, 1, face)
		require.ErrorIs(t, err, service.ErrInvalidPartnerFaceValue)
	}
	issued, err := manager.IssueBalanceCodes(ctx, owner.ID, 3, 100)
	require.NoError(t, err)
	require.Len(t, issued, 3)
	require.Positive(t, issued[0].BatchID)
	require.Equal(t, issued[1].BatchID, issued[0].BatchID)
	book(0, 0)
	_, err = redeem.Redeem(scopeB, uidB, issued[0].Code)
	require.ErrorIs(t, err, service.ErrRedeemCodeNotFound)
	_, err = redeem.Redeem(ctx, owner.ID, issued[0].Code)
	require.ErrorIs(t, err, service.ErrRedeemCodeNotFound)
	_, err = redeem.Redeem(scopeA, uid, issued[0].Code)
	require.ErrorIs(t, err, service.ErrPartnerWalletShort)
	require.Zero(t, balance(scopeA, uid))
	require.Zero(t, balance(scopeB, uidB))
	_, err = manager.VoidBalanceCodes(ctx, other.ID, []int64{issued[0].ID})
	require.ErrorIs(t, err, service.ErrRedeemCodeNotFound)
	outside, total, err := manager.BalanceCodes(ctx, other.ID, issued[0].BatchID, 0, 0)
	require.NoError(t, err)
	require.Empty(t, outside)
	require.Zero(t, total)
	book(0, 0)
	stock := func(amount float64) string {
		code := &service.RedeemCode{Type: service.RedeemTypePartnerStock, Code: uuid.NewString()[:30], Status: service.StatusUnused, Value: amount}
		require.NoError(t, codes.Create(ctx, code))
		t.Cleanup(func() {
			exec("DELETE FROM partner_wallet_entries WHERE code_id=$1", code.ID)
			exec("DELETE FROM redeem_codes WHERE id=$1", code.ID)
		})
		return code.Code
	}
	topUp := stock(100)
	_, err = redeem.Redeem(ctx, owner.ID, topUp)
	require.ErrorIs(t, err, service.ErrRedeemCodeNotFound)
	_, err = redeem.RedeemPartnerStock(ctx, outsider.ID, topUp)
	require.ErrorIs(t, err, service.ErrRedeemCodeNotFound)
	_, err = redeem.Redeem(scopeA, uid, topUp)
	require.ErrorIs(t, err, service.ErrRedeemCodeNotFound)
	receipt, err := redeem.RedeemPartnerStock(ctx, owner.ID, topUp)
	require.NoError(t, err)
	require.Equal(t, 100.0, receipt.WalletBalance)
	_, err = redeem.RedeemPartnerStock(ctx, owner.ID, topUp)
	require.Error(t, err)
	book(100, 1)
	require.Equal(t, personal, balance(ctx, owner.ID))
	sumAfter, err := codes.SumPositiveBalanceByUser(ctx, owner.ID)
	require.NoError(t, err)
	require.Equal(t, sumBefore, sumAfter)
	// Only one code can spend the last 100. A failed claim must roll back.
	results := make(chan error, 2)
	for _, entry := range issued[:2] {
		go func(v string) { _, err := redeem.Redeem(scopeA, uid, v); results <- err }(entry.Code)
	}
	first, second := <-results, <-results
	if first == nil {
		first, second = second, first
	}
	require.NoError(t, second)
	require.ErrorIs(t, first, service.ErrPartnerWalletShort)
	require.Equal(t, 100.0, balance(scopeA, uid))
	book(0, 2)
	page, count, err := manager.BalanceCodes(ctx, owner.ID, 0, 0, 10)
	require.NoError(t, err)
	require.EqualValues(t, 3, count)
	var used int
	for _, row := range page {
		if row.UsedBy != nil {
			used++
			require.Equal(t, uid, *row.UsedBy)
			require.NotNil(t, row.UsedAt)
		}
	}
	require.Equal(t, 1, used)
	_, err = redeem.RedeemPartnerStock(ctx, owner.ID, stock(100))
	require.NoError(t, err)
	shared := issued[2].Code
	for range 2 {
		go func() { _, err := redeem.Redeem(scopeA, uid, shared); results <- err }()
	}
	first, second = <-results, <-results
	if first == nil {
		first, second = second, first
	}
	require.NoError(t, second)
	require.Error(t, first)
	book(0, 4)
	// Exporting a stock batch must never return a used or another batch's code.
	extra, err := manager.IssueBalanceCodes(ctx, owner.ID, 2, 50)
	require.NoError(t, err)
	_, err = manager.VoidBalanceCodes(ctx, owner.ID, []int64{extra[0].ID})
	require.NoError(t, err)
	inventory, available, err := manager.BalanceCodes(ctx, owner.ID, extra[0].BatchID, 0, 0)
	require.NoError(t, err)
	require.EqualValues(t, 1, available)
	require.Len(t, inventory, 1)
	require.Equal(t, extra[1].ID, inventory[0].ID)
	entries, _, err := manager.WalletEntries(ctx, owner.ID, 0, 10)
	require.NoError(t, err)
	require.NotEmpty(t, entries)
	require.NotNil(t, entries[0].CodeID)
	require.Equal(t, issued[2].ID, *entries[0].CodeID)
	require.NotNil(t, entries[1].CodeID)
	require.ErrorIs(t, codes.Delete(ctx, *entries[1].CodeID), service.ErrRedeemCodeNotFound)
	require.Equal(t, 200.0, balance(scopeA, uid))
	require.Equal(t, personal, balance(ctx, owner.ID))
	otherPage, otherCount, err := manager.WalletEntries(ctx, other.ID, 0, 10)
	require.NoError(t, err)
	require.Empty(t, otherPage)
	require.Zero(t, otherCount)
}
