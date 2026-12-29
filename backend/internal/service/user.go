package service

import (
	"context"
	"slices"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// Only initial profile restoration needs to discover open tickets on another device.
type ticketProfileKey struct{}

func WithTicketProfile(ctx context.Context) context.Context {
	return context.WithValue(ctx, ticketProfileKey{}, true)
}

func WantsTicketProfile(ctx context.Context) bool {
	enabled, _ := ctx.Value(ticketProfileKey{}).(bool)
	return enabled
}

type User struct {
	HasOpenTickets                 bool  `json:"-"`
	TicketOwnerSiteID              int64 `json:"-"`
	ID                             int64
	EnterpriseID                   int64
	EnterpriseRole                 string
	EnterpriseName                 string
	EnterpriseShortName            string
	EnterpriseDaily                *EnterpriseDaily
	CompanyInfo                    *EnterpriseListInfo
	CompanyNotifyEnabled           *bool
	EnterpriseKeyAccess            *EnterpriseKeyAccess
	EnterpriseLoginRequired        bool
	CompanyDisabled                bool
	OwnerAPIDisabled               bool
	EnterpriseAPIRestricted        bool
	EnterpriseRegistrationVerified bool
	Email                          string
	Username                       string
	Notes                          string
	AvatarURL                      string
	AvatarSource                   string
	AvatarMIME                     string
	AvatarByteSize                 int
	AvatarSHA256                   string
	PasswordHash                   string
	Role                           string
	Balance                        float64
	FrozenBalance                  float64
	Concurrency                    int
	Status                         string
	AllowedGroups                  []int64
	// RestrictPublicGroups narrows the public groups this user may bind to the
	// ones listed in AllowedGroups. False keeps the default, where every public
	// group is bindable.
	RestrictPublicGroups bool
	TokenVersion         int64 // Persisted revocation counter, or resolved counter/password/email fingerprint.
	// TokenVersionResolved indicates TokenVersion already contains the fingerprint-derived
	// value expected in JWT claims and refresh-token state.
	TokenVersionResolved bool
	SignupSource         string
	LastLoginAt          *time.Time
	LastActiveAt         *time.Time
	LastUsedAt           *time.Time
	CreatedAt            time.Time
	UpdatedAt            time.Time
	DeletedAt            *time.Time // 非 nil 表示用户已软删除

	// GroupRates 用户专属分组倍率配置
	// map[groupID]rateMultiplier
	GroupRates map[int64]float64

	// TOTP 双因素认证字段
	TotpSecretEncrypted *string    // AES-256-GCM 加密的 TOTP 密钥
	TotpEnabled         bool       // 是否启用 TOTP
	TotpEnabledAt       *time.Time // TOTP 启用时间

	// 余额不足通知
	BalanceNotifyEnabled       bool
	BalanceNotifyThresholdType string // "fixed" (default) | "percentage"
	BalanceNotifyThreshold     *float64
	BalanceNotifyExtraEmails   []NotifyEmailEntry
	TotalRecharged             float64

	// RPMLimit 用户级每分钟请求数上限（0 = 不限制）。仅在所用分组未设置 rpm_limit
	// 且该 (用户, 分组) 无 rpm_override 时作为全局兜底生效，计数键 rpm:u:{userID}:{min}。
	RPMLimit int

	// UserGroupRPMOverride 来自 auth cache snapshot 的 (user, group) RPM 覆盖值。
	// nil = 该 API Key 对应的 (user, group) 无 override；非 nil 时 checkRPM 直接使用，
	// 避免每请求查 DB。字段不持久化到数据库。
	UserGroupRPMOverride *int
	// UserGroupRPMOverrideGroupID 是 snapshot 已成功查询 override 的分组 ID（0 = 未知）。
	// 等于当前分组且 UserGroupRPMOverride 为 nil 时表示确认无 override，checkRPM 不再查 DB。
	UserGroupRPMOverrideGroupID int64

	APIKeys       []APIKey
	Subscriptions []UserSubscription
}

// The owner pays from the existing account. Only invited users have a
// different payer, regardless of their current enterprise management role.
func (u *User) IsEnterpriseMember() bool {
	return u != nil && u.EnterpriseID > 0 && u.EnterpriseID != u.ID
}

func (u *User) BalancePayerID() int64 {
	if u.IsEnterpriseMember() {
		return u.EnterpriseID
	}
	return u.ID
}

func (u *User) IsAdmin() bool {
	return u.Role == RoleAdmin
}

func (u *User) IsActive() bool {
	return u.Status == StatusActive
}

// CanBindGroup checks whether a user can bind to a given group.
// For standard groups:
//   - Public groups (non-exclusive): bindable by every user, unless the user has
//     RestrictPublicGroups set, in which case the group must be in AllowedGroups
//   - Exclusive groups: only users with the group in AllowedGroups can bind
func (u *User) CanBindGroup(groupID int64, isExclusive bool) bool {
	return canBindGroup(u.AllowedGroups, u.RestrictPublicGroups, groupID, isExclusive)
}

func canBindGroup(allowed []int64, restricted bool, groupID int64, isExclusive bool) bool {
	// 公开分组（非专属）：默认所有用户都可以绑定；仅当该用户开启了公开分组
	// 限制时，才需要落在 AllowedGroups 中。
	if !isExclusive && !restricted {
		return true
	}
	// 专属分组，以及受限用户的公开分组：需要在 AllowedGroups 中
	return slices.Contains(allowed, groupID)
}

func (u *User) SetPassword(password string) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	u.PasswordHash = string(hash)
	return nil
}

func (u *User) CheckPassword(password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)) == nil
}
