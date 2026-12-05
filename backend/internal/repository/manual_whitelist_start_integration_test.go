//go:build integration && !red_old

package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// Real plan transactions, runner, saved-account adapter, request guard and
// shared HTTP transport. No real credential or external network is used.
func TestManualWhitelistDirectStartSendsWithinFiveSecondsAtRequestedPhysicalConcurrency(t *testing.T) {
	a, accounts := scheduledWhitelistFixture(t)
	var active, peak, arrivals atomic.Int32
	first := make(chan time.Time, 13)
	gate := make(chan struct{})
	var release sync.Once
	t.Cleanup(func() { release.Do(func() { close(gate) }) })
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		value := active.Add(1)
		for old := peak.Load(); value > old && !peak.CompareAndSwap(old, value); old = peak.Load() {
		}
		arrivals.Add(1)
		select {
		case first <- time.Now():
		default:
		}
		<-gate
		active.Add(-1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"fixture response"}]}}]}`)
	}))
	t.Cleanup(func() { release.Do(func() { close(gate) }); upstream.Close() })
	a, err := accounts.GetByID(context.Background(), a.ID)
	require.NoError(t, err)
	a.Concurrency = 3
	a.Credentials["api_key"] = "synthetic-test-key"
	a.Credentials["base_url"] = upstream.URL
	mapping := map[string]any{}
	order := []any{}
	for i := range 13 {
		model := fmt.Sprintf("gemini-fixture-%d", i)
		mapping[model] = model
		order = append(order, model)
	}
	a.Credentials["model_mapping"], a.Credentials["model_mapping_order"] = mapping, order
	require.NoError(t, accounts.Update(context.Background(), a))
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	transport := NewHTTPUpstream(cfg)
	probe := service.NewAccountTestService(accounts, nil, nil, nil, nil, transport, cfg, nil)
	plans := &scheduledTestPlanRepository{db: integrationDB}
	scheduled := service.NewScheduledTestService(plans, NewScheduledTestResultRepository(integrationDB), accounts)
	runner := service.NewScheduledTestRunnerService(plans, scheduled, probe, nil, cfg)
	runner.Start()
	runner.RegisterManualWhitelistStarter()
	t.Cleanup(func() { release.Do(func() { close(gate) }); runner.Stop() })
	started := time.Now()
	type reply struct {
		view *service.ManualWhitelistRunView
		err  error
	}
	replies := make(chan reply, 2)
	begin := make(chan struct{})
	for range 2 {
		go func() {
			<-begin
			view, e := scheduled.StartManualWhitelistRun(context.Background(), a.ID, service.ManualWhitelistStartOptions{Concurrency: 10})
			replies <- reply{view, e}
		}()
	}
	close(begin)
	snapshots := make([]*service.ManualWhitelistRunView, 0, 2)
	initial := make([][]byte, 0, 2)
	for range 2 {
		select {
		case got := <-replies:
			require.NoError(t, got.err)
			require.NotNil(t, got.view)
			require.NotNil(t, got.view.Plan)
			require.NotNil(t, got.view.Plan.Batch)
			snapshots = append(snapshots, got.view)
			raw, e := json.Marshal(got.view)
			require.NoError(t, e)
			initial = append(initial, raw)
		case <-time.After(5 * time.Second):
			t.Fatal("parallel start did not return promptly")
		}
	}
	view := snapshots[0]
	require.Equal(t, view.Plan.Batch.RunID, snapshots[1].Plan.Batch.RunID, "both starts return the single owned round")
	require.NotNil(t, view.Plan.Batch)
	require.Len(t, view.Plan.Batch.Models, 13)
	for range 10 {
		select {
		case at := <-first:
			require.Less(t, at.Sub(started), 5*time.Second)
		case <-time.After(5 * time.Second):
			t.Fatal("direct start waited for a minute tick or production connection limit")
		}
	}
	require.EqualValues(t, 10, peak.Load(), "physical HTTP/1.1 requests must exceed the account's daily limit of 3")
	// Cancel through the real control transaction before allowing completions.
	_, err = scheduled.CancelManualWhitelistRun(context.Background(), a.ID, view.Plan.Batch.RunID)
	require.NoError(t, err)
	release.Do(func() { close(gate) })
	require.Eventually(t, func() bool {
		p, e := plans.GetManualWhitelistPlan(context.Background(), a.ID)
		return e == nil && p.BatchState == nil
	}, 5*time.Second, 20*time.Millisecond)
	require.EqualValues(t, 10, arrivals.Load(), "stop prevents the remaining three requests")
	last, err := scheduled.GetManualWhitelistRun(context.Background(), a.ID)
	require.NoError(t, err)
	require.Equal(t, service.WhitelistStopUserRequested, last.Result.Batch.StopReason)
	for i, snapshot := range snapshots {
		raw, e := json.Marshal(snapshot)
		require.NoError(t, e)
		require.Equal(t, string(initial[i]), string(raw), "a returned start response must remain immutable after execution and stop")
	}
}
