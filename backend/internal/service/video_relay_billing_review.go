package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"slices"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
)

type VideoRelayBillingReview struct {
	Version               int                               `json:"version"`
	AdmissionProfile      *VideoRelayEvidenceContract       `json:"admission_profile"`
	ReviewState           string                            `json:"review_state,omitempty"`
	LastAttempt           *VideoRelayBillingReviewEntry     `json:"last_attempt"`
	LastSuccess           *VideoRelayBillingReviewEntry     `json:"last_success"`
	LastVerifiedReference *VideoRelayBillingReviewReference `json:"last_verified_reference"`
}
type VideoRelayBillingReviewEntry struct {
	CheckedAt time.Time                     `json:"checked_at"`
	Outcome   string                        `json:"outcome"`
	Reason    string                        `json:"reason,omitempty"`
	Facts     *VideoRelayBillingFacts       `json:"facts,omitempty"`
	Costs     *VideoRelayBillingCostSummary `json:"costs,omitempty"`
}
type VideoRelayBillingReviewReference struct {
	CheckedAt        time.Time `json:"checked_at"`
	ContractHash     string    `json:"contract_hash"`
	ReferenceSeconds string    `json:"reference_seconds"`
}
type VideoRelayNetCheckSnapshot struct {
	Task        *VideoRelayTask
	Prior       *VideoRelayBillingReview
	ReviewJSON  []byte
	OldEvidence *VideoRelayChargeEvidence
}
type VideoRelayNetCheckSaved struct {
	Review             *VideoRelayBillingReview
	State              string
	Flags              []byte
	SettlementReadable bool
	ReviewReadable     bool
}
type VideoRelayNetCheckRepository interface {
	GetAdminNetCheck(context.Context, string) (*VideoRelayNetCheckSnapshot, error)
	SaveAdminNetCheck(context.Context, *VideoRelayNetCheckSnapshot, *VideoRelayBillingReview, *VideoRelayBillingReview) (*VideoRelayNetCheckSaved, error)
}

func (t *VideoRelayTask) EligibleForNetCheck() bool {
	return t.SentAt != nil && ValidVideoRelayUpstreamTaskID(t.UpstreamTaskID) &&
		(t.UpstreamRequestID == "" || validVideoRelayChargeRequestID(t.UpstreamRequestID)) &&
		(t.BillingState == VideoRelayCharged && t.Status == VideoRelayStatusCompleted || t.BillingState == VideoRelayRefunded && t.Status == VideoRelayStatusFailed && t.FailureReason == VideoRelayUpstreamFailed)
}

func NewVideoRelayAdmissionReview(c *VideoRelayEvidenceContract) *VideoRelayBillingReview {
	if c == nil {
		return nil
	}
	return &VideoRelayBillingReview{Version: 1, AdmissionProfile: c}
}

func DecodeVideoRelayBillingReview(raw []byte) (*VideoRelayBillingReview, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var r VideoRelayBillingReview
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&r); err != nil || r.Version != 1 {
		return nil, errors.New("invalid video billing review")
	}
	if r.AdmissionProfile != nil && (!r.AdmissionProfile.FixedNetOnly || !r.AdmissionProfile.Valid(r.AdmissionProfile.Model, r.AdmissionProfile.Resolution)) {
		return nil, errors.New("invalid fixed video billing admission")
	}
	if r.LastAttempt == nil {
		if r.ReviewState != "" || r.LastSuccess != nil || r.LastVerifiedReference != nil {
			return nil, errors.New("invalid video billing review state")
		}
	} else if !slices.Contains([]string{"verified", "alert", "unverified"}, r.ReviewState) || !validVideoRelayReviewEntry(r.LastAttempt, false) {
		return nil, errors.New("invalid video billing review state")
	}
	if r.LastSuccess != nil && !validVideoRelayReviewEntry(r.LastSuccess, true) {
		return nil, errors.New("invalid prior video net charge")
	}
	if v := r.LastVerifiedReference; v != nil && (r.AdmissionProfile != nil || v.CheckedAt.IsZero() || len(v.ContractHash) != 64 || safeVideoRelayBillingSeconds(&v.ReferenceSeconds) == nil) {
		return nil, errors.New("invalid prior video reference duration")
	}
	return &r, nil
}

func validVideoRelayReviewEntry(e *VideoRelayBillingReviewEntry, success bool) bool {
	if e == nil || e.CheckedAt.IsZero() || !slices.Contains([]string{"confirmed", "unverified"}, e.Outcome) || !validVideoRelayEvidenceReason(e.Reason) || e.Costs == nil {
		return false
	}
	if success && (e.Outcome != "confirmed" || e.Facts == nil || e.Facts.NetQuality != "final" || e.Costs.NetCost == nil) {
		return false
	}
	return true
}
func (s *VideoRelayNetCheckSnapshot) Contract() (*VideoRelayEvidenceContract, error) {
	if s.Task.HasDynamicBilling() {
		return s.Task.EvidenceContract()
	}
	if s.Prior == nil || s.Prior.AdmissionProfile == nil {
		return nil, errors.New("missing fixed billing admission")
	}
	c := s.Prior.AdmissionProfile
	if !c.FixedNetOnly || !c.Valid(s.Task.UpstreamModel, s.Task.Resolution) {
		return nil, errors.New("invalid fixed billing admission")
	}
	return c, nil
}
func (t *VideoRelayTask) billingChargedRat() *big.Rat {
	b := VideoRelayCustomerBilling(t)
	if b.ChargedAmount == nil {
		return nil
	}
	return videoRelayStoredMoneyRat(*b.ChargedAmount)
}

func videoRelayVerifiedReference(f *VideoRelayBillingFacts, c *VideoRelayEvidenceContract) *string {
	if f != nil && c != nil && !c.FixedNetOnly && f.ContractHash == c.ContractHash && f.Version == c.ExpectedVersion && f.ReferenceQuality == "verified" && f.ReferenceSeconds != nil && videoRelayRat(*f.ReferenceSeconds) != nil {
		return f.ReferenceSeconds
	}
	return nil
}

// The latest attempt never destroys the previous independently verified C or T.
func NextVideoRelayBillingReview(snapshot *VideoRelayNetCheckSnapshot, c *VideoRelayEvidenceContract, facts *VideoRelayBillingFacts, reason string, at time.Time) *VideoRelayBillingReview {
	r := &VideoRelayBillingReview{Version: 1}
	if snapshot.Prior != nil {
		*r = *snapshot.Prior
	}
	task := snapshot.Task
	success := task.BillingState == VideoRelayCharged
	costs := BuildVideoBillingCostSummary(task, c, facts, task.billingChargedRat(), nil, "", success)
	costs.StatsCost = nil
	costs.StatsCostSource = ""
	net := facts.actualCost(c)
	ref := videoRelayVerifiedReference(facts, c)
	var settlementFacts *VideoRelayBillingFacts
	if task.HasDynamicBilling() {
		if old, e := task.ReadReconciliation(); e == nil && old.Summary != nil {
			settlementFacts = old.Summary.Facts
		}
	}
	if net != nil {
		if prior := settlementFacts.actualCost(c); prior != nil {
			if net.Cmp(prior) != 0 {
				costs.flag("changed_after_settlement")
			}
		} else if r.LastSuccess != nil {
			if prior := r.LastSuccess.Facts.actualCost(c); prior != nil && net.Cmp(prior) != 0 {
				costs.flag("changed_since_check")
			}
		}
	}
	if ref != nil {
		next := videoRelayRat(*ref)
		if prior := videoRelayVerifiedReference(settlementFacts, c); prior != nil {
			if next.Cmp(videoRelayRat(*prior)) != 0 {
				costs.flag("changed_after_settlement")
			}
		} else if old := r.LastVerifiedReference; old != nil && old.ContractHash == c.ContractHash {
			if prior := videoRelayRat(old.ReferenceSeconds); prior != nil && next.Cmp(prior) != 0 {
				costs.flag("changed_since_check")
			}
		}
	}
	entry := &VideoRelayBillingReviewEntry{CheckedAt: at.UTC(), Outcome: "unverified", Reason: reason, Facts: facts, Costs: costs}
	if net != nil {
		entry.Outcome = "confirmed"
		r.LastSuccess = entry
	} else {
		costs.flag("review_unverified")
	}
	if ref != nil {
		r.LastVerifiedReference = &VideoRelayBillingReviewReference{CheckedAt: entry.CheckedAt, ContractHash: c.ContractHash, ReferenceSeconds: *ref}
	}
	r.LastAttempt = entry
	r.ReviewState = videoRelayAdminCostState(costs)
	if net == nil {
		r.ReviewState = "unverified"
	}
	return r
}

func (s *VideoRelayService) CheckUpstreamNetCharge(ctx context.Context, taskID string) (VideoRelayChargeCheckResult, error) {
	repo, ok := s.repo.(VideoRelayNetCheckRepository)
	if !ok {
		return VideoRelayChargeCheckResult{}, errors.New("video net billing repository unavailable")
	}
	snapshot, err := repo.GetAdminNetCheck(ctx, taskID)
	if err != nil {
		return VideoRelayChargeCheckResult{}, err
	}
	task := snapshot.Task
	risk := task.EligibleForChargeCheck() && (!snapshot.OldEvidence.compatible(task) || snapshot.OldEvidence.Quota != "0")
	unverified := func(reason string) (VideoRelayChargeCheckResult, error) {
		return VideoRelayChargeCheckResult{Outcome: "unverified", Reason: reason, Risk: risk}, nil
	}
	if !task.EligibleForNetCheck() {
		return VideoRelayChargeCheckResult{}, ErrVideoRelayNotFound
	}
	c, err := snapshot.Contract()
	if err != nil {
		return unverified("profile_invalid")
	}
	account, err := s.videoRelayChargeAccount(ctx, task, true)
	if errors.Is(err, ErrAccountNotFound) || account == nil && err == nil {
		return unverified("account_unavailable")
	}
	if err != nil {
		return VideoRelayChargeCheckResult{}, err
	}
	route, err := s.gateway.videoRelayRoute(account)
	if err != nil || !route.matches(task) {
		return unverified("route_changed")
	}
	observed := s.gateway.concurrencyService.RunningTracker().BindVideoOperation(ctx, task, account)
	slot, err := s.gateway.tryAcquireAccountSlot(observed, account.ID, account.Concurrency)
	if err != nil {
		return unverified("slot_unavailable")
	}
	if !slot.Acquired {
		return unverified("slot_busy")
	}
	defer releaseVideoRelaySlot(endObservedOperation(observed, slot.ReleaseFunc))
	read, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if read.Err() != nil {
		return unverified("read_failed")
	}
	f := route.queryVideoBillingFacts(read, s.gateway.httpUpstream, task, c, task.BillingState == VideoRelayCharged)
	if f.needRatio(c) && read.Err() == nil {
		f.ObservedQPU, f.RatioSubmitted = route.queryVideoBillingRatio(read, s.gateway.httpUpstream)
		if f.ObservedQPU != c.ExpectedQPU {
			if f.ObservedQPU == "" {
				f.flag("quota_ratio_unknown")
				f.Reason = "quota_ratio_unknown"
			} else {
				f.flag("quota_ratio_changed")
				f.Reason = "quota_ratio_changed"
			}
		}
	}
	at := time.Now().UTC()
	f.ReadAt = at
	next := NextVideoRelayBillingReview(snapshot, c, f, f.Reason, at)
	conflict := NextVideoRelayBillingReview(snapshot, c, nil, "conflict", at)
	saved, err := repo.SaveAdminNetCheck(ctx, snapshot, next, conflict)
	if err != nil {
		return VideoRelayChargeCheckResult{}, err
	}
	if saved == nil || saved.Review == nil || saved.Review.LastAttempt == nil {
		return VideoRelayChargeCheckResult{}, ErrVideoRelayChargeChanged
	}
	projectedTask := *task
	if !saved.SettlementReadable {
		projectedTask.BillingReconciliationRaw = nil
	}
	projectedReview := saved.Review
	if !saved.ReviewReadable {
		projectedReview = nil
	}
	check := BuildVideoRelayBillingCheck(&projectedTask, projectedReview, saved.State, saved.Flags, adminaccess.RestrictedFromContext(ctx) != nil && !adminaccess.GlobalVideo(ctx), true)
	return VideoRelayChargeCheckResult{Outcome: saved.Review.LastAttempt.Outcome, Reason: saved.Review.LastAttempt.Reason, Risk: risk, BillingCheck: check}, nil
}
