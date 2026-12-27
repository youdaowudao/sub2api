package handler

import (
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *RedeemHandler) RedeemPartnerStock(c *gin.Context) {
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	var req RedeemRequest
	if c.ShouldBindJSON(&req) != nil || strings.TrimSpace(req.Code) == "" {
		response.BadRequest(c, "请输入进货码")
		return
	}
	receipt, err := h.redeemService.RedeemPartnerStock(c.Request.Context(), subject.UserID, strings.TrimSpace(req.Code))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	response.Success(c, gin.H{"amount": receipt.Value, "balance": receipt.WalletBalance})
}

func (h *UserHandler) ListWalletEntries(c *gin.Context) {
	scope, ok := partnerScope(c, false)
	if !ok {
		return
	}
	page, size := response.ParsePagination(c)
	entries, total, err := h.partner.WalletEntries(c.Request.Context(), scope.ActorID, (page-1)*size, size)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	response.Paginated(c, entries, total, page, size)
}

func (h *UserHandler) ListBalanceCodes(c *gin.Context) {
	scope, ok := partnerScope(c, false)
	if !ok {
		return
	}
	page, size := response.ParsePagination(c)
	if c.Query("export") == "true" {
		page, size = 1, 0
	}
	var batch int64
	if c.Request.URL.Query().Has("batch_id") {
		var parseErr error
		batch, parseErr = strconv.ParseInt(c.Query("batch_id"), 10, 64)
		if parseErr != nil || batch <= 0 {
			response.BadRequest(c, "Invalid batch")
			return
		}
	}
	codes, total, err := h.partner.BalanceCodes(c.Request.Context(), scope.ActorID, batch, (page-1)*size, size)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	if size == 0 {
		response.Success(c, codes)
		return
	}
	response.Paginated(c, codes, total, page, size)
}

func (h *UserHandler) IssueBalanceCodes(c *gin.Context) {
	scope, ok := partnerScope(c, false)
	if !ok {
		return
	}
	var req struct {
		Count int     `json:"count" binding:"required"`
		Value float64 `json:"value" binding:"required"`
	}
	if c.ShouldBindJSON(&req) != nil {
		response.BadRequest(c, "请填写面额和数量")
		return
	}
	codes, err := h.partner.IssueBalanceCodes(c.Request.Context(), scope.ActorID, req.Count, req.Value)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	out := make([]service.PartnerBalanceCode, 0, len(codes))
	for _, code := range codes {
		out = append(out, service.PartnerBalanceCode{PartnerInvitation: service.PartnerInvitation{ID: code.ID, Code: code.Code, Status: code.Status, CreatedAt: code.CreatedAt}, Value: code.Value, BatchID: code.BatchID})
	}
	c.Header("Cache-Control", "private, no-store")
	response.Success(c, out)
}

func (h *UserHandler) VoidBalanceCodes(c *gin.Context) {
	scope, ok := partnerScope(c, false)
	if !ok {
		return
	}
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if c.ShouldBindJSON(&req) != nil {
		response.BadRequest(c, "Invalid request")
		return
	}
	affected, err := h.partner.VoidBalanceCodes(c.Request.Context(), scope.ActorID, req.IDs)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"count": affected})
}

func partnerLedgerCustomer(c *gin.Context) (int64, int64, bool) {
	scope, ok := partnerScope(c, false)
	if !ok {
		return 0, 0, false
	}
	id, err := strconv.ParseInt(c.Param("customerID"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid customer")
		return 0, 0, false
	}
	c.Header("Cache-Control", "private, no-store")
	return scope.ActorID, id, true
}

func (h *UserHandler) PartnerCustomerReceipts(c *gin.Context) {
	actor, customer, ok := partnerLedgerCustomer(c)
	if !ok {
		return
	}
	page, size := response.ParsePagination(c)
	items, total, err := h.partner.CustomerReceipts(c.Request.Context(), actor, customer, (page-1)*size, size)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Paginated(c, items, total, page, size)
}

func (h *UserHandler) TransferPartnerCustomerBalance(c *gin.Context) {
	actor, customer, ok := partnerLedgerCustomer(c)
	if !ok {
		return
	}
	var op service.PartnerCustomerTransfer
	if c.ShouldBindJSON(&op) != nil {
		response.BadRequest(c, "请核对原记录和金额")
		return
	}
	receipt, err := h.userService.TransferPartnerCustomerBalance(c.Request.Context(), h.partner, actor, customer, op)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, receipt)
}

func (h *UserHandler) PartnerOwnerTransfer(c *gin.Context) {
	scope, ok := partnerScope(c, false)
	if !ok {
		return
	}
	result, err := h.partner.OwnerTransfer(c.Request.Context(), scope.ActorID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	response.Success(c, result)
}

func (h *UserHandler) TransferToPartnerWallet(c *gin.Context) {
	scope, ok := partnerScope(c, false)
	if !ok {
		return
	}
	var req struct {
		SiteID int64   `json:"site_id" binding:"required"`
		Amount float64 `json:"amount"`
	}
	if c.ShouldBindJSON(&req) != nil {
		response.BadRequest(c, "请核对转入金额")
		return
	}
	receipt, err := h.userService.TransferToPartnerWallet(c.Request.Context(), h.partner, scope.ActorID, req.SiteID, req.Amount)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	response.Success(c, receipt)
}
