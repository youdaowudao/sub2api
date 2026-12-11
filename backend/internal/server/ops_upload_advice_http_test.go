//go:build unit

package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const opsUploadAdviceEnglish = "Timed out reading request body"
const opsUploadAdviceOriginalBody = "{\"error\":{\"type\":\"invalid_request_error\",\"message\":\"" + opsUploadAdviceEnglish + "\"}}"

func TestHTTPAdminResponsesUploadFailureAdvice(t *testing.T) {
	const bilingual = opsUploadAdviceEnglish + " 上传超时。若反复发生，请保留原会话和截图，在新会话用文字摘要继续。"
	ops := service.NewOpsService(opsUploadAdviceRepo{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	handler := admin.NewOpsHandler(ops)
	router := gin.New()
	records := router.Group("/api/v1/admin/ops")
	records.GET("/error-records", handler.ListErrorRecords)
	records.GET("/request-errors/:id", handler.GetRequestError)

	t.Run("grouped-list", func(t *testing.T) {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/ops/error-records?display=grouped", nil))
		require.Equal(t, http.StatusOK, rec.Code)
		json := rec.Body.Bytes()
		require.EqualValues(t, 2, gjson.GetBytes(json, "data.items.0.count").Int())
		require.EqualValues(t, http.StatusRequestTimeout, gjson.GetBytes(json, "data.items.0.representative.status_code").Int())
		require.Equal(t, bilingual, gjson.GetBytes(json, "data.items.0.representative.message").String())
	})
	t.Run("detail", func(t *testing.T) {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/ops/request-errors/1", nil))
		require.Equal(t, http.StatusOK, rec.Code)
		json := rec.Body.Bytes()
		require.EqualValues(t, http.StatusRequestTimeout, gjson.GetBytes(json, "data.status_code").Int())
		require.JSONEq(t, opsUploadAdviceOriginalBody, gjson.GetBytes(json, "data.error_body").String())
		require.Equal(t, bilingual, gjson.GetBytes(json, "data.message").String())
	})
}

type opsUploadAdviceRepo struct{ service.OpsRepository }

func (opsUploadAdviceRepo) ListErrorRecords(context.Context, *service.OpsErrorRecordsFilter) (*service.OpsErrorRecordsList, error) {
	row := opsUploadAdviceRow()
	status := row.StatusCode
	return &service.OpsErrorRecordsList{
		Items: []*service.OpsErrorRecord{{Representative: row, RepresentativeID: row.ID, ClientStatusCode: &status, Count: 2}},
		Total: 1, TotalRecords: 2,
	}, nil
}

func (opsUploadAdviceRepo) GetErrorLogByID(context.Context, int64) (*service.OpsErrorLogDetail, error) {
	return &service.OpsErrorLogDetail{OpsErrorLog: *opsUploadAdviceRow(), ErrorBody: opsUploadAdviceOriginalBody}, nil
}

func (r opsUploadAdviceRepo) GetAdminErrorLogByID(ctx context.Context, id int64) (*service.OpsAdminErrorLogDetail, error) {
	detail, err := r.GetErrorLogByID(ctx, id)
	return &service.OpsAdminErrorLogDetail{OpsErrorLogDetail: detail}, err
}

func opsUploadAdviceRow() *service.OpsErrorLog {
	return &service.OpsErrorLog{
		ID: 1, RequestPath: "/responses", StatusCode: http.StatusRequestTimeout, Message: opsUploadAdviceEnglish,
		Phase: "request", Type: "invalid_request_error", Owner: "client", Source: "client_request",
	}
}
