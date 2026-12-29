package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"strconv"
)

func (h *PaymentHandler) RegisterEnterpriseBankReceipt(c *gin.Context) {
	subject, _ := middleware.GetAuthSubjectFromContext(c)
	var input service.EnterpriseBankReceipt
	if c.ShouldBindJSON(&input) != nil {
		response.ErrorFrom(c, service.ErrInvoiceInput)
		return
	}
	input.RequestID = c.GetHeader("Idempotency-Key")
	result, err := h.paymentService.RegisterEnterpriseBankReceipt(c.Request.Context(), subject.UserID, input)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}

func (h *PaymentHandler) EnterpriseInvoices(c *gin.Context) {
	subject, _ := middleware.GetAuthSubjectFromContext(c)
	page, size := response.ParsePagination(c)
	items, total, err := h.paymentService.InvoiceList(c.Request.Context(), service.EnterpriseIdentity{UserID: subject.UserID}, true, page, size, c.Query("status"), c.Query("search"))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Paginated(c, items, total, page, size)
}

func (h *PaymentHandler) FinancePayments(c *gin.Context) {
	subject, _ := middleware.GetAuthSubjectFromContext(c)
	page, size := response.ParsePagination(c)
	companyID, _ := strconv.ParseInt(c.Query("company_id"), 10, 64)
	invoiceID, _ := strconv.ParseInt(c.Query("invoice_id"), 10, 64)
	data, err := h.paymentService.FinancePayments(c.Request.Context(), subject.UserID, service.FinancePaymentQuery{
		CompanyID: companyID, InvoiceID: invoiceID, Page: page, Size: size, Search: c.Query("search"), Status: c.Query("status"), SelectAll: c.Query("select_all"),
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, data)
}

func (h *PaymentHandler) SubmitFinanceInvoice(c *gin.Context) {
	subject, _ := middleware.GetAuthSubjectFromContext(c)
	var input struct {
		service.EnterpriseInvoiceRequest
		CompanyID     int64  `json:"company_id"`
		InvoiceStatus string `json:"invoice_status"`
		Number        string `json:"number"`
	}
	if c.ShouldBindJSON(&input) != nil {
		response.ErrorFrom(c, service.ErrInvoiceInput)
		return
	}
	id, err := h.paymentService.SubmitFinanceInvoice(c.Request.Context(), subject.UserID, input.CompanyID, input.EnterpriseInvoiceRequest, input.InvoiceStatus, input.Number)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"id": id})
}

func (h *PaymentHandler) IssueEnterpriseInvoice(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	subject, _ := middleware.GetAuthSubjectFromContext(c)
	var input struct {
		Number    string  `json:"number"`
		IDs       []int64 `json:"ids"`
		Remaining []int64 `json:"remaining_ids"`
	}
	if c.ShouldBindJSON(&input) != nil {
		response.ErrorFrom(c, service.ErrInvoiceInput)
		return
	}
	if err := h.paymentService.IssueEnterpriseInvoiceBatch(c.Request.Context(), subject.UserID, id, input.Number, input.IDs, input.Remaining); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, nil)
}

func (h *PaymentHandler) UndoEnterpriseInvoice(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	subject, _ := middleware.GetAuthSubjectFromContext(c)
	var input service.InvoiceUndo
	if c.ShouldBindJSON(&input) != nil {
		response.ErrorFrom(c, service.ErrInvoiceInput)
		return
	}
	result, err := h.paymentService.UndoEnterpriseInvoice(c.Request.Context(), subject.UserID, id, input)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}

func (h *PaymentHandler) RejectEnterpriseInvoice(c *gin.Context) {
	id, ok := parseIDParam(c, "id")
	if !ok {
		return
	}
	subject, _ := middleware.GetAuthSubjectFromContext(c)
	var input struct {
		Note      string  `json:"note"`
		Remaining []int64 `json:"remaining_ids"`
	}
	if c.ShouldBindJSON(&input) != nil {
		response.ErrorFrom(c, service.ErrInvoiceInput)
		return
	}
	if err := h.paymentService.RejectEnterpriseInvoiceRemainder(c.Request.Context(), subject.UserID, id, input.Note, input.Remaining); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, nil)
}
