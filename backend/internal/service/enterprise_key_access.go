package service

import (
	"context"
	"slices"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var ErrEnterpriseNoConcurrency = infraerrors.TooManyRequests("ENTERPRISE_NO_CONCURRENCY", "All company slots are allocated.（公司并发已全部分配，请先调整成员并发）")
var ErrEnterpriseFallbackGroup = infraerrors.Forbidden("ENTERPRISE_FALLBACK_GROUP", "Fallback group is outside your permitted groups.（备用分组超出授权范围，请联系企业管理员）")

func (u *User) HasNoEnterpriseSlots() bool {
	return u != nil && u.EnterpriseID > 0 && u.Concurrency <= 0
}

// The key picker and the site administrator's roster use the same policy.
// A nil member list follows the company. An empty list grants no group.
type EnterpriseKeyAccess struct {
	MemberGroups  []int64 `json:"member_groups"`
	CompanyGroups []int64 `json:"company_groups,omitempty"`
	Restricted    bool    `json:"restricted,omitempty"`
}

func (u *User) CanUseKeyGroup(group *Group) bool {
	if u == nil {
		return false
	}
	if !u.IsEnterpriseMember() {
		return group == nil || group.IsSubscriptionType() || u.CanBindGroup(group.ID, group.IsExclusive)
	}
	access := u.EnterpriseKeyAccess
	if access == nil {
		return false
	}
	if group == nil {
		// Ungrouped scheduling cannot be scoped to a finite list of groups.
		return access.MemberGroups == nil && !access.Restricted
	}
	if group.IsSubscriptionType() {
		return false
	}
	if access.MemberGroups != nil && !slices.Contains(access.MemberGroups, group.ID) {
		return false
	}
	return canBindGroup(access.CompanyGroups, access.Restricted, group.ID, group.IsExclusive)
}

type enterpriseGatewayUserKey struct{}

type memberKeyViewerKey struct{}

// Only the authenticated management endpoints restrict group metadata.
// Gateway authentication still needs the actual group to reject a revoked key.
func WithMemberKeyViewer(ctx context.Context, userID, companyID int64) context.Context {
	if companyID <= 0 || userID == companyID {
		return ctx
	}
	return context.WithValue(ctx, memberKeyViewerKey{}, EnterpriseIdentity{UserID: userID, CompanyID: companyID})
}

func MemberKeyViewer(ctx context.Context) (EnterpriseIdentity, bool) {
	viewer, ok := ctx.Value(memberKeyViewerKey{}).(EnterpriseIdentity)
	return viewer, ok
}

// Fallback group resolution only receives the request context and the target
// group. Reuse the authenticated policy without a second lookup.
func WithEnterpriseGatewayUser(ctx context.Context, user *User) context.Context {
	if user == nil || user.EnterpriseID == 0 {
		return ctx
	}
	return context.WithValue(ctx, enterpriseGatewayUserKey{}, user)
}

func enterpriseGatewayUser(ctx context.Context) *User {
	user, _ := ctx.Value(enterpriseGatewayUserKey{}).(*User)
	return user
}

// Profit control receives the authenticated actor via the request context.
// Keep the actor ID for request ownership, and use the payer for price lookup.
func gatewayRateUserID(ctx context.Context, userID int64) int64 {
	if user := enterpriseGatewayUser(ctx); user.IsEnterpriseMember() && (userID == 0 || user.ID == userID) {
		return user.BalancePayerID()
	}
	return userID
}
