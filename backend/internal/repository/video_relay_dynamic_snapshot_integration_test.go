//go:build integration && !red_old

package repository

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestVideoRelayDynamicSnapshotPersistenceAndClosedSend(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 5)
	task.Seconds = 5
	upstream := 2.0
	task.UpstreamCost = &upstream
	repo := NewVideoRelayRepository(integrationDB)
	task.BillingSnapshotRaw = []byte(`{"version":1,"mode":"reference_seconds","base_sale":"3","base_cost":"1","reference_sale_per_second":"0.4","reference_cost_per_second":"0.2","rate_multiplier":"1","reference_cap_seconds":"5","reference_count":1,"limit_le_output":true}`)
	require.NoError(t, repo.Reserve(ctx, &task))
	got, err := repo.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
	require.NoError(t, err)
	require.True(t, got.HasDynamicBilling())
	snap, err := got.DynamicBillingSnapshot()
	require.NoError(t, err)
	require.Equal(t, "5", snap.ReferenceCap)
	_, err = repo.AcquireSend(ctx, &task)
	require.ErrorIs(t, err, service.ErrVideoRelayNoSend)
	assertVideoRelayFunds(t, integrationDB, task, 5, 5, 0)
	fixed := newVideoRelayTask(t, 10, 5)
	require.NoError(t, repo.Reserve(ctx, &fixed))
	require.False(t, fixed.HasDynamicBilling())
}

// The final-authorization case deliberately presents a synthetic dynamic
// marker only inside the authorization callback after inline preparation.
type dynamicQueueFinalProbe struct {
	*inlineQueueProbe
	final    bool
	snapshot []byte
}

func (p *dynamicQueueFinalProbe) AcquireQueueSend(ctx context.Context, task *service.VideoRelayTask, authorize func(*service.VideoRelayQueueSources) error) (*service.VideoRelayTask, error) {
	return p.inlineQueueProbe.AcquireQueueSend(ctx, task, func(sources *service.VideoRelayQueueSources) error {
		if p.final {
			task.BillingSnapshotRaw = p.snapshot
		}
		return authorize(sources)
	})
}

func TestVideoRelayDynamicClosedQueueRefundsThroughRealSender(t *testing.T) {
	ctx := context.Background()
	snapshot := []byte(`{"version":1,"mode":"reference_seconds","base_sale":"0.3","base_cost":"0.1","reference_sale_per_second":"0.04","reference_cost_per_second":"0.02","rate_multiplier":"1","reference_cap_seconds":"5","reference_count":1,"limit_le_output":true}`)
	for _, mode := range []string{"ordinary", "inline", "inline_final", "refund_rollback", "db_changed"} {
		t.Run(mode, func(t *testing.T) {
			task := newVideoRelayTask(t, 10, .5)
			var posts atomic.Int32
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				posts.Add(1)
				w.WriteHeader(http.StatusInternalServerError)
			}))
			defer provider.Close()
			configureInlineRelayFixture(t, task, provider.URL, "synthetic-dynamic-queue")
			actual := NewVideoRelayRepository(integrationDB)
			probe := &dynamicQueueFinalProbe{inlineQueueProbe: &inlineQueueProbe{VideoRelayRepository: actual, VideoRelayQueueRepository: actual.(service.VideoRelayQueueRepository), VideoRelayInlineQueueRepository: actual.(service.VideoRelayInlineQueueRepository)}, final: mode == "inline_final", snapshot: snapshot}
			h := newVideoRelayAuditRouterConfigured(t, integrationDB, probe, testRedis(t), func(cfg *config.Config) {
				cfg.Gateway.MaxBodySize = 512 * 1024
				cfg.Gateway.TextMaxBodySize = 512 * 1024
				cfg.Gateway.RequestBodyMemoryBudgetBytes = 1024 * 1024
			})
			key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, task.APIKeyID)
			require.NoError(t, err)
			body := videoRelayQueueFixtureBody
			if mode == "inline" || mode == "inline_final" {
				body = `{"model":"video-public","prompt":"fixture","seconds":5,"resolution":"480p","images":["` + strings.Repeat("A", 64*1024) + `"]}`
			}
			task.TaskID = inlineAcceptedID(t, videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", body))
			if mode != "inline_final" && mode != "db_changed" {
				_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET billing_snapshot=$2::jsonb WHERE task_id=$1", task.TaskID, string(snapshot))
				require.NoError(t, err)
			}
			claim := func() *service.VideoRelayTask {
				makeVideoRelayTaskDue(t, integrationDB, task.TaskID)
				c, e := probe.ClaimQueue(ctx)
				require.NoError(t, e)
				require.NotNil(t, c)
				require.Equal(t, task.TaskID, c.TaskID)
				return c
			}
			if mode == "refund_rollback" {
				_, err = integrationDB.ExecContext(ctx, "ALTER TABLE video_relay_tasks ADD CONSTRAINT dynamic_fixture_refund_rollback CHECK (task_id <> "+pq.QuoteLiteral(task.TaskID)+" OR billing_state <> 'refunded')")
				require.NoError(t, err)
				h.tracker.ProcessQueueClaim(ctx, claim())
				_, err = integrationDB.ExecContext(ctx, "ALTER TABLE video_relay_tasks DROP CONSTRAINT dynamic_fixture_refund_rollback")
				require.NoError(t, err)
				held, e := actual.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
				require.NoError(t, e)
				require.Equal(t, service.VideoRelayHeld, held.BillingState)
				require.Empty(t, held.ErrorMessage)
				assertVideoRelayFunds(t, integrationDB, task, 9.5, .5, 0)
			}
			if mode == "db_changed" {
				stale := claim()
				_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET billing_snapshot=$2::jsonb WHERE task_id=$1", task.TaskID, string(snapshot))
				require.NoError(t, err)
				h.tracker.ProcessQueueClaim(ctx, stale)
				held, e := actual.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
				require.NoError(t, e)
				require.Equal(t, service.VideoRelayHeld, held.BillingState)
				require.Nil(t, held.SentAt)
				require.Zero(t, posts.Load())
				assertVideoRelayFunds(t, integrationDB, task, 9.5, .5, 0)
			}
			finalClaim := claim()
			if finalClaim.HasDynamicBilling() {
				// Query exactly the two existing projections; both contain
				// current group pricing only for the dynamic claim.
				sources, e := readVideoRelayQueueSources(ctx, integrationDB, finalClaim, false)
				require.NoError(t, e)
				require.NotEmpty(t, sources.Group.ModelPricing)
				if mode == "inline" {
					sources, e = readVideoRelayQueueSources(ctx, integrationDB, finalClaim, true)
					require.NoError(t, e)
					require.NotEmpty(t, sources.Group.ModelPricing)
				}
			}
			h.tracker.ProcessQueueClaim(ctx, finalClaim)
			got, err := actual.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
			require.NoError(t, err)
			require.Equal(t, service.VideoRelayRefunded, got.BillingState)
			require.Equal(t, service.VideoRelayNotSent, got.FailureReason)
			require.Nil(t, got.SentAt)
			require.Contains(t, service.VideoRelayTaskFailureMessage(got), "参考计费配置或上限变化")
			assertVideoRelayFunds(t, integrationDB, task, 10, 0, 0)
			require.Zero(t, posts.Load())
			if mode == "inline" {
				require.EqualValues(t, 1, probe.prepares.Load())
				require.Zero(t, probe.reads.Load())
				require.Zero(t, probe.grants.Load())
			}
			if mode == "inline_final" {
				require.EqualValues(t, 1, probe.prepares.Load())
				require.EqualValues(t, 1, probe.reads.Load())
				require.EqualValues(t, 1, probe.grants.Load())
			}
		})
	}
}
