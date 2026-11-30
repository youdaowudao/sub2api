package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGetAllGroupCapacityDoesNotAttributeUnscopedSlotsToGroups(t *testing.T) {
	accounts := &groupCapacityAccountRepoStub{rows: []GroupAccountCapacityRow{
		{GroupID: 10, AccountID: 7, Concurrency: 8},
		{GroupID: 20, AccountID: 7, Concurrency: 8},
	}}
	groups := &groupCapacityGroupRepoStub{groupIDs: []int64{10, 20}}
	cache := &groupCapacityConcurrencyCacheStub{counts: map[int64]int{7: 3}}
	svc := NewGroupCapacityService(accounts, groups, NewConcurrencyService(cache), nil, nil)
	result, err := svc.GetAllGroupCapacity(context.Background())
	require.NoError(t, err)
	raw, err := json.Marshal(result)
	require.NoError(t, err)
	var rows []map[string]any
	require.NoError(t, json.Unmarshal(raw, &rows))
	require.Len(t, rows, 2)
	for _, row := range rows {
		require.Equal(t, float64(0), row["concurrency_used"], "a control slot without a request group cannot be attributed to every account membership")
	}
}

type runningRedOpsAccounts struct {
	AccountRepository
	accounts []Account
}

func (r *runningRedOpsAccounts) ListOpsAccountsForStats(context.Context, string, *int64) ([]Account, error) {
	return r.accounts, nil
}

type runningRedOpsCache struct {
	ConcurrencyCache
}

func (*runningRedOpsCache) GetAccountsLoadBatch(_ context.Context, accounts []AccountWithConcurrency) (map[int64]*AccountLoadInfo, error) {
	result := make(map[int64]*AccountLoadInfo)
	for _, a := range accounts {
		result[a.ID] = &AccountLoadInfo{AccountID: a.ID, CurrentConcurrency: 3}
	}
	return result, nil
}
func TestOpsConcurrencyDoesNotAttributeUnscopedSlotsToGroups(t *testing.T) {
	svc := &OpsService{
		accountRepo: &runningRedOpsAccounts{accounts: []Account{{ID: 7, Concurrency: 8, Platform: PlatformOpenAI,
			Groups: []*Group{{ID: 10, Name: "A", Platform: PlatformOpenAI}, {ID: 20, Name: "B", Platform: PlatformOpenAI}},
		}}},
		concurrencyService: NewConcurrencyService(&runningRedOpsCache{}),
	}
	_, groups, accounts, _, err := svc.GetConcurrencyStats(context.Background(), "", nil)
	require.NoError(t, err)
	require.EqualValues(t, 3, accounts[7].CurrentInUse, "control value unchanged")
	raw, err := json.Marshal(groups)
	require.NoError(t, err)
	var rows map[string]map[string]any
	require.NoError(t, json.Unmarshal(raw, &rows))
	require.Len(t, rows, 2)
	for _, row := range rows {
		require.Equal(t, float64(0), row["current_in_use"])
	}
}
