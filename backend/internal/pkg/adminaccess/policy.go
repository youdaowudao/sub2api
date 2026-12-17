// Package adminaccess 定义管理密钥的显式授权，不依赖 HTTP 或数据库实现。
package adminaccess

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// AccountFullPermission grants all ordinary account operations within one rule only.
const AccountFullPermission = "accounts.full"

type Rule struct {
	VideoOfficialModels []string `json:"video_official_models,omitempty"`
	VideoSaleModels     []string `json:"video_sale_models,omitempty"`
	VideoNoteModels     []string `json:"video_note_models,omitempty"`
	Permissions         []string `json:"permissions"`
	GroupIDs            []int64  `json:"group_ids"`
	AllGroups           bool     `json:"all_groups"`
	IncludeUngrouped    bool     `json:"include_ungrouped"`
	AccountTypes        []string `json:"account_types"`
	Platforms           []string `json:"platforms"`
}

type Policy struct {
	FullAccess        bool     `json:"full_access,omitempty"`
	AccountFullAccess bool     `json:"account_full_access,omitempty"` // obsolete, retained for reading legacy policies only
	Rules             []Rule   `json:"rules"`
	GlobalPermissions []string `json:"global_permissions"`
}

type Principal struct {
	KeyID     string
	KeyName   string
	CreatorID int64
	Policy    Policy
}

type Account struct {
	ID       int64
	GroupIDs []int64
	Type     string
	Platform string
}

type principalContextKey struct{}

func WithPrincipal(ctx context.Context, principal *Principal) context.Context {
	return context.WithValue(ctx, principalContextKey{}, principal)
}

func FromContext(ctx context.Context) *Principal {
	principal, _ := ctx.Value(principalContextKey{}).(*Principal)
	return principal
}

// RestrictedFromContext 只返回需要资源限制和响应裁剪的密钥。
// 全权密钥仍保留原 Principal，供审计、限流和幂等隔离使用。
func RestrictedFromContext(ctx context.Context) *Principal {
	principal := FromContext(ctx)
	if principal != nil && !principal.Policy.FullAccess {
		return principal
	}
	return nil
}

// The domain is declared by server-side route registration, not by the caller.
// Only the authentication middleware can mark an authenticated request as
// authorized for the standard account contract.
type accountDomainContextKey struct{}
type accountFullAccessContextKey struct{}

func WithAccountDomain(ctx context.Context) context.Context {
	return context.WithValue(ctx, accountDomainContextKey{}, true)
}

func IsAccountDomain(ctx context.Context) bool {
	declared, _ := ctx.Value(accountDomainContextKey{}).(bool)
	return declared
}

func WithAccountFullAccess(ctx context.Context) context.Context {
	return context.WithValue(ctx, accountFullAccessContextKey{}, true)
}

// WithoutStandardAccountContract retains the restricted principal. The caller
// must authorize the resolved resource before execution or projection.
func WithoutStandardAccountContract(ctx context.Context) context.Context {
	return context.WithValue(context.WithValue(ctx, groupAccountKey{}, (*Principal)(nil)), accountFullAccessContextKey{}, false)
}

func AccountFullAccessFromContext(ctx context.Context) bool {
	authorized, _ := ctx.Value(accountFullAccessContextKey{}).(bool)
	p := RestrictedFromContext(ctx)
	return IsAccountDomain(ctx) && p != nil && (authorized && p.Policy.HasAccountFullScope() || GroupAccountContract(ctx))
}

// AccountRestrictedFromContext selects the account management contract only.
// Other domains and identity-sensitive checks continue using RestrictedFromContext.
func AccountRestrictedFromContext(ctx context.Context) *Principal {
	if AccountFullAccessFromContext(ctx) {
		return nil
	}
	return RestrictedFromContext(ctx)
}

// Matches 保持分组、类型和平台在同一规则中匹配，不拆开合并授权条件。
func (r Rule) Matches(a Account) bool {
	if r.GroupFull() {
		return slices.ContainsFunc(a.GroupIDs, func(id int64) bool { return id > 0 && slices.Contains(r.GroupIDs, id) })
	}
	if !slices.Contains(r.AccountTypes, a.Type) || (len(r.Platforms) > 0 && !slices.Contains(r.Platforms, a.Platform)) {
		return false
	}
	if len(a.GroupIDs) == 0 {
		return r.IncludeUngrouped
	}
	if r.AllGroups {
		return true
	}
	for _, id := range a.GroupIDs {
		if id > 0 && slices.Contains(r.GroupIDs, id) {
			return true
		}
	}
	return false
}

func (p Policy) HasAccountFullScope() bool {
	for _, r := range p.Rules {
		if slices.Contains(r.Permissions, AccountFullPermission) && len(r.AccountTypes) > 0 && (r.AllGroups || r.IncludeUngrouped || len(r.GroupIDs) > 0) {
			return true
		}
	}
	return false
}

// StandardAccountPrincipal is the restricted identity selecting the ordinary
// account contract; selecting that contract does not remove resource scope.
func StandardAccountPrincipal(ctx context.Context) *Principal {
	if AccountFullAccessFromContext(ctx) {
		if actor, _ := ctx.Value(groupAccountKey{}).(*Principal); actor != nil {
			return actor
		}
		return FromContext(ctx)
	}
	return nil
}

func (p Policy) RulesFor(permission string) []Rule {
	rules := make([]Rule, 0)
	for _, r := range p.Rules {
		if r.Grants(permission) {
			rules = append(rules, r)
		}
	}
	return rules
}

func (p Policy) AllowsAccount(permission string, a Account) bool {
	for _, r := range p.RulesFor(permission) {
		if r.GroupFull() && permission != "accounts.read" && permission != "accounts.config.read" && permission != "accounts.groups" && permission != "accounts.video_cost.preview" && !p.MayChangeAllGroups(a.GroupIDs) {
			continue
		}
		if r.Matches(a) {
			return true
		}
	}
	return false
}

// AllowsGroup 只有当前账户及目标分组在同一授权规则内，才能调整该关联。
func (p Policy) AllowsGroup(permission string, a Account, groupID int64) bool {
	if groupID <= 0 {
		return false
	}
	for _, r := range p.RulesFor(permission) {
		if r.Matches(a) && (r.AllGroups || slices.Contains(r.GroupIDs, groupID)) {
			return true
		}
	}
	return false
}

// AllowsGroupConfig 只授权显式勾选的分组配置动作；账户类型不适用于整个分组的配置。
// 分组与平台仍须命中同一规则，不能从不同规则拼接授权。
func (p Policy) AllowsGroupConfig(permission string, id int64, platform string) bool {
	if id <= 0 {
		return false
	}
	for _, r := range p.RulesFor(permission) {
		if (r.AllGroups || slices.Contains(r.GroupIDs, id)) && (len(r.Platforms) == 0 || slices.Contains(r.Platforms, platform)) {
			return true
		}
	}
	return false
}

const VideoNotesPermission = "groups.video_notes.write"

func (p Policy) VideoNoteModels(id int64, platform string) map[string]bool {
	allowed := map[string]bool{}
	for _, r := range p.RulesFor(VideoNotesPermission) {
		if id > 0 && (r.AllGroups || slices.Contains(r.GroupIDs, id)) && (len(r.Platforms) == 0 || slices.Contains(r.Platforms, platform)) {
			for _, model := range r.VideoNoteModels {
				allowed[model] = true
			}
		}
	}
	return allowed
}

const (
	VideoOfficialRead  = "groups.video_official.read"
	VideoOfficialWrite = "groups.video_official.write"
	VideoSaleRead      = "groups.video_sale.read"
	VideoSaleWrite     = "groups.video_sale.write"
	VideoSaleDelist    = "groups.video_sale.delist"
)

func (p Policy) VideoModels(permission string, id int64, platform string) map[string]bool {
	models := map[string]bool{}
	if platform != "openai" || id <= 0 {
		return models
	}
	for _, r := range p.RulesFor(permission) {
		if r.AllGroups || !slices.Contains(r.GroupIDs, id) || (len(r.Platforms) > 0 && !slices.Contains(r.Platforms, platform)) {
			continue
		}
		var list []string
		switch permission {
		case VideoOfficialRead, VideoOfficialWrite:
			list = r.VideoOfficialModels
		case VideoSaleRead, VideoSaleWrite, VideoSaleDelist:
			list = r.VideoSaleModels
		}
		for _, name := range list {
			models[name] = true
		}
	}
	return models
}

func (p Policy) HasVideoOperations() bool {
	if p.HasVideoFull() {
		return true
	}
	for _, permission := range []string{VideoOfficialRead, VideoOfficialWrite, VideoSaleRead, VideoSaleWrite, VideoSaleDelist} {
		if len(p.RulesFor(permission)) > 0 {
			return true
		}
	}
	return false
}
func (p Policy) CanAccessVideoGroup(id int64, platform string) bool {
	if (platform == "openai" || platform == "composite") && p.VideoFullFor(id) {
		return true
	}
	for _, permission := range []string{VideoOfficialRead, VideoOfficialWrite, VideoSaleRead, VideoSaleWrite, VideoSaleDelist} {
		if len(p.VideoModels(permission, id, platform)) > 0 {
			return true
		}
	}
	return false
}

func ValidatePolicy(p Policy) error {
	if p.AccountFullAccess {
		return fmt.Errorf("旧版全局账号全权已停用，请在指定资源规则内选择账号管理权限")
	}
	if len(p.Rules) > 32 || len(p.GlobalPermissions) > 128 {
		return fmt.Errorf("授权规则数量超过限制")
	}
	catalog := make(map[string]string)
	for _, permission := range PermissionCatalog() {
		catalog[permission.ID] = permission.Scope
	}
	for _, permission := range p.GlobalPermissions {
		if catalog[permission] != "global" {
			return fmt.Errorf("无效的全站权限：%s", permission)
		}
	}
	for _, r := range p.Rules {
		if slices.Contains(r.Permissions, GroupFullPermission) && (!r.GroupFull() || len(r.Permissions) != 1 || len(r.AccountTypes)+len(r.Platforms)+len(r.VideoNoteModels)+len(r.VideoOfficialModels)+len(r.VideoSaleModels) > 0) {
			return fmt.Errorf("分组全权只需指定具体分组，请移除本条的细项、类型、平台和型号限制")
		}
		if slices.Contains(r.Permissions, AccountFullPermission) && (len(r.AccountTypes) == 0 || (!r.AllGroups && !r.IncludeUngrouped && len(r.GroupIDs) == 0)) {
			return fmt.Errorf("账号管理全权必须选择分组范围及账号类型")
		}
		for _, perm := range r.Permissions {
			switch perm {
			case VideoOfficialRead, VideoOfficialWrite, VideoSaleRead, VideoSaleWrite, VideoSaleDelist:
				if len(r.GroupIDs) == 0 || r.AllGroups {
					return fmt.Errorf("视频运营权限必须指定分组")
				}
			}
		}
		for _, list := range [][]string{r.VideoOfficialModels, r.VideoSaleModels} {
			if len(list) > 1000 {
				return fmt.Errorf("授权范围超过限制")
			}
			for _, m := range list {
				if m == "" || strings.TrimSpace(m) != m || strings.Contains(m, "*") || utf8.RuneCountInString(m) > 100 || strings.IndexFunc(m, unicode.IsControl) >= 0 {
					return fmt.Errorf("视频授权须填写完整型号，不能使用通配符")
				}
			}
		}
		for _, model := range r.VideoNoteModels {
			if model == "" || strings.TrimSpace(model) != model || strings.Contains(model, "*") || utf8.RuneCountInString(model) > 100 || strings.IndexFunc(model, unicode.IsControl) >= 0 {
				return fmt.Errorf("视频说明授权须填写完整型号，每行一个，不能使用通配符")
			}
		}
		if len(r.VideoNoteModels) > 1000 || len(r.Permissions) > 64 || len(r.GroupIDs) > 1000 || len(r.AccountTypes) > 32 || len(r.Platforms) > 64 {
			return fmt.Errorf("授权范围超过限制")
		}
		for _, permission := range r.Permissions {
			if catalog[permission] != "account" && catalog[permission] != "group" {
				return fmt.Errorf("无效的资源权限：%s", permission)
			}
		}
		for _, id := range r.GroupIDs {
			if id <= 0 {
				return fmt.Errorf("分组 ID 必须是正整数")
			}
		}
		for _, kind := range r.AccountTypes {
			if !slices.Contains([]string{"oauth", "setup-token", "apikey", "upstream", "bedrock", "service_account"}, kind) {
				return fmt.Errorf("无效的账户类型：%s", kind)
			}
		}
		for _, platform := range r.Platforms {
			if strings.TrimSpace(platform) != platform || platform == "" || len(platform) > 64 || platform == "*" {
				return fmt.Errorf("无效的平台")
			}
		}
	}
	return nil
}
