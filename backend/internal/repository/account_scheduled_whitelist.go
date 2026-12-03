package repository

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

func stripScheduledWhitelistExtra(extra map[string]any) map[string]any {
	if _, exists := extra[service.ScheduledWhitelistExtraKey]; !exists {
		return extra
	}
	copy := copyJSONMap(extra)
	delete(copy, service.ScheduledWhitelistExtraKey)
	return copy
}

func scheduledWhitelistExtraIdentityChanges(updates map[string]any, placeholder string) []string {
	var changes []string
	for _, key := range service.WhitelistConnectionExtraKeys() {
		if _, provided := updates[key]; provided {
			changes = append(changes, "extra -> '"+key+"' IS DISTINCT FROM "+placeholder+"::jsonb -> '"+key+"'")
		}
	}
	return changes
}

// Called inside existing credential/bulk UPDATEs. No extra statement or lock;
// the original persisted state, not a client-provided Extra value, is authoritative.
func scheduledWhitelistPatchSQL(nextCredentials, proxyChanged string, oauthRefresh bool) string {
	next := "(" + nextCredentials + ")"
	exclusions := "ARRAY['model_mapping','model_mapping_order','gemini_model_fallbacks','compact_model_mapping','compact_model_mapping_order']::text[]"
	if oauthRefresh {
		exclusions = "(CASE WHEN type='oauth' THEN ARRAY['model_mapping','model_mapping_order','gemini_model_fallbacks','compact_model_mapping','compact_model_mapping_order','access_token','refresh_token','expires_at','expires_in','token_type','id_token','_token_version']::text[] ELSE " + exclusions + " END)"
	}
	var definitions []string
	for _, key := range []string{"model_mapping", "model_mapping_order", "gemini_model_fallbacks"} {
		definitions = append(definitions, "credentials -> '"+key+"' IS DISTINCT FROM "+next+" -> '"+key+"'")
	}
	connection := "((" + proxyChanged + ") OR (credentials - " + exclusions + ") IS DISTINCT FROM (" + next + " - " + exclusions + "))"
	scope := "(" + strings.Join(definitions, " OR ") + ")"
	// Fallback definitions are normalized by the existing Gemini credentials
	// validation. Preserve other pause entries on mapping-only edits.
	return "CASE WHEN extra ? 'scheduled_whitelist_test' AND (" + connection + " OR " + scope + ") THEN jsonb_build_object('scheduled_whitelist_test', " +
		"jsonb_build_object('scope_revision',gen_random_uuid()::text,'paused',CASE WHEN " + connection + " THEN '{}'::jsonb ELSE " +
		"COALESCE((SELECT jsonb_object_agg(p.key,p.value) FROM jsonb_each(COALESCE(extra->'scheduled_whitelist_test'->'paused','{}'::jsonb)) AS p(key,value) " +
		"WHERE " + next + "->'model_mapping'->>p.key=p.key AND NOT (platform='gemini' AND COALESCE(" + next + "->'gemini_model_fallbacks'->p.key->>'enabled','false')='true')), '{}'::jsonb) END)) ELSE '{}'::jsonb END"
}

// The caller already owns the account row lock. The result binding is checked
// against the database's current saved connection, not the stale editor row.
func validateWhitelistSave(ctx context.Context, client *dbent.Client, old, next *service.Account, settings service.AccountBillingSettingsUpdate) error {
	if settings.WhitelistRunID == "" || settings.WhitelistScopeRevision == "" || old.ScheduledWhitelistState().ScopeRevision != settings.WhitelistScopeRevision ||
		service.WhitelistConnectionIdentity(old) != service.WhitelistConnectionIdentity(next) {
		return service.ErrWhitelistTestStale
	}
	if old.ProxyID != nil {
		p := &service.Proxy{ID: *old.ProxyID}
		rows, err := client.QueryContext(ctx, `SELECT protocol,host,port,username,password,status FROM proxies WHERE id=$1 AND deleted_at IS NULL FOR SHARE NOWAIT`, p.ID)
		if err != nil {
			return service.ErrWhitelistTestStale
		}
		if rows.Next() {
			var username, password sql.NullString
			err = rows.Scan(&p.Protocol, &p.Host, &p.Port, &username, &password, &p.Status)
			p.Username, p.Password = username.String, password.String
			old.Proxy = p
		}
		if e := rows.Close(); err == nil {
			err = e
		}
		if err != nil {
			return service.ErrWhitelistTestStale
		}
	}
	rows, err := client.QueryContext(ctx, `SELECT r.batch_details FROM scheduled_test_results r JOIN scheduled_test_plans p ON p.id=r.plan_id WHERE p.account_id=$1 AND p.plan_kind='whitelist_manual' AND p.batch_state IS NULL AND p.enabled=false ORDER BY r.created_at DESC,r.id DESC LIMIT 1`, old.ID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err = rows.Err(); err != nil {
			return err
		}
		return service.ErrWhitelistTestStale
	}
	var raw []byte
	if err = rows.Scan(&raw); err != nil {
		return err
	}
	var batch service.WhitelistBatchState
	if err = json.Unmarshal(raw, &batch); err != nil {
		return err
	}
	if batch.RunID != settings.WhitelistRunID {
		return service.ErrWhitelistTestStale
	}
	remove, reason := service.ManualWhitelistRemovalModels(old, &batch)
	if reason != "" || !whitelistBoundSaveMatches(old, next, remove) {
		return service.ErrWhitelistTestStale
	}
	return nil
}

// A newer completed run cannot authorize an older editor to discard models,
// mappings or backup settings added by someone else. A bound filter save
// changes only the confirmed removals; unrelated deliberate edits can use an
// ordinary (unbound) save. Compare the current row already locked above.
func whitelistBoundSaveMatches(old, next *service.Account, remove []string) bool {
	excluded := map[string]bool{}
	for _, model := range remove {
		excluded[model] = true
	}
	project := func(raw any, exclude map[string]bool) map[string]any {
		out := map[string]any{}
		switch m := raw.(type) {
		case map[string]any:
			for key, value := range m {
				if !exclude[key] {
					out[key] = value
				}
			}
		case map[string]string:
			for key, value := range m {
				if !exclude[key] {
					out[key] = value
				}
			}
		}
		return out
	}
	compare := func(a, b map[string]any) bool {
		l, e := json.Marshal(a)
		if e != nil {
			return false
		}
		r, e := json.Marshal(b)
		return e == nil && bytes.Equal(l, r)
	}
	oldMap := project(old.Credentials["model_mapping"], excluded)
	nextMap := project(next.Credentials["model_mapping"], nil)
	if !compare(oldMap, nextMap) || !compare(project(old.Credentials[service.GeminiModelFallbacksKey], excluded), project(next.Credentials[service.GeminiModelFallbacksKey], nil)) {
		return false
	}
	// The existing editor writes white-list entries followed by aliased
	// mappings, keeping relative order within each partition. Normalize the
	// old stored presentation order exactly that way before comparison.
	order := func(m map[string]any, raw any) []string {
		remaining := map[string]bool{}
		for key := range m {
			remaining[key] = true
		}
		var all []string
		add := func(key string) {
			if remaining[key] {
				all = append(all, key)
				delete(remaining, key)
			}
		}
		switch keys := raw.(type) {
		case []string:
			for _, key := range keys {
				add(key)
			}
		case []any:
			for _, value := range keys {
				if key, ok := value.(string); ok {
					add(key)
				}
			}
		}
		var tail []string
		for key := range remaining {
			tail = append(tail, key)
		}
		sort.Strings(tail)
		all = append(all, tail...)
		result := make([]string, 0, len(all))
		for _, key := range all {
			if value, ok := m[key].(string); ok && key == value {
				result = append(result, key)
			}
		}
		for _, key := range all {
			if value, ok := m[key].(string); !ok || key != value {
				result = append(result, key)
			}
		}
		return result
	}
	return slices.Equal(order(oldMap, old.Credentials["model_mapping_order"]), order(nextMap, next.Credentials["model_mapping_order"]))
}

func (r *accountRepository) EnabledScheduleAccountIDs(ctx context.Context, ids []int64, restricted bool) (map[int64]bool, error) {
	return queryEnabledScheduleAccountIDs(ctx, r.sql, ids, restricted)
}

func queryEnabledScheduleAccountIDs(ctx context.Context, exec sqlExecutor, ids []int64, restricted bool) (map[int64]bool, error) {
	out := make(map[int64]bool)
	if len(ids) == 0 {
		return out, nil
	}
	if exec == nil {
		return nil, errors.New("account repository SQL executor unavailable")
	}
	rows, err := exec.QueryContext(ctx, `SELECT DISTINCT account_id FROM scheduled_test_plans WHERE account_id=ANY($1) AND enabled=true AND plan_kind<>'whitelist_manual' AND ($2=false OR plan_kind='single')`, pq.Array(ids), restricted)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}
