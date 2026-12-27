//go:build integration && !red_old

package repository

import (
	"context"
	"encoding/json"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/stretchr/testify/require"
)

func TestPartnerIncomeFlow(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	sites := NewPartnerRepository(client, &config.Config{})
	owner := mustCreateUser(t, client, &service.User{})
	operator := mustCreateUser(t, client, &service.User{})
	site, err := sites.CreateSite(ctx, owner.ID, "age", map[string]string{})
	require.NoError(t, err)
	t.Cleanup(func() {
		for _, table := range []string{"partner_events", "partner_wallet_entries", "partner_hourly_usage", "partner_domains", "partner_sites"} {
			col := "site_id"
			if table == "partner_sites" {
				col = "id"
			}
			_, e := integrationDB.ExecContext(ctx, "DELETE FROM "+table+" WHERE "+col+"=$1", site.ID)
			require.NoError(t, e)
		}
	})
	app := service.NewPartnerService(sites, nil)
	own := service.PartnerScope{ActorID: owner.ID}
	admin := service.PartnerScope{Admin: true, ActorID: operator.ID, SiteID: site.ID}
	amount := func(v int64) *decimal.Decimal { a := decimal.NewFromInt(v); return &a }
	post := func(scope service.PartnerScope, cmd service.FinanceCommand) error {
		if cmd.RequestID == "" {
			cmd.RequestID = uuid.NewString()
		}
		return app.ChangeFinance(ctx, scope, cmd)
	}
	exec := func(q string, args ...any) {
		_, e := integrationDB.ExecContext(ctx, q, args...)
		require.NoError(t, e)
	}
	query := func(q string, args ...any) string {
		var x string
		require.NoError(t, integrationDB.QueryRowContext(ctx, q, args...).Scan(&x))
		return x
	}
	inspect := func(wantIncome, wantWallet string) {
		got, e := app.Finance(ctx, admin, 1, 20)
		require.NoError(t, e)
		var summary map[string]any
		require.NoError(t, json.Unmarshal(got.Summary, &summary))
		require.Equal(t, wantIncome, summary["income"])
		require.Equal(t, wantWallet, summary["balance"])
		require.JSONEq(t, strings.Split(zeroDiscrepancies, "'")[1], string(got.Check))
	}
	require.NoError(t, client.User.UpdateOneID(owner.ID).SetBalance(0).Exec(ctx))
	inspect("0.00000000", "0.00000000")
	_, err = app.Finance(ctx, service.PartnerScope{ActorID: operator.ID}, 1, 20)
	require.ErrorIs(t, err, service.ErrPartnerSiteNotFound)
	// Authorization is rechecked at the service boundary. A browser cannot
	// choose a site by including an admin site ID in the owner's payload.
	require.Error(t, post(own, service.FinanceCommand{Action: "income", Amount: amount(50), Mode: "add", Reason: "bad scope"}))
	require.Error(t, post(admin, service.FinanceCommand{Action: "wallet", Amount: amount(50), Mode: "add"}))
	// Recognise exactly the original payment's margin. Inventing an invalid
	// split is rejected before it can reach the next day's audit.
	_, err = integrationDB.ExecContext(ctx, `INSERT INTO partner_hourly_usage(site_id,hour_start,amount_due,amount_paid,main_income,owner_income,requests,tokens)
 VALUES ($1,date_trunc('hour',now()),96,96,80,17,1,1)`, site.ID)
	require.ErrorContains(t, err, "check constraint")
	exec(`UPDATE partner_sites SET state='paused' WHERE id=$1`, site.ID)
	setPayee := service.FinanceCommand{Action: "payee", Sealed: "synthetic", RequestID: uuid.NewString()}
	require.NoError(t, sites.PostFinance(ctx, own, setPayee))
	setPayee.Sealed = "other-synthetic"
	require.ErrorIs(t, sites.PostFinance(ctx, own, setPayee), service.ErrPartnerRequestMismatch)
	require.Equal(t, "synthetic", query("SELECT payee_cipher FROM partner_wallets WHERE site_id=$1", site.ID))
	require.NoError(t, post(admin, service.FinanceCommand{Action: "income", Amount: amount(12), Mode: "set", Reason: "reconciled"}))
	inspect("12.00000000", "0.00000000")
	w := service.FinanceCommand{Action: "withdraw", Amount: amount(8), Version: 1, RequestID: uuid.NewString()}
	require.NoError(t, post(own, w))
	require.NoError(t, post(own, w))
	changed := w
	changed.Amount = amount(1)
	require.ErrorIs(t, post(own, changed), service.ErrPartnerRequestMismatch)
	history, err := app.Finance(ctx, own, 1, 20)
	require.NoError(t, err)
	require.Len(t, history.Payouts, 1)
	require.Empty(t, history.Payouts[0].Destination)
	id := history.Payouts[0].ID
	require.Error(t, post(own, service.FinanceCommand{Action: "transfer", Amount: amount(5)}))
	inspect("4.00000000", "0.00000000")
	exec(`UPDATE users SET balance=-1 WHERE id=$1`, owner.ID)
	require.ErrorIs(t, post(own, service.FinanceCommand{Action: "withdraw", Amount: amount(1), Version: 1}), service.ErrPartnerFinanceDebt)
	require.ErrorIs(t, post(admin, service.FinanceCommand{Action: "approve", PayoutID: id}), service.ErrPartnerFinanceDebt)
	require.NoError(t, post(own, service.FinanceCommand{Action: "transfer", Amount: amount(4)}))
	require.NoError(t, post(admin, service.FinanceCommand{Action: "reject", ExpectedState: "requested", PayoutID: id, Reason: "returned unpaid"}))
	require.Error(t, post(admin, service.FinanceCommand{Action: "paid", PayoutID: id, Reason: "invalid receipt"}))
	inspect("8.00000000", "4.00000000")
	exec(`UPDATE users SET balance=0 WHERE id=$1`, owner.ID)
	// Simultaneous confirmations cannot spend the same money twice.
	goNow := make(chan struct{})
	done := make(chan error, 2)
	for _, action := range []string{"withdraw", "transfer"} {
		go func(name string) {
			<-goNow
			done <- post(own, service.FinanceCommand{Action: name, Amount: amount(8), Version: 1})
		}(action)
	}
	close(goNow)
	first, second := <-done, <-done
	require.NotEqual(t, first == nil, second == nil)
	history, err = app.Finance(ctx, own, 1, 20)
	require.NoError(t, err)
	if len(history.Payouts) == 1 {
		require.NoError(t, post(admin, service.FinanceCommand{Action: "income", Mode: "add", Amount: amount(8), Reason: "next test"}))
		require.NoError(t, post(own, service.FinanceCommand{Action: "withdraw", Amount: amount(8), Version: 1}))
	}
	history, err = app.Finance(ctx, own, 1, 20)
	require.NoError(t, err)
	id = history.Payouts[0].ID
	exec(`UPDATE partner_wallets SET payee_cipher='new-synthetic',payee_version=2 WHERE site_id=$1`, site.ID)
	require.NoError(t, post(admin, service.FinanceCommand{Action: "approve", PayoutID: id}))
	// The second reviewer still has an old, unapproved copy of this request.
	require.ErrorIs(t, post(admin, service.FinanceCommand{Action: "reject", ExpectedState: "requested", PayoutID: id, Reason: "stale page"}), service.ErrPartnerFinanceChanged)
	require.Error(t, post(admin, service.FinanceCommand{Action: "approve", PayoutID: id}))
	reviewed, err := sites.ReadFinance(ctx, admin, 0, 20)
	require.NoError(t, err)
	require.Equal(t, "synthetic", reviewed.Payouts[0].Destination)
	exec(`UPDATE users SET balance=-1 WHERE id=$1`, owner.ID)
	require.NoError(t, post(admin, service.FinanceCommand{Action: "paid", PayoutID: id, Reason: "synthetic payment receipt"}))
	require.Error(t, post(admin, service.FinanceCommand{Action: "reject", ExpectedState: "approved", PayoutID: id, Reason: "already paid"}))
	require.Equal(t, "paid", query("SELECT state FROM partner_payouts WHERE id=$1", id))
	require.Equal(t, "-1.00000000", query("SELECT balance::numeric(30,8) FROM users WHERE id=$1", owner.ID))

	// Zero usage, stock and income postings must remain independent.
	require.NoError(t, post(admin, service.FinanceCommand{Action: "wallet", Mode: "set", Amount: amount(20), Reason: "count"}))
	inspect("0.00000000", "20.00000000")
	require.NoError(t, post(admin, service.FinanceCommand{Action: "income", Mode: "subtract", Amount: amount(1), Reason: "correction"}))
	inspect("-1.00000000", "20.00000000")
	// Simulate 12 in overdue profit, including a late addition to the same row.
	exec(`INSERT INTO partner_hourly_usage(site_id,hour_start,amount_due,amount_paid,main_income,owner_income,requests,tokens)
 VALUES ($1,date_trunc('hour',now())-interval '72 hour',72,72,60,12,1,1),
 ($1,date_trunc('hour',now()),6,6,5,1,1,1)`, site.ID)
	// The fixture represents already consumed top-ups; the missing customer
	// ledger is intentionally visible to the operator, never silently repaired.
	check := func() service.PartnerFinance {
		x, e := app.Finance(ctx, admin, 1, 20)
		require.NoError(t, e)
		return *x
	}
	mismatch := check()
	var gaps map[string]any
	require.NoError(t, json.Unmarshal(mismatch.Check, &gaps))
	require.Equal(t, 78.0, gaps["customers"])
	require.NoError(t, post(admin, service.FinanceCommand{Action: "income", Mode: "set", Amount: amount(5), Reason: "correct statement"}))
	require.Equal(t, "5.00000000", query("SELECT income FROM partner_wallets WHERE site_id=$1", site.ID))
	auto := true
	require.NoError(t, post(own, service.FinanceCommand{Action: "auto", Automatic: &auto}))
	run := func() {
		ids, e := sites.AutoStockSites(ctx)
		require.NoError(t, e)
		require.Contains(t, ids, site.ID)
		require.NoError(t, sites.PostFinance(ctx, service.PartnerScope{SiteID: site.ID}, service.FinanceCommand{Action: "automatic"}))
	}
	run()
	exec(`UPDATE partner_hourly_usage SET amount_due=amount_due+2,amount_paid=amount_paid+2,owner_income=owner_income+2
 WHERE site_id=$1 AND owner_income=12`, site.ID)
	run()
	require.NoError(t, sites.PostFinance(ctx, service.PartnerScope{SiteID: site.ID}, service.FinanceCommand{Action: "automatic"}))
	require.Equal(t, "27.00000000", query("SELECT balance FROM partner_wallets WHERE site_id=$1", site.ID))
	require.Equal(t, "14.00000000", query("SELECT sum(settled_income) FROM partner_hourly_usage WHERE site_id=$1", site.ID))
	// Settling a late credit must also post it when the income account
	// remains negative, or when it reaches exactly zero.
	require.NoError(t, post(admin, service.FinanceCommand{Action: "income", Mode: "subtract", Amount: amount(20), Reason: "adjustment"}))
	for _, batch := range []struct {
		credit int64
		want   string
	}{{12, "-8.00000000"}, {8, "0.00000000"}} {
		exec(`UPDATE partner_hourly_usage SET amount_due=amount_due+$2,amount_paid=amount_paid+$2,owner_income=owner_income+$2
 WHERE site_id=$1 AND hour_start<now()-interval '48 hours'`, site.ID, batch.credit)
		run()
		require.Equal(t, batch.want, query("SELECT income FROM partner_wallets WHERE site_id=$1", site.ID))
		require.Equal(t, "27.00000000", query("SELECT balance FROM partner_wallets WHERE site_id=$1", site.ID))
		require.NoError(t, sites.PostFinance(ctx, service.PartnerScope{SiteID: site.ID}, service.FinanceCommand{Action: "automatic"}))
		require.Equal(t, batch.want, query("SELECT income FROM partner_wallets WHERE site_id=$1", site.ID))
	}
	require.Equal(t, "34.00000000", query("SELECT sum(settled_income) FROM partner_hourly_usage WHERE site_id=$1", site.ID))

	differences, err := sites.ReconcileSites(ctx)
	require.NoError(t, err)
	require.True(t, slices.ContainsFunc(differences, func(v service.PartnerDiscrepancy) bool { return v.SiteID == site.ID }))
	require.Equal(t, "27.00000000", query("SELECT balance FROM partner_wallets WHERE site_id=$1", site.ID))
}

// An owner who placed every available yuan on hold still has a claim. Start
// account removal while the application is uncommitted and check that the
// deletion transaction sees it after waiting, before any credential is revoked.
func TestPartnerIncomeDeleteDuringPayout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client := testEntClient(t)
	operator := service.NewAdminService(
		nil, NewUserRepository(client, integrationDB), nil, nil, nil, NewAPIKeyRepository(client, integrationDB), nil, nil, nil, nil, nil,
		nil, nil, client, nil, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil,
	)
	owner := mustCreateUser(t, client, &service.User{})
	require.NoError(t, client.User.UpdateOneID(owner.ID).SetBalance(0).Exec(ctx))
	keyID := mustCreateApiKey(t, client, &service.APIKey{UserID: owner.ID}).ID
	sites := NewPartnerRepository(client, &config.Config{})
	site, err := sites.CreateSite(ctx, owner.ID, "age", map[string]string{})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, e := integrationDB.ExecContext(context.Background(), "DELETE FROM partner_domains WHERE site_id=$1", site.ID)
		require.NoError(t, e)
		_, e = integrationDB.ExecContext(context.Background(), "DELETE FROM partner_events WHERE site_id=$1", site.ID)
		require.NoError(t, e)
		_, e = integrationDB.ExecContext(context.Background(), "DELETE FROM partner_sites WHERE id=$1", site.ID)
		require.NoError(t, e)
	})
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	var pid int
	require.NoError(t, tx.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&pid))
	_, err = tx.ExecContext(ctx, "UPDATE partner_wallets SET income=0 WHERE site_id=$1", site.ID)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, "INSERT INTO partner_payouts(site_id,amount,destination,state) VALUES($1,8,'synthetic','requested')", site.ID)
	require.NoError(t, err)
	end := make(chan error, 1)
	go func() { end <- operator.DeleteUser(ctx, owner.ID) }()
	require.Eventually(t, func() bool {
		var waiting bool
		e := integrationDB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND $1::integer=ANY(pg_blocking_pids(pid)))", pid).Scan(&waiting)
		return e == nil && waiting
	}, 8*time.Second, 30*time.Millisecond)
	require.NoError(t, tx.Commit())
	select {
	case e := <-end:
		require.Equal(t, "PARTNER_FUNDS_REMAIN", infraerrors.Reason(e))
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var active bool
	err = integrationDB.QueryRowContext(ctx, "SELECT u.deleted_at IS NULL AND k.deleted_at IS NULL FROM users u JOIN api_keys k ON k.user_id=u.id WHERE u.id=$1 AND k.id=$2", owner.ID, keyID).Scan(&active)
	require.NoError(t, err)
	require.True(t, active)
}
