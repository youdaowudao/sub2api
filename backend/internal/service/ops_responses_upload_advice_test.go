package service

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestOpsResponsesUploadFailureAdvice(t *testing.T) {
	const timedOut = "Timed out reading request body"
	const oldLimit = "Request body is too large"
	const limit = "Request body too large, limit is 32MB"
	const timeoutAdvice = " 上传超时。若反复发生，请保留原会话和截图，在新会话用文字摘要继续。"
	const limitAdvice = " 请求超过大小上限。请保留原会话和截图，在新会话用文字摘要继续。"
	ws := int16(RequestTypeWSV2)
	account := int64(7)
	start, end := time.Now().Add(-time.Hour), time.Now()
	filter := &OpsErrorRecordsFilter{OpsErrorLogFilter: OpsErrorLogFilter{StartTime: &start, EndTime: &end}}
	for _, tc := range []struct {
		name, path, originalMessage, wantMessage string
		status                                   int
	}{
		{"timeout", "/responses", timedOut, timedOut + timeoutAdvice, http.StatusRequestTimeout},
		{"limit", "/v1/responses", limit, limit + limitAdvice, http.StatusRequestEntityTooLarge},
		{"old-limit", "/v1/responses", oldLimit, oldLimit + limitAdvice, http.StatusRequestEntityTooLarge},
		{"already-bilingual", "/responses", timedOut + timeoutAdvice, timedOut + timeoutAdvice, http.StatusRequestTimeout},
		{"alias", "/backend-api/codex/responses", timedOut, timedOut, http.StatusRequestTimeout},
		{"unrelated", "/v1/responses", "Request payload is too large", "Request payload is too large", http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := OpsErrorLog{ID: 1, RequestPath: tc.path, StatusCode: tc.status, Message: tc.originalMessage,
				Phase: "request", Type: "invalid_request_error", Owner: "client", Source: "client_request"}
			raw, grouped, member := base, base, base
			repo := &opsErrorRecordsProjectionRepo{result: &OpsErrorRecordsList{Items: []*OpsErrorRecord{
				{OpsErrorLog: &raw, ClientStatusCode: &tc.status},
				{Representative: &grouped, ClientStatusCode: &tc.status, Count: 2},
			}}}
			ctx := context.Background()
			svc := NewOpsService(repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			got, err := svc.GetErrorRecords(ctx, filter)
			require.NoError(t, err)
			require.Equal(t, tc.wantMessage, got.Items[0].Message)
			require.Equal(t, tc.wantMessage, got.Items[1].Representative.Message)
			require.EqualValues(t, 2, got.Items[1].Count)
			repo.result = &OpsErrorRecordsList{Items: []*OpsErrorRecord{{OpsErrorLog: &member, ClientStatusCode: &tc.status}}}
			members, err := svc.GetErrorRecordMembers(ctx, filter, 1)
			require.NoError(t, err)
			require.Equal(t, tc.wantMessage, members.Items[0].Message)
			require.Equal(t, 2, repo.listCalls)

			oldBody := "{\"error\":{\"message\":\"" + tc.originalMessage + "\"}}"
			detailRepo := &stubOpsRepoForUserErr{detailToReturn: &OpsErrorLogDetail{OpsErrorLog: base, ErrorBody: oldBody}}
			detailSvc := NewOpsService(detailRepo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			detail, err := detailSvc.GetErrorLogByID(ctx, 1)
			require.NoError(t, err)
			require.Equal(t, tc.wantMessage, detail.Message)
			require.Equal(t, oldBody, detail.ErrorBody)
		})
	}

	status := http.StatusRequestEntityTooLarge
	local := OpsErrorLog{ID: 1, RequestPath: "/v1/responses", StatusCode: status, Message: limit,
		Phase: "internal", Type: "api_error", Owner: "platform", Source: "gateway"}
	generic, provider, socket, assigned, overridden := local, local, local, local, local
	provider.Phase, provider.Owner, provider.Source = "upstream", "provider", "upstream_http"
	socket.RequestType = &ws
	assigned.AccountID = &account
	overridden.StatusCode = http.StatusBadGateway
	repo := &opsErrorRecordsProjectionRepo{result: &OpsErrorRecordsList{Items: []*OpsErrorRecord{
		{OpsErrorLog: &local, ClientStatusCode: &status},
		{OpsErrorLog: &provider, ClientStatusCode: &status, IsUpstreamError: true},
		{OpsErrorLog: &socket, ClientStatusCode: &status},
		{OpsErrorLog: &assigned, ClientStatusCode: &status},
		{OpsErrorLog: &overridden, ClientStatusCode: &status},
	}}}
	ctx := context.Background()
	svc := NewOpsService(repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	result, err := svc.GetErrorRecords(ctx, filter)
	require.NoError(t, err)
	require.Equal(t, limit+limitAdvice, result.Items[0].Message)
	for _, item := range result.Items[1:] {
		require.Equal(t, limit, item.Message)
	}
	for _, tc := range []struct {
		detail *OpsErrorLogDetail
		want   string
	}{
		{&OpsErrorLogDetail{OpsErrorLog: generic, UpstreamErrors: "[]"}, limit + limitAdvice},
		{&OpsErrorLogDetail{OpsErrorLog: socket}, limit},
		{&OpsErrorLogDetail{OpsErrorLog: assigned}, limit},
		{&OpsErrorLogDetail{OpsErrorLog: generic, UpstreamStatusCode: &status}, limit},
		{&OpsErrorLogDetail{OpsErrorLog: generic, UpstreamErrorMessage: "provider message"}, limit},
		{&OpsErrorLogDetail{OpsErrorLog: generic, UpstreamErrors: "[{\"message\":\"provider attempt\"}]"}, limit},
	} {
		stub := &stubOpsRepoForUserErr{detailToReturn: tc.detail}
		detailSvc := NewOpsService(stub, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
		detail, err := detailSvc.GetErrorLogByID(ctx, 1)
		require.NoError(t, err)
		require.Equal(t, tc.want, detail.Message)
	}
}
