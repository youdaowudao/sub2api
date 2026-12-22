package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/shopspring/decimal"
)

const VideoCatalogTemporarilyUnavailable = "temporarily_unavailable"

// VideoModelSpec is the customer-facing projection shared by the two model catalogs.
type VideoModelSpec struct {
	SaleNotices        []VideoSaleNotice `json:"sale_notices,omitempty"`
	supply             string
	Presentation       *VideoModelPresentation `json:"presentation,omitempty"`
	Protocol           string                  `json:"protocol"`
	Operations         []string                `json:"operations"`
	MaxCreateBodyBytes int64                   `json:"max_create_body_bytes"`
	Combinations       []VideoModelCombination `json:"combinations"`
}

type VideoModelCombination struct {
	originalSlot         string
	Notes                map[int]string       `json:"notes,omitempty"`
	RequiredAspectRatios []string             `json:"required_aspect_ratios,omitempty"`
	UpstreamSuccess      *VideoSuccessDisplay `json:"upstream_success,omitempty"`
	Resolution           string               `json:"resolution"`
	Seconds              VideoModelSeconds    `json:"seconds"`
	References           VideoModelReferences `json:"references"`
	ReferenceVideoStatus string               `json:"reference_video_status,omitempty"`
	Price                VideoModelPrice      `json:"price"`
}

type VideoModelSeconds struct {
	Min    int   `json:"min,omitempty"`
	Max    int   `json:"max,omitempty"`
	Values []int `json:"values,omitempty"`
}

type VideoModelReferences struct {
	SingleVideoURLRequired     bool                      `json:"single_video_url_required,omitempty"`
	MaxImages                  *int                      `json:"max_images,omitempty"`
	MaxAudios                  *int                      `json:"max_audios,omitempty"`
	MaxVideos                  *int                      `json:"max_videos,omitempty"`
	MaxTotal                   *int                      `json:"max_total,omitempty"`
	MinVideos                  int                       `json:"min_videos"`
	AllowFirstFrame            *bool                     `json:"allow_first_frame,omitempty"`
	AllowLastFrame             *bool                     `json:"allow_last_frame,omitempty"`
	AllowImageBase64           *bool                     `json:"allow_image_base64,omitempty"`
	AllowAudioOnly             *bool                     `json:"allow_audio_only,omitempty"`
	RequireImageOrVideo        *bool                     `json:"require_image_or_video,omitempty"`
	ImageBase64MaxBytes        int                       `json:"image_base64_max_bytes,omitempty"`
	Base64TotalMaxBytes        int                       `json:"base64_total_max_bytes,omitempty"`
	UpstreamDurationLimits     *videoModelDurationLimits `json:"upstream_duration_limits,omitempty"`
	AllowFramesWithReferences  bool                      `json:"allow_frames_with_references,omitempty"`
	AllowLastFrameWithoutFirst bool                      `json:"allow_last_frame_without_first,omitempty"`
	CountFramesAsImages        bool                      `json:"count_frames_as_images,omitempty"`
	AllowPreviousVideo         bool                      `json:"allow_previous_video,omitempty"`
	AllowMuteVoice             bool                      `json:"allow_mute_voice,omitempty"`
}

type videoModelDurationLimits struct {
	VideoMinSeconds      *float64 `json:"video_min_seconds,omitempty"`
	VideoMaxSeconds      *float64 `json:"video_max_seconds,omitempty"`
	VideoTotalMaxSeconds *float64 `json:"video_total_max_seconds,omitempty"`
	VideoTotalLEOutput   *bool    `json:"video_total_le_output,omitempty"`
	AudioTotalMaxSeconds *float64 `json:"audio_total_max_seconds,omitempty"`
}

type VideoModelPrice struct {
	Unit                    string   `json:"unit"`
	Amount                  float64  `json:"amount"`
	ReferenceBillingMode    string   `json:"reference_billing_mode,omitempty"`
	ReferencePricePerSecond *float64 `json:"reference_price_per_second,omitempty"`
}

func VideoRelayCreateBodyLimit(cfg *config.Config) int64 {
	limit := int64(64 << 20)
	if cfg != nil {
		for _, configured := range []int64{cfg.Gateway.MaxBodySize, cfg.Server.MaxRequestBodySize} {
			if configured > 0 {
				limit = min(limit, configured)
			}
		}
	}
	return limit
}

// HasExactVideoCatalogPrice identifies a video ID without querying accounts or
// assuming that every ID matched by a wildcard belongs to video.
func HasExactVideoCatalogPrice(group *Group, model string) bool {
	if group == nil {
		return false
	}
	model = normalizeChannelPricingModelName(model)
	for _, card := range group.ModelPricing {
		for _, id := range card.Models {
			if normalizeChannelPricingModelName(id) == model && !strings.Contains(id, "*") {
				return card.BillingMode == BillingModeVideo
			}
		}
	}
	return false
}

func (s *OpenAIGatewayService) VideoCatalogEnabled(group *Group) bool {
	return s != nil && group != nil && group.ID > 0 &&
		(s.cfg == nil || s.cfg.RunMode != config.RunModeSimple) &&
		!group.IsSubscriptionType() && GroupAllowsImageGeneration(group) &&
		HasVideoRelayGroupPrice(group.Platform, group.ModelPricing)
}

func (s *OpenAIGatewayService) VideoCatalogForKey(ctx context.Context, key *APIKey) (map[string]*VideoModelSpec, error) {
	if key == nil || !s.VideoCatalogEnabled(key.Group) {
		return nil, nil
	}
	group := key.Group
	return s.videoCatalogForGroupWithRate(withVideoSuccess(ctx, false), group, func() float64 {
		if group.VideoRateIndependent {
			return resolveVideoRateMultiplier(key, group.RateMultiplier)
		}
		return s.ResolveUserGroupRateMultiplier(ctx, key.UserID, group.ID, group.RateMultiplier)
	})
}

// VideoCatalogForGroup uses the same group-level catalogue without user rate
// overrides. Administrative discovery consumes only model IDs and media flags.
func (s *OpenAIGatewayService) VideoCatalogForGroup(ctx context.Context, group *Group) (map[string]*VideoModelSpec, error) {
	if !s.VideoCatalogEnabled(group) {
		return nil, nil
	}
	return s.videoCatalogForGroupWithRate(ctx, group, func() float64 {
		if group.VideoRateIndependent {
			return max(0, group.VideoRateMultiplier)
		}
		return group.RateMultiplier
	})
}

func (s *OpenAIGatewayService) videoCatalogForGroupWithRate(ctx context.Context, group *Group, effectiveRate func() float64) (map[string]*VideoModelSpec, error) {
	loadChannel := func() (*channelLookup, error) {
		if s.channelService == nil {
			return nil, nil
		}
		cache, err := s.channelService.loadCache(ctx)
		if err != nil {
			return nil, err
		}
		if cache.loadFailed {
			return nil, errors.New("channel configuration unavailable")
		}
		return cache.lookupGroupChannel(WithResolvedTargetPlatform(ctx, PlatformOpenAI), group.ID), nil
	}
	return s.videoCatalogForGroup(ctx, group, loadChannel, effectiveRate)
}

func (s *OpenAIGatewayService) videoCatalogForGroup(
	ctx context.Context,
	group *Group,
	loadChannel func() (*channelLookup, error),
	effectiveRate func() float64,
) (map[string]*VideoModelSpec, error) {
	return s.videoCatalogForGroupWithSources(ctx, group, loadChannel, effectiveRate, nil, nil)
}

func (s *OpenAIGatewayService) videoCatalogLanes(ctx context.Context, group *Group) ([]*Account, bool, error) {
	var accounts []Account
	var fromSnapshot bool
	var err error
	switch {
	case s.schedulerSnapshot != nil:
		accounts, fromSnapshot, err = s.schedulerSnapshot.listConfiguredVideoAccounts(ctx, group.ID)
	case s.accountRepo != nil:
		accounts, err = s.accountRepo.ListModelAvailabilityCandidates(ctx, &group.ID, []string{PlatformOpenAI}, false)
	default:
		err = ErrSchedulerCacheNotReady
	}
	if err != nil {
		return nil, false, err
	}
	lanes := make([]*Account, 0, len(accounts))
	for i := range accounts {
		account := &accounts[i]
		if account.Status != StatusActive || !account.Schedulable || !account.matchesSchedulingGroup(&group.ID) || (group.RequirePrivacySet && !account.IsPrivacySet()) || !account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityVideos) {
			continue
		}
		if _, _, err := s.videoRelayRouteConfig(account); err == nil {
			lanes = append(lanes, account)
		}
	}
	return lanes, fromSnapshot, nil
}

func (s *OpenAIGatewayService) videoCatalogForGroupWithSources(
	ctx context.Context, group *Group, loadChannel func() (*channelLookup, error),
	effectiveRate func() float64, collect func(string, *Account, string), diag *videoCatalogDiagnostics,
	laneFilters ...func(context.Context, []*Account) ([]*Account, error),
) (map[string]*VideoModelSpec, error) {
	if !s.VideoCatalogEnabled(group) && (diag == nil || !diag.checkMissingOnly) {
		return nil, nil
	}
	lanes, fromSnapshot, err := s.videoCatalogLanes(ctx, group)
	if err != nil {
		return nil, err
	}
	if len(lanes) > 0 && len(laneFilters) > 0 && laneFilters[0] != nil {
		lanes, err = laneFilters[0](ctx, lanes)
		if err != nil {
			return nil, err
		}
	}
	if diag != nil {
		diag.lanes = lanes
	}
	if len(lanes) == 0 {
		return nil, nil
	}
	lookup, err := loadChannel()
	if err != nil {
		return nil, err
	}

	if diag != nil {
		diag.lookup = lookup
		if diag.checkMissingOnly {
			return nil, nil
		}
	}
	var result map[string]*VideoModelSpec
	modelIDs := videoCatalogModelIDs(group, lanes, lookup)
	getRate := sync.OnceValue(effectiveRate)
	manage, showSuccess := ctx.Value(videoSuccessCatalogKey{}).(bool)
	snapshot := s.settingService.videoSuccessSnapshot()
	if showSuccess || diag != nil && diag.statsMatches != nil {
		snapshot = s.videoSuccessRequestSnapshot(ctx)
	}
	var statsMatches map[string]VideoStatsMatch
	if diag != nil && diag.statsMatches != nil {
		statsMatches = diag.statsMatches
		now := time.Now()
		for host, result := range snapshot.sites {
			if result.reason == "" && now.Before(result.expires) {
				statsMatches[host] = VideoStatsMatch{CollectedAt: result.at}
			}
		}
	}

	for _, model := range slices.Sorted(maps.Keys(modelIDs)) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if (diag != nil && diag.allowed != nil && !diag.allowed[model]) || group.VideoPaused(model) || !group.ModelAllowlist.Allows(model) {
			continue
		}
		card := matchGroupModelPricingForRelay(group, model, true)
		if card == nil || card.BillingMode != BillingModeVideo {
			continue
		}
		manual := group.VideoPresentation[model].Success
		var supply *videoSuccessSupply
		if showSuccess && (manage || snapshot.feed != nil || len(snapshot.sites) > 0 || (!snapshot.unavailable && manual != nil)) {
			supply = &videoSuccessSupply{snapshot: fromSnapshot, collectStats: len(snapshot.sites) > 0}
		}
		var combinations []VideoModelCombination
		if diag == nil && supply == nil {
			combinations = videoCatalogCombinations(group.ID, model, card, lanes, lookup, getRate, collect)
		} else {
			combinations = videoCatalogCombinationsWithDiag(group.ID, model, card, lanes, lookup, getRate, collect, videoRelayDynamicBillingAvailable, diag, supply)
		}
		entry := group.VideoPresentation[model]
		pauses := group.specPauses(model)
		if len(pauses) > 0 && diag != nil && len(combinations) > 0 {
			if diag.beforePause == nil {
				diag.beforePause = map[string][]VideoModelCombination{}
			}
			diag.beforePause[model] = combinations
		}
		notices := pauses.notices(combinations)
		combinations = pauses.filter(combinations)
		if len(combinations) == 0 {
			continue
		}
		if len(entry.SlotNotes) > 0 {
			for _, slot := range videoOfficialSlots(combinations) {
				if note := entry.SlotNotes[slot.Key]; note != "" {
					c := &combinations[slot.CombinationIndex]
					if c.Notes == nil {
						c.Notes = map[int]string{}
					}
					c.Notes[slot.Seconds] = note
				}
			}
		}
		if result == nil {
			result = make(map[string]*VideoModelSpec)
		}
		result[model] = &VideoModelSpec{SaleNotices: notices,
			Protocol:           "openai_video_relay",
			Operations:         []string{"create", "status", "download", "list"},
			MaxCreateBodyBytes: VideoRelayCreateBodyLimit(s.cfg),
			Combinations:       combinations,
			Presentation:       videoCatalogPresentation(group, model),
		}
		if supply != nil {
			id := supply.id(group.ID, model)
			if id != "" {
				if manage {
					result[model].supply = id
				}
				feed, fallback := snapshot.records(id, manual)
				now := time.Now()
				applyBuiltinVideoStats(combinations, supply.statsSegments, snapshot.sites, now, statsMatches)
				applyVideoSuccess(combinations, feed, now, "feed")
				applyVideoSuccess(combinations, fallback, now, "manual")
				if !manage && !snapshot.config.ShowCounts {
					hideVideoSuccessCounts(combinations)
				}
			}
		}
	}
	return result, nil
}

func videoCatalogModelIDs(group *Group, accounts []*Account, lookup *channelLookup) map[string]struct{} {
	ids := make(map[string]struct{})
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !strings.Contains(id, "*") && utf8.RuneCountInString(id) <= 100 {
			ids[id] = struct{}{}
		}
	}
	for _, card := range group.ModelPricing {
		if card.BillingMode == BillingModeVideo {
			for _, model := range card.Models {
				add(model)
			}
		}
	}
	if group.ModelAllowlist.Enabled {
		for _, model := range group.ModelAllowlist.Models {
			add(model)
		}
	}
	if lookup != nil {
		for id := range lookup.channel.ModelMapping[PlatformOpenAI] {
			add(id)
		}
		for _, model := range lookup.channel.SupportedModels() {
			if model.Platform == PlatformOpenAI {
				add(model.Name)
			}
		}
	}
	for _, account := range accounts {
		for id := range account.GetModelMapping() {
			add(id)
		}
	}
	return ids
}

type videoCatalogSegment struct {
	row      VideoModelCombination
	bounds   videoRelaySecondsRange
	account  int
	discrete bool
}

func videoCatalogCombinations(
	groupID int64, model string, card *ChannelModelPricing, accounts []*Account, lookup *channelLookup,
	getRate func() float64, collect func(string, *Account, string),
) []VideoModelCombination {
	return videoCatalogCombinationsWithDynamic(groupID, model, card, accounts, lookup, getRate, collect, videoRelayDynamicBillingAvailable)
}
func videoCatalogCombinationsWithDynamic(
	groupID int64, model string, card *ChannelModelPricing, accounts []*Account, lookup *channelLookup,
	getRate func() float64, collect func(string, *Account, string), dynamicAvailable bool,
) []VideoModelCombination {
	return videoCatalogCombinationsWithDiag(groupID, model, card, accounts, lookup, getRate, collect, dynamicAvailable, nil, nil)
}

func videoCatalogCombinationsWithDiag(
	groupID int64, model string, card *ChannelModelPricing, accounts []*Account, lookup *channelLookup,
	getRate func() float64, collect func(string, *Account, string), dynamicAvailable bool, diag *videoCatalogDiagnostics, supply *videoSuccessSupply,
) []VideoModelCombination {
	var md videoCatalogModelDiag
	if diag != nil {
		md.routes = map[int]string{}
		md.bases = map[int]string{}
	}
	mapped := model
	if lookup != nil {
		mapped = resolveMapping(lookup, groupID, model).MappedModel
	}
	var segments []videoCatalogSegment
	for index, account := range accounts {
		if !supportsOpenAIRequestModel(account, mapped, false) {
			continue
		}
		base := strings.TrimSpace(account.GetMappedModel(mapped))
		if base == "" || utf8.RuneCountInString(base) > 100 {
			continue
		}
		settings, ok := account.VideoRelaySettingsForModel(base)
		if !ok {
			if diag != nil {
				md.invalid = true
				md.routes[index] = base
			}
			continue
		}
		if diag != nil {
			md.routes[index] = base
		}
		start := len(segments)
		limits := effectiveVideoRelayUpstreamLimits(account, base)
		upstream := videoCatalogUpstreamLimits(limits)
		var dynamicCosts []VideoRelayPriceRule
		var evidence *videoRelayEvidenceProjection
		if dynamicAvailable {
			dynamicCosts, _ = account.videoRelayDynamicCostRules(base)
			if len(dynamicCosts) > 0 {
				evidence = account.readVideoRelayEvidenceProjection()
			}
		}
		for _, resolution := range settings.Resolutions {
			var resolutionRules []VideoRelayPriceRule
			for _, rule := range card.VideoRules {
				if rule.Resolution == "" || rule.Resolution == resolution {
					resolutionRules = append(resolutionRules, rule)
				}
			}
			for _, withVideo := range []bool{false, true} {
				if !videoRelayReferenceConditionPossible(settings, resolution, withVideo) {
					continue
				}
				references := videoCatalogReferenceSpec(settings, resolution, withVideo, upstream)
				// Both boundaries matter for the ordinary row's reference status.
				var ranges []videoRelaySecondsRange
				if withVideo {
					ranges = videoCatalogDynamicRanges(settings, resolutionRules, dynamicCosts, resolution)
				} else {
					ranges = videoRelaySegments(settings, resolutionRules, nil)
				}
				for _, bounds := range ranges {
					final := VideoRelayModelForSeconds(base, settings.ModelsBySeconds, bounds.min)
					if !videoRelayPermitted(lookup, groupID, model, mapped, base, final) {
						if diag != nil {
							md.blocked++
						}
						continue
					}
					if diag != nil {
						md.passed++
					}
					rule := videoRelaySellingRule(card, resolution, bounds.min, withVideo)
					if rule == nil {
						continue
					}
					dynamic := rule.ReferenceBillingMode != ""
					segmentReferences := references
					if dynamic && references.AllowPreviousVideo {
						// The ordinary reference-video price lane remains valid,
						// but continuation is only offered on fixed-price lanes.
						fixedLimits := settings.referenceLimits()
						fixedLimits.AllowPreviousVideo = false
						ordinary := settings
						ordinary.ReferenceLimits = &fixedLimits
						segmentReferences = videoCatalogReferenceSpec(ordinary, resolution, withVideo, upstream)
					}
					maxN := min(settings.referenceLimits().MaxVideos, settings.referenceLimits().MaxTotal)
					if dynamic {
						if !dynamicAvailable {
							continue
						}
						if evidence.hash(final, resolution) == "" {
							continue
						}
						if _, err := quoteVideoRelayDynamic(rule, MatchVideoRelayPriceRule(dynamicCosts, resolution, bounds.min, true), limits, bounds.min, maxN, 1); err != nil {
							continue
						}
					}
					multiplier := getRate()
					end := 0
					if dynamic {
						allows := func(sec int) bool {
							_, err := quoteVideoRelayDynamic(rule, MatchVideoRelayPriceRule(dynamicCosts, resolution, sec, true), limits, sec, maxN, multiplier)
							return err == nil
						}
						end = videoCatalogAllowedEnd(bounds, allows)
					} else {
						end = videoCatalogPricedEnd(rule, bounds, multiplier, card.VideoRules != nil)
					}
					if end < bounds.min {
						continue
					}
					unit := "per_item"
					if rule.Unit == VideoRelayPricePerSecond {
						unit = "per_output_second"
					}
					actual, _ := decimal.NewFromFloat(*rule.Price).Mul(decimal.NewFromFloat(multiplier)).Float64()
					if !videoRelayFiniteNonnegative(actual) {
						continue
					}
					segment := videoCatalogSegment{
						row: VideoModelCombination{
							Resolution: resolution, References: segmentReferences,
							Price: VideoModelPrice{Unit: unit, Amount: actual},
						},
						bounds: videoRelaySecondsRange{bounds.min, end}, account: index,
						discrete: len(settings.AllowedSeconds) > 0,
					}
					switch settings.referenceFormat() {
					case VideoRelayReferenceFitH3:
						segment.row.RequiredAspectRatios = []string{"16:9", "9:16"}
					case VideoRelayReferenceSingleVideoURL:
						segment.row.References.SingleVideoURLRequired = true
					}
					if dynamic {
						ref, _ := decimal.NewFromFloat(*rule.ReferencePrice).Mul(decimal.NewFromFloat(multiplier)).Float64()
						if !videoRelayFiniteNonnegative(ref) {
							continue
						}
						segment.row.Price.ReferenceBillingMode = rule.ReferenceBillingMode
						segment.row.Price.ReferencePricePerSecond = &ref
					}
					if !withVideo {
						segment.row.ReferenceVideoStatus = videoCatalogReferenceVideoStatus(settings, resolution, bounds.min, card)
					}
					segments = append(segments, segment)
				}
			}
		}
		if diag != nil && len(segments) > start {
			md.bases[index] = base
		}
		if supply != nil && len(segments) > start {
			supply.add(account, base, settings, segments[start:])
		}
		if collect != nil && len(segments) > start {
			collect(model, account, base)
		}
	}
	if diag != nil {
		md.segments = segments
		if diag.models == nil {
			diag.models = map[string]videoCatalogModelDiag{}
		}
		diag.models[model] = md
	}
	return videoCatalogRows(segments)
}

// Fixed rows keep their original segmentation. Only a dynamic sale requires
// extra boundaries for the matched reference cost and its exact/wildcard tier.
func videoCatalogDynamicRanges(settings OpenAIVideoRelaySettings, sales, costs []VideoRelayPriceRule, res string) []videoRelaySecondsRange {
	original := videoRelaySegmentsForReference(settings, sales, nil, true)
	if len(costs) == 0 {
		return original
	}
	var applicable []VideoRelayPriceRule
	for _, r := range costs {
		if r.HasReferenceVideo && (r.Resolution == "" || r.Resolution == res) {
			applicable = append(applicable, r)
		}
	}
	if len(applicable) == 0 {
		return original
	}
	split := videoRelaySegmentsForReference(settings, sales, applicable, true)
	var out []videoRelaySecondsRange
	for _, r := range original {
		sale := MatchVideoRelayPriceRule(sales, res, r.min, true)
		if sale == nil || sale.ReferenceBillingMode == "" {
			out = append(out, r)
			continue
		}
		for _, part := range split {
			if part.max < r.min {
				continue
			}
			if part.min > r.max {
				break
			}
			out = append(out, videoRelaySecondsRange{max(r.min, part.min), min(r.max, part.max)})
		}
	}
	return out
}

func videoCatalogPricedEnd(rule *VideoRelayPriceRule, bounds videoRelaySecondsRange, rate float64, explicitRule bool) int {
	if !videoRelayFiniteNonnegative(rate) {
		return 0
	}
	allows := func(seconds int) bool {
		if explicitRule {
			_, _, err := rule.Amount(seconds, rate)
			return err == nil
		}
		// Keep legacy billing's float operations and verify that both amounts
		// fit the same usage-log columns as relay-specific price rules.
		total := *rule.Price * float64(seconds)
		actual := total * rate
		if total <= 0 || !videoRelayFiniteNonnegative(total) || !videoRelayFiniteNonnegative(actual) {
			return false
		}
		_, _, totalErr := videoRelaySQLAmount(decimal.NewFromFloat(total))
		_, _, actualErr := videoRelaySQLAmount(decimal.NewFromFloat(QuantizeUsageBillingAmount(actual)))
		return totalErr == nil && actualErr == nil
	}
	return videoCatalogAllowedEnd(bounds, allows)
}

func videoCatalogAllowedEnd(bounds videoRelaySecondsRange, allows func(int) bool) int {
	if !allows(bounds.min) {
		return 0
	}
	if allows(bounds.max) {
		return bounds.max
	}
	return bounds.min + sort.Search(bounds.max-bounds.min, func(i int) bool {
		return !allows(bounds.min + i + 1)
	})
}

func videoCatalogReferenceVideoStatus(settings OpenAIVideoRelaySettings, resolution string, seconds int, card *ChannelModelPricing) string {
	if videoRelayReferenceConditionPossible(settings, resolution, true) {
		if MatchVideoRelayPriceRule(card.VideoRules, resolution, seconds, true) == nil {
			return "not_open_for_group"
		}
		// The published video rows determine whether this sale is available.
		return "unknown"
	}
	if settings.ReferenceLimits != nil || settings.referenceFormat() == VideoRelayReferenceFrames {
		return "unsupported"
	}
	return "unknown"
}

func videoCatalogReferenceSpec(
	settings OpenAIVideoRelaySettings,
	resolution string,
	withVideo bool,
	upstream *videoModelDurationLimits,
) VideoModelReferences {
	limits := settings.referenceLimits()
	zero := 0
	no := false
	if !slices.Contains(limits.ReferenceResolutions, resolution) {
		return VideoModelReferences{
			MaxImages: &zero, MaxAudios: &zero, MaxVideos: &zero, MaxTotal: &zero,
			AllowFirstFrame: &no, AllowLastFrame: &no, AllowImageBase64: &no,
			AllowAudioOnly: &no, RequireImageOrVideo: &no,
			AllowMuteVoice: limits.AllowMuteVoice,
		}
	}
	if settings.ReferenceLimits == nil {
		result := VideoModelReferences{MaxImages: &limits.MaxImages, MaxTotal: &limits.MaxTotal}
		if settings.referenceFormat() == VideoRelayReferenceFrames {
			result.MaxVideos, result.MaxAudios = &zero, &zero
		}
		return result
	}
	minVideos := 0
	if withVideo {
		minVideos = 1
	} else {
		limits.MaxVideos = 0
	}
	maxImages := min(limits.MaxImages, limits.MaxTotal-minVideos)
	maxAudios := min(limits.MaxAudios, limits.MaxTotal-minVideos)
	maxVideos := min(limits.MaxVideos, limits.MaxTotal)
	first := !withVideo && limits.AllowFirstFrame
	last := !withVideo && limits.AllowLastFrame
	previous := false
	if settings.referenceFormat() == VideoRelayReferenceArrays {
		first = ValidateVideoRelayReferences(VideoRelayReferenceSummary{Videos: minVideos, FirstFrame: true}, settings, resolution) == nil
		last = ValidateVideoRelayReferences(VideoRelayReferenceSummary{Videos: minVideos, FirstFrame: !limits.AllowLastFrameWithoutFirst, LastFrame: true}, settings, resolution) == nil
		previous = limits.AllowPreviousVideo && ValidateVideoRelayReferences(VideoRelayReferenceSummary{Videos: minVideos, PreviousVideo: true}, settings, resolution) == nil
	}
	framesWithReferences := false
	framesWithAudio := false
	if limits.AllowFramesWithReferences && (first || last) {
		frame := VideoRelayReferenceSummary{Videos: minVideos, FirstFrame: first, LastFrame: !first && last}
		if withVideo {
			framesWithReferences = true
		} else {
			withImage, withAudio, withPrevious := frame, frame, frame
			withImage.Images = 1
			withAudio.Audios = 1
			withPrevious.PreviousVideo = true
			framesWithAudio = ValidateVideoRelayReferences(withAudio, settings, resolution) == nil
			framesWithReferences = framesWithAudio || ValidateVideoRelayReferences(withImage, settings, resolution) == nil ||
				ValidateVideoRelayReferences(withPrevious, settings, resolution) == nil
		}
	}
	if !withVideo && !limits.AllowAudioOnly {
		if maxImages == 0 && !previous && !framesWithAudio {
			maxAudios = 0
		} else {
			maxAudios = min(maxAudios, limits.MaxTotal-1)
		}
	}
	frameCount := 0
	if first || last {
		frameCount = 1
	}
	if first && last && ValidateVideoRelayReferences(VideoRelayReferenceSummary{Videos: minVideos, FirstFrame: true, LastFrame: true}, settings, resolution) == nil {
		frameCount = 2
	}
	ordinaryTotal := maxImages + maxAudios + maxVideos
	if previous {
		ordinaryTotal++
	}
	maxTotal := max(ordinaryTotal, frameCount)
	if framesWithReferences {
		// Frames always use the global image capacity, and can also use the
		// model's shared image quota. Count only simultaneously usable slots.
		imagesWithFrames := min(limits.MaxImages, videoRelayMaxImages-frameCount)
		if limits.CountFramesAsImages {
			imagesWithFrames = min(limits.MaxImages-frameCount, videoRelayMaxImages-frameCount)
		}
		maxTotal = max(maxTotal, ordinaryTotal-maxImages+imagesWithFrames+frameCount)
	}
	maxTotal = min(limits.MaxTotal, maxTotal)
	base64 := limits.AllowImageBase64 && (maxImages > 0 || first || last)
	audioOnly := !withVideo && maxAudios > 0 && limits.AllowAudioOnly
	requireVisual := limits.RequireImageOrVideo

	result := VideoModelReferences{
		MaxImages: &maxImages, MaxAudios: &maxAudios, MaxVideos: &maxVideos, MaxTotal: &maxTotal,
		MinVideos: minVideos, AllowFirstFrame: &first, AllowLastFrame: &last,
		AllowImageBase64: &base64, AllowAudioOnly: &audioOnly, RequireImageOrVideo: &requireVisual,
		AllowFramesWithReferences:  framesWithReferences,
		AllowLastFrameWithoutFirst: limits.AllowLastFrameWithoutFirst && last,
		CountFramesAsImages:        limits.CountFramesAsImages && (first || last),
		AllowPreviousVideo:         previous, AllowMuteVoice: limits.AllowMuteVoice,
	}
	if base64 {
		result.ImageBase64MaxBytes = limits.ImageBase64MaxBytes
		result.Base64TotalMaxBytes = limits.Base64TotalMaxBytes
	}
	if upstream != nil {
		public := *upstream
		if !withVideo {
			public.VideoMinSeconds, public.VideoMaxSeconds, public.VideoTotalMaxSeconds, public.VideoTotalLEOutput = nil, nil, nil, nil
		}
		if maxAudios == 0 {
			public.AudioTotalMaxSeconds = nil
		}
		if public != (videoModelDurationLimits{}) {
			result.UpstreamDurationLimits = &public
		}
	}
	return result
}

func videoCatalogUpstreamLimits(limits *videoRelayReferenceUpstreamLimits) *videoModelDurationLimits {
	if limits == nil {
		return nil
	}
	return &videoModelDurationLimits{
		VideoMinSeconds: limits.VideoMinSeconds, VideoMaxSeconds: limits.VideoMaxSeconds,
		VideoTotalMaxSeconds: limits.VideoTotalMaxSeconds, VideoTotalLEOutput: limits.VideoTotalLEOutput,
		AudioTotalMaxSeconds: limits.AudioTotalMaxSeconds,
	}
}
func effectiveVideoRelayUpstreamLimits(account *Account, base string) *videoRelayReferenceUpstreamLimits {
	raw, ok := videoRelayObject(account.Credentials[OpenAIVideoRelayCredentialsKey])
	if !ok {
		return nil
	}
	override, ok := videoRelayOverride(raw, base)
	if !ok {
		return nil
	}
	value, exists := override["reference_upstream_limits"]
	if !exists {
		value, exists = raw["reference_upstream_limits"]
	}
	if !exists {
		return nil
	}
	limits, err := normalizeVideoRelayReferenceUpstreamLimits(value)
	if err != nil {
		return nil
	}
	return limits
}

// videoCatalogRows splits ordinary ranges wherever a published reference-video
// sale starts or stops, then removes exact duplicates without combining lanes.
func videoCatalogRows(segments []videoCatalogSegment) []VideoModelCombination {
	open := make(map[string][]videoRelaySecondsRange)
	for _, segment := range segments {
		if segment.row.References.MinVideos > 0 {
			open[segment.row.Resolution] = append(open[segment.row.Resolution], segment.bounds)
		}
	}
	for resolution, ranges := range open {
		slices.SortFunc(ranges, func(a, b videoRelaySecondsRange) int { return cmp.Compare(a.min, b.min) })
		merged := ranges[:0]
		for _, bounds := range ranges {
			if len(merged) > 0 && bounds.min <= merged[len(merged)-1].max+1 {
				merged[len(merged)-1].max = max(merged[len(merged)-1].max, bounds.max)
			} else {
				merged = append(merged, bounds)
			}
		}
		open[resolution] = merged
	}

	type discreteKey struct {
		account int
		payload string
	}
	discrete := make(map[discreteKey]int)
	var rows []VideoModelCombination
	add := func(segment videoCatalogSegment, minSeconds, maxSeconds int, withVideoOpen bool) {
		row := segment.row
		if withVideoOpen {
			row.ReferenceVideoStatus = ""
		}
		if !segment.discrete {
			row.Seconds = VideoModelSeconds{Min: minSeconds, Max: maxSeconds}
		} else {
			payload, _ := json.Marshal(row)
			key := discreteKey{segment.account, string(payload)}
			if index, found := discrete[key]; found {
				rows[index].Seconds.Values = append(rows[index].Seconds.Values, minSeconds)
				return
			}
			discrete[key] = len(rows)
			row.Seconds.Values = []int{minSeconds}
		}
		rows = append(rows, row)
	}
	for _, segment := range segments {
		start, end := segment.bounds.min, segment.bounds.max
		if segment.row.References.MinVideos > 0 {
			add(segment, start, end, true)
			continue
		}
		for _, bounds := range open[segment.row.Resolution] {
			if bounds.max < start {
				continue
			}
			if bounds.min > end {
				break
			}
			if start < bounds.min {
				add(segment, start, bounds.min-1, false)
			}
			add(segment, max(start, bounds.min), min(end, bounds.max), true)
			start = bounds.max + 1
			if start > end {
				break
			}
		}
		if start <= end {
			add(segment, start, end, false)
		}
	}
	type sortedRow struct {
		row     VideoModelCombination
		payload string
		start   int
	}
	seen := make(map[string]struct{})
	sorted := make([]sortedRow, 0, len(rows))
	for _, row := range rows {
		if len(row.Seconds.Values) != 0 {
			slices.Sort(row.Seconds.Values)
			row.Seconds.Values = slices.Compact(row.Seconds.Values)
		}
		raw, _ := json.Marshal(row)
		key := string(raw)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		start := row.Seconds.Min
		if len(row.Seconds.Values) != 0 {
			start = row.Seconds.Values[0]
		}
		sorted = append(sorted, sortedRow{row, key, start})
	}
	slices.SortFunc(sorted, func(a, b sortedRow) int {
		return cmp.Or(cmp.Compare(a.row.Resolution, b.row.Resolution), cmp.Compare(a.start, b.start),
			cmp.Compare(a.row.References.MinVideos, b.row.References.MinVideos), cmp.Compare(a.payload, b.payload))
	})
	out := make([]VideoModelCombination, 0, len(sorted))
	for _, entry := range sorted {
		out = append(out, entry.row)
	}
	return out
}
