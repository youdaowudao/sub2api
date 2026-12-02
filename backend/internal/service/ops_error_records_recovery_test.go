//go:build !red_old

package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func (r *opsErrorRecordsProjectionRepo) LoadErrorRecordRecovery(ctx context.Context, ids []int64, _, _ time.Time) (map[int64]*OpsErrorRecovery, error) {
	r.recoveryCalls++
	r.recoveryIDs = ids
	deadline, _ := ctx.Deadline()
	r.recoveryDeadline = time.Until(deadline)
	if r.recoveryBlock {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if r.recoveryFailure != nil {
		return nil, r.recoveryFailure
	}
	return map[int64]*OpsErrorRecovery{2: {State: "high_risk"}}, nil
}

func TestOpsErrorRecordsRecoveryReadBudget(t *testing.T) {
	start, end := time.Now().Add(-time.Hour), time.Now()
	for _, tc := range []struct {
		name          string
		ids           []int64
		filter        string
		noWindow      bool
		member, block bool
		failure       error
		wantCalls     int
		wantError     string
	}{
		{name: "one deduplicated batch", ids: []int64{2, 2, 0}, wantCalls: 1},
		{name: "no recent candidate", ids: []int64{0}},
		{name: "old client", ids: []int64{2}, noWindow: true},
		{name: "member", ids: []int64{2}, member: true},
		{name: "active filter", ids: []int64{2}, filter: "high_risk"},
		{name: "timeout preserves list", ids: []int64{2}, block: true, wantCalls: 1, wantError: "timeout"},
		{name: "database failure preserves list", ids: []int64{2}, failure: fmt.Errorf("synthetic failure"), wantCalls: 1, wantError: "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &OpsErrorRecordsFilter{OpsErrorLogFilter: OpsErrorLogFilter{StartTime: &start, EndTime: &end, Page: 1, PageSize: 10}, RecoveryWindowStart: &start, RecoveryAsOf: &end, RecoveryState: tc.filter}
			if tc.noWindow {
				f.RecoveryWindowStart = nil
			}
			result := &OpsErrorRecordsList{Total: 1, TotalRecords: 3, Items: []*OpsErrorRecord{}}
			for _, id := range tc.ids {
				result.Items = append(result.Items, &OpsErrorRecord{RecoveryCandidateID: id, RepresentativeID: 1})
			}
			repo := &opsErrorRecordsProjectionRepo{result: result, recoveryFailure: tc.failure, recoveryBlock: tc.block}
			svc := NewOpsService(repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			var got *OpsErrorRecordsList
			var err error
			if tc.member {
				got, err = svc.GetErrorRecordMembers(context.Background(), f, 1)
			} else {
				got, err = svc.GetErrorRecords(context.Background(), f)
			}
			require.NoError(t, err)
			require.Equal(t, 1, repo.listCalls)
			require.Equal(t, tc.wantCalls, repo.recoveryCalls)
			require.Equal(t, tc.wantError, got.RecoveryError)
			require.EqualValues(t, 3, got.TotalRecords)
			require.Len(t, got.Items, len(tc.ids))
			if tc.wantCalls == 1 {
				require.Equal(t, []int64{2}, repo.recoveryIDs)
				require.Positive(t, repo.recoveryDeadline)
				require.LessOrEqual(t, repo.recoveryDeadline, 300*time.Millisecond)
				if tc.wantError != "" {
					require.Empty(t, got.Recovery)
				} else {
					require.Equal(t, "high_risk", got.Recovery[2].State)
				}
			}
		})
	}
}

func TestOpsErrorRecordsRecoveryUsesRemainingBudget(t *testing.T) {
	start, end := time.Now().Add(-time.Hour), time.Now()
	f := &OpsErrorRecordsFilter{OpsErrorLogFilter: OpsErrorLogFilter{StartTime: &start, EndTime: &end}, RecoveryWindowStart: &start, RecoveryAsOf: &end}
	for _, expired := range []bool{false, true} {
		t.Run(fmt.Sprintf("expired=%v", expired), func(t *testing.T) {
			repo := &opsErrorRecordsProjectionRepo{result: &OpsErrorRecordsList{Items: []*OpsErrorRecord{{RecoveryCandidateID: 2}}, Total: 1}, listWaitForExpiry: expired, recoveryBlock: true}
			svc := NewOpsService(repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			got, err := svc.GetErrorRecords(ctx, f)
			require.NoError(t, err)
			require.EqualValues(t, 1, got.Total)
			require.Equal(t, "timeout", got.RecoveryError)
			require.Equal(t, 1, repo.listCalls)
			if expired {
				require.Zero(t, repo.recoveryCalls)
			} else {
				require.Equal(t, 1, repo.recoveryCalls)
				require.LessOrEqual(t, repo.recoveryDeadline, 100*time.Millisecond)
			}
		})
	}
}
