//go:build integration && !red_old

package repository

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestPartnerOwnerTransfer(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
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
	owner := mustCreateUser(t, client, &service.User{})
	outsider := mustCreateUser(t, client, &service.User{})
	a, err := sites.CreateSite(ctx, owner.ID, "age", map[string]string{})
	require.NoError(t, err)
	t.Cleanup(func() {
		for _, table := range []string{"partner_wallet_entries", "partner_events", "partner_domains"} {
			exec("DELETE FROM "+table+" WHERE site_id=$1", a.ID)
		}
		exec("DELETE FROM partner_sites WHERE id=$1", a.ID)
		exec("DELETE FROM redeem_codes WHERE used_by=$1", owner.ID)
		exec("DELETE FROM payment_orders WHERE user_id=$1", owner.ID)
	})
	_, err = sites.OwnerTransfer(ctx, outsider.ID)
	require.ErrorIs(t, err, service.ErrPartnerSiteNotFound)
	_, err = sites.TransferToWallet(ctx, outsider.ID, a.ID, 1)
	require.ErrorIs(t, err, service.ErrPartnerSiteNotFound)
	_, err = sites.TransferToWallet(ctx, owner.ID, a.ID+1, 1)
	require.ErrorIs(t, err, service.ErrPartnerSiteNotFound)
	exec("UPDATE users SET balance=130 WHERE id=$1", owner.ID)
	for _, kind := range []string{"balance", "admin_balance"} {
		code := &service.RedeemCode{Code: uuid.NewString()[:30], Type: kind, Value: 50, Status: "used", UsedBy: &owner.ID}
		require.NoError(t, codes.Create(ctx, code))
	}
	check := func(max, pending float64) *service.PartnerOwnerTransfer {
		t.Helper()
		info, err := sites.OwnerTransfer(ctx, owner.ID)
		require.NoError(t, err)
		require.Equal(t, max, info.Available)
		require.Equal(t, pending, info.Pending)
		return info
	}
	require.Zero(t, check(100, 0).EntryID)
	// An arbitrary personal balance is not a recharge. The failed attempt is free.
	_, err = sites.TransferToWallet(ctx, owner.ID, a.ID, 100.00000001)
	require.ErrorIs(t, err, service.ErrPartnerOwnerLimit)
	exec("UPDATE users SET balance=80 WHERE id=$1", owner.ID)
	exec(`INSERT INTO payment_orders(user_id,amount,pay_amount,order_type,status,refund_amount,out_trade_no,expires_at)
 VALUES($1,20,20,'balance','REFUND_REQUESTED',20,$2,now())`, owner.ID, uuid.NewString())
	require.Zero(t, check(60, 20).EntryID)
	_, err = sites.TransferToWallet(ctx, owner.ID, a.ID, 80)
	require.ErrorIs(t, err, service.ErrPartnerOwnerLimit)
	require.Equal(t, float64(80), check(60, 20).Personal)

	// When a pending provider refund already held 20, the remaining 60 is free.
	exec("UPDATE payment_orders SET status='REFUND_PENDING' WHERE user_id=$1", owner.ID)
	exec("UPDATE users SET balance=60 WHERE id=$1", owner.ID)
	check(60, 0)
	exec("UPDATE partner_sites SET state='paused' WHERE id=$1", a.ID)
	require.True(t, check(60, 0).Enabled)
	require.NoError(t, settings.Set(ctx, key, `{"enabled":false}`))
	require.True(t, check(60, 0).Enabled)

	// The same account can operate a site and a company. This transfer now
	// debits the company wallet and must appear in its finance statement.
	repo := newUserRepositoryWithSQL(client, integrationDB)
	require.NoError(t, owner.SetPassword("fixture-password"))
	exec("UPDATE users SET password_hash=$1 WHERE id=$2", owner.PasswordHash, owner.ID)
	_, err = repo.OpenEnterprise(ctx, owner.ID, "Test company", "fixture-password", "")
	require.NoError(t, err)
	t.Cleanup(func() {
		exec("UPDATE users SET enterprise_id=NULL,enterprise_role=NULL WHERE id=$1", owner.ID)
		exec("DELETE FROM enterprises WHERE owner_id=$1", owner.ID)
	})
	type reply struct {
		receipt *service.PartnerOwnerTransfer
		err     error
	}
	replies := make(chan reply, 2)
	var start sync.WaitGroup
	start.Add(2)
	for _, value := range []float64{50.00000001, 50.00000002} {
		go func(amount float64) {
			start.Done()
			start.Wait()
			receipt, err := sites.TransferToWallet(ctx, owner.ID, a.ID, amount)
			replies <- reply{receipt, err}
		}(value)
	}
	one, two := <-replies, <-replies
	require.NoError(t, one.err)
	require.NoError(t, two.err)
	first := one.receipt
	require.NotEqual(t, first.Replayed, two.receipt.Replayed)
	require.Equal(t, first.EntryID, two.receipt.EntryID)
	require.Equal(t, first.Amount, two.receipt.Amount)
	require.Contains(t, []float64{50.00000001, 50.00000002}, first.Amount)
	require.Equal(t, first.Amount, first.Wallet)
	require.InDelta(t, 60-first.Amount, first.Personal, 1e-9)
	require.Equal(t, first.EntryID, check(0, 0).EntryID)
	require.Equal(t, first.Wallet, check(0, 0).Wallet)
	require.Equal(t, first.Personal, check(0, 0).Personal)
	// Replenishment can still change the current wallet without resetting the receipt.
	stock := &service.RedeemCode{Code: uuid.NewString()[:30], Type: service.RedeemTypePartnerStock, Status: service.StatusUnused, Value: 10}
	require.NoError(t, codes.Create(ctx, stock))
	redeem := service.NewRedeemService(codes, newUserRepositoryWithSQL(client, integrationDB), nil, nil, nil, client, nil, nil)
	_, err = redeem.RedeemPartnerStock(ctx, owner.ID, stock.Code)
	require.NoError(t, err)
	replay, err := sites.TransferToWallet(ctx, owner.ID, a.ID, 1)
	require.NoError(t, err)
	require.True(t, replay.Replayed)
	require.Equal(t, first.EntryID, replay.EntryID)
	require.InDelta(t, first.Amount+10, replay.Wallet, 1e-9)
	entries, total, err := sites.ListWalletEntries(ctx, owner.ID, 0, 10)
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.Len(t, entries, 2)
	require.Equal(t, first.EntryID, entries[1].ID)
	require.Equal(t, first.Amount, entries[1].After)
	data, err := repo.EnterpriseFinance(ctx, service.EnterpriseIdentity{UserID: owner.ID, CompanyID: owner.ID, Role: service.EnterpriseOwner},
		service.EnterpriseReportFilter{Start: time.Now().Add(-time.Hour), Cutoff: time.Now().Add(time.Hour), Page: 1, Size: 10})
	require.NoError(t, err)
	var ledger struct {
		Items []struct {
			Kind   string
			Amount float64
		}
	}
	require.NoError(t, json.Unmarshal(data, &ledger))
	require.Len(t, ledger.Items, 1)
	require.Equal(t, "siteTransfer", ledger.Items[0].Kind)
	require.InDelta(t, -first.Amount, ledger.Items[0].Amount, 1e-9)
	require.Equal(t, first.Personal, check(0, 0).Personal)
	totalRecharge, err := codes.SumPositiveBalanceByUser(ctx, owner.ID)
	require.NoError(t, err)
	require.Equal(t, float64(100), totalRecharge)
}
