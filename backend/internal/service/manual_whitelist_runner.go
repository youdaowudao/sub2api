package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

// Registration happens once during wiring, before HTTP starts serving. The
// callback remains stable; readiness and shutdown are checked under manualMu.
func (s *ScheduledTestRunnerService) RegisterManualWhitelistStarter() {
	if s != nil && s.scheduledSvc != nil {
		s.scheduledSvc.startManual = s.startManualNow
	}
}

func (s *ScheduledTestRunnerService) acquireManualSlot() bool {
	s.manualMu.Lock()
	defer s.manualMu.Unlock()
	if !s.manualReady || s.manualClosing {
		return false
	}
	select {
	case s.manualSlots <- struct{}{}:
		s.manualWG.Add(1)
		return true
	default:
		return false
	}
}

func (s *ScheduledTestRunnerService) releaseManualSlot() {
	<-s.manualSlots
	s.manualWG.Done()
}

func (s *ScheduledTestRunnerService) startManualNow(ctx context.Context, accountID int64, options ManualWhitelistStartOptions) (*ManualWhitelistRunView, error) {
	repo, err := s.scheduledSvc.whitelistRepo()
	if err != nil {
		return nil, err
	}
	manualRepo, ok := repo.(ScheduledManualWhitelistRepo)
	if !ok {
		return nil, infraerrors.New(503, "WHITELIST_RUNNER_UNAVAILABLE", "测试服务尚未就绪，本次未启动，请稍后重试")
	}
	createCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if !s.acquireManualSlot() {
		s.manualMu.Lock()
		ready := s.manualReady && !s.manualClosing
		s.manualMu.Unlock()
		if !ready {
			return nil, infraerrors.New(503, "WHITELIST_RUNNER_UNAVAILABLE", "测试服务尚未就绪或正在停止，本次未启动，请稍后重试")
		}
		p, e := repo.GetManualWhitelistPlan(createCtx, accountID)
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return nil, e
		}
		if p != nil && (p.BatchState != nil || p.Enabled) {
			return SafeManualWhitelistView(p), nil
		}
		return nil, infraerrors.New(503, "WHITELIST_RUNNER_BUSY", "当前服务器测试任务已满，本次未启动，请稍后重试")
	}
	transferred := false
	defer func() {
		if !transferred {
			s.releaseManualSlot()
		}
	}()
	deadline := time.Now().Add(5 * time.Minute)
	p, acquired, err := manualRepo.CreateAndClaimManualWhitelistRun(createCtx, &ScheduledTestPlan{
		AccountID: accountID, Kind: ScheduledTestWhitelistManual, Enabled: true, CronExpression: "*/30 * * * *", MaxResults: 50,
	}, options, deadline)
	if err != nil {
		return nil, err
	}
	view := SafeManualWhitelistView(p)
	if !acquired {
		return view, nil
	}
	work, workCancel := context.WithDeadline(s.manualCtx, deadline)
	transferred = true
	go func() {
		defer s.releaseManualSlot()
		defer workCancel()
		if e := runClaimedManualWhitelistRound(work, p, manualRepo, s.accountTestSvc.runManualWhitelistBackground); e != nil {
			logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] manual plan=%d execution error: %v", p.ID, e)
		}
	}()
	return view, nil
}

func (s *ScheduledTestRunnerService) runManualWhitelistPlan(tick context.Context, due *ScheduledTestPlan) {
	repo, err := s.scheduledSvc.whitelistRepo()
	if err != nil {
		return
	}
	manualRepo, ok := repo.(ScheduledManualWhitelistRepo)
	if !ok {
		return
	}
	deadline, ok := tick.Deadline()
	if !ok || time.Until(deadline) < time.Minute {
		return
	}
	ctx, cancel := context.WithDeadline(s.manualCtx, deadline)
	defer cancel()
	p, err := manualRepo.ClaimManualWhitelistWork(ctx, due, time.Now(), deadline)
	if err == nil && p != nil && HasWhitelistInFlight(p.BatchState) {
		err = runClaimedManualWhitelistRound(ctx, p, manualRepo, s.accountTestSvc.runManualWhitelistBackground)
	}
	if err != nil {
		logger.LegacyPrintf("service.scheduled_test_runner", "[ScheduledTestRunner] manual plan=%d resume error: %v", due.ID, err)
	}
}

type manualProbeCompletion struct {
	index   int
	attempt WhitelistAttempt
}

// Only this coordinator owns and persists the mutable plan. Probe goroutines
// carry immutable arguments and return through a bounded channel.
func runClaimedManualWhitelistRound(ctx context.Context, p *ScheduledTestPlan, repo ScheduledManualWhitelistRepo, probe func(context.Context, int64, WhitelistModelResult, string, string) WhitelistAttempt) error {
	deadline, ok := ctx.Deadline()
	if !ok || !p.IsConcurrentManualWhitelist() {
		return nil
	}
	initial := slices.Clone(p.BatchState.InFlightModels)
	capacity := min(p.BatchState.Concurrency, len(p.BatchState.Models))
	if capacity < 1 || len(initial) == 0 || len(initial) > capacity {
		return fmt.Errorf("invalid manual whitelist claim")
	}
	ctx = WithAccountTestPool(ctx, min(p.BatchState.Concurrency, len(textRowsOfManualBatch(p.BatchState))))
	cleanup, cancel := context.WithDeadline(context.WithoutCancel(ctx), deadline.Add(time.Minute))
	defer cancel()
	results := make(chan manualProbeCompletion, capacity)
	pending := 0
	dispatch := func(index int) {
		accountID, row := p.AccountID, p.BatchState.Models[index]
		scope, proof := p.BatchState.ScopeRevision, p.BatchState.ConnectionProof
		pending++
		go func() {
			attempt := WhitelistAttempt{Status: "unstarted", FinishedAt: time.Now()}
			if ctx.Err() == nil && time.Until(deadline) >= time.Minute {
				attempt = probe(ctx, accountID, row, scope, proof)
				if ctx.Err() != nil {
					attempt.Status = "unknown"
				}
			}
			results <- manualProbeCompletion{index, attempt}
		}()
	}
	for _, model := range initial {
		for i := range p.BatchState.Models {
			if p.BatchState.Models[i].Model == model {
				dispatch(i)
				break
			}
		}
	}
	var executionError error
	owned := true
	for pending > 0 {
		result := <-results
		pending--
		if !owned {
			continue
		} // drain all already-sent probes, even after a write failure
		allowNext := ctx.Err() == nil && time.Until(deadline) >= time.Minute
		nextPlan, next, err := repo.FinishManualWhitelistProbe(cleanup, p, result.index, result.attempt, allowNext)
		if err != nil || nextPlan == nil {
			executionError, owned = err, false
			continue
		}
		p = nextPlan
		if next >= 0 {
			dispatch(next)
		}
	}
	return executionError
}
