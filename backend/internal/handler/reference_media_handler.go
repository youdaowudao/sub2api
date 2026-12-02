package handler

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type ReferenceMediaHandler struct {
	media   *service.ReferenceMediaService
	gateway *service.OpenAIGatewayService
}

func NewReferenceMediaHandler(media *service.ReferenceMediaService, gateway *service.OpenAIGatewayService) *ReferenceMediaHandler {
	return &ReferenceMediaHandler{media: media, gateway: gateway}
}
func (h *ReferenceMediaHandler) owner(c *gin.Context) (service.ReferenceMediaOwner, bool) {
	c.Header("Cache-Control", "no-store")
	if h == nil || h.media == nil {
		writeReferenceMediaResult(c, nil, &service.ReferenceMediaFault{Status: 503, Code: "storage_unavailable", Message: "素材服务暂时不可用。", Stage: "authorization", Retryable: true})
		return service.ReferenceMediaOwner{}, false
	}
	key, ok := middleware.GetAPIKeyFromContext(c)
	if !ok || key == nil || key.UserID <= 0 || key.ID <= 0 || !h.gateway.VideoCatalogEnabled(key.Group) {
		writeReferenceMediaResult(c, nil, &service.ReferenceMediaFault{Status: 403, Code: "permission_denied", Message: "当前API Key没有视频素材上传权限。", Stage: "authorization"})
		return service.ReferenceMediaOwner{}, false
	}
	return service.ReferenceMediaOwner{UserID: key.UserID, KeyID: key.ID, GroupID: key.Group.ID}, true
}
func decodeReferenceMediaJSON[T any](c *gin.Context, stage string) (T, error) {
	var zero T
	ct, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || ct != "application/json" {
		return zero, &service.ReferenceMediaFault{Status: 400, Code: "invalid_metadata", Message: "只接受JSON素材元数据，不接收媒体文件。", Stage: stage}
	}
	d := json.NewDecoder(c.Request.Body)
	d.DisallowUnknownFields()
	var in *T
	if err = d.Decode(&in); err == nil && in != nil {
		var extra any
		err = d.Decode(&extra)
		if errors.Is(err, io.EOF) {
			return *in, nil
		}
	}
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		return zero, &service.ReferenceMediaFault{Status: 413, Code: "media_limit", Message: "素材元数据请求不能超过16 KiB。", Stage: stage}
	}
	return zero, &service.ReferenceMediaFault{Status: 400, Code: "invalid_metadata", Message: "素材元数据JSON无效或包含未知字段。", Stage: stage}
}
func writeReferenceMediaResult(c *gin.Context, result *service.ReferenceMediaResult, err error) {
	c.Header("Cache-Control", "no-store")
	if err == nil {
		c.JSON(http.StatusOK, result)
		return
	}
	fault := service.ReferenceMediaFailure(err, "control")
	body := gin.H{"code": fault.Code, "message": fault.Message, "stage": fault.Stage, "retryable": fault.Retryable}
	if fault.Retryable {
		c.Header("Retry-After", "2")
		body["retry_after_seconds"] = 2
	}
	if result != nil {
		body["batch_id"] = result.BatchID
		body["state"] = result.State
		body["upload_before"] = result.UploadBefore
		body["read_until"] = result.ReadUntil
		for i := range result.Files {
			result.Files[i].Put = nil
			result.Files[i].GetURL = ""
		}
		body["files"] = result.Files
	}
	c.JSON(fault.Status, body)
}
func (h *ReferenceMediaHandler) Create(c *gin.Context) {
	owner, ok := h.owner(c)
	if !ok {
		return
	}
	in, err := decodeReferenceMediaJSON[service.ReferenceMediaCreate](c, "create")
	if err != nil {
		writeReferenceMediaResult(c, nil, err)
		return
	}
	result, err := h.media.Create(c.Request.Context(), owner, in)
	if err != nil {
		err = service.ReferenceMediaFailure(err, "create")
	}
	writeReferenceMediaResult(c, result, err)
}
func (h *ReferenceMediaHandler) Complete(c *gin.Context) {
	owner, ok := h.owner(c)
	if !ok {
		return
	}
	in, err := decodeReferenceMediaJSON[service.ReferenceMediaComplete](c, "complete")
	if err != nil {
		writeReferenceMediaResult(c, nil, err)
		return
	}
	id := c.Param("batch_id")
	if len(id) > 64 || len(id) == 0 {
		writeReferenceMediaResult(c, nil, service.ErrReferenceMediaNotFound)
		return
	}
	result, err := h.media.Complete(c.Request.Context(), owner, id, in)
	if err != nil {
		err = service.ReferenceMediaFailure(err, "complete")
	}
	writeReferenceMediaResult(c, result, err)
}
