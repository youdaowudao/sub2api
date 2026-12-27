//go:build integration && !red_old

package repository

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func TestPartnerGroupPrices(t *testing.T) {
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

	app := service.NewPartnerService(sites, nil)
	a := mustCreateGroup(t, client, &service.Group{Name: "base-" + uuid.NewString(), Status: "active", RateMultiplier: 0.8})
	b := mustCreateGroup(t, client, &service.Group{Name: "extra-" + uuid.NewString(), Status: "active", RateMultiplier: 1})
	catalog := func() map[int64]service.PartnerGroupRow {
		t.Helper()
		sheet, err := app.PartnerGroups(ctx, owner.ID)
		require.NoError(t, err)
		result := make(map[int64]service.PartnerGroupRow)
		for _, row := range sheet.Groups {
			result[row.GroupID] = row
		}
		return result
	}
	first := catalog()
	q := first[a.ID]
	require.True(t, q.Sale.Equal(decimal.New(96, -2)))
	require.True(t, q.Profit.Equal(decimal.New(1667, -2)))
	require.True(t, q.Enabled)
	edit := q.PartnerGroupEdit
	edit.Mode = service.PartnerPriceManual
	edit.Amount = decimal.New(12, -1)
	edit.DisplayName = "  Retail  "
	edit.Description = "Public description"
	edit.Position = 8
	second := first[b.ID].PartnerGroupEdit
	second.Enabled = false
	other := mustCreateUser(t, client, &service.User{})
	_, err = app.SavePartnerGroups(ctx, other.ID, []service.PartnerGroupEdit{edit})
	require.ErrorIs(t, err, service.ErrPartnerSiteNotFound)
	_, err = app.SavePartnerGroups(ctx, owner.ID, []service.PartnerGroupEdit{edit, edit})
	require.Error(t, err)
	lower := edit
	lower.Amount = decimal.New(6, -1)
	_, err = app.SavePartnerGroups(ctx, owner.ID, []service.PartnerGroupEdit{second, lower})
	require.Error(t, err)
	require.True(t, catalog()[b.ID].Enabled)
	_, err = app.SavePartnerGroups(ctx, owner.ID, []service.PartnerGroupEdit{edit, second})
	require.NoError(t, err)
	got := catalog()
	require.Equal(t, "Retail", got[a.ID].DisplayName)
	require.True(t, got[a.ID].Sale.Equal(edit.Amount))
	require.False(t, got[b.ID].Enabled)
	require.Equal(t, int64(1), got[a.ID].Revision)
	// The main rate changed while a confirmation dialog was open.
	exec("UPDATE groups SET rate_multiplier=2 WHERE id=$1", a.ID)
	_, err = app.SavePartnerGroups(ctx, owner.ID, []service.PartnerGroupEdit{got[a.ID].PartnerGroupEdit})
	require.Error(t, err)
	live := catalog()[a.ID]
	require.True(t, live.Sale.Equal(decimal.NewFromInt(3)))
	textOnly := live.PartnerGroupEdit
	textOnly.Amount = live.Sale
	textOnly.Description = "Edited without changing the markup"
	saved, err := app.SavePartnerGroups(ctx, owner.ID, []service.PartnerGroupEdit{textOnly})
	require.NoError(t, err)
	require.True(t, saved[0].Reference.Equal(decimal.New(8, -1)))
	require.True(t, catalog()[a.ID].Sale.Equal(decimal.NewFromInt(3)))
	// Interleaving the write after another editor's validation exercises the
	// database revision predicate. The unchanged row must roll back, too.
	stale := []service.PartnerGroupRow{live, got[b.ID]}
	for i := range stale {
		stale[i].Revision++
	}
	err = sites.InTransaction(ctx, func(tx context.Context) error { return sites.StorePartnerGroups(tx, owner.ID, stale) })
	require.Error(t, err)
	require.Equal(t, int64(1), catalog()[b.ID].Revision)
	for _, scope := range []service.PartnerScope{{ActorID: owner.ID}, {Admin: true, ActorID: other.ID, SiteID: site.ID}} {
		logs, n, err := sites.ReadEvents(ctx, scope, 0, 20)
		require.NoError(t, err)
		require.GreaterOrEqual(t, n, int64(2))
		require.GreaterOrEqual(t, len(logs), 2)
		for i, want := range []int{1, 2} {
			require.Equal(t, "groups", logs[i].Action)
			require.Len(t, logs[i].Before["groups"], want)
			require.Len(t, logs[i].After["groups"], want)
		}
	}
	// At purchase 2, the previous manual 1.2 became 3. A second purchase
	// change to 1 allows the owner to explicitly restore 1.2.
	exec("UPDATE groups SET rate_multiplier=1 WHERE id=$1", a.ID)
	reprice := catalog()[a.ID].PartnerGroupEdit
	saved, err = app.SavePartnerGroups(ctx, owner.ID, []service.PartnerGroupEdit{reprice})
	require.NoError(t, err)
	require.True(t, saved[0].Reference.Equal(decimal.NewFromInt(1)))
	require.True(t, catalog()[a.ID].Sale.Equal(decimal.New(12, -1)))
	// Editing a suspended site is denied even with the valid quote from an
	// already-open tab. Recheck suspension again at the write boundary.
	draft := catalog()[a.ID]
	edits := []service.PartnerGroupEdit{draft.PartnerGroupEdit}
	draft.Revision++
	const pause = "UPDATE partner_sites SET state=$1 WHERE id=$2"
	reject := func() {
		t.Helper()
		_, e := app.SavePartnerGroups(ctx, owner.ID, edits)
		require.Error(t, e)
		e = sites.InTransaction(ctx, func(tx context.Context) error {
			return sites.StorePartnerGroups(tx, owner.ID, []service.PartnerGroupRow{draft})
		})
		require.Error(t, e)
	}
	exec(pause, "paused", site.ID)
	reject()
	exec(pause, "active", site.ID)
	require.NoError(t, settings.Set(ctx, key, `{"enabled":false}`))
	reject()
	require.NoError(t, settings.Set(ctx, key, `{"enabled":true}`))
	require.Equal(t, draft.Revision-1, catalog()[a.ID].Revision)
	logs, _, err := sites.ReadEvents(ctx, service.PartnerScope{ActorID: owner.ID}, 0, 10)
	require.NoError(t, err)
	require.Len(t, logs, 4)
	require.Equal(t, "groups", logs[0].Action)
	exec("UPDATE groups SET status='disabled' WHERE id=$1", a.ID)
	require.NotContains(t, catalog(), a.ID)

	// A preferences-only save should commit exactly once, with no price edit.
	choice := &service.AssistantGroupEdit{
		Previous: map[string]int64{},
		Next:     map[string]int64{"codex": -1, "image": 0, "claude": 0, "antigravity": 0},
	}
	saved, err = app.SavePartnerGroups(ctx, owner.ID, nil, choice)
	require.NoError(t, err)
	require.Empty(t, saved)
	after, err := app.PartnerGroups(ctx, owner.ID)
	require.NoError(t, err)
	require.Equal(t, choice.Next, after.AssistantGroups)
	_, err = app.SavePartnerGroups(ctx, owner.ID, nil, choice)
	require.Error(t, err, "a stale browser must not overwrite the owner's settings")
	logs, _, err = sites.ReadEvents(ctx, service.PartnerScope{ActorID: owner.ID}, 0, 10)
	require.NoError(t, err)
	require.Len(t, logs, 5)
}
