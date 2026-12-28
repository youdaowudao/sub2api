package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *PaymentHandler) RegisterEnterpriseBankReceipt(c *gin.Context) {
	subject, _ := middleware.GetAuthSubjectFromContext(c)
	var input service.EnterpriseBankReceipt
	if c.ShouldBindJSON(&input) != nil {
		response.ErrorFrom(c, service.ErrInvoiceInput)
		return
	}
	input.RequestID = c.GetHeader("Idempotency-Key")
	id, err := h.paymentService.RegisterEnterpriseBankReceipt(c.Request.Context(), subject.UserID, input)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"id": id})
}

func (h *PaymentHandler) EnterpriseInvoices(c *gin.Context) {
	subject, _ := middleware.GetAuthSubjectFromContext(c)
	page, size := response.ParsePagination(c)
	items, total, err := h.paymentService.EnterpriseInvoices(c.Request.Context(), service.EnterpriseIdentity{UserID: subject.UserID}, true, page, size)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Paginated(c, items, total, page, size)
}

func (h *PaymentHandler) IssueEnterpriseInvoice(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	subject, _ := middleware.GetAuthSubjectFromContext(c)
	var input struct {
		Number string `json:"number"`
	}
	if c.ShouldBindJSON(&input) != nil {
		response.ErrorFrom(c, service.ErrInvoiceInput)
		return
	}
	if err := h.paymentService.IssueEnterpriseInvoice(c.Request.Context(), subject.UserID, id, input.Number); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, nil)
}

func (h *PaymentHandler) RejectEnterpriseInvoice(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	subject, _ := middleware.GetAuthSubjectFromContext(c)
	var input struct {
		Note string `json:"note"`
	}
	if c.ShouldBindJSON(&input) != nil {
		response.ErrorFrom(c, service.ErrInvoiceInput)
		return
	}
	if err := h.paymentService.RejectEnterpriseInvoice(c.Request.Context(), subject.UserID, id, input.Note); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, nil)
}
