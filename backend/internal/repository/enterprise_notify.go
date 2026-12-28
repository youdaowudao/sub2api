package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// Evaluate each spending window against the amount just applied to this
// member. A reservation alone must not trigger mail or hide a crossing.
const memberAlertSQL = `CASE WHEN cost.balance_notify_enabled AND cost.balance_notify_threshold > 0 AND (
 (m.daily_limit > 0 AND m.daily_limit-m.daily_used < cost.balance_notify_threshold
  AND m.daily_limit-m.daily_used+cost.amount >= cost.balance_notify_threshold)
 OR (m.total_limit > 0 AND m.total_limit-m.total_used < cost.balance_notify_threshold
  AND m.total_limit-m.total_used+cost.amount >= cost.balance_notify_threshold))
 THEN jsonb_build_object('id',m.user_id,'threshold',cost.balance_notify_threshold,
 'daily_limit',m.daily_limit,'daily_used',m.daily_used,'total_limit',m.total_limit,'total_used',m.total_used,
 'monthly',m.monthly_reset) END`

type enterpriseAlertWallet struct {
	frozen, recharged float64
	threshold         sql.NullFloat64
	kind              string
	members           []byte
}

func (w enterpriseAlertWallet) alert(company int64, balance, cost float64) *service.EnterpriseChargeAlert {
	if company == 0 || cost <= 0 {
		return nil
	}
	alert := service.NewEnterpriseChargeAlert(company, balance, w.frozen, cost, w.threshold.Float64, w.kind, w.recharged)
	if len(w.members) > 0 {
		if err := json.Unmarshal(w.members, &alert.Members); err != nil {
			slog.Warn("invalid enterprise alert data", "company_id", company)
		}
	}
	if !alert.Company && len(alert.Members) == 0 {
		return nil
	}
	return &alert
}

// Resolve current roles and the site switch only for a committed crossing.
// In particular an administrator who was demoted after the charge cannot
// receive company funds information as a member.
func (r *userRepository) EnterpriseAlertRecipients(ctx context.Context, company int64, managers bool, members []int64) ([]service.EnterpriseAlertRecipient, error) {
	rows, err := r.sql.QueryContext(ctx, `
 SELECT u.id,u.email,u.enterprise_role,CASE WHEN u.id=$1 THEN u.balance_notify_extra_emails ELSE '[]' END
 FROM users u WHERE u.enterprise_id=$1 AND u.deleted_at IS NULL AND u.status='active'
 AND EXISTS (SELECT 1 FROM settings WHERE key=$4 AND value='true')
 AND (($2 AND (u.enterprise_role='admin' OR (u.id=$1 AND u.balance_notify_enabled)))
 OR (u.id=ANY($3::bigint[]) AND u.id<>$1 AND u.balance_notify_enabled))
 ORDER BY (u.id=$1) DESC,u.id`, company, managers, pq.Array(members), service.SettingKeyBalanceLowNotifyEnabled)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var recipients []service.EnterpriseAlertRecipient
	for rows.Next() {
		var recipient service.EnterpriseAlertRecipient
		var extra string
		if err := rows.Scan(&recipient.ID, &recipient.Email, &recipient.Role, &extra); err != nil {
			return nil, err
		}
		if recipient.ID == company {
			recipient.Extra = service.ParseNotifyEmails(extra)
		}
		recipients = append(recipients, recipient)
	}
	return recipients, rows.Err()
}
