//go:build unit && !red_old

package repository

import (
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/requestobservation"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestRequestObservationInsertedAndProjectedOnlyForAdmin(t *testing.T) {
	value := &requestobservation.Snapshot{ClientTransport: "http", Input: &requestobservation.Input{InputImages: 4}}
	log := &service.UsageLog{RequestObservation: value, RequestID: "fixture", APIKeyID: 1}
	prepared := prepareUsageLogInsert(log)
	last := len(prepared.args) - 1
	require.Equal(t, "jsonb", usageLogInsertArgTypes[last])
	require.Equal(t, value, requestobservation.Decode(prepared.args[last].(string)))
	key := usageLogBatchKey(log.RequestID, log.APIKeyID)
	sql, args := buildUsageLogBatchInsertQuery([]string{key}, map[string]usageLogInsertPrepared{key: prepared})
	require.Equal(t, 3, strings.Count(sql, "request_observation"))
	require.Equal(t, prepared.args[last], args[last+1])
	require.Contains(t, usageLogProjection(nil), "NULL::jsonb AS request_observation")
	require.NotContains(t, usageLogProjection([]bool{true}), "NULL::jsonb AS request_observation")
	errArgs := opsInsertErrorLogArgs(&service.OpsInsertErrorLogInput{RequestObservation: value})
	require.Equal(t, value, requestobservation.Decode(errArgs[len(errArgs)-1].(string)))
}
