//go:build integration && !red_old

package repository

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func TestPartnerCustomerOffers(t *testing.T) {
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
	sites := NewPartnerRepository(client, &config.Config{})
	owner := mustCreateUser(t, client, &service.User{})
	site, err := sites.CreateSite(ctx, owner.ID, "test", map[string]string{})
	require.NoError(t, err)
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := integrationDB.ExecContext(ctx, query, args...)
		require.NoError(t, err)
	}
	t.Cleanup(func() {
		exec("DELETE FROM partner_group_prices WHERE site_id=$1", site.ID)
		for _, table := range []string{"partner_events", "partner_domains"} {
			exec("DELETE FROM "+table+" WHERE site_id=$1", site.ID)
		}
		exec("DELETE FROM partner_sites WHERE id=$1", site.ID)
	})

	host, err := sites.FindSiteByHost(ctx, site.Host)
	require.NoError(t, err)
	scoped := service.WithPartnerHost(ctx, host)
	require.Zero(t, host.PriceRevision)
	ownerGroup := mustCreateGroup(t, client, &service.Group{Name: "public-" + uuid.NewString(), Status: "active", RateMultiplier: 0.8})
	hidden := mustCreateGroup(t, client, &service.Group{Name: "private-" + uuid.NewString(), Status: "active", RateMultiplier: 0.6})
	exec("UPDATE groups SET partner_available=false WHERE id=$1", hidden.ID)
	customer := mustCreateUser(t, client, &service.User{})
	exec("UPDATE users SET partner_site_id=$1 WHERE id=$2", site.ID, customer.ID)
	t.Cleanup(func() { exec("UPDATE users SET partner_site_id=NULL WHERE id=$1", customer.ID) })
	groupRepo := NewGroupRepository(client, integrationDB)
	keyRepo := NewAPIKeyRepository(client, integrationDB)
	seed := uuid.NewString()
	k := &service.APIKey{UserID: customer.ID, Key: seed, Name: "test", Status: service.StatusActive, GroupID: &ownerGroup.ID}
	require.NoError(t, keyRepo.Create(scoped, k))
	check := func(wantName string, want float64) {
		t.Helper()
		catalog, err := groupRepo.ListActive(scoped)
		require.NoError(t, err)
		found := false
		for _, g := range catalog {
			require.NotEqual(t, hidden.ID, g.ID)
			if g.ID == ownerGroup.ID {
				found = true
				require.Equal(t, wantName, g.Name)
				require.InDelta(t, want, g.RateMultiplier, 1e-10)
			}
		}
		require.True(t, found)
		bound, err := groupRepo.GetByID(scoped, ownerGroup.ID)
		require.NoError(t, err)
		require.Equal(t, wantName, bound.Name)
		require.InDelta(t, want, bound.RateMultiplier, 1e-10)
		restored, err := keyRepo.GetByID(scoped, k.ID)
		require.NoError(t, err)
		auth, err := keyRepo.GetByKeyForAuth(scoped, seed)
		require.NoError(t, err)
		require.Equal(t, host.PriceRevision, auth.PartnerRevision)
		require.Equal(t, site.ID, auth.PartnerSiteID)
		for _, g := range []*service.Group{restored.Group, auth.Group} {
			require.True(t, g.OfferedToPartner(scoped))
			require.Equal(t, wantName, g.Name)
			require.InDelta(t, want, g.RateMultiplier, 1e-10)
			require.InDelta(t, 0.8, g.PartnerQuote.Purchase.InexactFloat64(), 1e-10)
		}
	}
	check(ownerGroup.Name, 0.96)
	app := service.NewPartnerService(sites, nil)
	sheet, err := app.PartnerGroups(ctx, owner.ID)
	require.NoError(t, err)
	var edit service.PartnerGroupEdit
	for _, row := range sheet.Groups {
		if row.GroupID == ownerGroup.ID {
			edit = row.PartnerGroupEdit
		}
	}
	edit.DisplayName = "retail"
	edit.Amount = decimal.New(5, -1)
	saved, err := app.SavePartnerGroups(ctx, owner.ID, decimal.Zero, []service.PartnerGroupEdit{edit})
	require.NoError(t, err)
	host, err = sites.FindSiteByHost(ctx, site.Host)
	require.NoError(t, err)
	require.Positive(t, host.PriceRevision)
	scoped = service.WithPartnerHost(ctx, host)
	check(edit.DisplayName, 1.2)
	base, err := groupRepo.GetByID(ctx, ownerGroup.ID)
	require.NoError(t, err)
	require.Equal(t, ownerGroup.Name, base.Name)
	require.Equal(t, 0.8, base.RateMultiplier)
	edit = saved[0].PartnerGroupEdit
	// A main administrator can withdraw a group in the same policy editor.
	denied := &service.PartnerPolicy{Enabled: true, GroupOffers: map[int64]bool{ownerGroup.ID: false}}
	rawPolicy, err := json.Marshal(denied)
	require.NoError(t, err)
	require.NoError(t, settings.Set(ctx, key, string(rawPolicy)))
	host, err = sites.FindSiteByHost(ctx, site.Host)
	require.NoError(t, err)
	scoped = service.WithPartnerHost(ctx, host)
	revoked, err := keyRepo.GetByID(scoped, k.ID)
	require.NoError(t, err)
	require.Nil(t, revoked.Group)
	frozen, err := keyRepo.GetByKeyForAuth(scoped, seed)
	require.NoError(t, err)
	require.NotNil(t, frozen.Group)
	require.False(t, frozen.Group.OfferedToPartner(scoped))
	_, err = groupRepo.GetByID(scoped, ownerGroup.ID)
	require.Error(t, err)
	offers, err := app.PartnerGroups(ctx, owner.ID)
	require.NoError(t, err)
	for _, row := range offers.Groups {
		require.NotEqual(t, ownerGroup.ID, row.GroupID)
	}
	require.NoError(t, settings.Set(ctx, key, `{"enabled":true}`))
	host, err = sites.FindSiteByHost(ctx, site.Host)
	require.NoError(t, err)
	scoped = service.WithPartnerHost(ctx, host)
	edit.Enabled = false
	_, err = app.SavePartnerGroups(ctx, owner.ID, decimal.Zero, []service.PartnerGroupEdit{edit})
	require.NoError(t, err)
	_, err = groupRepo.GetByID(scoped, ownerGroup.ID)
	require.ErrorIs(t, err, service.ErrGroupNotAllowed)
	inactive, err := keyRepo.GetByKeyForAuth(scoped, seed)
	require.NoError(t, err)
	require.Nil(t, inactive.Group)
}
