//go:build integration

package repository

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestUsageLogPricingAnomalyDays(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	client := tx.Client()
	repo := newUsageLogRepositoryWithSQL(client, tx)
	user := mustCreateUser(t, client, &service.User{Email: "pricing-anomaly-" + uuid.NewString() + "@example.com"})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, Key: "pricing-anomaly-" + uuid.NewString(), Name: "fixture"})
	account := mustCreateAccount(t, client, &service.Account{Name: "pricing-anomaly"})
	group := mustCreateGroup(t, client, &service.Group{Name: "pricing-group-" + uuid.NewString(), RateMultiplier: 1})
	second := mustCreateGroup(t, client, &service.Group{Name: "pricing-second-" + uuid.NewString(), RateMultiplier: 1})
	_, err := tx.ExecContext(ctx, "UPDATE groups SET deleted_at=NOW() WHERE id=$1", second.ID)
	require.NoError(t, err)
	today := time.Date(2042, 11, 30, 0, 0, 0, 0, time.FixedZone("UTC+9", 9*3600))
	yesterday := today.AddDate(0, 0, -1)
	asOf := today.Add(5 * time.Hour)
	model, empty := "missing-model", ""
	create := func(at time.Time, missing *string, groupID *int64) *service.UsageLog {
		t.Helper()
		log := &service.UsageLog{UserID: user.ID, APIKeyID: key.ID, AccountID: account.ID, RequestID: uuid.NewString(), Model: "requested-model", CreatedAt: at, GroupID: groupID, PricingMissingModel: missing}
		inserted, err := repo.Create(ctx, log)
		require.NoError(t, err)
		require.True(t, inserted)
		got, err := repo.GetByID(ctx, log.ID)
		require.NoError(t, err)
		require.Equal(t, missing, got.PricingMissingModel)
		return log
	}
	create(yesterday.Add(-time.Second), &model, &group.ID)
	prior := create(yesterday, &model, &group.ID)
	create(today.Add(-time.Second), &model, &group.ID)
	create(today, &model, &group.ID)
	create(today.Add(time.Minute), &model, &group.ID)
	create(today.Add(2*time.Minute), &model, &second.ID)
	create(today.Add(3*time.Minute), &empty, nil)
	create(today.Add(4*time.Minute), nil, &group.ID) // historical/legitimate zero-cost row
	create(asOf, &model, &group.ID)
	create(asOf.Add(time.Second), &model, &group.ID)
	duplicate := *prior
	duplicate.PricingMissingModel = nil
	inserted, err := repo.Create(ctx, &duplicate)
	require.NoError(t, err)
	require.False(t, inserted)
	got, err := repo.GetPricingAnomalyDays(ctx, yesterday, today, asOf)
	require.NoError(t, err)
	require.Equal(t, "2042-11-30", got.Today.Date)
	require.Equal(t, "2042-11-29", got.Yesterday.Date)
	require.Len(t, got.Today.Items, 3)
	require.Equal(t, model, got.Today.Items[0].PricingModel)
	require.Equal(t, group.Name, got.Today.Items[0].GroupName)
	require.Equal(t, int64(2), got.Today.Items[0].Count)
	require.Equal(t, "2042-11-30T00:01:00+09:00", got.Today.Items[0].LastSeen)
	require.Equal(t, "", got.Today.Items[1].PricingModel)
	require.Nil(t, got.Today.Items[1].GroupID)
	require.Equal(t, second.Name, got.Today.Items[2].GroupName, "historical soft-deleted group name remains identifiable")
	require.Equal(t, int64(1), got.Today.Items[2].Count)
	require.Len(t, got.Yesterday.Items, 1)
	require.Equal(t, int64(2), got.Yesterday.Items[0].Count)
	require.Equal(t, "2042-11-29T23:59:59+09:00", got.Yesterday.Items[0].LastSeen)
}

// Isolate the selective planner sample from the shared integration table.
// Scan the real query with the same predicate and physical index shape as production.
func TestUsageLogPricingAnomalyPartialIndexPlan(t *testing.T) {
	ctx := context.Background()
	tx := testTx(t)
	var indexDefinition string
	require.NoError(t, tx.QueryRowContext(ctx, "SELECT indexdef FROM pg_indexes WHERE schemaname='public' AND indexname='idx_usage_logs_pricing_missing_created_at'").Scan(&indexDefinition))
	require.Contains(t, indexDefinition, "WHERE (pricing_missing_model IS NOT NULL)")
	_, err := tx.ExecContext(ctx, `CREATE TEMP TABLE usage_logs (LIKE public.usage_logs INCLUDING ALL EXCLUDING INDEXES) ON COMMIT DROP`)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `CREATE INDEX fixture_usage_created_at ON usage_logs(created_at)`)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `CREATE INDEX fixture_pricing_missing ON usage_logs(created_at) WHERE pricing_missing_model IS NOT NULL`)
	require.NoError(t, err)
	today := time.Date(2042, 11, 30, 0, 0, 0, 0, time.UTC)
	yesterday := today.AddDate(0, 0, -1)
	asOf := today.Add(time.Hour)
	_, err = tx.ExecContext(ctx, `INSERT INTO usage_logs(id,user_id,api_key_id,account_id,model,request_id,created_at)
 SELECT n,1,1,1,'normal','fixture-'||n::text,$1::timestamptz+(n%1000)*interval '1 second'
 FROM generate_series(1,10000) n`, yesterday)
	require.NoError(t, err)
	explain := func(label string) {
		t.Helper()
		_, err := tx.ExecContext(ctx, "ANALYZE pg_temp.usage_logs")
		require.NoError(t, err)
		rows, err := tx.QueryContext(ctx, "EXPLAIN (ANALYZE, BUFFERS) "+pricingAnomalyDaysQuery, yesterday, today, asOf)
		require.NoError(t, err)
		defer func() { _ = rows.Close() }()
		var lines []string
		for rows.Next() {
			var line string
			require.NoError(t, rows.Scan(&line))
			lines = append(lines, line)
		}
		require.NoError(t, rows.Err())
		require.NoError(t, rows.Close())
		plan := strings.Join(lines, "\n")
		t.Logf("%s; fixture plan (not production latency):\n%s", label, plan)
		require.Contains(t, plan, "fixture_pricing_missing")
	}
	explain("10000 normal rows, no missing prices")
	_, err = tx.ExecContext(ctx, `UPDATE usage_logs SET pricing_missing_model='rare-model' WHERE id<=10`)
	require.NoError(t, err)
	explain("10000 rows, 10 missing prices")
}
