//go:build integration && !red_old

package repository

import (
	"context"
	"fmt"
	"strings"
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
	const fullPolicy = `{"enabled":true,"domain_suffix":"shops.example","verified_sites":[{"site_id":"main","web":["https://shop.example"]}],"min_days":15,"min_recharge":100}`
	require.NoError(t, settings.Set(ctx, key, fullPolicy))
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
		require.True(t, strings.HasSuffix(site.Host, ".shops.example"))
		require.Equal(t, "https://"+site.Host, site.Temporary)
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
	require.Empty(t, updated.Addresses.Web)
	host, err = app.ResolveSite(ctx, hostname)
	require.NoError(t, err)
	require.Equal(t, "Site A", host.PublicSettings().SiteName)
	require.Equal(t, "/a.png", host.PublicSettings().SiteBrand.QRURL)
	var events int
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*) FROM partner_events WHERE site_id=$1", id).Scan(&events))
	require.Equal(t, 2, events)
	require.NoError(t, settings.Set(ctx, key, strings.Replace(fullPolicy, `"enabled":true`, `"enabled":false`, 1)))
	host, err = app.ResolveSite(ctx, hostname)
	require.NoError(t, err)
	require.False(t, host.Enabled)
	require.NoError(t, settings.Set(ctx, key, fullPolicy))
	host, err = app.ResolveSite(ctx, hostname)
	require.NoError(t, err)
	require.True(t, host.Enabled)
	require.Equal(t, "Site A", host.Name)

	// The customer admission path must honor both independent holds, including
	// a second hold while the site is already paused. Owner operations are
	// always scoped by the logged-in owner even when the request has a site ID.
	ownerScope := service.PartnerScope{ActorID: a.ID}
	platformScope := service.PartnerScope{ActorID: b.ID, SiteID: id, Admin: true}
	other, e := app.SetState(ctx, service.PartnerScope{ActorID: b.ID, SiteID: id}, false, "")
	if e == nil {
		require.NotEqual(t, id, other.SiteID)
	}
	checkState := func(by service.PartnerScope, active, ownerPaused, adminPaused bool) {
		t.Helper()
		state, err := app.SetState(ctx, by, active, "test")
		require.NoError(t, err)
		require.Equal(t, id, state.SiteID)
		require.Equal(t, ownerPaused, state.OwnerPaused)
		require.Equal(t, adminPaused, state.AdminPaused)
		require.Equal(t, !ownerPaused && !adminPaused, state.State == "active")
		route, err := app.ResolveSite(ctx, hostname)
		require.NoError(t, err)
		require.Equal(t, !ownerPaused && !adminPaused, route.Enabled)
	}
	checkState(ownerScope, false, true, false)
	checkState(ownerScope, false, true, false)
	checkState(platformScope, false, true, true)
	checkState(ownerScope, true, false, true)
	checkState(ownerScope, false, true, true)
	checkState(platformScope, true, true, false)
	checkState(ownerScope, true, false, false)
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*) FROM partner_events WHERE site_id=$1 AND action IN ('owner_pause','owner_resume','pause','resume')", id).Scan(&events))
	require.Equal(t, 6, events)

	// This uses the actual owner snapshot, drafted settings, unique claim and
	// serving query. The public routing check itself is covered with fake DNS.
	workspace, err := app.Workspace(ctx, a.ID, false)
	require.NoError(t, err)
	store := sites.(*partnerRepository)
	proof := workspace.Site.Proof
	_, err = store.PreparePartnerDomains(ctx, a.ID, *addresses, proof)
	require.NoError(t, err)
	require.NoError(t, store.PublishPartnerDomains(ctx, a.ID, *addresses, proof, false))
	for _, host := range []string{hostname, "www.a.example", "api.a.example"} {
		actual, e := app.ResolveSite(ctx, host)
		require.NoError(t, e)
		require.Equal(t, id, actual.ID)
		require.Equal(t, hostname == host, actual.Temporary)
		require.Equal(t, addresses.Web[0], actual.ResetOrigin())
		require.Equal(t, addresses.API[0], actual.PublicSettings().APIBaseURL)
	}
	profile, err := app.Workspace(ctx, a.ID, false)
	require.NoError(t, err)
	require.Equal(t, "https://"+hostname, profile.Site.Temporary)
	require.Equal(t, "www.a.example", profile.Site.Host)
	require.Len(t, profile.Site.Addresses.Web, 1)
	// Changing a draft in another tab invalidates the old approval. The online
	// custom host and the backup still refer to the original customer accounts.
	_, err = app.SaveBrand(ctx, a.ID, "Site A", "", brand, nil, &service.SiteAddresses{Web: []string{"abc"}})
	require.NoError(t, err)
	require.ErrorIs(t, store.PublishPartnerDomains(ctx, a.ID, *addresses, proof, true), service.ErrPartnerDomainChanged)
	for _, origin := range []string{hostname, "www.a.example"} {
		live, e := app.ResolveSite(ctx, origin)
		require.NoError(t, e)
		require.Equal(t, id, live.ID)
	}

	// A stale settings tab cannot move the permanent backup to the main site,
	// and a main-site save cannot be raced through the TXT claim path.
	require.Error(t, settings.Set(ctx, key, fmt.Sprintf(`{"enabled":true,"verified_sites":[{"site_id":"main","web":["https://%s/"]}]}`, hostname)))
	var domain string
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT hostname FROM partner_domains WHERE site_id=$1 AND platform", id).Scan(&domain))
	require.Equal(t, hostname, domain)
	_, err = integrationDB.ExecContext(ctx, "INSERT INTO partner_domains(hostname,site_id,active) VALUES ('shop.example',$1,false)", id)
	require.Error(t, err)
	// Both active names remain after an administrator collision.
	for _, domain := range []string{hostname, "www.a.example"} {
		original, e := app.ResolveSite(ctx, domain)
		require.NoError(t, e)
		require.Equal(t, a.ID, original.OwnerID)
	}

	// A failed claim never starts the timer. Locking before final publication
	// must also reject a second verification that started from an old snapshot.
	replace := func(name string, want error) {
		next := &service.SiteAddresses{Web: []string{"https://" + name}}
		draft, e := app.SaveBrand(ctx, a.ID, "Site A", "", brand, nil, next)
		require.NoError(t, e)
		_, e = store.PreparePartnerDomains(ctx, a.ID, *next, draft.Proof)
		require.NoError(t, e)
		e = store.PublishPartnerDomains(ctx, a.ID, *next, draft.Proof, true)
		if want == nil {
			require.NoError(t, e)
		} else {
			require.ErrorIs(t, e, want)
		}
	}
	replace("next.a.example", nil)
	replace("newer.a.example", service.ErrPartnerDomainChanged)
	profile, err = app.Workspace(ctx, a.ID, false)
	require.NoError(t, err)
	require.Positive(t, profile.Site.DomainWaitSeconds)
	require.Equal(t, "next.a.example", profile.Site.Host)
	_, err = integrationDB.ExecContext(ctx, "UPDATE partner_sites SET domain_replaced_at=now()-interval '1 hour' WHERE id=$1", id)
	require.NoError(t, err)
	replace("newer.a.example", nil)
}
