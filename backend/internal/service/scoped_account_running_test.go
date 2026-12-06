//go:build unit && !red_old

package service

import (
	"context"
	"database/sql"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

type accountOpsRunningRepo struct {
	AccountRepository
	resources []adminaccess.Account
	reads     int
}

func (r *accountOpsRunningRepo) AccountAccessResources(_ context.Context, ids []int64) ([]adminaccess.Account, error) {
	r.reads++
	return r.resources, nil
}

func TestAccountOpsRunningScopeAndHiddenSearch(t *testing.T) {
	g, other := int64(10), int64(20)
	repo := &accountOpsRunningRepo{resources: []adminaccess.Account{{ID: 1, Type: AccountTypeAPIKey, Platform: PlatformOpenAI, GroupIDs: []int64{g, other}}}}
	ops := &OpsService{accountRepo: repo}
	snapshot := RunningSnapshot{Available: true, Rows: []RunningRequestRow{
		{ExecutionID: 1, AccountID: 1, GroupID: &g, UserID: 47, UserName: "private-customer", APIKeyName: "private-key", AccountName: "visible", RequestedModel: "public"},
		{ExecutionID: 2, AccountID: 1, GroupID: &other, AccountName: "visible"},
		{ExecutionID: 3, AccountID: 2, GroupID: &g},
	}}
	ctx := accountOpsTestContext(g)
	rows, err := ops.ScopedRunningRequests(ctx, snapshot, RunningFilter{})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.EqualValues(t, 1, rows[0].ExecutionID)
	require.Equal(t, 1, repo.reads, "one batch, not one lookup per record")
	for _, query := range []string{"private-customer", "private-key", "#47"} {
		rows, err = ops.ScopedRunningRequests(ctx, snapshot, RunningFilter{Query: query})
		require.NoError(t, err)
		require.Empty(t, rows)
	}
	require.Equal(t, 1, repo.reads, "no candidate means no metadata query")
	outsideOnly := snapshot
	outsideOnly.Rows = []RunningRequestRow{{AccountID: 200, GroupID: &other}}
	rows, err = ops.ScopedRunningRequests(ctx, outsideOnly, RunningFilter{})
	require.NoError(t, err)
	require.Empty(t, rows)
	require.Equal(t, 1, repo.reads, "known out-of-scope groups require no metadata read")
	repo.resources[0].GroupIDs = []int64{other}
	rows, err = ops.ScopedRunningRequests(ctx, snapshot, RunningFilter{})
	require.NoError(t, err)
	require.Empty(t, rows, "membership removal is effective on the next read")
}

func TestAccountOpsRunningPageAndUngrouped(t *testing.T) {
	ctx := accountOpsTestContext(10)
	g, other := int64(10), int64(20)
	a := Account{ID: 1, Type: AccountTypeAPIKey, Platform: PlatformOpenAI, GroupIDs: []int64{g, other}}
	snapshot := RunningSnapshot{Available: true, Rows: []RunningRequestRow{{AccountID: 1, GroupID: &g}, {AccountID: 1, GroupID: &other}, {AccountID: 1}}}
	visible := ScopeAccountRunningSnapshot(ctx, snapshot, []Account{a})
	require.Len(t, visible.Rows, 1)
	require.Len(t, snapshot.Rows, 3, "do not mutate the shared snapshot")
	require.False(t, StandardAccountCoversWholeGroup(ctx, g))
	p := adminaccess.FromContext(ctx)
	p.Policy.Rules[0].AccountTypes = []string{"oauth", "setup-token", "apikey", "upstream", "bedrock", "service_account"}
	p.Policy.Rules[0].Platforms = nil
	require.True(t, StandardAccountCoversWholeGroup(ctx, g), "the empty-type preset now covers the whole selected group")
	resource := scopedAccountResource(&a)
	require.False(t, StandardAccountRecordAllowed(ctx, resource, nil))
	p.Policy.Rules[0].IncludeUngrouped = true
	resource.GroupIDs = nil
	require.True(t, StandardAccountRecordAllowed(ctx, resource, nil))
	require.False(t, StandardAccountRecordAllowed(ctx, resource, &g), "ungrouped is not an authorization for historical group records")
}

type accountOpsBusyWhitelistRepo struct {
	ScheduledTestPlanRepository
	ScheduledManualWhitelistRepo
	plan  *ScheduledTestPlan
	err   error
	reads int
}

func (r *accountOpsBusyWhitelistRepo) GetManualWhitelistPlan(context.Context, int64) (*ScheduledTestPlan, error) {
	r.reads++
	return r.plan, r.err
}
func TestAccountOpsWhitelistFullSlotDoesNotExposeForeignRun(t *testing.T) {
	repo := &accountOpsBusyWhitelistRepo{}
	svc := NewScheduledTestService(repo, nil, nil)
	runner := NewScheduledTestRunnerService(repo, svc, nil, nil, nil)
	defer runner.manualCancel()
	runner.manualReady = true
	for range cap(runner.manualSlots) {
		runner.manualSlots <- struct{}{}
	}
	ctx := accountOpsTestContext(10)
	repo.err = ErrAccountNotFound
	view, err := runner.startManualNow(ctx, 99, ManualWhitelistStartOptions{Concurrency: 10})
	require.Nil(t, view)
	require.ErrorIs(t, err, ErrAccountNotFound, "foreign account stays hidden when all server slots are occupied")
	repo.err = sql.ErrNoRows
	view, err = runner.startManualNow(ctx, 99, ManualWhitelistStartOptions{Concurrency: 10})
	require.Nil(t, view)
	require.Equal(t, 503, infraerrors.Code(err), "allowed account without a run gets the original busy result")
	repo.err = nil
	repo.plan = &ScheduledTestPlan{ID: 1, AccountID: 99, Kind: ScheduledTestWhitelistManual, Enabled: true}
	view, err = runner.startManualNow(ctx, 99, ManualWhitelistStartOptions{Concurrency: 10})
	require.NoError(t, err)
	require.EqualValues(t, 99, view.Plan.AccountID)
	require.Equal(t, 3, repo.reads, "each full-slot call uses just the original plan read and no write")
}
