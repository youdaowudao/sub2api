package handler

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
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
	if err == nil && c.Query("period") != "" {
		if !actor.Manager() {
			response.ErrorFrom(c, service.ErrEnterpriseForbidden)
			return
		}
		filter, ok := enterpriseReportFilter(c)
		if !ok {
			return
		}
		data.Usage, err = repo.EnterpriseUsage(c.Request.Context(), actor, filter, false)
	}
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, data)
}

func enterpriseReportFilter(c *gin.Context) (service.EnterpriseReportFilter, bool) {
	now := timezone.Now()
	filter := service.EnterpriseReportFilter{Cutoff: now, Role: c.Query("role"), Platform: c.Query("platform"), Model: c.Query("model")}
	if raw := c.Query("cutoff"); raw != "" {
		t, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil || t.After(now) {
			response.ErrorFrom(c, service.ErrEnterpriseConfig)
			return filter, false
		}
		filter.Cutoff = t.In(timezone.Location())
	}
	filter.Start = timezone.StartOfDay(filter.Cutoff)
	switch c.Query("period") {
	case "today":
		filter.Hourly = true
	case "month":
		filter.Start = filter.Start.AddDate(0, 0, -29)
	case "", "week":
		filter.Start = filter.Start.AddDate(0, 0, -6)
	default:
		response.ErrorFrom(c, service.ErrEnterpriseConfig)
		return filter, false
	}
	for name, target := range map[string]*int64{"person": &filter.Person, "group_id": &filter.Group, "key_id": &filter.Key} {
		if raw := c.Query(name); raw != "" {
			n, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || n <= 0 {
				response.ErrorFrom(c, service.ErrEnterpriseConfig)
				return filter, false
			}
			*target = n
		}
	}
	filter.Page, filter.Size = response.ParsePagination(c)
	if filter.Page > int(^uint(0)>>1)/filter.Size {
		response.ErrorFrom(c, service.ErrEnterpriseConfig)
		return filter, false
	}
	return filter, true
}

func (h *UserHandler) EnterpriseUsage(c *gin.Context) {
	repo, actor := h.enterprise(c, true)
	if repo == nil {
		return
	}
	filter, ok := enterpriseReportFilter(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var report json.RawMessage
	var err error
	if c.Query("records_only") != "1" {
		report, err = repo.EnterpriseUsage(ctx, actor, filter, false)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
	}
	records, err := repo.EnterpriseUsage(ctx, actor, filter, true)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"report": report, "records": records})
}

func (h *UserHandler) EnterpriseFinance(c *gin.Context) {
	repo, actor := h.enterprise(c, true)
	if repo == nil {
		return
	}
	filter, ok := enterpriseReportFilter(c)
	if !ok {
		return
	}
	data, err := repo.EnterpriseFinance(c.Request.Context(), actor, filter)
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
	var input struct {
		Name      string  `json:"name" binding:"required"`
		ShortName *string `json:"short_name"`
	}
	if c.ShouldBindJSON(&input) != nil {
		response.ErrorFrom(c, service.ErrEnterpriseConfig)
		return
	}
	if err := repo.RenameEnterprise(c.Request.Context(), actor, input.Name, input.ShortName); err != nil {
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

func (h *UserHandler) SaveEnterpriseMemberDefaults(c *gin.Context) {
	repo, actor := h.enterprise(c, true)
	if repo == nil {
		return
	}
	input := service.EnterpriseMemberDefaults{Monthly: true}
	if c.ShouldBindJSON(&input) != nil {
		response.ErrorFrom(c, service.ErrEnterpriseConfig)
		return
	}
	if err := repo.SaveEnterpriseMemberDefaults(c.Request.Context(), actor, input); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, nil)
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
