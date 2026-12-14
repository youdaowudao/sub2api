package admin

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type scopedGroupPricingAPI interface {
	ScopedAdminReadGroupPricing(context.Context, int64, bool, bool) (service.ScopedGroupPriceRow, *service.Group, error)
	ScopedAdminPatchGroupPricing(context.Context, int64, service.ScopedGroupPriceRow) (service.ScopedGroupPricingResult, error)
}

func (h *GroupHandler) scopedReadGroupPricing(c *gin.Context, id int64, full bool) {
	api, ok := h.adminService.(scopedGroupPricingAPI)
	if !ok {
		response.Error(c, 503, "分组定价服务不可用")
		return
	}
	row, g, err := api.ScopedAdminReadGroupPricing(c.Request.Context(), id, full, c.Query("include_channel_mapping") == "true")
	if err != nil {
		scopedGroupPriceError(c, err)
		return
	}
	if g != nil {
		result := dto.GroupFromServiceAdmin(g)
		if row == nil {
			response.Success(c, result)
			return
		}
		b, err := json.Marshal(result)
		if err != nil {
			response.Error(c, 503, "分组读取失败")
			return
		}
		var fullRow service.ScopedGroupPriceRow
		if json.Unmarshal(b, &fullRow) != nil {
			response.Error(c, 503, "分组读取失败")
			return
		}
		for key, value := range row {
			fullRow[key] = value
		}
		response.Success(c, fullRow)
		return
	}
	response.Success(c, row)
}

func (h *GroupHandler) PatchScopedGroupPricing(c *gin.Context) {
	if h.rejectUnsupportedSimpleModeOperation(c, "advanced") {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "分组 ID 无效")
		return
	}
	var fields service.ScopedGroupPriceRow
	raw, err := c.GetRawData()
	if err != nil || adminaccess.DecodeStrictJSON(raw, &fields) != nil || len(fields) == 0 {
		response.BadRequest(c, "定价补丁格式无效")
		return
	}
	api, ok := h.adminService.(scopedGroupPricingAPI)
	if !ok {
		response.Error(c, 503, "分组定价服务不可用")
		return
	}
	ctx := c.Request.Context()
	if _, ok := fields["video_sale_patch"]; ok {
		ctx, err = h.videoCatalog.PrepareVideoSale(ctx, id, fields)
		if err != nil {
			scopedGroupPriceError(c, err)
			return
		}
	}
	result, err := api.ScopedAdminPatchGroupPricing(ctx, id, fields)
	if err != nil {
		scopedGroupPriceError(c, err)
		return
	}
	response.Success(c, result)
}

func scopedGroupPriceError(c *gin.Context, err error) {
	if strings.HasPrefix(infraerrors.Reason(err), "VIDEO_SALE_") {
		response.ErrorWithDetails(c, infraerrors.Code(err), infraerrors.Message(err), infraerrors.Reason(err), nil)
		return
	}
	switch infraerrors.Code(err) {
	case 400:
		switch infraerrors.Reason(err) {
		case "VIDEO_SUCCESS_INVALID":
			response.BadRequest(c, "统计未保存，请核对统计范围、时间、真实样本和成功数")
		case "VIDEO_PRESENTATION_INVALID":
			response.BadRequest(c, "说明或顺序无效，本次未保存，请核对模型及文本")
		case "VIDEO_OFFICIAL_EXAMPLE_INVALID":
			response.BadRequest(c, infraerrors.Message(err))
		case "VIDEO_OFFICIAL_COMPARISON_INVALID":
			response.BadRequest(c, "官方价或折数无效，本次未保存，请核对该档")
		case "SCOPED_GROUP_PRICING_STRUCTURE":
			response.BadRequest(c, "定价补丁字段或结构无效；本次未保存，请核对规则后重试")
		case "SCOPED_GROUP_BATCH_MULTIPLIER":
			response.BadRequest(c, "批量图片冻结倍率不能小于折扣倍率，本次未保存")
		case "SCOPED_GROUP_PEAK_CONFIG":
			response.BadRequest(c, "高峰时段或倍率无效，请核对订阅类型、开始结束时间与倍率，本次未保存")
		case "SCOPED_GROUP_PRICE_CONFLICT":
			response.BadRequest(c, "价卡中的同平台模型或通配范围冲突，本次未保存")
		default:
			response.BadRequest(c, "现版定价参数无效，请核对价格、倍率、计费模式或分档区间；本次未保存")
		}
	case 403:
		response.Error(c, 403, "分组字段未授权")
	case 404:
		response.Error(c, 404, "分组不存在")
	case 409:
		switch infraerrors.Reason(err) {
		case "VIDEO_PRESENTATION_CONFLICT":
			response.Error(c, 409, "配置已变化，本次未保存，请刷新后重新修改")
			return
		case "VIDEO_PRICE_ALREADY_EXISTS":
			response.Error(c, 409, "已有价卡匹配此模型，本次未新增；请编辑现有视频价卡或在原分组管理核实冲突")
			return
		}
		response.Error(c, 409, "现有定价无法安全备份或修改，请由管理员修正")
	default:
		response.Error(c, 503, "分组定价操作失败，请稍后重试")
	}
}
