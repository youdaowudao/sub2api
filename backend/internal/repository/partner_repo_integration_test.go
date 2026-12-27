//go:build integration && !red_old

package repository

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestPartnerCreationIsAtomicAndIsolated(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	sites := NewPartnerRepository(client, &config.Config{})
	codes := NewRedeemCodeRepository(client)
	settings := NewSettingRepository(client)
	app := service.NewPartnerService(sites, codes)
	a := mustCreateUser(t, client, &service.User{})
	b := mustCreateUser(t, client, &service.User{})
	t.Cleanup(func() {
		for _, table := range []string{"partner_events", "partner_domains"} {
			_, err := integrationDB.ExecContext(ctx, "DELETE FROM "+table+" WHERE site_id IN (SELECT id FROM partner_sites WHERE owner_id IN ($1,$2))", a.ID, b.ID)
			require.NoError(t, err)
		}
		_, err := integrationDB.ExecContext(ctx, "DELETE FROM partner_sites WHERE owner_id IN ($1,$2)", a.ID, b.ID)
		require.NoError(t, err)
	})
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
	require.NoError(t, settings.Set(ctx, key, `{"enabled":true,"min_days":15,"min_recharge":100}`))
	now := time.Now()
	for i, kind := range []string{"balance", "admin_balance"} {
		code := &service.RedeemCode{Code: fmt.Sprintf("site-%d-%d", a.ID, i), Type: kind, Value: 50, Status: "used", UsedBy: &a.ID, UsedAt: &now}
		require.NoError(t, codes.Create(ctx, code))
		t.Cleanup(func() {
			_, err := integrationDB.ExecContext(ctx, "DELETE FROM redeem_codes WHERE id=$1", code.ID)
			require.NoError(t, err)
		})
	}
	page, err := app.Workspace(ctx, a.ID, false)
	require.NoError(t, err)
	require.True(t, page.Eligible)
	require.Equal(t, float64(100), page.Recharge)
	require.Nil(t, page.Site)
	page, err = app.Workspace(ctx, b.ID, false)
	require.NoError(t, err)
	require.False(t, page.Eligible)
	require.Zero(t, page.Recharge)
	_, err = app.Workspace(ctx, b.ID, true)
	require.Error(t, err)
	type result struct {
		page *service.PartnerWorkspace
		err  error
	}
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); w, e := app.Workspace(ctx, a.ID, true); results <- result{w, e} }()
	}
	wg.Wait()
	close(results)
	var id int64
	var hostname string
	for res := range results {
		require.NoError(t, res.err)
		require.NotNil(t, res.page.Site)
		site := res.page.Site
		if id == 0 {
			id = site.ID
			hostname = site.Host
		}
		require.Equal(t, id, site.ID)
		require.Equal(t, fmt.Sprintf("partner-%d.localhost", id), site.Host)
		require.Equal(t, "recharge", site.OpenedBy)
	}
	host, err := app.ResolveSite(ctx, hostname)
	require.NoError(t, err)
	require.Equal(t, a.ID, host.OwnerID)
	require.True(t, host.Enabled)
	require.Nil(t, host.Brand)
	_, err = app.SaveBrand(ctx, b.ID, "B", "", &service.SiteBrand{Kind: "qq", Account: "abcd"}, nil, nil)
	require.ErrorIs(t, err, service.ErrPartnerSiteNotFound)
	online := true
	addresses := &service.SiteAddresses{Web: []string{"https://www.a.example"}, API: []string{"https://api.a.example"}}
	brand := &service.SiteBrand{Kind: "wechat", QRURL: "/a.png"}
	_, err = app.SaveBrand(ctx, a.ID, "Site A", "", brand, &online, addresses)
	require.NoError(t, err)
	// An older settings form omits the addresses and online collection switch.
	updated, err := app.SaveBrand(ctx, a.ID, "Site A", "", brand, nil, nil)
	require.NoError(t, err)
	require.True(t, updated.OnlinePayment)
	require.Equal(t, addresses, updated.Requested)
	require.Nil(t, updated.Addresses)
	host, err = app.ResolveSite(ctx, hostname)
	require.NoError(t, err)
	require.Equal(t, "Site A", host.PublicSettings().SiteName)
	require.Equal(t, "/a.png", host.PublicSettings().SiteBrand.QRURL)
	var events int
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*) FROM partner_events WHERE site_id=$1", id).Scan(&events))
	require.Equal(t, 2, events)
	require.NoError(t, settings.Set(ctx, key, `{"enabled":false}`))
	host, err = app.ResolveSite(ctx, hostname)
	require.NoError(t, err)
	require.False(t, host.Enabled)
	require.NoError(t, settings.Set(ctx, key, `{"enabled":true}`))
	host, err = app.ResolveSite(ctx, hostname)
	require.NoError(t, err)
	require.True(t, host.Enabled)
	require.Equal(t, "Site A", host.Name)
}
