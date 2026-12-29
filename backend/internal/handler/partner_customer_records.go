package handler

import (
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (h *UserHandler) PartnerCustomerRecords(c *gin.Context)      { h.partnerCustomerRecords(c, false) }
func (h *UserHandler) AdminPartnerCustomerRecords(c *gin.Context) { h.partnerCustomerRecords(c, true) }

func (h *UserHandler) partnerCustomerRecords(c *gin.Context, admin bool) {
	scope, ok := partnerScope(c, admin)
	if !ok {
		return
	}
	c.Header("Cache-Control", "private, no-store")
	id, err := strconv.ParseInt(c.Param("customerID"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid customer")
		return
	}
	page, size := response.ParsePagination(c)
	q := service.PartnerRecordQuery{CustomerID: id, Book: c.Param("book"), Offset: (page - 1) * size, Limit: size}
	var valid bool
	if q.RecordID, valid = partnerRecordID(c, "record"); !valid {
		return
	}
	if q.OrderID, valid = partnerRecordID(c, "order"); !valid {
		return
	}
	result, err := h.partner.CustomerRecords(c.Request.Context(), scope, q)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}

func partnerRecordID(c *gin.Context, name string) (int64, bool) {
	raw, exists := c.GetQuery(name)
	if !exists {
		return 0, true
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v <= 0 {
		response.BadRequest(c, "Invalid record")
		return 0, false
	}
	return v, true
}
