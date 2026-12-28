package service

import (
	"context"
	"time"
)

type PartnerInvitation struct {
	ID        int64      `json:"id"`
	Code      string     `json:"code"`
	Status    string     `json:"status"`
	CreatedAt time.Time  `json:"created_at"`
	UsedBy    *int64     `json:"used_by"`
	UsedAt    *time.Time `json:"used_at"`
}

type partnerIssuerKey struct{}

func PartnerIssuer(ctx context.Context) int64 {
	id, _ := ctx.Value(partnerIssuerKey{}).(int64)
	return id
}

func (s *PartnerService) Invitations(ctx context.Context, ownerID int64, offset, limit int) ([]PartnerInvitation, int64, error) {
	return s.sites.ListInvitations(ctx, ownerID, offset, limit)
}

func (s *PartnerService) IssueInvitations(ctx context.Context, ownerID int64, count int) ([]RedeemCode, error) {
	// GenerateCodes is the existing administrator generator. The repository checks
	// ownership in the same statement as issuance and records the actual batch.
	codes := RedeemService{redeemRepo: s.codes}
	return codes.GenerateCodes(context.WithValue(ctx, partnerIssuerKey{}, ownerID), GenerateCodesRequest{Count: count, Type: RedeemTypeInvitation})
}

func (s *PartnerService) VoidInvitations(ctx context.Context, ownerID int64, ids []int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	return s.sites.VoidInvitations(ctx, ownerID, ids)
}
