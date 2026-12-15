//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/stretchr/testify/require"
)

func TestAccountOpsCatalogCurrentMembershipAndCostReadReuse(t *testing.T) {
	_, card, _ := adminCostFixture()
	g := Group{ID: 8, Platform: PlatformOpenAI, Status: StatusActive, AllowImageGeneration: true, RateMultiplier: 1, ModelPricing: []ChannelModelPricing{*card}}
	a := videoCatalogTestAccount(8, []string{"m"}, map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 15, "default_seconds": 5,
		"cost_rules": []VideoRelayPriceRule{videoCatalogTestRule("720p", 5, 15, false, VideoRelayPricePerSecond, 1)}})
	a.ID = 1
	a.GroupIDs = []int64{8, 99}
	a.Groups = []*Group{&g, {ID: 99, Name: "STALE_GROUP_RELATION"}}
	b := a
	b.ID = 2
	c := a
	c.ID = 3
	c.Credentials = map[string]any{}
	for k, v := range a.Credentials {
		c.Credentials[k] = v
	}
	c.Credentials["model_mapping"] = map[string]any{"not-for-sale": "not-for-sale"}
	repo := &videoAdminCatalogRepo{group: g, extraGroups: []Group{{ID: 99, Name: "OUTSIDE_SCOPE_GROUP", Platform: PlatformOpenAI, RateMultiplier: 999}}, quotes: []VideoRelayQuoteAccount{VideoRelayQuoteFromAccount(&a), VideoRelayQuoteFromAccount(&b), VideoRelayQuoteFromAccount(&c)}}
	plaza := &ModelPlazaService{groupRepo: repo, videoGateway: &OpenAIGatewayService{cfg: &config.Config{}, accountRepo: &videoCatalogTestRepo{accounts: []Account{a, b, c}}}}
	ctx := accountOpsTestContext(8)
	// Existing split rules must work without administrators reselecting grants.
	p := adminaccess.FromContext(ctx)
	p.Policy.Rules[0].GroupIDs = []int64{8, 99}
	p.Policy.Rules = append(p.Policy.Rules, adminaccess.Rule{Permissions: []string{"groups.pricing.read"}, GroupIDs: []int64{8}})
	jwt, err := plaza.AdminVideoCatalog(context.Background(), 8)
	require.NoError(t, err)
	require.ElementsMatch(t, []int64{1, 2}, repo.lastIDs, "original cost read includes only used lanes")
	repo.calls = 0
	got, err := plaza.AdminVideoCatalog(ctx, 8)
	require.NoError(t, err)
	require.Equal(t, 1, repo.calls, "authorization and cost projection share one read")
	require.ElementsMatch(t, []int64{1, 2, 3}, repo.lastIDs, "authorization preloads the unused eligible lane too")
	require.NotEmpty(t, got.Selected.Models)
	require.Len(t, got.Groups, 2, "authorized group picker may include both groups")
	require.Equal(t, []VideoCatalogGroupRef{videoGroupRef(&g)}, got.Selected.Models[0].Source.Accounts[0].Groups)
	require.Equal(t, []int64{8}, got.Selected.Models[0].Source.Accounts[0].GroupIDs)
	raw, e := json.Marshal(got.Selected)
	require.NoError(t, e)
	require.NotContains(t, string(raw), "OUTSIDE_SCOPE_GROUP")
	require.NotContains(t, string(raw), "STALE_GROUP_RELATION")
	require.NotContains(t, string(raw), `"id":99`)
	// Only the administrator receives the edit revision. All cost data must still match.
	require.NotContains(t, string(raw), `"expected_cost_revision"`)
	lines := jwt.Selected.ModelCosts["m"].Lines
	require.Len(t, lines, 2)
	for i := range lines {
		require.NotEmpty(t, lines[i].ExpectedCostRevision)
		lines[i].ExpectedCostRevision = ""
	}
	require.Equal(t, jwt.Selected.ModelCosts, got.Selected.ModelCosts, "preloaded superset must not change the cost calculation")
	repo.quotes[1].GroupIDs = []int64{99} // scheduler still contains the old group.
	got, err = plaza.AdminVideoCatalog(ctx, 8)
	require.NoError(t, err)
	require.Len(t, got.Selected.Models[0].Source.Accounts, 1)
	require.EqualValues(t, 1, got.Selected.Models[0].Source.Accounts[0].AccountID)
	require.Len(t, got.Selected.ModelCosts["m"].Lines, 1)
	repo.err = errors.New("scope read unavailable")
	got, err = plaza.AdminVideoCatalog(ctx, 8)
	require.NoError(t, err)
	require.Equal(t, VideoCatalogTemporarilyUnavailable, got.Selected.VideoCatalog)
	require.Empty(t, got.Selected.Models)
	jwt, err = plaza.AdminVideoCatalog(context.Background(), 8)
	require.NoError(t, err)
	require.NotEmpty(t, jwt.Selected.Models, "JWT cost failure remains a partial cost failure")
	require.True(t, jwt.Selected.CostUnavailable)
	repo.calls = 0
	withoutPrice, err := plaza.AdminVideoCatalog(accountOpsTestContext(8), 8)
	require.NoError(t, err)
	require.Equal(t, VideoCatalogPriceAccessRequired, withoutPrice.Selected.VideoCatalog)
	require.Empty(t, withoutPrice.Selected.Models)
	require.Zero(t, repo.calls, "no price grant means no price-derived calculation")
	_, err = plaza.AdminVideoCatalog(accountOpsTestContext(99), 8)
	require.ErrorIs(t, err, ErrGroupNotFound)
}
