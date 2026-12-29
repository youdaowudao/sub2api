//go:build integration && !red_old

package repository

import (
	"context"
	"github.com/shopspring/decimal"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func TestPartnerBatchImageQuoteInJob(t *testing.T) {
	ctx := context.Background()
	tx := testTx(t)
	repo := newBatchImageRepositoryWithSQL(tx)
	batchID := batchImageTestID(t, "create")

	job, err := repo.CreateBatchImageJob(ctx, service.CreateBatchImageJobParams{
		PartnerSiteID: 41, PartnerPurchaseRate: 0.375,
		BatchID:       batchID,
		UserID:        1001,
		Provider:      service.BatchImageProviderGeminiAPI,
		Model:         "gemini-2.5-flash-image",
		ItemCount:     2,
		EstimatedCost: 0.02,
	})
	require.NoError(t, err)
	require.Equal(t, int64(41), job.PartnerSiteID)
	require.Equal(t, 0.375, job.PartnerPurchaseRate)
}

func TestPartnerVideoHourlyCapture(t *testing.T) {
	task := newVideoRelayTask(t, 10, 5)
	t.Cleanup(func() { cleanupScopedVideoFixture(t, task) })
	ctx := context.Background()
	client := testEntClient(t)
	sites := NewPartnerRepository(client, &config.Config{})
	owner := mustCreateUser(t, client, &service.User{})
	site, err := sites.CreateSite(ctx, owner.ID, "test", map[string]string{})
	require.NoError(t, err)
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := integrationDB.ExecContext(ctx, query, args...)
		require.NoError(t, err)
	}
	t.Cleanup(func() {
		exec("DELETE FROM partner_usage_debt WHERE site_id=$1", site.ID)
		exec("DELETE FROM partner_hourly_usage WHERE site_id=$1", site.ID)
		exec("UPDATE users SET partner_site_id=NULL WHERE id=$1", task.UserID)
		for _, table := range []string{"partner_events", "partner_domains"} {
			exec("DELETE FROM "+table+" WHERE site_id=$1", site.ID)
		}
		exec("DELETE FROM partner_sites WHERE id=$1", site.ID)
		exec("DELETE FROM users WHERE id=$1", owner.ID)
	})
	exec("UPDATE users SET partner_site_id=$1 WHERE id=$2", site.ID, task.UserID)

	task.PartnerSiteID, task.PartnerPurchaseRate = site.ID, 0.6
	first := NewVideoRelayRepository(integrationDB)
	require.NoError(t, first.Reserve(ctx, &task))
	sent, err := first.AcquireSend(ctx, &task)
	require.NoError(t, err)
	current, err := first.RecordSubmission(ctx, sent, "partner-media", "tracking")
	require.NoError(t, err)
	require.NotNil(t, current)
	require.Equal(t, site.ID, current.PartnerSiteID)
	require.Equal(t, 0.6, current.PartnerPurchaseRate)
	for i := 0; i < 2; i++ {
		settled, _, err := first.Settle(ctx, current, service.VideoRelaySettlement{Completed: true})
		require.NoError(t, err)
		require.NotNil(t, settled)
		require.Equal(t, service.VideoRelayCharged, settled.BillingState)
	}
	var count int64
	var due, paid, main, retail decimal.Decimal
	require.NoError(t, integrationDB.QueryRowContext(ctx,
		"SELECT COALESCE(sum(requests),0),COALESCE(sum(amount_due),0),COALESCE(sum(amount_paid),0),COALESCE(sum(main_income),0),COALESCE(sum(owner_income),0) FROM partner_hourly_usage WHERE site_id=$1", site.ID).Scan(&count, &due, &paid, &main, &retail))
	require.Equal(t, int64(1), count)
	require.True(t, due.Equal(decimal.NewFromInt(5)))
	require.True(t, paid.Equal(decimal.NewFromInt(5)))
	require.True(t, main.Equal(decimal.NewFromInt(3)))
	require.True(t, retail.Equal(decimal.NewFromInt(2)))
}

// Run both the preflight and the locked CAS with an ordinary shop account.
// A queued item may keep yesterday's tariff but never a withdrawn entitlement.
func TestPartnerVideoQueueChecksSiteAtSend(t *testing.T) {
	for _, retire := range []bool{false, true} {
		t.Run(map[bool]string{false: "exclusive site offer", true: "owner paused after claim"}[retire], func(t *testing.T) {
			ctx := context.Background()
			task := newVideoRelayTask(t, 10, 0.5)
			t.Cleanup(func() { cleanupScopedVideoFixture(t, task) })
			client := testEntClient(t)
			settings := NewSettingRepository(client)
			policyKey := service.SettingKeyPartnerPolicy
			old, err := settings.Get(ctx, policyKey)
			if err != nil {
				require.ErrorIs(t, err, service.ErrSettingNotFound)
			}
			t.Cleanup(func() {
				if old != nil {
					require.NoError(t, settings.Set(ctx, policyKey, old.Value))
					return
				}
				_, err := integrationDB.ExecContext(ctx, "DELETE FROM settings WHERE key=$1", policyKey)
				require.NoError(t, err)
			})
			require.NoError(t, settings.Set(ctx, policyKey, `{"enabled":true}`))

			sites := NewPartnerRepository(client, &config.Config{})
			owner := mustCreateUser(t, client, &service.User{})
			site, err := sites.CreateSite(ctx, owner.ID, "test", map[string]string{})
			require.NoError(t, err)
			exec := func(query string, args ...any) {
				t.Helper()
				_, err := integrationDB.ExecContext(ctx, query, args...)
				require.NoError(t, err)
			}
			t.Cleanup(func() {
				exec("DELETE FROM partner_usage_debt WHERE site_id=$1", site.ID)
				exec("DELETE FROM partner_hourly_usage WHERE site_id=$1", site.ID)
				exec("UPDATE users SET partner_site_id=NULL WHERE id=$1", task.UserID)
				for _, table := range []string{"partner_events", "partner_domains"} {
					exec("DELETE FROM "+table+" WHERE site_id=$1", site.ID)
				}
				exec("DELETE FROM partner_sites WHERE id=$1", site.ID)
				exec("DELETE FROM users WHERE id=$1", owner.ID)
			})
			repo := NewVideoRelayRepository(integrationDB)
			setupVideoRelayAuditRoute(t, task, "https://fixture.invalid", "queue-current-permission")
			router := newVideoRelayAuditRouter(t, integrationDB, repo)
			key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, task.APIKeyID)
			require.NoError(t, err)
			exec("UPDATE users SET partner_site_id=$1 WHERE id=$2", site.ID, task.UserID)

			exec("UPDATE users SET restrict_public_groups=true WHERE id=$1", task.UserID)
			exec("UPDATE groups SET partner_available=true,is_exclusive=true WHERE id=$1", task.GroupID)

			request := func(h *service.PartnerHost) int {
				server := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					router.ServeHTTP(w, r.WithContext(service.WithPartnerHost(r.Context(), h)))
				})
				answer := videoRelayAuditRequest(server, key.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
				return answer.Code
			}
			require.Equal(t, http.StatusUnauthorized, request(&service.PartnerHost{ID: site.ID + 1, Enabled: true}))
			require.Equal(t, http.StatusOK, request(&service.PartnerHost{ID: site.ID, Enabled: true}))
			queue := repo.(service.VideoRelayQueueRepository)
			claim, err := queue.ClaimQueue(ctx)
			require.NoError(t, err)
			require.NotNil(t, claim)
			require.Equal(t, site.ID, claim.PartnerSiteID)
			require.Equal(t, task.UserID, claim.UserID)
			task.TaskID = claim.TaskID
			sent, err := queue.AcquireQueueSend(ctx, claim, func(sources *service.VideoRelayQueueSources) error {
				require.True(t, sources.BoundAccount)
				require.Equal(t, site.ID, sources.Key.PartnerSiteID)
				if retire {
					exec("UPDATE partner_sites SET state='paused' WHERE id=$1", site.ID)
				}
				return nil
			})
			if retire {
				require.ErrorIs(t, err, service.ErrVideoRelayQueueSourceChanged)
				require.Nil(t, sent)
			} else {
				require.NoError(t, err)
				require.NotNil(t, sent)
				require.Equal(t, site.ID, sent.PartnerSiteID)
				_, err = repo.RecordSubmission(ctx, sent, "partner-dequeue", "queue-"+claim.TaskID)
				require.NoError(t, err)
			}
		})
	}
}
