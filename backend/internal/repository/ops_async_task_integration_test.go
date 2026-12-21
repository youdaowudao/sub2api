//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/requestobservation"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestOpsAsyncTaskMergesLateVideoEvidenceAndSearchesLogicalStatus(t *testing.T) {
	ctx := context.Background()
	repo := NewOpsRepository(integrationDB).(*opsRepository)
	taskID := "video_fixture_" + uuid.NewString()
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM ops_error_logs WHERE async_task->>'task_id'=$1`, taskID)
	})
	at := time.Now().UTC().Truncate(time.Second)
	makeEntry := func(rank int) *service.OpsInsertErrorLogInput {
		meta := service.NewOpsAsyncTask("video_relay", taskID, "generation")
		meta.EvidenceRank = rank
		meta.Stage = "generation"
		meta.ResultState = "unknown"
		meta.ReasonCode = "unconfirmed"
		meta.Dispatch = "unknown"
		e := service.OpsAsyncFailure(meta, 504, "internal", "Task result unknown")
		e.ErrorOwner = "platform"
		e.ErrorSource = "gateway"
		e.Severity = "P1"
		e.Platform = "openai"
		e.CreatedAt = at
		return e
	}
	firstLate := makeEntry(1)
	firstLate.AsyncTask.UpstreamRequestID = "first-request"
	firstLate.AsyncTask.Dispatch = "sent"
	firstLate.RequestObservation = &requestobservation.Snapshot{ClientTransport: "http", Input: &requestobservation.Input{InputImages: 4}}
	duration := int64(123)
	firstLate.DurationMs = &duration
	account := int64(636)
	firstLate.AccountID = &account
	id, err := repo.InsertErrorLog(ctx, firstLate)
	require.NoError(t, err)
	require.Positive(t, id)
	secondLate := makeEntry(1)
	secondLate.AsyncTask.UpstreamTaskID = "second-task"
	secondLate.AsyncTask.Dispatch = "sent"
	correctedID, err := repo.InsertErrorLog(ctx, secondLate)
	require.NoError(t, err)
	require.Equal(t, id, correctedID)
	original := makeEntry(0)
	status := 504
	original.UpstreamStatusCode = &status
	original.AsyncTask.UpstreamObservedAtMs = at.UnixMilli()
	original.AsyncTask.ObservedRequestID = "provider-observation"
	_, err = repo.InsertErrorLog(ctx, original)
	require.NoError(t, err)
	duplicateID, err := repo.InsertErrorLog(ctx, secondLate)
	require.NoError(t, err)
	require.Zero(t, duplicateID)
	detail, err := repo.GetAdminErrorLogByID(ctx, id)
	require.NoError(t, err)
	require.Equal(t, "first-request", detail.AsyncTask.UpstreamRequestID)
	require.Equal(t, "second-task", detail.AsyncTask.UpstreamTaskID)
	require.Equal(t, 504, *detail.UpstreamStatusCode)
	require.Equal(t, account, *detail.AccountID)
	require.Equal(t, firstLate.RequestObservation, detail.RequestObservation)
	require.Equal(t, &duration, detail.DurationMs)
	public, err := repo.GetErrorLogByID(ctx, id)
	require.NoError(t, err)
	publicJSON, err := json.Marshal(public)
	require.NoError(t, err)
	require.NotContains(t, string(publicJSON), `"request_observation"`)
	require.NotContains(t, string(publicJSON), `"async_task"`)
	corrected := makeEntry(2)
	corrected.AsyncTask.ReasonCode = "upstream_rejected"
	corrected.AsyncTask.Dispatch = "sent"
	corrected.ErrorOwner = "provider"
	corrected.ErrorPhase = "upstream"
	corrected.StatusCode = 502
	actual := 200
	corrected.UpstreamStatusCode = &actual
	corrected.AccountID = &account
	require.NoError(t, repo.UpdateErrorResolution(ctx, id, true, nil, nil))
	_, err = repo.InsertErrorLog(ctx, corrected)
	require.NoError(t, err)
	_, err = repo.InsertErrorLog(ctx, original)
	require.NoError(t, err)
	detail, err = repo.GetAdminErrorLogByID(ctx, id)
	require.NoError(t, err)
	require.Equal(t, 502, detail.StatusCode)
	require.Equal(t, 200, *detail.UpstreamStatusCode)
	require.True(t, detail.Resolved)
	require.Equal(t, firstLate.RequestObservation, detail.RequestObservation)
	start, end := at.Add(-time.Minute), at.Add(time.Minute)
	filter := &service.OpsErrorRecordsFilter{OpsErrorLogFilter: service.OpsErrorLogFilter{StartTime: &start, EndTime: &end, Page: 1, PageSize: 10, View: "all"}, TaskID: taskID, Scope: "all", Display: "raw", Finance: "include"}
	rows, err := repo.ListErrorRecords(ctx, filter)
	require.NoError(t, err)
	require.EqualValues(t, 1, rows.TotalRecords)
	require.Len(t, rows.Items, 1)
	require.Equal(t, 502, rows.Items[0].StatusCode)
	filter.Display = "grouped"
	rows, err = repo.ListErrorRecords(ctx, filter)
	require.NoError(t, err)
	require.Len(t, rows.Items, 1)
	require.Equal(t, 502, rows.Items[0].Representative.StatusCode)
	members, err := repo.ListErrorRecordMembers(ctx, filter, rows.Items[0].RepresentativeID)
	require.NoError(t, err)
	require.Len(t, members.Items, 1)
	require.Equal(t, 502, members.Items[0].StatusCode)
}

func TestOpsAsyncConcurrentBatchesKeepOrdinaryRowsAndDefinitiveEvidence(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	repo := NewOpsRepository(integrationDB).(*opsRepository)
	idA, idB := "video_fixture_"+uuid.NewString(), "video_fixture_"+uuid.NewString()
	ordinaryA, ordinaryB := "fixture-"+uuid.NewString(), "fixture-"+uuid.NewString()
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(context.Background(), `DELETE FROM ops_error_logs WHERE async_task->>'task_id' IN ($1,$2) OR request_id IN ($3,$4)`, idA, idB, ordinaryA, ordinaryB)
	})
	makeEntry := func(id string, rank int) *service.OpsInsertErrorLogInput {
		m := service.NewOpsAsyncTask("video_relay", id, "generation")
		m.EvidenceRank = rank
		m.Stage = "generation"
		m.ResultState = "unknown"
		m.ReasonCode = "unconfirmed"
		m.Dispatch = "sent"
		e := service.OpsAsyncFailure(m, 504, "internal", "fixture generation state unknown")
		e.ErrorOwner = "platform"
		e.ErrorSource = "gateway"
		e.Severity = "P1"
		e.Platform = "openai"
		if rank == 2 {
			m.Dispatch = "not_sent"
			m.ReasonCode = "not_sent"
			m.ResultState = "failed"
			e.StatusCode = 503
		} else {
			account := int64(636)
			e.AccountID = &account
			m.UpstreamRequestID = "fixture-upstream"
		}
		return e
	}
	ordinary := func(id string) *service.OpsInsertErrorLogInput {
		return &service.OpsInsertErrorLogInput{RequestObservation: &requestobservation.Snapshot{ClientTransport: "ws", Input: &requestobservation.Input{InputImages: 2}}, RequestID: id, StatusCode: 500, ErrorPhase: "internal", ErrorType: "api_error", ErrorOwner: "platform", ErrorSource: "gateway", ErrorMessage: "ordinary fixture", Severity: "P1", CreatedAt: time.Now()}
	}
	// Rank 2 already persisted must not regress when two competing batches arrive.
	definitiveID, err := repo.InsertErrorLog(ctx, makeEntry(idA, 2))
	require.NoError(t, err)
	start := make(chan struct{})
	done := make(chan error, 2)
	go func() {
		<-start
		_, err := repo.BatchInsertErrorLogs(ctx, []*service.OpsInsertErrorLogInput{makeEntry(idA, 0), ordinary(ordinaryA), makeEntry(idB, 1)})
		done <- err
	}()
	go func() {
		<-start
		_, err := repo.BatchInsertErrorLogs(ctx, []*service.OpsInsertErrorLogInput{makeEntry(idB, 1), ordinary(ordinaryB), makeEntry(idA, 1)})
		done <- err
	}()
	close(start)
	require.NoError(t, <-done)
	require.NoError(t, <-done)
	var count int
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ops_error_logs WHERE async_task->>'task_id' IN ($1,$2) OR request_id IN ($3,$4)`, idA, idB, ordinaryA, ordinaryB).Scan(&count))
	require.Equal(t, 4, count)
	for _, requestID := range []string{ordinaryA, ordinaryB} {
		var ordinaryID int64
		require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT id FROM ops_error_logs WHERE request_id=$1`, requestID).Scan(&ordinaryID))
		ordinaryDetail, err := repo.GetAdminErrorLogByID(ctx, ordinaryID)
		require.NoError(t, err)
		require.Nil(t, ordinaryDetail.AsyncTask)
		require.Equal(t, ordinary(requestID).RequestObservation, ordinaryDetail.RequestObservation)
	}
	detail, err := repo.GetAdminErrorLogByID(ctx, definitiveID)
	require.NoError(t, err)
	require.Equal(t, "not_sent", detail.AsyncTask.Dispatch)
	require.Nil(t, detail.AccountID)
	require.Empty(t, detail.AsyncTask.UpstreamRequestID)
	require.Equal(t, 503, detail.StatusCode)
}
