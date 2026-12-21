//go:build unit && !red_old

package service

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestVideoRelayOpsUsesActualObservationAndStorageOutcome(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	task := &VideoRelayTask{TaskID: "video_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", UserID: 1, APIKeyID: 2, GroupID: 3, AccountID: 636, Model: "fixture", UpstreamModel: "fixture-upstream", Status: VideoRelayStatusUnconfirmed, BillingState: VideoRelayHeld, CreatedAt: now.Add(-time.Minute)}
	store := &videoRelaySubmissionStore{task: *task}
	svc := NewVideoRelayService(store, nil, nil)
	var entries []*OpsInsertErrorLogInput
	recorder := &AsyncTaskErrorRecorder{RecordFunc: func(_ context.Context, _ *gin.Context, e *OpsInsertErrorLogInput) { entries = append(entries, e) }}
	svc.ops = recorder
	updated, result, err := svc.settleVideoRelay(ctx, ctx, task, VideoRelaySettlement{FailureReason: VideoRelayTrackingExpired, OpsObservation: &VideoRelayOpsObservation{HTTPStatus: 504, RequestID: "fixture-upstream-id", At: now, Message: "provider timed out"}})
	require.NoError(t, err)
	require.True(t, result.Applied)
	require.Equal(t, VideoRelayRefunded, updated.BillingState)
	require.Len(t, entries, 1)
	require.Equal(t, "upstream", entries[0].ErrorPhase)
	require.EqualValues(t, 636, *entries[0].AccountID)
	require.Equal(t, 504, *entries[0].UpstreamStatusCode)
	require.Equal(t, "unknown", entries[0].AsyncTask.ResultState)
	storage := storageServiceForFixture(&storageServiceFixture{head: func() (VideoStorageObject, error) {
		return VideoStorageObject{Marker: "wrong-fixture-marker", Status: http.StatusOK}, nil
	}}, true)
	storage.ops = recorder
	storageTask := storageTaskFixture(now)
	storageRepo := &storageRepoFixture{prepare: true}
	storage.ProcessStorageClaim(ctx, storageRepo, storageTask, now)
	require.Len(t, storageRepo.updates, 1)
	require.Equal(t, VideoStorageFailed, storageRepo.updates[0].State)
	require.Len(t, entries, 2)
	require.Equal(t, "delivery", entries[1].AsyncTask.Fact)
	require.Equal(t, "internal", entries[1].ErrorPhase)
	require.EqualValues(t, storageTask.AccountID, *entries[1].AccountID)
}
