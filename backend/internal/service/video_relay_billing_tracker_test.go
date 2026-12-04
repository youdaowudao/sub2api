//go:build unit && !red_old

package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type videoRelayReconcileFinishFixture struct {
	VideoRelayRepository
	finish  *VideoRelayReconcileFinish
	calls   int
	settles int
}

func (r *videoRelayReconcileFinishFixture) FinishClaim(_ context.Context, task *VideoRelayTask, finish VideoRelayTrackingFinish) (*VideoRelayTask, error) {
	r.calls++
	r.finish = finish.Reconciliation
	return task, nil
}
func (r *videoRelayReconcileFinishFixture) Settle(_ context.Context, task *VideoRelayTask, change VideoRelaySettlement) (*VideoRelayTask, *UsageBillingApplyResult, error) {
	r.settles++
	return task, nil, errors.New("synthetic transaction rollback")
}
func TestVideoRelayReconcileReadDeadlineAndRatioOwnership(t *testing.T) {
	for _, mode := range []string{"past_window", "past_lease", "log_cancelled", "log_not_ready", "ratio_do_failed", "log_cross_window", "log_cross_lease", "ratio_cross_lease", "ratio_mismatch"} {
		t.Run(mode, func(t *testing.T) {
			task := fixtureVideoRelayBillTask(t, 1, "status", "500000", "1")
			task.UserID, task.APIKeyID, task.GroupID = 7, 31, 9
			now := time.Now()
			observed := now.Add(-10 * time.Second)
			lease := now.Add(30 * time.Second)
			start := now
			if mode == "past_window" {
				observed = now.Add(-119 * time.Second)
				start = now.Add(-2 * time.Second)
			}
			if mode == "past_lease" {
				lease = now.Add(time.Second)
				start = now.Add(-2 * time.Second)
			}
			if mode == "log_cross_window" {
				observed = now.Add(-VideoRelayBillingWindow + 250*time.Millisecond)
			}
			if mode == "log_cross_lease" || mode == "ratio_cross_lease" {
				lease = now.Add(250 * time.Millisecond)
			}
			task.BillingCompletionObservedAt = &observed
			task.TrackingLease = &lease
			task.BillingGrantedAt = now
			raw, e := NewVideoRelayReconciliation(true, true)
			require.NoError(t, e)
			task.BillingReconciliationRaw = raw
			upstream, cancel := context.WithCancel(context.Background())
			defer cancel()
			logCalls, ratioCalls := 0, 0
			client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/api/status" {
					ratioCalls++
					require.Empty(t, req.Header.Get("Authorization"))
					if mode == "ratio_cross_lease" {
						<-req.Context().Done()
						return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader([]byte(`{"success":true,"data":{"quota_per_unit":500000}}`)))}, nil
					}
					if mode == "ratio_mismatch" {
						return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader([]byte(`{"success":true,"data":{"quota_per_unit":500001}}`)))}, nil
					}
					return nil, errors.New("synthetic dial failure")
				}
				logCalls++
				require.Equal(t, "Bearer fixture-key", req.Header.Get("Authorization"))
				require.Equal(t, int64(9), headerOverrideScopeFromContext(req.Context()).groupID)
				var body []byte
				if mode == "log_not_ready" {
					body = []byte(`{"success":true,"data":[]}`)
				} else {
					body = fixtureVideoBillBody(fixtureInitialVideoBill(fixtureBillContent("seconds: 6"), 675000))
				}
				if mode == "log_cancelled" {
					cancel()
				}
				if mode == "log_cross_window" || mode == "log_cross_lease" {
					<-req.Context().Done()
				}
				return &http.Response{StatusCode: 200, Header: http.Header{"X-New-Api-Version": []string{"fixture-paid-v1"}}, Body: io.NopCloser(bytes.NewReader(body))}, nil
			})}
			gateway := &OpenAIGatewayService{httpUpstream: videoRelayTestTransport{client: client}}
			store := &videoRelayReconcileFinishFixture{}
			tracker := NewVideoRelayTracker(NewVideoRelayService(store, gateway, nil))
			collection, e := canonicalVideoRelayCollectionURL("https://fixture.test")
			require.NoError(t, e)
			route := &videoRelayRoute{account: &Account{ID: 1}, collection: collection, bearer: "fixture-key", logURL: "https://fixture.test/api/log/token"}
			tracker.readVideoReconciliation(context.Background(), upstream, context.Background(), task, route, start)
			require.Equal(t, 1, store.calls)
			require.NotNil(t, store.finish)
			if mode == "past_window" || mode == "past_lease" {
				require.Zero(t, logCalls)
			} else {
				require.Equal(t, 1, logCalls)
			}
			if mode == "ratio_do_failed" || mode == "ratio_cross_lease" || mode == "ratio_mismatch" {
				require.Equal(t, 1, ratioCalls)
				require.False(t, store.finish.ReleaseRatio)
				require.Equal(t, 1, store.settles, "an actual ratio failure has no remaining ratio opportunity")
				require.True(t, store.finish.Facts.RatioSubmitted)
				if mode == "ratio_cross_lease" {
					require.Empty(t, store.finish.Facts.ObservedQPU)
				}
				if mode == "ratio_mismatch" {
					require.Equal(t, "500001", store.finish.Facts.ObservedQPU)
				}
			} else {
				require.Zero(t, ratioCalls)
				require.True(t, store.finish.ReleaseRatio)
			}
			if mode == "log_cancelled" || mode == "log_cross_window" || mode == "log_cross_lease" {
				require.Equal(t, "unknown", store.finish.Facts.NetQuality)
				require.Nil(t, store.finish.Facts.ReferenceSeconds)
			}
		})
	}
}
