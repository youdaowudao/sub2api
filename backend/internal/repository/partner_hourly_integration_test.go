//go:build integration && !red_old

package repository

import (
	"context"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func TestPartnerHourlyBilling(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	bills := NewUsageBillingRepository(client, integrationDB)
	sites := NewPartnerRepository(client, &config.Config{})
	// Billing and queue claims use independent transactions. Reuse the scoped
	// fixture so the scheduler and dashboard do not inherit active sources.
	customer := newVideoRelayTask(t, 30, 0)
	t.Cleanup(func() { cleanupScopedVideoFixture(t, customer) })
	f := batchBillingFixture{userID: customer.UserID, keyA: customer.APIKeyID, accountP: customer.AccountID}
	owner := mustCreateUser(t, client, &service.User{})
	site, err := sites.CreateSite(ctx, owner.ID, "test", map[string]string{})
	require.NoError(t, err)
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := integrationDB.ExecContext(ctx, query, args...)
		require.NoError(t, err)
	}
	t.Cleanup(func() {
		exec("DELETE FROM partner_usage_debt WHERE site_id=$1", site.ID)
		exec("DELETE FROM partner_hourly_usage WHERE site_id=$1", site.ID)
		exec("UPDATE users SET partner_site_id=NULL WHERE id=$1", f.userID)
		for _, table := range []string{"partner_events", "partner_domains"} {
			exec("DELETE FROM "+table+" WHERE site_id=$1", site.ID)
		}
		exec("DELETE FROM partner_sites WHERE id=$1", site.ID)
		exec("DELETE FROM users WHERE id=$1", owner.ID)
	})
	exec("UPDATE users SET partner_site_id=$1 WHERE id=$2", site.ID, f.userID)
	var lookup string
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT key FROM api_keys WHERE id=$1", f.keyA).Scan(&lookup))
	access, err := NewAPIKeyRepository(client, integrationDB).GetByKeyForAuth(ctx, lookup)
	require.NoError(t, err)
	require.Equal(t, site.ID, access.PartnerSiteID)
	d := decimal.NewFromInt
	check := func(requests, tokens, due, paid, main, retail, available, frozen int64) {
		t.Helper()
		var req, tok int64
		var actual [6]decimal.Decimal
		require.NoError(t, integrationDB.QueryRowContext(ctx,
			"SELECT COALESCE(sum(requests),0),COALESCE(sum(tokens),0),COALESCE(sum(amount_due),0),COALESCE(sum(amount_paid),0),COALESCE(sum(main_income),0),COALESCE(sum(owner_income),0) FROM partner_hourly_usage WHERE site_id=$1",
			site.ID).Scan(&req, &tok, &actual[0], &actual[1], &actual[2], &actual[3]))
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT balance,frozen_balance FROM users WHERE id=$1", f.userID).Scan(&actual[4], &actual[5]))
		require.Equal(t, requests, req)
		require.Equal(t, tokens, tok)
		for i, want := range []int64{due, paid, main, retail, available, frozen} {
			require.Truef(t, actual[i].Equal(d(want)), "field %d got %s want %d", i, actual[i], want)
		}
	}
	quote := func(cost int64) *service.PartnerBilling {
		return &service.PartnerBilling{SiteID: site.ID, Wholesale: d(cost)}
	}
	command := func(cost, wholesale int64) *service.UsageBillingCommand {
		cmd := f.commands(uuid.NewString(), []batchBillingStep{{balance: float64(cost)}})[0]
		cmd.InputTokens, cmd.OutputTokens, cmd.CacheCreationTokens, cmd.CacheReadTokens = 1, 2, 3, 4
		cmd.Partner = quote(wholesale)
		return cmd
	}
	// Identical prices can legitimately be retried. An error after the
	// customer debit must roll back the debit, the claim and the summary.
	bad := command(4, 3)
	bad.Partner.SiteID++
	_, err = bills.Apply(ctx, bad)
	require.Error(t, err)
	check(0, 0, 0, 0, 0, 0, 30, 0)
	bad.Partner.SiteID = site.ID
	bad.RequestFingerprint = ""
	result, err := bills.Apply(ctx, bad)
	require.NoError(t, err)
	require.True(t, result.Applied)
	check(1, 10, 4, 4, 3, 1, 26, 0)
	again, err := bills.Apply(ctx, bad)
	require.NoError(t, err)
	require.False(t, again.Applied)
	// 20 held. At settlement only the 7 units actually used are sold.
	hold := &service.BatchImageBalanceHoldCommand{UserID: f.userID, APIKeyID: f.keyA, BatchID: uuid.NewString(), RequestID: uuid.NewString(), HoldAmount: 20}
	_, err = bills.ReserveBatchImageBalance(ctx, hold)
	require.NoError(t, err)
	check(1, 10, 4, 4, 3, 1, 6, 20)
	batch := []*service.UsageBillingCommand{bad, command(12, 9), command(9, 5)}
	_, err = bills.ApplyBatch(ctx, batch)
	require.NoError(t, err)
	check(3, 30, 25, 25, 17, 8, -15, 20)
	_, err = bills.ApplyBatch(ctx, batch)
	require.NoError(t, err)
	check(3, 30, 25, 25, 17, 8, -15, 20)
	image := *hold
	image.RequestID = uuid.NewString()
	image.RequestFingerprint = ""
	image.ActualAmount = 7
	image.Partner = quote(4)
	_, err = bills.CaptureBatchImageBalance(ctx, &image)
	require.NoError(t, err)
	_, err = bills.CaptureBatchImageBalance(ctx, &image)
	require.NoError(t, err)
	check(4, 30, 32, 30, 21, 9, -2, 0)
	// Backfill debt only once, followed by two different requests contending
	// for the same balance. Neither outcome may assign an unpaid margin.
	exec("UPDATE users SET balance=balance+10 WHERE id=$1", f.userID)
	var wg sync.WaitGroup
	failed := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(cmd *service.UsageBillingCommand) {
			defer wg.Done()
			_, err := bills.Apply(ctx, cmd)
			failed <- err
		}(command(6, 5))
	}
	wg.Wait()
	close(failed)
	for err := range failed {
		require.NoError(t, err)
	}
	check(6, 50, 44, 38, 28, 10, -4, 0)

	// Invalid wholesale input is detected after debit and rolls it back.
	invalid := command(1, 1)
	invalid.InputTokens = 0
	invalid.Partner.Wholesale = d(-1)
	_, err = bills.Apply(ctx, invalid)
	require.Error(t, err)
	check(6, 50, 44, 38, 28, 10, -4, 0)

	// The hourly FK rejects a nonexistent site after claiming a free image.
	// Reusing the same request ID must then work exactly once on the real site.
	free := image
	free.RequestID = uuid.NewString()
	free.BatchID = uuid.NewString()
	free.RequestFingerprint = ""
	free.HoldAmount, free.ActualAmount = 0, 0
	free.Partner = quote(0)
	free.Partner.SiteID = 1 << 62
	_, err = bills.CaptureBatchImageBalance(ctx, &free)
	require.Error(t, err)
	var state interface{ SQLState() string }
	require.ErrorAs(t, err, &state)
	require.Equal(t, "23503", state.SQLState())
	check(6, 50, 44, 38, 28, 10, -4, 0)
	free.Partner.SiteID = site.ID
	free.RequestFingerprint = ""
	ok, err := bills.CaptureBatchImageBalance(ctx, &free)
	require.NoError(t, err)
	require.True(t, ok.Applied)
	require.Nil(t, ok.NewBalance)
	_, err = bills.CaptureBatchImageBalance(ctx, &free)
	require.NoError(t, err)
	check(7, 50, 44, 38, 28, 10, -4, 0)
}
