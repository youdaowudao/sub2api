package admin

import (
	"context"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type videoSettingsAPI interface {
	PatchAccountVideoSettings(context.Context, int64, service.VideoSettingsPatch) (service.VideoSettingsResult, error)
}

func (h *AccountHandler) PatchVideoSettings(c *gin.Context) {
	if adminaccess.AccountRestrictedFromContext(c.Request.Context()) != nil && !adminaccess.VideoOperator(c.Request.Context()) {
		response.Error(c, 403, "无权修改视频规格")
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	var patch service.VideoSettingsPatch
	raw, readErr := c.GetRawData()
	if err != nil || id <= 0 || readErr != nil || adminaccess.DecodeStrictJSON(raw, &patch) != nil || patch.GroupID <= 0 {
		response.BadRequest(c, "账号、分组或视频规格参数无效，本次未保存")
		return
	}
	api, ok := h.adminService.(videoSettingsAPI)
	if !ok {
		response.Error(c, 503, "视频规格服务暂不可用")
		return
	}
	result, err := api.PatchAccountVideoSettings(c.Request.Context(), id, patch)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}
