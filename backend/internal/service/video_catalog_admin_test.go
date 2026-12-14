//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func adminCostFixture() (VideoModelCombination, *ChannelModelPricing, []VideoRelayPriceRule) {
	row := VideoModelCombination{Resolution: "720p", Seconds: VideoModelSeconds{Min: 5, Max: 15}, Price: VideoModelPrice{Unit: "per_output_second", Amount: 1.5}}
	sale := videoCatalogTestRule("720p", 5, 15, false, VideoRelayPricePerSecond, 1.5)
	return row, &ChannelModelPricing{Models: []string{"m"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{sale}}, []VideoRelayPriceRule{videoCatalogTestRule("720p", 5, 15, false, VideoRelayPricePerSecond, 1)}
}
func TestVideoCatalogAdminCostCheckpointsAndMargins(t *testing.T) {
	row, card, rules := adminCostFixture()
	rules = append(rules, videoCatalogTestRule("720p", 8, 9, false, VideoRelayPricePerItem, 12))
	// Exact resolution/range precedence selects the narrow expensive tier.
	rules[0] = videoCatalogTestRule("", 5, 15, false, VideoRelayPricePerSecond, 1)
	segments := []videoCatalogSegment{{row: row, bounds: videoRelaySecondsRange{5, 15}, account: 0}, {row: row, bounds: videoRelaySecondsRange{5, 10}, account: 1}}
	points := videoCatalogCostCheckpoints(row, 0, segments, rules)
	require.Equal(t, []int{5, 7, 8, 9, 10, 15}, points)
	got := videoCatalogLineCost(1, row, card, rules, points, decimal.NewFromInt(1), "")
	require.Equal(t, "mixed", got.Cost.Unit)
	require.Equal(t, 0.0, *got.MarginPercent, "8s sale is 12, cost is 12")
	require.Equal(t, []int{5, 10}, videoCatalogCostCheckpoints(row, 1, segments, nil))
	for _, tc := range []struct{ sale, cost, want float64 }{{1.49999, 1, 49.99}, {0.99999, 1, -0.01}, {1.5, 1, 50}, {1.4999, 1, 49.99}} {
		card.VideoRules[0].Price = &tc.sale
		rules = []VideoRelayPriceRule{videoCatalogTestRule("720p", 5, 15, false, VideoRelayPricePerSecond, tc.cost)}
		got = videoCatalogLineCost(1, row, card, rules, []int{5, 15}, decimal.NewFromInt(1), "")
		require.NotNil(t, got.MarginPercent)
		require.Equal(t, tc.want, *got.MarginPercent)
	}
	got = videoCatalogLineCost(1, row, card, rules, []int{5, 15}, decimal.Zero, "")
	require.NotNil(t, got.MarginPercent)
	require.Equal(t, -100.0, *got.MarginPercent)
	tiny := math.SmallestNonzeroFloat64
	rules[0].Price = &tiny
	got = videoCatalogLineCost(1, row, card, rules, []int{5}, decimal.NewFromInt(1), "")
	require.Equal(t, "invalid", got.CostReason)
	require.Nil(t, got.Cost)
	require.Nil(t, got.MarginPercent)
	zero := 0.0
	rules[0].Price = &zero
	got = videoCatalogLineCost(1, row, card, rules, []int{5, 15}, decimal.NewFromInt(1), "")
	require.Nil(t, got.MarginPercent)
	require.Zero(t, got.Cost.Min)
	// Rounded group multiplier, rather than the catalogue float, determines margin.
	sale := 1.0
	card.VideoRules[0].Price = &sale
	rules[0].Price = &sale
	got = videoCatalogLineCost(1, row, card, rules, []int{5}, decimal.NewFromFloat(1.49996).Round(4), "")
	require.Equal(t, 50.0, *got.MarginPercent)
}
func TestVideoCatalogAdminCostReasons(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		change       func(*VideoModelCombination, *ChannelModelPricing, *[]VideoRelayPriceRule)
	}{
		{"empty", "missing", func(_ *VideoModelCombination, _ *ChannelModelPricing, r *[]VideoRelayPriceRule) { *r = nil }},
		{"uncovered", "uncovered", func(_ *VideoModelCombination, _ *ChannelModelPricing, r *[]VideoRelayPriceRule) {
			(*r)[0].Resolution = "480p"
		}},
		{"null_price", "missing", func(_ *VideoModelCombination, _ *ChannelModelPricing, r *[]VideoRelayPriceRule) { (*r)[0].Price = nil }},
		{"invalid_price", "invalid", func(_ *VideoModelCombination, _ *ChannelModelPricing, r *[]VideoRelayPriceRule) {
			v := math.NaN()
			(*r)[0].Price = &v
		}},
		{"mode_mismatch", "uncovered", func(_ *VideoModelCombination, _ *ChannelModelPricing, r *[]VideoRelayPriceRule) {
			(*r)[0].ReferenceBillingMode = VideoRelayReferenceSecondsMode
		}},
		{"missing_reference", "missing", func(row *VideoModelCombination, c *ChannelModelPricing, r *[]VideoRelayPriceRule) {
			row.Price.ReferenceBillingMode = VideoRelayReferenceSecondsMode
			c.VideoRules[0].ReferenceBillingMode = VideoRelayReferenceSecondsMode
			(*r)[0].ReferenceBillingMode = VideoRelayReferenceSecondsMode
		}},
		{"invalid_reference", "invalid", func(row *VideoModelCombination, c *ChannelModelPricing, r *[]VideoRelayPriceRule) {
			row.Price.ReferenceBillingMode = VideoRelayReferenceSecondsMode
			c.VideoRules[0].ReferenceBillingMode = VideoRelayReferenceSecondsMode
			(*r)[0].ReferenceBillingMode = VideoRelayReferenceSecondsMode
			v := 0.0
			(*r)[0].ReferencePrice = &v
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row, card, rules := adminCostFixture()
			tc.change(&row, card, &rules)
			got := videoCatalogLineCost(1, row, card, rules, []int{5}, decimal.NewFromInt(1), "")
			require.Equal(t, tc.reason, got.CostReason)
			require.Nil(t, got.Cost)
			require.Nil(t, got.MarginPercent)
			require.Nil(t, got.ReferenceCostPerSecond)
			require.Nil(t, got.ReferenceMarginPercent)
		})
	}
	for _, reason := range []string{"invalid", "ambiguous"} {
		row, card, rules := adminCostFixture()
		got := videoCatalogLineCost(1, row, card, rules, []int{5}, decimal.NewFromInt(1), reason)
		require.Equal(t, reason, got.CostReason)
		require.Nil(t, got.Cost)
	}
}
func TestVideoCatalogAdminReferenceCost(t *testing.T) {
	row, card, rules := adminCostFixture()
	row.References.MinVideos = 1
	row.Price.ReferenceBillingMode = VideoRelayReferenceSecondsMode
	for _, r := range []*VideoRelayPriceRule{&card.VideoRules[0], &rules[0]} {
		r.HasReferenceVideo = true
		r.ReferenceBillingMode = VideoRelayReferenceSecondsMode
		v := 1.0
		r.ReferencePrice = &v
	}
	for _, tc := range []struct{ sale, want float64 }{{1.5, 50}, {1.4999, 49.99}, {0.99999, -0.01}} {
		card.VideoRules[0].ReferencePrice = &tc.sale
		got := videoCatalogLineCost(1, row, card, rules, []int{5, 15}, decimal.NewFromInt(1), "")
		require.Equal(t, tc.want, *got.ReferenceMarginPercent)
	}
	card.VideoRules[0].ReferencePrice = new(float64)
	*card.VideoRules[0].ReferencePrice = 3
	rules = append(rules, videoCatalogTestRule("720p", 10, 15, true, VideoRelayPricePerSecond, 1))
	rules[0].MaxSeconds = 9
	rules[1].ReferenceBillingMode = VideoRelayReferenceSecondsMode
	v := 2.0
	rules[1].ReferencePrice = &v
	got := videoCatalogLineCost(1, row, card, rules, []int{5, 9, 10, 15}, decimal.NewFromInt(1), "")
	require.Equal(t, 2.0, *got.ReferenceCostPerSecond)
	require.Equal(t, 50.0, *got.ReferenceMarginPercent)
}

type videoAdminCatalogRepo struct {
	channel   *VideoRelayQuoteChannel
	omitGroup bool
	lastIDs   []int64
	GroupRepository
	group       Group
	extraGroups []Group
	quotes      []VideoRelayQuoteAccount
	err         error
	calls       int
}

func (r *videoAdminCatalogRepo) ListVideoCatalogGroups(context.Context, bool) ([]Group, error) {
	return append([]Group{r.group}, r.extraGroups...), nil
}
func (r *videoAdminCatalogRepo) LoadVideoRelayComparison(_ context.Context, gids, ids []int64) ([]VideoRelayQuoteGroup, []VideoRelayQuoteAccount, error) {
	r.calls++
	r.lastIDs = ids
	groups := []VideoRelayQuoteGroup{VideoRelayQuoteFromGroup(&r.group, r.channel)}
	for i := range r.extraGroups {
		groups = append(groups, VideoRelayQuoteFromGroup(&r.extraGroups[i], nil))
	}
	if r.omitGroup {
		groups = nil
	}
	quotes := make([]VideoRelayQuoteAccount, 0, len(ids))
	for _, a := range r.quotes {
		for _, id := range ids {
			if a.ID == id {
				quotes = append(quotes, a)
				break
			}
		}
	}
	return groups, quotes, r.err
}
func TestVideoCatalogAdminCostsReadAndPartialLines(t *testing.T) {
	row, card, _ := adminCostFixture()
	g := Group{ID: 8, Platform: PlatformOpenAI, Status: StatusActive, AllowImageGeneration: true, RateMultiplier: 1, ModelPricing: []ChannelModelPricing{*card}}
	makeAccount := func(id int64, end int, amount float64) Account {
		a := videoCatalogTestAccount(8, []string{"m"}, map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": end, "default_seconds": 5, "cost_rules": []VideoRelayPriceRule{videoCatalogTestRule("720p", 5, end, false, VideoRelayPricePerSecond, amount)}})
		a.ID = id
		return a
	}
	a, b := makeAccount(1, 15, 1), makeAccount(2, 10, 1.2)
	repo := &videoAdminCatalogRepo{group: g, quotes: []VideoRelayQuoteAccount{VideoRelayQuoteFromAccount(&a), VideoRelayQuoteFromAccount(&b)}}
	gateway := &OpenAIGatewayService{cfg: &config.Config{}, accountRepo: &videoCatalogTestRepo{accounts: []Account{a, b}}}
	plaza := &ModelPlazaService{groupRepo: repo, videoGateway: gateway}
	result, err := plaza.AdminVideoCatalog(context.Background(), 8)
	require.NoError(t, err)
	require.Equal(t, 1, repo.calls)
	require.False(t, result.Selected.CostUnavailable)
	require.Len(t, result.Selected.Models, 1)
	costs := result.Selected.ModelCosts["m"]
	require.Len(t, costs.Lines, 2)
	foundBroad := false
	for i, r := range result.Selected.Models[0].Video.Combinations {
		if r.Seconds.Min == row.Seconds.Min && r.Seconds.Max == row.Seconds.Max {
			foundBroad = true
			require.Len(t, costs.Combinations[i], 2)
			require.Equal(t, 25.0, *costs.Combinations[i][1].MarginPercent)
		}
	}
	require.True(t, foundBroad)
	require.Equal(t, []int64{1, 2}, repo.lastIDs)
	repo.channel = &VideoRelayQuoteChannel{Mapping: map[string]map[string]string{PlatformOpenAI: {"m*": "one", "*": "two"}}}
	result, err = plaza.AdminVideoCatalog(context.Background(), 8)
	require.NoError(t, err)
	require.Equal(t, "ambiguous", result.Selected.ModelCosts["m"].Combinations[0][0].CostReason)
	repo.channel = nil
	repo.omitGroup = true
	result, err = plaza.AdminVideoCatalog(context.Background(), 8)
	require.NoError(t, err)
	require.True(t, result.Selected.CostUnavailable)
	repo.omitGroup = false
	repo.quotes = repo.quotes[:1]
	result, err = plaza.AdminVideoCatalog(context.Background(), 8)
	require.NoError(t, err)
	require.Equal(t, "invalid", result.Selected.ModelCosts["m"].Combinations[0][1].CostReason)
	repo.err = errors.New("fixture cost read failure")
	result, err = plaza.AdminVideoCatalog(context.Background(), 8)
	require.NoError(t, err)
	require.True(t, result.Selected.CostUnavailable)
	require.Len(t, result.Selected.Models, 1)
	for _, line := range result.Selected.ModelCosts["m"].Lines {
		require.Nil(t, line.CostRules)
	}
	for _, costs := range result.Selected.ModelCosts["m"].Combinations {
		for _, c := range costs {
			require.Nil(t, c.Cost)
			require.Nil(t, c.MarginPercent)
			require.Empty(t, c.CostReason)
		}
	}
	// Diagnosis is an additive observer, including the no-lane path.
	for _, accounts := range [][]Account{{a, b}, {}} {
		gateway.accountRepo = &videoCatalogTestRepo{accounts: accounts}
		loader := func() (*channelLookup, error) { return nil, nil }
		old, err := gateway.videoCatalogForGroupWithSources(context.Background(), &g, loader, func() float64 { return 1 }, nil, nil)
		require.NoError(t, err)
		observed, err := gateway.videoCatalogForGroupWithSources(context.Background(), &g, loader, func() float64 { return 1 }, nil, &videoCatalogDiagnostics{})
		require.NoError(t, err)
		x, _ := json.Marshal(old)
		y, _ := json.Marshal(observed)
		require.Equal(t, string(x), string(y))
	}
}

func TestVideoCatalogIssues(t *testing.T) {
	_, card, _ := adminCostFixture()
	g := &Group{ID: 8, Platform: PlatformOpenAI, ModelPricing: []ChannelModelPricing{*card}}
	a := videoCatalogTestAccount(8, []string{"m", "missing"}, map[string]any{"model_overrides": map[string]any{"private-upstream": map[string]any{"resolutions": []string{"720p"}}}})
	diag := &videoCatalogDiagnostics{lanes: []*Account{&a}, models: map[string]videoCatalogModelDiag{}}
	for _, tc := range []struct {
		name, kind, restriction string
		md                      videoCatalogModelDiag
		allow                   bool
		selling                 bool
	}{
		{name: "no_route", kind: "no_route"},
		{name: "allowlist", kind: "restricted", restriction: "allowlist", allow: true},
		{name: "channel", kind: "restricted", restriction: "channel", md: videoCatalogModelDiag{routes: map[int]string{0: "private-upstream"}, blocked: 1}},
		{name: "no_sellable", kind: "no_sellable", md: videoCatalogModelDiag{routes: map[int]string{0: "private-upstream"}, passed: 1}},
		{name: "selling", selling: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g.ModelAllowlist = GroupModelAllowlist{Enabled: tc.allow, Models: []string{"other"}}
			diag.models["m"] = tc.md
			models := []VideoCatalogModel{}
			if tc.selling {
				models = append(models, VideoCatalogModel{ID: "m"})
			}
			issues := videoCatalogIssues(g, []ChannelModelPricing{*card}, models, diag)
			var found *VideoCatalogIssue
			for i := range issues {
				if issues[i].Model == "m" {
					found = &issues[i]
				}
			}
			if tc.selling {
				require.Nil(t, found)
			} else {
				require.NotNil(t, found)
				require.Equal(t, tc.kind, found.Kind)
				require.Equal(t, tc.restriction, found.Restriction)
			}
		})
	}
	g.ModelAllowlist = GroupModelAllowlist{}
	issues := videoCatalogIssues(g, []ChannelModelPricing{*card, *card}, nil, diag)
	require.Equal(t, "shadowed", issues[len(issues)-1].Kind)
	require.Equal(t, 1, issues[len(issues)-1].PriceCardIndex)
	diag.models = nil
	diag.lanes = nil
	issues = videoCatalogIssues(g, []ChannelModelPricing{*card}, nil, diag)
	require.Len(t, issues, 1)
	require.Equal(t, "no_route", issues[0].Kind)
	// Missing prices require an explicit video specification, not metadata.
	for _, tc := range []struct {
		name      string
		mapping   map[string]any
		overrides map[string]any
		want      bool
		channel   *VideoRelayQuoteChannel
	}{
		{name: "explicit", mapping: map[string]any{"missing": "base"}, overrides: map[string]any{"base": map[string]any{"min_seconds": 5}}, want: true},
		{name: "wildcard", mapping: map[string]any{"*": "base"}, overrides: map[string]any{"base": map[string]any{"min_seconds": 5}}},
		{name: "empty_override", mapping: map[string]any{"missing": "base"}, overrides: map[string]any{"base": map[string]any{}}},
		{name: "metadata", mapping: map[string]any{"missing": "base"}, overrides: map[string]any{"base": map[string]any{"cost_rules": []any{}}}},
		{name: "channel_remap", mapping: map[string]any{"missing": "base"}, overrides: map[string]any{"base": map[string]any{"min_seconds": 5}}, channel: &VideoRelayQuoteChannel{Mapping: map[string]map[string]string{PlatformOpenAI: {"missing": "other"}}}},
		{name: "empty_mapping_explicit", mapping: map[string]any{}, overrides: map[string]any{"missing": map[string]any{"min_seconds": 5}}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a.Credentials["model_mapping"] = tc.mapping
			a.Credentials[OpenAIVideoRelayCredentialsKey] = map[string]any{"model_overrides": tc.overrides}
			quote := VideoRelayQuoteFromGroup(g, tc.channel)
			diag := &videoCatalogDiagnostics{lanes: []*Account{&a}, lookup: quote.lookup()}
			issues := videoCatalogIssues(g, nil, nil, diag)
			require.Equal(t, tc.want, len(issues) > 0)
			if tc.want {
				require.Equal(t, "missing_price", issues[0].Kind)
				require.Equal(t, -1, issues[0].PriceCardIndex)
				require.Len(t, issues[0].Lines, 1)
			}
		})
	}
	// Any matched non-video card also prevents a missing-price diagnosis.
	a.Credentials["model_mapping"] = map[string]any{"m": "base"}
	a.Credentials[OpenAIVideoRelayCredentialsKey] = map[string]any{"model_overrides": map[string]any{"base": map[string]any{"min_seconds": 5}}}
	g.ModelPricing[0].BillingMode = BillingModePerRequest
	require.Empty(t, videoCatalogIssues(g, nil, nil, &videoCatalogDiagnostics{lanes: []*Account{&a}}))
}

func TestVideoCatalogIssuesFromRealAdminDiagnostics(t *testing.T) {
	for _, restricted := range []bool{false, true} {
		t.Run(map[bool]string{false: "no_sellable", true: "channel_restricted"}[restricted], func(t *testing.T) {
			_, card, _ := adminCostFixture()
			g := Group{ID: 8, Platform: PlatformOpenAI, Status: StatusActive, AllowImageGeneration: true, RateMultiplier: 1, ModelPricing: []ChannelModelPricing{*card}}
			resolution := "1080p"
			if restricted {
				resolution = "720p"
			}
			a := videoCatalogTestAccount(8, []string{"m"}, map[string]any{"resolutions": []string{resolution}, "min_seconds": 5, "max_seconds": 15, "default_seconds": 5})
			repo := &videoAdminCatalogRepo{group: g}
			gateway := &OpenAIGatewayService{cfg: &config.Config{}, accountRepo: &videoCatalogTestRepo{accounts: []Account{a}}}
			if restricted {
				channelRepo := &mockChannelRepository{
					listAllFn: func(context.Context) ([]Channel, error) {
						return []Channel{{ID: 1, Status: StatusActive, GroupIDs: []int64{8}, RestrictModels: true, BillingModelSource: BillingModelSourceRequested, ModelPricing: []ChannelModelPricing{{Platform: PlatformOpenAI, Models: []string{"other"}}}}}, nil
					},
					getGroupPlatformsFn: func(context.Context, []int64) (map[int64]string, error) {
						return map[int64]string{8: PlatformOpenAI}, nil
					},
				}
				gateway.channelService = NewChannelService(channelRepo, nil, nil, nil, nil)
			}
			result, err := (&ModelPlazaService{groupRepo: repo, videoGateway: gateway}).AdminVideoCatalog(context.Background(), 8)
			require.NoError(t, err)
			require.Empty(t, result.Selected.Models)
			require.Len(t, result.Selected.Issues, 1)
			issue := result.Selected.Issues[0]
			if restricted {
				require.Equal(t, "restricted", issue.Kind)
				require.Equal(t, "channel", issue.Restriction)
			} else {
				require.Equal(t, "no_sellable", issue.Kind)
			}
			require.Len(t, issue.Lines, 1)
			require.Len(t, issue.Sources, 1)
			require.Equal(t, "private-upstream", issue.Sources[0].BaseModel)
			require.Zero(t, repo.calls, "no combinations means no cost read")
		})
	}
}

func TestVideoCatalogKeepsRepairSourcesAndPartialRules(t *testing.T) {
	row, card, _ := adminCostFixture()
	bad := videoCatalogTestAccount(8, []string{"m"}, map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 15, "default_seconds": 5, "model_overrides": map[string]any{"private-upstream": map[string]any{"max_seconds": -1}}})
	good := videoCatalogTestAccount(8, []string{"m"}, map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 15, "default_seconds": 5})
	good.ID = 2
	for _, lanes := range [][]*Account{{&bad}, {&bad, &good}} {
		g := &Group{ID: 8, Platform: PlatformOpenAI, ModelPricing: []ChannelModelPricing{*card}}
		diag := &videoCatalogDiagnostics{lanes: lanes}
		rows := videoCatalogCombinationsWithDiag(8, "m", card, lanes, nil, func() float64 { return 1 }, nil, false, diag, nil)
		var selling []VideoCatalogModel
		if len(lanes) > 1 {
			require.NotEmpty(t, rows)
			selling = []VideoCatalogModel{{ID: "m"}}
		} else {
			require.Empty(t, rows)
		}
		require.NotContains(t, diag.models["m"].bases, 0)
		issues := videoCatalogIssues(g, g.ModelPricing, selling, diag)
		require.Len(t, issues, 1)
		require.Equal(t, "no_sellable", issues[0].Kind)
		require.NotEmpty(t, issues[0].Lines)
		require.Equal(t, bad.ID, issues[0].Lines[0].AccountID)
	}
	seg := videoCatalogSegment{row: row, bounds: videoRelaySecondsRange{min: 5, max: 15}}
	require.False(t, unmatchedVideoRule(*card, []videoCatalogSegment{seg}))
	card.VideoRules = append(card.VideoRules, videoCatalogTestRule("1080p", 5, 10, false, VideoRelayPricePerSecond, 2))
	require.True(t, unmatchedVideoRule(*card, []videoCatalogSegment{seg}))
	other := seg
	other.row.RequiredAspectRatios = []string{"16:9", "9:16"}
	require.Len(t, videoCatalogRows([]videoCatalogSegment{seg, other}), 2)
}

func TestVideoLastPriceRemovalAndDelistingDiffer(t *testing.T) {
	a := videoCatalogTestAccount(8, []string{"m"}, map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 15, "default_seconds": 5, "model_overrides": map[string]any{"private-upstream": map[string]any{"resolutions": []string{"720p"}}}})
	repo := &videoAdminCatalogRepo{group: Group{ID: 8, Platform: PlatformOpenAI, Status: StatusActive, SubscriptionType: "standard", AllowImageGeneration: true, RateMultiplier: 1}}
	gateway := &OpenAIGatewayService{cfg: &config.Config{}, accountRepo: &videoCatalogTestRepo{accounts: []Account{a}}}
	s := &ModelPlazaService{groupRepo: repo, videoGateway: gateway}
	read := func() []VideoCatalogIssue {
		result, err := s.AdminVideoCatalog(context.Background(), 8)
		require.NoError(t, err)
		require.True(t, result.Selected.MissingPriceChecked)
		return result.Selected.Issues
	}
	issues := read()
	require.Len(t, issues, 1)
	require.Equal(t, "missing_price", issues[0].Kind)
	repo.group.ModelAllowlist = GroupModelAllowlist{Enabled: true, Models: []string{"other"}}
	require.Empty(t, read())
	require.Zero(t, repo.calls)
}
