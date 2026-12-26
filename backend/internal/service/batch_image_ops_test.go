//go:build unit && !red_old

package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestBatchImageFailedTerminalReportsOnce(t *testing.T) {
	ctx := context.Background()
	repo := newFakeBatchImageRepository()
	accountID, groupID, keyID := int64(10), int64(8), int64(7)
	providerJob := "provider/fixture"
	job := &BatchImageJob{BatchID: "imgbatch_ops_failure", UserID: 6, APIKeyID: &keyID, GroupID: &groupID, AccountID: &accountID, Provider: "fake", Model: "fixture-model", Status: BatchImageJobStatusRunning, ProviderJobName: &providerJob, CreatedAt: time.Now().Add(-time.Minute)}
	repo.jobs[job.BatchID] = job
	provider := &fakeProcessorProvider{status: &BatchProviderStatus{InternalState: BatchProviderStateFailed, ErrorCode: "FAILED", ErrorMessage: "provider failed", HTTPStatus: 202}}
	processor := newTestBatchImageProcessor(repo, provider)
	var entries []*OpsInsertErrorLogInput
	processor.Ops = &AsyncTaskErrorRecorder{RecordFunc: func(_ context.Context, _ *gin.Context, entry *OpsInsertErrorLogInput) {
		entries = append(entries, entry)
	}}
	got, err := processor.Process(ctx, job.BatchID)
	require.NoError(t, err)
	require.True(t, got.Terminal)
	require.Len(t, entries, 1)
	require.Equal(t, job.BatchID, entries[0].AsyncTask.TaskID)
	require.Equal(t, accountID, *entries[0].AccountID)
	require.Equal(t, groupID, *entries[0].GroupID)
	require.Equal(t, 202, *entries[0].UpstreamStatusCode)
	_, err = processor.Process(ctx, job.BatchID)
	require.NoError(t, err)
	require.Len(t, entries, 1)
}

func TestBatchImagePartialFailureUsesItemEvidence(t *testing.T) {
	for _, tc := range []struct{ code, phase string }{{"SAFETY", "request"}, {"UNKNOWN", "upstream"}} {
		t.Run(tc.code, func(t *testing.T) {
			ctx := context.Background()
			repo := newFakeBatchImageRepository()
			accountID := int64(10)
			providerJob := "provider/fixture"
			output := "files/output"
			job := &BatchImageJob{BatchID: "imgbatch_partial", UserID: 6, AccountID: &accountID, Provider: "fake", Model: "fixture-model", Status: BatchImageJobStatusIndexing, ProviderJobName: &providerJob, ProviderOutputRef: &output, ItemCount: 2}
			repo.jobs[job.BatchID] = job
			require.NoError(t, repo.BulkCreateBatchImageItems(ctx, []CreateBatchImageItemParams{{JobID: job.BatchID, CustomID: "ok", Status: BatchImageItemStatusPending}, {JobID: job.BatchID, CustomID: "failed", Status: BatchImageItemStatusPending}}))
			provider := &fakeProcessorProvider{result: `{"key":"ok","response":{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"` + batchImageTestData + `"}}]}}]}}` + "\n" + `{"key":"failed","error":{"code":"` + tc.code + `","message":"rejected"}}` + "\n"}
			processor := newTestBatchImageProcessor(repo, provider)
			var entries []*OpsInsertErrorLogInput
			processor.Ops = &AsyncTaskErrorRecorder{RecordFunc: func(_ context.Context, _ *gin.Context, e *OpsInsertErrorLogInput) { entries = append(entries, e) }}
			_, err := processor.Process(ctx, job.BatchID)
			require.NoError(t, err)
			require.Len(t, entries, 1)
			require.Equal(t, tc.phase, entries[0].ErrorPhase)
			require.Equal(t, "partial_failed", entries[0].AsyncTask.ResultState)
			require.Equal(t, 1, entries[0].AsyncTask.SuccessCount)
			require.Equal(t, 1, entries[0].AsyncTask.FailCount)
		})
	}
}

func TestBatchImageSubmitAndSettlementFailuresRemainIndependent(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/upload/") {
			_, _ = io.WriteString(w, `{"file":{"name":"files/fixture-input"}}`)
			return
		}
		w.Header().Set("X-Request-Id", "fixture-provider-request")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"error":{"status":"RESOURCE_EXHAUSTED","message":"provider quota exhausted"}}`)
	}))
	defer server.Close()
	svc, baseRepo, _, _, _ := newTestBatchImagePublicService(true)
	svc.ProviderRegistry = NewBatchImageProviderRegistry(NewGeminiAPIBatchImageProvider(NewGeminiBatchHTTPClient(server.URL, server.Client())))
	billing := svc.BillingRepo.(*fakeBatchImageBillingRepo)
	billing.releaseErr = errors.New("billing database unavailable")
	var entries []*OpsInsertErrorLogInput
	ctx := WithBatchImageOpsCallback(context.Background(), func(e *OpsInsertErrorLogInput) { entries = append(entries, e) })
	_, err := svc.Submit(ctx, testBatchImageOwner(), validBatchImageSubmitRequest(), "")
	require.ErrorIs(t, err, ErrBatchImageBillingHoldFailed)
	require.EqualValues(t, 2, calls.Load())
	require.Len(t, billing.reserves, 1)
	require.Len(t, billing.releases, 1)
	require.Len(t, entries, 2)
	// Keep the failed provider response independent of the rolled-back release.
	for _, job := range baseRepo.jobs {
		require.Equal(t, BatchImageJobStatusUploading, job.Status)
	}
	require.NotNil(t, entries[0].AsyncTask)
	require.Equal(t, "settlement", entries[0].AsyncTask.Fact)
	require.Equal(t, "unknown", entries[0].AsyncTask.ResultState)
	require.Equal(t, "internal", entries[0].ErrorPhase)
	require.Nil(t, entries[0].UpstreamStatusCode)
	require.Nil(t, entries[1].AsyncTask)
	require.Equal(t, 429, *entries[1].UpstreamStatusCode)
	require.EqualValues(t, 101, *entries[1].AccountID)
	require.Equal(t, "fixture-provider-request", entries[1].UpstreamErrors[0].UpstreamRequestID)
}

func TestBatchImageUnconfirmedStateKeepsActualProviderEvidence(t *testing.T) {
	var entries []*OpsInsertErrorLogInput
	ctx := WithBatchImageOpsCallback(context.Background(), func(e *OpsInsertErrorLogInput) { entries = append(entries, e) })
	beginBatchImageSubmitStage(ctx, "dispatch")
	apiErr := &GeminiAPIError{StatusCode: 429, Message: "provider quota exhausted"}
	observeBatchImageSubmitResponse(ctx, &http.Response{StatusCode: 429, Header: http.Header{"X-Request-Id": []string{"fixture-request"}}}, apiErr)
	account := int64(636)
	job := &BatchImageJob{BatchID: "batch_fixture", AccountID: &account, Provider: BatchImageProviderGeminiAPI, Model: "fixture-model"}
	reportBatchImageSubmitFailure(ctx, job, "PROVIDER_SUBMIT_FAILED", "provider operation failed", apiErr, false)
	require.Len(t, entries, 1)
	require.Nil(t, entries[0].AsyncTask)
	require.EqualValues(t, 636, *entries[0].AccountID)
	require.Equal(t, 429, *entries[0].UpstreamStatusCode)
	require.Equal(t, "fixture-request", entries[0].UpstreamErrors[0].UpstreamRequestID)
	stateErr := errors.New("event append failed")
	require.False(t, batchImageSubmitFailureRecorded(stateErr))
	require.True(t, batchImageSubmitFailureRecorded(&BatchImageSubmitFailureAppliedError{Err: stateErr}))
	require.ErrorIs(t, &BatchImageSubmitFailureAppliedError{Err: stateErr}, stateErr)
}
