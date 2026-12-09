//go:build integration && !red_old

package repository

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

type whitelistStatementCounts struct {
	sync.Mutex
	values map[string]int
}

func (c *whitelistStatementCounts) add(kind string) { c.Lock(); defer c.Unlock(); c.values[kind]++ }
func (c *whitelistStatementCounts) reset() {
	c.Lock()
	defer c.Unlock()
	c.values = make(map[string]int)
}
func (c *whitelistStatementCounts) snapshot() map[string]int {
	c.Lock()
	defer c.Unlock()
	out := make(map[string]int)
	for k, v := range c.values {
		out[k] = v
	}
	return out
}

type whitelistCountingConnector struct {
	driver.Connector
	counts *whitelistStatementCounts
}

func (c *whitelistCountingConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &whitelistCountingConn{Conn: conn, counts: c.counts}, nil
}

type whitelistCountingConn struct {
	driver.Conn
	counts *whitelistStatementCounts
}

func (c *whitelistCountingConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.counts.add(strings.ToUpper(strings.Fields(query)[0]))
	return c.Conn.(driver.QueryerContext).QueryContext(ctx, query, args)
}
func (c *whitelistCountingConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.counts.add(strings.ToUpper(strings.Fields(query)[0]))
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, query, args)
}
func (c *whitelistCountingConn) BeginTx(ctx context.Context, options driver.TxOptions) (driver.Tx, error) {
	c.counts.add("BEGIN")
	tx, err := c.Conn.(driver.ConnBeginTx).BeginTx(ctx, options)
	if err != nil {
		return nil, err
	}
	return &whitelistCountingTx{Tx: tx, counts: c.counts}, nil
}

type whitelistCountingTx struct {
	driver.Tx
	counts *whitelistStatementCounts
}

func (tx *whitelistCountingTx) Commit() error   { tx.counts.add("COMMIT"); return tx.Tx.Commit() }
func (tx *whitelistCountingTx) Rollback() error { tx.counts.add("ROLLBACK"); return tx.Tx.Rollback() }

func countedManualRepository(t *testing.T) (*scheduledTestPlanRepository, *whitelistStatementCounts, int64) {
	t.Helper()
	a, _ := scheduledWhitelistFixture(t)
	_, err := integrationDB.ExecContext(context.Background(), `UPDATE accounts SET extra=jsonb_set(COALESCE(extra,'{}'::jsonb),'{scheduled_whitelist_test}','{"scope_revision":"counted-scope"}'::jsonb,true) WHERE id=$1`, a.ID)
	require.NoError(t, err)
	r, counts := whitelistRepositoryWithCounts(t)
	return r, counts, a.ID
}

func whitelistRepositoryWithCounts(t *testing.T) (*scheduledTestPlanRepository, *whitelistStatementCounts) {
	t.Helper()
	connector, err := pq.NewConnector(integrationDSN)
	require.NoError(t, err)
	counts := &whitelistStatementCounts{values: make(map[string]int)}
	db := sql.OpenDB(&whitelistCountingConnector{Connector: connector, counts: counts})
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return &scheduledTestPlanRepository{db: db}, counts
}

func TestManualWhitelistActualSQLCountsForStartProgressFinishAndRetry(t *testing.T) {
	r, counts, accountID := countedManualRepository(t)
	ctx := context.Background()
	p, owned, err := r.CreateAndClaimManualWhitelistRun(ctx, scheduledWhitelistDue(accountID, service.ScheduledTestWhitelistManual, time.Now()), service.ManualWhitelistStartOptions{Concurrency: 10}, time.Now().Add(5*time.Minute))
	require.NoError(t, err)
	require.True(t, owned)
	require.Equal(t, map[string]int{"SELECT": 2, "INSERT": 1, "BEGIN": 1, "COMMIT": 1}, counts.snapshot(), "initial claim is merged into the original creation transaction")
	counts.reset()
	svc := service.NewScheduledTestService(r, nil, nil)
	_, err = svc.GetManualWhitelistRun(ctx, accountID)
	require.NoError(t, err)
	require.Equal(t, map[string]int{"SELECT": 1}, counts.snapshot(), "active GET must not reload the account or history")
	counts.reset()
	p, _, err = r.FinishManualWhitelistProbe(ctx, p, 0, manualFixtureSuccess(p, 0), true)
	require.NoError(t, err)
	require.Equal(t, map[string]int{"UPDATE": 1}, counts.snapshot(), "nonterminal completion performs no extra read")
	counts.reset()
	attempt := manualFixtureSuccess(p, 1)
	attempt.Status = "unknown"
	attempt.WireProof = ""
	p, _, err = r.FinishManualWhitelistProbe(ctx, p, 1, attempt, true)
	require.NoError(t, err)
	require.Equal(t, map[string]int{"SELECT": 2, "INSERT": 1, "UPDATE": 1, "DELETE": 1, "BEGIN": 1, "COMMIT": 1}, counts.snapshot(), "last completion merges the result into the original final transaction")
	counts.reset()
	_, owned, err = r.CreateAndClaimManualWhitelistRun(ctx, scheduledWhitelistDue(accountID, service.ScheduledTestWhitelistManual, time.Now()), service.ManualWhitelistStartOptions{Concurrency: 10, RetryRunID: p.CompletedResult.BatchDetails.RunID}, time.Now().Add(5*time.Minute))
	require.NoError(t, err)
	require.True(t, owned)
	require.Equal(t, map[string]int{"SELECT": 3, "UPDATE": 1, "BEGIN": 1, "COMMIT": 1}, counts.snapshot(), "targeted retry adds exactly one source-history read")
	t.Log("actual SQL: start=2 reads+1 write; active GET=1 read; nonterminal=1 write; final=2 reads+3 writes; retry=3 reads+1 write")
}

func TestManualWhitelistActualSQLCountsForIdleStop(t *testing.T) {
	r, counts, accountID := countedManualRepository(t)
	ctx := context.Background()
	p, _, err := r.CreateAndClaimManualWhitelistRun(ctx, scheduledWhitelistDue(accountID, service.ScheduledTestWhitelistManual, time.Now()), service.ManualWhitelistStartOptions{Concurrency: 10}, time.Now().Add(5*time.Minute))
	require.NoError(t, err)
	attempt := manualFixtureSuccess(p, 0)
	attempt.Status = "failure"
	p, _, err = r.FinishManualWhitelistProbe(ctx, p, 0, attempt, true)
	require.NoError(t, err)
	p, _, err = r.FinishManualWhitelistProbe(ctx, p, 1, manualFixtureSuccess(p, 1), true)
	require.NoError(t, err)
	counts.reset()
	input := *p
	input.Enabled = false
	p, _, err = r.ControlWhitelistPlan(ctx, &input, false)
	require.NoError(t, err)
	require.NotNil(t, p.CompletedResult)
	require.Equal(t, map[string]int{"SELECT": 2, "INSERT": 1, "UPDATE": 1, "DELETE": 1, "BEGIN": 1, "COMMIT": 1}, counts.snapshot(), "idle stop returns its inserted result without a readback or another tick")
}

func TestManualWhitelistStopRacingLastReplacementClosesWithoutAnotherTick(t *testing.T) {
	r, counts, accountID := countedManualRepository(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p, _, err := r.CreateAndClaimManualWhitelistRun(ctx, scheduledWhitelistDue(accountID, service.ScheduledTestWhitelistManual, time.Now()), service.ManualWhitelistStartOptions{Concurrency: 1}, time.Now().Add(5*time.Minute))
	require.NoError(t, err)
	counts.reset()
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	var id int64
	require.NoError(t, tx.QueryRowContext(ctx, `SELECT id FROM scheduled_test_plans WHERE id=$1 FOR UPDATE`, p.ID).Scan(&id))
	done := make(chan error, 1)
	go func() {
		_, _, e := r.FinishManualWhitelistProbe(ctx, p, 0, manualFixtureSuccess(p, 0), true)
		done <- e
	}()
	require.Eventually(t, func() bool { return counts.snapshot()["UPDATE"] == 1 }, 2*time.Second, 5*time.Millisecond, "completion must prepare its replacement before control commits")
	_, err = tx.ExecContext(ctx, `UPDATE scheduled_test_plans SET enabled=false,batch_state=jsonb_set(jsonb_set(batch_state,'{cancelled}','true'::jsonb,true),'{stop_reason}','"user_requested"'::jsonb,true) WHERE id=$1`, p.ID)
	require.NoError(t, err)
	require.NoError(t, tx.Commit())
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal("stop waited for the next minute instead of closing the B1 race")
	}
	require.Equal(t, map[string]int{"UPDATE": 2, "SELECT": 2, "INSERT": 1, "DELETE": 1, "BEGIN": 1, "COMMIT": 1}, counts.snapshot(), "the narrow stop race adds only the one activity update")
	var raw []byte
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT batch_details FROM scheduled_test_results WHERE plan_id=$1 ORDER BY id DESC LIMIT 1`, p.ID).Scan(&raw))
	var batch service.WhitelistBatchState
	require.NoError(t, json.Unmarshal(raw, &batch))
	require.Equal(t, service.WhitelistStopUserRequested, batch.StopReason)
	require.Empty(t, batch.LeaseToken)
	require.Equal(t, "pending", batch.Models[1].Status, "the proposed replacement was never claimed after stop")
	require.Empty(t, batch.Models[1].Attempts)
}
