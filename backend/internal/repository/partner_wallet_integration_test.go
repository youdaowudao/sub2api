//go:build integration && !red_old

package repository

import (
	"context"
	"fmt"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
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
		for _, table := range []string{"partner_usage_debt", "partner_hourly_usage", "partner_wallet_entries", "partner_events", "partner_domains"} {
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
	transfer := func(customer int64, operation service.PartnerCustomerTransfer) (*service.PartnerTransferResult, error) {
		return (&service.UserService{}).TransferPartnerCustomerBalance(ctx, manager, owner.ID, customer, operation)
	}
	// Isolate two collection sources: 70 received by main and 30 self-funded.
	_, err = redeem.RedeemPartnerStock(ctx, owner.ID, stock(30))
	require.NoError(t, err)
	_, mixed := customer(a)
	exec("UPDATE users SET balance=70 WHERE id=$1", mixed)
	add := service.PartnerCustomerTransfer{RequestID: uuid.NewString(), Action: service.PartnerCustomerFund, Amount: 30}
	_, err = transfer(uidB, add)
	require.ErrorIs(t, err, service.ErrUserNotFound)
	added, err := transfer(mixed, add)
	require.NoError(t, err)
	require.Equal(t, 100.0, added.CustomerBalance)
	require.Zero(t, added.WalletBalance)
	again, err := transfer(mixed, add)
	require.NoError(t, err)
	require.True(t, again.Replayed)
	require.Equal(t, added.ID, again.ID)
	add.Amount = 25
	_, err = transfer(mixed, add)
	require.ErrorIs(t, err, service.ErrPartnerRequestMismatch)
	book(0, 6)
	orders, n, err := manager.CustomerReceipts(ctx, owner.ID, mixed, 0, 20)
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	require.Equal(t, added.ID, orders[0].ID)
	require.Equal(t, 30.0, orders[0].Available)
	wrong, _, err := manager.CustomerReceipts(ctx, other.ID, mixed, 0, 10)
	require.NoError(t, err)
	require.Empty(t, wrong)
	refund := service.PartnerCustomerTransfer{RequestID: uuid.NewString(), Action: service.PartnerCustomerReturn, SourceID: added.ID, Amount: 20, Reason: "  manual return  "}
	_, err = transfer(uidB, refund)
	require.Error(t, err)
	wrongOrder := refund
	// A valid self-collected receipt of another customer is also ineligible.
	wrongOrder.SourceID = entries[0].ID
	_, err = transfer(mixed, wrongOrder)
	require.ErrorIs(t, err, service.ErrPartnerRecoveryLimit)
	// Removing only the last address has the same effect as pausing.
	const onlyB = `{"enabled":true,"verified_sites":[{"site_id":"main","web":["https://main.example"]},{"site_id":"%d","api":["https://api.b.example"]}]}`
	require.NoError(t, settings.Set(ctx, key, fmt.Sprintf(onlyB, b.ID)))
	_, err = manager.IssueBalanceCodes(ctx, owner.ID, 1, 1)
	require.Error(t, err)
	_, err = manager.IssueBalanceCodes(ctx, other.ID, 1, 1)
	require.NoError(t, err)
	loaded, err := sites.FindSiteByHost(ctx, a.Host)
	require.NoError(t, err)
	require.False(t, loaded.Enabled)
	loaded, err = sites.FindSiteByHost(ctx, b.Host)
	require.NoError(t, err)
	require.True(t, loaded.Enabled)
	require.Empty(t, loaded.ToolProfile.WebOrigin)
	require.Equal(t, "https://api.b.example", loaded.ToolProfile.APIOrigin)
	require.NoError(t, settings.Set(ctx, key, `{"enabled":true}`))
	// Pausing blocks new business but the owner can reverse a prior credit.
	exec("UPDATE partner_sites SET state='paused' WHERE id=$1", a.ID)
	_, err = manager.IssueBalanceCodes(ctx, owner.ID, 1, 1)
	require.Error(t, err)
	got, err := transfer(mixed, refund)
	exec("UPDATE partner_sites SET state='active' WHERE id=$1", a.ID)
	require.NoError(t, err)
	require.Equal(t, 80.0, got.CustomerBalance)
	require.Equal(t, 20.0, got.WalletBalance)
	for _, pauseAll := range []bool{false, true} {
		if pauseAll {
			require.NoError(t, settings.Set(ctx, key, `{"enabled":false}`))
		} else {
			exec("UPDATE partner_sites SET state='paused' WHERE id=$1", a.ID)
		}
		blocked := add
		blocked.RequestID = uuid.NewString()
		blocked.Amount = 1
		_, err = transfer(mixed, blocked)
		require.ErrorIs(t, err, service.ErrPartnerTransferPaused)
		tooMuch := refund
		tooMuch.RequestID = uuid.NewString()
		_, err = transfer(mixed, tooMuch)
		require.ErrorIs(t, err, service.ErrPartnerRecoveryLimit)
		readback, readErr := transfer(mixed, refund)
		require.NoError(t, readErr)
		require.True(t, readback.Replayed)
		require.Equal(t, got.ID, readback.ID)
		require.Equal(t, 80.0, readback.CustomerBalance)
		require.Equal(t, 20.0, readback.WalletBalance)
		if pauseAll {
			require.NoError(t, settings.Set(ctx, key, `{"enabled":true}`))
		} else {
			exec("UPDATE partner_sites SET state='active' WHERE id=$1", a.ID)
		}
	}
	duplicate, err := transfer(mixed, refund)
	require.NoError(t, err)
	require.True(t, duplicate.Replayed)
	require.Equal(t, got.ID, duplicate.ID)
	replay, err := transfer(mixed, service.PartnerCustomerTransfer{RequestID: add.RequestID, Action: add.Action, Amount: 30, Reason: add.Reason})
	require.NoError(t, err)
	require.True(t, replay.Replayed)
	require.Equal(t, added.ID, replay.ID)
	require.Equal(t, 20.0, replay.WalletBalance)
	require.Equal(t, 80.0, replay.CustomerBalance)
	refund.RequestID = uuid.NewString()
	_, err = transfer(mixed, refund)
	require.ErrorIs(t, err, service.ErrPartnerRecoveryLimit)
	book(20, 7)
	exec("UPDATE users SET balance=7 WHERE id=$1", mixed)
	refund.Amount = 10
	_, err = transfer(mixed, refund)
	require.ErrorIs(t, err, service.ErrPartnerRecoveryLimit)
	require.Equal(t, 7.0, balance(scopeA, mixed))
	book(20, 7)
	refund.Amount = 7
	for i := 0; i < 2; i++ {
		op := refund
		op.RequestID = uuid.NewString()
		go func() { _, err := transfer(mixed, op); results <- err }()
	}
	first, second = <-results, <-results
	if first == nil {
		first, second = second, first
	}
	require.NoError(t, second)
	require.ErrorIs(t, first, service.ErrPartnerRecoveryLimit)
	require.Zero(t, balance(scopeA, mixed))
	require.Zero(t, balance(scopeB, uidB))
	book(27, 8)
	orders, n, err = manager.CustomerReceipts(ctx, owner.ID, mixed, 0, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	require.Equal(t, 27.0, orders[0].Recovered)
	// Restocking alone is not sufficient proof of a refundable customer payment.
	// Replenish available funds in another order, then reverse only the remainder.
	exec("UPDATE users SET balance=70 WHERE id=$1", mixed)
	refund.Amount = 4
	refund.RequestID = uuid.NewString()
	_, err = transfer(mixed, refund)
	require.ErrorIs(t, err, service.ErrPartnerRecoveryLimit)
	refund.Amount = 3
	last, err := transfer(mixed, refund)
	require.NoError(t, err)
	require.Equal(t, 67.0, last.CustomerBalance)
	require.Equal(t, 30.0, last.WalletBalance)

	orders, n, err = manager.CustomerReceipts(ctx, owner.ID, mixed, 0, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	require.Equal(t, 30.0, orders[0].Recovered)
	require.Zero(t, orders[0].Available)
	// A station-issued voucher is the other eligible source.
	refund.SourceID = entries[0].ID
	refund.Amount = 5
	refund.RequestID = uuid.NewString()
	reverseCode, err := transfer(uid, refund)
	require.NoError(t, err)
	require.Equal(t, 195.0, reverseCode.CustomerBalance)
	require.Equal(t, 35.0, reverseCode.WalletBalance)
	book(35, 10)
	orders, n, err = manager.CustomerReceipts(ctx, owner.ID, uid, 0, 10)
	require.NoError(t, err)
	require.EqualValues(t, 2, n)
	require.Equal(t, 5.0, orders[0].Recovered)
	require.Equal(t, 95.0, orders[0].Available)
	require.Equal(t, personal, balance(ctx, owner.ID))
	var changes int
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*) FROM partner_events WHERE site_id=$1 AND action IN ('customer_fund','customer_return')", a.ID).Scan(&changes))
	require.Equal(t, 5, changes)

	// One consumption, 30 paid now and 66 later. Post both kinds of credit
	// through the same real entry points as the owner and the customer.
	scope, debtor := customer(a)
	_, err = redeem.RedeemPartnerStock(ctx, owner.ID, stock(100))
	require.NoError(t, err)
	exec("UPDATE users SET balance=30 WHERE id=$1", debtor)
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	h := partnerHour{}
	d := decimal.NewFromInt
	after, held, err := deductPartnerBalance(ctx, tx, debtor, a.ID, d(96))
	require.NoError(t, err)
	require.NoError(t, h.add(&service.PartnerBilling{SiteID: a.ID, Wholesale: d(80)}, d(96), after, held, 11))
	require.NoError(t, h.write(ctx, tx, debtor))
	require.NoError(t, tx.Commit())
	require.Equal(t, -66.0, balance(scope, debtor))
	checkSplit := func(paid, main, ownerPart, debt int64) {
		t.Helper()
		var actual [7]int64
		require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT sum(amount_paid)::bigint,
 sum(main_income)::bigint,sum(owner_income)::bigint,sum(amount_due)::bigint,sum(requests)::bigint,sum(tokens)::bigint,
 (SELECT coalesce(sum(main_due+owner_due),0)::bigint FROM partner_usage_debt WHERE site_id=$1 AND customer_id=$2)
 FROM partner_hourly_usage WHERE site_id=$1`, a.ID, debtor).Scan(
			&actual[0], &actual[1], &actual[2], &actual[3], &actual[4], &actual[5], &actual[6]))
		require.Equal(t, [7]int64{paid, main, ownerPart, 96, 1, 11, debt}, actual)
	}
	checkSplit(30, 30, 0, 66)
	pay := service.PartnerCustomerTransfer{RequestID: uuid.NewString(), Action: service.PartnerCustomerFund, Amount: 60}
	_, err = transfer(uidB, pay)
	require.Error(t, err)
	checkSplit(30, 30, 0, 66)
	for range 2 {
		res, e := transfer(debtor, pay)
		require.NoError(t, e)
		require.Equal(t, -6.0, res.CustomerBalance)
		checkSplit(90, 80, 10, 6)
	}
	tail, err := manager.IssueBalanceCodes(ctx, owner.ID, 1, 6)
	require.NoError(t, err)
	_, err = redeem.Redeem(scope, debtor, tail[0].Code)
	require.NoError(t, err)
	_, err = redeem.Redeem(scope, debtor, tail[0].Code)
	require.Error(t, err)
	require.Zero(t, balance(scope, debtor))
	checkSplit(96, 80, 16, 0)
}
