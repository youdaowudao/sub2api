//go:build !red_old

package admin

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOpsErrorRecordsRecoveryWindow(t *testing.T) {
	parse := func(query string, members bool) (*service.OpsErrorRecordsFilter, error) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("GET", "/errors?"+query, nil)
		return parseOpsErrorRecordsFilter(c, members)
	}
	f, err := parse("timezone=Asia%2FTokyo&start_time=2020-01-01T00:00:00Z&end_time=2020-02-01T00:00:00Z", false)
	require.NoError(t, err)
	require.True(t, f.HasRecoveryWindow())
	require.Equal(t, 2020, f.StartTime.Year())
	loc, err := time.LoadLocation("Asia/Tokyo")
	require.NoError(t, err)
	local := f.RecoveryAsOf.In(loc)
	require.Equal(t, time.Date(local.Year(), local.Month(), local.Day()-1, 0, 0, 0, 0, loc).UTC(), *f.RecoveryWindowStart)
	f, err = parse("timezone=UTC&recovery_state=high_risk&start_time=2020-01-01T00:00:00Z&end_time=2020-02-01T00:00:00Z", false)
	require.NoError(t, err)
	require.Equal(t, *f.StartTime, *f.EndTime)
	f, err = parse("timezone=UTC&recovery_state=high_risk&start_time=2020-01-01T00:00:00Z&end_time=2099-01-01T00:00:00Z", false)
	require.NoError(t, err)
	require.Equal(t, *f.RecoveryWindowStart, *f.StartTime)
	require.Equal(t, *f.RecoveryAsOf, *f.EndTime)
	f, err = parse("timezone=invalid", false)
	require.NoError(t, err)
	require.False(t, f.HasRecoveryWindow())
	for _, q := range []string{"recovery_state=observing", "timezone=Local&recovery_state=recovered", "timezone=UTC&recovery_state=other", "timezone=UTC&recovery_state=high_risk&recovery_state=recovered"} {
		_, err = parse(q, false)
		require.Error(t, err)
	}
	_, err = parse("timezone=UTC&recovery_state=high_risk", true)
	require.Error(t, err)
}
