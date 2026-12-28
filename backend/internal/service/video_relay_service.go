package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"math"
	"net/http"
	"net/http/httptrace"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/gin-gonic/gin"
)

const (
	videoRelayNotSentMessage     = "The video request was not sent. The frozen amount was returned. 本次视频请求未发出，冻结金额已退回。"
	videoRelayRejectedMessage    = "The video request was rejected. The frozen amount was returned. 视频请求被拒绝，冻结金额已退回。"
	videoRelayFailedMessage      = "Video generation failed. The frozen amount was returned. 视频生成失败，冻结金额已退回。"
	videoRelayUnconfirmedMessage = "The video request could not be confirmed. The frozen amount was returned. 无法确认本次提交是否成功，冻结金额已退回。"
	videoRelayDownloadMessage    = "Video content is temporarily unavailable. Retry the download later. 视频暂时取不到，请稍后重试下载。"
	videoRelayResponseLimit      = 1024 * 1024
)

// VideoResolutionPriceMissingMessage is shared by the two video submission paths.
const relayReferenceVideoPriceMissingMessage = "No price is configured for this resolution and duration with a reference video. 本分组没有为带参考视频的这个分辨率和时长配置价格。本次未提交、未扣费。"

const relayRulePriceMissingMessage = "No price is configured for this resolution and duration. Choose a priced combination. 本分组没有为这个分辨率和时长配置价格，请更换规格后重试。本次未提交、未扣费。"

const VideoResolutionPriceMissingMessage = "This model has no video price for the requested resolution. 这个模型还没有配置该分辨率的视频价格，本次未扣费。"

type VideoRelayService struct {
	ops              *AsyncTaskErrorRecorder
	repo             VideoRelayRepository
	gateway          *OpenAIGatewayService
	keys             *APIKeyService
	queueWake        chan struct{}
	inlineBusy       atomic.Bool
	inlineCleanupAt  atomic.Int64
	storage          *ImageStorageSettingService
	storageWake      chan struct{}
	storageDownloads videoStorageDownloadLimiter
}

func VideoRelayFailureMessage(reason string) string {
	switch reason {
	case VideoRelayNotSent:
		return videoRelayNotSentMessage
	case VideoRelayUpstreamRejected:
		return videoRelayRejectedMessage
	case VideoRelayUnconfirmed:
		return videoRelayUnconfirmedMessage
	case VideoRelayTrackingExpired:
		return "Video tracking expired. The frozen amount was returned. Submit a new request if you still need the video. 等待超时，冻结金额已退回；如仍需要，请重新提交。"
	case VideoRelayAccountDeleted:
		return "The video route was removed. The frozen amount was returned. Submit a new request if you still need the video. 视频线路已移除，冻结金额已退回；如仍需要，请重新提交。"
	default:
		return videoRelayFailedMessage
	}
}

func NewVideoRelayService(repo VideoRelayRepository, gateway *OpenAIGatewayService, keys *APIKeyService) *VideoRelayService {
	return &VideoRelayService{repo: repo, gateway: gateway, keys: keys, queueWake: make(chan struct{}, 2)}
}

// ProvideVideoRelayService keeps the original constructor available to
// fixtures and non-storage callers, and attaches storage only in production.
func ProvideVideoRelayService(repo VideoRelayRepository, gateway *OpenAIGatewayService, keys *APIKeyService, storage *ImageStorageSettingService) *VideoRelayService {
	return ProvideVideoRelayServiceWithOps(repo, gateway, keys, storage, nil)
}

func ProvideVideoRelayServiceWithOps(repo VideoRelayRepository, gateway *OpenAIGatewayService, keys *APIKeyService, storage *ImageStorageSettingService, ops *AsyncTaskErrorRecorder) *VideoRelayService {
	s := NewVideoRelayService(repo, gateway, keys)
	s.ops = ops
	s.storage = storage
	s.storageWake = make(chan struct{}, 1)
	return s
}

func (s *VideoRelayService) CheckSubmitMode(key *APIKey) *VideoRelayError {
	if key == nil || key.Group == nil || key.Group.IsSubscriptionType() {
		return &VideoRelayError{Status: http.StatusForbidden, Code: "permission_error", Message: "Video generation requires a balance-billed group. 视频生成只支持按余额计费的分组。"}
	}
	if s.gateway.cfg != nil && s.gateway.cfg.RunMode == config.RunModeSimple {
		return &VideoRelayError{Status: http.StatusForbidden, Code: "permission_error", Message: "Video generation requires standard billing mode. 视频生成只支持标准计费模式。"}
	}
	return nil
}

func (s *OpenAIGatewayService) videoRelayMultiplier(ctx context.Context, key *APIKey) float64 {
	group := key.Group
	multiplier := resolveVideoRateMultiplier(key, group.RateMultiplier)
	if key.PartnerSiteID == 0 && !group.VideoRateIndependent {
		multiplier = s.ResolveUserGroupRateMultiplier(ctx, key.RateUserID(), group.ID, group.RateMultiplier)
	}
	return multiplier
}

func (s *OpenAIGatewayService) videoRelayPrice(ctx context.Context, key *APIKey, model string, seconds int, resolution string, resolved *ResolvedPricing, reference ...bool) (*CostBreakdown, float64, *VideoRelayError) {
	missing := invalidVideoRelayRequest(VideoResolutionPriceMissingMessage)
	hasReferenceVideo := len(reference) > 0 && reference[0]
	if hasReferenceVideo && (resolved.channelPricing == nil || resolved.channelPricing.VideoRules == nil) {
		return nil, 0, invalidVideoRelayRequest(relayReferenceVideoPriceMissingMessage)
	}
	group := key.Group
	multiplier := s.videoRelayMultiplier(ctx, key)
	if resolved.channelPricing != nil && resolved.channelPricing.VideoRules != nil {
		rule := MatchVideoRelayPriceRule(resolved.channelPricing.VideoRules, resolution, seconds, hasReferenceVideo)
		if rule == nil {
			message := relayRulePriceMissingMessage
			if hasReferenceVideo {
				message = relayReferenceVideoPriceMissingMessage
			}
			return nil, 0, invalidVideoRelayRequest(message)
		}
		total, actual, err := rule.Amount(seconds, multiplier)
		if err != nil {
			return nil, 0, &VideoRelayError{Status: http.StatusServiceUnavailable, Code: "billing_error", Message: "The video pricing configuration is invalid. This request was not submitted or charged. 视频计费配置异常，本次未提交、未扣费。"}
		}
		return &CostBreakdown{TotalCost: total, ActualCost: actual}, multiplier, nil
	}
	cost, err := s.billingService.CalculateCostUnified(CostInput{
		Ctx: ctx, Model: model, GroupID: &group.ID, Group: group, UsageUnits: float64(seconds), SizeTier: resolution,
		RateMultiplier: multiplier, Resolver: s.resolver, Resolved: resolved,
	})
	if err != nil || cost.TotalCost <= 0 || math.IsNaN(cost.TotalCost) || math.IsInf(cost.TotalCost, 0) ||
		math.IsNaN(cost.ActualCost) || math.IsInf(cost.ActualCost, 0) || cost.ActualCost < 0 {
		return nil, 0, missing
	}
	cost.ActualCost = QuantizeUsageBillingAmount(cost.ActualCost)
	return cost, multiplier, nil
}

func (s *VideoRelayService) selectRoute(ctx context.Context, key *APIKey, input VideoRelayRequest, admissions ...func(*VideoRelayTask, string) (*VideoRelayTask, *VideoRelayError, bool)) (*videoRelayRoute, *VideoRelayTask, func(), *VideoRelayError) {
	var admit func(*VideoRelayTask, string) (*VideoRelayTask, *VideoRelayError, bool)
	if len(admissions) > 0 {
		admit = admissions[0]
	}
	if key.Group.VideoPaused(input.Model) {
		return nil, nil, nil, VideoPausedError()
	}
	resolved, err := s.gateway.resolveRelayGroupVideoPricing(key.Group, input.Model)
	if err != nil {
		return nil, nil, nil, videoRelayBillingUnavailable()
	}
	if resolved == nil {
		message := "The model does not exist or is not available for video in this group. Copy the model name from /v1/models. 模型不存在，或本分组没有开放这个视频模型，请从 /v1/models 复制模型名。"
		for _, r := range input.Model {
			if r >= '\uFF01' && r <= '\uFF5E' {
				message += " The model name contains full-width characters. Check the parentheses and slashes. 模型名里有全角字符，请检查括号、斜杠是否为半角。"
				break
			}
		}
		return nil, nil, nil, invalidVideoRelayRequest(message)
	}
	summary, referenceError := input.referencesSummary()
	if referenceError != nil {
		return nil, nil, nil, referenceError
	}
	if summary.HasReferenceVideo() {
		if resolved.channelPricing == nil || !slices.ContainsFunc(resolved.channelPricing.VideoRules, func(rule VideoRelayPriceRule) bool { return rule.HasReferenceVideo }) {
			return nil, nil, nil, invalidVideoRelayRequest(relayReferenceVideoPriceMissingMessage)
		}
	}
	ctx = WithOpenAIProfitControlSuppressed(ctx)
	mapping := ChannelMappingResult{MappedModel: input.Model}
	var lookup *channelLookup
	if s.gateway.channelService != nil && key.GroupID != nil {
		lookup, err = s.gateway.channelService.lookupGroupChannel(ctx, *key.GroupID)
		if err != nil {
			return nil, nil, nil, videoRelayBillingUnavailable()
		}
		if lookup != nil {
			mapping = resolveMapping(lookup, *key.GroupID, input.Model)
		}
	}
	specs := &videoRelaySelectionSpecs{pauses: key.Group.specPauses(input.Model), seconds: input.Seconds, resolution: input.Resolution, aspectRatio: input.AspectRatio, pricing: resolved.channelPricing, resolved: resolved, groupID: key.Group.ID, references: summary, dynamicEnabled: videoRelayDynamicBillingAvailable}
	ctx = context.WithValue(ctx, videoRelayChannelModelKey{}, videoRelayChannelModel{
		bindOnly:  true,
		requested: input.Model,
		mapping:   mapping,
		lookup:    lookup,
		specs:     specs,
	})
	excluded := make(map[int64]struct{})
	rejectedQueues := make(map[string]struct{})
	for {
		selection, _, err := s.gateway.SelectAccountWithSchedulerForCapability(WithoutRunningScope(ctx), key.GroupID, "", "", mapping.MappedModel,
			excluded, OpenAIUpstreamTransportHTTPSSE, OpenAIEndpointCapabilityVideos, false, false, false)
		if err != nil || selection == nil || selection.Account == nil {
			priced, unpriced := specs.priceAvailability()
			referenceFailure := specs.referenceFailure()
			availabilityUncertain := specs.availabilityUncertain.Load()
			if (err == nil || errors.Is(err, ErrNoAvailableAccounts)) && len(rejectedQueues) == 0 && !priced && !specs.dependencyError.Load() && !availabilityUncertain {
				if specs.dynamicUnavailable.Load() {
					return nil, nil, nil, videoRelayDynamicUnavailable()
				}
				// A route that cannot accept the materials is not an alternative to a paused tier.
				if specs.paused.Load() && !unpriced {
					return nil, nil, nil, &VideoRelayError{Status: http.StatusForbidden, Code: "permission_error", Message: "该规格已暂停销售，本次未提交、未扣费，请选择其他在售规格"}
				}
				if unpriced {
					message := VideoResolutionPriceMissingMessage
					if specs.pricing != nil && specs.pricing.VideoRules != nil {
						message = relayRulePriceMissingMessage
					}
					if summary.HasReferenceVideo() {
						message = relayReferenceVideoPriceMissingMessage
					}
					return nil, nil, nil, invalidVideoRelayRequest(message)
				}
				if referenceFailure != nil {
					if referenceFailure.Status == http.StatusBadRequest && specs.hasOptions() {
						// These options were checked as complete, priced
						// combinations for the very same reference summary.
						message := strings.TrimSuffix(referenceFailure.Message, " This request was not submitted or charged. 本次未提交、未扣费。")
						return nil, nil, nil, invalidVideoRelayRequest(message + " " + specs.mismatchMessage())
					}
					return nil, nil, nil, referenceFailure
				}
				if specs.mismatch.Load() {
					return nil, nil, nil, invalidVideoRelayRequest(specs.mismatchMessage())
				}
			}
			return nil, nil, nil, &VideoRelayError{Status: http.StatusServiceUnavailable, Code: "upstream_error", Message: "No video route is available. Try again later. 暂时没有可用的视频线路，请稍后重试。本次未扣费。"}
		}
		account := selection.Account
		excluded[account.ID] = struct{}{}
		release := selection.ReleaseFunc
		if !selection.videoRelayBound {
			releaseVideoRelaySlot(release)
			return nil, nil, nil, videoRelayBillingUnavailable()
		}
		mapped := strings.TrimSpace(account.GetMappedModel(mapping.MappedModel))
		settings, validSettings := account.VideoRelaySettingsForModel(mapped)
		if !validSettings || !account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityVideos) {
			specs.forgetPrice(account.ID)
			releaseVideoRelaySlot(release)
			continue
		}
		seconds, resolution, allowed := settings.resolve(input)
		if !allowed {
			specs.forgetPrice(account.ID)
			specs.mismatch.Store(true)
			specs.collectOptions(settings, mapping.MappedModel, input.Model, mapped, lookup)
			releaseVideoRelaySlot(release)
			continue
		}
		if mapped == "" || utf8.RuneCountInString(mapped) > 100 {
			specs.forgetPrice(account.ID)
			releaseVideoRelaySlot(release)
			continue
		}
		finalModel := VideoRelayModelForSeconds(mapped, settings.ModelsBySeconds, seconds)
		if lookup != nil && lookup.channel.BillingModelSource == BillingModelSourceUpstream &&
			(checkRestricted(lookup, key.Group.ID, mapped) || finalModel != mapped && checkRestricted(lookup, key.Group.ID, finalModel)) {
			specs.forgetPrice(account.ID)
			releaseVideoRelaySlot(release)
			continue
		}
		if failure := validateVideoRelaySubmission(summary, settings, resolution, input.AspectRatio); failure != nil {
			specs.recordReferenceFailure(account.ID, failure)
			specs.collectOptions(settings, mapping.MappedModel, input.Model, mapped, lookup)
			releaseVideoRelaySlot(release)
			continue
		}
		if specs.pauses.contains(resolution, seconds, summary.HasReferenceVideo()) {
			specs.forgetPrice(account.ID)
			specs.paused.Store(true)
			releaseVideoRelaySlot(release)
			continue
		}
		if !specs.hasPrice(seconds, resolution) {
			specs.recordPrice(account.ID, false)
			releaseVideoRelaySlot(release)
			continue
		}
		specs.recordPrice(account.ID, true)
		route, err := s.gateway.videoRelayRoute(account)
		if err != nil {
			releaseVideoRelaySlot(release)
			continue
		}
		queueID := videoRelayQueueIdentity(route)
		if _, rejected := rejectedQueues[queueID]; rejected {
			continue
		}
		var cost *CostBreakdown
		var multiplier float64
		var upstreamCost *float64
		var quote *VideoRelayReservationQuote
		var snapshot []byte
		rule := specs.dynamicSale(seconds, resolution)
		if rule != nil {
			if summary.PreviousVideo {
				releaseVideoRelaySlot(release)
				return nil, nil, nil, videoRelayReferenceError("Video continuation requires fixed pricing. 视频续写仅支持固定价格规格。")
			}
			if !videoRelayDynamicBillingAvailable {
				releaseVideoRelaySlot(release)
				return nil, nil, nil, videoRelayDynamicUnavailable()
			}
			multiplier = s.gateway.videoRelayMultiplier(ctx, key)
			dq, qerr := account.quoteDynamicVideo(rule, mapped, resolution, seconds, summary.Videos, multiplier, true)
			if qerr != nil {
				releaseVideoRelaySlot(release)
				return nil, nil, nil, videoRelayDynamicConfigError()
			}
			contract, _, ready := account.videoRelayEvidenceReady(finalModel, resolution, true)
			if !ready || contract == nil {
				releaseVideoRelaySlot(release)
				return nil, nil, nil, videoRelayDynamicConfigError()
			}
			dq.Snapshot.EvidenceProfile = contract
			snapshot, qerr = videoRelayDynamicSnapshotJSON(dq)
			if qerr != nil {
				releaseVideoRelaySlot(release)
				return nil, nil, nil, videoRelayDynamicConfigError()
			}
			cost, upstreamCost, quote = &dq.Cost, &dq.UpstreamCost, dq.Reservation
		} else {
			var priceError *VideoRelayError
			cost, multiplier, priceError = s.gateway.videoRelayPrice(ctx, key, input.Model, seconds, resolution, resolved, summary.HasReferenceVideo())
			if priceError != nil {
				releaseVideoRelaySlot(release)
				return nil, nil, nil, priceError
			}
			var costErr error
			upstreamCost, costErr = account.EstimateVideoRelayAccountCost(mapped, resolution, seconds, summary.HasReferenceVideo())
			if costErr != nil {
				releaseVideoRelaySlot(release)
				return nil, nil, nil, videoRelayBillingUnavailable()
			}
			var rules []VideoRelayPriceRule
			if resolved.channelPricing != nil {
				rules = resolved.channelPricing.VideoRules
			}
			quote = videoRelayReservationQuote(cost.ActualCost, summary.HasReferenceVideo(), rules, seconds, resolution, multiplier)
		}
		// Use 128 random bits for the ID and encode them in the public task format.
		var randomID [16]byte
		if _, err := rand.Read(randomID[:]); err != nil {
			releaseVideoRelaySlot(release)
			return nil, nil, nil, videoRelayBillingUnavailable()
		}
		task := &VideoRelayTask{
			PayerID:       key.RateUserID(),
			PartnerSiteID: key.PartnerSiteID, PartnerPurchaseRate: partnerVideoPurchase(key.Group),
			TaskID: "video_" + hex.EncodeToString(randomID[:]), UserID: key.UserID, APIKeyID: key.ID, GroupID: key.Group.ID, AccountID: account.ID,
			Model: input.Model, UpstreamModel: finalModel, Seconds: seconds, Resolution: resolution,
			TotalCost: cost.TotalCost, HoldAmount: cost.ActualCost, RateMultiplier: multiplier, UpstreamCost: upstreamCost, ReservationQuote: quote, BillingSnapshotRaw: snapshot,
			SiteFingerprint: route.site, CredentialFingerprint: route.credential, RouteFingerprint: route.fingerprint,
		}
		if admit != nil {
			accepted, failure, rejected := admit(task, settings.referenceFormat())
			if rejected {
				rejectedQueues[queueID] = struct{}{}
				continue
			}
			return route, accepted, nil, failure
		}
		return route, task, release, nil
	}
}

type videoRelaySelectionSpecs struct {
	pauses                videoPauses
	paused                atomic.Bool
	seconds               int
	resolution            string
	aspectRatio           string
	mismatch              atomic.Bool
	dynamicUnavailable    atomic.Bool
	dependencyError       atomic.Bool
	availabilityUncertain atomic.Bool
	pricing               *ChannelModelPricing
	resolved              *ResolvedPricing
	candidatePrices       map[int64]bool
	references            VideoRelayReferenceSummary
	referenceFailures     map[int64]*VideoRelayError
	dbFreshAccounts       map[int64]*Account
	prices                map[videoRelayPriceKey]bool
	dynamicSales          map[videoRelayPriceKey]*VideoRelayPriceRule
	dynamicEnabled        bool
	groupID               int64
	mu                    sync.Mutex
	options               map[string][]videoRelaySecondsRange
}

// videoRelayCandidateRejection checks actual candidate defaults before slot
// acquisition and again on the existing fresh-account rechecks.
func videoRelayCandidateRejection(ctx context.Context, account *Account) string {
	selection, ok := ctx.Value(videoRelayChannelModelKey{}).(videoRelayChannelModel)
	if !ok || selection.specs == nil {
		return ""
	}
	specs := selection.specs
	base := strings.TrimSpace(account.GetMappedModel(selection.mapping.MappedModel))
	settings, valid := account.VideoRelaySettingsForModel(base)
	if !valid || base == "" || utf8.RuneCountInString(base) > 100 {
		specs.forgetPrice(account.ID)
		return "video_specs_mismatch"
	}
	seconds, resolution, allowed := settings.resolve(VideoRelayRequest{Seconds: specs.seconds, Resolution: specs.resolution})
	if !allowed {
		specs.forgetPrice(account.ID)
		specs.mismatch.Store(true)
		specs.collectOptions(settings, selection.mapping.MappedModel, selection.requested, base, selection.lookup)
		return "video_specs_mismatch"
	}
	final := VideoRelayModelForSeconds(base, settings.ModelsBySeconds, seconds)
	if !videoRelayPermitted(selection.lookup, specs.groupID, selection.requested, selection.mapping.MappedModel, base, final) {
		specs.forgetPrice(account.ID)
		return "channel_upstream_restricted"
	}
	if failure := validateVideoRelaySubmission(specs.references, settings, resolution, specs.aspectRatio); failure != nil {
		specs.recordReferenceFailure(account.ID, failure)
		specs.collectOptions(settings, selection.mapping.MappedModel, selection.requested, base, selection.lookup)
		return "video_reference_mismatch"
	}
	if specs.pauses.contains(resolution, seconds, specs.references.HasReferenceVideo()) {
		specs.forgetPrice(account.ID)
		specs.paused.Store(true)
		return "video_spec_paused"
	}
	if !specs.hasPrice(seconds, resolution) {
		specs.recordPrice(account.ID, false)
		return "video_price_missing"
	}
	if specs.references.PreviousVideo && specs.dynamicSale(seconds, resolution) != nil {
		specs.recordReferenceFailure(account.ID, videoRelayReferenceError("Video continuation requires fixed pricing. 视频续写仅支持固定价格规格。"))
		specs.collectOptions(settings, selection.mapping.MappedModel, selection.requested, base, selection.lookup)
		return "video_reference_mismatch"
	}
	if (!videoRelayIsSameDBFresh(ctx, account) || !specs.wasPriced(account.ID)) && !specs.dynamicEligible(account, base, final, seconds, resolution) {
		specs.forgetPrice(account.ID)
		specs.dynamicUnavailable.Store(true)
		return "video_dynamic_price_unavailable"
	}
	specs.recordPrice(account.ID, true)
	return ""
}

// A route excluded by an ordinary scheduling/health gate may still support
// this exact material and priced output. Reuse its already available metadata;
// do not probe or increase the scheduler budget just to distinguish 400/503.
func videoRelayRecordUnavailableCandidate(ctx context.Context, account *Account, capability OpenAIEndpointCapability, requestedModel string) {
	if capability != OpenAIEndpointCapabilityVideos || account == nil {
		return
	}
	selection, ok := ctx.Value(videoRelayChannelModelKey{}).(videoRelayChannelModel)
	if !ok || selection.specs == nil ||
		!supportsOpenAIRequestModel(account, requestedModel, false) ||
		!account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityVideos) {
		return
	}
	specs := selection.specs
	base := strings.TrimSpace(account.GetMappedModel(selection.mapping.MappedModel))
	settings, valid := account.VideoRelaySettingsForModel(base)
	if !valid || base == "" {
		return
	}
	seconds, resolution, allowed := settings.resolve(VideoRelayRequest{Seconds: specs.seconds, Resolution: specs.resolution})
	if !allowed || validateVideoRelaySubmission(specs.references, settings, resolution, specs.aspectRatio) != nil {
		return
	}
	final := VideoRelayModelForSeconds(base, settings.ModelsBySeconds, seconds)
	if videoRelayPermitted(selection.lookup, specs.groupID, selection.requested, selection.mapping.MappedModel, base, final) && !specs.pauses.contains(resolution, seconds, specs.references.HasReferenceVideo()) && specs.hasPrice(seconds, resolution) && specs.dynamicEligible(account, base, final, seconds, resolution) {
		specs.availabilityUncertain.Store(true)
	}
}

// Only a successful actual repository read may establish this provenance.
func videoRelayRecordDBFresh(ctx context.Context, account *Account) {
	if selection, ok := ctx.Value(videoRelayChannelModelKey{}).(videoRelayChannelModel); ok && selection.specs != nil {
		specs := selection.specs
		specs.mu.Lock()
		defer specs.mu.Unlock()
		if specs.dbFreshAccounts == nil {
			specs.dbFreshAccounts = make(map[int64]*Account)
		}
		specs.dbFreshAccounts[account.ID] = account
	}
}
func videoRelayIsSameDBFresh(ctx context.Context, account *Account) bool {
	if account == nil {
		return false
	}
	if selection, ok := ctx.Value(videoRelayChannelModelKey{}).(videoRelayChannelModel); ok && selection.specs != nil {
		specs := selection.specs
		specs.mu.Lock()
		defer specs.mu.Unlock()
		return specs.dbFreshAccounts[account.ID] == account
	}
	return false
}
func videoRelayForgetCandidate(ctx context.Context, id int64, dependencyError bool) {
	if selection, ok := ctx.Value(videoRelayChannelModelKey{}).(videoRelayChannelModel); ok && selection.specs != nil {
		if selection.specs.forgetPrice(id) {
			selection.specs.availabilityUncertain.Store(true)
		}
		if dependencyError {
			selection.specs.dependencyError.Store(true)
		}
	}
}

type videoRelayPriceKey struct {
	seconds    int
	resolution string
}

func (specs *videoRelaySelectionSpecs) recordPrice(id int64, priced bool) {
	specs.mu.Lock()
	defer specs.mu.Unlock()
	if specs.candidatePrices == nil {
		specs.candidatePrices = make(map[int64]bool)
	}
	specs.candidatePrices[id] = priced
	delete(specs.referenceFailures, id)
}
func (specs *videoRelaySelectionSpecs) recordReferenceFailure(id int64, failure *VideoRelayError) {
	specs.mu.Lock()
	defer specs.mu.Unlock()
	delete(specs.candidatePrices, id)
	if specs.referenceFailures == nil {
		specs.referenceFailures = make(map[int64]*VideoRelayError)
	}
	specs.referenceFailures[id] = failure
}

func (specs *videoRelaySelectionSpecs) referenceFailure() *VideoRelayError {
	specs.mu.Lock()
	defer specs.mu.Unlock()
	var failure *VideoRelayError
	allSize, mixed := true, false
	for _, f := range specs.referenceFailures {
		allSize = allSize && f.Status == http.StatusRequestEntityTooLarge
		if failure == nil {
			failure = f
			continue
		}
		mixed = mixed || failure.Status != f.Status || failure.Message != f.Message
	}
	if mixed {
		if allSize {
			return &VideoRelayError{Status: http.StatusRequestEntityTooLarge, Code: "invalid_request_error",
				Message: "The reference images exceed the supported size limits; use image links. 参考图超过可用规格大小限制，请改用图片链接。本次未提交、未扣费。"}
		}
		return videoRelayReferenceUnavailable()
	}
	return failure
}

func (specs *videoRelaySelectionSpecs) hasOptions() bool {
	specs.mu.Lock()
	defer specs.mu.Unlock()
	return len(specs.options) > 0
}

func (specs *videoRelaySelectionSpecs) forgetPrice(id int64) bool {
	specs.mu.Lock()
	defer specs.mu.Unlock()
	priced := specs.candidatePrices[id]
	delete(specs.candidatePrices, id)
	delete(specs.referenceFailures, id)
	return priced
}
func (specs *videoRelaySelectionSpecs) priceAvailability() (priced, unpriced bool) {
	specs.mu.Lock()
	defer specs.mu.Unlock()
	for _, available := range specs.candidatePrices {
		if available {
			priced = true
		} else {
			unpriced = true
		}
	}
	return
}

func (specs *videoRelaySelectionSpecs) hasPrice(seconds int, resolution string) bool {
	specs.mu.Lock()
	defer specs.mu.Unlock()
	key := videoRelayPriceKey{seconds, resolution}
	if result, known := specs.prices[key]; known {
		return result
	}
	result := specs.calculateBasePrice(seconds, resolution)
	if specs.prices == nil {
		specs.prices = make(map[videoRelayPriceKey]bool)
	}
	specs.prices[key] = result
	return result
}
func (specs *videoRelaySelectionSpecs) wasPriced(id int64) bool {
	specs.mu.Lock()
	defer specs.mu.Unlock()
	return specs.candidatePrices[id]
}
func (specs *videoRelaySelectionSpecs) dynamicSale(seconds int, resolution string) *VideoRelayPriceRule {
	if specs.pricing == nil || !specs.references.HasReferenceVideo() {
		return nil
	}
	specs.mu.Lock()
	defer specs.mu.Unlock()
	key := videoRelayPriceKey{seconds, resolution}
	if v, ok := specs.dynamicSales[key]; ok {
		return v
	}
	rule := MatchVideoRelayPriceRule(specs.pricing.VideoRules, resolution, seconds, true)
	if rule != nil && rule.ReferenceBillingMode == "" {
		rule = nil
	}
	if specs.dynamicSales == nil {
		specs.dynamicSales = make(map[videoRelayPriceKey]*VideoRelayPriceRule)
	}
	specs.dynamicSales[key] = rule
	return rule
}
func (specs *videoRelaySelectionSpecs) dynamicEligible(account *Account, base, final string, seconds int, resolution string) bool {
	rule := specs.dynamicSale(seconds, resolution)
	if rule == nil {
		return true
	}
	if !specs.dynamicEnabled || specs.references.PreviousVideo {
		return false
	}

	_, _, ready := account.videoRelayEvidenceReady(final, resolution, false)
	if !ready {
		return false
	}
	_, err := account.quoteDynamicVideo(rule, base, resolution, seconds, specs.references.Videos, 1, false)
	return err == nil
}

func (specs *videoRelaySelectionSpecs) calculateBasePrice(seconds int, resolution string) bool {
	var value float64
	if specs.pricing != nil && specs.pricing.VideoRules != nil {
		rule := MatchVideoRelayPriceRule(specs.pricing.VideoRules, resolution, seconds, specs.references.HasReferenceVideo())
		if rule == nil || rule.Price == nil {
			return false
		}
		value = *rule.Price
		if rule.Unit == VideoRelayPricePerSecond {
			value *= float64(seconds)
		} else if rule.Unit != VideoRelayPricePerItem {
			return false
		}
	} else {
		if specs.references.HasReferenceVideo() {
			return false
		}
		value = videoRelayLegacyUnitPrice(specs.resolved, resolution) * float64(seconds)
	}
	return value > 0 && videoRelayFiniteNonnegative(value)
}

func releaseVideoRelaySlot(release func()) {
	if release != nil {
		release()
	}
}

func videoRelayBillingUnavailable() *VideoRelayError {
	return &VideoRelayError{Status: http.StatusServiceUnavailable, Code: "billing_error", Message: "Video billing is temporarily unavailable. Check the video status if you have a task ID. 计费暂时不可用。如果已经拿到任务号，请查询任务状态，不要重复提交。"}
}

func (s *VideoRelayService) Submit(c *gin.Context, key *APIKey, input VideoRelayRequest) (*VideoRelayTask, *VideoRelayError) {
	if modeError := s.CheckSubmitMode(key); modeError != nil {
		return nil, modeError
	}
	ctx := c.Request.Context()
	admission, ok := ctx.Value(videoRelayAdmissionKey{}).(videoRelayAdmission)
	if !ok {
		limit := 0
		if key.User != nil {
			limit = key.User.Concurrency
		}
		var failure *VideoRelayError
		ctx, failure = PrepareVideoRelayAdmission(ctx, key, input, limit, nil)
		if failure != nil {
			return nil, failure
		}
		admission, ok = ctx.Value(videoRelayAdmissionKey{}).(videoRelayAdmission)
		if !ok {
			return nil, videoRelayBillingUnavailable()
		}
	}
	reserveCtx, releaseReserve := httputil.WithRequestBodyMemoryScope(ctx)
	defer releaseReserve()
	if err := httputil.ReserveRequestBodyMemory(reserveCtx, 2*int64(len(admission.inline))); err != nil {
		return nil, VideoRelayBufferBusyError()
	}
	_, task, _, failure := s.selectRoute(ctx, key, input, func(candidate *VideoRelayTask, format string) (*VideoRelayTask, *VideoRelayError, bool) {
		raw := admission.payload
		if format != VideoRelayReferenceArrays {
			// A different wire format requires one additional small encoded manifest.
			if err := httputil.ReserveRequestBodyMemory(reserveCtx, videoRelayPayloadLimit); err != nil {
				return nil, VideoRelayBufferBusyError(), false
			}
			defer httputil.ReleaseRequestBodyMemory(reserveCtx, videoRelayPayloadLimit)
			var encodeError *VideoRelayError
			raw, encodeError = admission.manifest.encode(format)
			if encodeError != nil {
				return nil, encodeError, false
			}
		}
		candidate.QueuedPayload, candidate.QueueUserLimit = raw, admission.concurrency
		candidate.QueuedInlinePayload = admission.inline
		writeCtx, cancel := context.WithTimeout(ctx, postUsageBillingTimeout)
		err := s.repo.Reserve(writeCtx, candidate)
		cancel()
		candidate.QueuedInlinePayload = ""
		if errors.Is(err, ErrVideoRelayInlineCapacity) {
			return nil, VideoRelayBufferBusyError(), false
		}
		if errors.Is(err, ErrVideoRelayQueueUnavailable) {
			return nil, nil, true
		}
		if err == nil || errors.Is(err, ErrVideoRelayReserveUncertain) {
			releaseVideoRelaySlot(admission.release)
		}
		if errors.Is(err, ErrVideoRelayReserveUncertain) {
			readCtx, cancelRead := context.WithTimeout(context.WithoutCancel(ctx), postUsageBillingTimeout)
			persisted, readErr := s.repo.Get(readCtx, candidate.TaskID, candidate.UserID, candidate.APIKeyID)
			cancelRead()
			s.invalidateFunds(ctx, candidate, false)
			if readErr != nil || persisted == nil {
				return nil, videoRelayUncertainAcceptance(candidate.TaskID), false
			}
			s.wakeQueue()
			return persisted, nil, false
		}
		if errors.Is(err, ErrBatchImageInsufficientBalance) || errors.Is(err, ErrEnterpriseBalanceInsufficient) {
			return nil, videoRelayBalanceFailure(candidate.ReservationQuote, err), false
		}
		if errors.Is(err, ErrEnterpriseQuotaExceeded) {
			return nil, &VideoRelayError{Status: http.StatusTooManyRequests, Code: "enterprise_quota_exceeded", Message: ErrEnterpriseQuotaExceeded.Message}, false
		}
		if err != nil {
			return nil, videoRelayBillingUnavailable(), false
		}
		s.invalidateFunds(ctx, candidate, false)
		s.wakeQueue()
		return candidate, nil, false
	})
	return task, failure
}

func (s *VideoRelayService) wakeQueue() {
	select {
	case s.queueWake <- struct{}{}:
	default:
	}
}

// sendGranted must only be invoked with the result of a confirmed durable send
// authorization. Network cancellation never creates a new authorization.
func (s *VideoRelayService) sendGrantedPrepared(ctx, submitCtx context.Context, c *gin.Context, body []byte, route *videoRelayRoute, sent *VideoRelayTask, releaseNetwork func()) (*VideoRelayTask, *VideoRelayError) {
	return s.sendGrantedRequest(ctx, submitCtx, c, route, sent, releaseNetwork, func(traceCtx context.Context) (*http.Request, error) {
		return route.submitPreparedRequest(traceCtx, body)
	})
}

func (s *VideoRelayService) sendGrantedRequest(ctx, submitCtx context.Context, c *gin.Context, route *videoRelayRoute, sent *VideoRelayTask, releaseNetwork func(), build func(context.Context) (*http.Request, error)) (*VideoRelayTask, *VideoRelayError) {
	var gotConn atomic.Bool
	traceCtx := httptrace.WithClientTrace(submitCtx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) {
		gotConn.Store(true)
	}})
	req, err := build(traceCtx)
	if err != nil || submitCtx.Err() != nil {
		releaseNetwork()
		logger.LegacyPrintf("service.video_relay", "background video %s: submission canceled or request could not be prepared before sending", sent.TaskID)
		return s.finishUnsent(ctx, sent, videoRelayNotSentMessage)
	}
	resp, err := s.gateway.httpUpstream.Do(req, route.proxyURL, route.account.ID, route.account.Concurrency)
	if err != nil {
		releaseNetwork()
		traced, ok := s.gateway.httpUpstream.(interface{ SupportsVideoRelayConnectionTrace() bool })
		traceSupported := ok && traced.SupportsVideoRelayConnectionTrace()
		logger.LegacyPrintf("service.video_relay", "background video %s: upstream submission transport failed category=%s connection_trace=%t got_conn=%t", sent.TaskID, videoRelayTransportFailureCategory(err), traceSupported, gotConn.Load())
		_ = s.gateway.handleOpenAIUpstreamTransportError(submitCtx, c, route.account, err, false, ctx)
		if traceSupported && !gotConn.Load() {
			return s.finishUnsent(ctx, sent, videoRelayConnectionFailureMessage)
		}
		return s.recordSubmission(ctx, sent, "", ""), nil
	}
	bodyClosed := false
	defer func() {
		if !bodyClosed {
			_ = resp.Body.Close()
		}
	}()
	observation := newVideoRelayObservation("submit", resp, req, route)
	requestID := videoRelayRequestID(resp)
	current := sent
	if requestID != "" {
		current = s.recordSubmission(ctx, sent, requestID, "")
	}
	body, bodyErr := observation.readBody()
	s.reportLateVideoSubmission(ctx, sent, current, observation)
	_ = resp.Body.Close()
	bodyClosed = true
	releaseNetwork()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		logger.LegacyPrintf("service.video_relay", "background video %s: upstream submission returned HTTP %d", sent.TaskID, resp.StatusCode)
		s.recordUpstreamError(ctx, c, route, resp, body, current.UpstreamModel, "http_error")
		if bodyErr == nil && requestID != "" && current.UpstreamRequestID == requestID &&
			explicitVideoRelayRejection(resp.StatusCode, requestID, body) {
			refunded := s.settleVideoRelayForCustomer(ctx, current, VideoRelaySettlement{FailureReason: VideoRelayUpstreamRejected, ErrorMessage: videoRelayConfirmedFailure(videoRelayCustomerFailureDetail(body, current.UpstreamModel), VideoRelayUpstreamRejected), UpstreamDiagnostic: observation.diagnostic(ctx)})
			if refunded.BillingState == VideoRelayRefunded && refunded.FailureReason == VideoRelayUpstreamRejected {
				if c == nil {
					return refunded, nil
				}
				return nil, videoRelayUpstreamError(c, route.account, resp.StatusCode, body, VideoRelayTaskFailureMessage(refunded))
			}
			return refunded, nil
		}
		if requestID == "" {
			current = s.recordSubmission(ctx, sent, "", "")
		}
		s.saveSubmissionDiagnostic(ctx, sent, observation)
		return current, nil
	}
	reply, parseErr := parseVideoRelayReply(body, "")
	if bodyErr != nil || parseErr != nil || !ValidVideoRelayUpstreamTaskID(reply.TaskID) {
		logger.LegacyPrintf("service.video_relay", "background video %s: upstream submission did not yield a trustworthy task ID", sent.TaskID)
		if requestID == "" {
			current = s.recordSubmission(ctx, sent, "", "")
		}
		s.saveSubmissionDiagnostic(ctx, sent, observation)
		return current, nil
	}
	current = s.recordSubmission(ctx, sent, requestID, reply.TaskID)
	s.reportLateVideoSubmission(ctx, sent, current, observation)
	if current.BillingState != VideoRelayHeld || current.UpstreamTaskID != reply.TaskID {
		return current, nil
	}
	if reply.Status == VideoRelayStatusCompleted || reply.Status == VideoRelayStatusFailed {
		reply.Observation = observation
		current = s.applyReply(ctx, current, reply)
	}
	return current, nil
}

func videoRelayRequestID(resp *http.Response) string {
	values := resp.Header.Values("X-Oneapi-Request-Id")
	if len(values) != 1 {
		return ""
	}
	return strings.TrimSpace(values[0])
}

func (s *VideoRelayService) finishUnsent(ctx context.Context, sent *VideoRelayTask, message string) (*VideoRelayTask, *VideoRelayError) {
	task := s.refund(ctx, sent, VideoRelayNotSent, message)
	if task.BillingState == VideoRelayRefunded && task.FailureReason == VideoRelayNotSent {
		return nil, &VideoRelayError{Status: http.StatusServiceUnavailable, Code: "upstream_error", Message: VideoRelayTaskFailureMessage(task)}
	}
	return task, nil
}

func videoRelayWriteContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx.Value(videoRelayTrackingContextKey{}) != nil {
		return context.WithTimeout(ctx, postUsageBillingTimeout)
	}
	return detachedBillingContext(ctx)
}

func (s *VideoRelayService) readPersisted(ctx context.Context, fallback *VideoRelayTask) *VideoRelayTask {
	if VideoRelayTrackingCanceled(ctx) != nil {
		return fallback
	}
	readCtx, cancel := videoRelayWriteContext(ctx)
	defer cancel()
	current, err := s.repo.Get(readCtx, fallback.TaskID, fallback.UserID, fallback.APIKeyID)
	if err == nil && current != nil {
		return current
	}
	return fallback
}

func (s *VideoRelayService) recordSubmission(ctx context.Context, sent *VideoRelayTask, requestID, upstreamTaskID string) *VideoRelayTask {
	if VideoRelayTrackingCanceled(ctx) != nil {
		return sent
	}
	writeCtx, cancel := videoRelayWriteContext(ctx)
	defer cancel()
	for range 2 {
		if VideoRelayTrackingCanceled(writeCtx) != nil {
			break
		}
		task, err := s.repo.RecordSubmission(writeCtx, sent, requestID, upstreamTaskID)
		if err == nil && task != nil {
			if !ValidVideoRelayUpstreamTaskID(sent.UpstreamTaskID) && ValidVideoRelayUpstreamTaskID(task.UpstreamTaskID) {
				s.wakeQueue()
			}
			return task
		}
	}
	if ctx.Value(videoRelayTrackingContextKey{}) != nil {
		logger.LegacyPrintf("service.video_relay", "background video %s: submission evidence persistence failed", sent.TaskID)
	}
	return s.readPersisted(ctx, sent)
}

func (s *VideoRelayService) GetOwned(ctx context.Context, key *APIKey, id string) (*VideoRelayTask, *VideoRelayError) {
	notFound := &VideoRelayError{Status: http.StatusNotFound, Code: "not_found_error", Message: "Video request not found 找不到这个视频任务。"}
	if key == nil || !ValidVideoRelayTaskID(id) {
		return nil, notFound
	}
	task, err := s.repo.Get(ctx, id, key.UserID, key.ID)
	if errors.Is(err, ErrVideoRelayNotFound) {
		return nil, notFound
	}
	if err != nil {
		return nil, videoRelayBillingUnavailable()
	}
	return task, nil
}

func (s *VideoRelayService) Lookup(c *gin.Context, key *APIKey, id string) (*VideoRelayTask, *VideoRelayError) {
	ctx := c.Request.Context()
	task, err := s.GetOwned(ctx, key, id)
	if err != nil {
		return nil, err
	}
	if task.BillingPending() {
		return task, nil
	}
	if task.CanLookupSubmission() {
		return s.lookupSubmission(ctx, c, task), nil
	}
	if task.BillingState == VideoRelayHeld && ValidVideoRelayUpstreamTaskID(task.UpstreamTaskID) {
		task = s.lookupStatus(ctx, c, task)
	}
	return task, nil
}

func (s *VideoRelayService) lookupSubmission(ctx context.Context, c *gin.Context, task *VideoRelayTask) *VideoRelayTask {
	ticket, claimed, err := s.repo.ClaimLookup(ctx, task.TaskID)
	if err != nil {
		return s.readPersisted(ctx, task)
	}
	if !claimed {
		if ticket.BillingState == VideoRelayHeld && ValidVideoRelayUpstreamTaskID(ticket.UpstreamTaskID) {
			return s.lookupStatus(ctx, c, ticket)
		}
		return ticket
	}
	current := ticket
	route, release := s.originalRoute(ctx, ticket)
	if route != nil {
		defer releaseVideoRelaySlot(release)
		readCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		logs, err := route.queryCharges(readCtx, s.gateway.httpUpstream)
		cancel()
		if err == nil && len(logs) != 0 {
			current, err = s.confirmLookupWithOps(ctx, ticket, route.collection.EscapedPath(), logs)
			if err != nil {
				current = s.readPersisted(ctx, ticket)
			} else if current != nil && ValidVideoRelayUpstreamTaskID(current.UpstreamTaskID) {
				s.wakeQueue()
			}
		}
	}
	if current.BillingState == VideoRelayHeld && !ValidVideoRelayUpstreamTaskID(current.UpstreamTaskID) &&
		!ticket.LastLookupAt.Before(ticket.SentAt.Add(VideoRelayConfirmationWindow)) {
		current = s.refund(ctx, ticket, VideoRelayUnconfirmed, videoRelayUnconfirmedMessage)
	}
	if current.BillingState == VideoRelayHeld && ValidVideoRelayUpstreamTaskID(current.UpstreamTaskID) &&
		route != nil && route.matches(current) {
		return s.lookupStatusOnRoute(ctx, c, current, route)
	}
	return current
}

func (s *VideoRelayService) originalRoute(ctx context.Context, task *VideoRelayTask) (*videoRelayRoute, func()) {
	account, err := s.gateway.accountRepo.GetByID(ctx, task.AccountID)
	if err != nil {
		return nil, nil
	}
	route, err := s.gateway.videoRelayRoute(account)
	if err != nil || !route.matches(task) {
		return nil, nil
	}
	observed := s.gateway.concurrencyService.RunningTracker().BindVideoOperation(ctx, task, account)
	slot, err := s.gateway.tryAcquireAccountSlot(observed, account.ID, account.Concurrency)
	if err != nil || !slot.Acquired {
		return nil, nil
	}
	return route, endObservedOperation(observed, slot.ReleaseFunc)
}

func (s *VideoRelayService) lookupStatus(ctx context.Context, c *gin.Context, task *VideoRelayTask) *VideoRelayTask {
	if task.BillingPending() {
		return task
	}
	route, release := s.originalRoute(ctx, task)
	if route == nil {
		return task
	}
	defer releaseVideoRelaySlot(release)
	return s.lookupStatusOnRoute(ctx, c, task, route)
}

func (s *VideoRelayService) lookupStatusOnRoute(ctx context.Context, c *gin.Context, task *VideoRelayTask, route *videoRelayRoute) *VideoRelayTask {
	if task.BillingPending() {
		return task
	}
	req, err := route.taskRequest(ctx, task.UpstreamTaskID, false)
	if err != nil {
		return task
	}
	resp, err := s.gateway.httpUpstream.Do(req, route.proxyURL, route.account.ID, route.account.Concurrency)
	if err != nil {
		_ = s.gateway.handleOpenAIUpstreamTransportError(ctx, c, route.account, err, false)
		return task
	}
	defer func() { _ = resp.Body.Close() }()
	observation := newVideoRelayObservation("status", resp, req, route)
	body, err := observation.readBody()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		s.recordUpstreamError(ctx, c, route, resp, body, task.UpstreamModel, "http_error")
		return task
	}
	if err != nil {
		s.recordUpstreamError(ctx, c, route, resp, nil, task.UpstreamModel, "invalid_response")
		return task
	}
	reply, err := parseVideoRelayStatusReply(body, task.UpstreamTaskID, route.account.VideoRelayStatusIdentity())
	if err != nil {
		s.recordUpstreamError(ctx, c, route, resp, body, task.UpstreamModel, "invalid_response")
		return task
	}
	reply.Observation = observation
	return s.applyReply(ctx, task, reply)
}

func (s *VideoRelayService) applyReply(ctx context.Context, task *VideoRelayTask, reply videoRelayReply) *VideoRelayTask {
	switch reply.Status {
	case VideoRelayStatusCompleted:
		if task.HasDynamicBilling() {
			return s.observeVideoBillingCompletion(ctx, task, reply.StatusIDObservation)
		}
		return s.settleVideoRelayForCustomer(ctx, task, VideoRelaySettlement{Completed: true, StatusIDObservation: reply.StatusIDObservation})
	case VideoRelayStatusFailed:
		detail := reply.FailureDetail
		if detail == "" && reply.Observation != nil {
			detail = videoRelayCustomerFailureDetail(reply.Observation.body, task.UpstreamModel)
		}
		return s.settleVideoRelayForCustomer(ctx, task, VideoRelaySettlement{FailureReason: VideoRelayUpstreamFailed, ErrorMessage: videoRelayConfirmedFailure(detail, VideoRelayUpstreamFailed), StatusIDObservation: reply.StatusIDObservation, UpstreamDiagnostic: reply.Observation.diagnostic(ctx)})
	case VideoRelayStatusQueued, VideoRelayStatusInProgress:
		observedTask := *task
		observedTask.StatusIDObservation = reply.StatusIDObservation
		updated, err := s.repo.UpdateProgress(ctx, &observedTask, reply.Status, reply.Progress)
		if err == nil && updated != nil {
			return updated
		}
		return s.readPersisted(ctx, task)
	}
	return task
}

func (s *VideoRelayService) refund(ctx context.Context, task *VideoRelayTask, reason, message string) *VideoRelayTask {
	return s.settleVideoRelayForCustomer(ctx, task, VideoRelaySettlement{FailureReason: reason, ErrorMessage: message})
}

func (s *VideoRelayService) settleVideoRelayForCustomer(ctx context.Context, task *VideoRelayTask, change VideoRelaySettlement) *VideoRelayTask {
	writeCtx, cancel := videoRelayWriteContext(ctx)
	defer cancel()
	cleanup := writeCtx
	if ctx.Value(videoRelayTrackingContextKey{}) != nil {
		cleanup = ctx
	}
	updated, _, err := s.settleVideoRelay(writeCtx, cleanup, task, change)
	if err != nil {
		logger.LegacyPrintf("service.video_relay", "settlement pending for task %s: %v", task.TaskID, err)
		return s.readPersisted(ctx, task)
	}
	return updated
}

func (s *VideoRelayService) videoRelayBillingParams(task *VideoRelayTask, sources *VideoRelayBillingSources, amounts VideoRelaySettlementAmounts) *postUsageBillingParams {
	// Video settlement reloads the user and key from its task after the web
	// request is gone. Preserve the same site used to settle the charge.
	sources.Key.PartnerSiteID = task.PartnerSiteID
	params := &postUsageBillingParams{
		Cost: &CostBreakdown{ActualCost: amounts.ActualCost, TotalCost: amounts.TotalCost},
		User: &sources.User, APIKey: &sources.Key, Account: &sources.Account, APIKeyService: s.keys,
		AccountRateMultiplier: sources.Account.BillingRateMultiplier(), Platform: PlatformOpenAI,
	}
	if sources.User.EnterpriseID != 0 {
		params.DeductionKey = balanceNotifyDeductionKey(task.APIKeyID, task.UsageRequestID())
	}
	return params
}

func (s *VideoRelayService) settleVideoRelay(ctx, cleanup context.Context, task *VideoRelayTask, change VideoRelaySettlement) (*VideoRelayTask, *UsageBillingApplyResult, error) {
	if err := VideoRelayTrackingCanceled(ctx); err != nil {
		return task, nil, err
	}
	var params *postUsageBillingParams
	if change.Completed {
		change.StorageBinding = s.storageBinding()
		change.BuildBilling = func(current *VideoRelayTask, sources *VideoRelayBillingSources, amounts VideoRelaySettlementAmounts) UsageBillingCommand {
			params = s.videoRelayBillingParams(current, sources, amounts)
			return *buildUsageBillingCommand(current.UsageRequestID(), nil, params)
		}
	}
	updated, result, err := s.repo.Settle(ctx, task, change)
	if err == nil && updated != nil && updated.LateRefundCorrectionApplied {
		s.reportVideoFailure(ctx, task, updated, change, 2, "generation")
	}
	if err != nil || result == nil || !result.Applied {
		return updated, result, err
	}
	if updated.BillingState == VideoRelayRefunded {
		s.reportVideoFailure(ctx, task, updated, change, 0, "generation")
		switch updated.FailureReason {
		case VideoRelayUpstreamRejected, VideoRelayUpstreamFailed, VideoRelayNotSent:
			logger.LegacyPrintf("service.video_relay", "background video %s: settled failure reason=%s detail=%s", updated.TaskID, updated.FailureReason, VideoRelayTaskFailureMessage(updated))
		}
	}
	if task.QueuePending || task.SentAt != nil && !ValidVideoRelayUpstreamTaskID(task.UpstreamTaskID) &&
		(updated.FailureReason == VideoRelayNotSent || updated.FailureReason == VideoRelayUpstreamRejected) {
		s.wakeQueue()
	}
	charged := updated.BillingState == VideoRelayCharged
	if charged && change.StorageBinding != nil {
		select {
		case s.storageWake <- struct{}{}:
		default:
		}
	}
	s.invalidateFunds(cleanup, updated, charged)
	if charged && params != nil && VideoRelayTrackingCanceled(cleanup) == nil {
		s.finishCharge(cleanup, params, result)
	}
	return updated, result, nil
}

func (s *VideoRelayService) invalidateFunds(ctx context.Context, task *VideoRelayTask, charged bool) {
	if task.HoldAmount == 0 {
		return
	}
	var cacheCtx context.Context
	var cancel context.CancelFunc
	if ctx.Value(videoRelayTrackingContextKey{}) == nil {
		cacheCtx, cancel = detachedBillingContext(ctx)
	} else {
		cacheCtx, cancel = context.WithTimeout(ctx, postUsageBillingTimeout)
	}
	defer cancel()
	refund := task.BillingState == VideoRelayRefunded || (charged && task.ChargedAmountText != nil && *task.ChargedAmountText != task.HoldAmountText)
	if cache := s.gateway.billingCacheService; cache != nil && VideoRelayTrackingCanceled(cacheCtx) == nil {
		if !charged || refund || !task.IsEnterpriseMember() {
			cache.invalidateMediaFunds(cacheCtx, task.BalancePayerID(), task.UserID, task.QuotaExceeded, refund)
		}
		if charged && VideoRelayTrackingCanceled(cacheCtx) == nil {
			_ = cache.InvalidateAPIKeyRateLimit(cacheCtx, task.APIKeyID)
		}
	}
	if s.keys != nil && VideoRelayTrackingCanceled(cacheCtx) == nil {
		if charged || !task.IsEnterpriseMember() {
			// A charge can exhaust the original Key even if the member still
			// has money available. Its cached status belongs to the actor.
			s.keys.InvalidateAuthCacheByUserID(cacheCtx, task.UserID)
		} else if refund {
			s.keys.InvalidateAuthCacheByUserID(cacheCtx, task.BalancePayerID())
		}
	}
}

func (s *VideoRelayService) finishCharge(ctx context.Context, params *postUsageBillingParams, result *UsageBillingApplyResult) {
	deps := s.gateway.billingDeps()
	if deps.deferredService != nil {
		deps.deferredService.ScheduleLastUsedUpdate(params.Account.ID)
	}
	if cost := params.Cost.ActualCost; cost > 0 && deps.userPlatformQuotaRepo != nil && deps.billingCacheService != nil {
		if deps.billingCacheService.HasUserPlatformQuotaLimit(ctx, params.User.ID, params.Platform) && VideoRelayTrackingCanceled(ctx) == nil {
			if ctx.Value(videoRelayTrackingContextKey{}) == nil {
				deps.billingCacheService.IncrementUserPlatformQuotaUsage(params.User.ID, params.Platform, cost)
			} else {
				deps.billingCacheService.incrementUserPlatformQuotaUsage(ctx, params.User.ID, params.Platform, cost)
			}
			if (s.gateway.cfg == nil || !s.gateway.cfg.Database.UserPlatformQuotaFlusherEnabled) && VideoRelayTrackingCanceled(ctx) == nil {
				persistPostUsagePlatformQuota(ctx, deps.userPlatformQuotaRepo, params.User.ID, params.Platform, cost)
			}
		}
	}
	if deps.balanceNotifyService != nil && VideoRelayTrackingCanceled(ctx) == nil {
		params.customerMail = PartnerFromContext(ctx)
		deps.balanceNotifyService.submitUsageNotifications(params, deps, result)
	}
}

func (s *VideoRelayService) recordUpstreamError(ctx context.Context, c *gin.Context, route *videoRelayRoute, resp *http.Response, body []byte, upstreamModel, kind string) {
	if VideoRelayTrackingCanceled(ctx) != nil {
		return
	}
	account := route.account
	ctx = withVideoRelayDiagnostic(ctx, resp.StatusCode, body)
	s.gateway.handleOpenAIAccountUpstreamError(ctx, account, resp.StatusCode, resp.Header, body, upstreamModel)
	message := videoRelayDiagnosticText(ctx, "")
	setOpsUpstreamError(c, resp.StatusCode, message, "")
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
		Platform: account.Platform, AccountID: account.ID, AccountName: account.Name,
		ProxyID: opsUpstreamProxyID(account), ProxyName: opsUpstreamProxyName(account),
		UpstreamStatusCode: resp.StatusCode, UpstreamRequestID: videoRelayRequestID(resp),
		Kind: kind, Message: message,
	})
}

func videoRelayUpstreamError(c *gin.Context, account *Account, upstreamStatus int, body []byte, message string) *VideoRelayError {
	status, code, _, matched := applyErrorPassthroughRuleWithMessage(c, account.Platform, upstreamStatus, body,
		http.StatusBadGateway, "upstream_error", message, func([]byte) string { return message })
	if matched {
		if status >= 400 && status <= 599 {
			return &VideoRelayError{Status: status, Code: code, Message: message}
		}
	} else if !account.ShouldHandleErrorCode(upstreamStatus) {
		return &VideoRelayError{Status: http.StatusInternalServerError, Code: "upstream_error", Message: message}
	}
	return &VideoRelayError{Status: http.StatusBadGateway, Code: "upstream_error", Message: message, UpstreamStatus: upstreamStatus}
}

// The two uncertain submission exits each attempt only this conditional write.
// Keep the parent cancellation/deadline; unlike existing accounting cleanup,
// optional diagnostics must never detach from the original work.
func (s *VideoRelayService) saveSubmissionDiagnostic(ctx context.Context, sent *VideoRelayTask, observation *videoRelayResponseObservation) {
	raw := observation.diagnostic(ctx)
	if raw == "" {
		return
	}
	writer, ok := s.repo.(interface {
		SaveSubmissionDiagnostic(context.Context, *VideoRelayTask, string) error
	})
	if !ok {
		return
	}
	writeCtx, cancel := context.WithTimeout(ctx, postUsageBillingTimeout)
	defer cancel()
	_ = writer.SaveSubmissionDiagnostic(writeCtx, sent, raw)
}
