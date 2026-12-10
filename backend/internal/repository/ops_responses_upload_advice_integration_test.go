//go:build integration && !red_old

package repository

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestOpsErrorRecordsUploadFailureGrouping(t *testing.T) {
	const message = "Timed out reading request body"
	const advice = message + " 上传超时。若反复发生，请保留原会话和截图，在新会话用文字摘要继续。"
	const endpoint = "/v1/responses"
	const model = "upload-advice-model"

	ctx := context.Background()
	f := newRecoveryFixture(t)
	repo := NewOpsRepository(integrationDB)
	ops := service.NewOpsService(repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	first := f.asOf.Add(-40 * time.Minute)
	insert := func(path, requestID, english, body string, status int, at time.Time) int64 {
		t.Helper()
		id, err := repo.InsertErrorLog(ctx, &service.OpsInsertErrorLogInput{
			UserID: &f.user, APIKeyID: &f.key, GroupID: &f.group,
			Platform: "openai", Model: model, RequestPath: path, InboundEndpoint: endpoint, RequestID: requestID,
			ErrorPhase: "request", ErrorType: "invalid_request_error", ErrorOwner: "client", ErrorSource: "client_request",
			Severity: "P2", StatusCode: status, ErrorMessage: english, ErrorBody: body, CreatedAt: at,
		})
		require.NoError(t, err)
		return id
	}
	previousBody := "{\"error\":{\"type\":\"invalid_request_error\",\"message\":\"" + message + "\"}}"
	currentBody := "{\"error\":{\"type\":\"invalid_request_error\",\"message\":\"" + advice + "\"}}"
	previous := insert("/responses", "upload-previous", message, previousBody, http.StatusRequestTimeout, first)
	current := insert(endpoint, "upload-current", message, currentBody, http.StatusRequestTimeout, first.Add(time.Minute))
	cancelled, err := repo.InsertErrorLog(ctx, &service.OpsInsertErrorLogInput{
		UserID: &f.user, APIKeyID: &f.key, GroupID: &f.group,
		Platform: "openai", Model: model, RequestPath: endpoint, InboundEndpoint: endpoint, RequestID: "upload-cancelled",
		ErrorPhase: "internal", ErrorType: "api_error", ErrorOwner: "platform", ErrorSource: "gateway",
		Severity: "P2", StatusCode: 499, CreatedAt: first.Add(2 * time.Minute),
	})
	require.NoError(t, err)
	control := f.error(t, first, "upstream-control", "provider", "upstream", "upload-control", "upstream unavailable", f.account, 503, 503, "upstream_error")

	filter := f.filter("grouped")
	filter.Query = message
	result, err := ops.GetErrorRecords(ctx, filter)
	require.NoError(t, err)
	require.EqualValues(t, 1, result.Total)
	require.EqualValues(t, 2, result.TotalRecords)
	require.Len(t, result.Items, 1)
	group := result.Items[0]
	require.EqualValues(t, 2, group.Count)
	require.Equal(t, current, group.RepresentativeID)
	require.Equal(t, advice, group.Representative.Message)
	require.Zero(t, group.RecoveryCandidateID)

	members, err := ops.GetErrorRecordMembers(ctx, filter, current)
	require.NoError(t, err)
	require.Len(t, members.Items, 2)
	requests := make([]string, 0, len(members.Items))
	for _, item := range members.Items {
		requests = append(requests, item.RequestID)
		require.Equal(t, advice, item.Message)
		require.Equal(t, http.StatusRequestTimeout, item.StatusCode)
		require.False(t, item.Resolved)
		require.Zero(t, item.RecoveryCandidateID)
	}
	require.ElementsMatch(t, []string{"upload-previous", "upload-current"}, requests)

	for _, test := range []struct {
		id   int64
		body string
	}{{previous, previousBody}, {current, currentBody}} {
		detail, err := ops.GetErrorLogByID(ctx, test.id)
		require.NoError(t, err)
		require.Equal(t, advice, detail.Message)
		require.JSONEq(t, test.body, detail.ErrorBody)
	}

	localFilter := f.filter("raw")
	localFilter.StatusCodes = []int{http.StatusRequestTimeout, 499}
	before, err := ops.GetErrorRecords(ctx, localFilter)
	require.NoError(t, err)
	require.Len(t, before.Items, 3)
	f.usage(t, first.Add(6*time.Minute), model, "local:upload-success", endpoint, f.account, 1, 1)
	f.usage(t, first.Add(6*time.Minute), "upstream-control", "local:upload-control-success", "/chat", f.account, 1, 1)
	after, err := ops.GetErrorRecords(ctx, localFilter)
	require.NoError(t, err)
	require.Equal(t, before.TotalRecords, after.TotalRecords)
	require.Equal(t, before.Items, after.Items)
	require.Empty(t, after.Recovery)

	alias := insert("/backend-api/codex/responses", "upload-alias", message, previousBody, http.StatusRequestTimeout, first.Add(3*time.Minute))
	result, err = ops.GetErrorRecords(ctx, filter)
	require.NoError(t, err)
	require.EqualValues(t, 1, result.Total)
	require.EqualValues(t, 3, result.TotalRecords)
	require.Len(t, result.Items, 1)
	require.Equal(t, alias, result.Items[0].RepresentativeID)
	require.Equal(t, message, result.Items[0].Representative.Message)
	mixed, err := ops.GetErrorRecordMembers(ctx, filter, alias)
	require.NoError(t, err)
	require.Len(t, mixed.Items, 3)
	for _, item := range mixed.Items {
		if item.ID == alias {
			require.Equal(t, message, item.Message)
		} else {
			require.Equal(t, advice, item.Message)
		}
	}

	sameStatus := http.StatusRequestTimeout
	upstream, err := repo.InsertErrorLog(ctx, &service.OpsInsertErrorLogInput{
		UserID: &f.user, APIKeyID: &f.key, GroupID: &f.group, AccountID: &f.other,
		Platform: "openai", Model: model, RequestPath: endpoint, InboundEndpoint: endpoint, RequestID: "upload-upstream",
		ErrorPhase: "upstream", ErrorType: "invalid_request_error", ErrorOwner: "provider", ErrorSource: "upstream_http",
		Severity: "P2", StatusCode: sameStatus, UpstreamStatusCode: &sameStatus, ErrorMessage: message, CreatedAt: first.Add(4 * time.Minute),
	})
	require.NoError(t, err)
	upstreamDetail, err := ops.GetErrorLogByID(ctx, upstream)
	require.NoError(t, err)
	require.Equal(t, message, upstreamDetail.Message)

	raw, err := ops.GetErrorRecords(ctx, f.filter("raw"))
	require.NoError(t, err)
	require.Len(t, raw.Items, 6)
	for _, item := range raw.Items {
		switch item.ID {
		case control:
			require.Equal(t, control, item.RecoveryCandidateID)
			require.NotNil(t, raw.Recovery[control])
			require.NotNil(t, raw.Recovery[control].RecoveredAt)
		case cancelled:
			require.Equal(t, 499, item.StatusCode)
			require.Equal(t, "client_cancelled", item.RecordCategory)
			require.False(t, item.Resolved)
			require.Zero(t, item.RecoveryCandidateID)
		case upstream:
			require.True(t, item.IsUpstreamError)
			require.NotNil(t, item.ClientStatusCode)
			require.Equal(t, sameStatus, *item.ClientStatusCode)
			require.Equal(t, sameStatus, item.StatusCode)
			require.Equal(t, message, item.Message)
		default:
			require.Zero(t, item.RecoveryCandidateID)
		}
	}
}
