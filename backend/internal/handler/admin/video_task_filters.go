package admin

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// All predicates are optional for existing API clients. Only the full admin
// handler calls this parser; the scoped exact-task contract is unchanged.
func parseVideoTaskFilters(c *gin.Context, f *service.VideoRelayAdminFilter) error {
	q, queryErr := url.ParseQuery(c.Request.URL.RawQuery)
	invalid := func(field string) error {
		label := map[string]string{"query": "查询参数", "account_id": "账号编号", "group_id": "分组编号", "api_key_id": "Key 编号", "model": "模型名称", "billing_state": "结算状态", "failure_reason": "失败原因", "start_date": "开始日期", "end_date": "结束日期", "start_time": "开始时刻", "end_time": "结束时刻", "start_date/end_date": "日期范围", "start_time/end_time": "精确时段", "start_date/end_date/start_time/end_time": "时间筛选方式"}[field]
		return fmt.Errorf("invalid video task filter: %s. 视频任务筛选无效，请检查%s后重试。", field, label)
	}
	if queryErr != nil {
		return invalid("query")
	}
	for _, key := range []string{"account_id", "group_id", "api_key_id", "model", "billing_state", "failure_reason", "start_date", "end_date", "start_time", "end_time"} {
		if values, ok := q[key]; ok && (len(values) != 1 || strings.TrimSpace(values[0]) == "") {
			return invalid(key)
		}
	}
	for _, pair := range []struct {
		key  string
		dest *int64
	}{{"account_id", &f.AccountID}, {"group_id", &f.GroupID}, {"api_key_id", &f.APIKeyID}} {
		if q.Has(pair.key) {
			id, err := strconv.ParseInt(strings.TrimSpace(q.Get(pair.key)), 10, 64)
			if err != nil || id <= 0 {
				return invalid(pair.key)
			}
			*pair.dest = id
		}
	}
	if q.Has("model") {
		f.Model = strings.TrimSpace(q.Get("model"))
		if !utf8.ValidString(f.Model) || utf8.RuneCountInString(f.Model) > 100 || strings.ContainsRune(f.Model, 0) {
			return invalid("model")
		}
	}
	f.BillingState = q.Get("billing_state")
	switch f.BillingState {
	case "", service.VideoRelayHeld, service.VideoRelayCharged, service.VideoRelayRefunded:
	default:
		return invalid("billing_state")
	}
	f.FailureReason = q.Get("failure_reason")
	switch f.FailureReason {
	case "", service.VideoRelayNotSent, service.VideoRelayUpstreamRejected, service.VideoRelayUpstreamFailed, service.VideoRelayUnconfirmed, service.VideoRelayTrackingExpired, service.VideoRelayAccountDeleted, service.VideoRelayAPIKeyDeleted, service.VideoRelayUserDeleted:
	default:
		return invalid("failure_reason")
	}
	datePair := q.Has("start_date") || q.Has("end_date")
	timePair := q.Has("start_time") || q.Has("end_time")
	if datePair && timePair {
		return invalid("start_date/end_date/start_time/end_time")
	}
	var start, end time.Time
	if datePair {
		a, e1 := time.Parse("2006-01-02", q.Get("start_date"))
		b, e2 := time.Parse("2006-01-02", q.Get("end_date"))
		if e1 != nil || e2 != nil || a.Format("2006-01-02") != q.Get("start_date") || b.Format("2006-01-02") != q.Get("end_date") || a.After(b) {
			return invalid("start_date/end_date")
		}
		loc := timezone.NowInUserLocation(q.Get("timezone")).Location()
		var ok1, ok2 bool
		start, ok1 = videoRelayCivilDayBoundary(a, loc)
		end, ok2 = videoRelayCivilDayBoundary(b.AddDate(0, 0, 1), loc)
		if !ok1 || !ok2 || !start.Before(end) {
			return invalid("start_date/end_date")
		}
	} else if timePair {
		var e1, e2 error
		start, e1 = time.Parse(time.RFC3339Nano, q.Get("start_time"))
		end, e2 = time.Parse(time.RFC3339Nano, q.Get("end_time"))
		if e1 != nil || e2 != nil || !start.Before(end) {
			return invalid("start_time/end_time")
		}
	}
	if datePair || timePair {
		f.StartAt, f.EndAt = &start, &end
	}
	return nil
}

// Locate the earliest instant on or after the civil day, independently for
// each boundary. Midnight can be skipped or repeated by a timezone transition.
func videoRelayCivilDayBoundary(civil time.Time, loc *time.Location) (time.Time, bool) {
	cursor, end := civil.Add(-48*time.Hour), civil.Add(48*time.Hour)
	for cursor.Before(end) {
		local := cursor.In(loc)
		_, offset := local.Zone()
		_, zoneEnd := local.ZoneBounds()
		if zoneEnd.IsZero() || zoneEnd.After(end) {
			zoneEnd = end
		}
		if !zoneEnd.After(cursor) {
			return time.Time{}, false
		}
		candidate := civil.Add(-time.Duration(offset) * time.Second)
		if candidate.Before(cursor) {
			candidate = cursor
		}
		if candidate.Before(zoneEnd) {
			return candidate, true
		}
		cursor = zoneEnd
	}
	return time.Time{}, false
}
