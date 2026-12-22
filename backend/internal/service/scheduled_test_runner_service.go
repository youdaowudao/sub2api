package service

import (
	"context"
	"database/sql"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
)

const scheduledTestDefaultMaxWorkers = 10

const (
	scheduledTestRunnerLeaderLockKey = "scheduled_test:runner"
	// Bounded above runDuePlans' 5-minute context so a crashed holder expires cleanly.
	scheduledTestRunnerLeaderLockTTL = 6 * time.Minute
)

// ScheduledTestRunnerService periodically scans due test plans and executes them.
type ScheduledTestRunnerService struct {
	planRepo       ScheduledTestPlanRepository
	scheduledSvc   *ScheduledTestService
	accountTestSvc *AccountTestService
	rateLimitSvc   *RateLimitService
	cfg            *config.Config

	lockCache          LeaderLockCache
	db                 *sql.DB
	instanceID         string
	backgroundStop     chan struct{}
	backgroundStopOnce sync.Once
	cronDone           <-chan struct{}

	cron          *cron.Cron
	startOnce     sync.Once
	stopOnce      sync.Once
	manualMu      sync.Mutex
	manualReady   bool
	manualClosing bool
	manualSlots   chan struct{}
	manualWG      sync.WaitGroup
	manualCtx     context.Context
	manualCancel  context.CancelFunc
}

// NewScheduledTestRunnerService creates a new runner.
func NewScheduledTestRunnerService(
	planRepo ScheduledTestPlanRepository,
	scheduledSvc *ScheduledTestService,
	accountTestSvc *AccountTestService,
	rateLimitSvc *RateLimitService,
	cfg *config.Config,
) *ScheduledTestRunnerService {
	root, cancel := context.WithCancel(context.Background())
	return &ScheduledTestRunnerService{
		planRepo:       planRepo,
		scheduledSvc:   scheduledSvc,
		accountTestSvc: accountTestSvc,
		rateLimitSvc:   rateLimitSvc,
		cfg:            cfg,
		manualSlots:    make(chan struct{}, scheduledTestDefaultMaxWorkers),
		manualCtx:      root,
		manualCancel:   cancel,
		instanceID:     uuid.NewString(),
		backgroundStop: make(chan struct{}),
	}
}

// SetLeaderLock injects cross-instance mutual exclusion so blue/green workers
// or multi-replica deployments never execute the same due test plan twice.
func (s *ScheduledTestRunnerService) SetLeaderLock(lockCache LeaderLockCache, db *sql.DB) {
	if s == nil {
		return
	}
	s.lockCache = lockCache
	s.db = db
}

// Start begins the cron ticker (every minute).
func (s *ScheduledTestRunnerService) Start() {
	if s == nil {
		return
	}
	s.startOnce.Do(func() {
		loc := time.Local
		if s.cfg != nil {
			if parsed, err := time.LoadLocation(s.cfg.Timezone); err == nil && parsed != nil {
				loc = parsed
			}
		}

		c := cron.New(cron.WithParser(scheduledTestCronParser), cron.WithLocation(loc))
		_, err := c.AddFunc("* * * * *", func() { s.runScheduled() })
		if err != nil {
			logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] not started (invalid schedule): %v", err)
			return
		}
		s.cron = c
		s.cron.Start()
		s.manualMu.Lock()
		s.manualReady = !s.manualClosing
		s.manualMu.Unlock()
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] started (tick=every minute)")
	})
}

// Stop gracefully shuts down the cron scheduler.
func (s *ScheduledTestRunnerService) Stop() {
	if s == nil {
		return
	}
	s.stopOnce.Do(func() {
		s.manualMu.Lock()
		s.manualClosing = true
		if s.manualCancel != nil {
			s.manualCancel()
		}
		s.manualMu.Unlock()
		cronDone := s.stopCron()
		done := make(chan struct{})
		go func() { <-cronDone; s.manualWG.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] stop timed out")
		}
	})
}

// StopBackground stops future periodic scans, while keeping the existing manual
// whitelist execution path alive until request-serving cleanup.
func (s *ScheduledTestRunnerService) StopBackground() {
	if s == nil {
		return
	}
	select {
	case <-s.stopCron():
	case <-time.After(3 * time.Second):
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] background stop timed out")
	}
}

func (s *ScheduledTestRunnerService) stopCron() <-chan struct{} {
	s.backgroundStopOnce.Do(func() {
		if s.backgroundStop != nil {
			close(s.backgroundStop)
		}
		if s.cron != nil {
			s.cronDone = s.cron.Stop().Done()
		} else {
			done := make(chan struct{})
			close(done)
			s.cronDone = done
		}
	})
	return s.cronDone
}

func (s *ScheduledTestRunnerService) runScheduled() {
	// Delay 10s so execution lands at ~:10 of each minute instead of :00.
	delay := time.NewTimer(10 * time.Second)
	defer delay.Stop()
	select {
	case <-delay.C:
	case <-s.backgroundStop:
		return // shutdown stops future scans without extending the original wait
	}
	s.runScheduledDuePlans()
}

func (s *ScheduledTestRunnerService) runScheduledDuePlans() {
	lockCtx, lockCancel := context.WithTimeout(context.Background(), 2*time.Second)
	release, ok := tryAcquireSingletonLeaderLock(lockCtx, s.lockCache, s.db, scheduledTestRunnerLeaderLockKey, s.instanceID, scheduledTestRunnerLeaderLockTTL)
	lockCancel()
	if !ok {
		return
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	now := time.Now()
	plans, err := s.planRepo.ListDue(ctx, now)
	if err != nil {
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] ListDue error: %v", err)
		return
	}
	if len(plans) == 0 {
		return
	}

	logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] found %d due plans", len(plans))

	s.runDuePlans(ctx, plans)
}

func (s *ScheduledTestRunnerService) runDuePlans(ctx context.Context, plans []*ScheduledTestPlan) {
	sem := make(chan struct{}, scheduledTestDefaultMaxWorkers)
	var wg sync.WaitGroup

	for _, plan := range plans {
		sem <- struct{}{}
		if plan.IsConcurrentManualWhitelist() {
			if !s.acquireManualSlot() {
				<-sem
				continue
			}
			wg.Add(1)
			go func(p *ScheduledTestPlan) {
				defer wg.Done()
				defer s.releaseManualSlot()
				defer func() { <-sem }()
				s.runManualWhitelistPlan(ctx, p)
			}(plan)
			continue
		}
		wg.Add(1)
		go func(p *ScheduledTestPlan) {
			defer wg.Done()
			defer func() { <-sem }()
			s.runOnePlan(ctx, p)
		}(plan)
	}

	wg.Wait()
}

func (s *ScheduledTestRunnerService) runOnePlan(ctx context.Context, plan *ScheduledTestPlan) {
	if plan.IsWhitelistBatch() {
		s.runWhitelistPlan(ctx, plan)
		return
	}
	result, err := s.accountTestSvc.RunTestBackground(ctx, plan.AccountID, plan.ModelID)
	if err != nil {
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] plan=%d RunTestBackground error: %v", plan.ID, err)
		return
	}

	if err := s.scheduledSvc.SaveResult(ctx, plan.ID, plan.MaxResults, result); err != nil {
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] plan=%d SaveResult error: %v", plan.ID, err)
	}

	// Auto-recover account if test succeeded and auto_recover is enabled.
	if result.Status == "success" && plan.AutoRecover {
		s.tryRecoverAccount(ctx, plan.AccountID, plan.ID)
	}

	nextRun, err := computeNextRun(plan.CronExpression, time.Now())
	if err != nil {
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] plan=%d computeNextRun error: %v", plan.ID, err)
		return
	}

	if err := s.planRepo.UpdateAfterRun(ctx, plan.ID, time.Now(), nextRun); err != nil {
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] plan=%d UpdateAfterRun error: %v", plan.ID, err)
	}
}

// runWhitelistPlan reuses the same worker/tick; waiting retries are persisted
// by the repository, never slept through by a worker. The tick's deadline is
// also the upstream deadline, and the lease leaves one minute for collection.
func (s *ScheduledTestRunnerService) runWhitelistPlan(ctx context.Context, due *ScheduledTestPlan) {
	repo, err := s.scheduledSvc.whitelistRepo()
	if err != nil {
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] plan=%d whitelist storage unavailable: %v", due.ID, err)
		return
	}
	probe := s.accountTestSvc.RunWhitelistBackground
	if due.Kind == ScheduledTestWhitelistPeriodic {
		probe = s.accountTestSvc.RunPeriodicWhitelistBackground
	}
	if err := advanceWhitelistRound(ctx, due, repo, probe, s.scheduledSvc.syncWhitelistSnapshot); err != nil {
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] plan=%d whitelist round error: %v", due.ID, err)
	}
}

type whitelistBackgroundProbe func(context.Context, int64, string, string, string) WhitelistAttempt

func advanceWhitelistRound(ctx context.Context, due *ScheduledTestPlan, repo ScheduledWhitelistRepo, probe whitelistBackgroundProbe, syncSnapshot func(context.Context, int64)) error {
	deadline, ok := ctx.Deadline()
	if !ok || ctx.Err() != nil || time.Until(deadline) < time.Minute {
		return nil
	}
	p, index, err := repo.ClaimWhitelistStep(ctx, due, time.Now(), deadline)
	if err != nil || p == nil {
		return err
	}
	// A request may consume the entire original tick. The detached context is
	// solely for recording its terminal/unknown state, never for new upstream
	// work. It uses the lease's bounded cleanup interval, not a new long timeout.
	cleanupUntil := deadline.Add(time.Minute)
	cleanup, cancel := context.WithDeadline(context.WithoutCancel(ctx), cleanupUntil)
	defer cancel()
	for index >= 0 {
		b := p.BatchState
		if b == nil || index >= len(b.Models) || b.InFlight != b.Models[index].Model {
			return nil // invalid or lost claim: never send unclaimed work
		}
		var attempt WhitelistAttempt
		if ctx.Err() != nil || time.Until(deadline) < time.Minute {
			// Normally Claim/Finish already enforce this budget. If the budget
			// vanished after the claim, do not send an extra request.
			attempt = WhitelistAttempt{Status: "unstarted", FinishedAt: time.Now()}
		} else {
			attempt = probe(ctx, p.AccountID, b.Models[index].Model, b.ScopeRevision, b.ConnectionProof)
		}
		if ctx.Err() != nil && attempt.Status != "unstarted" {
			attempt.Status = "unknown"
		}
		allowNext := ctx.Err() == nil && time.Until(deadline) >= time.Minute
		var changed bool
		p, index, changed, err = repo.FinishWhitelistStep(cleanup, p, index, attempt, allowNext)
		// A pruning failure after commit does not undo the account action.
		if p != nil && changed && syncSnapshot != nil {
			syncSnapshot(cleanup, p.AccountID)
		}
		if err != nil || p == nil {
			return err // a lost/superseded lease may not progress or settle
		}
	}
	if p.BatchState == nil {
		return nil
	}
	if !p.BatchState.Cancelled {
		next, retry := p.BatchState.Next(time.Now())
		if next >= 0 || retry != nil {
			return nil // incomplete/waiting; persistence sets the next tick time
		}
	}
	nextRun := time.Now()
	if p.Kind == ScheduledTestWhitelistPeriodic && p.Enabled {
		nextRun, err = computeNextRun(p.CronExpression, nextRun)
		if err != nil {
			return err
		}
	}
	return repo.FinishWhitelistRound(cleanup, p, nextRun)
}

// tryRecoverAccount attempts to recover an account from recoverable runtime state.
func (s *ScheduledTestRunnerService) tryRecoverAccount(ctx context.Context, accountID int64, planID int64) {
	if s.rateLimitSvc == nil {
		return
	}

	recovery, err := s.rateLimitSvc.RecoverAccountAfterSuccessfulTest(ctx, accountID)
	if err != nil {
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] plan=%d auto-recover failed: %v", planID, err)
		return
	}
	if recovery == nil {
		return
	}

	if recovery.ClearedError {
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] plan=%d auto-recover: account=%d recovered from error status", planID, accountID)
	}
	if recovery.ClearedRateLimit {
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] plan=%d auto-recover: account=%d cleared rate-limit/runtime state", planID, accountID)
	}
}
