package handler

import (
	"encoding/json"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *PaymentHandler) EnterpriseInvoiceSources(c *gin.Context) {
	preview, err := h.paymentService.EnterpriseInvoiceSources(c.Request.Context(), enterpriseActor(c))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, preview)
}

func (h *PaymentHandler) SubmitEnterpriseInvoice(c *gin.Context) {
	var input service.EnterpriseInvoiceRequest
	if c.ShouldBindJSON(&input) != nil {
		response.ErrorFrom(c, service.ErrInvoiceInput)
		return
	}
	id, err := h.paymentService.SubmitEnterpriseInvoice(c.Request.Context(), enterpriseActor(c), input)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"id": id})
}

func (h *PaymentHandler) EnterpriseInvoices(c *gin.Context) {
	page, size := response.ParsePagination(c)
	items, total, err := h.paymentService.InvoiceList(c.Request.Context(), enterpriseActor(c), false, page, size, "", c.Query("search"))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Paginated(c, items, total, page, size)
}

func (h *PaymentHandler) EnterpriseInvoiceProfiles(c *gin.Context) {
	actor := enterpriseActor(c)
	if c.Request.Method == http.MethodGet {
		profiles, err := h.paymentService.EnterpriseInvoiceProfiles(c.Request.Context(), actor)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		response.Success(c, json.RawMessage(profiles))
		return
	}
	var input service.EnterpriseInvoiceProfile
	if c.ShouldBindJSON(&input) != nil {
		response.ErrorFrom(c, service.ErrInvoiceInput)
		return
	}
	if err := h.paymentService.SaveEnterpriseInvoiceProfile(c.Request.Context(), actor, input, c.Request.Method == http.MethodDelete); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, nil)
}
