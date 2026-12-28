package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

// Use the database session's configured site timezone and one statement time
// for the whole batch. Reading an expired period never writes a reset.
const (
	enterpriseDay           = `statement_timestamp()::date`
	enterpriseMonth         = `date_trunc('month',statement_timestamp())::date`
	enterpriseDailyUsed     = `CASE WHEN m.daily_start >= ` + enterpriseDay + ` THEN m.daily_used ELSE 0 END`
	enterpriseTotalUsed     = `CASE WHEN NOT m.monthly_reset OR m.total_start >= ` + enterpriseMonth + ` THEN m.total_used ELSE 0 END`
	enterpriseDailyExceeded = `(m.daily_limit IS NOT NULL AND (` + enterpriseDailyUsed + `) + m.held >= m.daily_limit)`
	enterpriseTotalExceeded = `(m.total_limit IS NOT NULL AND (` + enterpriseTotalUsed + `) + m.held >= m.total_limit)`
	enterpriseQuotaJSON     = `jsonb_build_object(
		'exceeded', ` + enterpriseDailyExceeded + ` OR ` + enterpriseTotalExceeded + `,
		'reset_at', CASE
			WHEN ` + enterpriseDailyExceeded + ` THEN date_trunc('day',statement_timestamp()) + interval '1 day'
			WHEN m.monthly_reset AND ` + enterpriseTotalExceeded + ` THEN date_trunc('month',statement_timestamp()) + interval '1 month'
		END)`
	enterpriseChargeCounters = `
			daily_used=CASE WHEN cost.amount=0 OR m.daily_limit IS NULL OR m.daily_start > ` + enterpriseDay + ` THEN m.daily_used
				ELSE (` + enterpriseDailyUsed + `)+cost.amount END,
			daily_start=CASE WHEN cost.amount>0 AND m.daily_limit IS NOT NULL THEN GREATEST(m.daily_start,` + enterpriseDay + `) ELSE m.daily_start END,
			total_used=CASE WHEN cost.amount=0 OR m.total_limit IS NULL OR (m.monthly_reset AND m.total_start > ` + enterpriseMonth + `) THEN m.total_used
				ELSE (` + enterpriseTotalUsed + `)+cost.amount END,
			total_start=CASE WHEN cost.amount>0 AND m.total_limit IS NOT NULL AND m.monthly_reset THEN GREATEST(m.total_start,` + enterpriseMonth + `) ELSE m.total_start END`
)

func (r *userRepository) EnterpriseQuota(ctx context.Context, memberID int64) (service.EnterpriseQuotaState, error) {
	var state service.EnterpriseQuotaState
	err := r.enterpriseRead(ctx, &state, `SELECT `+enterpriseQuotaJSON+` FROM enterprise_members m WHERE m.user_id=$1`, memberID)
	return state, err
}

const enterpriseSpendingJSON = `jsonb_build_object(
		'daily_limit',m.daily_limit,'total_limit',m.total_limit,
		'daily_used',` + enterpriseDailyUsed + `,'total_used',` + enterpriseTotalUsed + `,'held',m.held)`

func (r *userRepository) EnterpriseSpending(ctx context.Context, memberID int64) (*service.EnterpriseSpending, error) {
	var spending service.EnterpriseSpending
	err := r.enterpriseRead(ctx, &spending, `SELECT `+enterpriseSpendingJSON+`
		FROM enterprise_members m WHERE m.user_id=$1`, memberID)
	return &spending, err
}

// Authentication can cache quota_used until a key reaches its limit. Read
// the current key counters here, alongside the member's counters, for /v1/usage.
func (r *userRepository) EnterpriseKeyUsage(ctx context.Context, memberID, keyID int64) (*service.EnterpriseKeyUsage, error) {
	exec, err := r.userProfileIdentitySQL(ctx)
	if err != nil {
		return nil, err
	}
	var spending []byte
	var usage service.EnterpriseKeyUsage
	windows := &usage.Windows
	err = scanSingleRow(ctx, exec, `SELECT `+enterpriseSpendingJSON+`, k.quota, `+apiKeyUsageColumns+`
		FROM enterprise_members m JOIN api_keys k ON k.user_id=m.user_id
		WHERE m.user_id=$1 AND k.id=$2 AND k.deleted_at IS NULL`, []any{memberID, keyID},
		&spending, &usage.Quota, &windows.QuotaUsed, &windows.Usage5h, &windows.Usage1d,
		&windows.Usage7d, &windows.Window5hStart, &windows.Window1dStart, &windows.Window7dStart)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(spending, &usage.Spending); err != nil {
		return nil, err
	}
	return &usage, nil
}

// The employee update depends on the wallet RETURNING row. The usual
// sufficient-balance retry can therefore never count a declined attempt.
// Only pre-filtered, deduplicated charges enter the per-member arrays.
func deductEnterpriseBalance(ctx context.Context, tx *sql.Tx, payerID int64, amount decimal.Decimal, members map[int64]*usageBillingAmountGroup, requireFunds bool) (decimal.Decimal, []int64, *service.EnterpriseChargeAlert, error) {
	ids := make([]int64, 0, len(members))
	costs := make([]string, 0, len(members))
	for id, member := range members {
		if id != payerID {
			ids = append(ids, id)
			costs = append(costs, member.sum.String())
		}
	}
	const query = `WITH costs AS (
		SELECT cost.user_id, cost.amount, actor.balance_notify_enabled, actor.balance_notify_threshold
		FROM unnest($4::bigint[], $5::numeric[]) AS cost(user_id, amount)
		JOIN users actor ON actor.id=cost.user_id AND actor.enterprise_id=$2
	), paid AS (
		UPDATE users SET balance=balance-$1, updated_at=NOW()
		WHERE id=$2 AND deleted_at IS NULL AND (NOT $3::boolean OR balance >= $1)
		  AND (SELECT count(*) FROM costs)=cardinality($4::bigint[])
		RETURNING id, balance, frozen_balance, balance_notify_threshold, balance_notify_threshold_type, total_recharged
	), charged AS (
		UPDATE enterprise_members m SET ` + enterpriseChargeCounters + `
		FROM paid CROSS JOIN costs cost
		WHERE m.user_id=cost.user_id AND (m.daily_limit IS NOT NULL OR m.total_limit IS NOT NULL)
		RETURNING m.user_id, ` + enterpriseDailyExceeded + ` OR ` + enterpriseTotalExceeded + ` AS exceeded, ` + memberAlertSQL + ` AS alert
	)
	SELECT paid.balance, ARRAY(SELECT user_id FROM charged WHERE exceeded),
 paid.frozen_balance,paid.balance_notify_threshold,paid.balance_notify_threshold_type,paid.total_recharged,
 (SELECT jsonb_agg(alert) FROM charged WHERE alert IS NOT NULL) FROM paid`
	var balance decimal.Decimal
	var exhausted pq.Int64Array
	var wallet enterpriseAlertWallet
	err := tx.QueryRowContext(ctx, query, amount, payerID, requireFunds, pq.Array(ids), pq.Array(costs)).Scan(&balance, &exhausted, &wallet.frozen, &wallet.threshold, &wallet.kind, &wallet.recharged, &wallet.members)
	if errors.Is(err, sql.ErrNoRows) && !requireFunds {
		return decimal.Zero, nil, nil, service.ErrUserNotFound
	}
	if err != nil {
		return decimal.Zero, nil, nil, err
	}
	return balance, exhausted, wallet.alert(payerID, balance.InexactFloat64(), amount.InexactFloat64()), nil
}

// The wallet update must precede the member update, as it does in ordinary
// billing. A failed guard rolls back the entire task transaction, including
// the wallet change and the dedup entry. Neither amount comes from a cache.
func reserveEnterpriseMedia(ctx context.Context, tx *sql.Tx, cmd *service.BatchImageBalanceHoldCommand) (*service.BatchImageBalanceHoldResult, error) {
	const query = `WITH wallet AS (
		UPDATE users SET balance=balance-$1, frozen_balance=frozen_balance+$1, updated_at=NOW()
		WHERE id=$2 AND deleted_at IS NULL AND enterprise_role='owner' AND balance >= $1
		  AND EXISTS (SELECT 1 FROM users u WHERE u.id=$3 AND u.enterprise_id=$2 AND u.deleted_at IS NULL AND u.status='active')
		RETURNING balance, frozen_balance
	), reserved AS (
		UPDATE enterprise_members m SET held=m.held+$1
		FROM wallet WHERE m.user_id=$3
		  AND (m.daily_limit IS NULL OR (m.daily_limit>0 AND (` + enterpriseDailyUsed + `)+m.held+$1 <= m.daily_limit))
		  AND (m.total_limit IS NULL OR (m.total_limit>0 AND (` + enterpriseTotalUsed + `)+m.held+$1 <= m.total_limit))
		RETURNING ` + enterpriseDailyExceeded + ` OR ` + enterpriseTotalExceeded + ` AS exceeded
	)
	SELECT balance,frozen_balance,(SELECT exceeded FROM reserved) FROM wallet`
	var balance, frozen float64
	var exceeded sql.NullBool
	err := tx.QueryRowContext(ctx, query, cmd.HoldAmount, cmd.PayerID, cmd.UserID).Scan(&balance, &frozen, &exceeded)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrEnterpriseBalanceInsufficient
	}
	if err != nil {
		return nil, err
	}
	if !exceeded.Valid {
		return nil, service.ErrEnterpriseQuotaExceeded
	}
	return &service.BatchImageBalanceHoldResult{NewBalance: &balance, FrozenBalance: &frozen, QuotaExceeded: exceeded.Bool}, nil
}

// A refund only frees the reservation. A successful task records its actual
// cost in the current spending windows, even if it started before midnight.
func settleEnterpriseMedia(ctx context.Context, tx *sql.Tx, cmd *service.BatchImageBalanceHoldCommand, hold, actual any) (*service.BatchImageBalanceHoldResult, error) {
	const query = `WITH wallet AS (
		UPDATE users SET balance=balance+$1-$2, frozen_balance=frozen_balance-$1, updated_at=NOW()
		WHERE id=$3 AND frozen_balance >= $1 AND $2::numeric BETWEEN 0 AND $1::numeric
		  AND (deleted_at IS NULL OR $2::numeric=0)
		RETURNING balance, frozen_balance, balance_notify_threshold, balance_notify_threshold_type, total_recharged
	), settled AS (
		UPDATE enterprise_members m SET held=m.held-$1, ` + enterpriseChargeCounters + `
		FROM wallet CROSS JOIN (SELECT $2::numeric AS amount, balance_notify_enabled, balance_notify_threshold FROM users WHERE id=$4) cost
		WHERE m.user_id=$4 AND m.held >= $1
		RETURNING m.user_id, ` + memberAlertSQL + ` AS alert
	)
	SELECT balance,frozen_balance,EXISTS(SELECT 1 FROM settled),balance_notify_threshold,balance_notify_threshold_type,total_recharged,
 (SELECT jsonb_agg(alert) FROM settled WHERE alert IS NOT NULL), $2::numeric FROM wallet`
	var balance, frozen float64
	var settled bool
	var wallet enterpriseAlertWallet
	var cost float64
	err := tx.QueryRowContext(ctx, query, hold, actual, cmd.PayerID, cmd.UserID).Scan(&balance, &frozen, &settled, &wallet.threshold, &wallet.kind, &wallet.recharged, &wallet.members, &cost)
	if err != nil {
		return nil, err
	}
	if !settled {
		return nil, errors.New("enterprise member reservation is missing")
	}
	wallet.frozen = frozen
	return &service.BatchImageBalanceHoldResult{NewBalance: &balance, FrozenBalance: &frozen, EnterpriseAlert: wallet.alert(cmd.PayerID, balance, cost)}, nil
}
