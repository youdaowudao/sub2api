package service

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/shopspring/decimal"
)

// VideoRelayQuoteChannel is the narrow channel projection needed to reproduce
// relay mapping and admission. It contains no provider addresses or secrets.
type VideoRelayQuoteChannel struct {
	ID                 int64                        `json:"id"`
	Mapping            map[string]map[string]string `json:"mapping"`
	BillingModelSource string                       `json:"billing_model_source"`
	RestrictModels     bool                         `json:"restrict_models"`
	Pricing            []ChannelModelPricing        `json:"pricing"`
}

type VideoRelayQuoteGroup struct {
	ID                   int64                   `json:"id"`
	Name                 string                  `json:"name"`
	Platform             string                  `json:"platform"`
	RateMultiplier       float64                 `json:"rate_multiplier"`
	VideoRateIndependent bool                    `json:"video_rate_independent"`
	VideoRateMultiplier  float64                 `json:"video_rate_multiplier"`
	ModelPricing         []ChannelModelPricing   `json:"model_pricing"`
	Channel              *VideoRelayQuoteChannel `json:"channel"`
}

type VideoRelayQuoteAccount struct {
	ID                 int64                         `json:"id"`
	Name               string                        `json:"name"`
	Platform           string                        `json:"platform"`
	Type               string                        `json:"type"`
	Credentials        map[string]any                `json:"credentials"`
	Extra              map[string]any                `json:"extra"`
	GroupIDs           []int64                       `json:"group_ids"`
	evidence           *videoRelayEvidenceProjection // in-memory only; never serialize proof/hash
	evidenceComparable bool                          // only a previously loaded complete account
}

type VideoRelayPriceWarning struct {
	AccountID         int64            `json:"account_id,omitempty"`
	AccountName       string           `json:"account_name,omitempty"`
	GroupID           int64            `json:"group_id,omitempty"`
	GroupName         string           `json:"group_name,omitempty"`
	Model             string           `json:"model,omitempty"`
	Resolution        string           `json:"resolution,omitempty"`
	HasReferenceVideo *bool            `json:"has_reference_video,omitempty"`
	MinSeconds        int              `json:"min_seconds,omitempty"`
	MaxSeconds        int              `json:"max_seconds,omitempty"`
	SellingUnit       string           `json:"selling_unit,omitempty"`
	CostUnit          string           `json:"cost_unit,omitempty"`
	Component         string           `json:"component,omitempty"`
	SellingAmount     *float64         `json:"selling_amount,omitempty"`
	CostAmount        *float64         `json:"cost_amount,omitempty"`
	Reason            string           `json:"reason"`
	Count             int64            `json:"count,omitempty"`
	MissingReasons    map[string]int64 `json:"missing_reasons,omitempty"`
}

func VideoRelayQuoteFromGroup(group *Group, channel *VideoRelayQuoteChannel) VideoRelayQuoteGroup {
	return VideoRelayQuoteGroup{ID: group.ID, Name: group.Name, Platform: group.Platform, RateMultiplier: group.RateMultiplier,
		VideoRateIndependent: group.VideoRateIndependent, VideoRateMultiplier: group.VideoRateMultiplier, ModelPricing: group.ModelPricing, Channel: channel}
}

var videoRelayAdmissionExtraKeys = []string{"openai_passthrough", "openai_oauth_passthrough", "openai_passthrough_model_filter"}

// Explicit changes to these existing switches affect the model set used in
// video price comparison, even without changing a credential or binding.
func VideoRelayAdmissionExtraProvided(extra map[string]any) bool {
	for _, key := range videoRelayAdmissionExtraKeys {
		if _, provided := extra[key]; provided {
			return true
		}
	}
	return false
}

func VideoRelayQuoteFromAccount(account *Account) VideoRelayQuoteAccount {
	return videoRelayQuoteFromAccount(account, true)
}

func videoRelayQuoteFromAccount(account *Account, evidenceComparable bool) VideoRelayQuoteAccount {
	credentials := make(map[string]any)
	for _, key := range []string{"openai_videos", "openai_capabilities", "model_mapping"} {
		if value, exists := account.Credentials[key]; exists {
			credentials[key] = value
		}
	}
	if strings.TrimSpace(account.GetCredential("base_url")) != "" {
		credentials["base_url"] = "configured"
	}
	// Preserve the original model-admission flags, but never keep arbitrary extra.
	extra := make(map[string]any)
	for _, key := range videoRelayAdmissionExtraKeys {
		if value, exists := account.Extra[key]; exists {
			extra[key] = value
		}
	}
	var evidence *videoRelayEvidenceProjection
	if evidenceComparable {
		// Compute only from the complete, current server-issued proof.
		// Never accept a scheduler projection or SQL presence bit as proof here.
		if p, ok := VideoRelayEvidenceProjection(account).(videoRelayEvidenceProjection); ok {
			evidence = &p
		}
	}
	return VideoRelayQuoteAccount{evidence: evidence, evidenceComparable: evidenceComparable, ID: account.ID, Name: account.Name, Platform: account.Platform, Type: account.Type,
		Credentials: credentials, Extra: extra, GroupIDs: append([]int64(nil), account.GroupIDs...)}
}

func (group VideoRelayQuoteGroup) group() *Group {
	return &Group{ID: group.ID, Name: group.Name, Platform: group.Platform, RateMultiplier: group.RateMultiplier,
		VideoRateIndependent: group.VideoRateIndependent, VideoRateMultiplier: group.VideoRateMultiplier, ModelPricing: group.ModelPricing}
}
func (group VideoRelayQuoteGroup) lookup() *channelLookup {
	if group.Channel == nil {
		return nil
	}
	ch := Channel{ID: group.Channel.ID, Status: StatusActive, GroupIDs: []int64{group.ID}, ModelMapping: group.Channel.Mapping,
		BillingModelSource: group.Channel.BillingModelSource, RestrictModels: group.Channel.RestrictModels, ModelPricing: group.Channel.Pricing}
	cache := populateChannelCache([]Channel{ch}, map[int64]string{group.ID: PlatformOpenAI})
	return &channelLookup{cache: cache, channel: cache.channelByGroupID[group.ID], platform: PlatformOpenAI}
}
func (account VideoRelayQuoteAccount) account() *Account {
	return &Account{ID: account.ID, Name: account.Name, Platform: account.Platform, Type: account.Type, GroupIDs: account.GroupIDs, Credentials: account.Credentials, Extra: account.Extra}
}

type videoRelaySecondsRange struct{ min, max int }

// videoRelaySegments divides only at changes in applicable rules or model
// names; even an INT32_MAX range is not enumerated.
func videoRelaySegments(settings OpenAIVideoRelaySettings, selling, costs []VideoRelayPriceRule) []videoRelaySecondsRange {
	if len(settings.AllowedSeconds) > 0 {
		out := make([]videoRelaySecondsRange, 0, len(settings.AllowedSeconds))
		for _, sec := range settings.AllowedSeconds {
			out = append(out, videoRelaySecondsRange{sec, sec})
		}
		return out
	}
	points := []int{settings.MinSeconds, settings.MaxSeconds + 1}
	add := func(value int) {
		if value > settings.MinSeconds && value <= settings.MaxSeconds {
			points = append(points, value)
		}
	}
	for _, rules := range [][]VideoRelayPriceRule{selling, costs} {
		for _, r := range rules {
			add(r.MinSeconds)
			add(r.MaxSeconds + 1)
		}
	}
	for sec := range settings.ModelsBySeconds {
		if v, err := strconv.Atoi(sec); err == nil {
			add(v)
			add(v + 1)
		}
	}
	slices.Sort(points)
	points = slices.Compact(points)
	out := make([]videoRelaySecondsRange, 0, len(points)-1)
	for i := 0; i+1 < len(points); i++ {
		out = append(out, videoRelaySecondsRange{points[i], points[i+1] - 1})
	}
	return out
}

func videoRelaySegmentsForReference(settings OpenAIVideoRelaySettings, selling, costs []VideoRelayPriceRule, withVideo bool) []videoRelaySecondsRange {
	filter := func(rules []VideoRelayPriceRule) []VideoRelayPriceRule {
		var result []VideoRelayPriceRule
		for _, r := range rules {
			if r.HasReferenceVideo == withVideo {
				result = append(result, r)
			}
		}
		return result
	}
	return videoRelaySegments(settings, filter(selling), filter(costs))
}

func videoRelaySellingRule(card *ChannelModelPricing, resolution string, sec int, withVideo bool) *VideoRelayPriceRule {
	if card == nil || card.BillingMode != BillingModeVideo {
		return nil
	}
	if card.VideoRules != nil {
		rule := MatchVideoRelayPriceRule(card.VideoRules, resolution, sec, withVideo)
		if rule == nil || rule.Price == nil || !videoRelayFiniteNonnegative(*rule.Price) || *rule.Price <= 0 {
			return nil
		}
		return rule
	}
	if withVideo {
		return nil
	} // no legacy unconditional fallback for reference videos
	resolver := &ModelPricingResolver{}
	resolved := resolver.resolveConfiguredPricing(card, "", PricingSourceGroup)
	unit := videoRelayLegacyUnitPrice(resolved, resolution)
	if unit <= 0 || !videoRelayFiniteNonnegative(unit) {
		return nil
	}
	return &VideoRelayPriceRule{Resolution: resolution, MinSeconds: 1, MaxSeconds: 2147483647, Unit: VideoRelayPricePerSecond, Price: &unit}
}
func videoRelayLegacyUnitPrice(resolved *ResolvedPricing, resolution string) float64 {
	if resolved == nil {
		return 0
	}
	resolver := &ModelPricingResolver{}
	unit := resolver.GetRequestTierPrice(resolved, resolution)
	if unit == 0 {
		unit = resolver.GetRequestTierPriceByContext(resolved, 0)
	}
	if unit == 0 {
		unit = resolved.DefaultPerRequestPrice
	}
	return unit
}
func videoRelayPermitted(lookup *channelLookup, groupID int64, requested, mapped, base, final string) bool {
	if lookup == nil {
		return true
	}
	billing := billingModelForRestriction(lookup.channel.BillingModelSource, requested, mapped)
	if billing != "" && checkRestricted(lookup, groupID, billing) {
		return false
	}
	return lookup.channel.BillingModelSource != BillingModelSourceUpstream ||
		(!checkRestricted(lookup, groupID, base) && (final == base || !checkRestricted(lookup, groupID, final)))
}
func (a *Account) videoRelayCostRules(base string) ([]VideoRelayPriceRule, error) {
	raw, ok := videoRelayObject(a.Credentials[OpenAIVideoRelayCredentialsKey])
	if !ok {
		return nil, fmt.Errorf("invalid video settings")
	}
	override, ok := videoRelayOverride(raw, base)
	if !ok {
		return nil, fmt.Errorf("invalid video model override")
	}
	value, present := override["cost_rules"]
	if !present {
		value = raw["cost_rules"]
	}
	return decodeVideoRelayCostRules(value)
}
func relayRuleDecimalAmount(rule *VideoRelayPriceRule, sec int) decimal.Decimal {
	amount := decimal.NewFromFloat(*rule.Price)
	if rule.Unit == VideoRelayPricePerSecond {
		amount = amount.Mul(decimal.NewFromInt(int64(sec)))
	}
	return amount
}
func videoRelayLowPriceRange(selling, cost *VideoRelayPriceRule, multiplier decimal.Decimal, segment videoRelaySecondsRange, threshold decimal.Decimal) (videoRelaySecondsRange, bool) {
	low := func(s int) bool {
		return relayRuleDecimalAmount(selling, s).Mul(multiplier).LessThan(relayRuleDecimalAmount(cost, s).Mul(threshold))
	}
	first, last := low(segment.min), low(segment.max)
	if first == last {
		return segment, first
	}
	lo, hi := segment.min, segment.max
	for lo < hi {
		mid := lo + (hi-lo)/2
		if low(mid) == first {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if first {
		return videoRelaySecondsRange{segment.min, lo - 1}, true
	}
	return videoRelaySecondsRange{lo, segment.max}, true
}

// A bounded request-level collector retains low-price details first. Total
// counts merged warnings, including any detail excluded by the response cap.
// Missing segments and reasons are counted within their per-model aggregate.
const videoRelayWarningLimit = 200

type VideoRelayWarningSummary struct {
	Warnings  []VideoRelayPriceWarning
	Total     int64
	Truncated bool
}
type videoRelayWarningCollector struct {
	low, other []VideoRelayPriceWarning
	total      int64
	truncated  bool
}

func (c *videoRelayWarningCollector) add(w VideoRelayPriceWarning) {
	if w.Count == 0 {
		w.Count = 1
	}
	c.total++
	if w.Reason == "below_threshold" {
		if len(c.low) == videoRelayWarningLimit {
			c.truncated = true
			return
		}
		if len(c.low)+len(c.other) == videoRelayWarningLimit {
			c.other = c.other[:len(c.other)-1]
			c.truncated = true
		}
		c.low = append(c.low, w)
	} else {
		if len(c.low)+len(c.other) == videoRelayWarningLimit {
			c.truncated = true
			return
		}
		c.other = append(c.other, w)
	}
}
func (c *videoRelayWarningCollector) summary() VideoRelayWarningSummary {
	return VideoRelayWarningSummary{Warnings: append(c.low, c.other...), Total: c.total, Truncated: c.truncated}
}

// CompareVideoRelayPrices is the single-pair comparison. A saving request
// streams all pairs through the same collector instead of accumulating them.
func CompareVideoRelayPrices(a VideoRelayQuoteAccount, group VideoRelayQuoteGroup) []VideoRelayPriceWarning {
	var c videoRelayWarningCollector
	compareVideoRelayPrices(a, group, c.add, func() decimal.Decimal { return decimal.NewFromFloat(1.5) })
	return c.summary().Warnings
}

// Channel wildcards use first match in a map-built cache. Overlapping
// entries with different destinations cannot prove a stable base model; an
// exact channel mapping still takes precedence over all wildcard matches.
func videoRelayAmbiguousChannelMapping(mapping map[string]string, requested string) bool {
	key := strings.ToLower(requested)
	var exact, wildcard string
	var seenExact, seenWildcard, ambiguousExact, ambiguousWildcard bool
	for name, target := range mapping {
		name = strings.ToLower(name)
		switch {
		case name == key:
			ambiguousExact = ambiguousExact || seenExact && exact != target
			exact, seenExact = target, true
		case strings.HasSuffix(name, "*") && strings.HasPrefix(key, strings.TrimSuffix(name, "*")):
			ambiguousWildcard = ambiguousWildcard || seenWildcard && wildcard != target
			wildcard, seenWildcard = target, true
		}
	}
	if seenExact {
		return ambiguousExact
	}
	return ambiguousWildcard
}

// Choose a representative outside exact exceptions and narrower prefix
// regions. Those regions get their own candidate (or an uncertainty warning)
// instead of silently attributing their prices to the broader pattern.
func videoRelayComparisonProbe(pattern string, exactKeys map[string]bool, prefixes []string) (string, bool) {
	prefix := strings.TrimSuffix(pattern, "*")
	keyPrefix := normalizeChannelPricingModelName(prefix)
	for _, suffix := range "abcdefghijklmnopqrstuvwxyz0123456789-_." {
		probe := prefix + string(suffix) + "video-relay-price-check"
		normalized := normalizeChannelPricingModelName(probe)
		if exactKeys[normalized] {
			continue
		}
		covered := false
		for _, otherPrefix := range prefixes {
			if len(otherPrefix) > len(keyPrefix) && strings.HasPrefix(normalized, otherPrefix) {
				covered = true
				break
			}
		}
		if !covered {
			return probe, true
		}
	}
	return "", false
}

func compareVideoRelayPrices(a VideoRelayQuoteAccount, quote VideoRelayQuoteGroup, emit func(VideoRelayPriceWarning), threshold func() decimal.Decimal) {
	account := a.account()
	group := quote.group()
	if !HasVideoRelayGroupPrice(group.Platform, group.ModelPricing) || !account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityVideos) {
		return
	}
	t := threshold()
	baseWarning := VideoRelayPriceWarning{AccountID: a.ID, AccountName: a.Name, GroupID: group.ID, GroupName: group.Name}
	lookup := quote.lookup()
	models := make(map[string]string)
	patterns := make(map[string]bool)
	exactKeys := make(map[string]bool)
	var videoPrefixes []string
	add := func(name string) {
		if strings.HasSuffix(name, "*") {
			patterns[name] = true
		} else if name != "" {
			models[name] = name
			exactKeys[normalizeChannelPricingModelName(name)] = true
		}
	}
	for _, card := range group.ModelPricing {
		for _, name := range card.Models {
			// Non-video rules can shadow a video wildcard. Include their
			// boundaries but never compare their prices as video.
			if strings.HasSuffix(strings.TrimSpace(name), "*") {
				pattern := normalizeChannelPricingModelName(name)
				add(pattern)
				if card.BillingMode == BillingModeVideo {
					videoPrefixes = append(videoPrefixes, strings.TrimSuffix(pattern, "*"))
				}
			} else if card.BillingMode == BillingModeVideo {
				add(name)
			} else {
				exactKeys[normalizeChannelPricingModelName(name)] = true
			}
		}
	}
	for name := range account.GetModelMapping() {
		add(name)
	}
	if quote.Channel != nil {
		for name := range quote.Channel.Mapping[PlatformOpenAI] {
			add(name)
		}
		if quote.Channel.RestrictModels {
			for _, card := range quote.Channel.Pricing {
				if card.Platform == PlatformOpenAI {
					for _, name := range card.Models {
						add(name)
					}
				}
			}
		}
	}
	if raw, ok := videoRelayObject(account.Credentials[OpenAIVideoRelayCredentialsKey]); ok {
		if rows, ok := videoRelayObject(raw["model_overrides"]); ok {
			for name := range rows {
				add(name)
			}
		}
	}
	var channelMapping map[string]string
	if quote.Channel != nil {
		channelMapping = quote.Channel.Mapping[PlatformOpenAI]
	}
	// Check only regions whose representative actually matches a video card.
	// A fixed mapped target is needed to compare its saved specifications;
	// dynamic targets and ambiguous channel mappings are not missing prices.
	prefixes := make([]string, 0, len(patterns))
	for pattern := range patterns {
		prefixes = append(prefixes, normalizeChannelPricingModelName(strings.TrimSuffix(pattern, "*")))
	}
	for _, pattern := range slices.Sorted(maps.Keys(patterns)) {
		prefix := normalizeChannelPricingModelName(strings.TrimSuffix(pattern, "*"))
		if !slices.ContainsFunc(videoPrefixes, func(other string) bool {
			return strings.HasPrefix(prefix, other) || strings.HasPrefix(other, prefix)
		}) {
			continue
		}
		probe, ok := videoRelayComparisonProbe(pattern, exactKeys, prefixes)
		if !ok {
			// The bounded probe could not isolate a region. Report uncertainty
			// only when a video wildcard could intersect this pattern.
			w := baseWarning
			w.Model, w.Reason = pattern, "unknown_pattern"
			emit(w)
			continue
		}
		card := matchGroupModelPricingForRelay(group, probe, true)
		if card == nil || card.BillingMode != BillingModeVideo {
			continue
		}
		if videoRelayAmbiguousChannelMapping(channelMapping, probe) {
			w := baseWarning
			w.Model, w.Reason = pattern, "unknown_pattern"
			emit(w)
			continue
		}
		mapped := probe
		if lookup != nil {
			mapped = resolveMapping(lookup, group.ID, probe).MappedModel
		}
		if !account.IsModelSupported(mapped) {
			// All explicitly supported exceptions are checked separately.
			continue
		}
		actual := account.GetMappedModel(mapped)
		if actual != probe || mapped != probe {
			models[probe] = pattern
			exactKeys[normalizeChannelPricingModelName(probe)] = true
			continue
		}
		// A dynamic base may use any explicit per-model settings; do not
		// invent a missing-cost or missing-price conclusion for this range.
		w := baseWarning
		w.Model, w.Reason = pattern, "unknown_pattern"
		emit(w)
	}
	rate := group.RateMultiplier
	if group.VideoRateIndependent {
		rate = group.VideoRateMultiplier
	}
	if !videoRelayFiniteNonnegative(rate) {
		w := baseWarning
		w.Reason = "comparison_unavailable"
		emit(w)
		return
	}
	multiplier := decimal.NewFromFloat(rate).Round(4)
	for _, requested := range slices.Sorted(maps.Keys(models)) {
		card := matchGroupModelPricingForRelay(group, requested, true)
		if card == nil || card.BillingMode != BillingModeVideo {
			continue
		}
		w := baseWarning
		w.Model = models[requested]
		if videoRelayAmbiguousChannelMapping(channelMapping, requested) {
			w.Reason = "unknown_pattern"
			emit(w)
			continue
		}
		mapped := requested
		if lookup != nil {
			mapped = resolveMapping(lookup, group.ID, requested).MappedModel
		}
		if !account.IsModelSupported(mapped) {
			continue
		}
		base := strings.TrimSpace(account.GetMappedModel(mapped))
		if base == "" {
			continue
		}
		sellingRules := card.VideoRules
		settings, valid := account.VideoRelaySettingsForModel(base)
		if !valid {
			w.Reason = "invalid_specs"
			emit(w)
			continue
		}
		costs, err := account.videoRelayCostRules(base)
		if err != nil {
			costs = nil
		}

		// Parse the account's verified projection at most once, and only
		// if this card actually has dynamic prices.
		var evidenceProjection *videoRelayEvidenceProjection
		if slices.ContainsFunc(sellingRules, func(r VideoRelayPriceRule) bool { return r.ReferenceBillingMode != "" }) {
			evidenceProjection = a.evidence
		}
		// Aggregate each real material-price condition separately. Do not
		// report a missing or below-cost bucket for a combination that the
		// model cannot accept. Bound response details with the existing collector.
		for _, withVideo := range []bool{false, true} {
			w.HasReferenceVideo = &withVideo
			missing := map[string]int64{}
			var missingSegments int64
			segments := videoRelaySegmentsForReference(settings, sellingRules, costs, withVideo)
			for _, resolution := range settings.Resolutions {
				if !videoRelayReferenceConditionPossible(settings, resolution, withVideo) {
					continue
				}
				for _, segment := range segments {
					final := VideoRelayModelForSeconds(base, settings.ModelsBySeconds, segment.min)
					if !videoRelayPermitted(lookup, group.ID, requested, mapped, base, final) {
						missing["restricted"]++
						missingSegments++
						continue
					}
					selling := videoRelaySellingRule(card, resolution, segment.min, withVideo)
					cost := MatchVideoRelayPriceRule(costs, resolution, segment.min, withVideo)
					if cost != nil && (cost.Price == nil || !videoRelayFiniteNonnegative(*cost.Price)) {
						cost = nil
					}
					if selling == nil {
						missing["missing_price"]++
					}
					if cost == nil {
						missing["missing_cost"]++
					}
					if selling == nil || cost == nil {
						missingSegments++
						continue
					}
					if selling.ReferenceBillingMode != "" || cost.ReferenceBillingMode != "" {
						if selling.ReferenceBillingMode != VideoRelayReferenceSecondsMode || cost.ReferenceBillingMode != VideoRelayReferenceSecondsMode {
							missing["reference_mode_mismatch"]++
							missingSegments++
							continue
						}
						if selling.validateReferencePricing(false) != nil || cost.validateReferencePricing(true) != nil || cost.ReferencePrice == nil || *cost.ReferencePrice <= 0 {
							missing["reference_cost_unavailable"]++
							missingSegments++
							continue
						}
						if _, err := videoRelayReferenceCap(1, segment.min, effectiveVideoRelayUpstreamLimits(account, base)); err != nil {
							missing["reference_billing_limit_unknown"]++
							missingSegments++
						} else if !videoRelayDynamicBillingAvailable {
							missing["reference_billing_unavailable"]++
							missingSegments++
						} else if a.evidenceComparable && evidenceProjection.hash(final, resolution) == "" {
							missing["reference_evidence_unverified"]++
							missingSegments++
						}
						rp := decimal.NewFromFloat(*selling.ReferencePrice).Mul(multiplier)
						rc := decimal.NewFromFloat(*cost.ReferencePrice)
						if rp.LessThan(rc.Mul(t)) {
							item := w
							item.Resolution = resolution
							item.MinSeconds, item.MaxSeconds = segment.min, segment.max
							item.Component = "reference_video"
							sale, _ := rp.Float64()
							c, _ := rc.Float64()
							item.SellingAmount, item.CostAmount = &sale, &c
							item.Reason = "below_threshold"
							emit(item)
						}
					}
					rangeLow, low := videoRelayLowPriceRange(selling, cost, multiplier, segment, t)
					if !low {
						continue
					}
					item := w
					item.Resolution = resolution
					item.MinSeconds, item.MaxSeconds = rangeLow.min, rangeLow.max
					item.SellingUnit, item.CostUnit = selling.Unit, cost.Unit
					sale, _ := relayRuleDecimalAmount(selling, rangeLow.min).Mul(multiplier).Float64()
					c, _ := relayRuleDecimalAmount(cost, rangeLow.min).Float64()
					item.SellingAmount, item.CostAmount = &sale, &c
					item.Reason = "below_threshold"
					emit(item)
				}
			}
			if len(missing) > 0 {
				item := w
				item.Reason = "missing_information"
				item.MissingReasons = missing
				item.Count = missingSegments
				emit(item)
			}
		}

	}
}

// Request-local data collected from existing administrative reads. Only
// ordinary complete-admin standard-mode operations create this context.
type VideoRelayComparison struct {
	ForGroup              bool
	ForRead               bool
	Groups                map[int64]VideoRelayQuoteGroup
	GroupReadAttempted    map[int64]bool
	NonVideoSourceIDs     map[int64]bool
	GroupPricingUpdate    *[]ChannelModelPricing
	GroupPlatformUpdate   string
	GroupTargetID         int64
	CollectGroupAccounts  bool
	PreviousGroupHadVideo bool
	Accounts              map[int64]VideoRelayQuoteAccount
	GroupAccounts         map[int64][]int64
	Targets               map[int64]VideoRelayQuoteAccount
	PreviousBindings      map[int64][]int64
	TargetIDs             []int64
	TargetGroup           *Group
	TargetGroupAccountIDs []int64
	TargetGroupUseCopy    bool
	Recovered             bool
}
type videoRelayComparisonKey struct{}

func WithVideoRelayComparison(ctx context.Context, forGroup, forRead bool) (context.Context, *VideoRelayComparison) {
	state := &VideoRelayComparison{ForGroup: forGroup, ForRead: forRead, Groups: make(map[int64]VideoRelayQuoteGroup), GroupReadAttempted: make(map[int64]bool), NonVideoSourceIDs: make(map[int64]bool),
		Accounts: make(map[int64]VideoRelayQuoteAccount), GroupAccounts: make(map[int64][]int64), Targets: make(map[int64]VideoRelayQuoteAccount), PreviousBindings: make(map[int64][]int64)}
	return context.WithValue(ctx, videoRelayComparisonKey{}, state), state
}
func WithoutVideoRelayComparison(ctx context.Context) context.Context {
	return context.WithValue(ctx, videoRelayComparisonKey{}, (*VideoRelayComparison)(nil))
}
func VideoRelayComparisonFromContext(ctx context.Context) *VideoRelayComparison {
	state, _ := ctx.Value(videoRelayComparisonKey{}).(*VideoRelayComparison)
	return state
}
func (state *VideoRelayComparison) RecordAccount(account *Account) {
	if state != nil && account != nil && account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityVideos) {
		state.Targets[account.ID] = VideoRelayQuoteFromAccount(account)
	}
}
func HasVideoRelayGroupPrice(platform string, cards []ChannelModelPricing) bool {
	if platform == PlatformComposite {
		return groupHasVideoRules(cards)
	}
	if platform != PlatformOpenAI {
		return false
	}
	for _, card := range cards {
		if card.BillingMode == BillingModeVideo {
			return true
		}
	}
	return false
}
func (state *VideoRelayComparison) PrepareGroupRead(group VideoRelayQuoteGroup) {
	if !state.ForGroup || state.ForRead || state.GroupTargetID != 0 && state.GroupTargetID != group.ID {
		return
	}
	state.GroupTargetID = group.ID
	state.PreviousGroupHadVideo = HasVideoRelayGroupPrice(group.Platform, group.ModelPricing)
	platform := group.Platform
	if state.GroupPlatformUpdate != "" {
		platform = state.GroupPlatformUpdate
	}
	pricing := group.ModelPricing
	if state.GroupPricingUpdate != nil {
		pricing = *state.GroupPricingUpdate
	}
	state.CollectGroupAccounts = isVideoRelayGroupPlatform(platform) && (state.PreviousGroupHadVideo || HasVideoRelayGroupPrice(platform, pricing))
}
func (state *VideoRelayComparison) RecordGroup(group *Group, ids []int64, copied bool) {
	if state != nil && isVideoRelayGroupPlatform(group.Platform) && (state.PreviousGroupHadVideo || HasVideoRelayGroupPrice(group.Platform, group.ModelPricing)) {
		state.TargetGroup = group
		state.TargetGroupAccountIDs = ids
		state.TargetGroupUseCopy = copied
	}
}
func (state *VideoRelayComparison) ReadGroups(ids []int64) []VideoRelayQuoteGroup {
	if state == nil {
		return nil
	}
	var result []VideoRelayQuoteGroup
	for _, id := range ids {
		if g, ok := state.Groups[id]; ok && VideoRelayGroup(g.Platform, g.ModelPricing) {
			result = append(result, g)
		}
	}
	return result
}

type VideoRelayComparisonRepository interface {
	LoadVideoRelayComparison(ctx context.Context, groupIDs, accountIDs []int64) ([]VideoRelayQuoteGroup, []VideoRelayQuoteAccount, error)
}
type VideoRelayComparisonService interface {
	FinishVideoRelayComparison(ctx context.Context, state *VideoRelayComparison) VideoRelayWarningSummary
}

func (s *adminServiceImpl) FinishVideoRelayComparison(ctx context.Context, state *VideoRelayComparison) VideoRelayWarningSummary {
	var c videoRelayWarningCollector
	if state == nil || state.Recovered || state.ForRead {
		return c.summary()
	}
	threshold := sync.OnceValue(func() decimal.Decimal {
		p := s.settingService.GetVideoPriceWarningMarginPercent(ctx)
		return decimal.NewFromInt(1).Add(decimal.NewFromInt(int64(p)).Div(decimal.NewFromInt(100)))
	})
	var needGroups, needAccounts []int64
	for _, id := range state.TargetIDs {
		if a, ok := state.Accounts[id]; ok {
			state.Targets[id] = a
		} else {
			needAccounts = append(needAccounts, id)
		}
	}
	for id, a := range state.Targets {
		if adminaccess.StandardAccountPrincipal(ctx) != nil {
			a.GroupIDs = StandardAccountResponse(ctx, a.account()).GroupIDs
			state.Targets[id] = a
		}
		for _, id := range a.GroupIDs {
			if _, ok := state.Groups[id]; !ok && !state.GroupReadAttempted[id] {
				needGroups = append(needGroups, id)
			}
		}
	}
	if len(needGroups) > 0 || len(needAccounts) > 0 {
		slices.Sort(needGroups)
		needGroups = slices.Compact(needGroups)
		slices.Sort(needAccounts)
		needAccounts = slices.Compact(needAccounts)
		if repo, ok := s.groupRepo.(VideoRelayComparisonRepository); ok {
			groups, accounts, err := repo.LoadVideoRelayComparison(ctx, needGroups, needAccounts)
			if err == nil {
				for _, g := range groups {
					state.Groups[g.ID] = g
				}
				for _, a := range accounts {
					if adminaccess.StandardAccountPrincipal(ctx) != nil {
						a.GroupIDs = StandardAccountResponse(ctx, a.account()).GroupIDs
					}
					state.Targets[a.ID] = a
				}
			}
		}
	}
	for _, id := range needAccounts {
		if _, ok := state.Targets[id]; !ok {
			c.add(VideoRelayPriceWarning{AccountID: id, Reason: "comparison_unavailable"})
		}
	}
	for _, id := range slices.Sorted(maps.Keys(state.Targets)) {
		a := state.Targets[id]
		if !a.account().SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityVideos) {
			continue
		}
		for _, gid := range a.GroupIDs {
			if g, ok := state.Groups[gid]; ok {
				compareVideoRelayPrices(a, g, c.add, threshold)
			} else {
				c.add(VideoRelayPriceWarning{AccountID: id, AccountName: a.Name, GroupID: gid, Reason: "comparison_unavailable"})
			}
		}
	}
	if g := state.TargetGroup; g != nil {
		ids := state.TargetGroupAccountIDs
		if !state.TargetGroupUseCopy {
			var ok bool
			ids, ok = state.GroupAccounts[g.ID]
			if !ok {
				c.add(VideoRelayPriceWarning{GroupID: g.ID, GroupName: g.Name, Reason: "comparison_unavailable"})
				return c.summary()
			}
		}
		projected, known := state.Groups[g.ID]
		if !known && len(ids) > 0 {
			c.add(VideoRelayPriceWarning{GroupID: g.ID, GroupName: g.Name, Reason: "comparison_unavailable"})
			return c.summary()
		}
		quote := VideoRelayQuoteFromGroup(g, projected.Channel)
		slices.Sort(ids)
		for _, id := range ids {
			if a, ok := state.Accounts[id]; ok {
				compareVideoRelayPrices(a, quote, c.add, threshold)
			} else if !state.NonVideoSourceIDs[id] {
				c.add(VideoRelayPriceWarning{GroupID: g.ID, GroupName: g.Name, AccountID: id, Reason: "comparison_unavailable"})
			}
		}
	}
	return c.summary()
}

func videoRelayAccountQuoteSignature(account *Account) string {
	quote := VideoRelayQuoteFromAccount(account)
	slices.Sort(quote.GroupIDs)
	quote.GroupIDs = slices.Compact(quote.GroupIDs)
	data, _ := json.Marshal(struct {
		Credentials map[string]any
		Extra       map[string]any
		Groups      []int64
		Evidence    *videoRelayEvidenceProjection
	}{quote.Credentials, quote.Extra, quote.GroupIDs, quote.evidence})
	return string(data)
}
func videoRelayEqualBindings(a, b []int64) bool {
	a = slices.Clone(a)
	b = slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(slices.Compact(a), slices.Compact(b))
}
func videoRelayGroupQuoteSignature(group *Group) string {
	data, _ := json.Marshal(struct {
		Platform    string
		Rate        float64
		Independent bool
		VideoRate   float64
		Pricing     []ChannelModelPricing
	}{
		group.Platform, group.RateMultiplier, group.VideoRateIndependent, group.VideoRateMultiplier, group.ModelPricing})
	return string(data)
}

func (specs *videoRelaySelectionSpecs) collectOptions(settings OpenAIVideoRelaySettings, mapped, requested, base string, lookup *channelLookup) {
	if specs.pricing == nil || base == "" {
		return
	}
	specs.mu.Lock()
	defer specs.mu.Unlock()
	if specs.options == nil {
		specs.options = make(map[string][]videoRelaySecondsRange)
	}
	withVideo := specs.references.HasReferenceVideo()
	for _, resolution := range settings.Resolutions {
		if validateVideoRelaySubmission(specs.references, settings, resolution, specs.aspectRatio) != nil {
			continue
		}
		for _, segment := range videoRelaySegmentsForReference(settings, specs.pricing.VideoRules, nil, withVideo) {
			final := VideoRelayModelForSeconds(base, settings.ModelsBySeconds, segment.min)
			rule := videoRelaySellingRule(specs.pricing, resolution, segment.min, withVideo)
			if rule == nil || rule.ReferenceBillingMode != "" ||
				!videoRelayPermitted(lookup, specs.groupID, requested, mapped, base, final) {
				continue
			}
			for _, part := range specs.pauses.available(resolution, withVideo, segment) {
				if !slices.Contains(specs.options[resolution], part) {
					specs.options[resolution] = append(specs.options[resolution], part)
				}
			}
		}
	}
}
func (specs *videoRelaySelectionSpecs) mismatchMessage() string {
	const fallback = "No available video route supports these seconds and resolution. 没有可用的视频线路支持这个秒数和分辨率，本次未扣费。"
	specs.mu.Lock()
	defer specs.mu.Unlock()
	if len(specs.options) == 0 {
		return fallback
	}
	resolutions, _ := NormalizeVideoRelayResolutions(slices.Collect(maps.Keys(specs.options)))
	var english, chinese []string
	for _, resolution := range resolutions {
		ranges := specs.options[resolution]
		sort.Slice(ranges, func(i, j int) bool {
			return ranges[i].min < ranges[j].min || ranges[i].min == ranges[j].min && ranges[i].max < ranges[j].max
		})
		// Preserve explicit discrete choices; merge overlapping continuous
		// intervals without inventing a cross-account combination.
		merged := make([]videoRelaySecondsRange, 0, len(ranges))
		for _, r := range ranges {
			if n := len(merged); n > 0 && r.min <= merged[n-1].max {
				merged[n-1].max = max(merged[n-1].max, r.max)
			} else {
				merged = append(merged, r)
			}
		}
		var values []string
		for _, r := range merged {
			value := strconv.Itoa(r.min)
			if r.min != r.max {
				value += "–" + strconv.Itoa(r.max)
			}
			values = append(values, value)
		}
		english = append(english, resolution+" at "+strings.Join(values, " or ")+" seconds")
		chinese = append(chinese, resolution+" 的 "+strings.Join(values, " 或 ")+" 秒")
	}
	return "Available options include " + strings.Join(english, "; ") + ". 可尝试 " + strings.Join(chinese, "；") + "。本次未提交、未扣费。"
}
