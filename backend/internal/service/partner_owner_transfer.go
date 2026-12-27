package service

import (
	"context"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var (
	ErrPartnerOwnerAmount = infraerrors.BadRequest("PARTNER_OWNER_AMOUNT", "请输入正数转入金额，最多保留 8 位小数")
	ErrPartnerOwnerLimit  = infraerrors.Conflict("PARTNER_OWNER_LIMIT", "请重新核对可转金额，个人余额或退款申请可能已变动")
	ErrPartnerOwnerPaused = infraerrors.Conflict("PARTNER_OWNER_PAUSED", "分站已暂停，恢复营业后可办理转入")
)

type PartnerOwnerTransfer struct {
	SiteID    int64   `json:"site_id"`
	Personal  float64 `json:"personal"`
	Available float64 `json:"available"`
	Pending   float64 `json:"pending"`
	Enabled   bool    `json:"enabled"`
	EntryID   int64   `json:"entry_id"`
	Amount    float64 `json:"amount"`
	Wallet    float64 `json:"wallet"`
	Replayed  bool    `json:"replayed"`
}

func (p *PartnerService) OwnerTransfer(ctx context.Context, ownerID int64) (*PartnerOwnerTransfer, error) {
	if ownerID <= 0 || PartnerFromContext(ctx) != nil {
		return nil, ErrPartnerSiteNotFound
	}
	return p.sites.OwnerTransfer(ctx, ownerID)
}

func (u *UserService) TransferToPartnerWallet(ctx context.Context, p *PartnerService, ownerID, expectedSite int64, amount float64) (*PartnerOwnerTransfer, error) {
	if ownerID <= 0 || PartnerFromContext(ctx) != nil || expectedSite <= 0 || !validPartnerFaceValue(amount) {
		return nil, ErrPartnerOwnerAmount
	}
	receipt, err := p.sites.TransferToWallet(ctx, ownerID, expectedSite, amount)
	if err != nil {
		return nil, err
	}
	if !receipt.Replayed {
		u.invalidateUserBalance(ctx, ownerID)
	}
	return receipt, nil
}
