package handler

import (
	"net/http"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func videoListFilter(c *gin.Context, userID, keyID int64, web bool) (service.VideoRelayListFilter, *service.VideoRelayError) {
	f := service.VideoRelayListFilter{UserID: userID, APIKeyID: keyID, Web: web, Limit: 20}
	bad := func(message string) (service.VideoRelayListFilter, *service.VideoRelayError) {
		return f, &service.VideoRelayError{Status: http.StatusBadRequest, Code: "invalid_request_error", Message: message}
	}
	if c.Request.URL.Query().Has("limit") {
		n, err := strconv.Atoi(c.Query("limit"))
		if err != nil || n < 1 || n > 100 {
			return bad("Use a limit from 1 to 100. 每页条数须为1至100。")
		}
		f.Limit = n
	}
	f.After = c.Query("after")
	if c.Request.URL.Query().Has("after") && !service.ValidVideoRelayTaskID(f.After) {
		return bad("Invalid list cursor. Return to the first page and try again. 分页位置无效，请返回第一页再试。")
	}
	if web {
		switch c.DefaultQuery("view", "active") {
		case "active":
			f.Active = true
		case "all":
		default:
			return bad("Use active or all for the view. 查看范围须为进行中或全部历史。")
		}
		if raw := c.Query("api_key_id"); raw != "" {
			id, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || id <= 0 {
				return bad("Use a positive Key ID. Key 编号须为正整数。")
			}
			f.APIKeyID = id
		}
		f.TaskID = c.Query("task_id")
		if f.TaskID != "" && !service.ValidVideoRelayTaskID(f.TaskID) {
			return bad("Use a complete video request ID. 请填写完整的本站视频任务号。")
		}
		if f.TaskID != "" && f.After != "" {
			return bad("Search by request ID from the first page. 按任务号搜索时请返回第一页。")
		}
	}
	return f, nil
}

func (h *VideoRelayHandler) List(c *gin.Context) {
	key, ok := h.requestKey(c)
	if !ok {
		return
	}
	f, failure := videoListFilter(c, key.UserID, key.ID, false)
	if failure != nil {
		h.writeError(c, failure)
		return
	}
	page, failure := h.relay.List(c.Request.Context(), f)
	if failure != nil {
		h.writeError(c, failure)
		return
	}
	data := make([]gin.H, 0, len(page.Rows))
	var first, last *string
	for i := range page.Rows {
		data = append(data, videoRelayTaskObject(&page.Rows[i].Task))
	}
	if len(page.Rows) > 0 {
		first, last = &page.Rows[0].Task.TaskID, &page.Rows[len(page.Rows)-1].Task.TaskID
	}
	c.JSON(http.StatusOK, gin.H{"object": "list", "data": data, "has_more": page.HasMore, "first_id": first, "last_id": last})
}

func (h *VideoRelayHandler) userVideoSubject(c *gin.Context) (int64, bool) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "Login required. 请先登录。")
		return 0, false
	}
	if h == nil || h.relay == nil {
		response.Error(c, http.StatusServiceUnavailable, "The video service is temporarily unavailable. Try again later. 视频服务暂不可用，请稍后再试。")
		return 0, false
	}
	return subject.UserID, true
}

func (h *VideoRelayHandler) ListForUser(c *gin.Context) {
	userID, ok := h.userVideoSubject(c)
	if !ok {
		return
	}
	f, failure := videoListFilter(c, userID, 0, true)
	if failure != nil {
		response.Error(c, failure.Status, failure.Message)
		return
	}
	page, failure := h.relay.List(c.Request.Context(), f)
	if failure != nil {
		response.Error(c, failure.Status, failure.Message)
		return
	}
	items := make([]gin.H, 0, len(page.Rows))
	var next *string
	for i := range page.Rows {
		row := &page.Rows[i]
		item := videoRelayTaskObject(&row.Task)
		item["api_key_id"] = strconv.FormatInt(row.Task.APIKeyID, 10)
		item["api_key_name"] = row.KeyName
		item["api_key_deleted"] = row.KeyDeleted
		item["billing_state"] = row.Task.BillingState
		item["amount"] = row.Amount
		item["display_stage"] = row.DisplayStage()
		item["queue_position"] = row.QueuePosition
		now := row.Task.StorageReadAt
		if now.IsZero() {
			now = time.Unix(page.ServerTime, 0)
		}
		retentionState, retentionExpiresAt := row.Task.RetentionState(now)
		item["retention_state"] = retentionState
		item["retention_expires_at"] = retentionExpiresAt
		canDownload := row.Task.CanDownload() && retentionState != "expired"
		item["can_download"] = canDownload
		if retentionState == service.VideoStorageStored && canDownload && row.Task.StorageSize != nil && *row.Task.StorageSize > 0 {
			item["file_size_bytes"] = *row.Task.StorageSize
		}
		items = append(items, item)
	}
	if page.HasMore && len(page.Rows) > 0 {
		next = &page.Rows[len(page.Rows)-1].Task.TaskID
	}
	response.Success(c, gin.H{"items": items, "has_more": page.HasMore, "next_after": next, "server_time": page.ServerTime})
}

func (h *VideoRelayHandler) DownloadForUser(c *gin.Context) {
	userID, ok := h.userVideoSubject(c)
	if !ok {
		return
	}
	download, failure := h.relay.DownloadByUser(c, userID, c.Param("request_id"), c.Request.Header.Values("Range"))
	if failure == nil {
		failure = writeVideoRelayDownload(c, download)
		if failure == nil {
			return
		}
	}
	// The web client must see 401 only from its actual JWT middleware.
	// Preserve the verified range error, but never propagate provider status or text.
	status, message := failure.Status, ""
	switch status {
	case http.StatusNotFound:
		message = "Video request not found. 找不到这个视频任务。"
	case http.StatusConflict:
		message = "This video cannot be downloaded in its current state. Check the task status. 当前任务状态不允许下载，请查看任务状态。"
	case http.StatusRequestedRangeNotSatisfiable:
		message = "Invalid download range. Start the download again. 下载范围无效，请重新下载。"
		if failure.ContentRange != "" {
			c.Header("Content-Range", failure.ContentRange)
		}
	case http.StatusGone:
		message = service.VideoRelayRetentionError().Message
	case http.StatusTooManyRequests:
		message = "Too many requests or download connections. Try again later. 请求或下载连接过多，请稍后重试。"
	case http.StatusServiceUnavailable:
		message = "The video service is temporarily unavailable. Try again later. 视频服务暂不可用，请稍后再试。"
	default:
		status = http.StatusBadGateway
		message = "The video is unavailable from the original provider. Try again later; it may no longer be retrievable if this persists. 原线路或上游无法提供成片，请稍后再试；持续失败时可能已无法取回。"
	}
	response.Error(c, status, message)
}
