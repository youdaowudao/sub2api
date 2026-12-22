package admin

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func runningRequestFilter(c *gin.Context) (service.RunningFilter, bool) {
	f := service.RunningFilter{Platform: strings.TrimSpace(c.Query("platform")), Model: strings.TrimSpace(c.Query("model")), Query: strings.TrimSpace(c.Query("q"))}
	for _, field := range []struct {
		name string
		dst  *int64
	}{
		{"group_id", &f.GroupID}, {"account_id", &f.AccountID}, {"user_id", &f.UserID}, {"api_key_id", &f.APIKeyID},
	} {
		if value, ok := c.GetQuery(field.name); ok && value != "" {
			id, err := strconv.ParseInt(value, 10, 64)
			if err != nil || id <= 0 {
				response.BadRequest(c, "Invalid "+field.name)
				return f, false
			}
			*field.dst = id
		}
	}
	return f, true
}

// ListRunningRequests serves the administrator UI's only live detail query.
// The original admin authentication middleware remains in use;
// scoped calls resolve current account metadata in one existing batch read.
func (h *OpsHandler) ListRunningRequests(c *gin.Context) {
	scoped := adminaccess.StandardAccountPrincipal(c.Request.Context()) != nil
	if !scoped && !fullAdminKeyRead(c) && (c.GetString("auth_method") != "jwt" || adminaccess.RestrictedFromContext(c.Request.Context()) != nil) {
		response.Error(c, http.StatusForbidden, "Full administrator access is required to view running request details")
		return
	}
	if scoped && (c.Request.URL.Query().Has("user_id") || c.Request.URL.Query().Has("api_key_id")) {
		response.Forbidden(c, "Customer filters are not available for scoped account operations")
		return
	}
	filter, ok := runningRequestFilter(c)
	if !ok {
		return
	}
	page, size := response.ParsePagination(c)
	if c.Query("page_size") == "" {
		size = 50
	}
	if size > 100 {
		size = 100
	}
	snapshot := h.opsService.RunningTracker().Snapshot()
	out := gin.H{"available": snapshot.Available, "scope": "instance", "collected_at": snapshot.CollectedAt,
		"page": page, "page_size": size}
	if !snapshot.Available {
		out["reason"] = snapshot.Reason
		out["items"] = []service.RunningRequestRow{}
		out["total"] = nil
		out["pages"] = nil
		out["summary"] = nil
		response.Success(c, out)
		return
	}
	var rows []service.RunningRequestRow
	if scoped {
		var err error
		rows, err = h.opsService.ScopedRunningRequests(c.Request.Context(), snapshot, filter)
		if err != nil {
			response.Error(c, 503, "当前账号范围暂不可核对，请刷新重试")
			return
		}
	} else {
		rows = snapshot.Filter(filter)
	}
	service.SortRunningRequests(rows)
	users := make(map[int64]struct{})
	var oldest *time.Time
	approximate := false
	for _, r := range rows {
		if !scoped && r.UserID > 0 {
			users[r.UserID] = struct{}{}
		}
	}
	if len(rows) > 0 {
		v := rows[0].StartedAt
		oldest = &v
		approximate = rows[0].StartedAtApproximate
	}
	total := len(rows)
	pages := 0
	if size > 0 {
		pages = (total + size - 1) / size
	}
	if pages > 0 && page > pages {
		page = pages
		out["page"] = page
	}
	if page <= pages {
		start := (page - 1) * size
		if start < 0 {
			start = 0
		}
		end := min(start+size, total)
		out["items"] = rows[start:end]
	} else {
		out["items"] = []service.RunningRequestRow{}
	}
	out["total"] = total
	out["pages"] = pages
	summary := gin.H{"running_count": total, "user_count": len(users), "oldest_started_at": oldest, "oldest_started_at_approximate": approximate}
	out["summary"] = summary
	if scoped {
		delete(summary, "user_count")
		if pageRows, ok := out["items"].([]service.RunningRequestRow); ok {
			items := make([]gin.H, 0, len(pageRows))
			for _, r := range pageRows {
				items = append(items, gin.H{
					"execution_id": strconv.FormatUint(r.ExecutionID, 10), "group_id": r.GroupID, "group_name": r.GroupName,
					"account_id": r.AccountID, "account_name": r.AccountName, "platform": r.Platform,
					"requested_model": r.RequestedModel, "requested_model_too_long": r.RequestedModelTooLong,
					"upstream_model": r.UpstreamModel, "upstream_model_too_long": r.UpstreamModelTooLong,
					"started_at": r.StartedAt, "started_at_approximate": r.StartedAtApproximate, "kind": r.Kind,
				})
			}
			out["items"] = items
		}
	}
	response.Success(c, out)
}
