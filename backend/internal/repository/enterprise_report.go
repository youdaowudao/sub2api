package repository

import (
	"context"
	"encoding/json"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// The manager is rechecked in each query. A company's former members and
// disabled keys retain their historical usage, even after they disappear from lists.
const enterpriseReportScope = `WITH company AS (
 SELECT e.owner_id,e.name,e.created_at,e.personal_periods,e.company_disabled,
   e.owner_api_disabled AND e.owner_id=$2 AS owner_api_disabled,
   GREATEST(e.created_at,$3::timestamptz) AS starts,$4::timestamptz AS cutoff
 FROM enterprises e WHERE e.owner_id=$1 AND EXISTS(` + enterpriseManagers + `)
), people AS (
 SELECT u.id,u.email,u.enterprise_role AS role FROM users u JOIN company c ON c.owner_id=u.enterprise_id
)`

const enterpriseReportCompany = enterpriseReportScope + `, logs AS (
 SELECT ul.id,ul.created_at,ul.user_id,ul.api_key_id,ul.group_id,COALESCE(NULLIF(TRIM(ul.requested_model),''),ul.model) AS model,ul.actual_cost,
   COALESCE(NULLIF(` + usageLogEffectivePlatformExpr + `,''),'unknown') AS platform,
   ul.input_tokens,ul.output_tokens,ul.cache_creation_tokens,ul.cache_read_tokens,
   ul.input_tokens::bigint+ul.output_tokens+ul.cache_creation_tokens+ul.cache_read_tokens AS tokens
 FROM company c JOIN people p ON true
 JOIN usage_logs ul ON ul.user_id=p.id AND ul.created_at>=c.starts AND ul.created_at<c.cutoff
 LEFT JOIN groups g ON g.id=ul.group_id LEFT JOIN accounts a ON a.id=ul.account_id
 WHERE (ul.user_id<>c.owner_id OR NOT c.personal_periods @> ul.created_at)
 AND ul.billing_type=0 AND ` + usageLogSuccessFilterUL + `
), selected AS (
 SELECT l.* FROM logs l JOIN people p ON p.id=l.user_id
 WHERE ($5::bigint=0 OR l.user_id=$5) AND ($6::text='' OR p.role=$6)
 AND ($7::text='' OR l.platform=$7) AND ($8::text='' OR l.model=$8)
 AND ($9::bigint=0 OR l.group_id=$9) AND ($10::bigint=0 OR l.api_key_id=$10)
)`

const enterpriseReportSummary = `, buckets AS (
 SELECT to_char(created_at,$11::text) AS bucket,model,platform,user_id,api_key_id,
  count(*) AS requests,COALESCE(sum(tokens),0) AS tokens,COALESCE(sum(actual_cost),0) AS cost,
  COALESCE(sum(input_tokens),0) AS input_tokens,COALESCE(sum(output_tokens),0) AS output_tokens,
  COALESCE(sum(cache_creation_tokens),0) AS cache_creation_tokens,COALESCE(sum(cache_read_tokens),0) AS cache_read_tokens
 FROM selected
 GROUP BY GROUPING SETS ((), (to_char(created_at,$11::text)), (model), (platform), (user_id), (api_key_id))
), stats AS (
 SELECT *,jsonb_build_object('requests',requests,'tokens',tokens,'cost',cost,'total_tokens',tokens,'actual_cost',cost,
 'input_tokens',input_tokens,'output_tokens',output_tokens,'cache_creation_tokens',cache_creation_tokens,
 'cache_read_tokens',cache_read_tokens) AS totals FROM buckets
), keys AS (
 SELECT k.id,k.name,CASE WHEN k.deleted_at IS NULL THEN k.status ELSE 'disabled' END AS status,
 COALESCE(g.platform,'unknown') AS platform FROM api_keys k JOIN people p ON p.id=k.user_id
 LEFT JOIN groups g ON g.id=k.group_id
 WHERE k.user_id=$5 AND ($10=0 OR k.id=$10)
 AND ($9=0 OR k.group_id=$9 OR EXISTS (SELECT 1 FROM stats matched WHERE matched.api_key_id=k.id))
)
SELECT jsonb_build_object('name',c.name,'company_disabled',c.company_disabled,'owner_api_disabled',c.owner_api_disabled,
 'start',to_char($3::timestamptz,'YYYY-MM-DD'),'end',to_char(c.cutoff,'YYYY-MM-DD'),'cutoff',c.cutoff,
 'total',(SELECT totals FROM stats WHERE bucket IS NULL AND model IS NULL AND platform IS NULL AND user_id IS NULL AND api_key_id IS NULL),
 'trend',COALESCE((SELECT jsonb_agg(totals||jsonb_build_object('date',bucket) ORDER BY bucket) FROM stats WHERE bucket IS NOT NULL),'[]'),
 'models',COALESCE((SELECT jsonb_agg(totals||jsonb_build_object('model',model) ORDER BY cost DESC,model) FROM stats WHERE model IS NOT NULL),'[]'),
 'platforms',COALESCE((SELECT jsonb_agg(jsonb_build_object('platform',platform,'total_actual_cost',cost,'total_tokens',tokens,
 'total_requests',requests,'today_actual_cost',0) ORDER BY cost DESC,platform) FROM stats WHERE platform IS NOT NULL),'[]'),
 'members',COALESCE((SELECT jsonb_agg(totals||to_jsonb(p) ORDER BY s.cost DESC,p.id)
 FROM stats s JOIN people p ON p.id=s.user_id),'[]'),
 'keys',COALESCE((SELECT jsonb_agg(to_jsonb(k)||COALESCE(s.totals,jsonb_build_object('requests',0,'tokens',0,'cost',0))
 ORDER BY s.cost DESC NULLS LAST,k.id) FROM keys k LEFT JOIN stats s ON s.api_key_id=k.id
 WHERE s.api_key_id IS NOT NULL OR (k.status='active' AND $7='' AND $8='')),'[]'),
 'people',COALESCE((SELECT jsonb_agg(to_jsonb(p) ORDER BY CASE p.role WHEN 'owner' THEN 0 WHEN 'admin' THEN 1 ELSE 2 END,p.email,p.id) FROM people p),'[]'),
 'groups',COALESCE((SELECT jsonb_agg(jsonb_build_object('id',g.id,'name',g.name) ORDER BY g.name,g.id)
 FROM groups g WHERE g.id IN (SELECT group_id FROM logs)),'[]'),
 'modelNames',COALESCE((SELECT jsonb_agg(DISTINCT model ORDER BY model) FROM logs),'[]'),
 'platformNames',COALESCE((SELECT jsonb_agg(DISTINCT platform ORDER BY platform) FROM logs),'[]')
) FROM company c`

const enterpriseReportRecords = `, page AS (
 SELECT l.id,l.created_at AS time,l.user_id AS "userId",p.email,l.model,l.platform,
 COALESCE(k.name,'') AS "keyName",l.tokens,l.actual_cost AS cost
 FROM selected l JOIN people p ON p.id=l.user_id LEFT JOIN api_keys k ON k.id=l.api_key_id AND k.user_id=l.user_id
 ORDER BY l.created_at DESC,l.id DESC LIMIT $11 OFFSET $12
)
SELECT COALESCE((SELECT jsonb_agg(to_jsonb(page) ORDER BY time DESC,id DESC) FROM page),'[]') FROM company`

func (r *userRepository) EnterpriseUsage(ctx context.Context, actor service.EnterpriseIdentity, f service.EnterpriseReportFilter, records bool) (json.RawMessage, error) {
	args := []any{actor.CompanyID, actor.UserID, f.Start, f.Cutoff, f.Person, f.Role, f.Platform, f.Model, f.Group, f.Key}
	query := enterpriseReportCompany + enterpriseReportSummary
	if records {
		query = enterpriseReportCompany + enterpriseReportRecords
		args = append(args, f.Size, (f.Page-1)*f.Size)
	} else {
		grain := "day"
		if f.Hourly {
			grain = "hour"
		}
		args = append(args, dateFormatWhitelist[grain])
	}
	var report json.RawMessage
	err := r.enterpriseRead(ctx, &report, query, args...)
	return report, err
}

const enterpriseFinance = `, movements AS (
 SELECT r.id,r.used_at AS time,CASE WHEN o.payment_type='enterprise_bank' THEN 'transfer' WHEN o.id IS NOT NULL THEN 'topup'
 WHEN r.type='admin_balance' THEN 'adjustment' ELSE 'redeem' END AS kind,
 CASE WHEN r.type='balance' AND r.value<0 THEN NULL ELSE r.value END AS amount,
 o.pay_amount AS paid,COALESCE(o.provider_snapshot->>'currency','CNY') AS currency,
 o.bonus_amount AS bonus,o.fee_rate AS fee,CASE WHEN r.type='admin_balance' OR o.payment_type='enterprise_bank' THEN NULL ELSE COALESCE(o.operator_id,r.operator_id,c.owner_id) END AS operator,
 o.id AS order_id,o.status
 FROM company c JOIN redeem_codes r ON r.used_by=c.owner_id AND r.used_at>=c.starts AND r.used_at<c.cutoff
 LEFT JOIN payment_orders o ON o.user_id=c.owner_id AND o.recharge_code=r.code
 WHERE r.type IN ('balance','admin_balance') AND r.status='used' AND NOT c.personal_periods @> r.used_at
 UNION ALL
 SELECT ch.id,ch.created_at,'checkin',ch.amount,NULL,NULL,NULL,NULL,c.owner_id,NULL,NULL
 FROM company c JOIN checkin_records ch ON ch.user_id=c.owner_id AND ch.created_at>=c.starts AND ch.created_at<c.cutoff
 WHERE NOT c.personal_periods @> ch.created_at
 UNION ALL
 SELECT gr.id,gr.created_at,'gift',NULL,NULL,NULL,NULL,NULL,c.owner_id,NULL,NULL
 FROM company c JOIN user_provider_default_grants gr ON gr.user_id=c.owner_id AND gr.created_at>=c.starts AND gr.created_at<c.cutoff
 WHERE gr.grant_reason='first_bind' AND NOT c.personal_periods @> gr.created_at
 UNION ALL
 SELECT o.id,o.refund_at,'refund',
 CASE WHEN log.detail LIKE '{%' AND log.detail::jsonb->>'balanceDeducted' IS NOT NULL
 AND NOT EXISTS (SELECT 1 FROM payment_audit_logs failed WHERE failed.order_id=o.id::text AND failed.action LIKE 'REFUND_ROLLBACK_FAILED%')
 THEN -(log.detail::jsonb->>'balanceDeducted')::numeric END,
 NULL,COALESCE(o.provider_snapshot->>'currency','CNY'),NULL,NULL,COALESCE(o.operator_id,c.owner_id),o.id,o.status
 FROM company c JOIN payment_orders o ON o.user_id=c.owner_id AND o.refund_at>=c.starts AND o.refund_at<c.cutoff
 LEFT JOIN payment_audit_logs log ON log.order_id=o.id::text AND log.action='REFUND_SUCCESS'
 WHERE o.order_type='balance' AND o.status IN ('REFUNDED','PARTIALLY_REFUNDED') AND NOT c.personal_periods @> o.refund_at
 UNION ALL
 SELECT w.id,w.created_at,'siteTransfer',-w.amount,NULL,'CNY',NULL,NULL,c.owner_id,NULL,NULL
 FROM company c JOIN partner_wallet_entries w ON w.actor_id=c.owner_id
 WHERE w.kind='owner_transfer' AND w.created_at>=c.starts AND w.created_at<c.cutoff
 AND NOT c.personal_periods @> w.created_at
 UNION ALL
 SELECT u.id,u.created_at,'memberTransfer',m.transfer_amount,NULL,NULL,NULL,NULL,u.id,NULL,NULL
 FROM company c JOIN users u ON u.enterprise_id=c.owner_id AND u.created_at>=c.starts AND u.created_at<c.cutoff
 JOIN enterprise_members m ON m.user_id=u.id AND m.transfer_amount>0
 UNION ALL
 SELECT i.id,i.created_at,'invoiceCharge',-i.fee,NULL,'CNY',NULL,NULL,i.applicant_id,NULL,i.status
 FROM company c JOIN enterprise_invoices i ON i.company_id=c.owner_id AND i.created_at>=c.starts AND i.created_at<c.cutoff
 WHERE i.fee>0
 UNION ALL
 SELECT i.id,i.reviewed_at,'invoiceReturn',COALESCE(i.refunded_fee,i.fee),NULL,'CNY',NULL,NULL,i.applicant_id,NULL,i.status
 FROM company c JOIN enterprise_invoices i ON i.company_id=c.owner_id AND i.reviewed_at>=c.starts AND i.reviewed_at<c.cutoff
 WHERE (i.status='rejected' OR i.refunded_fee>0) AND COALESCE(i.refunded_fee,i.fee)>0
), totals AS (
 SELECT count(*) AS total,
        COALESCE(sum(amount) FILTER (WHERE amount>0 AND kind<>'invoiceReturn'),0) AS income,
        COALESCE(sum(-amount) FILTER (WHERE kind='refund'),0) AS refunds,
        COALESCE(sum(-amount) FILTER (WHERE kind IN ('invoiceCharge','invoiceReturn')),0) AS invoice_fees,
        count(*) FILTER (WHERE amount IS NULL) AS unknown
 FROM movements
), page AS (
 SELECT m.*,p.email FROM movements m LEFT JOIN people p ON p.id=m.operator
 ORDER BY time DESC,kind,id DESC LIMIT $5 OFFSET $6
)
SELECT jsonb_build_object('name',c.name,'company_disabled',c.company_disabled,'owner_api_disabled',c.owner_api_disabled,
 'balance',owner.balance,'frozen',owner.frozen_balance,'cutoff',c.cutoff,
 'cost',COALESCE((SELECT sum(ul.actual_cost) FROM people p JOIN usage_logs ul ON ul.user_id=p.id
 WHERE ul.created_at>=c.starts AND ul.created_at<c.cutoff AND ul.billing_type=0
 AND (ul.user_id<>c.owner_id OR NOT c.personal_periods @> ul.created_at) AND ` + usageLogSuccessFilterUL + `),0),
 'total',totals.total,'income',totals.income,'refunds',totals.refunds,
 'invoice_fees',totals.invoice_fees,'unknown',totals.unknown,
 'items',COALESCE((SELECT jsonb_agg(to_jsonb(page) ORDER BY time DESC,kind,id DESC) FROM page),'[]'))
 FROM company c JOIN users owner ON owner.id=c.owner_id CROSS JOIN totals`

func (r *userRepository) EnterpriseFinance(ctx context.Context, actor service.EnterpriseIdentity, f service.EnterpriseReportFilter) (json.RawMessage, error) {
	var report json.RawMessage
	err := r.enterpriseRead(ctx, &report, enterpriseReportScope+enterpriseFinance, actor.CompanyID, actor.UserID, f.Start, f.Cutoff, f.Size, (f.Page-1)*f.Size)
	return report, err
}
