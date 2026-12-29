package service

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/xai"
)

// Both projections are batched across the visible groups.
type plazaModelReader interface {
	ListActiveForPlaza(context.Context) ([]Group, error)
	ListPlazaModels(context.Context, []int64) (map[int64][]Account, map[int64][]CompositeModelRoute, error)
}

type plazaBillingKey struct {
	name  string
	image bool
}

type plazaSharedPoolReader interface {
	ListPlazaModelsWithSharedPool(context.Context, []int64, []string) (map[int64][]Account, map[int64][]CompositeModelRoute, error)
}

// plazaGroupIDs runs the same local directory selection as /v1/models over
// the already loaded rows. Channel pricing never contributes a name here.
func plazaGroupIDs(g *Group, accounts []Account, routes []CompositeModelRoute, lk *channelLookup) []string {
	visible := make([]Account, 0, len(accounts))
	for _, a := range accounts {
		// The repository marks persistent accounts that are temporarily
		// excluded from the ordinary customer list. Keep them for route ownership.
		if a.Status == "" || a.Schedulable {
			visible = append(visible, a)
		}
	}
	var filter ChannelModelFilter
	if lk != nil && lk.channel.RestrictModels && lk.channel.BillingModelSource != BillingModelSourceUpstream {
		if g.Platform == PlatformComposite {
			filter = compositeListingFilter(lk, g.ID, "", &channelListingSnapshot{
				groupID: g.ID, accounts: accounts, accountsLoaded: true, routes: routes, routesLoaded: true,
			})
		} else {
			filter = func(id string) bool { return allowsChannelListingModel(lk, g.ID, g.Platform, id) }
		}
	}
	var available []string
	if g.Platform == PlatformComposite {
		platforms := make(map[string]struct{})
		for _, a := range visible {
			platforms[a.Platform] = struct{}{}
		}
		available = CompositePublicModelIDs(platforms, exactPublicRouteModels(routes, "", true), true, func(platform string) []string {
			ids, _ := accountModelIDs(visible, platform)
			return ids
		})
	} else {
		available, _ = accountModelIDs(visible, g.Platform)
	}
	ids, _ := PublicGroupModelIDs(g, g.Platform, available, filter, func(source []string) []string {
		return expandAnthropicLongContextModels(g, source, visible)
	})
	if g.HasPausedVideo() {
		ids = slices.DeleteFunc(slices.Clone(ids), g.VideoPaused)
	}
	return ids
}

func (s *ModelPlazaService) plazaPublicModels(ctx context.Context, g *Group, accounts []Account, routes []CompositeModelRoute, cache *channelCache) []PlazaModel {
	lk := cache.lookupGroupChannel(ctx, g.ID)
	ids := plazaGroupIDs(g, accounts, routes, lk)
	result := make([]PlazaModel, 0, len(ids))
	for _, id := range ids {
		if strings.Contains(id, "*") {
			result = append(result, PlazaModel{Name: id, Platform: g.Platform, billingKeys: []plazaBillingKey{{}}})
			continue
		}
		start := len(result)
		for _, route := range plazaRoutes(routes, id) {
			result = append(result, s.plazaRouteOffers(ctx, g, accounts, lk, cache, id, route)...)
		}
		if len(result) == start {
			// Preserve public names even if no account currently has a quote.
			result = append(result, PlazaModel{Name: id, Platform: g.Platform, billingKeys: []plazaBillingKey{{}}})
		}
	}
	return result
}

func (s *ModelPlazaService) plazaRouteOffers(ctx context.Context, g *Group, accounts []Account, lk *channelLookup, cache *channelCache, id string, route CompositeModelRoute) []PlazaModel {
	var result []PlazaModel
	offers := make(map[string]map[plazaBillingKey]bool)
	routed := route.PublicModel != ""
	endpoint := route.Endpoint
	if endpoint == CompositeRouteEndpointAny {
		endpoint = ""
	}
	var claimed []string
	if g.Platform == PlatformComposite && !routed {
		claimed = compositeAccountClaimPlatforms(accounts, id)
	}
	for i := range accounts {
		a := &accounts[i]
		if (a.Status != "" && !a.Schedulable) || !plazaPlatformMatches(g, a) {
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
		bills := s.plazaBillingKeys(ctx, g, a, lk, cache, platform, id, request, endpoint)
		if len(bills) == 0 {
			continue
		}
		if offers[platform] == nil {
			offers[platform] = make(map[plazaBillingKey]bool)
		}
		for _, bill := range bills {
			offers[platform][bill] = true
		}
	}
	if len(offers) == 0 && routed {
		result = append(result, PlazaModel{Name: id, Platform: g.Platform, Endpoint: endpoint, billingKeys: []plazaBillingKey{{}}})
	}
	for platform, bills := range offers {
		keys := slices.Collect(maps.Keys(bills))
		slices.SortFunc(keys, func(a, b plazaBillingKey) int {
			if a.name != b.name {
				return strings.Compare(a.name, b.name)
			}
			if a.image == b.image {
				return 0
			}
			if a.image {
				return 1
			}
			return -1
		})
		m := PlazaModel{Name: id, Platform: platform, Endpoint: endpoint, billingKeys: keys}
		result = append(result, m)
	}
	return result
}

// Apply the same route restrictions as the directory, then resolve only
// the price key. Account configuration and upstream names stay server-side.
func (s *ModelPlazaService) plazaBillingKeys(ctx context.Context, g *Group, a *Account, lk *channelLookup, cache *channelCache, platform, id, request, endpoint string) []plazaBillingKey {
	mapping := ChannelMappingResult{MappedModel: request}
	if lk != nil {
		if !allowsChannelListingModel(lk, g.ID, platform, request) {
			return nil
		}
		mapping = resolveMappingForPlatform(lk, g.ID, platform, request)
	}
	// Messages selects the account before applying a channel rewrite.
	if platform == PlatformAnthropic && !a.IsModelSupported(request) {
		return nil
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
	if lk != nil && lk.channel.RestrictModels && mapping.BillingModelSource == BillingModelSourceUpstream && checkRestrictedForPlatform(lk, g.ID, platform, upstream) {
		return nil
	}
	// Classify the output using the resolved target, even when the charged
	// model is a public alias that lacks the provider's image prefix.
	image := endpoint == CompositeRouteEndpointImages || isGeminiImageOutputModel(upstream)
	bill := mapping.MappedModel
	if a.IsOpenAI() {
		// The dedicated image handler reports the request name as Model,
		// whereas chat can supply a separate mapped BillingModel.
		image = image || (endpoint == "" &&
			(isOpenAIImageGenerationModel(id) || isOpenAIImageGenerationModel(mapping.MappedModel) || isOpenAIImageGenerationModel(upstream)))
		result := &OpenAIForwardResult{Model: mapping.MappedModel, UpstreamModel: upstream, ImageEndpoint: image}
		if !image {
			result.BillingModel = upstream
		}
		input := &OpenAIRecordUsageInput{Result: result, Account: a, APIKey: &APIKey{Group: g},
			ChannelUsageFields: mapping.ToUsageFields(id, upstream)}
		configured := func(name string) *ResolvedPricing {
			return s.plazaConfiguredRate(ctx, g, cache, platform, name)
		}
		name, concrete := openAIUsageBillingModel(input, s.billingService, configured)
		if !image && s.billingService != nil {
			// Token settlement retries unpriced aliases in this exact order.
			for _, candidate := range usageBillingModelCandidates(name, concrete, result.BillingModel,
				input.ChannelMappedModel, input.OriginalModel, result.UpstreamModel, result.Model) {
				if configured(candidate) != nil {
					return []plazaBillingKey{{name: candidate}}
				}
				if _, err := s.billingService.GetModelPricing(candidate); err == nil {
					return []plazaBillingKey{{name: candidate}}
				}
			}
		}
		return []plazaBillingKey{{name: name, image: image}}
	}
	if accountServesHostedModels(a) && (mapping.MappedModel == id || mapping.BillingModelSource != BillingModelSourceChannelMapped) {
		bill = upstream
	}
	switch mapping.BillingModelSource {
	case BillingModelSourceRequested:
		bill = id
	case BillingModelSourceUpstream:
		if accountServesHostedModels(a) {
			bill = upstream
		}
	}

	// A hosted provider can accept Claude request names while actually
	// charging a domestic model. Match RecordUsage's explicit-rate rule.
	if accountServesHostedModels(a) && strings.Contains(strings.ToLower(bill), "claude") {
		allowed := dropUnpricedClaudeBillingCandidates([]string{bill, upstream}, func(model string) bool {
			return hasExplicitChannelOrGroupRate(s.plazaConfiguredRate(ctx, g, cache, platform, model))
		})
		if len(allowed) == 0 {
			return []plazaBillingKey{{}} // Public model, no verified price.
		}
		return []plazaBillingKey{{name: allowed[0], image: image}}
	}
	if bill == upstream {
		return []plazaBillingKey{{name: bill, image: image}}
	}
	configured := s.plazaConfiguredRate(ctx, g, cache, platform, bill)
	if g.Platform == PlatformComposite {
		if !compositeAliasHasExplicitChannelPrice(configured, bill) {
			return []plazaBillingKey{{name: upstream, image: image}}
		}
	} else if configured == nil && s.billingService != nil {
		if _, err := s.billingService.GetModelPricing(bill); err != nil {
			return []plazaBillingKey{{name: upstream, image: image}}
		}
	}
	// Grok Responses reports the public name; raw Chat supplies the
	// account-mapped BillingModel. One row must agree across both APIs.
	if a.IsGrok() && xai.IsGrokTextResponsesModelID(upstream) && bill == mapping.MappedModel &&
		mapping.BillingModelSource != BillingModelSourceRequested &&
		(mapping.BillingModelSource != BillingModelSourceChannelMapped || mapping.MappedModel == id) {
		return []plazaBillingKey{{name: bill}, {name: upstream}}
	}
	return []plazaBillingKey{{name: bill, image: image}}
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

// An exact or prefix route can select different targets by request endpoint.
// Resolve each applicable endpoint using the same priority as request routing.
func plazaRoutes(routes []CompositeModelRoute, id string) []CompositeModelRoute {
	any, endpoints := matchingCompositeRouteEndpoints(routes, id)
	if any {
		endpoints = append(endpoints, CompositeRouteEndpointAny)
	}
	var selected []CompositeModelRoute
	for _, endpoint := range endpoints {
		if route, ok := matchCompositeRoute(routes, id, endpoint); ok {
			route.Endpoint = endpoint
			selected = append(selected, route)
		}
	}
	// Specific routes only override their own endpoints. For the other
	// endpoints the gateway still resolves ownership from the accounts.
	if !any {
		selected = append(selected, CompositeModelRoute{})
	}
	return selected
}

// Compare the resulting offers, including units and tiers. Account names
// can differ even when the customer pays exactly the same amount.
func (s *ModelPlazaService) fillPlazaOffers(ctx context.Context, model *PlazaModel, g *Group, snapshot *channelCache, memo map[string]*PlazaOfficialPricing) {
	keys := model.billingKeys
	if len(keys) == 0 {
		keys = []plazaBillingKey{{name: model.Name}}
	}
	for _, key := range keys {
		if key.name == "" {
			return
		}
	}
	s.fillPlazaQuote(ctx, model, g, keys[0], snapshot)
	model.OfficialPricing = s.lookupOfficialPricing(ctx, keys[0].name, memo)
	for _, key := range keys[1:] {
		alt := PlazaModel{Name: model.Name, Platform: model.Platform, Endpoint: model.Endpoint}
		s.fillPlazaQuote(ctx, &alt, g, key, snapshot)
		if !samePlazaPrice(model.Pricing, alt.Pricing) || model.LongContextBasis != alt.LongContextBasis || !reflect.DeepEqual(model.TimePricing, alt.TimePricing) {
			*model = PlazaModel{Name: model.Name, Platform: model.Platform, Endpoint: model.Endpoint}
			return
		}
		if model.OfficialPricing != nil && !reflect.DeepEqual(model.OfficialPricing, s.lookupOfficialPricing(ctx, key.name, memo)) {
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
func (s *ModelPlazaService) fillPlazaQuote(ctx context.Context, model *PlazaModel, g *Group, key plazaBillingKey, snapshot *channelCache) {
	name := key.name
	ctx = WithResolvedTargetPlatform(ctx, model.Platform)
	configured := s.plazaConfiguredRate(ctx, g, snapshot, model.Platform, name)
	if configured != nil {
		model.Pricing = configured.channelPricing
	}
	if s.billingService != nil {
		if card := s.plazaMediaCard(g, key, configured, model.Platform, model.Endpoint); card != nil {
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
func (s *ModelPlazaService) plazaMediaCard(g *Group, key plazaBillingKey, rate *ResolvedPricing, platform, endpoint string) *ChannelModelPricing {
	native := strings.ToLower(xai.StripGrokProviderPrefix(key.name))
	_, grokImage := getDefaultGrokImagineImagePrice(native, "1K")
	_, grokVideo := getDefaultGrokImagineVideoPrice(native, "480p")
	p := &ChannelModelPricing{}
	add := func(tier string, price float64) {
		p.Intervals = append(p.Intervals, PricingInterval{TierLabel: tier, PerRequestPrice: &price, SortOrder: len(p.Intervals)})
	}
	switch {
	case key.image || endpoint == CompositeRouteEndpointImages || grokImage || isGeminiImageOutputModel(native) || IsGPTImageGenerationModel(native) || (rate != nil && rate.channelPricing.BillingMode == BillingModeImage):
		if rate != nil {
			card := rate.channelPricing
			fixed := card.BillingMode == BillingModeImage || card.BillingMode == BillingModePerRequest
			if fixed && rate.Source == PricingSourceGroup {
				// Image usage multiplies the fixed price by the number of images.
				clone := card.Clone()
				clone.BillingMode = BillingModeImage
				return &clone
			}
			dedicated := endpoint == CompositeRouteEndpointImages || (endpoint == "" && IsGPTImageGenerationModel(native)) ||
				((platform == PlatformGemini || platform == PlatformAntigravity) && key.image)
			if !fixed && (!g.ImageCountBilling || !dedicated) {
				return nil
			}
			if fixed && g.ImagePrice1K == nil && g.ImagePrice2K == nil && g.ImagePrice4K == nil && g.ImagePrice8K == nil {
				clone := card.Clone()
				clone.BillingMode = BillingModeImage
				return &clone
			}
		}
		p.BillingMode = BillingModeImage
		sizes := []string{"1K", "2K", "4K"}
		if grokImage {
			sizes = sizes[:2]
		}
		if !grokImage && (g.ImagePrice8K != nil || (rate != nil && slices.ContainsFunc(rate.channelPricing.Intervals, func(iv PricingInterval) bool {
			return iv.TierLabel == "8K" && iv.PerRequestPrice != nil
		}))) {
			sizes = append(sizes, "8K")
		}
		var resolved *ResolvedPricing
		if rate != nil && (rate.channelPricing.BillingMode == BillingModeImage || rate.channelPricing.BillingMode == BillingModePerRequest) {
			resolved = &ResolvedPricing{}
			s.resolver.applyRequestTierOverrides(rate.channelPricing, resolved)
		}
		for _, size := range sizes {
			if price := g.GetImagePrice(size); price != nil {
				add(size, *price)
				continue
			}
			if resolved != nil {
				price := s.resolver.GetRequestTierPrice(resolved, size)
				if price == 0 && (platform == PlatformGemini || platform == PlatformAntigravity) {
					// Generic image settlement retains the request's input usage
					// when a size label misses. Keep the actual context bands.
					start := len(p.Intervals)
					for _, tier := range resolved.RequestTiers {
						if tier.PerRequestPrice == nil || (tier.MinTokens == 0 && tier.MaxTokens == nil) {
							continue
						}
						label := fmt.Sprintf("%s · >%d tokens", size, tier.MinTokens)
						if tier.MaxTokens != nil {
							label = fmt.Sprintf("%s · %d–%d tokens", size, tier.MinTokens+1, *tier.MaxTokens)
						}
						add(label, *tier.PerRequestPrice)
					}
					if len(p.Intervals) > start {
						continue
					}
				}
				if price == 0 {
					price = resolved.DefaultPerRequestPrice
				}
				add(size, price)
				continue
			}
			add(size, s.billingService.getDefaultImagePrice(native, size))
		}
	case grokVideo:
		if rate != nil {
			return nil
		}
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
