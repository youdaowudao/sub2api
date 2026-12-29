//go:build integration && !red_old

package repository

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func enablePartnerCustomerRegistration(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	client := testEntClient(t)
	settings := NewSettingRepository(client)
	key := service.SettingKeyPartnerPolicy
	old, err := settings.Get(ctx, key)
	if err != nil {
		require.ErrorIs(t, err, service.ErrSettingNotFound)
	}
	t.Cleanup(func() {
		if old != nil {
			require.NoError(t, settings.Set(ctx, key, old.Value))
			return
		}
		_, err := integrationDB.ExecContext(ctx, "DELETE FROM settings WHERE key=$1", key)
		require.NoError(t, err)
	})
	require.NoError(t, settings.Set(ctx, key, `{"enabled":true}`))
}

func TestPartnerCustomerBooks(t *testing.T) {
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
	peer := mustCreateUser(t, client, &service.User{})
	b, err := sites.CreateSite(ctx, peer.ID, "age", map[string]string{})
	require.NoError(t, err)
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
			_, cleanErr := integrationDB.ExecContext(ctx, stmt, b.ID)
			require.NoError(t, cleanErr)
		}
	})

	same := &service.User{Email: u.Email, Role: service.RoleUser, Status: service.StatusActive, Concurrency: 2}
	require.NoError(t, accounts.Create(service.WithPartnerHost(ctx, &service.PartnerHost{ID: b.ID, Enabled: true}), same))
	paid := func(userID, site int64, kind string, net, rate float64) *dbent.PaymentOrder {
		ref := uuid.NewString()
		o, e := client.PaymentOrder.Create().SetUserID(userID).SetUserEmail("buyer@example.invalid").SetUserName("payment").
			SetAmount(net).SetPayAmount(100).SetFeeRate(rate).SetRechargeCode(ref).
			SetOutTradeNo(ref).SetPaymentType(payment.TypeAlipay).SetPaymentTradeNo("trade-" + ref).
			SetOrderType(kind).SetProviderSnapshot(map[string]any{"partner_site_id": strconv.FormatInt(site, 10), "currency": "USD"}).
			SetStatus(service.OrderStatusPaid).SetPaidAt(time.Now()).SetExpiresAt(time.Now().Add(time.Hour)).
			SetClientIP("127.0.0.1").SetSrcHost(a.Host).Save(ctx)
		require.NoError(t, e)
		return o
	}

	exec := func(query string, args ...any) {
		t.Helper()
		_, err := integrationDB.ExecContext(ctx, query, args...)
		require.NoError(t, err)
	}
	ownerScope := service.PartnerScope{ActorID: owner.ID}
	adminScope := service.PartnerScope{ActorID: owner.ID, Admin: true, SiteID: a.ID}

	manager := service.NewPartnerService(sites, nil)
	request := func(req service.PartnerRecordQuery) *service.PartnerCustomerRecords {
		t.Helper()
		req.CustomerID = u.ID
		if req.Limit == 0 {
			req.Limit = 20
		}
		page, err := manager.CustomerRecords(ctx, ownerScope, req)
		require.NoError(t, err)
		require.Equal(t, u.ID, page.Customer.ID)
		require.Equal(t, a.ID, page.Customer.SiteID)
		return page
	}
	o := paid(u.ID, a.ID, service.PartnerCustomerOrder, 98.4, 1.6)
	bad := paid(u.ID, b.ID, service.PartnerCustomerOrder, 24, 0)
	paid(u.ID, a.ID, service.PartnerStockOrder, 13, 0)
	t.Cleanup(func() {
		exec("DELETE FROM payment_orders WHERE id=$1", bad.ID)
	})
	for _, scope := range []service.PartnerScope{ownerScope, adminScope} {
		result, err := manager.CustomerRecords(ctx, scope, service.PartnerRecordQuery{Book: "orders", CustomerID: u.ID, Limit: 4})
		require.NoError(t, err)
		require.Len(t, result.Items, 1)
		require.Equal(t, "USD", result.Items[0].Currency)
		require.Equal(t, o.ID, result.Items[0].ID)
		require.Equal(t, "98.4", decimal.RequireFromString(result.Items[0].Amount).String())
		require.Equal(t, "100", decimal.RequireFromString(result.Items[0].Original).String())
	}
	require.Empty(t, request(service.PartnerRecordQuery{Book: "orders", RecordID: bad.ID}).Items)
	exec(`INSERT INTO partner_customer_payments(site_id,customer_id,kind,amount,balance_after,order_id,repaid)
 VALUES($1,$2,'partner_customer',98.4,98.4,$3,0),($1,$2,'payment_refund',-4.4,94,$3,0)`, a.ID, u.ID, o.ID)
	exec(`INSERT INTO partner_wallet_entries(site_id,kind,actor_id,amount,balance_after,customer_after,customer_id)
 VALUES($1,'customer_fund',$2,-6,700,100,$3)`, a.ID, owner.ID, u.ID)
	book := request(service.PartnerRecordQuery{Book: "balance", OrderID: o.ID})
	require.Len(t, book.Items, 2)
	require.Equal(t, o.ID, book.Items[0].OrderID)
	require.Equal(t, "-4.4", decimal.RequireFromString(book.Items[0].Amount).String())
	require.True(t, request(service.PartnerRecordQuery{Book: "balance", Limit: 2}).More)
	all := request(service.PartnerRecordQuery{Book: "balance"})
	require.Len(t, all.Items, 3)
	require.Equal(t, all.Items[2], request(service.PartnerRecordQuery{Book: "balance", Limit: 2, Offset: 2}).Items[0])
	var found bool
	for _, e := range all.Items {
		if e.Kind == service.PartnerCustomerFund {
			require.Equal(t, "6", decimal.RequireFromString(e.Amount).String())
			require.Equal(t, "100", decimal.RequireFromString(e.Balance).String())
			found = true
		}
	}
	require.True(t, found)

	acct := mustCreateAccount(t, client, &service.Account{Name: "customer-review-" + uuid.NewString()})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: u.ID})
	t.Cleanup(func() {
		exec("DELETE FROM ops_error_logs WHERE user_id=$1", u.ID)
		exec("DELETE FROM usage_logs WHERE user_id=$1", u.ID)
		exec("DELETE FROM api_keys WHERE user_id=$1", u.ID)
	})
	exec(`INSERT INTO usage_logs(user_id,api_key_id,account_id,model,requested_model,input_tokens,output_tokens,total_cost,actual_cost)
 VALUES($1,$2,$3,'internal-model','asked-model',512,120,0.001,0.003)`, u.ID, key.ID, acct.ID)
	exec(`INSERT INTO ops_error_logs(created_at,error_phase,error_type,error_owner,error_source,severity,status_code,error_message,user_id,model)
 VALUES(now(),'upstream','upstream_error','provider','gateway','P1',503,'fixture diagnostic',$1,'sample')`, u.ID)
	exec(`INSERT INTO ops_error_logs(created_at,error_phase,error_type,error_owner,error_source,severity,status_code,upstream_status_code,is_count_tokens,error_message,user_id,model)
 VALUES(now(),'upstream','upstream_error','provider','gateway','P1',200,429,false,'recovered',$1,'retry'),
       (now(),'upstream','upstream_error','provider','gateway','P1',500,500,true,'token count',$1,'count'),
       (now(),'request','cyber_policy','client','gateway','P1',200,NULL,false,'policy',$1,'blocked')`, u.ID)
	usd := request(service.PartnerRecordQuery{Book: "usage"})
	require.Len(t, usd.Items, 1)
	require.Equal(t, "asked-model", usd.Items[0].Model)
	require.Equal(t, "0.003", decimal.RequireFromString(usd.Items[0].Amount).String())
	require.Equal(t, key.ID, usd.Items[0].KeyID)
	log := request(service.PartnerRecordQuery{Book: "errors"})
	require.Len(t, log.Items, 2)
	for _, row := range log.Items {
		require.Contains(t, []string{"sample", "blocked"}, row.Model)
		if row.Model == "sample" {
			require.Equal(t, 503, row.HTTP)
			require.Equal(t, "upstream", row.Category)
		}
	}
	keys := request(service.PartnerRecordQuery{Book: "keys"})
	require.Len(t, keys.Items, 1)
	require.Contains(t, keys.Items[0].Mask, "…")
	require.NotContains(t, keys.Items[0].Mask, key.Key)

	for _, book := range []string{"usage", "orders", "balance", "keys", "errors"} {
		for _, test := range []struct {
			who service.PartnerScope
			id  int64
		}{
			{service.PartnerScope{ActorID: peer.ID}, u.ID},
			{service.PartnerScope{ActorID: peer.ID, Admin: true, SiteID: b.ID}, u.ID},
			{ownerScope, owner.ID}, {ownerScope, peer.ID}, {ownerScope, same.ID},
		} {
			data, err := manager.CustomerRecords(ctx, test.who, service.PartnerRecordQuery{Book: book, CustomerID: test.id, Limit: 20})
			require.ErrorIs(t, err, service.ErrUserNotFound)
			require.Nil(t, data)
		}
	}
	exec("UPDATE users SET status='disabled' WHERE id=$1", u.ID)
	require.Equal(t, "disabled", request(service.PartnerRecordQuery{Book: "usage"}).Customer.Status)
	_, err = manager.CustomerRecords(ctx, service.PartnerScope{Admin: true, ActorID: owner.ID}, service.PartnerRecordQuery{Book: "usage", CustomerID: u.ID, Limit: 20})
	require.Error(t, err)
}
