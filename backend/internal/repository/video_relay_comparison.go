package repository

import (
	"context"
	"encoding/json"
	"fmt"

	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// The channel summary is aggregated within the existing group projection. A
// missing active channel is represented by SQL NULL, not a missing group.
func videoQuoteChannelSQL(groupID string) string {
	return fmt.Sprintf(`(SELECT jsonb_build_object(
		'id',c.id,'mapping',COALESCE(c.model_mapping,'{}'::jsonb),
		'billing_model_source',c.billing_model_source,'restrict_models',c.restrict_models,
		'pricing',CASE WHEN c.restrict_models THEN COALESCE(
			(SELECT jsonb_agg(jsonb_build_object('platform',p.platform,'models',p.models) ORDER BY p.id)
			 FROM channel_model_pricing p WHERE p.channel_id=c.id AND p.platform='openai'),'[]'::jsonb)
		 ELSE '[]'::jsonb END)
		FROM channel_groups cg JOIN channels c ON c.id=cg.channel_id AND c.status='active'
		WHERE cg.group_id=%s)`, groupID)
}

func videoQuoteGroupSQL(alias string) string {
	return fmt.Sprintf(`jsonb_build_object('id',%[1]s.id,'name',%[1]s.name,'platform',%[1]s.platform,
		'rate_multiplier',%[1]s.rate_multiplier,'video_rate_independent',%[1]s.video_rate_independent,
		'video_rate_multiplier',%[1]s.video_rate_multiplier,'model_pricing',%[1]s.model_pricing,
		'channel',CASE WHEN %[1]s.platform IN ('openai','composite') THEN %[2]s ELSE NULL END)`, alias, videoQuoteChannelSQL(alias+".id"))
}

// Only the presence of a base address, and the actual model/settings and
// admission flags are projected. No authentication material is selected.
func videoQuoteAccountEligibleSQL(alias string) string {
	return fmt.Sprintf(`%[1]s.deleted_at IS NULL AND %[1]s.platform='openai' AND %[1]s.type='apikey'
	    AND %[1]s.credentials ? 'openai_videos' AND btrim(COALESCE(%[1]s.credentials->>'base_url',''))<>''
	    AND CASE jsonb_typeof(%[1]s.credentials->'openai_capabilities')
	        WHEN 'array' THEN EXISTS (SELECT 1 FROM jsonb_array_elements_text(%[1]s.credentials->'openai_capabilities') AS v(value) WHERE lower(btrim(v.value))='videos')
	        WHEN 'object' THEN EXISTS (SELECT 1 FROM jsonb_each(%[1]s.credentials->'openai_capabilities') v WHERE lower(btrim(v.key))='videos' AND v.value='true'::jsonb)
	        ELSE false END`, alias)
}

func videoQuoteAccountSQL(alias, groupIDs string) string {
	return fmt.Sprintf(`jsonb_build_object('id',%[1]s.id,'name',%[1]s.name,'platform',%[1]s.platform,'type',%[1]s.type,
		'credentials',CASE WHEN %[1]s.platform='openai' AND %[1]s.type='apikey' THEN
			jsonb_build_object('openai_videos',%[1]s.credentials->'openai_videos',
				'openai_capabilities',%[1]s.credentials->'openai_capabilities','model_mapping',%[1]s.credentials->'model_mapping',
				'base_url',CASE WHEN btrim(COALESCE(%[1]s.credentials->>'base_url',''))<>'' THEN 'configured' ELSE '' END)
			ELSE '{}'::jsonb END,
		'extra',jsonb_build_object('openai_passthrough',%[1]s.extra->'openai_passthrough','openai_oauth_passthrough',%[1]s.extra->'openai_oauth_passthrough',
			'openai_passthrough_model_filter',%[1]s.extra->'openai_passthrough_model_filter'),
		'group_ids',%[2]s)`, alias, groupIDs)
}

const videoQuoteColumn = "video_relay_comparison_channel"

func withVideoQuoteGroup(ctx context.Context, q *dbent.GroupQuery) *dbent.GroupQuery {
	if service.VideoRelayComparisonFromContext(ctx) == nil {
		return q
	}
	return q.Where(func(sel *entsql.Selector) {
		expr := fmt.Sprintf("CASE WHEN %s IN ('openai','composite') THEN %s ELSE NULL END", sel.C("platform"), videoQuoteChannelSQL(sel.C("id")))
		if state := service.VideoRelayComparisonFromContext(ctx); state != nil && state.ForGroup && (state.GroupPlatformUpdate == service.PlatformOpenAI || state.GroupPlatformUpdate == service.PlatformComposite) {
			expr = videoQuoteChannelSQL(sel.C("id"))
		}
		sel.AppendSelectExprAs(entsql.Expr(expr), videoQuoteColumn)
	})
}

func captureVideoQuoteGroup(ctx context.Context, entity *dbent.Group, group *service.Group) {
	state := service.VideoRelayComparisonFromContext(ctx)
	if state == nil {
		return
	}
	state.GroupReadAttempted[group.ID] = true
	raw, err := entity.Value(videoQuoteColumn)
	if err != nil {
		return
	}
	var channel *service.VideoRelayQuoteChannel
	if raw != nil {
		var data []byte
		switch v := raw.(type) {
		case []byte:
			data = v
		case string:
			data = []byte(v)
		default:
			return
		}
		if err = json.Unmarshal(data, &channel); err != nil {
			return
		}
	}
	state.Groups[group.ID] = service.VideoRelayQuoteFromGroup(group, channel)
}

// LoadVideoRelayComparison is the one collection-read fallback for missing
// explicit-create/bulk targets. It is not used in the relay request path.
func (r *groupRepository) LoadVideoRelayComparison(ctx context.Context, groupIDs, accountIDs []int64) ([]service.VideoRelayQuoteGroup, []service.VideoRelayQuoteAccount, error) {
	query := fmt.Sprintf(`WITH target_accounts AS (
		SELECT id,name,platform,type,credentials,extra FROM accounts WHERE id=ANY($2) AND deleted_at IS NULL
	), memberships AS (
		SELECT ag.account_id,jsonb_agg(ag.group_id ORDER BY ag.group_id) AS ids
		FROM account_groups ag JOIN target_accounts a ON a.id=ag.account_id GROUP BY ag.account_id
	), target_groups AS (
		SELECT DISTINCT ag.group_id FROM account_groups ag JOIN target_accounts a ON a.id=ag.account_id
	)
	SELECT
		COALESCE((SELECT jsonb_agg(%s ORDER BY g.id) FROM groups g
			WHERE g.deleted_at IS NULL AND (g.id=ANY($1) OR g.id IN (SELECT group_id FROM target_groups))), '[]'::jsonb),
		COALESCE((SELECT jsonb_agg(%s ORDER BY a.id) FROM target_accounts a LEFT JOIN memberships m ON m.account_id=a.id), '[]'::jsonb)`,
		videoQuoteGroupSQL("g"), videoQuoteAccountSQL("a", "COALESCE(m.ids,'[]'::jsonb)"))
	var groupJSON, accountJSON []byte
	if err := scanSingleRow(ctx, r.sql, query, []any{pq.Array(groupIDs), pq.Array(accountIDs)}, &groupJSON, &accountJSON); err != nil {
		return nil, nil, err
	}
	var groups []service.VideoRelayQuoteGroup
	var accounts []service.VideoRelayQuoteAccount
	if err := json.Unmarshal(groupJSON, &groups); err != nil {
		return nil, nil, err
	}
	if err := json.Unmarshal(accountJSON, &accounts); err != nil {
		return nil, nil, err
	}
	return groups, accounts, nil
}
