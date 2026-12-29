//go:build integration && !red_old

package repository

import (
	"context"
	"encoding/json"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/redeemcode"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/shopspring/decimal"
	"strconv"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"

	"github.com/stretchr/testify/require"
)

func TestPartnerOnlinePayments(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	enablePartnerCustomerRegistration(t)
	accounts := newUserRepositoryWithSQL(client, integrationDB)
	sites := NewPartnerRepository(client, &config.Config{})
	owner := mustCreateUser(t, client, &service.User{})
	a, err := sites.CreateSite(ctx, owner.ID, "age", map[string]string{})
	require.NoError(t, err)
	scope := service.WithPartnerHost(ctx, &service.PartnerHost{ID: a.ID, Enabled: true})
	u := &service.User{Email: "wallet-" + uuid.NewString() + "@example.invalid", Role: service.RoleUser, Status: service.StatusActive, Concurrency: 2}
	require.NoError(t, accounts.Create(scope, u))

	require.NoError(t, client.User.UpdateOneID(u.ID).SetBalance(0).Exec(ctx))
	mustNoCode := func(ref string) {
		count, err := client.RedeemCode.Query().Where(redeemcode.CodeEQ(ref)).Count(ctx)
		require.NoError(t, err)
		require.Zero(t, count)
	}
	ledger := service.NewPaymentService(client, nil, nil, nil, nil, nil, accounts, nil, nil)
	t.Cleanup(func() {
		for _, stmt := range []string{
			"DELETE FROM partner_customer_payments WHERE site_id=$1",
			"DELETE FROM partner_wallet_entries WHERE site_id=$1",
			"DELETE FROM payment_audit_logs WHERE order_id IN (SELECT id::text FROM payment_orders WHERE provider_snapshot->>'partner_site_id'=$1::bigint::text)",
			"DELETE FROM payment_orders WHERE provider_snapshot->>'partner_site_id'=$1::bigint::text",
			"DELETE FROM auth_identities WHERE user_id IN (SELECT id FROM users WHERE partner_site_id=$1)", "DELETE FROM users WHERE partner_site_id=$1",
			"DELETE FROM partner_events WHERE site_id=$1",
			"DELETE FROM partner_domains WHERE site_id=$1",
			"DELETE FROM partner_sites WHERE id=$1",
		} {
			_, cleanErr := integrationDB.ExecContext(ctx, stmt, a.ID)
			require.NoError(t, cleanErr)
		}
	})
	checkStatus := func(id int64, want string) {
		result, e := client.PaymentOrder.Get(ctx, id)
		require.NoError(t, e)
		require.Equal(t, want, result.Status)
	}
	personal := func(id int64) float64 {
		row, readErr := client.User.Get(ctx, id)
		require.NoError(t, readErr)
		return row.Balance
	}
	initial := personal(owner.ID)
	walletBalance := func() float64 {
		var amount float64
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT balance FROM partner_wallets WHERE site_id=$1", a.ID).Scan(&amount))
		return amount
	}
	paid := func(userID, site int64, kind string, net, rate float64) *dbent.PaymentOrder {
		ref := uuid.NewString()
		o, e := client.PaymentOrder.Create().SetUserID(userID).SetUserEmail("buyer@example.invalid").SetUserName("payment").
			SetAmount(net).SetPayAmount(100).SetFeeRate(rate).SetRechargeCode(ref).
			SetOutTradeNo(ref).SetPaymentType(payment.TypeAlipay).SetPaymentTradeNo("trade-" + ref).
			SetOrderType(kind).SetProviderSnapshot(map[string]any{"partner_site_id": strconv.FormatInt(site, 10)}).
			SetStatus(service.OrderStatusPaid).SetPaidAt(time.Now()).SetExpiresAt(time.Now().Add(time.Hour)).
			SetClientIP("127.0.0.1").SetSrcHost(a.Host).Save(ctx)
		require.NoError(t, e)
		return o
	}
	// A payment that clears after a pause still belongs to the original wallet.
	_, err = integrationDB.ExecContext(ctx, "UPDATE partner_sites SET state='paused' WHERE id=$1", a.ID)
	require.NoError(t, err)
	var delivered []int64
	for _, tc := range []struct {
		kind         string
		uid          int64
		credit, rate float64
	}{
		{service.PartnerStockOrder, owner.ID, 100, 0},
		{service.PartnerCustomerOrder, u.ID, 98.4, 1.6},
	} {
		o := paid(tc.uid, a.ID, tc.kind, tc.credit, tc.rate)
		delivered = append(delivered, o.ID)
		// Retry and a duplicate delivery contend for the same lease.
		started := make(chan struct{})
		done := make(chan error, 2)
		for range 2 {
			go func(id int64) { <-started; done <- ledger.RetryFulfillment(ctx, id) }(o.ID)
		}
		close(started)
		first, second := <-done, <-done
		require.True(t, first == nil || second == nil, "retry failed: %v / %v", first, second)
		posted, e := client.PaymentOrder.Get(ctx, o.ID)
		require.NoError(t, e)
		require.Equal(t, service.OrderStatusCompleted, posted.Status)
		require.Error(t, ledger.RetryFulfillment(ctx, o.ID))
		require.Equal(t, initial, personal(owner.ID))
		require.Equal(t, 100.0, walletBalance())
		mustNoCode(o.RechargeCode)
		if tc.kind == service.PartnerCustomerOrder {
			require.Equal(t, 98.4, personal(u.ID))
			_, e = ledger.GetOrder(ctx, o.ID, tc.uid)
			require.Error(t, e)
			_, e = ledger.GetOrder(scope, o.ID, tc.uid)
			require.NoError(t, e)
			own, ownCount, listErr := ledger.GetUserOrders(scope, tc.uid, service.OrderListParams{Page: 1, PageSize: 10})
			require.NoError(t, listErr)
			require.Equal(t, 1, ownCount)
			require.Len(t, own, 1)
			require.Equal(t, o.ID, own[0].ID)
			other := service.WithPartnerHost(ctx, &service.PartnerHost{ID: a.ID + 1, Enabled: true})
			_, e = ledger.GetOrder(other, o.ID, tc.uid)
			require.Error(t, e)
			theirs, theirsCount, listErr := ledger.GetUserOrders(other, tc.uid, service.OrderListParams{Page: 1, PageSize: 10})
			require.NoError(t, listErr)
			require.Equal(t, 0, theirsCount)
			require.Len(t, theirs, 0)
		}
		// The original order is the receipt. A manual hold never calls the gateway.
		prepare := func(amount float64) *service.RefundPlan {
			t.Helper()
			plan, early, e := ledger.PrepareRefund(ctx, o.ID, amount, "fixture", true, false)
			require.NoError(t, e)
			require.Nil(t, early)
			return plan
		}
		adminHold := func(plan *service.RefundPlan) *dbent.PaymentOrder {
			t.Helper()
			result, e := ledger.ExecuteRefund(ctx, plan)
			require.NoError(t, e)
			require.True(t, result.Success)
			require.Equal(t, plan.RefundAmount, result.BalanceDeducted)
			item, e := client.PaymentOrder.Get(ctx, o.ID)
			require.NoError(t, e)
			require.Equal(t, service.OrderStatusRefundPending, item.Status)
			return item
		}
		plan := prepare(o.Amount)
		require.Equal(t, 100.0, plan.GatewayAmount)
		waiting := adminHold(plan)
		_, e = ledger.ExecuteRefund(ctx, plan)
		require.Error(t, e)
		_, e = ledger.QueryAndFinalizeRefund(ctx, o.ID)
		require.Error(t, e)
		checkStatus(o.ID, service.OrderStatusRefundPending)
		if tc.kind == service.PartnerCustomerOrder {
			require.Zero(t, personal(u.ID))
		} else {
			require.Zero(t, walletBalance())
		}
		_, e = ledger.ResolvePartnerRefund(ctx, o.ID, waiting.UpdatedAt, false)
		require.NoError(t, e)
		checkStatus(o.ID, service.OrderStatusRefundFailed)
		retry := adminHold(prepare(o.Amount))
		_, e = ledger.ResolvePartnerRefund(ctx, o.ID, waiting.UpdatedAt, true)
		require.Error(t, e)
		_, e = ledger.ResolvePartnerRefund(ctx, o.ID, retry.UpdatedAt, false)
		require.NoError(t, e)
		_, e = ledger.ResolvePartnerRefund(ctx, o.ID, retry.UpdatedAt, false)
		require.Error(t, e)
		checkStatus(o.ID, service.OrderStatusRefundFailed)
		require.Equal(t, initial, personal(owner.ID))
		require.Equal(t, 100.0, walletBalance())
	}
	require.Equal(t, 98.4, personal(u.ID))
	// Simulate a mismatched target after receipt: no credit and no completed order.
	wrong := paid(owner.ID, a.ID, service.PartnerCustomerOrder, 98.4, 1.6)
	require.Error(t, ledger.RetryFulfillment(ctx, wrong.ID))
	checkStatus(wrong.ID, service.OrderStatusFailed)
	require.Equal(t, initial, personal(owner.ID))
	require.Equal(t, 98.4, personal(u.ID))
	require.Equal(t, 100.0, walletBalance())
	var count int
	for _, q := range []string{
		"SELECT count(*) FROM partner_wallet_entries WHERE site_id=$1",
		"SELECT count(*) FROM partner_customer_payments WHERE site_id=$1",
	} {
		require.NoError(t, integrationDB.QueryRowContext(ctx, q, a.ID).Scan(&count))
		require.Equal(t, 5, count)
	}

	hold := func(orderID int64, amt float64) {
		t.Helper()
		plan, _, err := ledger.PrepareRefund(ctx, orderID, amt, "partial", false, true)
		require.NoError(t, err)
		_, err = ledger.ExecuteRefund(ctx, plan)
		require.NoError(t, err)
		fresh, err := client.PaymentOrder.Get(ctx, orderID)
		require.NoError(t, err)
		_, err = ledger.ResolvePartnerRefund(ctx, orderID, fresh.UpdatedAt, true)
		require.NoError(t, err)
		checkStatus(orderID, service.OrderStatusPartiallyRefunded)
		_, _, err = ledger.PrepareRefund(ctx, orderID, amt, "duplicate", false, true)
		require.Error(t, err)
	}
	for _, key := range delivered {
		hold(key, 20)
	}
	require.Equal(t, 80.0, walletBalance())
	require.Equal(t, 78.4, personal(u.ID))
	require.Equal(t, initial, personal(owner.ID))
	// Full cash and order fees are checked once, including the manual partial
	// refund. Goods and recharge orders must never appear as profit postings.
	siteFinance, readErr := sites.ReadFinance(ctx, service.PartnerScope{Admin: true, ActorID: owner.ID, SiteID: a.ID}, 0, 20)
	require.NoError(t, readErr)
	require.Equal(t, int64(3), siteFinance.PaymentCount)
	var gaps map[string]any
	require.NoError(t, json.Unmarshal(siteFinance.Check, &gaps))
	require.Zero(t, gaps["online"])
	require.Zero(t, gaps["missing_refund"])
	var orderTotals map[string]any
	require.NoError(t, json.Unmarshal(siteFinance.Summary, &orderTotals))
	require.Equal(t, "98.40000000", decimal.RequireFromString(orderTotals["unposted"].(string)).StringFixed(8))
	require.True(t, decimal.RequireFromString(orderTotals["fees"].(string)).GreaterThan(decimal.RequireFromString("1.6")))
	require.Zero(t, decimal.RequireFromString(orderTotals["earned"].(string)).Sign())
	require.True(t, decimal.RequireFromString(orderTotals["returned"].(string)).GreaterThan(decimal.NewFromInt(40)))

}
