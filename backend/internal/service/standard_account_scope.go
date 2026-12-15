package service

import (
	"context"
	"errors"
	"slices"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// Standard account permission selects the normal API contract but still uses
// the same rule-scoped resource matching as all other account grants.
func StandardAccountAccess(ctx context.Context, account *Account) error {
	p := adminaccess.StandardAccountPrincipal(ctx)
	if p == nil {
		return nil
	}
	if account == nil || !p.Policy.AllowsAccount(adminaccess.AccountFullPermission, scopedAccountResource(account)) {
		return ErrAccountNotFound
	}
	return nil
}

func loadStandardAccount(ctx context.Context, repo AccountRepository, id int64) (*Account, error) {
	a, err := repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if err = StandardAccountAccess(ctx, a); err != nil {
		return nil, err
	}
	return a, nil
}

func StandardAccountBatchError(ctx context.Context, err error) error {
	if adminaccess.StandardAccountPrincipal(ctx) != nil && errors.Is(err, ErrAccountNotFound) {
		return infraerrors.Forbidden("SCOPED_ACCOUNT_BATCH_FORBIDDEN", "批次包含不存在或未授权的账号，本次未执行")
	}
	return err
}

func StandardAccountsAccess(ctx context.Context, ids []int64, accounts []*Account) error {
	if adminaccess.StandardAccountPrincipal(ctx) == nil {
		return nil
	}
	found := make(map[int64]bool, len(accounts))
	for _, a := range accounts {
		if err := StandardAccountAccess(ctx, a); err != nil {
			return StandardAccountBatchError(ctx, err)
		}
		found[a.ID] = true
	}
	for _, id := range ids {
		if !found[id] {
			return StandardAccountBatchError(ctx, ErrAccountNotFound)
		}
	}
	return nil
}

// Scope reads are used only when the ordinary action has no account data before
// it starts. The repository performs a single collection query, even for batches.
type standardAccountScopeRepository interface {
	AccountAccessResources(context.Context, []int64) ([]adminaccess.Account, error)
}

func standardAccountResources(ctx context.Context, repo AccountRepository, ids []int64) (map[int64]adminaccess.Account, error) {
	p := adminaccess.StandardAccountPrincipal(ctx)
	if p == nil {
		return nil, nil
	}
	out := make(map[int64]adminaccess.Account, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	reader, ok := repo.(standardAccountScopeRepository)
	if !ok {
		return nil, infraerrors.ServiceUnavailable("ACCOUNT_SCOPE_UNAVAILABLE", "账号授权校验暂不可用")
	}
	records, err := reader.AccountAccessResources(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, a := range records {
		if !p.Policy.AllowsAccount(adminaccess.AccountFullPermission, a) {
			return nil, ErrAccountNotFound
		}
		out[a.ID] = a
	}
	for _, id := range ids {
		if _, ok := out[id]; !ok {
			return nil, ErrAccountNotFound
		}
	}
	return out, nil
}

func authorizeStandardUsageGroup(ctx context.Context, repo AccountRepository, account *Account) error {
	if adminaccess.StandardAccountPrincipal(ctx) == nil {
		return nil
	}
	reader, ok := repo.(interface {
		AuthorizeStandardUsageGroup(context.Context, *Account) error
	})
	if !ok {
		return infraerrors.ServiceUnavailable("ACCOUNT_SCOPE_UNAVAILABLE", "账号授权校验暂不可用")
	}
	return reader.AuthorizeStandardUsageGroup(ctx, account)
}

func (s *adminServiceImpl) AuthorizeStandardAccountIDs(ctx context.Context, ids []int64) error {
	_, err := standardAccountResources(ctx, s.accountRepo, ids)
	return err
}

// StandardAccountCreateAccess validates all destination bindings; an explicit
// ungrouped permission is required if there are no bindings.
func StandardAccountCreateAccess(ctx context.Context, platform, kind string, groups []int64) error {
	p := adminaccess.StandardAccountPrincipal(ctx)
	if p == nil {
		return nil
	}
	a := adminaccess.Account{Platform: platform, Type: kind, GroupIDs: groups}
	if !p.Policy.AllowsAccount(adminaccess.AccountFullPermission, a) {
		return infraerrors.Forbidden("SCOPED_ACCOUNT_FORBIDDEN", "创建范围未授权")
	}
	for _, id := range groups {
		if !p.Policy.AllowsGroup(adminaccess.AccountFullPermission, a, id) {
			return infraerrors.Forbidden("SCOPED_ACCOUNT_GROUP", "目标分组未授权")
		}
	}
	return nil
}

// Reuse the repository's existing atomic account-and-group insert. A failed
// binding must never leave behind an account outside the permitted groups.
func (s *adminServiceImpl) createStandardGroupedAccount(ctx context.Context, account *Account, ids []int64) error {
	if s.accountDuplicateRepo == nil {
		return infraerrors.ServiceUnavailable("ACCOUNT_GROUP_CREATE_UNAVAILABLE", "暂时无法保存账号与分组，请稍后重试")
	}
	groups := make([]AccountGroup, 0, len(ids))
	for index, id := range ids {
		groups = append(groups, AccountGroup{GroupID: id, Priority: index + 1})
	}
	return s.accountDuplicateRepo.CreateWithAccountGroups(ctx, account, groups)
}

func standardAccountChangeAccess(ctx context.Context, a adminaccess.Account, platform, kind string, groups *[]int64) error {
	p := adminaccess.StandardAccountPrincipal(ctx)
	if p == nil {
		return nil
	}
	if !p.Policy.AllowsAccount(adminaccess.AccountFullPermission, a) {
		return ErrAccountNotFound
	}
	if groups != nil && len(*groups) == 0 && !p.Policy.LegacyAllows(adminaccess.AccountFullPermission, a) {
		return ErrAccountNotFound
	}
	next := a
	if platform != "" {
		next.Platform = platform
	}
	if kind != "" {
		next.Type = kind
	}
	if !p.Policy.AllowsAccount(adminaccess.AccountFullPermission, next) {
		return infraerrors.Forbidden("SCOPED_ACCOUNT_FORBIDDEN", "目标账号类型或平台未授权")
	}
	if groups != nil {
		for _, id := range *groups {
			if !AllowsStandardAccountGroupDestination(p.Policy, a, next, id) {
				return infraerrors.Forbidden("SCOPED_ACCOUNT_GROUP", "目标分组未授权")
			}
		}
	}
	return nil
}

// A new binding belongs to the resulting identity. Changing an existing
// binding also requires permission under the identity that owns it now.
func AllowsStandardAccountGroupDestination(policy adminaccess.Policy, before, after adminaccess.Account, id int64) bool {
	return policy.AllowsGroup(adminaccess.AccountFullPermission, after, id) &&
		(!slices.Contains(before.GroupIDs, id) || policy.AllowsGroup(adminaccess.AccountFullPermission, before, id))
}

func StandardAccountGroupFilter(ctx context.Context, groupID int64, platform, kind string) error {
	p := adminaccess.StandardAccountPrincipal(ctx)
	if p == nil || groupID == 0 {
		return nil
	}
	for _, r := range p.Policy.RulesFor(adminaccess.AccountFullPermission) {
		if r.GroupFull() && slices.Contains(r.GroupIDs, groupID) {
			return nil
		}
		if (platform != "" && len(r.Platforms) > 0 && !slices.Contains(r.Platforms, platform)) || (kind != "" && !slices.Contains(r.AccountTypes, kind)) {
			continue
		}
		if groupID == AccountListGroupUngrouped && r.IncludeUngrouped || groupID > 0 && (r.AllGroups || slices.Contains(r.GroupIDs, groupID)) {
			return nil
		}
	}
	return ErrAccountNotFound
}

type standardAccountBindingKey struct{}

type StandardAccountBinding struct {
	Before, After adminaccess.Account
}

func WithStandardAccountBinding(ctx context.Context, before adminaccess.Account, newType string) context.Context {
	if adminaccess.StandardAccountPrincipal(ctx) == nil {
		return ctx
	}
	after := before
	if newType != "" {
		after.Type = newType
	}
	return context.WithValue(ctx, standardAccountBindingKey{}, StandardAccountBinding{Before: before, After: after})
}

func StandardAccountBindingFromContext(ctx context.Context) (StandardAccountBinding, bool) {
	binding, ok := ctx.Value(standardAccountBindingKey{}).(StandardAccountBinding)
	return binding, ok
}

// StandardAccountResponse keeps normal account fields while hiding independent
// group relations the rule does not grant. It does not mutate the business row.
func StandardAccountResponse(ctx context.Context, a *Account) *Account {
	p := adminaccess.StandardAccountPrincipal(ctx)
	if a == nil || (p == nil && !SingleScheduledPlansOnly(ctx) && adminaccess.RestrictedFromContext(ctx) == nil) {
		return a
	}
	result := *a
	if _, present := a.Credentials[VideoRelayEvidenceProfileKey]; present && p == nil {
		result.Credentials = make(map[string]any, len(a.Credentials))
		for k, v := range a.Credentials {
			if k != VideoRelayEvidenceProfileKey && k != VideoRelayEvidenceProjectionKey {
				result.Credentials[k] = v
			}
		}
	}
	if _, present := a.Extra[ScheduledWhitelistExtraKey]; present {
		result.Extra = make(map[string]any, len(a.Extra)-1)
		for key, value := range a.Extra {
			if key != ScheduledWhitelistExtraKey {
				result.Extra[key] = value
			}
		}
	}
	if p == nil {
		return &result
	}
	resource := scopedAccountResource(a)
	if p.Policy.HasGroups() && !p.Policy.LegacyAllows(adminaccess.AccountFullPermission, resource) {
		result.Credentials = nil
		result.Extra = nil
		if rpm, ok := a.Extra["base_rpm"]; ok {
			result.Extra = map[string]any{"base_rpm": rpm}
		}
	}
	allowed := func(id int64) bool { return p.Policy.AllowsGroup(adminaccess.AccountFullPermission, resource, id) }
	result.GroupIDs = nil
	result.Groups = nil
	result.AccountGroups = nil
	for _, id := range a.GroupIDs {
		if allowed(id) {
			result.GroupIDs = append(result.GroupIDs, id)
		}
	}
	for _, group := range a.Groups {
		if group != nil && allowed(group.ID) {
			result.Groups = append(result.Groups, group)
		}
	}
	for _, group := range a.AccountGroups {
		if allowed(group.GroupID) {
			result.AccountGroups = append(result.AccountGroups, group)
		}
	}
	return &result
}

func authorizedStandardShadows(ctx context.Context, repo AccountRepository, parentID int64) ([]*Account, error) {
	shadows, err := repo.ListShadowsByParent(ctx, parentID)
	if err != nil {
		return nil, err
	}
	for _, shadow := range shadows {
		if p := adminaccess.StandardAccountPrincipal(ctx); p != nil && p.Policy.HasGroups() && dbent.TxFromContext(ctx) != nil {
			if err := lockGroupAccountBindings(ctx, dbent.TxFromContext(ctx), shadow, p.Policy); err != nil {
				return nil, err
			}
			continue
		}
		if err := StandardAccountAccess(ctx, shadow); err != nil {
			return nil, err
		}
	}
	return shadows, nil
}
func propagateAuthorizedShadows(ctx context.Context, repo AccountRepository, parentID int64, proxyID *int64, shadows []*Account) error {
	if adminaccess.StandardAccountPrincipal(ctx) == nil {
		return propagateAccountProxyToShadows(ctx, repo, parentID, proxyID)
	}
	for _, shadow := range shadows {
		shadow.ProxyID = proxyID
		if err := repo.Update(ctx, shadow); err != nil {
			return err
		}
	}
	return nil
}

type scopedDeleteShadowsKey struct{}

func (s *adminServiceImpl) PrepareStandardBatchDelete(ctx context.Context, ids []int64) (context.Context, error) {
	if adminaccess.StandardAccountPrincipal(ctx) == nil {
		return ctx, nil
	}
	targets := make(map[int64][]*Account, len(ids))
	for _, id := range ids {
		shadows, err := authorizedStandardShadows(ctx, s.accountRepo, id)
		if err != nil {
			return ctx, err
		}
		targets[id] = shadows
	}
	return context.WithValue(ctx, scopedDeleteShadowsKey{}, targets), nil
}
func standardDeleteShadows(ctx context.Context, repo AccountRepository, id int64) ([]*Account, error) {
	if targets, ok := ctx.Value(scopedDeleteShadowsKey{}).(map[int64][]*Account); ok {
		if rows, found := targets[id]; found {
			return rows, nil
		}
	}
	return authorizedStandardShadows(ctx, repo, id)
}

// A detail row can be visible even if its parent cannot be shown. Reuse the
// existing list enrichment read, projecting each independently of the others.
func (s *adminServiceImpl) GetStandardAccountParents(ctx context.Context, ids []int64) ([]*Account, error) {
	parents, err := s.accountRepo.GetByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	visible := parents[:0]
	for _, parent := range parents {
		if StandardAccountAccess(ctx, parent) == nil {
			visible = append(visible, parent)
		}
	}
	return visible, nil
}

func (s *adminServiceImpl) StandardAccountReplayResources(ctx context.Context, ids []int64) (map[int64]adminaccess.Account, error) {
	return standardAccountResources(ctx, s.accountRepo, ids)
}

// StandardAccountRecordAllowed binds a record's original group to the current
// account and one complete rule. Null-group records require current ungrouping.
func StandardAccountRecordAllowed(ctx context.Context, a adminaccess.Account, groupID *int64) bool {
	p := adminaccess.StandardAccountPrincipal(ctx)
	if p == nil {
		return true
	}
	if groupID != nil {
		return slices.Contains(a.GroupIDs, *groupID) && p.Policy.AllowsGroup(adminaccess.AccountFullPermission, a, *groupID)
	}
	if len(a.GroupIDs) != 0 {
		return false
	}
	for _, rule := range p.Policy.RulesFor(adminaccess.AccountFullPermission) {
		if rule.IncludeUngrouped && rule.Matches(a) {
			return true
		}
	}
	return false
}

func StandardAccountCoversWholeGroup(ctx context.Context, groupID int64) bool {
	p := adminaccess.StandardAccountPrincipal(ctx)
	if p == nil {
		return true
	}
	for _, r := range p.Policy.RulesFor(adminaccess.AccountFullPermission) {
		if r.GroupFull() && slices.Contains(r.GroupIDs, groupID) {
			return true
		}
		if len(r.Platforms) > 0 || (!r.AllGroups && !slices.Contains(r.GroupIDs, groupID)) {
			continue
		}
		all := true
		for _, kind := range []string{"oauth", "setup-token", "apikey", "upstream", "bedrock", "service_account"} {
			if !slices.Contains(r.AccountTypes, kind) {
				all = false
				break
			}
		}
		if all {
			return true
		}
	}
	return false
}
