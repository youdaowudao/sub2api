package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	EnterpriseOwner  = "owner"
	EnterpriseAdmin  = "admin"
	EnterpriseMember = "member"
)

var (
	ErrEnterpriseMemberSuspended = infraerrors.Conflict("ENTERPRISE_MEMBER_SUSPENDED", "该成员由公司停用，请由企业管理员恢复")
	ErrEnterpriseOwnerProtected  = infraerrors.BadRequest("ENTERPRISE_OWNER_PROTECTED", "企业总账户负责在途任务付款，请在企业管理中选择整家公司停用或仅限制总账户 API")
	ErrEnterpriseAPIRestricted   = infraerrors.Forbidden("ENTERPRISE_API_RESTRICTED", "企业或总账户的 API 已停用，仍可查询或取消已有任务")
	ErrEnterpriseForbidden       = infraerrors.Forbidden("ENTERPRISE_FORBIDDEN", "没有本公司的操作权限")
	ErrEnterpriseInvitation      = infraerrors.BadRequest("ENTERPRISE_INVITATION_INVALID", "邀请链接已失效，请联系企业管理员重新发送")
	ErrEnterpriseCapacity        = infraerrors.Conflict("ENTERPRISE_CAPACITY", "公司剩余并发不足，请调整成员分配")
	ErrEnterpriseConfig          = infraerrors.BadRequest("ENTERPRISE_CONFIG", "请检查公司名称、额度、并发或邀请设置")
	ErrEnterpriseGroup           = infraerrors.Conflict("ENTERPRISE_GROUP", "公司可用分组已变化，请刷新后重新选择")
	ErrEnterprisePassword        = infraerrors.BadRequest("ENTERPRISE_PASSWORD", "密码不正确，账号未转换")
	ErrEnterpriseNoPassword      = infraerrors.BadRequest("ENTERPRISE_NO_PASSWORD", "请先设置登录密码")
)

func EnterpriseCapacityShortage(shortage int64) error {
	return infraerrors.Conflict(ErrEnterpriseCapacity.Reason, fmt.Sprintf("公司并发名额不足，还差 %d 个。请调整分配后再保存", shortage))
}

type enterpriseStatusKey struct{}

// /auth/me and enterprise verification reuse the existing group read.
func WithEnterpriseStatus(ctx context.Context) context.Context {
	return context.WithValue(ctx, enterpriseStatusKey{}, true)
}

func WantsEnterpriseStatus(ctx context.Context) bool {
	return ctx.Value(enterpriseStatusKey{}) == true
}

type EnterpriseControls struct {
	Name             string `json:"name"`
	CompanyDisabled  bool   `json:"company_disabled"`
	OwnerAPIDisabled bool   `json:"owner_api_disabled"`
	Limit            int    `json:"concurrency_limit"`
	MemberDefault    int    `json:"member_default"`
	Remaining        int    `json:"remaining"`
}

type EnterpriseControlChange struct {
	CompanyDisabled  *bool  `json:"company_disabled"`
	OwnerAPIDisabled *bool  `json:"owner_api_disabled"`
	Limit            *int32 `json:"concurrency_limit"`
	MemberDefault    *int32 `json:"member_default"`
}

type EnterpriseIdentity struct {
	UserID    int64
	CompanyID int64
	Role      string
}

func (a EnterpriseIdentity) Manager() bool {
	return a.CompanyID > 0 && (a.Role == EnterpriseOwner || a.Role == EnterpriseAdmin)
}

type EnterpriseSummary struct {
	CompanyDisabled  bool              `json:"company_disabled"`
	OwnerAPIDisabled bool              `json:"owner_api_disabled"`
	LoginRequired    bool              `json:"login_required"`
	Name             string            `json:"name"`
	CreatedAt        time.Time         `json:"created_at"`
	OwnerEmail       string            `json:"owner_email,omitempty"`
	Balance          *float64          `json:"balance,omitempty"`
	Frozen           *float64          `json:"frozen,omitempty"`
	Limit            int               `json:"concurrency_limit,omitempty"`
	MemberDefault    int               `json:"member_default"`
	Remaining        *int              `json:"remaining,omitempty"`
	Counts           map[string]int    `json:"counts,omitempty"`
	Self             *EnterprisePerson `json:"self,omitempty"`
	Groups           []EnterpriseGroup `json:"groups,omitempty"`
}

type EnterprisePerson struct {
	SuspendedByCompany bool     `json:"suspended_by_company"`
	SiteDisabled       bool     `json:"site_disabled"`
	ID                 int64    `json:"id"`
	Email              string   `json:"email"`
	Role               string   `json:"role"`
	Status             string   `json:"status"`
	Total              *float64 `json:"total_limit"`
	Daily              *float64 `json:"daily_limit"`
	TotalUsed          float64  `json:"total_used"`
	DailyUsed          float64  `json:"daily_used"`
	Held               float64  `json:"held"`
	Monthly            bool     `json:"monthly_reset"`
	Concurrency        int      `json:"concurrency"`
	Effective          int      `json:"effective"`
	Groups             []int64  `json:"group_ids"`
	GroupNames         []string `json:"group_names,omitempty"`
}

type EnterprisePage struct {
	Page, Size          int
	Email, Role, Status string
	Group               int64
}

type EnterpriseMembers struct {
	CompanyDisabled  bool               `json:"company_disabled"`
	OwnerAPIDisabled bool               `json:"owner_api_disabled"`
	Name             string             `json:"name"`
	Items            []EnterprisePerson `json:"items"`
	Total            int64              `json:"total"`
	MemberDefault    int                `json:"member_default"`
	Remaining        int                `json:"remaining"`
}

type EnterpriseSettings struct {
	Total       *float64 `json:"total_limit"`
	Daily       *float64 `json:"daily_limit"`
	Monthly     *bool    `json:"monthly_reset"`
	Concurrency int      `json:"concurrency"`
	// Omitted means unchanged, an explicit null follows the company.
	Groups *[]int64 `json:"-"`
}

type EnterpriseGroup struct {
	ID       int64    `json:"id"`
	Name     string   `json:"name"`
	Platform string   `json:"platform"`
	Rate     *float64 `json:"-"`
}

type EnterpriseInvitationSettings struct {
	Uses  int64 `json:"uses"`
	Hours int64 `json:"hours"`
}

type EnterpriseInvitation struct {
	ID      int64     `json:"id"`
	Code    string    `json:"code,omitempty"`
	Max     int64     `json:"max_uses"`
	Used    int64     `json:"used"`
	Expires time.Time `json:"expires_at"`
	State   string    `json:"state"`
}

type EnterpriseInvitations struct {
	Defaults *EnterpriseInvitationSettings `json:"defaults"`
	Items    []EnterpriseInvitation        `json:"items"`
	Total    int64                         `json:"total"`
}

// The existing user repository owns both email registration and enterprise
// transactions. Keep this capability separate from ordinary user operations.
type EnterpriseRepository interface {
	EnterpriseLoginRequired(context.Context, int64) (bool, error)
	SetEnterpriseLoginRequired(context.Context, int64, bool) error
	EnterpriseControls(context.Context, int64) (*EnterpriseControls, error)
	SaveEnterpriseControls(context.Context, int64, EnterpriseControlChange) error
	SetEnterpriseMemberSuspended(context.Context, EnterpriseIdentity, int64, bool) error
	EnterpriseSpending(context.Context, int64) (*EnterpriseSpending, error)
	EnterpriseKeyUsage(context.Context, int64, int64) (*EnterpriseKeyUsage, error)
	OpenEnterprise(context.Context, int64, string, string) error
	RenameEnterprise(context.Context, EnterpriseIdentity, string) error
	EnterpriseSummary(context.Context, EnterpriseIdentity) (*EnterpriseSummary, error)
	EnterpriseMembers(context.Context, EnterpriseIdentity, EnterprisePage) (*EnterpriseMembers, error)
	EnterpriseGroups(context.Context, EnterpriseIdentity, []int64) ([]EnterpriseGroup, error)
	EnterpriseMemberGroups(context.Context, int64, int64) ([]EnterpriseGroup, error)
	SaveEnterpriseMember(context.Context, EnterpriseIdentity, int64, EnterpriseSettings, func(context.Context, EnterpriseQuotaState) error) (*EnterpriseSpending, error)
	ChangeEnterpriseRole(context.Context, EnterpriseIdentity, int64, string) error
	EnterpriseInvitations(context.Context, EnterpriseIdentity, EnterprisePage) (*EnterpriseInvitations, error)
	SaveEnterpriseDefaults(context.Context, EnterpriseIdentity, EnterpriseInvitationSettings) error
	CreateEnterpriseInvitation(context.Context, EnterpriseIdentity, EnterpriseInvitationSettings, string) (*EnterpriseInvitation, error)
	RevokeEnterpriseInvitation(context.Context, EnterpriseIdentity, int64) error
	CheckEnterpriseInvitation(context.Context, string) (int64, string, error)
	LockEnterprise(context.Context, int64) error
	ClaimEnterpriseInvitation(context.Context, int64, string, int64) error
}

// EnterpriseKeyUsage reads the key and its owner's limits in one statement.
type EnterpriseKeyUsage struct {
	Spending EnterpriseSpending
	Quota    float64
	Windows  APIKeyRateLimitData
}

// EnterpriseSpending is the member's own view for /v1/usage. This response
// never includes a company wallet or another member's data.
type EnterpriseSpending struct {
	Daily     *float64 `json:"daily_limit"`
	Total     *float64 `json:"total_limit"`
	DailyUsed float64  `json:"daily_used"`
	TotalUsed float64  `json:"total_used"`
	Held      float64  `json:"held"`
}

func (s EnterpriseSpending) Remaining() *float64 {
	var remaining *float64
	if s.Daily != nil {
		value := QuantizeUsageBillingAmount(max(0, *s.Daily-s.DailyUsed-s.Held))
		remaining = &value
	}
	if s.Total != nil {
		value := QuantizeUsageBillingAmount(max(0, *s.Total-s.TotalUsed-s.Held))
		if remaining == nil || value < *remaining {
			remaining = &value
		}
	}
	return remaining
}

func (s *UserService) Enterprise() (EnterpriseRepository, error) {
	repo, ok := s.userRepo.(EnterpriseRepository)
	if !ok {
		return nil, ErrServiceUnavailable
	}
	return repo, nil
}

func (s *UserService) OpenEnterprise(ctx context.Context, actor EnterpriseIdentity, name, password string) error {
	if actor.Role == EnterpriseOwner && actor.CompanyID == actor.UserID {
		return nil
	}
	if actor.CompanyID != 0 {
		return ErrEnterpriseForbidden
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return ErrEnterpriseConfig
	}
	repo, err := s.Enterprise()
	if err != nil {
		return err
	}
	return repo.OpenEnterprise(ctx, actor.UserID, name, password)
}

func (s *UserService) SaveEnterpriseMember(ctx context.Context, actor EnterpriseIdentity, id int64, settings EnterpriseSettings) (*EnterpriseSpending, error) {
	if !actor.Manager() || actor.UserID == id {
		return nil, ErrEnterpriseForbidden
	}
	if settings.Concurrency < 0 || (settings.Total != nil && *settings.Total < 0) || (settings.Daily != nil && *settings.Daily < 0) {
		return nil, ErrEnterpriseConfig
	}
	repo, err := s.Enterprise()
	if err != nil {
		return nil, err
	}
	cache, ok := s.billingCache.(EnterpriseQuotaCache)
	if !ok {
		return nil, ErrEnterpriseQuotaUnavailable
	}
	return saveEnterpriseMember(ctx, repo, cache, actor, id, settings)
}

func (s *UserService) SaveEnterpriseInvitation(ctx context.Context, actor EnterpriseIdentity, settings EnterpriseInvitationSettings, defaults bool) (*EnterpriseInvitation, error) {
	if !actor.Manager() {
		return nil, ErrEnterpriseForbidden
	}
	if settings.Uses <= 0 || settings.Hours <= 0 {
		return nil, ErrEnterpriseConfig
	}
	repo, err := s.Enterprise()
	if err != nil {
		return nil, err
	}
	if defaults {
		return nil, repo.SaveEnterpriseDefaults(ctx, actor, settings)
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	return repo.CreateEnterpriseInvitation(ctx, actor, settings, base64.RawURLEncoding.EncodeToString(raw[:]))
}

func (s *AuthService) CheckEnterpriseInvitation(ctx context.Context, code string) (int64, string, error) {
	repo, ok := s.userRepo.(EnterpriseRepository)
	if !ok {
		return 0, "", ErrServiceUnavailable
	}
	if code == "" {
		return 0, "", ErrEnterpriseInvitation
	}
	return repo.CheckEnterpriseInvitation(ctx, code)
}
