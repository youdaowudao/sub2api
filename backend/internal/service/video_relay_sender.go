package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

// Only the new sender's already-detached final cleanup context carries this
// marker. Existing foreground and tracking account-state writes retain their
// original context semantics.
type videoRelaySenderCleanupKey struct{}

func (s *VideoRelayService) queueRoute(ctx context.Context, claim *VideoRelayTask, payload *videoRelayQueuePayload, sources *VideoRelayQueueSources, thresholds map[string]int) (*videoRelayRoute, error) {
	u, k, g, a := sources.User, sources.Key, sources.Group, sources.Account
	if u == nil || k == nil || g == nil || a == nil || !u.IsActive() || k.UserID != claim.UserID || k.GroupID == nil || *k.GroupID != claim.GroupID ||
		k.Status != StatusActive && k.Status != StatusAPIKeyQuotaExhausted || k.ExpiresAt != nil && !sources.Now.Before(*k.ExpiresAt) ||
		!g.IsActive() || g.Platform != PlatformOpenAI || !GroupAllowsImageGeneration(g) || s.CheckSubmitMode(k) != nil ||
		!u.CanBindGroup(g.ID, g.IsExclusive) || !sources.BoundAccount || a.ID != claim.AccountID || a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey ||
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
		expandMappingToCache(cache, ch, g.ID, g.Platform)
		expandPricingToCache(cache, ch, g.ID, g.Platform)
		lookup = &channelLookup{cache: cache, channel: ch, platform: g.Platform}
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

func (t *VideoRelayTracker) runQueueWorker(ctx context.Context, repo VideoRelayQueueRepository) {
	for ctx.Err() == nil {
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
	var payload videoRelayQueuePayload
	if json.Unmarshal(claim.QueuedPayload, &payload) != nil || payload.Prompt == "" || payload.IPPolicy == "" || len(payload.Images) > 1 {
		settle(videoRelayQueuePermissionMessage)
		return
	}
	ctx := videoRelayTrackingRequestContext(work, claim)
	ctx = WithUserAccountBlockUserID(ctx, claim.UserID)
	ctx = s.gateway.withOpenAIQuotaAutoPauseContext(ctx)
	var thresholds map[string]int
	if s.gateway.settingService != nil {
		thresholds = s.gateway.settingService.GetAccountSchedulingThresholds(ctx)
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
			concurrency := s.gateway.concurrencyService
			if concurrency == nil {
				if sources.User.Concurrency > 0 || route.account.Concurrency > 0 {
					return ErrVideoRelayQueueBusy
				}
				return nil
			}
			user, err := concurrency.acquireUserSlot(authorizeCtx, releaseContext, claim.UserID, sources.User.Concurrency)
			if err != nil {
				return err
			}
			if !user.Acquired {
				return ErrVideoRelayQueueUserBusy
			}
			releaseUser = user.ReleaseFunc
			account, err := concurrency.acquireAccountSlotWithRelease(authorizeCtx, releaseContext, route.account.ID, route.account.Concurrency)
			if err != nil {
				return err
			}
			if !account.Acquired {
				return ErrVideoRelayQueueBusy
			}
			releaseAccount = account.ReleaseFunc
			return nil
		})
		stopAuthorize()
		if err == nil && sent != nil && sent.SentAt != nil && route != nil {
			// Do not inherit the 25s preparation deadline. Cancellation stops
			// network IO; durable evidence/settlement retains the 150s bound.
			sendParent := videoRelayTrackingRequestContext(parent, claim)
			sendParent = WithUserAccountBlockUserID(sendParent, claim.UserID)
			sendCtx, cancelSend := context.WithDeadline(sendParent, sent.SentAt.Add(120*time.Second))
			finalParent := context.WithValue(context.WithoutCancel(sendParent), videoRelaySenderCleanupKey{}, true)
			finalCtx, cancelFinal := context.WithDeadline(finalParent, sent.SentAt.Add(150*time.Second))
			releaseCtx = finalCtx
			releaseOnce := sync.OnceFunc(release)
			// The original network deadline/cancellation releases real slots
			// even if handling a request header or other evidence is blocked.
			// The final deferred call also joins an already-running release.
			stopRelease := context.AfterFunc(sendCtx, releaseOnce)
			func() {
				defer cancelFinal()
				defer releaseOnce()
				defer stopRelease()
				defer cancelSend()
				// The background sender reports the result through durable task evidence, not an HTTP response.
				_, _ = s.sendGranted(finalCtx, sendCtx, nil, VideoRelayRequest{Prompt: payload.Prompt, AspectRatio: payload.AspectRatio, Images: payload.Images}, route, sent, releaseOnce)
			}()
			s.wakeQueue()
			return
		}
		release()
		switch {
		case errors.Is(err, ErrVideoRelayGrantUncertain):
			if sent != nil && sent.SentAt != nil {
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
			return // no POST, even when the grant might have committed
		case errors.Is(err, ErrVideoRelayLeaseLost):
			return
		case errors.Is(err, ErrVideoRelayNoSend):
			settle(videoRelayQueueTimeoutMessage)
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
