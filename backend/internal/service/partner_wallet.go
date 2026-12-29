package service

import (
	"context"
	"math"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/shopspring/decimal"
)

// Separate uses prevent inventory purchases from becoming personal recharges.
const (
	RedeemTypePartnerStock  = "partner_stock"
	RedeemTypePartnerCredit = "partner_credit"
)

var (
	ErrInvalidPartnerFaceValue = infraerrors.BadRequest("PARTNER_FACE_VALUE", "余额码面额必须为正数，最多保留 8 位小数")
	ErrPartnerWalletShort      = infraerrors.Conflict("PARTNER_WALLET_SHORT", "分站钱包余额不足，请联系站长补货后重试，兑换码仍可使用")
)

func validPartnerFaceValue(value float64) bool {
	if math.IsNaN(value) || math.IsInf(value, 0) || value <= 0 {
		return false
	}
	amount := decimal.NewFromFloat(value)
	return amount.Equal(amount.Round(8))
}

type PartnerBalanceCode struct {
	PartnerInvitation
	Value   float64 `json:"value"`
	BatchID int64   `json:"batch_id"`
}

type PartnerWalletEntry struct {
	PaymentOrderID *int64    `json:"payment_order_id"`
	CustomerID     *int64    `json:"customer_id"`
	SourceID       *int64    `json:"source_id"`
	Reason         string    `json:"reason"`
	CodeID         *int64    `json:"code_id"`
	ID             int64     `json:"id"`
	Kind           string    `json:"kind"`
	Amount         float64   `json:"amount"`
	After          float64   `json:"balance_after"`
	CreatedAt      time.Time `json:"created_at"`
}

func (s *PartnerService) IssueBalanceCodes(ctx context.Context, ownerID int64, count int, amount float64) ([]RedeemCode, error) {
	if !validPartnerFaceValue(amount) {
		return nil, ErrInvalidPartnerFaceValue
	}
	issuer := RedeemService{redeemRepo: s.codes}
	return issuer.GenerateCodes(context.WithValue(ctx, partnerIssuerKey{}, ownerID), GenerateCodesRequest{
		Count: count, Type: RedeemTypePartnerCredit, Value: amount,
	})
}

func (s *PartnerService) BalanceCodes(ctx context.Context, ownerID int64, batchID int64, offset, limit int) ([]PartnerBalanceCode, int64, error) {
	return s.sites.ListBalanceCodes(ctx, ownerID, batchID, offset, limit)
}
func (s *PartnerService) VoidBalanceCodes(ctx context.Context, ownerID int64, ids []int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	return s.sites.VoidBalanceCodes(ctx, ownerID, ids)
}
func (s *PartnerService) WalletEntries(ctx context.Context, ownerID int64, offset, limit int) ([]PartnerWalletEntry, int64, error) {
	return s.sites.ListWalletEntries(ctx, ownerID, offset, limit)
}

type partnerCodeSettler interface {
	ApplyPartnerCode(ctx context.Context, code *RedeemCode, userID int64) error
}

// Only the owner's business tab selects the stock destination. Personal
// redemption, administrator fulfillment and payment retries never opt into it.
func (s *RedeemService) RedeemPartnerStock(ctx context.Context, userID int64, code string) (*RedeemCode, error) {
	return s.redeem(ctx, EnterpriseIdentity{UserID: userID}, code, redeemIntoPartnerWallet)
}

func partnerRedemptionAllowed(ctx context.Context, kind string, policy redeemRateLimitPolicy) bool {
	if policy == redeemIntoPartnerWallet {
		return PartnerFromContext(ctx) == nil && kind == RedeemTypePartnerStock
	}
	if site := PartnerFromContext(ctx); site != nil {
		return site.Enabled && site.ID > 0 && kind == RedeemTypePartnerCredit && policy == enforceRedeemRateLimit
	}
	return kind != RedeemTypePartnerCredit && kind != RedeemTypePartnerStock
}
