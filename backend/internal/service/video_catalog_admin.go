package service

import (
	"context"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/shopspring/decimal"
)

type VideoCatalogModelCost struct {
	Lines        []VideoCatalogLine       `json:"lines"`
	Combinations [][]VideoCatalogLineCost `json:"combinations"`
}
type VideoCatalogLine struct {
	ExpectedCostRevision    string                    `json:"expected_cost_revision,omitempty"`
	CostExplicit            bool                      `json:"cost_explicit,omitempty"`
	AccountID               int64                     `json:"account_id"`
	AccountName             string                    `json:"account_name"`
	BaseModel               string                    `json:"base_model"`
	CostRules               []VideoRelayPriceRule     `json:"cost_rules"`
	ReferenceUpstreamLimits *videoModelDurationLimits `json:"reference_upstream_limits"`
}
type VideoCatalogLineCost struct {
	AccountID              int64             `json:"account_id"`
	Cost                   *VideoCatalogCost `json:"cost"`
	MarginPercent          *float64          `json:"margin_percent"`
	ReferenceCostPerSecond *float64          `json:"reference_cost_per_second"`
	ReferenceMarginPercent *float64          `json:"reference_margin_percent"`
	CostReason             string            `json:"cost_reason,omitempty"`
}
type VideoCatalogCost struct {
	Unit string  `json:"unit"`
	Min  float64 `json:"min"`
	Max  float64 `json:"max"`
}
type VideoCatalogIssueLine struct {
	AccountID   int64  `json:"account_id"`
	AccountName string `json:"account_name"`
	BaseModel   string `json:"base_model"`
}
type VideoCatalogIssue struct {
	Kind           string                  `json:"kind"`
	Model          string                  `json:"model"`
	PriceCardIndex int                     `json:"price_card_index"`
	Restriction    string                  `json:"restriction,omitempty"`
	Lines          []VideoCatalogIssueLine `json:"lines"`
	Sources        []VideoSettingsSource   `json:"sources"`
}
type videoCatalogDiagnostics struct {
	statsMatches     map[string]VideoStatsMatch
	beforePause      map[string][]VideoModelCombination
	allowed          map[string]bool
	checkMissingOnly bool
	lanes            []*Account
	lookup           *channelLookup
	models           map[string]videoCatalogModelDiag
}
type videoCatalogModelDiag struct {
	invalid  bool
	routes   map[int]string
	blocked  int
	passed   int
	segments []videoCatalogSegment
	bases    map[int]string
}

func videoCatalogIssues(g *Group, cards []ChannelModelPricing, models []VideoCatalogModel, diag *videoCatalogDiagnostics) []VideoCatalogIssue {
	out := []VideoCatalogIssue{}
	selling := map[string]bool{}
	for _, m := range models {
		selling[m.ID] = true
	}
	for j, card := range cards {
		for _, id := range card.Models {
			m := strings.TrimSpace(id)
			if g.VideoPaused(m) || (diag.allowed != nil && !diag.allowed[m]) || strings.Contains(m, "*") {
				continue
			}
			issue := VideoCatalogIssue{Model: m, PriceCardIndex: j, Lines: []VideoCatalogIssueLine{}, Sources: []VideoSettingsSource{}}
			active := -1
			matched := matchGroupModelPricingForRelay(g, m, true)
			for k := range cards {
				if matched != nil && reflect.DeepEqual(*matched, cards[k].Clone()) {
					active = k
					break
				}
			}
			md := diag.models[m]
			switch {
			case active != j:
				issue.Kind = "shadowed"
			case selling[m] || len(diag.beforePause[m]) > 0:
				segments := md.segments
				if len(card.Models) > 1 && unmatchedVideoRule(card, segments) {
					segments = slices.Clone(segments)
					for _, other := range card.Models {
						other = strings.TrimSpace(other)
						if other == m || !selling[other] && len(diag.beforePause[other]) == 0 {
							continue
						}
						match := matchGroupModelPricingForRelay(g, other, true)
						if match != nil && reflect.DeepEqual(*match, card.Clone()) {
							segments = append(segments, diag.models[other].segments...)
						}
					}
				}
				if !md.invalid && !unmatchedVideoRule(card, segments) {
					continue
				}
				issue.Kind = "no_sellable"
				issue.Restriction = "partial"
			case !g.ModelAllowlist.Allows(m):
				issue.Kind = "restricted"
				issue.Restriction = "allowlist"
			case md.invalid && md.passed == 0 && md.blocked == 0:
				issue.Kind = "no_sellable"
			case len(md.routes) == 0:
				issue.Kind = "no_route"
			case md.passed == 0 && md.blocked > 0:
				issue.Kind = "restricted"
				issue.Restriction = "channel"
			default:
				issue.Kind = "no_sellable"
			}
			if issue.Kind != "no_route" && issue.Kind != "shadowed" {
				for _, index := range slices.Sorted(maps.Keys(md.routes)) {
					a := diag.lanes[index]
					issue.Lines = append(issue.Lines, VideoCatalogIssueLine{a.ID, a.Name, md.routes[index]})
				}
			}
			out = append(out, issue)
		}
	}
	missing := map[string][]VideoCatalogIssueLine{}
	for _, a := range diag.lanes {
		mapping := a.GetModelMapping()
		raw, _ := videoRelayObject(a.Credentials[OpenAIVideoRelayCredentialsKey])
		overrides, _ := videoRelayObject(raw["model_overrides"])
		candidates := slices.Sorted(maps.Keys(mapping))
		if len(mapping) == 0 {
			candidates = slices.Sorted(maps.Keys(overrides))
		}
		for _, name := range candidates {
			if len(mapping) == 0 && !videoCatalogOverrideHasSpec(overrides, name) {
				continue
			}
			k := strings.TrimSpace(name)
			if g.VideoPaused(k) || (diag.allowed != nil && !diag.allowed[k]) || k == "" || strings.Contains(k, "*") || utf8.RuneCountInString(k) > 100 || !g.ModelAllowlist.Allows(k) {
				continue
			}
			if diag.lookup != nil && resolveMapping(diag.lookup, g.ID, k).MappedModel != k {
				continue
			}
			if !supportsOpenAIRequestModel(a, k, false) {
				continue
			}
			base := strings.TrimSpace(a.GetMappedModel(k))
			if !videoCatalogExplicitSpec(raw, overrides, base) || matchGroupModelPricingForRelay(g, k, true) != nil {
				continue
			}
			missing[k] = append(missing[k], VideoCatalogIssueLine{a.ID, a.Name, base})
		}
	}
	for _, m := range slices.Sorted(maps.Keys(missing)) {
		out = append(out, VideoCatalogIssue{Kind: "missing_price", Model: m, PriceCardIndex: -1, Lines: missing[m], Sources: []VideoSettingsSource{}})
	}
	order := map[string]int{"no_route": 0, "missing_price": 1, "no_sellable": 2, "restricted": 3, "shadowed": 4}
	slices.SortStableFunc(out, func(a, b VideoCatalogIssue) int {
		if order[a.Kind] != order[b.Kind] {
			return order[a.Kind] - order[b.Kind]
		}
		return strings.Compare(a.Model, b.Model)
	})
	return out
}
func videoCatalogOverrideHasSpec(overrides map[string]any, base string) bool {
	if row, ok := videoRelayObject(overrides[base]); ok {
		for _, key := range videoRelayLocalSpecKeys {
			if _, exists := row[key]; exists {
				return true
			}
		}
		if _, exists := row["reference_upstream_limits"]; exists {
			return true
		}
	}
	return false
}
func videoCatalogExplicitSpec(raw, overrides map[string]any, base string) bool {
	if videoCatalogOverrideHasSpec(overrides, base) {
		return true
	}
	hasBase := func(row map[string]any) bool {
		values, _ := videoRelayObject(row["models_by_seconds"])
		// In-memory fixtures may retain the typed map before JSON encoding.
		if typed, ok := row["models_by_seconds"].(map[string]string); ok {
			for _, v := range typed {
				if v == base {
					return true
				}
			}
		}
		for _, v := range values {
			if v == base {
				return true
			}
		}
		return false
	}
	if hasBase(raw) {
		return true
	}
	for _, v := range overrides {
		if row, ok := videoRelayObject(v); ok && hasBase(row) {
			return true
		}
	}
	return false
}

type videoCatalogCostInputs struct {
	groups   []VideoRelayQuoteGroup
	accounts []VideoRelayQuoteAccount
}

func (s *ModelPlazaService) videoCatalogAdminCosts(ctx context.Context, g *Group, selected *AdminVideoCatalogGroup, diag *videoCatalogDiagnostics, preloaded ...*videoCatalogCostInputs) {
	if len(selected.Models) == 0 {
		return
	}
	ids := map[int64]bool{}
	for _, m := range selected.Models {
		for index := range diag.models[m.ID].bases {
			ids[diag.lanes[index].ID] = true
		}
	}
	var groups []VideoRelayQuoteGroup
	var accounts []VideoRelayQuoteAccount
	repo, ok := s.groupRepo.(VideoRelayComparisonRepository)
	if len(preloaded) > 0 && preloaded[0] != nil {
		groups, accounts = preloaded[0].groups, preloaded[0].accounts
	} else if !ok {
		selected.CostUnavailable = true
	} else {
		var err error
		groups, accounts, err = repo.LoadVideoRelayComparison(ctx, nil, slices.Sorted(maps.Keys(ids)))
		selected.CostUnavailable = err != nil
	}
	var channelMapping map[string]string
	foundGroup := false
	for _, q := range groups {
		if q.ID == g.ID {
			foundGroup = true
			if q.Channel != nil {
				channelMapping = q.Channel.Mapping[PlatformOpenAI]
			}
			break
		}
	}
	rate := g.RateMultiplier
	if g.VideoRateIndependent {
		rate = g.VideoRateMultiplier
	}
	if !foundGroup || !videoRelayFiniteNonnegative(rate) {
		selected.CostUnavailable = true
	}
	multiplier := decimal.Zero
	if !selected.CostUnavailable {
		multiplier = decimal.NewFromFloat(rate).Round(4)
	}
	full := map[int64]*Account{}
	for _, a := range accounts {
		full[a.ID] = a.account()
	}
	for _, m := range selected.Models {
		md := diag.models[m.ID]
		projection := VideoCatalogModelCost{Lines: []VideoCatalogLine{}, Combinations: make([][]VideoCatalogLineCost, len(m.Video.Combinations))}
		rules := map[int][]VideoRelayPriceRule{}
		invalid := map[int]bool{}
		for _, index := range slices.Sorted(maps.Keys(md.bases)) {
			a := diag.lanes[index]
			base := md.bases[index]
			line := VideoCatalogLine{AccountID: a.ID, AccountName: a.Name, BaseModel: base, ReferenceUpstreamLimits: videoCatalogUpstreamLimits(effectiveVideoRelayUpstreamLimits(a, base))}
			if !selected.CostUnavailable {
				if account := full[a.ID]; account != nil {
					cost, err := account.videoRelayCostRules(base)
					if err != nil {
						invalid[index] = true
					} else {
						line.CostRules = append([]VideoRelayPriceRule{}, cost...)
						p := adminaccess.RestrictedFromContext(ctx)
						if (p == nil || p.Policy.HasVideoFull() || p.Policy.HasGroupFull(g.ID) && p.Policy.MayChangeAllGroups(account.GroupIDs)) && slices.Contains(account.GroupIDs, g.ID) && videoRelayEqualBindings(a.GroupIDs, account.GroupIDs) {
							line.ExpectedCostRevision, line.CostExplicit = videoCostRevision(account, base)
						}
						rules[index] = cost
					}
				} else {
					invalid[index] = true
				}
			}
			projection.Lines = append(projection.Lines, line)
		}
		card := matchGroupModelPricingForRelay(g, m.ID, true)
		for i, row := range m.Video.Combinations {
			projection.Combinations[i] = []VideoCatalogLineCost{}
			for _, index := range slices.Sorted(maps.Keys(md.bases)) {
				points := videoCatalogCostCheckpoints(row, index, md.segments, rules[index])
				if len(points) == 0 {
					continue
				}
				item := VideoCatalogLineCost{AccountID: diag.lanes[index].ID}
				if !selected.CostUnavailable {
					reason := ""
					if videoRelayAmbiguousChannelMapping(channelMapping, m.ID) {
						reason = "ambiguous"
					} else if invalid[index] {
						reason = "invalid"
					}
					item = videoCatalogLineCost(item.AccountID, row, card, rules[index], points, multiplier, reason)
				}
				projection.Combinations[i] = append(projection.Combinations[i], item)
			}
		}
		selected.ModelCosts[m.ID] = projection
	}
}

// Check only the durations this account actually serves, including every cost
// boundary in the intersection. Never enumerate a potentially large range.
func videoCatalogCostCheckpoints(row VideoModelCombination, index int, segments []videoCatalogSegment, rules []VideoRelayPriceRule) []int {
	points := map[int]bool{}
	for _, seg := range segments {
		if seg.account != index || seg.row.Resolution != row.Resolution || (seg.row.References.MinVideos > 0) != (row.References.MinVideos > 0) {
			continue
		}
		if len(row.Seconds.Values) > 0 {
			for _, sec := range row.Seconds.Values {
				if sec >= seg.bounds.min && sec <= seg.bounds.max {
					points[sec] = true
				}
			}
			continue
		}
		lo, hi := max(row.Seconds.Min, seg.bounds.min), min(row.Seconds.Max, seg.bounds.max)
		if lo > hi {
			continue
		}
		points[lo], points[hi] = true, true
		for _, r := range rules {
			for _, sec := range []int{r.MinSeconds, r.MaxSeconds, r.MinSeconds - 1, r.MaxSeconds + 1} {
				if sec >= lo && sec <= hi {
					points[sec] = true
				}
			}
		}
	}
	return slices.Sorted(maps.Keys(points))
}
func videoCatalogMargin(s, c decimal.Decimal) *float64 {
	q, r := s.Sub(c).Mul(decimal.NewFromInt(10000)).QuoRem(c, 0)
	if r.IsNegative() {
		q = q.Sub(decimal.NewFromInt(1))
	}
	v, _ := q.Div(decimal.NewFromInt(100)).Float64()
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}
func videoCatalogLineCost(id int64, row VideoModelCombination, card *ChannelModelPricing, rules []VideoRelayPriceRule, points []int, multiplier decimal.Decimal, reason string) VideoCatalogLineCost {
	out := VideoCatalogLineCost{AccountID: id}
	fail := func(reason string) VideoCatalogLineCost {
		return VideoCatalogLineCost{AccountID: id, CostReason: reason}
	}
	if reason != "" {
		return fail(reason)
	}
	if len(rules) == 0 {
		return fail("missing")
	}
	for _, sec := range points {
		cost := MatchVideoRelayPriceRule(rules, row.Resolution, sec, row.References.MinVideos > 0)
		if cost == nil {
			return fail("uncovered")
		}
		if cost.Price == nil {
			return fail("missing")
		}
		if !videoRelayFiniteNonnegative(*cost.Price) {
			return fail("invalid")
		}
		sale := videoRelaySellingRule(card, row.Resolution, sec, row.References.MinVideos > 0)
		if sale == nil {
			return fail("uncovered")
		}
		if sale.ReferenceBillingMode != "" || cost.ReferenceBillingMode != "" {
			if sale.ReferenceBillingMode != VideoRelayReferenceSecondsMode || cost.ReferenceBillingMode != VideoRelayReferenceSecondsMode {
				return fail("uncovered")
			}
			if cost.ReferencePrice == nil {
				return fail("missing")
			}
			if cost.validateReferencePricing(true) != nil || *cost.ReferencePrice <= 0 {
				return fail("invalid")
			}
		}
		c := relayRuleDecimalAmount(cost, sec)
		selling := relayRuleDecimalAmount(sale, sec).Mul(multiplier)
		if !c.IsZero() {
			p := videoCatalogMargin(selling, c)
			if p == nil {
				return fail("invalid")
			}
			if out.MarginPercent == nil || *p < *out.MarginPercent {
				out.MarginPercent = p
			}
		}
		unit := "per_item"
		if cost.Unit == VideoRelayPricePerSecond {
			unit = "per_output_second"
		}
		if out.Cost == nil {
			out.Cost = &VideoCatalogCost{Unit: unit, Min: *cost.Price, Max: *cost.Price}
		} else {
			if out.Cost.Unit != unit {
				out.Cost.Unit = "mixed"
			}
			out.Cost.Min = min(out.Cost.Min, *cost.Price)
			out.Cost.Max = max(out.Cost.Max, *cost.Price)
		}
		if row.Price.ReferenceBillingMode == VideoRelayReferenceSecondsMode {
			rc := decimal.NewFromFloat(*cost.ReferencePrice)
			rp := decimal.NewFromFloat(*sale.ReferencePrice).Mul(multiplier)
			p := videoCatalogMargin(rp, rc)
			if p == nil {
				return fail("invalid")
			}
			if out.ReferenceMarginPercent == nil || *p < *out.ReferenceMarginPercent {
				out.ReferenceMarginPercent = p
			}
			if out.ReferenceCostPerSecond == nil || *cost.ReferencePrice > *out.ReferenceCostPerSecond {
				v := *cost.ReferencePrice
				out.ReferenceCostPerSecond = &v
			}
		}
	}
	return out
}

func unmatchedVideoRule(card ChannelModelPricing, segments []videoCatalogSegment) bool {
	if len(segments) == 0 {
		return false
	}
	for _, r := range card.VideoRules {
		matched := false
		for _, seg := range segments {
			if (r.Resolution == "" || r.Resolution == seg.row.Resolution) && r.HasReferenceVideo == (seg.row.References.MinVideos > 0) && r.MinSeconds <= seg.bounds.max && (r.MaxSeconds == 0 || r.MaxSeconds >= seg.bounds.min) {
				matched = true
				break
			}
		}
		if !matched {
			return true
		}
	}
	return false
}
