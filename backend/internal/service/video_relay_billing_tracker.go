package service

import (
	"context"
	"errors"
	"time"
)

// Foreground callers only persist a reliable completion. They never acquire
// an evidence budget or query the provider's financial log.
func (s *VideoRelayService) observeVideoBillingCompletion(ctx context.Context, task *VideoRelayTask, obs *VideoRelayStatusIDObservation) *VideoRelayTask {
	if task.BillingPending() {
		return task
	}
	repo, ok := s.repo.(VideoRelayReconciliationRepository)
	if !ok {
		return task
	}
	writeCtx, cancel := videoRelayWriteContext(ctx)
	defer cancel()
	updated, err := repo.MarkVideoBillingCompletion(writeCtx, task, obs, false, false)
	if err != nil || updated == nil {
		return s.readPersisted(ctx, task)
	}
	return updated
}

func (t *VideoRelayTracker) observeTrackedVideoCompletion(work, upstream, cleanup context.Context, claim *VideoRelayTask, route *videoRelayRoute, obs *VideoRelayStatusIDObservation) {
	repo, ok := t.relay.repo.(VideoRelayReconciliationRepository)
	if !ok {
		return
	}
	c, err := claim.EvidenceContract()
	authorize := err == nil && route != nil && upstream.Err() == nil
	qualificationStart := time.Now()
	updated, e := repo.MarkVideoBillingCompletion(work, claim, obs, authorize, authorize && c.QuotaSource == "status")
	if e != nil || updated == nil {
		return
	}
	if err != nil {
		t.settleReconciledVideo(work, cleanup, updated, &VideoRelayReconcileDecision{Reason: "profile_invalid"}, nil)
		return
	}
	if authorize {
		t.readVideoReconciliation(work, upstream, cleanup, updated, route, qualificationStart)
		return
	}
	t.finish(work, updated, VideoRelayTrackingFinish{})
}

func (t *VideoRelayTracker) trackBillingPending(work, upstream, cleanup context.Context, claim *VideoRelayTask) {
	state, err := claim.ReadReconciliation()
	c, contractErr := claim.EvidenceContract()
	if err != nil || contractErr != nil {
		t.settleReconciledVideo(work, cleanup, claim, &VideoRelayReconcileDecision{Reason: "configuration_invalid"}, nil)
		return
	}
	validSaved := claim.ReconcileFactsValid(state.Facts, state.LogAttempts)
	exhausted := claim.ReconcileBudgetExhausted(claim.TrackingStartedAt)
	if validSaved && (state.Facts.canDecide(c) || exhausted) {
		t.settleReconciledVideo(work, cleanup, claim, &VideoRelayReconcileDecision{Facts: state.Facts, Reason: state.Facts.Reason, Attempt: state.Facts.Attempt, Saved: true}, nil)
		return
	}
	if exhausted {
		reason := state.Reason
		if reason == "" {
			reason = "billing_budget_exhausted"
		}
		t.settleReconciledVideo(work, cleanup, claim, &VideoRelayReconcileDecision{Reason: reason}, nil)
		return
	}
	route, release, routeErr := t.originalTrackingRoute(upstream, cleanup, claim)
	if release != nil {
		defer release()
	}
	if errors.Is(routeErr, ErrAccountNotFound) {
		t.settle(work, cleanup, claim, claim, VideoRelaySettlement{FailureReason: VideoRelayAccountDeleted})
		return
	}
	if routeErr != nil || route == nil || upstream.Err() != nil {
		t.finish(work, claim, VideoRelayTrackingFinish{Retry: true, Reconciliation: &VideoRelayReconcileFinish{Attempt: state.LogAttempts, Reason: "route_or_slot_unavailable"}})
		return
	}
	repo, ok := t.relay.repo.(VideoRelayReconciliationRepository)
	if !ok {
		return
	}
	qualificationStart := time.Now()
	updated, err := repo.ReserveVideoReconcileAttempt(work, claim, c.QuotaSource == "status")
	if err != nil || updated == nil {
		t.finish(work, claim, VideoRelayTrackingFinish{Retry: true})
		return
	}
	t.readVideoReconciliation(work, upstream, cleanup, updated, route, qualificationStart)
}

func (t *VideoRelayTracker) readVideoReconciliation(work, upstream, cleanup context.Context, claim *VideoRelayTask, route *videoRelayRoute, qualificationStart time.Time) {
	c, contractErr := claim.EvidenceContract()
	state, stateErr := claim.ReadReconciliation()
	if contractErr != nil || stateErr != nil || claim.TrackingLease == nil || claim.BillingCompletionObservedAt == nil || claim.BillingGrantedAt.IsZero() || state.LogAttempts < 1 {
		t.settleReconciledVideo(work, cleanup, claim, &VideoRelayReconcileDecision{Reason: "configuration_invalid"}, nil)
		return
	}
	attempt := state.LogAttempts
	end := claim.BillingCompletionObservedAt.Add(VideoRelayBillingWindow)
	if claim.TrackingLease.Before(end) {
		end = *claim.TrackingLease
	}
	remaining := end.Sub(claim.BillingGrantedAt)
	// Include DB and local preparation time, and never extend the original
	// upstream deadline or issue a request after the lease expires.
	readCtx, cancel := context.WithDeadline(upstream, qualificationStart.Add(remaining))
	defer cancel()
	f := unknownVideoRelayFacts(c, "read_failed")
	ratioOwner := state.RatioOwnerAttempt != nil && *state.RatioOwnerAttempt == attempt
	ratioCalled := false
	if readCtx.Err() == nil {
		f = route.queryVideoBillingFacts(readCtx, t.relay.gateway.httpUpstream, claim, c, true)
		if readCtx.Err() == nil && f.needRatio(c) && ratioOwner {
			f.ObservedQPU, ratioCalled = route.queryVideoBillingRatio(readCtx, t.relay.gateway.httpUpstream)
			f.RatioSubmitted = ratioCalled
			if f.ObservedQPU != c.ExpectedQPU {
				if f.ObservedQPU != "" {
					f.flag("quota_ratio_changed")
					if f.ReferenceQuality != "verified" {
						f.Reason = "quota_ratio_changed"
					}
				} else {
					f.flag("quota_ratio_unknown")
					if f.ReferenceQuality != "verified" {
						f.Reason = "quota_ratio_unknown"
					}
				}
			}
		}
	}
	// Reject responses completed outside the authorized deadline. A ratio
	// failure doesn't erase valid reference seconds that arrived in time.
	if readCtx.Err() != nil && f.Reason == "read_failed" {
		f = unknownVideoRelayFacts(c, "read_failed")
	}
	f.Attempt = attempt
	f.ObservedAt = claim.BillingGrantedAt
	f.ReadAt = time.Now().UTC()
	finish := &VideoRelayReconcileFinish{Attempt: attempt, Facts: f, Reason: f.Reason, ReleaseRatio: ratioOwner && !ratioCalled}
	if !claim.ReconcileFactsValid(f, state.LogAttempts) {
		finish.Facts = nil
		finish.Reason = "invalid_evidence"
	}
	if finish.Facts != nil && (f.canDecide(c) || state.LogAttempts >= videoRelayBillingAttempts) {
		t.settleReconciledVideo(work, cleanup, claim, &VideoRelayReconcileDecision{Facts: f, Attempt: attempt, Reason: f.Reason}, finish)
		return
	}
	if state.LogAttempts >= videoRelayBillingAttempts {
		t.settleReconciledVideo(work, cleanup, claim, &VideoRelayReconcileDecision{Attempt: attempt, Reason: "billing_budget_exhausted"}, finish)
		return
	}
	t.finish(work, claim, VideoRelayTrackingFinish{Retry: true, Reconciliation: finish})
}

func (t *VideoRelayTracker) settleReconciledVideo(work, cleanup context.Context, claim *VideoRelayTask, decision *VideoRelayReconcileDecision, finish *VideoRelayReconcileFinish) {
	amounts, _ := CalculateVideoRelayReconcileDecision(claim, decision)
	change := VideoRelaySettlement{Completed: true, Amounts: &amounts, Reconciliation: decision}
	write, cancel := videoRelayWriteContext(work)
	_, result, err := t.relay.settleVideoRelay(write, cleanup, claim, change)
	cancel()
	if err == nil && result != nil && result.Applied {
		return
	}
	// Preserve completed evidence under the same still-owned lease if
	// settlement couldn't commit. Subsequent attempts reuse it without GET.
	t.finish(work, claim, VideoRelayTrackingFinish{Retry: true, Reconciliation: finish})
}
