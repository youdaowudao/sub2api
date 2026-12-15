package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

func scopedPriceSelectColumns() string {
	columns := []string{"id", "name", "platform", "status", "updated_at", "model_allowlist"}
	columns = append(columns, service.ScopedGroupPriceColumns...)
	columns = append(columns, service.ScopedGroupPriceContextColumns...)
	return strings.Join(columns, ",")
}

func scopedPriceScan(ctx context.Context, exec sqlExecutor, query string, args ...any) (service.ScopedGroupPriceRow, error) {
	rows, err := exec.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err = rows.Err(); err != nil {
			return nil, err
		}
		return nil, service.ErrGroupNotFound
	}
	var raw []byte
	if err = rows.Scan(&raw); err != nil {
		return nil, err
	}
	var result service.ScopedGroupPriceRow
	if err = json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	return result, nil
}

func scopedGroupChannelSQL(policy adminaccess.Policy, id int64, args *[]any) string {
	terms := []string{}
	rules := policy.RulesFor("groups.pricing.read")
	for _, rule := range rules {
		if (rule.AllGroups || slices.Contains(rule.GroupIDs, id)) && len(rule.Platforms) == 0 {
			terms = []string{"TRUE"}
			break
		}
	}
	for _, rule := range rules {
		if len(terms) == 1 && terms[0] == "TRUE" {
			break
		}
		if !rule.AllGroups && !slices.Contains(rule.GroupIDs, id) {
			continue
		}
		if len(rule.Platforms) == 0 {
			terms = []string{"TRUE"}
			break
		}
		*args = append(*args, pq.Array(rule.Platforms))
		terms = append(terms, fmt.Sprintf("g.platform = ANY($%d)", len(*args)))
	}
	if len(terms) == 0 {
		return "NULL::jsonb"
	}
	*args = append(*args, pq.Array(domain.CompositePrecedencePlatformIDs()))
	// Only this group's effective platform mapping is selected; the composite
	// platform can use the existing concrete platforms.
	return fmt.Sprintf(`CASE WHEN (%s) THEN (
		SELECT jsonb_build_object('mapping', COALESCE(
			(SELECT jsonb_object_agg(m.key,m.value) FROM jsonb_each(COALESCE(NULLIF(c.model_mapping,'null'::jsonb),'{}'::jsonb)) m
			 WHERE (g.platform<>'composite' AND m.key=g.platform) OR (g.platform='composite' AND m.key=ANY($%d))), '{}'::jsonb),
			'order', COALESCE((SELECT jsonb_object_agg(o.key,o.value) FROM jsonb_each(COALESCE(NULLIF(c.model_mapping_order,'null'::jsonb),'{}'::jsonb)) o WHERE (g.platform<>'composite' AND o.key=g.platform) OR (g.platform='composite' AND o.key=ANY($%d))), '{}'::jsonb), 'restrict_models',c.restrict_models)
		FROM channel_groups cg JOIN channels c ON c.id=cg.channel_id AND c.status='active'
		WHERE cg.group_id=g.id
	) END`, strings.Join(terms, " OR "), len(*args), len(*args))
}

func scopedVideoNotes(entries map[string]service.VideoModelPresentation, allowed map[string]bool) map[string]service.VideoModelPresentation {
	out := map[string]service.VideoModelPresentation{}
	for id := range allowed {
		if note := entries[id].Note; note != "" {
			out[id] = service.VideoModelPresentation{Note: note}
		}
	}
	return out
}

func scopedVideoFields(entries map[string]service.VideoModelPresentation, policy *adminaccess.Policy, id int64, platform string) map[string]service.VideoModelPresentation {
	out := scopedVideoNotes(entries, policy.VideoNoteModels(id, platform))
	for m := range policy.VideoModels(adminaccess.VideoOfficialRead, id, platform) {
		if v := entries[m].OfficialComparisons; len(v) > 0 {
			entry := out[m]
			entry.OfficialComparisons = v
			out[m] = entry
		}
	}
	return out
}
func scopedVideoPatchResult(entries map[string]service.VideoModelPresentation, policy *adminaccess.Policy, id int64, platform string) *map[string]service.VideoModelPresentation {
	if policy.VideoFullFor(id) {
		return &entries
	}
	if len(policy.VideoNoteModels(id, platform)) == 0 && len(policy.VideoModels(adminaccess.VideoOfficialRead, id, platform)) == 0 {
		return nil
	}
	value := scopedVideoFields(entries, policy, id, platform)
	return &value
}

func (r *groupRepository) ScopedAdminReadGroupPricing(ctx context.Context, id int64, full, channel bool) (service.ScopedGroupPriceRow, *service.Group, error) {
	p := adminaccess.RestrictedFromContext(ctx)
	if p == nil || (full && !p.Policy.HasGroupFull(id) && !slices.Contains(p.Policy.GlobalPermissions, "groups.read")) {
		return nil, nil, infraerrors.Forbidden("SCOPED_GROUP_FORBIDDEN", "分组读取未授权")
	}
	columns := scopedPriceSelectColumns()
	view := service.VideoViewFromContext(ctx)
	if view != nil {
		columns += ",video_presentation,require_privacy_set"
		channel = false
	} else if full {
		columns = "g.*"
	} else if p.Policy.HasVideoOperations() || len(p.Policy.RulesFor(adminaccess.VideoNotesPermission)) > 0 {
		columns += ",video_presentation"
	}
	args := []any{id}
	projection := ""
	if channel {
		projection = ", " + scopedGroupChannelSQL(p.Policy, id, &args) + " AS channel_mapping"
	}
	row, err := scopedPriceScan(ctx, r.sql, "SELECT row_to_json(g) FROM (SELECT "+columns+projection+" FROM groups g WHERE id=$1 AND deleted_at IS NULL) g", args...)
	// The channel expression uses the groups alias, defined by the subquery.
	if err != nil {
		return nil, nil, err
	}
	if view != nil {
		out, err := view.Project(ctx, id, row)
		return out, nil, err
	}
	platform := row.Text("platform")
	out := service.ScopedGroupPriceRow{}
	allowed := p.Policy.VideoNoteModels(id, platform)
	ops := row.Text("subscription_type") == "standard" && p.Policy.CanAccessVideoGroup(id, platform)
	if len(allowed) > 0 || ops {
		out["id"] = row["id"]
		out["updated_at"] = row["updated_at"]
		entries, invalid := service.DecodeVideoPresentationChecked(row["video_presentation"])
		if ops && p.Policy.VideoFullFor(id) {
			if invalid {
				return nil, nil, service.ErrScopedGroupPricingStored
			}
			out.Set("video_presentation", entries)
		} else if ops && len(p.Policy.VideoModels(adminaccess.VideoOfficialRead, id, platform)) > 0 {
			if invalid {
				return nil, nil, service.ErrScopedGroupPricingStored
			}
			out.Set("video_presentation", scopedVideoFields(entries, &p.Policy, id, platform))
		} else if len(allowed) > 0 {
			out.Set("video_presentation", scopedVideoNotes(entries, allowed))
		}
	}
	priceRead := p.Policy.AllowsGroupConfig("groups.pricing.read", id, platform)
	if channel && priceRead {
		var mapping *struct {
			Mapping        map[string]map[string]string `json:"mapping"`
			Order          map[string][]string          `json:"order"`
			RestrictModels bool                         `json:"restrict_models"`
		}
		if adminaccess.DecodeStrictJSON(row["channel_mapping"], &mapping) != nil {
			return nil, nil, service.ErrScopedGroupPricingStored
		}
	}
	if full {
		if channel && priceRead {
			if err = service.ValidateScopedGroupPriceRead(row); err != nil {
				return nil, nil, err
			}
		}
		raw, _ := json.Marshal(row)
		var entity dbent.Group
		if err = json.Unmarshal(raw, &entity); err != nil {
			return nil, nil, service.ErrScopedGroupPricingStored
		}
		group := groupEntityToService(&entity)
		if counts, e := r.loadAccountCounts(ctx, []int64{id}); e == nil {
			c := counts[id]
			group.AccountCount = c.Total
			group.ActiveAccountCount = c.Active
			group.RateLimitedAccountCount = c.RateLimited
		}
		if channel && priceRead {
			for _, key := range []string{"channel_mapping", "model_pricing", "video_model_prices"} {
				out[key] = row[key]
			}
		}
		if len(out) == 0 {
			return nil, group, nil
		}
		return out, group, nil
	}
	modelRead := p.Policy.AllowsGroupConfig("groups.models.read", id, platform)
	basic := p.Policy.AllowsGroupConfig("groups.list.read", id, platform)
	if !priceRead && !modelRead && !basic {
		if len(out) > 0 {
			return out, nil, nil
		}
		return nil, nil, service.ErrGroupNotFound
	}
	for _, key := range []string{"id", "name", "platform", "status"} {
		out[key] = row[key]
	}
	if modelRead {
		var cfg domain.GroupModelAllowlist
		if err = json.Unmarshal(row["model_allowlist"], &cfg); err != nil {
			return nil, nil, service.ErrScopedGroupPricingStored
		}
		out.Set("model_allowlist", service.GroupModelAllowlistFromDomain(cfg))
	}
	if priceRead {
		if err = service.ValidateScopedGroupPriceRead(row); err != nil {
			return nil, nil, err
		}
		for _, key := range append(append([]string{"updated_at"}, service.ScopedGroupPriceColumns...), service.ScopedGroupPriceContextColumns...) {
			out[key] = row[key]
		}
		if channel {
			out["channel_mapping"] = row["channel_mapping"]
		}
	}
	return out, nil, nil
}

// All columns come from fixed server-side allowlists. No user-provided SQL.
func (r *groupRepository) ScopedAdminPatchGroupPricing(ctx context.Context, id int64, fields service.ScopedGroupPriceRow) (service.ScopedGroupPricingResult, bool, error) {
	result := service.ScopedGroupPricingResult{ID: id}
	var policy *adminaccess.Policy
	if p := adminaccess.RestrictedFromContext(ctx); p != nil {
		policy = &p.Policy
	}
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return result, false, err
	}
	defer func() { _ = tx.Rollback() }()
	txctx := dbent.NewTxContext(ctx, tx)
	col := scopedPriceSelectColumns()
	presentation := fields["video_presentation_patch"] != nil
	sale := fields["video_sale_patch"] != nil
	if sale {
		col += ",video_presentation,require_privacy_set"
	} else if presentation {
		col += ",video_presentation"
	}
	row, err := scopedPriceScan(txctx, tx.Client(), "SELECT row_to_json(g) FROM (SELECT "+col+" FROM groups WHERE id=$1 AND deleted_at IS NULL FOR UPDATE) g", id)
	if err != nil {
		return result, false, err
	}
	if policy != nil && !policy.VideoFullFor(id) && !sale && (!presentation || len(policy.VideoNoteModels(id, row.Text("platform"))) == 0 && len(policy.VideoModels(adminaccess.VideoOfficialWrite, id, row.Text("platform"))) == 0) && !policy.AllowsGroupConfig("groups.pricing.write", id, row.Text("platform")) && !policy.AllowsGroupConfig("groups.status.write", id, row.Text("platform")) {
		return result, false, service.ErrGroupNotFound
	}
	var changes service.ScopedGroupPriceRow
	if sale {
		changes, err = service.ApplyVideoSalePatch(ctx, row, fields, policy, id)
	} else {
		changes, err = service.ApplyScopedGroupPricePatch(row, fields, policy, id)
	}
	if err != nil {
		return result, false, err
	}
	_ = json.Unmarshal(row["updated_at"], &result.UpdatedAt)
	if presentation {
		value := service.DecodeVideoPresentation(row["video_presentation"])
		result.VideoPresentation = &value
	}
	if len(changes) == 0 {
		if presentation && policy != nil {
			result.VideoPresentation = scopedVideoPatchResult(*result.VideoPresentation, policy, id, row.Text("platform"))
		}
		if err = tx.Commit(); err != nil {
			return result, false, err
		}
		service.RecordScopedConfigAudit(ctx, service.ScopedGroupConfigChange(id, row, row))
		return result, false, nil
	}
	keys := []string{}
	args := []any{id}
	sets := []string{}
	columns := append([]string{"status"}, service.ScopedGroupPriceColumns...)
	if sale {
		columns = append(columns, "video_presentation", "model_allowlist")
	} else if presentation {
		columns = append(columns, "video_presentation")
	}
	for _, key := range columns {
		raw, ok := changes[key]
		if !ok {
			continue
		}
		keys = append(keys, key)
		var v any
		if key == "model_pricing" || key == "video_model_prices" || key == "video_presentation" || key == "model_allowlist" {
			v = string(raw)
		} else if string(raw) != "null" {
			if err = json.Unmarshal(raw, &v); err != nil {
				return result, false, err
			}
		}
		args = append(args, v)
		sets = append(sets, fmt.Sprintf("%s=$%d", key, len(args)))
	}
	sets = append(sets, "updated_at=NOW()")
	after, err := scopedPriceScan(txctx, tx.Client(), "WITH changed AS (UPDATE groups SET "+strings.Join(sets, ",")+" WHERE id=$1 RETURNING "+col+") SELECT row_to_json(changed) FROM changed", args...)
	if err != nil {
		return result, false, err
	}
	_ = json.Unmarshal(after["updated_at"], &result.UpdatedAt)
	if presentation {
		value := service.DecodeVideoPresentation(after["video_presentation"])
		if len(keys) == 1 && keys[0] == "video_presentation" {
			before := service.VideoPresentationForAuth(*result.VideoPresentation)
			projected := service.VideoPresentationForAuth(value)
			result.OfficialComparisonOnly = maps.EqualFunc(before, projected, func(a, b service.VideoModelPresentation) bool {
				return a.Paused == b.Paused && reflect.DeepEqual(a.PausedSpecs, b.PausedSpecs) && a.Note == b.Note && a.Rank == b.Rank && reflect.DeepEqual(a.Success, b.Success)
			})
		}
		result.VideoPresentation = &value
		if policy != nil {
			result.VideoPresentation = scopedVideoPatchResult(value, policy, id, row.Text("platform"))
		}
	}
	changed := false
	for _, key := range keys {
		if !service.ScopedGroupJSONEqual(row[key], after[key]) {
			changed = true
		}
	}
	if !service.ScopedGroupJSONEqual(row["status"], after["status"]) {
		if err = enqueueSchedulerOutbox(txctx, tx.Client(), service.SchedulerOutboxEventGroupChanged, nil, &id, nil); err != nil {
			return result, false, err
		}
	}
	if err = tx.Commit(); err != nil {
		return result, false, err
	}
	service.RecordScopedConfigAudit(ctx, service.ScopedGroupConfigChange(id, row, after))
	return result, changed, nil
}
