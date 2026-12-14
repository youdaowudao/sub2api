package admin

import (
	"encoding/json"
	"io"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
)

// These writes used to have a different contract for limited admin keys.
// Require explicit acknowledgement only for the new account-domain mode.
// Decode directly into the ordinary request DTO; dynamic map fields remain
// ordinary business configuration, not another authorization allowlist.
func bindAccountWrite[T any](c *gin.Context, req *T) bool {
	if !adminaccess.AccountFullAccessFromContext(c.Request.Context()) {
		if err := c.ShouldBindJSON(req); err != nil {
			response.BadRequest(c, "Invalid request: "+err.Error())
			return false
		}
		return true
	}
	if !adminaccess.GroupAccountContract(c.Request.Context()) && c.GetHeader("X-Admin-Account-Contract") != "standard" {
		response.BadRequest(c, "当前密钥已启用账号管理全权，请确认使用普通账号管理接口后重试；本次未保存")
		return false
	}
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if binding.EnableDecoderUseNumber {
		decoder.UseNumber()
	}
	target := req
	if err := decoder.Decode(&target); err != nil || target == nil {
		response.BadRequest(c, "账号参数不符合普通管理接口；请核对字段，本次未保存")
		return false
	}
	if _, err := decoder.Token(); err != io.EOF {
		response.BadRequest(c, "账号参数不符合普通管理接口；请核对字段，本次未保存")
		return false
	}
	if binding.Validator != nil && binding.Validator.ValidateStruct(req) != nil {
		response.BadRequest(c, "账号参数不符合普通管理接口；请核对字段，本次未保存")
		return false
	}
	return true
}
