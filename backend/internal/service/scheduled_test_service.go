package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/robfig/cron/v3"
)

var scheduledTestCronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

// The HTTP handlers mark calls from non-JWT identities. The principal check
// additionally protects direct service calls made with a management key context.
type scheduledSingleOnlyKey struct{}
type publicScheduledResultsKey struct{}
type fullScheduledPlansReadKey struct{}

func WithSingleScheduledPlans(ctx context.Context) context.Context {
	return context.WithValue(ctx, scheduledSingleOnlyKey{}, true)
}
func SingleScheduledPlansOnly(ctx context.Context) bool {
	if adminaccess.StandardAccountPrincipal(ctx) != nil {
		return false
	}
	v, _ := ctx.Value(scheduledSingleOnlyKey{}).(bool)
	return v || adminaccess.FromContext(ctx) != nil
}

// WithFullScheduledPlansRead is used by authenticated site-wide management key
// GET handlers. It does not change the shared single-plan write restrictions.
func WithFullScheduledPlansRead(ctx context.Context) context.Context {
	return context.WithValue(ctx, fullScheduledPlansReadKey{}, true)
}
func SingleScheduledPlansForRead(ctx context.Context) bool {
	full, _ := ctx.Value(fullScheduledPlansReadKey{}).(bool)
	return SingleScheduledPlansOnly(ctx) && (!full || adminaccess.RestrictedFromContext(ctx) != nil)
}
func WithPublicScheduledResults(ctx context.Context) context.Context {
	return context.WithValue(ctx, publicScheduledResultsKey{}, true)
}
func PublicScheduledResultsOnly(ctx context.Context) bool {
	v, _ := ctx.Value(publicScheduledResultsKey{}).(bool)
	return v || SingleScheduledPlansForRead(ctx)
}

// ScheduledTestService provides CRUD operations for scheduled test plans and results.
type ScheduledTestService struct {
	planRepo    ScheduledTestPlanRepository
	resultRepo  ScheduledTestResultRepository
	accountRepo AccountRepository
	startManual manualWhitelistStarter
}

// NewScheduledTestService creates a new ScheduledTestService.
func NewScheduledTestService(
	planRepo ScheduledTestPlanRepository,
	resultRepo ScheduledTestResultRepository,
	accountRepo AccountRepository,
) *ScheduledTestService {
	return &ScheduledTestService{planRepo: planRepo, resultRepo: resultRepo, accountRepo: accountRepo}
}

func (s *ScheduledTestService) whitelistRepo() (ScheduledWhitelistRepo, error) {
	repo, ok := s.planRepo.(ScheduledWhitelistRepo)
	if !ok {
		return nil, fmt.Errorf("whitelist test storage unavailable")
	}
	return repo, nil
}

func requireWhitelistManagement(ctx context.Context) error {
	if SingleScheduledPlansOnly(ctx) {
		return infraerrors.New(403, "WHITELIST_TEST_ADMIN_REQUIRED", "Only signed-in administrators can manage whitelist tests")
	}
	return nil
}

// CreatePlan validates the cron expression, computes next_run_at, and persists the plan.
func (s *ScheduledTestService) CreatePlan(ctx context.Context, plan *ScheduledTestPlan) (*ScheduledTestPlan, error) {
	if plan.Kind == "" {
		plan.Kind = ScheduledTestSingle
	}
	if plan.Kind != ScheduledTestSingle && plan.Kind != ScheduledTestWhitelistPeriodic {
		return nil, infraerrors.BadRequest("INVALID_SCHEDULED_TEST_KIND", "Choose a single model or all saved whitelist models")
	}
	if plan.IsWhitelistBatch() {
		if err := requireWhitelistManagement(ctx); err != nil {
			return nil, err
		}
		plan.ModelID = ""
		plan.AutoRecover = false
	}
	if !plan.IsWhitelistBatch() {
		if err := s.authorizeStandardTarget(ctx, plan.AccountID, false); err != nil {
			return nil, err
		}
	}
	nextRun, err := computeNextRun(plan.CronExpression, time.Now())
	if err != nil {
		if adminaccess.StandardAccountPrincipal(ctx) != nil || plan.IsWhitelistBatch() {
			return nil, infraerrors.BadRequest("INVALID_SCHEDULED_TEST_CRON", fmt.Sprintf("invalid cron expression: %s", err))
		}
		return nil, fmt.Errorf("invalid cron expression: %w", err)
	}
	plan.NextRunAt = &nextRun
	if plan.MaxResults <= 0 {
		plan.MaxResults = 50
	}
	if plan.IsWhitelistBatch() {
		repo, err := s.whitelistRepo()
		if err != nil {
			return nil, err
		}
		return repo.CreateWhitelistPlan(ctx, plan)
	}
	return s.planRepo.Create(ctx, plan)
}

// GetPlan retrieves a visible non-manual plan by ID. Manual runs can only be
// resolved by account on the dedicated endpoint.
func (s *ScheduledTestService) GetPlan(ctx context.Context, id int64) (*ScheduledTestPlan, error) {
	plan, err := s.planRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if plan == nil || plan.Kind == ScheduledTestWhitelistManual || (SingleScheduledPlansOnly(ctx) && plan.IsWhitelistBatch()) {
		return nil, ErrAccountNotFound
	}
	return plan, nil
}

// ListPlansByAccount returns the visible periodic plans for a given account.
func (s *ScheduledTestService) ListPlansByAccount(ctx context.Context, accountID int64) ([]*ScheduledTestPlan, error) {
	if err := s.authorizeStandardTarget(ctx, accountID, false); err != nil {
		return nil, err
	}
	plans, err := s.planRepo.ListByAccountID(ctx, accountID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(plans, func(p *ScheduledTestPlan) bool {
		return p == nil || p.Kind == ScheduledTestWhitelistManual || (SingleScheduledPlansForRead(ctx) && p.IsWhitelistBatch())
	}), nil
}

// UpdatePlan validates cron and updates the plan. The stored kind is immutable.
func (s *ScheduledTestService) UpdatePlan(ctx context.Context, plan *ScheduledTestPlan) (*ScheduledTestPlan, error) {
	if plan.Kind == ScheduledTestWhitelistManual {
		return nil, ErrAccountNotFound
	}
	if plan.IsWhitelistBatch() {
		if err := requireWhitelistManagement(ctx); err != nil {
			return nil, err
		}
	}
	nextRun, err := computeNextRun(plan.CronExpression, time.Now())
	if err != nil {
		if plan.IsWhitelistBatch() {
			return nil, infraerrors.BadRequest("INVALID_SCHEDULED_TEST_CRON", fmt.Sprintf("invalid cron expression: %s", err))
		}
		return nil, fmt.Errorf("invalid cron expression: %w", err)
	}
	plan.NextRunAt = &nextRun
	if plan.IsWhitelistBatch() {
		return s.controlWhitelistPlan(ctx, plan, false)
	}
	return s.planRepo.Update(ctx, plan)
}

// DeletePlan removes a plan and its results. Preserve the original single-plan
// delete (one statement); only look up a non-single plan to run its controls.
func (s *ScheduledTestService) DeletePlan(ctx context.Context, id int64) error {
	if err := s.authorizeStandardTarget(ctx, id, true); err != nil {
		return err
	}
	resolver, ok := s.planRepo.(interface {
		DeleteSingleOrFindBatch(context.Context, int64) (*ScheduledTestPlan, error)
	})
	if !ok {
		return s.planRepo.Delete(ctx, id)
	}
	p, err := resolver.DeleteSingleOrFindBatch(ctx, id)
	if err != nil || p == nil {
		return err
	}
	if SingleScheduledPlansOnly(ctx) || p.Kind != ScheduledTestWhitelistPeriodic {
		return ErrAccountNotFound
	}
	p.Enabled = false
	_, err = s.controlWhitelistPlan(ctx, p, true)
	return err
}

// ListResults returns visible plan history. The repository excludes manual runs
// and unauthorized kinds in the same existing results query.
func (s *ScheduledTestService) ListResults(ctx context.Context, planID int64, limit int) ([]*ScheduledTestResult, error) {
	if err := s.authorizeStandardTarget(ctx, planID, true); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 50
	}
	return s.resultRepo.ListByPlanID(WithPublicScheduledResults(ctx), planID, limit)
}

// SaveResult inserts a result and prunes old entries beyond maxResults.
func (s *ScheduledTestService) SaveResult(ctx context.Context, planID int64, maxResults int, result *ScheduledTestResult) error {
	result.PlanID = planID
	if _, err := s.resultRepo.Create(ctx, result); err != nil {
		return err
	}
	return s.resultRepo.PruneOldResults(ctx, planID, maxResults)
}

// ComputeScheduledTestNextRun allows a repository finishing a round under the
// account lock to use the current interval if a concurrent edit replaced it.
func ComputeScheduledTestNextRun(cronExpr string, from time.Time) (time.Time, error) {
	return computeNextRun(cronExpr, from)
}

func computeNextRun(cronExpr string, from time.Time) (time.Time, error) {
	sched, err := scheduledTestCronParser.Parse(cronExpr)
	if err != nil {
		return time.Time{}, err
	}
	return sched.Next(from), nil
}

func (s *ScheduledTestService) authorizeStandardTarget(ctx context.Context, id int64, plan bool) error {
	if adminaccess.StandardAccountPrincipal(ctx) == nil {
		return nil
	}
	reader, ok := s.planRepo.(interface {
		AuthorizeStandardScheduledTarget(context.Context, int64, bool) error
	})
	if !ok {
		return ErrAccountNotFound
	}
	return reader.AuthorizeStandardScheduledTarget(ctx, id, plan)
}

// EnabledScheduleAccountIDs projects the real enabled periodic plans for a page.
func (s *ScheduledTestService) EnabledScheduleAccountIDs(ctx context.Context, ids []int64, restricted bool) (map[int64]bool, error) {
	repo, err := s.whitelistRepo()
	if err != nil {
		return nil, err
	}
	return repo.EnabledScheduleAccountIDs(ctx, ids, restricted || SingleScheduledPlansOnly(ctx))
}

func (s *ScheduledTestService) controlWhitelistPlan(ctx context.Context, plan *ScheduledTestPlan, remove bool) (*ScheduledTestPlan, error) {
	repo, err := s.whitelistRepo()
	if err != nil {
		return nil, err
	}
	updated, changed, err := repo.ControlWhitelistPlan(ctx, plan, remove)
	if err != nil {
		return nil, err
	}
	if changed {
		s.syncWhitelistSnapshot(ctx, plan.AccountID)
	}
	return updated, nil
}

func (s *ScheduledTestService) syncWhitelistSnapshot(ctx context.Context, accountID int64) {
	if syncer, ok := s.accountRepo.(interface {
		SyncScheduledWhitelistSnapshot(context.Context, int64)
	}); ok {
		syncer.SyncScheduledWhitelistSnapshot(ctx, accountID)
	}
}

// ManualWhitelistRunView carries only safe, actionable result data. The frozen
// connection proof and worker lease are never serialized into the public view.
type ManualWhitelistRunView struct {
	Plan                *ScheduledTestPlan   `json:"plan"`
	Result              *ScheduledTestResult `json:"result"`
	Applicable          bool                 `json:"applicable"`
	RemoveModels        []string             `json:"remove_models"`
	ScopeRevision       string               `json:"scope_revision,omitempty"`
	ApplyReason         string               `json:"apply_reason,omitempty"`
	TestableModels      *[]string            `json:"testable_models,omitempty"`
	SupportsDraftModels bool                 `json:"supports_draft_models"`
}

func newManualWhitelistRunView() *ManualWhitelistRunView {
	return &ManualWhitelistRunView{RemoveModels: []string{}, ApplyReason: "not_started", SupportsDraftModels: true}
}

// StartManualWhitelistRun starts immediately or returns the current run. The
// registered runner owns execution after the creation transaction commits;
// progress is independent of the initiating browser request.
func (s *ScheduledTestService) StartManualWhitelistRun(ctx context.Context, accountID int64, requested ...ManualWhitelistStartOptions) (*ManualWhitelistRunView, error) {
	if err := requireWhitelistManagement(ctx); err != nil {
		return nil, err
	}
	options := ManualWhitelistStartOptions{Concurrency: ManualWhitelistDefaultConcurrency}
	if len(requested) > 0 {
		options = requested[0]
	}
	if err := validateManualWhitelistOptions(options); err != nil {
		return nil, infraerrors.BadRequest("INVALID_TEST_CONCURRENCY", err.Error())
	}
	if err := validateManualDraftWhitelistOptions(options); err != nil {
		return nil, infraerrors.BadRequest("INVALID_MANUAL_TEST", err.Error())
	}
	if s.startManual == nil {
		return nil, infraerrors.New(503, "WHITELIST_RUNNER_UNAVAILABLE", "测试服务尚未就绪，本次未启动，请稍后重试")
	}
	return s.startManual(ctx, accountID, options)
}

// GetManualWhitelistRun returns the active or most recent complete round and
// computes applicability from the current persisted account, not a browser draft.
func (s *ScheduledTestService) GetManualWhitelistRun(ctx context.Context, accountID int64) (*ManualWhitelistRunView, error) {
	if SingleScheduledPlansForRead(ctx) {
		return nil, requireWhitelistManagement(ctx)
	}
	repo, err := s.whitelistRepo()
	if err != nil {
		return nil, err
	}
	view := newManualWhitelistRunView()
	plan, err := repo.GetManualWhitelistPlan(ctx, accountID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if plan != nil && (plan.Enabled || plan.BatchState != nil) {
		return SafeManualWhitelistView(plan), nil
	}
	a, err := s.accountRepo.GetByID(ctx, accountID)
	if err != nil {
		return nil, err
	}
	if err := StandardAccountAccess(ctx, a); err != nil {
		return nil, err
	}
	if a == nil {
		return nil, ErrAccountNotFound
	}
	models := append([]string{}, WhitelistTextTestModels(a)...)
	view.TestableModels = &models
	view.Plan = plan
	if plan == nil {
		return view, nil
	}
	if plan.LastRunAt == nil {
		view.ApplyReason = "no_result"
		return view, nil
	}
	results, err := s.resultRepo.ListByPlanID(ctx, plan.ID, 1)
	if err != nil {
		return nil, err
	}
	if len(results) == 0 || results[0].BatchDetails == nil {
		view.ApplyReason = "no_result"
		return view, nil
	}
	view.Result = results[0]
	remove, reason := ManualWhitelistRemovalModels(a, view.Result.BatchDetails)
	view.ApplyReason = reason
	if reason == "" {
		view.Applicable = true
		view.RemoveModels = remove
		view.ScopeRevision = view.Result.BatchDetails.ScopeRevision
	}
	return view, nil
}

// ManualWhitelistRemovalModels implements the same fail-closed eligibility for
// displaying the draft filter and validating the later locked account save.
func ManualWhitelistRemovalModels(a *Account, b *WhitelistBatchState) ([]string, string) {
	if b == nil || b.Cancelled || HasWhitelistInFlight(b) || b.LeaseToken != "" || b.LeaseUntil != nil {
		return nil, "cancelled"
	}
	if a == nil || b.ScopeRevision == "" || b.ConnectionProof == "" || a.ScheduledWhitelistState().ScopeRevision != b.ScopeRevision || WhitelistConnectionProof(a) != b.ConnectionProof {
		return nil, "stale"
	}
	var actual []string
	remove := []string{}
	success := false
	for _, row := range b.Models {
		if row.Status == "skipped" && len(row.Attempts) == 0 {
			continue
		}
		actual = append(actual, row.Model)
		switch row.Status {
		case "success":
			if (len(row.Attempts) != 1 && len(row.Attempts) != 2) || row.Attempts[len(row.Attempts)-1].Status != "success" || (len(row.Attempts) == 2 && row.Attempts[0].Status != "failure") {
				return nil, "incomplete"
			}
			success = true
		case "failure":
			if len(row.Attempts) != 2 || row.Attempts[0].Status != "failure" || row.Attempts[1].Status != "failure" {
				return nil, "incomplete"
			}
			remove = append(remove, row.Model)
		case "unknown":
			continue // preserve incomplete evidence; it cannot authorize a removal
		default:
			return nil, "incomplete"
		}
		for _, attempt := range row.Attempts {
			if attempt.Model != row.Model || attempt.FinishedAt.IsZero() || attempt.WireProof == "" || (attempt.Status != "success" && attempt.Status != "failure") {
				return nil, "incomplete"
			}
		}
		if len(row.Attempts) == 2 && (row.Attempts[1].WireProof != row.Attempts[0].WireProof || row.Attempts[1].FinishedAt.Before(row.Attempts[0].FinishedAt.Add(2*time.Minute))) {
			return nil, "incomplete"
		}
	}
	if !slices.Equal(actual, WhitelistTextTestModels(a)) {
		return nil, "stale"
	}
	if !success {
		return nil, "no_success"
	}
	return remove, ""
}

// CancelManualWhitelistRun binds cancellation to the exact visible run ID so
// an old browser tab cannot stop a newer run on the same plan row.
func (s *ScheduledTestService) CancelManualWhitelistRun(ctx context.Context, accountID int64, runID string) (*ManualWhitelistRunView, error) {
	if err := requireWhitelistManagement(ctx); err != nil {
		return nil, err
	}
	if runID == "" {
		return nil, infraerrors.BadRequest("WHITELIST_RUN_ID_REQUIRED", "run_id is required")
	}
	p := &ScheduledTestPlan{AccountID: accountID, Kind: ScheduledTestWhitelistManual, BatchState: &WhitelistBatchState{RunID: runID}}
	updated, err := s.controlWhitelistPlan(ctx, p, false)
	if err != nil {
		return nil, err
	}
	return SafeManualWhitelistView(updated), nil
}
