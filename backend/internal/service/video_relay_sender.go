package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

// Only the new sender's already-detached final cleanup context carries this
// marker. Existing foreground and tracking account-state writes retain their
// original context semantics.
type videoRelaySenderCleanupKey struct{}

// BoundAccount includes the claim's site/user/group relationship checked
// under the repository's existing authorization snapshot and final sent CAS.
func videoCustomerAllowed(claim *VideoRelayTask, u *User, k *APIKey, g *Group, bound bool) bool {
	if !bound || claim.PartnerSiteID != k.PartnerSiteID {
		return false
	}
	if claim.PartnerSiteID > 0 {
		return true
	}
	return u.CanUseKeyGroup(g)
}

func (s *VideoRelayService) queueRoute(ctx context.Context, claim *VideoRelayTask, payload *videoRelayQueuePayload, sources *VideoRelayQueueSources, thresholds map[string]int) (*videoRelayRoute, error) {
	u, k, g, a := sources.User, sources.Key, sources.Group, sources.Account
	if u == nil || k == nil || g == nil || a == nil || !u.IsActive() || k.UserID != claim.UserID || k.GroupID == nil || *k.GroupID != claim.GroupID ||
		k.Status != StatusActive && k.Status != StatusAPIKeyQuotaExhausted || k.ExpiresAt != nil && !sources.Now.Before(*k.ExpiresAt) ||
		!g.IsActive() || !isVideoRelayGroupPlatform(g.Platform) || !GroupAllowsImageGeneration(g) || s.CheckSubmitMode(k) != nil ||
		!videoCustomerAllowed(claim, u, k, g, sources.BoundAccount) || a.ID != claim.AccountID || a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey ||
		g.RequirePrivacySet && !a.IsPrivacySet() || !a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityVideos) {
		return nil, ErrVideoRelayQueuePermission
	}
	if _, blocked := s.gateway.userAccountBlocks.BlockedAccountIDs(claim.UserID)[a.ID]; blocked {
		return nil, ErrVideoRelayQueuePermission
	}
	currentPolicy := videoRelayNoIPRules
	if len(k.IPWhitelist) != 0 || len(k.IPBlacklist) != 0 {
		if s.gateway.cfg == nil {
			return nil, ErrVideoRelayQueuePermission
		}
		currentPolicy = VideoRelayIPPolicy(k, s.gateway.cfg, s.gateway.cfg.ForwardedClientIPSettings())
	}
	if currentPolicy != payload.IPPolicy {
		return nil, ErrVideoRelayQueuePermission
	}
	mapped := claim.Model
	var lookup *channelLookup
	if ch := sources.Channel; ch != nil && ch.IsActive() {
		ch.normalizeBillingModelSource()
		cache := newEmptyChannelCache()
		expandMappingToCache(cache, ch, g.ID, PlatformOpenAI)
		expandPricingToCache(cache, ch, g.ID, PlatformOpenAI)
		lookup = &channelLookup{cache: cache, channel: ch, platform: PlatformOpenAI}
		mapped = resolveMapping(lookup, g.ID, claim.Model).MappedModel
	}
	base := strings.TrimSpace(a.GetMappedModel(mapped))
	settings, valid := a.VideoRelaySettingsForModel(base)
	if !valid || base == "" || !supportsOpenAIRequestModel(a, mapped, false) {
		return nil, ErrVideoRelayQueuePermission
	}
	sec, res, ok := settings.resolve(VideoRelayRequest{Seconds: claim.Seconds, Resolution: claim.Resolution})
	finalModel := VideoRelayModelForSeconds(base, settings.ModelsBySeconds, sec)
	if !ok || sec != claim.Seconds || res != claim.Resolution || finalModel != claim.UpstreamModel || !videoRelayPermitted(lookup, g.ID, claim.Model, mapped, base, finalModel) {
		return nil, ErrVideoRelayQueuePermission
	}
	if settings.referenceFormat() != payload.Format || validateVideoRelaySubmission(payload.Summary, settings, res, payload.AspectRatio) != nil {
		if claim.HasDynamicBilling() {
			return nil, ErrVideoRelayQueueBillingConfig
		}
		return nil, ErrVideoRelayQueuePermission
	}
	if claim.HasDynamicBilling() {
		if payload.Summary.PreviousVideo || !videoRelayDynamicBillingAvailable {
			return nil, ErrVideoRelayQueueBillingConfig
		}
		snap, err := claim.DynamicBillingSnapshot()
		if err != nil {
			return nil, ErrVideoRelayQueueBillingConfig
		}
		if err := validateQueuedDynamicVideoSnapshot(claim, snap, payload.Summary, g, a, base); err != nil {
			return nil, err
		}
		if !videoRelayQueuedEvidenceReady(a, snap, finalModel, res) {
			return nil, ErrVideoRelayQueueBillingConfig
		}
	}
	route, err := s.gateway.videoRelayRoute(a)
	if err != nil || !route.matches(claim) {
		return nil, ErrVideoRelayQueuePermission
	}
	if !a.IsActive() || a.AutoPauseOnExpired && a.ExpiresAt != nil && !sources.Now.Before(*a.ExpiresAt) {
		return nil, ErrVideoRelayQueuePermission
	}
	if a.ProxyID != nil && (a.Proxy == nil || !a.Proxy.IsActive() || a.Proxy.IsExpired(sources.Now)) {
		return nil, ErrVideoRelayQueueBusy
	}
	eligibility := openAICompatibleAccountEligibilityFailureReasonBeforeProfit(ctx, a, PlatformOpenAI, mapped, false, OpenAIEndpointCapabilityVideos)
	if eligibility != "" || !parentHealthyForShadow(a, func(int64) *Account { return sources.Parent }) ||
		s.gateway.isOpenAIAccountRequestRuntimeBlocked(a, mapped) || s.gateway.isOpenAIProxyStreamQuarantined(ctx, a) ||
		EvaluateAccountSchedulingThreshold(a, thresholds, sources.Now).ShouldPause {
		return nil, ErrVideoRelayQueueBusy
	}
	return route, nil
}

func videoRelayQueuedEvidenceReady(a *Account, snap *VideoRelayBillingSnapshot, finalModel, res string) bool {
	_, hash, ready := a.videoRelayEvidenceReady(finalModel, res, true)
	return ready && snap.EvidenceProfile != nil && !snap.EvidenceProfile.FixedNetOnly && snap.EvidenceProfile.Valid(finalModel, res) && snap.EvidenceProfile.ContractHash == hash
}

// Recheck only the current contract and billable upper bound. A price
// change does not reprice a previously accepted job.
func validateQueuedDynamicVideoSnapshot(claim *VideoRelayTask, snap *VideoRelayBillingSnapshot, refs VideoRelayReferenceSummary, g *Group, a *Account, base string) error {
	if snap == nil || snap.ReferenceCount != refs.Videos {
		return ErrVideoRelayQueueBillingConfig
	}

	card := matchGroupModelPricingForRelay(g, claim.Model, true)
	sale := videoRelaySellingRule(card, claim.Resolution, claim.Seconds, true)
	costs, err := a.normalizedDynamicCostRules(base)
	if err != nil {
		return ErrVideoRelayQueueBillingConfig
	}
	cost := MatchVideoRelayPriceRule(costs, claim.Resolution, claim.Seconds, true)
	if validateDynamicVideoPricePair(sale, cost, claim.Seconds) != nil {
		return ErrVideoRelayQueueBillingConfig
	}
	cap, err := videoRelayReferenceCap(refs.Videos, claim.Seconds, effectiveVideoRelayUpstreamLimits(a, base))
	if err != nil || !videoRelayCapWithinSnapshot(cap.String(), snap.ReferenceCap) {
		return ErrVideoRelayQueueBillingConfig
	}
	return nil
}

// Use the same real user/account slot operations for ordinary authorization
// and inline preparation. On partial acquisition the caller still owns and
// must release the returned user slot.
func (s *VideoRelayService) acquireQueueSlots(ctx context.Context, releaseContext func() context.Context, claim *VideoRelayTask, sources *VideoRelayQueueSources, route *videoRelayRoute) (releaseUser, releaseAccount func(), err error) {
	if sources.User.HasNoEnterpriseSlots() {
		return nil, nil, ErrVideoRelayQueueUserBusy
	}
	concurrency := s.gateway.concurrencyService
	if concurrency == nil {
		if sources.User.Concurrency > 0 || route.account.Concurrency > 0 {
			return nil, nil, ErrVideoRelayQueueBusy
		}
		return nil, nil, nil
	}
	user, err := concurrency.acquireUserSlot(ctx, releaseContext, claim.UserID, sources.User.Concurrency)
	if err != nil {
		return nil, nil, err
	}
	if !user.Acquired {
		return nil, nil, ErrVideoRelayQueueUserBusy
	}
	observed := concurrency.RunningTracker().BindVideoOperation(ctx, claim, route.account, sources)
	account, err := concurrency.acquireAccountSlotWithRelease(observed, releaseContext, route.account.ID, route.account.Concurrency)
	if err != nil {
		return user.ReleaseFunc, nil, err
	}
	if !account.Acquired {
		return user.ReleaseFunc, nil, ErrVideoRelayQueueBusy
	}
	return user.ReleaseFunc, endObservedOperation(observed, account.ReleaseFunc), nil
}

func (t *VideoRelayTracker) runQueueWorker(ctx context.Context, repo VideoRelayQueueRepository) {
	for ctx.Err() == nil {
		t.clearInlineOrphans(ctx, repo)
		completed := 0
		errorRound := false
		for completed < videoRelayRoundLimit && ctx.Err() == nil {
			claimCtx, cancelClaim := context.WithTimeout(ctx, videoRelayBusinessTTL)
			claim, err := repo.ClaimQueue(claimCtx)
			cancelClaim()
			if err != nil {
				errorRound = true
				if ctx.Err() == nil {
					logger.LegacyPrintf("service.video_relay", "background video queue claim failed")
				}
				break
			}
			if claim == nil {
				break
			}
			completed++
			t.processQueueClaim(ctx, repo, claim)
		}
		if ctx.Err() != nil {
			return
		}
		if errorRound || completed == videoRelayRoundLimit {
			delay := videoRelayIdleDelay
			if completed > 0 {
				delay = videoRelayBusyDelay
			}
			if !videoRelayWait(ctx, delay) {
				return
			}
			continue
		}
		if completed > 0 && !videoRelayWait(ctx, videoRelayBusyDelay) {
			return
		}
		// All empty polls have a two-second minimum interval, including when
		// a stream of new accepts continually coalesces wake signals.
		if !videoRelayWait(ctx, 2*time.Second) {
			return
		}
		timer := time.NewTimer(videoRelayIdleDelay - 2*time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		case <-t.relay.queueWake:
			timer.Stop()
		}
	}
}

// Both sender workers share one rate limit. Old-version refunds can leave a
// TEXT payload orphaned after the original small manifest has been cleared.
func (t *VideoRelayTracker) clearInlineOrphans(ctx context.Context, repo VideoRelayQueueRepository) {
	inline, ok := repo.(VideoRelayInlineQueueRepository)
	if !ok {
		return
	}
	last := t.relay.inlineCleanupAt.Load()
	now := time.Now().UnixNano()
	if last != 0 && now-last < int64(10*time.Minute) || !t.relay.inlineCleanupAt.CompareAndSwap(last, now) {
		return
	}
	writeCtx, cancel := context.WithTimeout(ctx, postUsageBillingTimeout)
	defer cancel()
	if err := inline.ClearQueueInlineOrphans(writeCtx); err != nil && ctx.Err() == nil {
		logger.LegacyPrintf("service.video_relay", "background video inline orphan cleanup failed")
	}
}

func videoRelayWait(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// ProcessQueueClaim runs one already-claimed item. Lifecycle workers use the
// same path; integration fixtures can control the ordering without polling.
func (t *VideoRelayTracker) ProcessQueueClaim(parent context.Context, claim *VideoRelayTask) {
	if repo, ok := t.relay.repo.(VideoRelayQueueRepository); ok {
		t.processQueueClaim(parent, repo, claim)
	}
}

func (t *VideoRelayTracker) processQueueClaim(parent context.Context, repo VideoRelayQueueRepository, claim *VideoRelayTask) {
	s := t.relay
	start := time.Now()
	parent = context.WithValue(parent, videoRelayTrackingContextKey{}, true)
	work, cancel := context.WithDeadline(parent, start.Add(videoRelayBusinessTTL))
	defer cancel()
	cleanup, finishCleanup := context.WithDeadline(context.WithoutCancel(parent), start.Add(videoRelayCleanupTTL))
	defer finishCleanup()
	finish := func(delay time.Duration, handoff bool) {
		if VideoRelayTrackingCanceled(cleanup) != nil {
			return
		}
		writeCtx, stopWrite := videoRelayWriteContext(cleanup)
		defer stopWrite()
		if err := repo.FinishQueue(writeCtx, claim, delay, handoff); err != nil && !errors.Is(err, ErrVideoRelayLeaseLost) {
			logger.LegacyPrintf("service.video_relay", "background video queue release failed")
		}
	}
	settle := func(message string) {
		writeCtx, stopWrite := videoRelayWriteContext(cleanup)
		_, res, err := s.settleVideoRelay(writeCtx, cleanup, claim, VideoRelaySettlement{FailureReason: VideoRelayNotSent, ErrorMessage: message})
		stopWrite()
		if err != nil || res == nil || !res.Applied {
			finish(10*time.Second, false)
		}
	}
	if !claim.TrackingStartedAt.Before(claim.CreatedAt.Add(VideoRelayUnsentDeadline)) {
		settle(videoRelayQueueTimeoutMessage)
		return
	}
	ctx := videoRelayTrackingRequestContext(work, claim)
	ctx = WithUserAccountBlockUserID(ctx, claim.UserID)
	ctx = s.gateway.withOpenAIQuotaAutoPauseContext(ctx)
	var thresholds map[string]int
	if s.gateway.settingService != nil {
		thresholds = s.gateway.settingService.GetAccountSchedulingThresholds(ctx)
	}
	if claim.QueuedInlineLength > 0 {
		t.processInlineQueueClaim(parent, ctx, cleanup, repo, claim, thresholds, finish, settle)
		return
	}
	payload, decodeErr := decodeVideoRelayQueuePayload(claim.QueuedPayload, claim.QueuedInlineLength)
	if decodeErr != nil {
		settle(videoRelayQueuePermissionMessage)
		return
	}
	input, err := payload.request("")
	if err != nil {
		settle(videoRelayQueuePermissionMessage)
		return
	}
	body, err := BuildVideoRelaySubmitBody(input, claim, payload.Format)
	if err != nil {
		settle(videoRelayQueuePermissionMessage)
		return
	}
	firstUserBusy := false
	handoffObserved := false
	for attempt := 0; attempt < 3 && ctx.Err() == nil; attempt++ {
		var route *videoRelayRoute
		var releaseImage, releaseUser, releaseAccount func()
		releaseCtx := cleanup
		releaseContext := func() context.Context { return releaseCtx }
		release := func() {
			releaseVideoRelaySlot(releaseAccount)
			releaseVideoRelaySlot(releaseUser)
			releaseVideoRelaySlot(releaseImage)
		}
		if cfg := s.gateway.cfg; cfg != nil {
			var acquired bool
			releaseImage, acquired = s.gateway.ImageGenerationLimiter().TryAcquire(cfg.Gateway.ImageConcurrency.Enabled, cfg.Gateway.ImageConcurrency.MaxConcurrentRequests)
			if !acquired {
				finish(time.Minute, claim.TrackingStartedAt.Before(claim.CreatedAt.Add(30*time.Second)))
				return
			}
		}
		var observedNow time.Time
		authorizeCtx, stopAuthorize := context.WithTimeout(ctx, 2*time.Second)
		sent, err := repo.AcquireQueueSend(authorizeCtx, claim, func(sources *VideoRelayQueueSources) error {
			observedNow = sources.Now
			if !sources.Now.Before(claim.CreatedAt.Add(VideoRelayUnsentDeadline)) {
				return ErrVideoRelayNoSend
			}
			var err error
			route, err = s.queueRoute(ctx, claim, &payload, sources, thresholds)
			if err != nil {
				return err
			}
			releaseUser, releaseAccount, err = s.acquireQueueSlots(authorizeCtx, releaseContext, claim, sources, route)
			if err == nil {
				sources.FixedAdmission = VideoRelayFixedAdmission(sources.Account, claim)
			}
			return err
		})
		stopAuthorize()
		if err == nil && sent != nil && sent.SentAt != nil && route != nil {
			s.sendQueuePrepared(parent, claim, sent, route, body, &releaseCtx, release)
			return
		}
		release()
		switch {
		case errors.Is(err, ErrVideoRelayGrantUncertain):
			s.reconcileQueueGrant(cleanup, claim, sent)
			return // no POST, even when the grant might have committed
		case errors.Is(err, ErrVideoRelayLeaseLost):
			return
		case errors.Is(err, ErrVideoRelayNoSend):
			settle(videoRelayQueueTimeoutMessage)
			return
		case errors.Is(err, ErrVideoRelayQueueBillingConfig):
			settle(videoRelayQueueBillingConfigMessage)
			return
		case errors.Is(err, ErrVideoRelayQueuePermission):
			settle(videoRelayQueuePermissionMessage)
			return
		case errors.Is(err, ErrVideoRelayQueueUserBusy):
			inHandoff := observedNow.Before(claim.CreatedAt.Add(30 * time.Second))
			handoffObserved = handoffObserved || inHandoff
			if firstUserBusy {
				if handoffObserved {
					finish(0, true)
				} else {
					settle(videoRelayQueueUserBusyMessage)
				}
				return
			}
			firstUserBusy = true
		case errors.Is(err, ErrVideoRelayQueueSourceChanged):
			// A dependency conflict is not a second explicit capacity denial.
			// If a new admission's own slot could still be held, defer to the
			// handoff boundary instead of treating it as mature-user busy.
			firstUserBusy = false
		default:
			finish(time.Minute, false)
			return
		}
		if attempt == 2 || !videoRelayWait(ctx, time.Second) {
			if handoffObserved {
				finish(0, true)
				return
			}
			finish(10*time.Second, false)
			return
		}
	}
	finish(10*time.Second, false)
}

// The original sender's detached grant-relative deadlines, synchronous slot
// release, and uncertain-commit handling apply equally to both payload forms.
func (s *VideoRelayService) sendQueuePrepared(parent context.Context, claim, sent *VideoRelayTask, route *videoRelayRoute, body []byte, releaseCtx *context.Context, release func()) {
	sendParent := videoRelayTrackingRequestContext(parent, claim)
	sendParent = WithUserAccountBlockUserID(sendParent, claim.UserID)
	sendCtx, cancelSend := context.WithDeadline(sendParent, sent.SentAt.Add(120*time.Second))
	finalParent := context.WithValue(context.WithoutCancel(sendParent), videoRelaySenderCleanupKey{}, true)
	finalCtx, cancelFinal := context.WithDeadline(finalParent, sent.SentAt.Add(150*time.Second))
	*releaseCtx = finalCtx
	releaseOnce := sync.OnceFunc(release)
	stopRelease := context.AfterFunc(sendCtx, releaseOnce)
	func() {
		defer cancelFinal()
		defer releaseOnce()
		defer stopRelease()
		defer cancelSend()
		// No client response exists in a background sender. Report the result
		// through the same durable evidence and settlement path as before.
		_, _ = s.sendGrantedPrepared(finalCtx, sendCtx, nil, body, route, sent, releaseOnce)
	}()
	s.wakeQueue()
}

func (s *VideoRelayService) reconcileQueueGrant(cleanup context.Context, claim, sent *VideoRelayTask) {
	if sent == nil || sent.SentAt == nil {
		return
	}
	readCtx, stopRead := context.WithTimeout(cleanup, postUsageBillingTimeout)
	current, readErr := s.repo.Get(readCtx, claim.TaskID, claim.UserID, claim.APIKeyID)
	stopRead()
	if readErr == nil && current != nil && current.SentAt != nil && current.SentAt.Equal(*sent.SentAt) && current.AccountID == sent.AccountID &&
		current.GroupID == sent.GroupID && current.SiteFingerprint == sent.SiteFingerprint && current.CredentialFingerprint == sent.CredentialFingerprint &&
		current.RouteFingerprint == sent.RouteFingerprint && current.BillingState == VideoRelayHeld && current.UpstreamTaskID == "" && current.UpstreamRequestID == "" {
		writeCtx, stopWrite := videoRelayWriteContext(cleanup)
		_, _, _ = s.settleVideoRelay(writeCtx, cleanup, current, VideoRelaySettlement{FailureReason: VideoRelayNotSent, ErrorMessage: videoRelayNotSentMessage})
		stopWrite()
	}
}

var errVideoRelayInlineMalformed = errors.New("invalid stored video reference materials")

// This function is the sole owner of the read TEXT, its string slices and
// reconstructed input. Only the finished bytes escape this stack frame; the
// caller must not shrink the construction reservation until after it returns.
func buildInlineQueueBody(ctx context.Context, inlineRepo VideoRelayInlineQueueRepository, claim *VideoRelayTask, payload *videoRelayQueuePayload) ([]byte, error) {
	readCtx, stopRead := context.WithTimeout(ctx, 15*time.Second)
	inline, err := inlineRepo.ReadQueueInline(readCtx, claim)
	stopRead()
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if int64(len(inline)) != claim.QueuedInlineLength {
		return nil, errVideoRelayInlineMalformed
	}
	input, err := payload.request(inline)
	if err != nil {
		return nil, errVideoRelayInlineMalformed
	}
	body, err := BuildVideoRelaySubmitBody(input, claim, payload.Format)
	if err != nil {
		return nil, errVideoRelayInlineMalformed
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return body, nil
}

func discardInlineQueueBody(body *[]byte, releaseBudget func()) {
	*body = nil // Drop the only surviving large reference before returning its reservation.
	releaseBudget()
}

func (t *VideoRelayTracker) processInlineQueueClaim(parent, ctx, cleanup context.Context, repo VideoRelayQueueRepository, claim *VideoRelayTask, thresholds map[string]int, finish func(time.Duration, bool), settle func(string)) {
	s := t.relay
	inlineRepo, ok := repo.(VideoRelayInlineQueueRepository)
	if !ok || !s.inlineBusy.CompareAndSwap(false, true) {
		finish(time.Minute, false)
		return
	}
	defer s.inlineBusy.Store(false)
	if claim.QueuedInlineLength <= 0 || claim.QueuedInlineLength > 64*1024*1024 || len(claim.QueuedPayload) > videoRelayPayloadLimit {
		settle(videoRelayQueuePermissionMessage)
		return
	}
	budgetRoot, releaseRoot := httputil.WithRequestBodyMemoryBudget(ctx, s.gateway.RequestBodyMemoryBudget())
	defer releaseRoot()
	budgetCtx, releaseBudget := httputil.WithRequestBodyMemoryScope(budgetRoot)
	defer releaseBudget()
	reserved := 4*claim.QueuedInlineLength + 4*int64(len(claim.QueuedPayload)) + videoRelayPayloadLimit
	if httputil.ReserveRequestBodyMemory(budgetCtx, reserved) != nil {
		finish(time.Minute, false)
		return
	}
	payload, decodeErr := decodeVideoRelayQueuePayload(claim.QueuedPayload, claim.QueuedInlineLength)
	if decodeErr != nil {
		releaseBudget()
		settle(videoRelayQueuePermissionMessage)
		return
	}
	firstUserBusy := false
	handoffObserved := false
	for attempt := 0; attempt < 3 && ctx.Err() == nil; attempt++ {
		var releaseImage, releaseUser, releaseAccount func()
		releaseCtx := cleanup
		releaseContext := func() context.Context { return releaseCtx }
		release := func() {
			releaseVideoRelaySlot(releaseAccount)
			releaseVideoRelaySlot(releaseUser)
			releaseVideoRelaySlot(releaseImage)
		}
		if cfg := s.gateway.cfg; cfg != nil {
			var acquired bool
			releaseImage, acquired = s.gateway.ImageGenerationLimiter().TryAcquire(cfg.Gateway.ImageConcurrency.Enabled, cfg.Gateway.ImageConcurrency.MaxConcurrentRequests)
			if !acquired {
				releaseBudget()
				finish(time.Minute, claim.TrackingStartedAt.Before(claim.CreatedAt.Add(30*time.Second)))
				return
			}
		}
		prepareCtx, stopPrepare := context.WithTimeout(ctx, 2*time.Second)
		sources, prepErr := inlineRepo.PrepareQueueInline(prepareCtx, claim)
		var route *videoRelayRoute
		var observedNow time.Time
		var userLimit, accountLimit int
		if prepErr == nil && sources == nil {
			prepErr = ErrVideoRelayQueueBusy
		}
		if prepErr == nil {
			observedNow = sources.Now
			if !sources.Now.Before(claim.CreatedAt.Add(VideoRelayUnsentDeadline)) {
				prepErr = ErrVideoRelayNoSend
			} else {
				route, prepErr = s.queueRoute(prepareCtx, claim, &payload, sources, thresholds)
			}
		}
		if prepErr == nil {
			userLimit, accountLimit = sources.User.Concurrency, route.account.Concurrency
			releaseUser, releaseAccount, prepErr = s.acquireQueueSlots(prepareCtx, releaseContext, claim, sources, route)
		}
		stopPrepare()
		if prepErr != nil {
			release()
			switch {
			case errors.Is(prepErr, ErrVideoRelayLeaseLost):
				return
			case errors.Is(prepErr, ErrVideoRelayQueueBillingConfig):
				releaseBudget()
				settle(videoRelayQueueBillingConfigMessage)
				return
			case errors.Is(prepErr, ErrVideoRelayQueuePermission):
				releaseBudget()
				settle(videoRelayQueuePermissionMessage)
				return
			case errors.Is(prepErr, ErrVideoRelayNoSend):
				releaseBudget()
				settle(videoRelayQueueTimeoutMessage)
				return
			case errors.Is(prepErr, ErrVideoRelayQueueUserBusy):
				handoffObserved = handoffObserved || observedNow.Before(claim.CreatedAt.Add(30*time.Second))
				if firstUserBusy {
					releaseBudget()
					if handoffObserved {
						finish(0, true)
					} else {
						settle(videoRelayQueueUserBusyMessage)
					}
					return
				}
				firstUserBusy = true
			case errors.Is(prepErr, ErrVideoRelayQueueSourceChanged):
				firstUserBusy = false
			default:
				releaseBudget()
				finish(time.Minute, false)
				return
			}
			if attempt == 2 || !videoRelayWait(ctx, time.Second) {
				releaseBudget()
				if handoffObserved {
					finish(0, true)
				} else {
					finish(10*time.Second, false)
				}
				return
			}
			continue
		}
		// This is the only large read for this claim. No transaction or source
		// lock is held during this read, verification and serialization.
		body, readErr := buildInlineQueueBody(ctx, inlineRepo, claim, &payload)
		if readErr != nil {
			release()
			releaseBudget()
			switch {
			case errors.Is(readErr, errVideoRelayInlineMalformed):
				settle(videoRelayQueuePermissionMessage)
			case errors.Is(readErr, ErrVideoRelayLeaseLost):
			default:
				finish(time.Minute, false)
			}
			return
		}
		if int64(cap(body)) > reserved {
			discardInlineQueueBody(&body, releaseBudget)
			release()
			finish(time.Minute, false)
			return
		}
		// All large strings and their slices were confined to buildInlineQueueBody.
		// Only the actual, independent body now survives. Keep its real capacity
		// charged until the transport and detached final handling are finished.
		httputil.ReleaseRequestBodyMemory(budgetCtx, reserved-int64(cap(body)))
		var finalRoute *videoRelayRoute
		authorizeCtx, stopAuthorize := context.WithTimeout(ctx, 2*time.Second)
		sent, err := repo.AcquireQueueSend(authorizeCtx, claim, func(current *VideoRelayQueueSources) error {
			if !current.Now.Before(claim.CreatedAt.Add(VideoRelayUnsentDeadline)) {
				return ErrVideoRelayNoSend
			}
			var routeErr error
			finalRoute, routeErr = s.queueRoute(authorizeCtx, claim, &payload, current, thresholds)
			if routeErr != nil {
				if errors.Is(routeErr, ErrVideoRelayQueueBillingConfig) {
					return routeErr
				}
				// A change after the earlier successful preparation cannot authorize
				// this already-built body. Let the next claim recheck without media.
				return ErrVideoRelayQueueSourceChanged
			}
			if current.User.Concurrency != userLimit || finalRoute.account.Concurrency != accountLimit || finalRoute.account.ID != route.account.ID || finalRoute.fingerprint != route.fingerprint {
				return ErrVideoRelayQueueSourceChanged
			}
			current.FixedAdmission = VideoRelayFixedAdmission(current.Account, claim)
			return nil // Existing slots are held; no second acquisition or encoding.
		})
		stopAuthorize()
		if err == nil && sent != nil && sent.SentAt != nil && finalRoute != nil {
			s.sendQueuePrepared(parent, claim, sent, finalRoute, body, &releaseCtx, release)
			discardInlineQueueBody(&body, releaseBudget)
			return
		}
		discardInlineQueueBody(&body, releaseBudget)
		release()
		switch {
		case errors.Is(err, ErrVideoRelayGrantUncertain):
			s.reconcileQueueGrant(cleanup, claim, sent)
		case errors.Is(err, ErrVideoRelayLeaseLost):
		case errors.Is(err, ErrVideoRelayNoSend):
			settle(videoRelayQueueTimeoutMessage)
		case errors.Is(err, ErrVideoRelayQueueBillingConfig):
			settle(videoRelayQueueBillingConfigMessage)
		case errors.Is(err, ErrVideoRelayQueuePermission):
			settle(videoRelayQueuePermissionMessage)
		case errors.Is(err, ErrVideoRelayQueueSourceChanged):
			finish(10*time.Second, false)
		default:
			finish(time.Minute, false)
		}
		return
	}
	releaseBudget()
	finish(10*time.Second, false)
}
