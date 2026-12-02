package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type ReferenceMediaAdminHandler struct {
	media *service.ReferenceMediaService
}

func NewReferenceMediaAdminHandler(media *service.ReferenceMediaService) *ReferenceMediaAdminHandler {
	return &ReferenceMediaAdminHandler{media: media}
}
func referenceMediaAdminError(c *gin.Context, err error) {
	fault := service.ReferenceMediaFailure(err, "settings")
	response.Error(c, fault.Status, fault.Message)
}
func (h *ReferenceMediaAdminHandler) Get(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if h == nil || h.media == nil {
		response.Error(c, 503, "素材服务暂时不可用。")
		return
	}
	view, err := h.media.AdminGet(c.Request.Context())
	if err != nil {
		referenceMediaAdminError(c, err)
		return
	}
	response.Success(c, view)
}
func (h *ReferenceMediaAdminHandler) Save(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if h == nil || h.media == nil {
		response.Error(c, 503, "素材服务暂时不可用。")
		return
	}
	var in service.ReferenceMediaConfig
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "素材配置输入无效。")
		return
	}
	view, err := h.media.AdminSave(c.Request.Context(), in)
	if err != nil {
		referenceMediaAdminError(c, err)
		return
	}
	response.Success(c, view)
}
func (h *ReferenceMediaAdminHandler) Test(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if h == nil || h.media == nil {
		response.Error(c, 503, "素材服务暂时不可用。")
		return
	}
	var in service.ReferenceMediaConfig
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "素材配置输入无效。")
		return
	}
	if err := h.media.AdminTest(c.Request.Context(), in); err != nil {
		response.Success(c, gin.H{"ok": false, "message": service.ReferenceMediaFailure(err, "settings").Message})
		return
	}
	response.Success(c, gin.H{"ok": true, "message": "连接成功；尚未验证浏览器和上游兼容。"})
}
