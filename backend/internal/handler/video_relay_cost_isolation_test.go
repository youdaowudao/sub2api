//go:build unit && !red_old

package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestVideoRelayCostSnapshotStaysOutOfCustomerResponse(t *testing.T) {
	cost := 0.12345678
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	task := &service.VideoRelayTask{BillingState: service.VideoRelayCharged, UpstreamCost: &cost}
	writeVideoRelayTask(c, task)
	require.Equal(t, http.StatusOK, rec.Code)
	var body map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Len(t, body, 10)
	require.NotContains(t, body, "upstream_cost")
	require.NotContains(t, body, "profit")
	require.NotContains(t, rec.Body.String(), "0.12345678")

	log := &service.UsageLog{AccountStatsCost: &cost}
	customer, err := json.Marshal(dto.UsageLogFromService(log))
	require.NoError(t, err)
	require.NotContains(t, string(customer), "account_stats_cost")
	require.NotContains(t, string(customer), "0.12345678")
	admin, err := json.Marshal(dto.UsageLogFromServiceAdmin(log))
	require.NoError(t, err)
	require.Contains(t, string(admin), `"account_stats_cost":0.12345678`)
}
