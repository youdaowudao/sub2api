package service

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/domain"
)

// PlazaOfficialPricing 模型广场展示用的官方参考价（USD per token），与计费同源：
// LiteLLM → 内置兜底价卡 → 模型策略。字段为 nil 表示该项缺失（0 视为未配置）。
type PlazaOfficialPricing struct {
	InputPrice         *float64
	OutputPrice        *float64
	CacheWritePrice    *float64 // 5m 缓存写入（= LiteLLM cache_creation）
	CacheWrite1hPrice  *float64 // 1h 缓存写入，仅计费会区分 5m/1h 时给出
	CacheWrite12hPrice *float64 // OpenAI 12h cache-write price
	CacheReadPrice     *float64
	// Intervals 官方长上下文阶梯（多档时给出），不受分组开关影响。
	Intervals []PricingInterval
}

// PlazaModel 模型广场中单个模型条目：按实收口径合成的展示定价 + 官方参考价。
type PlazaModel struct {
	Endpoint            string
	billingKeys         []plazaBillingKey // 服务端查价，DTO 只复制公开名。
	OfficialComparisons []VideoOfficialOffer
	OfficialContexts    []VideoOfficialContext
	Name                string
	Video               *VideoModelSpec
	Platform            string
	Pricing             *ChannelModelPricing
	OfficialPricing     *PlazaOfficialPricing
	// LongContextBasis 多档时的计价基准（整单 / 仅超出部分），单档为空。
	LongContextBasis ContextPricingBasis
	// TimePricing 计费会生效的分时倍率时段；无分时为 nil。
	TimePricing *TimePricingSchedule
}

// PlazaGroup 保留客户可见的分组及其公开请求名。复合组的各条报价使用对应目标平台。
type PlazaGroup struct {
	SortOrder          int
	ID                 int64
	Name               string
	Description        string
	I18n               GroupI18n
	Platform           string
	DisplayIcon        string
	DisplayCategory    string
	SubscriptionType   string
	RateMultiplier     float64
	PeakRateEnabled    bool
	PeakStart          string
	PeakEnd            string
	PeakRateMultiplier float64
	IsExclusive        bool
	// 图片按次实付倍率：ImageRateIndependent 为 true 时，图片计费模型的实付
	// = 档位价 × ImageRateMultiplier，不乘分组/用户专属倍率（与计费口径一致）。
	ImageRateIndependent bool
	ImageRateMultiplier  float64
	// 视频独立倍率与图片独立倍率分别配置，开启时覆盖分组/用户专属倍率。
	VideoRateIndependent bool
	VideoRateMultiplier  float64
	// LongContextPricingEnabled 分组是否按上下文长度应用阶梯价；关闭时模型展示的是最低档。
	LongContextPricingEnabled bool
	Models                    []PlazaModel
	VideoCatalog              string
	CatalogUnavailable        bool
}

// ModelPlazaService 聚合模型广场数据。
type ModelPlazaService struct {
	channelRepo    ChannelRepository
	groupRepo      GroupRepository
	pricingService *PricingService
	billingService *BillingService
	resolver       *ModelPricingResolver
	videoGateway   *OpenAIGatewayService
}

// NewModelPlazaService 创建模型广场服务。
func NewModelPlazaService(
	channelRepo ChannelRepository,
	groupRepo GroupRepository,
	pricingService *PricingService,
	billingService *BillingService,
	resolver *ModelPricingResolver,
) *ModelPlazaService {
	return &ModelPlazaService{
		channelRepo:    channelRepo,
		groupRepo:      groupRepo,
		pricingService: pricingService,
		billingService: billingService,
		resolver:       resolver,
	}
}

func ProvideModelPlazaService(
	channelRepo ChannelRepository,
	groupRepo GroupRepository,
	pricingService *PricingService,
	billingService *BillingService,
	resolver *ModelPricingResolver,
	videoGateway *OpenAIGatewayService,
) *ModelPlazaService {
	service := NewModelPlazaService(channelRepo, groupRepo, pricingService, billingService, resolver)
	service.videoGateway = videoGateway
	return service
}

// ListGroups 按分组列出可复制的公开型号与本组售价。
func (s *ModelPlazaService) ListGroups(ctx context.Context) ([]PlazaGroup, error) {
	return s.ListGroupsForViewer(ctx, nil, nil)
}

// ListGroupsForViewer filters groups before reading any video settings and
// reuses the same visit's loaded user multipliers.
func (s *ModelPlazaService) ListGroupsForViewer(
	ctx context.Context,
	visible func(groupID int64, exclusive bool) bool,
	userRates map[int64]float64,
) ([]PlazaGroup, error) {
	channels, err := s.channelRepo.ListAll(ctx)
	if err != nil {
		return nil, fmt.Errorf("list channels: %w", err)
	}
	listGroups := s.groupRepo.ListActive
	inventory, configured := s.groupRepo.(plazaModelReader)
	if configured {
		listGroups = inventory.ListActiveForPlaza
	}
	groups, err := listGroups(ctx)
	if err != nil {
		return nil, fmt.Errorf("list active groups: %w", err)
	}

	videoGroups := make(map[int64]string)
	for i := range groups {
		g := &groups[i]
		if (visible == nil || visible(g.ID, g.IsExclusive)) && s.videoGateway.VideoCatalogEnabled(g) {
			videoGroups[g.ID] = PlatformOpenAI
		}
	}
	// 优先复用请求已加载的渠道，避免补出的型号在冷缓存下重查渠道和平台。
	platforms := make(map[int64]string, len(groups))
	for i := range groups {
		platforms[groups[i].ID] = groups[i].Platform
	}
	snapshot := populateChannelCache(slices.Clone(channels), platforms)
	if s.resolver != nil && s.resolver.channelService != nil {
		local := *s
		resolver := *s.resolver
		resolver.channelService = &ChannelService{}
		resolver.channelService.cache.Store(snapshot)
		local.resolver = &resolver
		s = &local
	}
	sort.SliceStable(channels, func(i, j int) bool {
		return strings.ToLower(channels[i].Name) < strings.ToLower(channels[j].Name)
	})

	byGroup := make(map[int64]*PlazaGroup, len(groups))
	groupEnt := make(map[int64]*Group, len(groups))
	order := make([]int64, 0, len(groups))
	for i := range groups {
		g := &groups[i]
		if visible != nil && !visible(g.ID, g.IsExclusive) {
			continue
		}
		byGroup[g.ID] = &PlazaGroup{
			SortOrder:                 g.SortOrder,
			ID:                        g.ID,
			Name:                      g.Name,
			Description:               g.Description,
			I18n:                      g.I18n,
			Platform:                  g.Platform,
			DisplayIcon:               g.DisplayIcon,
			DisplayCategory:           g.DisplayCategory,
			SubscriptionType:          g.SubscriptionType,
			RateMultiplier:            g.RateMultiplier,
			PeakRateEnabled:           g.PeakRateEnabled,
			PeakStart:                 g.PeakStart,
			PeakEnd:                   g.PeakEnd,
			PeakRateMultiplier:        g.PeakRateMultiplier,
			IsExclusive:               g.IsExclusive,
			ImageRateIndependent:      g.ImageRateIndependent,
			ImageRateMultiplier:       g.ImageRateMultiplier,
			VideoRateIndependent:      g.VideoRateIndependent,
			VideoRateMultiplier:       g.VideoRateMultiplier,
			LongContextPricingEnabled: g.LongContextPricingEnabled,
		}
		groupEnt[g.ID] = g
		order = append(order, g.ID)
	}

	if !configured {
		type modelKey struct {
			platform string
			name     string
		}
		// modelIdx[groupID][platform+modelName] = index into byGroup[groupID].Models
		modelIdx := make(map[int64]map[modelKey]int, len(groups))
		for i := range channels {
			ch := &channels[i]
			if ch.Status != StatusActive {
				continue
			}
			ch.normalizeBillingModelSource()
			supported := ch.SupportedModels()
			fillGlobalPricingFallback(s.pricingService, supported)

			for _, gid := range ch.GroupIDs {
				pg, ok := byGroup[gid]
				if !ok {
					continue
				}
				idx := modelIdx[gid]
				if idx == nil {
					idx = make(map[modelKey]int, len(supported))
					modelIdx[gid] = idx
				}
				for j := range supported {
					m := supported[j]
					if pg.Platform == PlatformComposite {
						if !isConcreteRequestPlatform(m.Platform) {
							continue
						}
					} else if m.Platform != pg.Platform {
						continue
					}
					key := modelKey{platform: m.Platform, name: m.Name}
					if at, seen := idx[key]; seen {
						// 先见者胜；仅当已存条目无定价而新条目有定价时升级。
						if pg.Models[at].Pricing == nil && m.Pricing != nil {
							pg.Models[at].Pricing = m.Pricing
						}
						continue
					}
					idx[key] = len(pg.Models)
					pg.Models = append(pg.Models, PlazaModel{
						Name:     m.Name,
						Platform: m.Platform,
						Pricing:  m.Pricing,
					})
				}
			}
		}
	}

	var accounts map[int64][]Account
	var routes map[int64][]CompositeModelRoute
	if configured && len(order) > 0 {
		var shared []string
		if s.videoGateway != nil && s.videoGateway.cfg.UsesSharedSimpleModePool() {
			for _, id := range order {
				platform := groupEnt[id].Platform
				if domain.UsesOpenAIGateway(platform) && !slices.Contains(shared, platform) {
					shared = append(shared, platform)
				}
			}
		}
		if len(shared) == 0 {
			accounts, routes, err = inventory.ListPlazaModels(ctx, order)
		} else if pool, ok := inventory.(plazaSharedPoolReader); ok {
			accounts, routes, err = pool.ListPlazaModelsWithSharedPool(ctx, order, shared)
		} else {
			return nil, fmt.Errorf("shared plaza models unavailable")
		}
		if err != nil {
			return nil, fmt.Errorf("list plaza models: %w", err)
		}
		for _, id := range order {
			platform := groupEnt[id].Platform
			if slices.Contains(shared, platform) {
				accounts[id] = nil
				for _, a := range accounts[0] {
					if a.Platform == platform {
						accounts[id] = append(accounts[id], a)
					}
				}
			}
		}
	}
	officialMemo := make(map[string]*PlazaOfficialPricing)
	out := make([]PlazaGroup, 0, len(order))
	for _, gid := range order {
		pg := byGroup[gid]
		g := groupEnt[gid]
		if configured {
			if g.Platform == PlatformOpenAI && g.CodexModelsManifestConfig.Enabled {
				// This directory is obtained live by /v1/models. A local fallback
				// would misrepresent the pinned account's remote catalogue.
				pg.CatalogUnavailable = true
			} else {
				pg.Models = s.plazaPublicModels(ctx, g, accounts[gid], routes[gid], snapshot)
			}
		}
		if _, candidate := videoGroups[gid]; candidate {
			s.addVideoModels(ctx, g, pg, snapshot, userRates)
		}
		sort.SliceStable(pg.Models, func(i, j int) bool {
			if pg.Models[i].Name != pg.Models[j].Name {
				return pg.Models[i].Name < pg.Models[j].Name
			}
			if pg.Models[i].Platform != pg.Models[j].Platform {
				return pg.Models[i].Platform < pg.Models[j].Platform
			}
			return pg.Models[i].Endpoint < pg.Models[j].Endpoint
		})
		visibleModels := pg.Models[:0]
		for j := range pg.Models {
			model := &pg.Models[j]
			if model.Endpoint == CompositeRouteEndpointCountTokens {
				visibleModels = append(visibleModels, *model)
				continue
			}
			if model.Video != nil {
				saved := g.VideoPresentation[model.Name].OfficialComparisons
				model.OfficialComparisons = videoOfficialOffers(model.Video.Combinations, saved)
				model.OfficialContexts = videoOfficialContexts(model.Video.Combinations, saved)
				visibleModels = append(visibleModels, *model)
				continue
			}
			relayPrice := false
			if _, candidate := videoGroups[gid]; candidate && model.Platform == PlatformOpenAI {
				card := matchGroupModelPricingForRelay(g, model.Name, true)
				relayPrice = card != nil && card.BillingMode == BillingModeVideo
			}
			hiddenVideo := VideoRelayGroup(g.Platform, g.ModelPricing) && model.Platform == PlatformOpenAI &&
				(g.VideoPaused(model.Name) || !g.ModelAllowlist.Allows(model.Name)) &&
				(relayPrice || (model.Pricing != nil && model.Pricing.BillingMode == BillingModeVideo))
			relayPrice = relayPrice || hiddenVideo
			// A normal token schedule may preserve PerRequestPrice from the
			// input. Strip a channel video offer before that projection.
			if relayPrice && model.Pricing != nil && model.Pricing.BillingMode == BillingModeVideo {
				model.Pricing = nil
			}
			if relayPrice {
				s.fillDisplayPricing(ctx, model, g)
				if model.Pricing != nil && model.Pricing.BillingMode == BillingModeVideo {
					model.Pricing = nil
				} else {
					model.OfficialPricing = s.lookupOfficialPricing(ctx, model.Name, officialMemo)
				}
			} else {
				s.fillPlazaOffers(ctx, model, g, snapshot, officialMemo)
			}

			if configured || !hiddenVideo || model.Pricing != nil {
				visibleModels = append(visibleModels, *model)
			}
		}
		pg.Models = visibleModels
		if configured || len(pg.Models) > 0 || pg.VideoCatalog != "" {
			out = append(out, *pg)
		}
	}

	return out, nil
}

func (s *ModelPlazaService) addVideoModels(ctx context.Context, group *Group, plaza *PlazaGroup, channels *channelCache, userRates map[int64]float64) {
	videos, err := s.videoGateway.videoCatalogForGroup(ctx, group, func() (*channelLookup, error) {
		return channels.lookupGroupChannel(ctx, group.ID), nil
	}, func() float64 {
		rate := group.RateMultiplier
		if preferred, ok := userRates[group.ID]; ok {
			rate = preferred
		}
		return resolveVideoRateMultiplier(&APIKey{Group: group}, rate)
	})
	if err != nil {
		plaza.VideoCatalog = VideoCatalogTemporarilyUnavailable
		return
	}
	for i := range plaza.Models {
		model := &plaza.Models[i]
		if videos[model.Name] != nil && (model.Platform == PlatformOpenAI || model.Platform == PlatformComposite) {
			model.Platform = PlatformOpenAI
			model.Video = videos[model.Name]
			model.Pricing = nil
			delete(videos, model.Name)
		}
	}
	for name, video := range videos {
		plaza.Models = append(plaza.Models, PlazaModel{Name: name, Platform: PlatformOpenAI, Video: video})
	}
}

// fillDisplayPricing 把模型的展示定价换成实收口径：
// token 模型取计费阶梯表（单价与档位均由真实计费函数得出），
// 图片/按次模型（或阶梯表不可用时）沿用渠道定价与分组图片档位价。
func (s *ModelPlazaService) fillDisplayPricing(ctx context.Context, m *PlazaModel, g *Group) {
	if groupPricing := matchGroupModelPricing(g, m.Name); groupPricing != nil {
		m.Pricing = groupPricing
		// 分组模型级固定价就是实收价，不能再被分组图片兜底档位覆盖。
		// 否则模型广场会显示 image_price_1k/2k/4k，而实际按 model_pricing 扣费。
		if groupPricing.BillingMode == BillingModeImage || groupPricing.BillingMode == BillingModePerRequest {
			return
		}
	}
	if s.billingService != nil && s.resolver != nil {
		sched, err := s.billingService.ResolveContextPricingSchedule(ctx, s.resolver, ContextPricingScheduleInput{
			Model:    m.Name,
			Group:    g,
			Platform: m.Platform,
		})
		if err == nil && sched != nil && len(sched.Tiers) > 0 {
			m.Pricing = plazaPricingFromSchedule(m.Pricing, sched)
			if len(sched.Tiers) > 1 {
				m.LongContextBasis = sched.Basis
			}
			m.TimePricing = sched.TimePricing
			return
		}
	}
	m.Pricing = plazaImageDisplayPricing(m.Pricing, g)
}

// plazaPricingFromSchedule 把阶梯表压成展示用的 ChannelModelPricing：
// 平价取首档单价，多档时 Intervals 逐档给出绝对单价；图片/按次字段沿用原始定价。
func plazaPricingFromSchedule(raw *ChannelModelPricing, sched *ContextPricingSchedule) *ChannelModelPricing {
	out := &ChannelModelPricing{BillingMode: BillingModeToken}
	if raw != nil {
		out.ImageInputPrice = raw.ImageInputPrice
		out.ImageOutputPrice = raw.ImageOutputPrice
		out.PerRequestPrice = raw.PerRequestPrice
		out.ReasoningEffortMultipliers = reasoningEffortMultipliersFromPricing(raw)
	}
	first := sched.Tiers[0]
	out.InputPrice = first.Input
	out.OutputPrice = first.Output
	out.CacheWritePrice = first.CacheWrite
	out.CacheWrite1hPrice = first.CacheWrite1h
	out.CacheWrite12hPrice = first.CacheWrite12h
	out.CacheReadPrice = first.CacheRead
	if len(sched.Tiers) > 1 {
		out.Intervals = plazaIntervalsFromTiers(sched.Tiers)
	}
	return out
}

func plazaIntervalsFromTiers(tiers []ContextPricingTier) []PricingInterval {
	intervals := make([]PricingInterval, 0, len(tiers))
	for i, t := range tiers {
		intervals = append(intervals, PricingInterval{
			MinTokens:          t.MinTokens,
			MaxTokens:          t.MaxTokens,
			TierLabel:          t.Label,
			InputPrice:         t.Input,
			OutputPrice:        t.Output,
			CacheWritePrice:    t.CacheWrite,
			CacheWrite1hPrice:  t.CacheWrite1h,
			CacheWrite12hPrice: t.CacheWrite12h,
			CacheReadPrice:     t.CacheRead,
			SortOrder:          i,
		})
	}
	return intervals
}

// plazaImageDisplayPricing 为图片计费模型合成展示定价，使档位价与实收口径一致：
//   - 1K/2K/4K 单价 = 分组图片价 > 渠道同档位价 > 渠道默认按次价；
//   - 8K 仅在分组图片价或渠道 8K 档位价显式配置时展示（不回落到渠道默认按次价）；
//   - 无价的档不展示；分组未配任何图片价或定价非图片模式时原样返回。
//
// 返回克隆，不修改入参（渠道定价指针指向缓存共享数据）。
func plazaImageDisplayPricing(p *ChannelModelPricing, g *Group) *ChannelModelPricing {
	if p == nil || g == nil || p.BillingMode != BillingModeImage {
		return p
	}
	if g.ImagePrice1K == nil && g.ImagePrice2K == nil && g.ImagePrice4K == nil && g.ImagePrice8K == nil {
		return p
	}
	channelExplicitTierPrice := func(label string) *float64 {
		for i := range p.Intervals {
			if p.Intervals[i].TierLabel == label && p.Intervals[i].PerRequestPrice != nil {
				return p.Intervals[i].PerRequestPrice
			}
		}
		return nil
	}
	channelTierPrice := func(label string) *float64 {
		if explicit := channelExplicitTierPrice(label); explicit != nil {
			return explicit
		}
		return p.PerRequestPrice
	}
	tiers := []struct {
		label            string
		groupPrice       *float64
		fallbackToPerReq bool
	}{
		{"1K", g.ImagePrice1K, true},
		{"2K", g.ImagePrice2K, true},
		{"4K", g.ImagePrice4K, true},
		{"8K", g.ImagePrice8K, false},
	}
	clone := *p
	clone.Intervals = make([]PricingInterval, 0, len(tiers))
	for i, t := range tiers {
		price := t.groupPrice
		if price == nil {
			if t.fallbackToPerReq {
				price = channelTierPrice(t.label)
			} else {
				price = channelExplicitTierPrice(t.label)
			}
		}
		if price == nil {
			continue
		}
		v := *price
		clone.Intervals = append(clone.Intervals, PricingInterval{
			TierLabel:       t.label,
			PerRequestPrice: &v,
			SortOrder:       i,
		})
	}
	return &clone
}

// lookupOfficialPricing 查询模型的官方参考价（与计费同源：LiteLLM → 内置兜底 → 模型策略），
// 带 memo 避免同名模型重复解析。官方阶梯按无分组、无渠道的口径查阶梯表。
// billingService 为 nil（测试场景）或查不到时返回 nil。
func (s *ModelPlazaService) lookupOfficialPricing(ctx context.Context, modelName string, memo map[string]*PlazaOfficialPricing) *PlazaOfficialPricing {
	if s.billingService == nil {
		return nil
	}
	if cached, ok := memo[modelName]; ok {
		return cached
	}
	var result *PlazaOfficialPricing
	if mp, err := s.billingService.GetModelPricing(modelName); err == nil && mp != nil {
		result = &PlazaOfficialPricing{
			InputPrice:      nonZeroPtr(mp.InputPricePerToken),
			OutputPrice:     nonZeroPtr(mp.OutputPricePerToken),
			CacheWritePrice: nonZeroPtr(mp.CacheCreationPricePerToken),
			CacheReadPrice:  nonZeroPtr(mp.CacheReadPricePerToken),
		}
		// 计费只在支持 5m/1h 分档时使用 1h 价，其余情况 1h 价对用户无意义。
		if mp.SupportsCacheBreakdown {
			result.CacheWrite1hPrice = nonZeroPtr(mp.CacheCreation1hPrice)
		}
		result.CacheWrite12hPrice = mp.CacheCreation12hPricePerToken
		if s.resolver != nil {
			sched, schedErr := s.billingService.ResolveContextPricingSchedule(ctx, s.resolver, ContextPricingScheduleInput{Model: modelName})
			if schedErr == nil && sched != nil && len(sched.Tiers) > 1 {
				result.Intervals = plazaIntervalsFromTiers(sched.Tiers)
			}
		}
		if result.InputPrice == nil && result.OutputPrice == nil && result.CacheWritePrice == nil &&
			result.CacheWrite1hPrice == nil && result.CacheWrite12hPrice == nil && result.CacheReadPrice == nil && len(result.Intervals) == 0 {
			result = nil
		}
	}
	memo[modelName] = result
	return result
}
