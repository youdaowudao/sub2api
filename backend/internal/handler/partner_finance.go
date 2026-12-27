package handler

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *UserHandler) PartnerFinance(c *gin.Context)            { h.readPartnerIncome(c, false) }
func (h *UserHandler) AdminPartnerFinance(c *gin.Context)       { h.readPartnerIncome(c, true) }
func (h *UserHandler) ChangePartnerFinance(c *gin.Context)      { h.writePartnerIncome(c, false) }
func (h *UserHandler) ChangeAdminPartnerFinance(c *gin.Context) { h.writePartnerIncome(c, true) }

func (h *UserHandler) readPartnerIncome(c *gin.Context, admin bool) {
	scope, ok := partnerScope(c, admin)
	if !ok {
		return
	}
	c.Header("Cache-Control", "private, no-store")
	page, size := response.ParsePagination(c)
	data, err := h.partner.Finance(c.Request.Context(), scope, page, size)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, data)
}

func (h *UserHandler) writePartnerIncome(c *gin.Context, admin bool) {
	scope, ok := partnerScope(c, admin)
	if !ok {
		return
	}
	var command service.FinanceCommand
	if c.ShouldBindJSON(&command) != nil {
		response.ErrorFrom(c, service.ErrPartnerFinanceInvalid)
		return
	}
	ctx := service.WithPartnerClientIP(c.Request.Context(), c.ClientIP())
	if err := h.partner.ChangeFinance(ctx, scope, command); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"request_id": command.RequestID})
}
