package handler

import (
	"encoding/json"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *AuthHandler) CheckEnterpriseInvitation(c *gin.Context) {
	var input struct {
		Code string `json:"code" binding:"required"`
	}
	if c.ShouldBindJSON(&input) != nil {
		response.ErrorFrom(c, service.ErrEnterpriseInvitation)
		return
	}
	_, name, err := h.authService.CheckEnterpriseInvitation(c.Request.Context(), input.Code)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"name": name})
}

func (h *UserHandler) OpenEnterprise(c *gin.Context) {
	actor := enterpriseActor(c)
	var input struct {
		Name     string `json:"name" binding:"required"`
		Password string `json:"password" binding:"required"`
	}
	if c.ShouldBindJSON(&input) != nil {
		response.ErrorFrom(c, service.ErrEnterpriseConfig)
		return
	}
	if err := h.userService.OpenEnterprise(c.Request.Context(), actor, input.Name, input.Password); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"enterprise_id": actor.UserID, "enterprise_role": service.EnterpriseOwner})
}

func enterpriseActor(c *gin.Context) service.EnterpriseIdentity {
	subject, _ := middleware.GetAuthSubjectFromContext(c)
	return service.EnterpriseIdentity{UserID: subject.UserID, CompanyID: subject.EnterpriseID, Role: subject.EnterpriseRole}
}

func (h *UserHandler) enterprise(c *gin.Context, manager bool) (service.EnterpriseRepository, service.EnterpriseIdentity) {
	actor := enterpriseActor(c)
	if actor.CompanyID == 0 || (manager && !actor.Manager()) {
		response.ErrorFrom(c, service.ErrEnterpriseForbidden)
		return nil, actor
	}
	repo, err := h.userService.Enterprise()
	if err != nil {
		response.ErrorFrom(c, err)
	}
	return repo, actor
}

func (h *UserHandler) EnterpriseSummary(c *gin.Context) {
	repo, actor := h.enterprise(c, false)
	if repo == nil {
		return
	}
	data, err := repo.EnterpriseSummary(c.Request.Context(), actor)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, data)
}

func (h *UserHandler) RenameEnterprise(c *gin.Context) {
	repo, actor := h.enterprise(c, true)
	if repo == nil {
		return
	}
	if actor.Role != service.EnterpriseOwner {
		response.ErrorFrom(c, service.ErrEnterpriseForbidden)
		return
	}
	var input struct {
		Name string `json:"name" binding:"required"`
	}
	if c.ShouldBindJSON(&input) != nil {
		response.ErrorFrom(c, service.ErrEnterpriseConfig)
		return
	}
	if err := repo.RenameEnterprise(c.Request.Context(), actor, input.Name); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, nil)
}

func enterprisePage(c *gin.Context) service.EnterprisePage {
	page, size := response.ParsePagination(c)
	group, _ := strconv.ParseInt(c.Query("group_id"), 10, 64)
	return service.EnterprisePage{Page: page, Size: size, Email: c.Query("email"), Role: c.Query("role"), Status: c.Query("status"), Group: group}
}

func (h *UserHandler) EnterpriseMembers(c *gin.Context) {
	repo, actor := h.enterprise(c, true)
	if repo == nil {
		return
	}
	data, err := repo.EnterpriseMembers(c.Request.Context(), actor, enterprisePage(c))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, data)
}

func (h *UserHandler) EnterpriseGroups(c *gin.Context) {
	repo, actor := h.enterprise(c, false)
	if repo == nil {
		return
	}
	data, err := repo.EnterpriseGroups(c.Request.Context(), actor, nil)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, data)
}

func (h *UserHandler) SaveEnterpriseMember(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	var input struct {
		service.EnterpriseSettings
		Groups json.RawMessage `json:"group_ids"`
	}
	if err != nil || id <= 0 || c.ShouldBindJSON(&input) != nil {
		response.ErrorFrom(c, service.ErrEnterpriseConfig)
		return
	}
	if input.Groups != nil {
		var ids []int64
		if json.Unmarshal(input.Groups, &ids) != nil {
			response.ErrorFrom(c, service.ErrEnterpriseConfig)
			return
		}
		input.EnterpriseSettings.Groups = &ids
	}
	spending, err := h.userService.SaveEnterpriseMember(c.Request.Context(), enterpriseActor(c), id, input.EnterpriseSettings)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, spending)
}

func (h *UserHandler) SetEnterpriseMemberStatus(c *gin.Context) {
	repo, actor := h.enterprise(c, true)
	if repo == nil {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	var input struct {
		Suspended *bool `json:"suspended" binding:"required"`
	}
	if err != nil || id <= 0 || c.ShouldBindJSON(&input) != nil {
		response.ErrorFrom(c, service.ErrEnterpriseConfig)
		return
	}
	if err := repo.SetEnterpriseMemberSuspended(c.Request.Context(), actor, id, *input.Suspended); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, nil)
}

func (h *UserHandler) ChangeEnterpriseRole(c *gin.Context) {
	repo, actor := h.enterprise(c, true)
	if repo == nil {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	var input struct {
		Role string `json:"role"`
	}
	if err != nil || id <= 0 || c.ShouldBindJSON(&input) != nil {
		response.ErrorFrom(c, service.ErrEnterpriseConfig)
		return
	}
	if err := repo.ChangeEnterpriseRole(c.Request.Context(), actor, id, input.Role); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, nil)
}

func (h *UserHandler) EnterpriseInvitations(c *gin.Context) {
	repo, actor := h.enterprise(c, true)
	if repo == nil {
		return
	}
	data, err := repo.EnterpriseInvitations(c.Request.Context(), actor, enterprisePage(c))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, data)
}

func (h *UserHandler) SaveEnterpriseInvitation(c *gin.Context) {
	var input service.EnterpriseInvitationSettings
	if c.ShouldBindJSON(&input) != nil {
		response.ErrorFrom(c, service.ErrEnterpriseConfig)
		return
	}
	link, err := h.userService.SaveEnterpriseInvitation(c.Request.Context(), enterpriseActor(c), input, c.Request.Method == "PUT")
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, link)
}

func (h *UserHandler) RevokeEnterpriseInvitation(c *gin.Context) {
	repo, actor := h.enterprise(c, true)
	if repo == nil {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.ErrorFrom(c, service.ErrEnterpriseConfig)
		return
	}
	if err := repo.RevokeEnterpriseInvitation(c.Request.Context(), actor, id); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, nil)
}
