package handler

import (
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *ModelPlazaHandler) GetUserVideoCatalog(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	viewer, loaded := middleware.GetVideoCatalogViewer(c)
	if !ok || !loaded {
		response.Unauthorized(c, "无法确认用户分组权限")
		return
	}
	user := &service.User{ID: subject.UserID, EnterpriseID: subject.EnterpriseID, AllowedGroups: viewer.AllowedGroups, RestrictPublicGroups: viewer.RestrictPublicGroups}
	groups, err := h.plazaService.UserVideoCatalog(c.Request.Context(), h.apiKeyService, user)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"groups": groups})
}
func (h *ModelPlazaHandler) GetAdminVideoCatalog(c *gin.Context) {
	if adminaccess.AccountRestrictedFromContext(c.Request.Context()) != nil && !adminaccess.VideoOperator(c.Request.Context()) {
		response.Error(c, 403, "无权查看管理规格")
		return
	}
	var id int64
	if raw := c.Query("group_id"); raw != "" {
		var err error
		id, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			response.BadRequest(c, "分组 ID 无效")
			return
		}
	}
	result, err := h.plazaService.AdminVideoCatalog(c.Request.Context(), id, c.Query("stats_match") == "1")
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if result.Selected != nil && result.Selected.VideoCatalog == service.VideoCatalogPriceAccessRequired {
		selected := result.Selected
		response.Success(c, gin.H{"groups": result.Groups, "selected": gin.H{
			"id": selected.ID, "name": selected.Name, "status": selected.Status, "sort_order": selected.SortOrder,
			"updated_at": selected.UpdatedAt, "models": []service.VideoCatalogModel{}, "video_catalog": selected.VideoCatalog,
		}})
		return
	}
	if result.Selected != nil {
		result.Selected.PriceWarningMarginPercent = h.settingService.GetVideoPriceWarningMarginPercent(c.Request.Context())
	}
	response.Success(c, result)
}
func (h *ModelPlazaHandler) GetVideoRepairAccounts(c *gin.Context) {
	if adminaccess.AccountRestrictedFromContext(c.Request.Context()) != nil && !adminaccess.VideoOperator(c.Request.Context()) {
		response.Error(c, 403, "无权查看管理规格")
		return
	}
	id, err := strconv.ParseInt(c.Query("group_id"), 10, 64)
	page, e2 := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, e3 := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if err != nil || e2 != nil || e3 != nil || id <= 0 {
		response.BadRequest(c, "分组或分页参数无效")
		return
	}
	result, err := h.plazaService.ListVideoRepairAccounts(c.Request.Context(), id, page, size)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}

func (h *ModelPlazaHandler) VideoSuccessSource(c *gin.Context) {
	ctx := c.Request.Context()
	if adminaccess.RestrictedFromContext(ctx) != nil && !adminaccess.GlobalVideo(ctx) {
		response.Error(c, http.StatusForbidden, "无权管理统计来源")
		return
	}
	switch c.Request.Method {
	case http.MethodPut:
		var input service.VideoSuccessSource
		raw, err := c.GetRawData()
		if err != nil || adminaccess.DecodeStrictJSON(raw, &input) != nil {
			response.BadRequest(c, "统计设置未保存，请核对网址和定时更新选项")
			return
		}
		if err = h.settingService.SaveVideoSuccessSource(ctx, input); err != nil {
			response.ErrorFrom(c, err)
			return
		}
	case http.MethodPost:
		var input struct {
			Host string `json:"host"`
		}
		raw, err := c.GetRawData()
		if err != nil || (len(raw) > 0 && adminaccess.DecodeStrictJSON(raw, &input) != nil) {
			response.BadRequest(c, "未更新，请选择已保存的统计来源")
			return
		}
		if input.Host == "" {
			err = h.plazaService.RefreshVideoSuccess(ctx)
		} else {
			err = h.plazaService.RefreshVideoSuccessSite(ctx, input.Host)
		}
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
	}
	config, err := h.settingService.GetVideoSuccessSource()
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, config)
}
