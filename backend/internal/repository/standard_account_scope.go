package repository

import (
	"context"
	"fmt"
	"slices"
	"strings"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	dbaccount "github.com/Wei-Shaw/sub2api/ent/account"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

func (r *accountRepository) AccountAccessResources(ctx context.Context, ids []int64) ([]adminaccess.Account, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := r.accountTransactionScope(ctx).sql.QueryContext(ctx, `SELECT a.id,a.type,a.platform,COALESCE(array_agg(ag.group_id) FILTER (WHERE ag.group_id IS NOT NULL),ARRAY[]::bigint[])
 FROM accounts a LEFT JOIN account_groups ag ON a.id=ag.account_id
 WHERE a.deleted_at IS NULL AND a.id=ANY($1) GROUP BY a.id,a.type,a.platform`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var result []adminaccess.Account
	for rows.Next() {
		var a adminaccess.Account
		if err := rows.Scan(&a.ID, &a.Type, &a.Platform, pq.Array(&a.GroupIDs)); err != nil {
			return nil, err
		}
		result = append(result, a)
	}
	return result, rows.Err()
}

// AuthorizeStandardUsageGroup checks the same credential group updated by the
// ordinary Ollama Cloud and OpenCode Go refreshes, before joining shared work.
func (r *accountRepository) AuthorizeStandardUsageGroup(ctx context.Context, account *service.Account) error {
	var eligible string
	switch {
	case service.IsOllamaCloudUsageAccount(account):
		eligible = ollamaCloudUsageEligibleSQL
	case service.IsOpenCodeGoUsageAccount(account):
		eligible = opencodeGoUsageEligibleSQL
	default:
		return service.ErrAccountNotFound
	}
	apiKey, _ := account.Credentials["api_key"].(string)
	if apiKey == "" {
		return service.ErrAccountNotFound
	}
	args := []any{apiKey, account.ID}
	scope := standardAccountScopeSQL(ctx, "accounts", &args)
	var allowed bool
	err := scanSingleRow(ctx, r.accountTransactionScope(ctx).sql, `
		SELECT COALESCE(bool_or(id = $2), FALSE) AND COALESCE(bool_and(`+scope+`), FALSE)
		FROM accounts
		WHERE deleted_at IS NULL
		  AND `+eligible+`
		  AND credentials ->> 'api_key' = $1`, args, &allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return service.ErrAccountNotFound
	}
	return nil
}

func standardAccountReadPolicy(ctx context.Context, groupID int64) (adminaccess.Policy, bool) {
	p := adminaccess.StandardAccountPrincipal(ctx)
	if p == nil {
		return adminaccess.Policy{}, false
	}
	var policy adminaccess.Policy
	for _, rule := range p.Policy.RulesFor(adminaccess.AccountFullPermission) {
		if groupID > 0 && !rule.AllGroups && !slices.Contains(rule.GroupIDs, groupID) {
			continue
		}
		if groupID == service.AccountListGroupUngrouped && !rule.IncludeUngrouped {
			continue
		}
		policy.Rules = append(policy.Rules, rule)
	}
	return policy, true
}

func applyStandardAccountListScope(ctx context.Context, q *dbent.AccountQuery, groupID int64) {
	policy, ok := standardAccountReadPolicy(ctx, groupID)
	if !ok {
		return
	}
	terms := scopedAdminAccountPredicates(policy, adminaccess.AccountFullPermission)
	if len(terms) == 0 {
		q.Where(dbaccount.IDEQ(0))
		return
	}
	q.Where(dbaccount.Or(terms...))
}

// Extra and bulk writes have no preceding account lock read. Acquire the
// entire batch in one statement. The following UPDATE must get a fresh
// READ COMMITTED snapshot after a concurrent binding change releases its lock.
func lockBillingAccounts(ctx context.Context, exec sqlExecutor, ids []int64) error {
	_, err := exec.ExecContext(ctx, `SELECT id FROM accounts
        WHERE platform='openai' AND deleted_at IS NULL
          AND (id=ANY($1) OR (parent_account_id=ANY($1) AND quota_dimension='spark'))
        ORDER BY id FOR UPDATE`, pq.Array(ids))
	return err
}

// Migration 175 propagates a changed parent billing flag to Spark rows. Guard
// that implicit write in the existing account lock/update statement, including
// when extra is merged separately during OAuth reauthorization.
func billingShadowScopeSQL(ctx context.Context, extra map[string]any, args *[]any) string {
	const key = "openai_long_context_billing_enabled"
	enabled, ok := extra[key].(bool)
	if !ok {
		return ""
	}
	p := adminaccess.StandardAccountPrincipal(ctx)
	if p == nil || !p.Policy.HasGroups() {
		return ""
	}
	*args = append(*args, enabled)
	value := fmt.Sprintf("to_jsonb($%d::boolean)", len(*args))
	scope := standardAccountScopeSQL(ctx, "shadow", args)
	return ` AND (accounts.platform <> 'openai' OR accounts.parent_account_id IS NOT NULL
        OR accounts.extra->'` + key + `' IS NOT DISTINCT FROM ` + value + `
        OR NOT EXISTS (
            SELECT 1 FROM accounts AS shadow
            WHERE shadow.parent_account_id=accounts.id AND shadow.quota_dimension='spark'
                AND shadow.platform='openai' AND shadow.deleted_at IS NULL
                AND shadow.extra->'` + key + `' IS DISTINCT FROM ` + value + `
                AND NOT (` + scope + `)
        ))`
}

// standardAccountScopeSQL reuses the rule model for existing raw cursor queries.
// The table alias is a fixed repository identifier; all rule values are bound.
func standardAccountScopeSQL(ctx context.Context, alias string, args *[]any) string {
	principal := adminaccess.StandardAccountPrincipal(ctx)
	if principal == nil {
		return "TRUE"
	}
	var ors []string
	bind := func(v any) string { *args = append(*args, v); return fmt.Sprintf("$%d", len(*args)) }
	var groups []int64
	for _, r := range principal.Policy.RulesFor(adminaccess.GroupFullPermission) {
		groups = append(groups, r.GroupIDs...)
	}
	if len(groups) > 0 {
		ids := bind(pq.Array(groups))
		ors = append(ors, "(EXISTS (SELECT 1 FROM account_groups ag WHERE ag.account_id="+alias+".id) AND NOT EXISTS (SELECT 1 FROM account_groups ag WHERE ag.account_id="+alias+".id AND NOT (ag.group_id=ANY("+ids+"))))")
	}
	for _, r := range principal.Policy.RulesFor(adminaccess.AccountFullPermission) {
		if r.GroupFull() {
			continue
		}
		if len(r.AccountTypes) == 0 {
			continue
		}
		terms := []string{alias + ".type=ANY(" + bind(pq.Array(r.AccountTypes)) + ")"}
		if len(r.Platforms) > 0 {
			terms = append(terms, alias+".platform=ANY("+bind(pq.Array(r.Platforms))+")")
		}
		exists := "EXISTS (SELECT 1 FROM account_groups ag WHERE ag.account_id=" + alias + ".id"
		if r.AllGroups {
			if !r.IncludeUngrouped {
				terms = append(terms, exists+")")
			}
		} else {
			var groups []string
			if len(r.GroupIDs) > 0 {
				groups = append(groups, exists+" AND ag.group_id=ANY("+bind(pq.Array(r.GroupIDs))+"))")
			}
			if r.IncludeUngrouped {
				groups = append(groups, "NOT "+exists+")")
			}
			if len(groups) == 0 {
				continue
			}
			terms = append(terms, "("+strings.Join(groups, " OR ")+")")
		}
		ors = append(ors, "("+strings.Join(terms, " AND ")+")")
	}
	if len(ors) == 0 {
		return "FALSE"
	}
	return "(" + strings.Join(ors, " OR ") + ")"
}

// Called inside each log source before aggregation, using fixed repository
// aliases. The record group and current membership must match the same rule.
func standardAccountRecordScopeSQL(ctx context.Context, record string, args *[]any) string {
	p := adminaccess.StandardAccountPrincipal(ctx)
	if p == nil {
		return "TRUE"
	}
	bind := func(v any) string { *args = append(*args, v); return fmt.Sprintf("$%d", len(*args)) }
	var ors []string
	for _, r := range p.Policy.RulesFor(adminaccess.AccountFullPermission) {
		if r.GroupFull() {
			ors = append(ors, "("+record+".group_id=ANY("+bind(pq.Array(r.GroupIDs))+") AND EXISTS (SELECT 1 FROM account_groups ag WHERE ag.account_id=scope_account.id AND ag.group_id="+record+".group_id))")
			continue
		}
		if len(r.AccountTypes) == 0 || (!r.AllGroups && !r.IncludeUngrouped && len(r.GroupIDs) == 0) {
			continue
		}
		terms := []string{"scope_account.type=ANY(" + bind(pq.Array(r.AccountTypes)) + ")"}
		if len(r.Platforms) > 0 {
			terms = append(terms, "scope_account.platform=ANY("+bind(pq.Array(r.Platforms))+")")
		}
		membership := "EXISTS (SELECT 1 FROM account_groups scope_groups WHERE scope_groups.account_id=scope_account.id AND scope_groups.group_id=" + record + ".group_id)"
		var groups []string
		if r.AllGroups {
			groups = append(groups, membership)
		} else if len(r.GroupIDs) > 0 {
			groups = append(groups, "("+record+".group_id=ANY("+bind(pq.Array(r.GroupIDs))+") AND "+membership+")")
		}
		if r.IncludeUngrouped {
			groups = append(groups, "("+record+".group_id IS NULL AND NOT EXISTS (SELECT 1 FROM account_groups scope_groups WHERE scope_groups.account_id=scope_account.id))")
		}
		if len(groups) == 0 {
			continue
		}
		terms = append(terms, "("+strings.Join(groups, " OR ")+")")
		ors = append(ors, "("+strings.Join(terms, " AND ")+")")
	}
	if len(ors) == 0 {
		return "FALSE"
	}
	return "EXISTS (SELECT 1 FROM accounts scope_account WHERE scope_account.id=" + record + ".account_id AND scope_account.deleted_at IS NULL AND (" + strings.Join(ors, " OR ") + "))"
}
