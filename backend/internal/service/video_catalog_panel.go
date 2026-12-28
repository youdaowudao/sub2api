package service

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const VideoCatalogPriceAccessRequired = "price_access_required"

type VideoCatalogGroupRef struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	SortOrder int    `json:"sort_order"`
}
type VideoCatalogModel struct {
	Supply              string                 `json:"supply,omitempty"`
	SuccessScopes       []string               `json:"success_scopes,omitempty"`
	ID                  string                 `json:"id"`
	Video               *VideoModelSpec        `json:"video"`
	Source              *VideoCatalogSource    `json:"source,omitempty"`
	OfficialContexts    []VideoOfficialContext `json:"official_contexts,omitempty"`
	OfficialSlots       []VideoOfficialSlot    `json:"official_slots,omitempty"`
	OfficialComparisons []VideoOfficialOffer   `json:"official_comparisons,omitempty"`
}
type VideoCatalogSource struct {
	PriceCardIndex int                   `json:"price_card_index"`
	Accounts       []VideoSettingsSource `json:"accounts"`
}
type VideoCatalogGroup struct {
	VideoCatalogGroupRef
	Models       []VideoCatalogModel `json:"models"`
	VideoCatalog string              `json:"video_catalog,omitempty"`
}
type AdminVideoCatalogGroup struct {
	StatsMatches        map[string]VideoStatsMatch         `json:"stats_matches,omitempty"`
	ShowCountsToUsers   bool                               `json:"show_counts_to_users,omitempty"`
	PausedModels        []VideoCatalogModel                `json:"paused_models,omitempty"`
	BeforePause         map[string][]VideoModelCombination `json:"before_pause,omitempty"`
	MissingPriceChecked bool                               `json:"missing_price_checked,omitempty"`
	PresentationInvalid bool                               `json:"presentation_invalid,omitempty"`
	VideoCatalogGroup
	UpdatedAt                 time.Time                         `json:"updated_at"`
	RateMultiplier            float64                           `json:"rate_multiplier"`
	VideoRateIndependent      bool                              `json:"video_rate_independent"`
	Enabled                   bool                              `json:"enabled"`
	PriceCards                []ChannelModelPricing             `json:"price_cards"`
	Presentation              map[string]VideoModelPresentation `json:"presentation"`
	PriceWarningMarginPercent int                               `json:"price_warning_margin_percent"`
	CostUnavailable           bool                              `json:"cost_unavailable,omitempty"`
	ModelCosts                map[string]VideoCatalogModelCost  `json:"model_costs"`
	Issues                    []VideoCatalogIssue               `json:"issues"`
}
type AdminVideoCatalog struct {
	Groups   []VideoCatalogGroupRef  `json:"groups"`
	Selected *AdminVideoCatalogGroup `json:"selected"`
}
type VideoRepairAccounts struct {
	Accounts []VideoSettingsSource `json:"accounts"`
	HasMore  bool                  `json:"has_more"`
}

type videoCatalogGroupReader interface {
	ListVideoCatalogGroups(context.Context, bool) ([]Group, error)
}
type videoRepairAccountReader interface {
	ListVideoRepairAccounts(context.Context, int64, int, int) ([]Account, error)
}

func (s *ModelPlazaService) videoPanelAvailable() error {
	if s == nil || s.videoGateway == nil {
		return infraerrors.ServiceUnavailable("VIDEO_CATALOG_UNAVAILABLE", "视频规格暂不可用")
	}
	if s.videoGateway.cfg != nil && s.videoGateway.cfg.RunMode == config.RunModeSimple {
		return infraerrors.Forbidden("VIDEO_CATALOG_UNAVAILABLE", "当前运行模式不支持视频规格")
	}
	return nil
}
func (s *ModelPlazaService) videoPanelGroups(ctx context.Context, admin bool) ([]Group, error) {
	if err := s.videoPanelAvailable(); err != nil {
		return nil, err
	}
	if admin && adminaccess.AccountRestrictedFromContext(ctx) != nil && !adminaccess.VideoOperator(ctx) {
		return nil, infraerrors.Forbidden("VIDEO_CATALOG_FORBIDDEN", "无权查看管理规格")
	}
	reader, ok := s.groupRepo.(videoCatalogGroupReader)
	if !ok {
		return nil, infraerrors.ServiceUnavailable("VIDEO_CATALOG_UNAVAILABLE", "视频规格暂不可用")
	}
	groups, err := reader.ListVideoCatalogGroups(ctx, admin)
	if err != nil {
		return groups, err
	}
	groups = slices.DeleteFunc(groups, func(g Group) bool {
		return !VideoRelayGroup(g.Platform, g.ModelPricing)
	})
	if !admin || adminaccess.GlobalVideo(ctx) || (adminaccess.StandardAccountPrincipal(ctx) == nil && !adminaccess.VideoOperator(ctx)) {
		return groups, nil
	}
	return slices.DeleteFunc(groups, func(g Group) bool {
		return !videoCatalogGroupAllowed(ctx, g.ID)
	}), nil
}
func videoGroupRef(g *Group) VideoCatalogGroupRef {
	return VideoCatalogGroupRef{ID: g.ID, Name: g.Name, Status: g.Status, SortOrder: g.SortOrder}
}
func videoPresentationRank(v *VideoModelSpec) int {
	if v != nil && v.Presentation != nil && v.Presentation.Rank > 0 {
		return v.Presentation.Rank
	}
	return int(^uint(0) >> 1)
}
func sortedVideoCatalogModels(videos map[string]*VideoModelSpec) []VideoCatalogModel {
	out := make([]VideoCatalogModel, 0, len(videos))
	for _, id := range slices.Sorted(maps.Keys(videos)) {
		out = append(out, VideoCatalogModel{ID: id, Video: videos[id]})
	}
	slices.SortStableFunc(out, func(a, b VideoCatalogModel) int {
		ar, br := videoPresentationRank(a.Video), videoPresentationRank(b.Video)
		if ar < br {
			return -1
		}
		if ar > br {
			return 1
		}
		return 0
	})
	return out
}
func (s *ModelPlazaService) videoPanelChannelLoader(ctx context.Context) func(int64) (*channelLookup, error) {
	load := sync.OnceValues(func() (*channelCache, error) {
		if s.videoGateway.channelService == nil {
			return nil, nil
		}
		c, err := s.videoGateway.channelService.loadCache(ctx)
		if err != nil {
			return nil, err
		}
		if c.loadFailed {
			return nil, errors.New("channel configuration unavailable")
		}
		return c, nil
	})
	return func(id int64) (*channelLookup, error) {
		c, err := load()
		if err != nil || c == nil {
			return nil, err
		}
		return c.lookupGroupChannel(WithResolvedTargetPlatform(ctx, PlatformOpenAI), id), nil
	}
}
func (s *ModelPlazaService) UserVideoCatalog(ctx context.Context, keyService *APIKeyService, user *User) ([]VideoCatalogGroup, error) {
	groups, err := s.videoPanelGroups(ctx, false)
	if err != nil {
		return nil, err
	}
	var allowed map[int64]struct{}
	var rates map[int64]float64
	restrict := true
	if user.IsEnterpriseMember() {
		allowed, rates, err = keyService.MemberGroupPrices(ctx, user.ID, user.EnterpriseID)
	} else {
		var visibility GroupVisibility
		visibility, err = keyService.GetUserGroupVisibilityFromAuth(ctx, user.ID, user.AllowedGroups, user.RestrictPublicGroups)
		allowed, restrict = visibility.Allowed, visibility.Restricted
	}
	if err != nil {
		return nil, err
	}
	out := make([]VideoCatalogGroup, 0, len(groups))
	var candidates []*Group
	needRate := false
	for i := range groups {
		g := &groups[i]
		_, permitted := allowed[g.ID]
		if (!permitted && (restrict || g.IsExclusive)) || !s.videoGateway.VideoCatalogEnabled(g) {
			continue
		}
		candidates = append(candidates, g)
		needRate = needRate || !g.VideoRateIndependent
	}
	if needRate && !user.IsEnterpriseMember() {
		rates, err = keyService.GetUserGroupRates(ctx, user.ID)
		if err != nil {
			return nil, err
		}
	}
	load := s.videoPanelChannelLoader(ctx)
	for _, g := range candidates {
		row := VideoCatalogGroup{VideoCatalogGroupRef: videoGroupRef(g), Models: []VideoCatalogModel{}}
		videos, err := s.videoGateway.videoCatalogForGroup(withVideoSuccess(ctx, false), g, func() (*channelLookup, error) { return load(g.ID) }, func() float64 {
			rate := g.RateMultiplier
			if userRate, ok := rates[g.ID]; ok {
				rate = userRate
			}
			return resolveVideoRateMultiplier(&APIKey{Group: g}, rate)
		})
		if err != nil {
			row.VideoCatalog = VideoCatalogTemporarilyUnavailable
		} else {
			row.Models = sortedVideoCatalogModels(videos)
			for i := range row.Models {
				model := &row.Models[i]
				model.OfficialContexts = videoOfficialContexts(model.Video.Combinations, g.VideoPresentation[model.ID].OfficialComparisons)
				model.OfficialComparisons = videoOfficialOffers(model.Video.Combinations, g.VideoPresentation[model.ID].OfficialComparisons)
			}
		}
		out = append(out, row)
	}
	return out, nil
}
func (s *ModelPlazaService) AdminVideoCatalog(ctx context.Context, id int64, includeStats ...bool) (AdminVideoCatalog, error) {
	groups, err := s.videoPanelGroups(ctx, true)
	if err != nil {
		return AdminVideoCatalog{}, err
	}
	out := AdminVideoCatalog{Groups: make([]VideoCatalogGroupRef, 0, len(groups))}
	var g *Group
	for i := range groups {
		out.Groups = append(out.Groups, videoGroupRef(&groups[i]))
		if (id == 0 && i == 0) || groups[i].ID == id {
			g = &groups[i]
		}
	}
	if g == nil {
		if id != 0 {
			return out, ErrGroupNotFound
		}
		return out, nil
	}
	principal := adminaccess.StandardAccountPrincipal(ctx)
	operator := adminaccess.RestrictedFromContext(ctx)
	if operator != nil && operator.Policy.VideoFullFor(g.ID) {
		principal = nil
	}
	if principal != nil && !principal.Policy.AllowsGroupConfig("groups.pricing.read", g.ID, g.Platform) {
		out.Selected = &AdminVideoCatalogGroup{VideoCatalogGroup: VideoCatalogGroup{VideoCatalogGroupRef: videoGroupRef(g), Models: []VideoCatalogModel{}, VideoCatalog: VideoCatalogPriceAccessRequired}, UpdatedAt: g.UpdatedAt}
		return out, nil
	}
	rate := resolveVideoRateMultiplier(&APIKey{Group: g}, g.RateMultiplier)
	canMaintainOfficial := operator == nil || operator.Policy.VideoFullFor(g.ID)
	presentation := g.VideoPresentation
	if !canMaintainOfficial {
		presentation = projectVideoPresentation(presentation, false)
	}
	selected := &AdminVideoCatalogGroup{
		VideoCatalogGroup: VideoCatalogGroup{VideoCatalogGroupRef: videoGroupRef(g), Models: []VideoCatalogModel{}},
		UpdatedAt:         g.UpdatedAt, RateMultiplier: rate, VideoRateIndependent: g.VideoRateIndependent,
		Enabled: g.IsActive() && s.videoGateway.VideoCatalogEnabled(g), Presentation: presentation,
		PriceCards: []ChannelModelPricing{}, ModelCosts: map[string]VideoCatalogModelCost{}, Issues: []VideoCatalogIssue{}, PriceWarningMarginPercent: 50,
	}
	out.Selected = selected
	selected.ShowCountsToUsers = s.videoGateway.settingService.videoSuccessSnapshot().config.ShowCounts
	selected.PresentationInvalid = canMaintainOfficial && g.VideoPresentationInvalid
	for _, card := range g.ModelPricing {
		if card.BillingMode == BillingModeVideo {
			selected.PriceCards = append(selected.PriceCards, card)
		}
	}
	if !selected.Enabled {
		if !canMaintainOfficial || !canCheckMissingVideoPrice(g) {
			return out, nil
		}
		selected.MissingPriceChecked = true
	}
	diag := &videoCatalogDiagnostics{checkMissingOnly: selected.MissingPriceChecked}
	if len(includeStats) > 0 && includeStats[0] && selected.Enabled && (operator == nil || adminaccess.GlobalVideo(ctx)) {
		diag.statsMatches = make(map[string]VideoStatsMatch)
	}
	sources := map[string][]VideoSettingsSource{}
	safeAccounts := map[int64]VideoSettingsSource{}
	var preloaded *videoCatalogCostInputs
	var filter func(context.Context, []*Account) ([]*Account, error)
	if principal != nil {
		filter = func(ctx context.Context, lanes []*Account) ([]*Account, error) {
			repo, ok := s.groupRepo.(VideoRelayComparisonRepository)
			if !ok {
				return nil, ErrGroupNotFound
			}
			ids := make([]int64, len(lanes))
			for i, a := range lanes {
				ids[i] = a.ID
			}
			groups, accounts, err := repo.LoadVideoRelayComparison(ctx, nil, ids)
			if err != nil {
				return nil, err
			}
			preloaded = &videoCatalogCostInputs{groups: groups, accounts: accounts}
			current := make(map[int64]VideoRelayQuoteAccount, len(accounts))
			for _, a := range accounts {
				current[a.ID] = a
			}
			visible := make([]*Account, 0, len(lanes))
			for _, a := range lanes {
				q, found := current[a.ID]
				if !found || q.Type != a.Type || q.Platform != a.Platform || !slices.Contains(q.GroupIDs, g.ID) {
					continue
				}
				resource := adminaccess.Account{ID: q.ID, Type: q.Type, Platform: q.Platform, GroupIDs: q.GroupIDs}
				if !principal.Policy.AllowsGroup(adminaccess.AccountFullPermission, resource, g.ID) {
					continue
				}
				clone := *a
				clone.GroupIDs = []int64{g.ID}
				clone.Groups = []*Group{g}
				clone.AccountGroups = nil
				visible = append(visible, &clone)
			}
			return visible, nil
		}
	}
	load := s.videoPanelChannelLoader(ctx)
	videos, err := s.videoGateway.videoCatalogForGroupWithSources(withVideoSuccess(ctx, canMaintainOfficial), g, func() (*channelLookup, error) { return load(g.ID) }, func() float64 { return rate }, func(model string, a *Account, base string) {
		source, ok := safeAccounts[a.ID]
		if !ok {
			source = videoSourceForGroup(ctx, a, s.videoGateway.cfg, g.ID)
			safeAccounts[a.ID] = source
		}
		source.BaseModel = base
		sources[model] = append(sources[model], source)
	}, diag, filter)
	if err != nil {
		selected.VideoCatalog = VideoCatalogTemporarilyUnavailable
		return out, nil
	}
	selected.Models = sortedVideoCatalogModels(videos)
	selected.StatsMatches = diag.statsMatches
	// Keep the same maintenance and cost inputs as before filtering by tier.
	// Paused models never become members of the public or on-sale list.
	activeCount := len(selected.Models)
	if canMaintainOfficial {
		selected.BeforePause = diag.beforePause
		for id, rows := range diag.beforePause {
			if videos[id] == nil && len(rows) > 0 {
				selected.Models = append(selected.Models, VideoCatalogModel{ID: id, Video: &VideoModelSpec{Combinations: rows, Presentation: videoCatalogPresentation(g, id)}})
			}
		}
	}
	for i := range selected.Models {
		m := &selected.Models[i]
		if canMaintainOfficial {
			m.Supply = m.Video.supply
			for _, c := range m.Video.Combinations {
				m.SuccessScopes = append(m.SuccessScopes, videoSuccessScope(c))
			}
			m.OfficialSlots = videoOfficialSlots(m.Video.Combinations)
			m.OfficialComparisons = videoOfficialOffers(m.Video.Combinations, g.VideoPresentation[m.ID].OfficialComparisons)
			m.OfficialContexts = videoOfficialContexts(m.Video.Combinations, g.VideoPresentation[m.ID].OfficialComparisons)
		}
		card := matchGroupModelPricingForRelay(g, m.ID, true)
		m.Source = &VideoCatalogSource{PriceCardIndex: -1, Accounts: sources[m.ID]}
		for j := range selected.PriceCards {
			if card != nil && reflect.DeepEqual(*card, selected.PriceCards[j].Clone()) {
				m.Source.PriceCardIndex = j
				break
			}
		}
	}
	selected.Issues = videoCatalogIssues(g, selected.PriceCards, selected.Models, diag)
	if selected.MissingPriceChecked {
		return out, nil
	}
	for i := range selected.Issues {
		issue := &selected.Issues[i]
		if issue.Kind == "missing_price" {
			continue
		}
		for _, line := range issue.Lines {
			source, ok := safeAccounts[line.AccountID]
			if !ok {
				for _, a := range diag.lanes {
					if a.ID == line.AccountID {
						source = videoSourceForGroup(ctx, a, s.videoGateway.cfg, g.ID)
						safeAccounts[a.ID] = source
						break
					}
				}
			}
			source.BaseModel = line.BaseModel
			issue.Sources = append(issue.Sources, source)
		}
	}
	s.videoCatalogAdminCosts(ctx, g, selected, diag, preloaded)
	selected.PausedModels = selected.Models[activeCount:]
	selected.Models = selected.Models[:activeCount]
	return out, nil
}
func (s *ModelPlazaService) ListVideoRepairAccounts(ctx context.Context, groupID int64, page, pageSize int) (VideoRepairAccounts, error) {
	if err := s.videoPanelAvailable(); err != nil {
		return VideoRepairAccounts{}, err
	}
	if adminaccess.AccountRestrictedFromContext(ctx) != nil && !adminaccess.VideoOperator(ctx) {
		return VideoRepairAccounts{}, infraerrors.Forbidden("VIDEO_CATALOG_FORBIDDEN", "无权查看管理规格")
	}
	reader, ok := s.videoGateway.accountRepo.(videoRepairAccountReader)
	if !ok {
		return VideoRepairAccounts{}, infraerrors.ServiceUnavailable("VIDEO_CATALOG_UNAVAILABLE", "视频账号选择暂不可用")
	}
	if groupID <= 0 || page < 1 || pageSize < 1 || pageSize > 100 || page > 100000 {
		return VideoRepairAccounts{}, infraerrors.BadRequest("VIDEO_CATALOG_INVALID", "分组或分页参数无效")
	}
	if !videoCatalogGroupAllowed(ctx, groupID) {
		return VideoRepairAccounts{}, ErrGroupNotFound
	}
	accounts, err := reader.ListVideoRepairAccounts(ctx, groupID, pageSize+1, (page-1)*pageSize)
	if err != nil {
		return VideoRepairAccounts{}, err
	}
	out := VideoRepairAccounts{HasMore: len(accounts) > pageSize, Accounts: []VideoSettingsSource{}}
	for i := 0; i < min(pageSize, len(accounts)); i++ {
		out.Accounts = append(out.Accounts, videoSourceForGroup(ctx, &accounts[i], s.videoGateway.cfg, groupID))
	}
	return out, nil
}

func videoCatalogGroupAllowed(ctx context.Context, id int64) bool {
	p := adminaccess.RestrictedFromContext(ctx)
	return p == nil || p.Policy.VideoFullFor(id) || adminaccess.StandardAccountPrincipal(ctx) != nil && StandardAccountGroupFilter(ctx, id, PlatformOpenAI, AccountTypeAPIKey) == nil
}
