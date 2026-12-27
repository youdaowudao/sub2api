package service

import (
	"context"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	PartnerCustomerFund   = "customer_fund"
	PartnerCustomerReturn = "customer_return"
)

var (
	ErrPartnerTransferPaused  = infraerrors.Conflict("PARTNER_TRANSFER_PAUSED", "分站已暂停，客户余额保留，恢复营业后再操作")
	ErrPartnerTransferReason  = infraerrors.BadRequest("PARTNER_TRANSFER_REASON", "请填写加款或收回的备注")
	ErrPartnerTransfer        = infraerrors.BadRequest("PARTNER_TRANSFER_INVALID", "请填写正数金额，并核对原单")
	ErrPartnerRecoveryLimit   = infraerrors.Conflict("PARTNER_RECOVERY_LIMIT", "可收回金额已变化，请核对客户可用余额和原单剩余金额")
	ErrPartnerRequestMismatch = infraerrors.Conflict("PARTNER_REQUEST_MISMATCH", "该申请已处理，请核对原流水")
	ErrPartnerInventoryShort  = infraerrors.Conflict("PARTNER_INVENTORY_SHORT", "分站钱包余额不足，补货后可以再加款")
)

// The actor, customer and wallet never come from the operation payload.
type PartnerCustomerTransfer struct {
	RequestID string  `json:"request_id"`
	Action    string  `json:"action"`
	Amount    float64 `json:"amount"`
	SourceID  int64   `json:"source_id"`
	Reason    string  `json:"reason"`
}

type PartnerTransferResult struct {
	ID              int64   `json:"id"`
	WalletBalance   float64 `json:"balance"`
	CustomerBalance float64 `json:"customer_balance"`
	Replayed        bool    `json:"replayed"`
}

type PartnerCustomerReceipt struct {
	ID        int64     `json:"id"`
	CodeID    *int64    `json:"code_id"`
	Original  float64   `json:"original"`
	Recovered float64   `json:"recovered"`
	Available float64   `json:"available"`
	CreatedAt time.Time `json:"created_at"`
}

func (p *PartnerService) CustomerReceipts(ctx context.Context, ownerID, customerID int64, offset, limit int) ([]PartnerCustomerReceipt, int64, error) {
	return p.sites.ListCustomerReceipts(ctx, ownerID, customerID, offset, limit)
}

// Inputs preserve redeem-code precision. Request IDs identify one explicit
// confirmation, so a retry after a lost response reuses the same result.
func (u *UserService) TransferPartnerCustomerBalance(ctx context.Context, p *PartnerService, ownerID, customerID int64, op PartnerCustomerTransfer) (*PartnerTransferResult, error) {
	op.Reason = strings.TrimSpace(op.Reason)
	if ownerID <= 0 || customerID <= 0 || PartnerFromContext(ctx) != nil || !validPartnerFaceValue(op.Amount) ||
		strings.TrimSpace(op.RequestID) == "" || (op.Action != PartnerCustomerFund && op.Action != PartnerCustomerReturn) ||
		op.Action == PartnerCustomerFund && op.SourceID != 0 || op.Action == PartnerCustomerReturn && op.SourceID <= 0 {
		return nil, ErrPartnerTransfer
	}
	if op.Reason == "" {
		return nil, ErrPartnerTransferReason
	}
	receipt, err := p.sites.MoveCustomerMoney(ctx, ownerID, customerID, op)
	if err != nil {
		return nil, err
	}
	u.invalidateUserBalance(ctx, customerID)
	return receipt, nil
}
