//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/stretchr/testify/require"
)

type draftRetryTransport struct{ *httpUpstreamRecorder }

func (u draftRetryTransport) DoWithTLS(req *http.Request, proxy string, id int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	if err := ValidateWhitelistTestRequest(req, id, proxy); err != nil {
		return nil, err
	}
	resp, err := u.Do(req, proxy, id, concurrency)
	ObserveWhitelistTestResponse(req, resp, id, proxy)
	return resp, err
}

type manualCoordinatorRepo struct {
	ScheduledManualWhitelistRepo
	stop, fail bool
	writes     int
}

type mixedWhitelistScanRepo struct {
	ScheduledTestPlanRepository
	ScheduledManualWhitelistRepo
	entered      chan struct{}
	gate         <-chan struct{}
	active, peak atomic.Int32
}

func TestDraftWhitelistAutomaticRetryUsesFrozenModelAndProtocol(t *testing.T) {
	account := adaptiveCNAccountTestAccount(19, PlatformCommandCode)
	svc, wire := adaptiveCNAccountTestService(account, &http.Response{
		StatusCode: http.StatusNotFound,
		Body:       io.NopCloser(strings.NewReader(`{"error":{"code":"model_not_found"}}`)),
	}, &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader("data: {\"type\":\"response.output_text.delta\",\"delta\":\"fixture\"}\n\ndata: {\"type\":\"response.completed\"}\n\n")),
	})
	svc.httpUpstream = draftRetryTransport{wire}
	protocol := APIProtocolResponses
	const model = "candidate-frozen-protocol"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	batch := &WhitelistBatchState{
		RunID: "draft-retry", ScopeRevision: DraftWhitelistScopeRevision(account.ScheduledWhitelistState().ScopeRevision),
		ConnectionProof: WhitelistConnectionProof(account), StartedAt: time.Now(), Concurrency: 1,
		Models: DraftWhitelistBatchModels(ctx, account, []ManualWhitelistModelInput{{Model: model, PreviewProtocol: &protocol}}),
	}
	plan := &ScheduledTestPlan{AccountID: account.ID, Kind: ScheduledTestWhitelistManual, Enabled: true, BatchState: batch}
	repo := &manualCoordinatorRepo{}
	require.Equal(t, []int{0}, batch.ClaimAvailable(time.Now(), 1))
	require.NoError(t, runClaimedManualWhitelistRound(ctx, plan, repo, svc.runManualWhitelistBackground))
	require.Len(t, wire.requests, 1)
	require.Equal(t, "waiting_retry", batch.Models[0].Status)
	require.NotNil(t, batch.Models[0].RetryAt)
	require.Equal(t, 2*time.Minute, batch.Models[0].RetryAt.Sub(batch.Models[0].Attempts[0].FinishedAt))
	require.Empty(t, batch.ClaimAvailable(batch.Models[0].RetryAt.Add(-time.Nanosecond), 1))

	// Preserve the two-minute interval while aging the stored round so the real
	// runner can process the due row immediately in the test.
	simulatedInterval := 2*time.Minute + time.Second
	retry := batch.Models[0].RetryAt.Add(-simulatedInterval)
	batch.Models[0].RetryAt = &retry
	batch.Models[0].Attempts[0].FinishedAt = batch.Models[0].Attempts[0].FinishedAt.Add(-simulatedInterval)
	raw, err := json.Marshal(batch)
	require.NoError(t, err)
	var resumed WhitelistBatchState
	require.NoError(t, json.Unmarshal(raw, &resumed))
	plan.BatchState = &resumed
	require.Equal(t, []int{0}, resumed.ClaimAvailable(time.Now(), 1))
	require.NoError(t, runClaimedManualWhitelistRound(ctx, plan, repo, svc.runManualWhitelistBackground))
	require.Len(t, wire.requests, 2)
	for i, req := range wire.requests {
		require.Equal(t, http.MethodPost, req.Method)
		require.Equal(t, "http://responses.example/v1/responses", req.URL.String())
		var payload struct{ Model string }
		require.NoError(t, json.Unmarshal(wire.bodies[i], &payload))
		require.Equal(t, model, payload.Model)
	}
	require.Equal(t, "success", resumed.Models[0].Status)
	require.Len(t, resumed.Models[0].Attempts, 2)
	require.Equal(t, resumed.Models[0].Attempts[0].WireProof, resumed.Models[0].Attempts[1].WireProof)
}

func (r *mixedWhitelistScanRepo) enter() {
	n := r.active.Add(1)
	for old := r.peak.Load(); n > old && !r.peak.CompareAndSwap(old, n); old = r.peak.Load() {
	}
	r.entered <- struct{}{}
	<-r.gate
	r.active.Add(-1)
}
func (r *mixedWhitelistScanRepo) ClaimManualWhitelistWork(context.Context, *ScheduledTestPlan, time.Time, time.Time) (*ScheduledTestPlan, error) {
	r.enter()
	return nil, nil
}
func (r *mixedWhitelistScanRepo) ClaimWhitelistStep(context.Context, *ScheduledTestPlan, time.Time, time.Time) (*ScheduledTestPlan, int, error) {
	r.enter()
	return nil, -1, nil
}

func TestManualAndLegacyScansShareOriginalTenWorkerTickLimit(t *testing.T) {
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	repo := &mixedWhitelistScanRepo{gate: gate, entered: make(chan struct{}, 20)}
	runner := NewScheduledTestRunnerService(repo, NewScheduledTestService(repo, nil, nil), &AccountTestService{}, nil, nil)
	runner.manualReady = true
	defer runner.Stop()
	plans := make([]*ScheduledTestPlan, 0, 20)
	for i := range 10 {
		plans = append(plans, &ScheduledTestPlan{ID: int64(i + 1), Kind: ScheduledTestWhitelistManual, BatchState: &WhitelistBatchState{Concurrency: 1}}, &ScheduledTestPlan{ID: int64(i + 11), Kind: ScheduledTestWhitelistPeriodic})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	done := make(chan struct{})
	go func() { runner.runDuePlans(ctx, plans); close(done) }()
	for range 10 {
		select {
		case <-repo.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("mixed scan failed to start ten workers")
		}
	}
	select {
	case <-repo.entered:
		t.Fatal("new-format scans bypassed the original tick limit")
	case <-time.After(50 * time.Millisecond):
	}
	release()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("scan workers did not finish")
	}
	require.EqualValues(t, 10, repo.peak.Load())
	require.Empty(t, runner.manualSlots)
}

func (r *manualCoordinatorRepo) FinishManualWhitelistProbe(_ context.Context, p *ScheduledTestPlan, index int, attempt WhitelistAttempt, allowNext bool) (*ScheduledTestPlan, int, error) {
	r.writes++
	if r.fail {
		return nil, -1, errors.New("synthetic persistence failure")
	}
	b := p.BatchState
	b.Record(index, attempt)
	b.InFlightModels = slices.DeleteFunc(b.InFlightModels, func(model string) bool { return model == b.Models[index].Model })
	if r.stop {
		b.RequestStop(WhitelistStopUserRequested)
	}
	if allowNext {
		if indexes := b.ClaimAvailable(time.Now(), 1); len(indexes) > 0 {
			return p, indexes[0], nil
		}
	}
	return p, -1, nil
}

func TestManualWhitelistCoordinatorParallelStopAndWriteFailure(t *testing.T) {
	for _, mode := range []string{"complete", "stop", "write_failure"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			p := &ScheduledTestPlan{ID: 9, AccountID: 19, Kind: ScheduledTestWhitelistManual, BatchState: &WhitelistBatchState{RunID: "test-run", Concurrency: 2}}
			for _, model := range []string{"a", "b", "c", "d", "e"} {
				p.BatchState.Models = append(p.BatchState.Models, WhitelistModelResult{Model: model, Status: "pending"})
			}
			p.BatchState.ClaimAvailable(time.Now(), 2)
			r := &manualCoordinatorRepo{stop: mode == "stop", fail: mode == "write_failure"}
			arrivals := make(chan string, 5)
			gate := make(chan struct{})
			var closeGate sync.Once
			t.Cleanup(func() { closeGate.Do(func() { close(gate) }) })
			var active, peak, sent atomic.Int32
			var badBudget atomic.Bool
			probe := func(work context.Context, _ int64, row WhitelistModelResult, _, _ string) WhitelistAttempt {
				if AccountTestPoolBudget(work) != 2 {
					badBudget.Store(true)
				}
				value := active.Add(1)
				for old := peak.Load(); value > old && !peak.CompareAndSwap(old, value); old = peak.Load() {
				}
				sent.Add(1)
				arrivals <- row.Model
				<-gate
				active.Add(-1)
				return WhitelistAttempt{Model: row.Model, Status: "success", FinishedAt: time.Now(), WireProof: "fixture-proof"}
			}
			done := make(chan error, 1)
			go func() { done <- runClaimedManualWhitelistRound(ctx, p, r, probe) }()
			for range 2 {
				select {
				case <-arrivals:
				case <-time.After(2 * time.Second):
					t.Fatal("initial claimed requests did not start together")
				}
			}
			require.EqualValues(t, 2, active.Load())
			closeGate.Do(func() { close(gate) })
			select {
			case err := <-done:
				if r.fail {
					require.Error(t, err)
				} else {
					require.NoError(t, err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("coordinator did not drain all started requests")
			}
			require.False(t, badBudget.Load())
			require.LessOrEqual(t, peak.Load(), int32(2))
			require.Zero(t, active.Load())
			if mode == "complete" {
				require.EqualValues(t, 5, sent.Load())
				require.Equal(t, 5, r.writes)
			} else {
				require.EqualValues(t, 2, sent.Load())
			}
		})
	}
}

func TestManualWhitelistSlotAdmissionAndShutdown(t *testing.T) {
	s := NewScheduledTestRunnerService(nil, nil, nil, nil, nil)
	require.False(t, s.acquireManualSlot(), "not ready must not accept work")
	s.manualMu.Lock()
	s.manualReady = true
	s.manualMu.Unlock()
	for range 3 {
		for range scheduledTestDefaultMaxWorkers {
			require.True(t, s.acquireManualSlot())
		}
		require.False(t, s.acquireManualSlot(), "direct start and scanner use this one capacity")
		for range scheduledTestDefaultMaxWorkers {
			s.releaseManualSlot()
		}
		require.Empty(t, s.manualSlots)
	}
	s.Stop()
	require.False(t, s.acquireManualSlot(), "closing never accepts another WaitGroup Add")
}

func TestManualWhitelistConcurrencyParsing(t *testing.T) {
	for _, value := range []string{"0", "-1", "1.0", "1e1", "null", `"2"`, "9007199254740992"} {
		_, err := ParseAccountTestConcurrency([]byte(value))
		require.Error(t, err, value)
	}
	for _, value := range []string{"1", "10", "9007199254740991"} {
		_, err := ParseAccountTestConcurrency([]byte(value))
		require.NoError(t, err, value)
	}
}

func TestManualWhitelistContinueReusesProvenRowsAndRejectsStaleEvidence(t *testing.T) {
	a, source := manualRemovalRegressionFixture()
	next := &WhitelistBatchState{RunID: "continued", ScopeRevision: source.ScopeRevision, ConnectionProof: source.ConnectionProof, Models: WhitelistBatchModels(a)}
	require.NoError(t, ContinueManualWhitelist(a, source, next))
	require.Equal(t, source.Models[0].Attempts, next.Models[0].Attempts)
	require.Equal(t, source.Models[1].Attempts, next.Models[1].Attempts)
	require.Equal(t, "pending", next.Models[2].Status)
	require.Empty(t, next.Models[2].Attempts)
	require.Contains(t, next.Models[0].Reason, "沿用")
	next.Models[0].Attempts[0].Error = "modified copied row"
	require.Empty(t, source.Models[0].Attempts[0].Error, "new round may not mutate its source evidence")
	source.Models[0].Attempts[0].WireProof = ""
	require.ErrorIs(t, ContinueManualWhitelist(a, source, next), ErrWhitelistTestStale)
}

func TestManualWhitelistContinueRejectsUncancelledPendingHistory(t *testing.T) {
	for _, status := range []string{"pending", "waiting_retry"} {
		a, source := manualRemovalRegressionFixture()
		source.Models[2].Status = status
		next := &WhitelistBatchState{RunID: "next", ScopeRevision: source.ScopeRevision, ConnectionProof: source.ConnectionProof, Models: WhitelistBatchModels(a)}
		require.ErrorIs(t, ContinueManualWhitelist(a, source, next), ErrWhitelistTestStale)
		source.Cancelled = true
		require.NoError(t, ContinueManualWhitelist(a, source, next))
	}
}

type manualStartAdmissionRepo struct {
	ScheduledTestPlanRepository
	ScheduledManualWhitelistRepo
	plan  *ScheduledTestPlan
	fail  bool
	reads int
}

func (r *manualStartAdmissionRepo) CreateAndClaimManualWhitelistRun(context.Context, *ScheduledTestPlan, ManualWhitelistStartOptions, time.Time) (*ScheduledTestPlan, bool, error) {
	if r.fail {
		return nil, false, errors.New("synthetic create failure")
	}
	return r.plan, false, nil
}
func (r *manualStartAdmissionRepo) GetManualWhitelistPlan(context.Context, int64) (*ScheduledTestPlan, error) {
	r.reads++
	return r.plan, nil
}

func TestManualWhitelistStartAdmissionReleasesErrorsAndExistingRounds(t *testing.T) {
	r := &manualStartAdmissionRepo{plan: &ScheduledTestPlan{ID: 1, AccountID: 9, Kind: ScheduledTestWhitelistManual, Enabled: true, BatchState: &WhitelistBatchState{RunID: "existing", Concurrency: 2}}}
	svc := NewScheduledTestService(r, nil, nil)
	runner := NewScheduledTestRunnerService(r, svc, nil, nil, nil)
	runner.manualMu.Lock()
	runner.manualReady = true
	runner.manualMu.Unlock()
	t.Cleanup(runner.Stop)
	for range 20 {
		r.fail = true
		_, err := runner.startManualNow(context.Background(), 9, ManualWhitelistStartOptions{Concurrency: 10})
		require.Error(t, err)
		require.Empty(t, runner.manualSlots)
		r.fail = false
		view, err := runner.startManualNow(context.Background(), 9, ManualWhitelistStartOptions{Concurrency: 10})
		require.NoError(t, err)
		require.Equal(t, "existing", view.Plan.Batch.RunID)
		require.Empty(t, runner.manualSlots)
	}
	for range scheduledTestDefaultMaxWorkers {
		require.True(t, runner.acquireManualSlot())
	}
	view, err := runner.startManualNow(context.Background(), 9, ManualWhitelistStartOptions{Concurrency: 10})
	require.NoError(t, err)
	require.Equal(t, "existing", view.Plan.Batch.RunID)
	require.Equal(t, 1, r.reads, "only saturated admission performs the one extra existing-plan read")
	for range scheduledTestDefaultMaxWorkers {
		runner.releaseManualSlot()
	}
	require.Empty(t, runner.manualSlots)
}
