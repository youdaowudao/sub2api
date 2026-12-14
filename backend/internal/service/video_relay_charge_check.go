package service

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/shopspring/decimal"
)

// Evidence is kept separately from ordinary task scans. Neither its identifiers
// nor the original provider payload are part of the administrator's response.
type VideoRelayChargeEvidence struct {
	CheckedAt      time.Time                `json:"checked_at"`
	Quota          string                   `json:"quota"`
	Match          string                   `json:"match"`
	RequestID      string                   `json:"request_id"`
	TaskID         string                   `json:"task_id"`
	Model          string                   `json:"model"`
	PathKind       string                   `json:"path_kind"`
	RecordTime     int64                    `json:"record_time,omitempty"`
	Coverage       videoRelayChargeCoverage `json:"coverage"`
	QuotaPerUnit   string                   `json:"quota_per_unit,omitempty"`
	DisplayType    string                   `json:"display_type,omitempty"`
	RatioCheckedAt *time.Time               `json:"ratio_checked_at,omitempty"`
}

type VideoRelayChargeSnapshot struct {
	Task     *VideoRelayTask
	Evidence *VideoRelayChargeEvidence
	// Exact database JSONB value, including NULL, for compare-and-swap.
	EvidenceJSON []byte
}

type VideoRelayChargeSummary struct {
	CheckedAt             time.Time  `json:"checked_at"`
	Quota                 string     `json:"quota"`
	QuotaPerUnit          string     `json:"quota_per_unit,omitempty"`
	DisplayType           string     `json:"display_type,omitempty"`
	RatioCheckedAt        *time.Time `json:"ratio_checked_at,omitempty"`
	Amount                string     `json:"amount,omitempty"`
	BelowDisplayPrecision bool       `json:"below_display_precision,omitempty"`
}

type VideoRelayChargeCheckResult struct {
	Outcome             string                   `json:"outcome"`
	Reason              string                   `json:"reason,omitempty"`
	UpstreamChargeCheck *VideoRelayChargeSummary `json:"upstream_charge_check,omitempty"`
	Risk                bool                     `json:"risk"`
	BillingCheck        *VideoRelayBillingCheck  `json:"billing_check,omitempty"`
}

var ErrVideoRelayChargeChanged = errors.New("video task or previous verification changed")

func (e *VideoRelayChargeEvidence) Summary() *VideoRelayChargeSummary {
	if e == nil {
		return nil
	}
	s := &VideoRelayChargeSummary{CheckedAt: e.CheckedAt, Quota: e.Quota}
	quota, err := strconv.ParseInt(e.Quota, 10, 64)
	ratio, ratioErr := strconv.ParseInt(e.QuotaPerUnit, 10, 64)
	if err == nil && quota > 0 && ratioErr == nil && ratio > 0 && e.RatioCheckedAt != nil {
		s.QuotaPerUnit, s.DisplayType, s.RatioCheckedAt = e.QuotaPerUnit, e.DisplayType, e.RatioCheckedAt
		numerator, denominator := decimal.NewFromInt(quota), decimal.NewFromInt(ratio)
		s.BelowDisplayPrecision = numerator.Mul(decimal.NewFromInt(100000000)).LessThan(denominator)
		s.Amount = numerator.DivRound(denominator, 8).String()
	}
	return s
}

func validVideoRelayChargeRequestID(id string) bool {
	return len(id) > 0 && len(id) <= 128 && utf8.ValidString(id) &&
		!strings.ContainsAny(id, "\x00\uFFFD")
}

type videoRelayChargeIDs struct{ request, task string }

func videoRelayStoredChargeIDs(task *VideoRelayTask) videoRelayChargeIDs {
	var ids videoRelayChargeIDs
	if validVideoRelayChargeRequestID(task.UpstreamRequestID) {
		ids.request = task.UpstreamRequestID
	}
	if ValidVideoRelayUpstreamTaskID(task.UpstreamTaskID) {
		ids.task = task.UpstreamTaskID
	}
	return ids
}

func (a videoRelayChargeIDs) matches(b videoRelayChargeIDs) bool {
	return a.request != "" && a.request == b.request || a.task != "" && a.task == b.task
}

func (a videoRelayChargeIDs) conflicts(b videoRelayChargeIDs) bool {
	return a.request != "" && b.request != "" && a.request != b.request ||
		a.task != "" && b.task != "" && a.task != b.task
}

func (e *VideoRelayChargeEvidence) ids() videoRelayChargeIDs {
	return videoRelayChargeIDs{e.RequestID, e.TaskID}
}

func (e *VideoRelayChargeEvidence) compatible(task *VideoRelayTask) bool {
	if e == nil || task.UpstreamRequestID != "" && !validVideoRelayChargeRequestID(task.UpstreamRequestID) {
		return false
	}
	ids := videoRelayStoredChargeIDs(task)
	return ids.matches(e.ids()) && !ids.conflicts(e.ids())
}

func (e *VideoRelayChargeEvidence) sameRecord(prior *VideoRelayChargeEvidence) bool {
	return prior != nil && e.RequestID == prior.RequestID && e.TaskID == prior.TaskID &&
		e.Model == prior.Model && e.PathKind == prior.PathKind && e.RecordTime == prior.RecordTime && e.Quota == prior.Quota
}

func (task *VideoRelayTask) EligibleForChargeCheck() bool {
	if task.BillingState != VideoRelayRefunded || task.SentAt == nil {
		return false
	}
	switch task.FailureReason {
	case VideoRelayUpstreamRejected, VideoRelayUnconfirmed, VideoRelayTrackingExpired,
		VideoRelayAccountDeleted, VideoRelayAPIKeyDeleted, VideoRelayUserDeleted:
		return true
	default:
		return false
	}
}

type videoRelayChargeCoverage struct {
	Count   int   `json:"count"`
	Total   *int  `json:"total,omitempty"`
	HasMore *bool `json:"has_more,omitempty"`
}

type videoRelayChargeObservation struct {
	VideoRelayChargeRecord
	kind       int
	quota      int64
	validQuota bool
	recordTime int64
}

func (r videoRelayChargeObservation) ids() videoRelayChargeIDs {
	return videoRelayChargeIDs{r.RequestID, r.TaskID}
}

// selectVideoRelayCharge never uses an observed or previously inferred number
// to prove a new match. Such a number can only challenge a confirmation.
func selectVideoRelayCharge(task *VideoRelayTask, previous *VideoRelayChargeEvidence, path string, rows []videoRelayChargeObservation, coverage videoRelayChargeCoverage) (*VideoRelayChargeEvidence, string) {
	current := videoRelayStoredChargeIDs(task)
	prior := videoRelayChargeIDs{}
	if previous.compatible(task) {
		prior = previous.ids()
	}
	var chosen *videoRelayChargeObservation
	matchCount := 0
	matchedNonConsumption := false
	matchedConsumption := false
	conflict := false
	incomplete := false
	for i := range rows {
		row := &rows[i]
		ids := row.ids()
		direct := current.matches(ids)
		if !direct && !prior.matches(ids) {
			continue
		}
		matchCount++
		if row.kind != 2 {
			matchedNonConsumption = true
			continue
		}
		matchedConsumption = true
		if current.conflicts(ids) || prior.conflicts(ids) {
			conflict = true
			continue
		}
		if row.Model == "" || row.Path == "" {
			incomplete = true
			continue
		}
		if row.Model != task.UpstreamModel || row.Path != path && row.Path != videoRelayCollectionPath {
			conflict = true
			continue
		}
		if direct {
			chosen = row
		}
	}
	if incomplete {
		return nil, "incomplete"
	}
	if conflict || matchedConsumption && matchCount > 1 || matchedNonConsumption && prior != (videoRelayChargeIDs{}) {
		return nil, "conflict"
	}
	if chosen == nil {
		return nil, "no_record"
	}
	// The consumption row may reveal an additional, not yet saved ID.
	for i := range rows {
		if &rows[i] != chosen && chosen.ids().matches(rows[i].ids()) {
			return nil, "conflict"
		}
	}
	if !chosen.validQuota {
		return nil, "invalid_quota"
	}
	match := "task_id"
	if current.request != "" && current.request == chosen.RequestID {
		match = "request_id"
		if current.task != "" && current.task == chosen.TaskID {
			match = "both"
		}
	}
	pathKind := "collection"
	if chosen.Path == videoRelayCollectionPath {
		pathKind = "standard"
	}
	return &VideoRelayChargeEvidence{
		CheckedAt: time.Now().UTC(), Quota: strconv.FormatInt(chosen.quota, 10), Match: match,
		RequestID: chosen.RequestID, TaskID: chosen.TaskID, Model: chosen.Model,
		PathKind: pathKind, RecordTime: chosen.recordTime, Coverage: coverage,
	}, ""
}

// CheckUpstreamCharge is an isolated administrator action. It never calls
// submission, tracking, settlement, or ordinary usage/balance mutation methods.
func (s *VideoRelayService) videoRelayChargeAccount(ctx context.Context, task *VideoRelayTask, netCheck bool) (*Account, error) {
	reader, ok := s.gateway.accountRepo.(videoRelayRouteReader)
	if !ok {
		return nil, errors.New("video charge account reader unavailable")
	}
	var account *Account
	var err error
	if adminaccess.RestrictedFromContext(ctx) != nil && !(adminaccess.GlobalVideo(ctx) && (netCheck || task.EligibleForChargeCheck())) {
		scopedReader, ok := s.gateway.accountRepo.(interface {
			GetScopedVideoRelayAccount(context.Context, int64, int64) (*Account, error)
		})
		if !ok {
			return nil, errors.New("scoped video charge account reader unavailable")
		}
		account, err = scopedReader.GetScopedVideoRelayAccount(ctx, task.AccountID, task.GroupID)
	} else {
		account, err = reader.GetVideoRelayAccount(ctx, task.AccountID)
	}
	return account, err
}

func (s *VideoRelayService) CheckUpstreamCharge(ctx context.Context, taskID string) (VideoRelayChargeCheckResult, error) {
	snapshot, err := s.repo.GetAdminChargeCheck(ctx, taskID)
	if err != nil {
		return VideoRelayChargeCheckResult{}, err
	}
	task := snapshot.Task
	scoped := adminaccess.RestrictedFromContext(ctx) != nil
	originalRisk := task.EligibleForChargeCheck()
	risk := originalRisk && (!snapshot.Evidence.compatible(task) || snapshot.Evidence.Quota != "0")
	unverified := func(reason string) (VideoRelayChargeCheckResult, error) {
		return VideoRelayChargeCheckResult{Outcome: "unverified", Reason: reason, Risk: risk}, nil
	}
	if (!scoped && !originalRisk) || (scoped && !task.EligibleForScopedChargeCheck()) {
		return VideoRelayChargeCheckResult{}, ErrVideoRelayNotFound
	}
	ids := videoRelayStoredChargeIDs(task)
	if task.UpstreamRequestID != "" && !validVideoRelayChargeRequestID(task.UpstreamRequestID) || ids == (videoRelayChargeIDs{}) {
		return unverified("missing_identifier")
	}
	account, err := s.videoRelayChargeAccount(ctx, task, false)
	if errors.Is(err, ErrAccountNotFound) {
		return unverified("account_unavailable")
	}
	if err != nil {
		return VideoRelayChargeCheckResult{}, err
	}
	if account == nil {
		return unverified("account_unavailable")
	}
	if ctx.Err() != nil {
		return unverified("read_failed")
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
	readCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if readCtx.Err() != nil {
		return unverified("read_failed")
	}
	rows, coverage, reason := route.queryChargeObservations(videoRelayTrackingRequestContext(readCtx, task), s.gateway.httpUpstream)
	if reason != "" {
		return unverified(reason)
	}
	evidence, reason := selectVideoRelayCharge(task, snapshot.Evidence, route.collection.EscapedPath(), rows, coverage)
	switch reason {
	case "no_record":
		return VideoRelayChargeCheckResult{Outcome: "no_record", Reason: reason, Risk: risk}, nil
	case "conflict":
		if snapshot.Evidence == nil {
			return unverified(reason)
		}
	case "":
		if evidence.Quota != "0" {
			if readCtx.Err() == nil {
				evidence.QuotaPerUnit, evidence.DisplayType = route.queryChargeRatio(readCtx, s.gateway.httpUpstream)
				if evidence.QuotaPerUnit != "" {
					now := time.Now().UTC()
					evidence.RatioCheckedAt = &now
				}
			}
			if evidence.QuotaPerUnit == "" && evidence.sameRecord(snapshot.Evidence) && snapshot.Evidence.compatible(task) {
				evidence.QuotaPerUnit, evidence.DisplayType, evidence.RatioCheckedAt = snapshot.Evidence.QuotaPerUnit, snapshot.Evidence.DisplayType, snapshot.Evidence.RatioCheckedAt
			}
		}
	default:
		return unverified(reason)
	}
	// The network time limit may have expired during the optional ratio read;
	// preserve the verified charge using the original request context.
	hadEvidence := snapshot.Evidence != nil
	saved, belongsElsewhere, err := s.repo.SaveAdminChargeCheck(ctx, snapshot, evidence)
	if err != nil {
		return VideoRelayChargeCheckResult{}, err
	}
	if saved == nil {
		if hadEvidence {
			return VideoRelayChargeCheckResult{Outcome: "invalidated", Reason: "conflict", Risk: originalRisk}, nil
		}
		if belongsElsewhere {
			return unverified("conflict")
		}
		return VideoRelayChargeCheckResult{}, ErrVideoRelayChargeChanged
	}
	summary := saved.Summary()
	result := VideoRelayChargeCheckResult{Outcome: "confirmed", UpstreamChargeCheck: summary, Risk: originalRisk && saved.Quota != "0"}
	if scoped {
		result.Reason = ScopedChargeCheckReason(summary)
	}
	return result, nil
}
