package service

import (
	"cmp"
	"context"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/xai"
)

// The plaza only needs persistent listing configuration, not scheduling state
// or account counts. Both projections are batched across the visible groups.
type plazaModelReader interface {
	ListActiveForPlaza(context.Context) ([]Group, error)
	ListPlazaModels(context.Context, []int64) (map[int64][]Account, map[int64][]CompositeModelRoute, error)
}

// The channel list is a source of candidates, never a grant of access.
// Keep request names separate from the names used to resolve account prices.
func (s *ModelPlazaService) plazaPublicModels(ctx context.Context, g *Group, old []PlazaModel, accounts []Account, routes []CompositeModelRoute, cache *channelCache) []PlazaModel {
	names := make(map[string]string)
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !strings.Contains(id, "*") {
			names[strings.ToLower(id)] = id
		}
	}
	for _, m := range old {
		if !VideoRelayGroup(g.Platform, g.ModelPricing) || m.Pricing == nil || m.Pricing.BillingMode != BillingModeVideo {
			add(m.Name)
		}
	}
	for i := range g.ModelPricing {
		p := &g.ModelPricing[i]
		if !isPlatformPricingMatch(g.Platform, p.Platform) || p.VideoRules != nil {
			continue
		}
		for _, n := range p.Models {
			add(n)
		}
	}
	slices.SortFunc(routes, func(a, b CompositeModelRoute) int {
		if n := cmp.Compare(a.Priority, b.Priority); n != 0 {
			return n
		}
		return cmp.Compare(a.ID, b.ID)
	})
	for _, r := range routes {
		if normalizeCompositeRouteMatchType(r.MatchType) == CompositeRouteMatchExact {
			add(r.PublicModel)
		}
	}
	if g.ModelAllowlist.Enabled {
		for _, id := range g.ModelAllowlist.Models {
			add(id)
		}
	}

	for i := range accounts {
		a := &accounts[i]
		if !plazaPlatformMatches(g, a) {
			continue
		}
		raw, _ := a.Credentials["model_mapping"].(map[string]any)
		passthrough := a.IsOpenAIPassthroughEnabled() && !a.IsOpenAIPassthroughModelFilterEnabled()
		useDefaults := len(raw) == 0 || passthrough
		if !passthrough {
			for source := range raw {
				if strings.Contains(source, "*") {
					useDefaults = true
					continue
				}
				add(source)
			}
		}
		if !useDefaults {
			continue
		}
		candidates := defaultModelsListCandidateIDs(a.Platform)
		if a.IsSystemOneCapable() && len(raw) == 0 && len(a.GetConfiguredAllowedModels()) != 0 {
			candidates = a.GetConfiguredAllowedModels()
		}
		for _, id := range candidates {
			if a.Platform != g.Platform && g.Platform == PlatformGemini && !mixedListingModelAllowed(g.Platform, id) {
				continue
			}
			add(id)
		}
	}
	// Explicit channel aliases are request names. A target used only for
	// forwarding or as a price key must not appear as a second public row.
	lk := cache.lookupGroupChannel(ctx, g.ID)
	targets := make(map[string]bool)
	rewrites := make(map[string]bool)
	if lk != nil {
		for platform, mapping := range lk.channel.ModelMapping {
			if !isPlatformPricingMatch(g.Platform, platform) {
				continue
			}
			for from, to := range mapping {
				add(from)
				if !strings.EqualFold(from, to) {
					targets[strings.ToLower(to)] = true
					rewrites[strings.ToLower(to)] = true
				}
			}
		}
	}
	for _, route := range routes {
		if !strings.EqualFold(route.PublicModel, route.UpstreamModel) {
			targets[strings.ToLower(route.UpstreamModel)] = true
			rewrites[strings.ToLower(route.UpstreamModel)] = true
		}
	}
	for i := range accounts {
		if !plazaPlatformMatches(g, &accounts[i]) || accounts[i].IsOpenAIPassthroughEnabled() {
			continue
		}
		raw, _ := accounts[i].Credentials["model_mapping"].(map[string]any)
		for from, v := range raw {
			if target, ok := v.(string); ok && !strings.EqualFold(from, target) {
				targets[strings.ToLower(target)] = true
			}
		}
	}
	result := make([]PlazaModel, 0, len(names))
	for _, id := range names {
		if !g.ModelAllowlist.Allows(id) {
			continue
		}
		explicit := g.ModelAllowlist.Enabled && slices.Contains(g.ModelAllowlist.Models, id)
		// Group the possible charge names by target platform. A public alias
		// backed by differently priced accounts cannot take the first row's fee.
		offers := make(map[string]map[string]bool)
		route, routed := plazaRoute(routes, id)
		var claimed []string
		if g.Platform == PlatformComposite && !routed {
			claimed = compositeAccountClaimPlatforms(accounts, id)
		}
		for i := range accounts {
			a := &accounts[i]
			if !plazaPlatformMatches(g, a) {
				continue
			}
			if a.Platform != g.Platform && g.Platform == PlatformGemini && !mixedListingModelAllowed(g.Platform, id) {
				continue
			}
			platform, request := g.Platform, id
			if g.Platform == PlatformComposite {
				platform = a.Platform
				if routed {
					target := route.TargetPlatform
					if !isConcreteRequestPlatform(target) {
						target, _ = DetectModelPlatform(route.UpstreamModel)
					}
					if target != platform {
						continue
					}
					if route.UpstreamModel != "" {
						request = route.UpstreamModel
					}
				} else if len(claimed) > 0 {
					if !slices.Contains(claimed, platform) || !CompositeAccountClaimsModel(a, id) {
						continue
					}
				} else {
					if detected, ok := DetectModelPlatform(id); !ok || detected != platform {
						continue
					}
				}
			}
			// A→B and B→C are two distinct public entries. A target alone
			// does not make B public, even if an account maps B again.
			if rewrites[strings.ToLower(id)] && !routed && !explicit && (lk == nil || !resolveMappingForPlatform(lk, g.ID, platform, id).Mapped) {
				continue
			}
			bills := s.plazaBillingNames(ctx, g, a, lk, cache, platform, id, request, targets[strings.ToLower(id)] && !explicit)
			if len(bills) == 0 {
				continue
			}
			if offers[platform] == nil {
				offers[platform] = make(map[string]bool)
			}
			for _, bill := range bills {
				offers[platform][bill] = true
			}
		}
		for platform, bills := range offers {
			m := PlazaModel{Name: id, Platform: platform, billingNames: slices.Sorted(maps.Keys(bills))}
			result = append(result, m)
		}
	}
	return result
}

// Apply the same route restrictions as the directory, then resolve only
// the price key. Account configuration and upstream names stay server-side.
func (s *ModelPlazaService) plazaBillingNames(ctx context.Context, g *Group, a *Account, lk *channelLookup, cache *channelCache, platform, id, request string, internalTarget bool) []string {
	mapping := ChannelMappingResult{MappedModel: request}
	if lk != nil {
		if !allowsChannelListingModel(lk, g.ID, platform, request) {
			return nil
		}
		mapping = resolveMappingForPlatform(lk, g.ID, platform, request)
	}
	if !a.IsModelSupported(mapping.MappedModel) {
		return nil
	}
	upstream := resolveAccountUpstreamModel(a, mapping.MappedModel)
	if a.IsOpenAIPassthroughEnabled() {
		upstream = mapping.MappedModel
	}
	if upstream == "" {
		return nil
	}
	if !GroupAllowsImageGeneration(g) {
		for _, name := range []string{id, mapping.MappedModel, upstream} {
			if isOpenAIImageGenerationModel(name) || isGrokVideoBillingModel(name) ||
				(platform == PlatformGrok && xai.IsGrokImagineModel(name)) || isGeminiImageOutputModel(name) {
				return nil
			}
		}
	}
	if isRetiredOpenAISubscriptionModel(a, upstream) {
		return nil
	}
	if internalTarget && request == id && !mapping.Mapped {
		raw, _ := a.Credentials["model_mapping"].(map[string]any)
		if _, explicit := raw[id]; !explicit {
			return nil
		}
	}
	if lk != nil && lk.channel.RestrictModels && mapping.BillingModelSource == BillingModelSourceUpstream && checkRestrictedForPlatform(lk, g.ID, platform, upstream) {
		return nil
	}
	bill := mapping.MappedModel
	// Use the result's concrete billing name before the channel override.
	// OpenAI and hosted chat forwarders supply the mapped account name.
	// Grok Responses returns the public request as Model and no BillingModel.
	if (a.IsOpenAI() || accountServesHostedModels(a)) && (mapping.MappedModel == id || mapping.BillingModelSource != BillingModelSourceChannelMapped) {
		bill = upstream
	}
	switch mapping.BillingModelSource {
	case BillingModelSourceRequested:
		bill = id
	case BillingModelSourceUpstream:
		bill = upstream
	}

	// A hosted provider can accept Claude request names while actually
	// charging a domestic model. Match RecordUsage's explicit-rate rule.
	if accountServesHostedModels(a) && strings.Contains(strings.ToLower(bill), "claude") {
		allowed := dropUnpricedClaudeBillingCandidates([]string{bill, upstream}, func(model string) bool {
			return hasExplicitChannelOrGroupRate(s.plazaConfiguredRate(ctx, g, cache, platform, model))
		})
		if len(allowed) == 0 {
			return []string{""} // Public model, no verified price.
		}
		return []string{allowed[0]}
	}
	if bill == upstream {
		return []string{bill}
	}
	configured := s.plazaConfiguredRate(ctx, g, cache, platform, bill)
	if g.Platform == PlatformComposite {
		if !compositeAliasHasExplicitChannelPrice(configured, bill) {
			return []string{upstream}
		}
	} else if configured == nil && s.billingService != nil {
		if _, err := s.billingService.GetModelPricing(bill); err != nil {
			return []string{upstream}
		}
	}
	// Grok Responses reports the public name; raw Chat supplies the
	// account-mapped BillingModel. One row must agree across both APIs.
	if a.IsGrok() && xai.IsGrokTextResponsesModelID(upstream) && bill == mapping.MappedModel &&
		mapping.BillingModelSource != BillingModelSourceRequested &&
		!(mapping.BillingModelSource == BillingModelSourceChannelMapped && mapping.MappedModel != id) {
		return []string{bill, upstream}
	}
	return []string{bill}
}

func (s *ModelPlazaService) plazaConfiguredRate(ctx context.Context, g *Group, snapshot *channelCache, platform, name string) *ResolvedPricing {
	if card := matchGroupModelPricing(g, name); card != nil {
		return &ResolvedPricing{Source: PricingSourceGroup, channelPricing: card}
	}
	var card *ChannelModelPricing
	if s.resolver != nil && s.resolver.channelService != nil {
		// The request-local resolver uses the same snapshot. Preserve the
		// gateway's exact → normalized Codex ID → stripped :tag ordering.
		card = s.resolver.lookupChannelPricingNormalized(WithResolvedTargetPlatform(ctx, platform), g.ID, name)
	} else {
		card = lookupPricingAcrossPlatforms(snapshot, g.ID, platform, strings.ToLower(name))
	}
	if card != nil {
		return &ResolvedPricing{Source: PricingSourceChannel, channelPricing: card}
	}
	return nil
}

func plazaPlatformMatches(g *Group, a *Account) bool {
	if g.RequirePrivacySet && !a.IsPrivacySet() {
		return false
	}
	return a.Platform == g.Platform || (g.Platform == PlatformComposite && isConcreteRequestPlatform(a.Platform)) ||
		(a.IsMixedSchedulingEnabled() && (g.Platform == PlatformGemini || g.Platform == PlatformAnthropic))
}

// Public aliases may be bound to just one endpoint. Always honor the
// existing matcher so exact and prefix routes keep their original priority.
func plazaRoute(routes []CompositeModelRoute, id string) (CompositeModelRoute, bool) {
	if len(routes) == 0 {
		return CompositeModelRoute{}, false
	}
	_, endpoints := matchingCompositeRouteEndpoints(routes, id)
	for _, ep := range append(endpoints, CompositeRouteEndpointAny) {
		if route, ok := matchCompositeRoute(routes, id, ep); ok {
			return route, true
		}
	}
	return CompositeModelRoute{}, false
}

// Compare the resulting offers, including units and tiers. Account names
// can differ even when the customer pays exactly the same amount.
func (s *ModelPlazaService) fillPlazaOffers(ctx context.Context, model *PlazaModel, g *Group, snapshot *channelCache, memo map[string]*PlazaOfficialPricing) {
	names := model.billingNames
	if len(names) == 0 {
		names = []string{model.Name}
	}
	if names[0] == "" {
		return
	}
	s.fillPlazaQuote(ctx, model, g, names[0], snapshot)
	model.OfficialPricing = s.lookupOfficialPricing(ctx, names[0], memo)
	for _, name := range names[1:] {
		alt := PlazaModel{Name: model.Name, Platform: model.Platform}
		s.fillPlazaQuote(ctx, &alt, g, name, snapshot)
		if !samePlazaPrice(model.Pricing, alt.Pricing) || model.LongContextBasis != alt.LongContextBasis || !reflect.DeepEqual(model.TimePricing, alt.TimePricing) {
			*model = PlazaModel{Name: model.Name, Platform: model.Platform}
			return
		}
		if model.OfficialPricing != nil && !reflect.DeepEqual(model.OfficialPricing, s.lookupOfficialPricing(ctx, name, memo)) {
			model.OfficialPricing = nil
		}
	}
}

func samePlazaPrice(a, b *ChannelModelPricing) bool {
	if a == nil || b == nil {
		return a == b
	}
	// Identity and model selectors are not part of the price.
	offer := func(p ChannelModelPricing) ChannelModelPricing {
		p.ID, p.ChannelID, p.Models = 0, 0, nil
		p.CreatedAt, p.UpdatedAt = time.Time{}, time.Time{}
		p.Intervals = slices.Clone(p.Intervals)
		for i := range p.Intervals {
			v := &p.Intervals[i]
			v.ID, v.PricingID = 0, 0
			v.CreatedAt, v.UpdatedAt = time.Time{}, time.Time{}
		}
		return p
	}
	return reflect.DeepEqual(offer(*a), offer(*b))
}

// Choose the price key before applying the existing display schedule.
// Never change the public name or return a private mapping through Models.
func (s *ModelPlazaService) fillPlazaQuote(ctx context.Context, model *PlazaModel, g *Group, name string, snapshot *channelCache) {
	ctx = WithResolvedTargetPlatform(ctx, model.Platform)
	if configured := s.plazaConfiguredRate(ctx, g, snapshot, model.Platform, name); configured != nil {
		model.Pricing = configured.channelPricing
	}
	if s.billingService != nil && model.Pricing == nil {
		if card := s.plazaMediaCard(g, name); card != nil {
			model.Pricing = card
			return
		}
	}
	public := model.Name
	model.Name = name
	s.fillDisplayPricing(ctx, model, g)
	model.Name = public
}

// Only recognized media families may use media fallbacks. Calling the generic
// image fallback on an unknown text model would silently invent an image fee.
func (s *ModelPlazaService) plazaMediaCard(g *Group, name string) *ChannelModelPricing {
	native := strings.ToLower(xai.StripGrokProviderPrefix(name))
	_, grokImage := getDefaultGrokImagineImagePrice(native, "1K")
	_, grokVideo := getDefaultGrokImagineVideoPrice(native, "480p")
	p := &ChannelModelPricing{}
	add := func(tier string, price float64) {
		p.Intervals = append(p.Intervals, PricingInterval{TierLabel: tier, PerRequestPrice: &price, SortOrder: len(p.Intervals)})
	}
	switch {
	case grokImage || isGeminiImageOutputModel(native):
		p.BillingMode = BillingModeImage
		sizes := []string{"1K", "2K", "4K"}
		if grokImage {
			sizes = sizes[:2]
		}
		for _, size := range sizes {
			if price := g.GetImagePrice(size); price != nil {
				add(size, *price)
			} else {
				add(size, s.billingService.getDefaultImagePrice(native, size))
			}
		}
		if g.ImagePrice8K != nil && !grokImage {
			add("8K", *g.ImagePrice8K)
		}
	case grokVideo:
		p.BillingMode = BillingModeVideo
		for _, resolution := range []string{"480p", "720p", "1080p"} {
			if resolution == "1080p" && !strings.HasPrefix(native, "grok-imagine-video-1.5") && g.GetVideoPriceForModel(native, resolution) == nil {
				continue
			}
			add(resolution, s.billingService.getVideoUnitPrice(native, resolution, g.VideoPriceConfig()))
		}
	default:
		return nil
	}
	return p
}
