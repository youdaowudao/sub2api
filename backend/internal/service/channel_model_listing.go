package service

import (
	"context"
	"slices"
	"strings"
)

// ChannelModelFilter 按渠道的调度前规则筛选公开模型，nil 表示不限制。
type ChannelModelFilter func(string) bool

// FilterIDs 保留公开别名和原顺序，不修改共享目录切片。
func (f ChannelModelFilter) FilterIDs(ids []string) []string {
	if f == nil {
		return ids
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if f(id) {
			out = append(out, id)
		}
	}
	return out
}

// ChannelModelFilter 只用于客户端目录，在分组筛选和默认模型补全后执行。
// 不改变账号模型缓存和管理端的映射候选项。
func (s *GatewayService) ChannelModelFilter(ctx context.Context, groupID *int64) ChannelModelFilter {
	return s.channelModelFilterForEndpoint(ctx, groupID, "")
}

// CodexChannelModelFilter 按 Codex Responses 端点作用域筛选公开模型目录。
func (s *GatewayService) CodexChannelModelFilter(ctx context.Context, groupID *int64) ChannelModelFilter {
	return s.channelModelFilterForEndpoint(ctx, groupID, CompositeRouteEndpointResponses)
}

func (s *GatewayService) channelModelFilterForEndpoint(ctx context.Context, groupID *int64, endpoint string) ChannelModelFilter {
	_, filter := s.PrepareChannelModelListing(ctx, groupID, endpoint)
	return filter
}

// PrepareChannelModelListing loads restricted composite configuration once for
// the directory request, sharing it with its route and Codex metadata builders.
func (s *GatewayService) PrepareChannelModelListing(ctx context.Context, groupID *int64, endpoint string) (context.Context, ChannelModelFilter) {
	if s == nil || groupID == nil || s.channelService == nil {
		return ctx, nil
	}
	lk := s.channelService.lookupListingChannel(ctx, *groupID)
	if lk == nil {
		return ctx, nil
	}
	if lk.platform == PlatformComposite {
		if channelListingSnapshotForGroup(ctx, *groupID) == nil {
			snapshot := s.loadChannelListingSnapshot(ctx, *groupID)
			ctx = context.WithValue(ctx, channelListingSnapshotKey{}, snapshot)
		}
		return ctx, s.compositeChannelModelFilter(ctx, lk, *groupID, endpoint)
	}
	return ctx, func(id string) bool {
		return allowsChannelListingModel(lk, *groupID, lk.platform, id)
	}
}

func (s *ChannelService) modelListingFilter(ctx context.Context, groupID int64) ChannelModelFilter {
	lk := s.lookupListingChannel(ctx, groupID)
	if lk == nil {
		return nil
	}
	return func(id string) bool {
		return allowsChannelListingModel(lk, groupID, lk.platform, id)
	}
}

func (s *ChannelService) lookupListingChannel(ctx context.Context, groupID int64) *channelLookup {
	if s == nil {
		return nil
	}
	lk, err := s.lookupGroupChannel(ctx, groupID)
	if err != nil || lk == nil || !lk.channel.RestrictModels {
		return nil
	}
	// upstream 计费依赖选中账号的映射，与调度前检查一致，留到逐账号调度时判断。
	if lk.channel.BillingModelSource == BillingModelSourceUpstream {
		return nil
	}
	return lk
}

func allowsChannelListingModel(lk *channelLookup, groupID int64, platform, id string) bool {
	if platform == PlatformAnthropic {
		id = normalizeClaudeCodeLongContextModel(id)
	}
	mapping := resolveMappingForPlatform(lk, groupID, platform, id)
	billed := billingModelForRestriction(mapping.BillingModelSource, id, mapping.MappedModel)
	return billed == "" || !checkRestrictedForPlatform(lk, groupID, platform, billed)
}

// channelListingSnapshot is scoped to one restricted composite directory request.
// The existing route listing and Codex metadata builders can reuse the same
// configuration rows without querying the database again.
type channelListingSnapshot struct {
	groupID        int64
	routes         []CompositeModelRoute
	routesLoaded   bool
	accounts       []Account
	accountsLoaded bool
}

type channelListingSnapshotKey struct{}

func channelListingSnapshotForGroup(ctx context.Context, groupID int64) *channelListingSnapshot {
	snapshot, _ := ctx.Value(channelListingSnapshotKey{}).(*channelListingSnapshot)
	if snapshot != nil && snapshot.groupID == groupID {
		return snapshot
	}
	return nil
}

func (s *GatewayService) loadChannelListingSnapshot(ctx context.Context, groupID int64) *channelListingSnapshot {
	snapshot := &channelListingSnapshot{groupID: groupID, routesLoaded: true, accountsLoaded: true}
	if s.compositeResolver != nil && s.compositeResolver.repo != nil {
		rawRoutes, err := s.compositeResolver.repo.ListByGroup(ctx, groupID, false)
		snapshot.routesLoaded = err == nil
		if err == nil {
			for _, route := range rawRoutes {
				if route.Enabled {
					snapshot.routes = append(snapshot.routes, route)
				}
			}
		}
	}
	if s.accountRepo != nil {
		accounts, err := s.accountRepo.ListModelAvailabilityCandidates(ctx, &groupID, compositeOwnershipQueryPlatforms(), false)
		snapshot.accountsLoaded = err == nil
		if err == nil {
			snapshot.accounts = accounts
		}
	}
	return snapshot
}

func listCompositeRoutesForDirectory(ctx context.Context, repo CompositeModelRouteRepository, groupID int64) ([]CompositeModelRoute, error) {
	if snapshot := channelListingSnapshotForGroup(ctx, groupID); snapshot != nil && snapshot.routesLoaded {
		return snapshot.routes, nil
	}
	return repo.ListByGroup(ctx, groupID, false)
}

// compositeChannelModelFilter 对齐 composite 分组调度前的路由解析与平台作用域检查：
// 1. 显式路由按目标平台与改写后的 UpstreamModel 检查渠道映射及定价；
// 2. 账号归属与多平台候选池按实际声明平台隔离检查（任一候选平台放行即保留），防止跨平台映射遮蔽或定价漏放；
// 3. 未声明的模型回退内置平台探测器，在其对应平台作用域内校验。
func (s *GatewayService) compositeChannelModelFilter(
	ctx context.Context,
	lk *channelLookup,
	groupID int64,
	endpoint string,
) ChannelModelFilter {
	snapshot := channelListingSnapshotForGroup(ctx, groupID)
	if snapshot == nil {
		snapshot = s.loadChannelListingSnapshot(ctx, groupID)
	}
	return compositeListingFilter(lk, groupID, endpoint, snapshot)
}

func compositeListingFilter(lk *channelLookup, groupID int64, endpoint string, snapshot *channelListingSnapshot) ChannelModelFilter {
	enabledRoutes, routesLoaded := snapshot.routes, snapshot.routesLoaded
	accounts, accountsLoaded := snapshot.accounts, snapshot.accountsLoaded

	normalizedEndpoint := ""
	if strings.TrimSpace(endpoint) != "" {
		normalizedEndpoint = normalizeCompositeRouteEndpoint(endpoint)
	}

	return func(id string) bool {
		id = strings.TrimSpace(id)
		if id == "" {
			return false
		}

		if normalizedEndpoint != "" {
			if routesLoaded {
				if route, ok := matchCompositeRoute(enabledRoutes, id, normalizedEndpoint); ok {
					return allowsCompositeRouteTarget(lk, groupID, route, id)
				}
			}
			allowed, resolved := allowsCompositeNonRouteModel(lk, groupID, accounts, accountsLoaded, id, false)
			if !resolved && !routesLoaded {
				return true
			}
			return allowed
		}

		if routesLoaded {
			hasAnyRoute, specificEndpoints := matchingCompositeRouteEndpoints(enabledRoutes, id)
			if hasAnyRoute || len(specificEndpoints) > 0 {
				if hasAnyRoute {
					if route, ok := matchCompositeRoute(enabledRoutes, id, CompositeRouteEndpointAny); ok &&
						allowsCompositeRouteTarget(lk, groupID, route, id) {
						return true
					}
				}
				for _, ep := range specificEndpoints {
					if route, ok := matchCompositeRoute(enabledRoutes, id, ep); ok &&
						allowsCompositeRouteTarget(lk, groupID, route, id) {
						return true
					}
				}
				if hasAnyRoute {
					return false
				}
				allowed, _ := allowsCompositeNonRouteModel(lk, groupID, accounts, accountsLoaded, id, true)
				return allowed
			}
		}

		allowed, resolved := allowsCompositeNonRouteModel(lk, groupID, accounts, accountsLoaded, id, false)
		if !resolved && !routesLoaded {
			return true
		}
		return allowed
	}
}

func matchingCompositeRouteEndpoints(routes []CompositeModelRoute, model string) (bool, []string) {
	hasAny := false
	var specific []string
	for _, route := range routes {
		publicModel := strings.TrimSpace(route.PublicModel)
		if publicModel == "" {
			continue
		}
		matched := false
		switch normalizeCompositeRouteMatchType(route.MatchType) {
		case CompositeRouteMatchPrefix:
			matched = strings.HasPrefix(model, publicModel)
		case CompositeRouteMatchExact:
			matched = model == publicModel
		}
		if !matched {
			continue
		}
		ep := normalizeCompositeRouteEndpoint(route.Endpoint)
		if ep == CompositeRouteEndpointAny {
			hasAny = true
			continue
		}
		if !slices.Contains(specific, ep) {
			specific = append(specific, ep)
		}
	}
	return hasAny, specific
}

func allowsCompositeRouteTarget(lk *channelLookup, groupID int64, route CompositeModelRoute, publicModel string) bool {
	upstreamModel := strings.TrimSpace(route.UpstreamModel)
	if upstreamModel == "" {
		upstreamModel = publicModel
	}
	targetPlatform := strings.TrimSpace(route.TargetPlatform)
	if isConcreteRequestPlatform(targetPlatform) {
		return allowsChannelListingModel(lk, groupID, targetPlatform, upstreamModel)
	}
	if detected, ok := DetectModelPlatform(upstreamModel); ok {
		return allowsChannelListingModel(lk, groupID, detected, upstreamModel)
	}
	return allowsChannelListingModel(lk, groupID, PlatformComposite, upstreamModel)
}

func allowsCompositeNonRouteModel(
	lk *channelLookup,
	groupID int64,
	accounts []Account,
	accountsLoaded bool,
	id string,
	requireServable bool,
) (allowed bool, resolved bool) {
	if !accountsLoaded {
		if detected, ok := DetectModelPlatform(id); ok {
			return allowsChannelListingModel(lk, groupID, detected, id), true
		}
		return true, false
	}

	claimed := compositeAccountClaimPlatforms(accounts, id)
	if len(claimed) > 0 {
		for _, platform := range claimed {
			if allowsChannelListingModel(lk, groupID, platform, id) {
				return true, true
			}
		}
		return false, true
	}

	detected, ok := DetectModelPlatform(id)
	if !ok {
		return false, false
	}
	if requireServable && !compositeHasFallbackDetectorAccount(accounts, detected, id) {
		return false, true
	}
	return allowsChannelListingModel(lk, groupID, detected, id), true
}

func compositeAccountClaimPlatforms(accounts []Account, model string) []string {
	var strong []string
	var wildcard []string
	for i := range accounts {
		account := &accounts[i]
		platform := strings.TrimSpace(account.Platform)
		if !isConcreteRequestPlatform(platform) {
			continue
		}
		switch CompositeAccountClaimStrength(account, model) {
		case CompositeClaimExplicit:
			if !slices.Contains(strong, platform) {
				strong = append(strong, platform)
			}
		case CompositeClaimWildcard:
			if !slices.Contains(wildcard, platform) {
				wildcard = append(wildcard, platform)
			}
		}
	}
	if len(strong) > 0 {
		return normalizeCompositeCandidatePlatforms(strong)
	}
	return normalizeCompositeCandidatePlatforms(wildcard)
}

func compositeHasFallbackDetectorAccount(accounts []Account, detectedPlatform, model string) bool {
	if len(accounts) == 0 {
		return true
	}
	if detectedPlatform != PlatformAnthropic && detectedPlatform != PlatformGemini {
		return false
	}
	for i := range accounts {
		account := &accounts[i]
		if account.Platform == PlatformAntigravity && account.IsMixedSchedulingEnabled() && account.IsModelSupported(model) {
			return true
		}
	}
	return false
}
