package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// --- Plan Repository ---

type scheduledTestPlanRepository struct {
	db *sql.DB
}

func NewScheduledTestPlanRepository(db *sql.DB) service.ScheduledTestPlanRepository {
	return &scheduledTestPlanRepository{db: db}
}

func (r *scheduledTestPlanRepository) Create(ctx context.Context, plan *service.ScheduledTestPlan) (*service.ScheduledTestPlan, error) {
	row := r.db.QueryRowContext(ctx, `
		INSERT INTO scheduled_test_plans (account_id, model_id, cron_expression, enabled, max_results, auto_recover, next_run_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NOW(), NOW())
		RETURNING id, account_id, model_id, cron_expression, enabled, max_results, auto_recover, last_run_at, next_run_at, created_at, updated_at, plan_kind, batch_state
	`, plan.AccountID, plan.ModelID, plan.CronExpression, plan.Enabled, plan.MaxResults, plan.AutoRecover, plan.NextRunAt)
	return scanPlan(row)
}

func (r *scheduledTestPlanRepository) GetByID(ctx context.Context, id int64) (*service.ScheduledTestPlan, error) {
	if principal := adminaccess.StandardAccountPrincipal(ctx); principal != nil {
		row := r.db.QueryRowContext(ctx, `SELECT p.id,p.account_id,p.model_id,p.cron_expression,p.enabled,p.max_results,p.auto_recover,p.last_run_at,p.next_run_at,p.created_at,p.updated_at,p.plan_kind,p.batch_state,a.type,a.platform,ARRAY(SELECT ag.group_id FROM account_groups ag WHERE ag.account_id=a.id) FROM scheduled_test_plans p JOIN accounts a ON a.id=p.account_id AND a.deleted_at IS NULL WHERE p.id=$1 AND p.plan_kind IN ('single','whitelist_periodic')`, id)
		plan := &service.ScheduledTestPlan{}
		var resource adminaccess.Account
		var state []byte
		if err := row.Scan(&plan.ID, &plan.AccountID, &plan.ModelID, &plan.CronExpression, &plan.Enabled, &plan.MaxResults, &plan.AutoRecover, &plan.LastRunAt, &plan.NextRunAt, &plan.CreatedAt, &plan.UpdatedAt, &plan.Kind, &state, &resource.Type, &resource.Platform, pq.Array(&resource.GroupIDs)); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, service.ErrAccountNotFound
			}
			return nil, err
		}
		resource.ID = plan.AccountID
		if !principal.Policy.AllowsAccount(adminaccess.AccountFullPermission, resource) {
			return nil, service.ErrAccountNotFound
		}
		if err := decodePlanBatch(plan, state); err != nil {
			return nil, err
		}
		return plan, nil
	}

	row := r.db.QueryRowContext(ctx, `
		SELECT id, account_id, model_id, cron_expression, enabled, max_results, auto_recover, last_run_at, next_run_at, created_at, updated_at, plan_kind, batch_state
		FROM scheduled_test_plans WHERE id = $1 AND plan_kind<>'whitelist_manual' AND ($2=false OR plan_kind='single')
	`, id, service.SingleScheduledPlansOnly(ctx))
	return scanPlan(row)
}

func (r *scheduledTestPlanRepository) ListByAccountID(ctx context.Context, accountID int64) ([]*service.ScheduledTestPlan, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, account_id, model_id, cron_expression, enabled, max_results, auto_recover, last_run_at, next_run_at, created_at, updated_at, plan_kind, batch_state
		FROM scheduled_test_plans WHERE account_id = $1 AND plan_kind <> 'whitelist_manual' AND ($2 = false OR plan_kind='single')
		ORDER BY created_at DESC
	`, accountID, service.SingleScheduledPlansForRead(ctx))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanPlans(rows)
}

func (r *scheduledTestPlanRepository) ListDue(ctx context.Context, now time.Time) ([]*service.ScheduledTestPlan, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, account_id, model_id, cron_expression, enabled, max_results, auto_recover, last_run_at, next_run_at, created_at, updated_at, plan_kind, batch_state
		FROM scheduled_test_plans
		WHERE next_run_at <= $1 AND (enabled = true OR (plan_kind <> 'single' AND batch_state IS NOT NULL AND COALESCE((batch_state->>'cancelled')::boolean,false)))
		ORDER BY next_run_at ASC
	`, now)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanPlans(rows)
}

func (r *scheduledTestPlanRepository) Update(ctx context.Context, plan *service.ScheduledTestPlan) (*service.ScheduledTestPlan, error) {
	row := r.db.QueryRowContext(ctx, `
		UPDATE scheduled_test_plans
		SET model_id = $2, cron_expression = $3, enabled = $4, max_results = $5, auto_recover = $6, next_run_at = $7, updated_at = NOW()
		WHERE id = $1 AND plan_kind='single'
		RETURNING id, account_id, model_id, cron_expression, enabled, max_results, auto_recover, last_run_at, next_run_at, created_at, updated_at, plan_kind, batch_state
	`, plan.ID, plan.ModelID, plan.CronExpression, plan.Enabled, plan.MaxResults, plan.AutoRecover, plan.NextRunAt)
	return scanPlan(row)
}

func (r *scheduledTestPlanRepository) Delete(ctx context.Context, id int64) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM scheduled_test_plans WHERE id=$1 AND plan_kind='single'`, id)
	return err
}

// DeleteSingleOrFindBatch retains the one-statement single-plan delete while
// resolving the account that a batch control must lock first. Batch rows are
// never deleted by this statement; their cancellation belongs to the account
// transaction. An absent ordinary plan is still an idempotent success.
func (r *scheduledTestPlanRepository) DeleteSingleOrFindBatch(ctx context.Context, id int64) (*service.ScheduledTestPlan, error) {
	p := &service.ScheduledTestPlan{ID: id}
	err := r.db.QueryRowContext(ctx, `WITH removed AS (
		DELETE FROM scheduled_test_plans WHERE id=$1 AND plan_kind='single' RETURNING id
	) SELECT account_id,plan_kind FROM scheduled_test_plans
	WHERE id=$1 AND plan_kind<>'single' AND NOT EXISTS (SELECT 1 FROM removed)`, id).Scan(&p.AccountID, &p.Kind)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return p, nil
}

func (r *scheduledTestPlanRepository) UpdateAfterRun(ctx context.Context, id int64, lastRunAt time.Time, nextRunAt time.Time) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE scheduled_test_plans SET last_run_at = $2, next_run_at = $3, updated_at = NOW() WHERE id = $1 AND plan_kind='single'
	`, id, lastRunAt, nextRunAt)
	return err
}

// --- Result Repository ---

type scheduledTestResultRepository struct {
	db *sql.DB
}

func NewScheduledTestResultRepository(db *sql.DB) service.ScheduledTestResultRepository {
	return &scheduledTestResultRepository{db: db}
}

func (r *scheduledTestResultRepository) Create(ctx context.Context, result *service.ScheduledTestResult) (*service.ScheduledTestResult, error) {
	row := r.db.QueryRowContext(ctx, `
		INSERT INTO scheduled_test_results (plan_id, status, response_text, error_message, latency_ms, started_at, finished_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NOW())
		RETURNING id, plan_id, status, response_text, error_message, latency_ms, started_at, finished_at, created_at
	`, result.PlanID, result.Status, result.ResponseText, result.ErrorMessage, result.LatencyMs, result.StartedAt, result.FinishedAt)

	out := &service.ScheduledTestResult{}
	if err := row.Scan(
		&out.ID, &out.PlanID, &out.Status, &out.ResponseText, &out.ErrorMessage,
		&out.LatencyMs, &out.StartedAt, &out.FinishedAt, &out.CreatedAt,
	); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *scheduledTestResultRepository) ListByPlanID(ctx context.Context, planID int64, limit int) ([]*service.ScheduledTestResult, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, plan_id, status, response_text, error_message, latency_ms, started_at, finished_at, created_at, batch_details
		FROM scheduled_test_results r
		WHERE r.plan_id = $1
        AND (NOT $3 OR EXISTS (SELECT 1 FROM scheduled_test_plans p WHERE p.id=r.plan_id AND p.plan_kind<>'whitelist_manual' AND (NOT $4 OR p.plan_kind='single')))
        ORDER BY r.created_at DESC,r.id DESC
        LIMIT $2
    `, planID, limit, service.PublicScheduledResultsOnly(ctx), service.SingleScheduledPlansForRead(ctx))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var results []*service.ScheduledTestResult
	for rows.Next() {
		r := &service.ScheduledTestResult{}
		var details []byte
		if err := rows.Scan(
			&r.ID, &r.PlanID, &r.Status, &r.ResponseText, &r.ErrorMessage,
			&r.LatencyMs, &r.StartedAt, &r.FinishedAt, &r.CreatedAt, &details,
		); err != nil {
			return nil, err
		}
		if len(details) > 0 {
			if err := json.Unmarshal(details, &r.BatchDetails); err != nil {
				return nil, err
			}
			r.Batch = r.BatchDetails.View()
		}
		results = append(results, r)
	}
	return results, rows.Err()
}

func (r *scheduledTestResultRepository) PruneOldResults(ctx context.Context, planID int64, keepCount int) error {
	_, err := r.db.ExecContext(ctx, `
		DELETE FROM scheduled_test_results
		WHERE id IN (
			SELECT id FROM (
				SELECT id, ROW_NUMBER() OVER (PARTITION BY plan_id ORDER BY created_at DESC) AS rn
				FROM scheduled_test_results
				WHERE plan_id = $1
			) ranked
			WHERE rn > $2
		)
	`, planID, keepCount)
	return err
}

// --- scan helpers ---

type scannable interface {
	Scan(dest ...any) error
}

func scanPlan(row scannable) (*service.ScheduledTestPlan, error) {
	p := &service.ScheduledTestPlan{}
	var state []byte
	if err := row.Scan(
		&p.ID, &p.AccountID, &p.ModelID, &p.CronExpression, &p.Enabled, &p.MaxResults, &p.AutoRecover,
		&p.LastRunAt, &p.NextRunAt, &p.CreatedAt, &p.UpdatedAt, &p.Kind, &state,
	); err != nil {
		return nil, err
	}
	if err := decodePlanBatch(p, state); err != nil {
		return nil, err
	}
	return p, nil
}

func decodePlanBatch(p *service.ScheduledTestPlan, state []byte) error {
	if len(state) > 0 {
		if err := json.Unmarshal(state, &p.BatchState); err != nil {
			return err
		}
		p.Batch = p.BatchState.View()
	}
	return nil
}

func scanPlans(rows *sql.Rows) ([]*service.ScheduledTestPlan, error) {
	var plans []*service.ScheduledTestPlan
	for rows.Next() {
		p, err := scanPlan(rows)
		if err != nil {
			return nil, err
		}
		plans = append(plans, p)
	}
	return plans, rows.Err()
}

func (r *scheduledTestPlanRepository) AuthorizeStandardScheduledTarget(ctx context.Context, id int64, plan bool) error {
	principal := adminaccess.StandardAccountPrincipal(ctx)
	if principal == nil {
		return nil
	}
	query := `SELECT a.id,a.type,a.platform,ARRAY(SELECT ag.group_id FROM account_groups ag WHERE ag.account_id=a.id) FROM accounts a WHERE a.id=$1 AND a.deleted_at IS NULL`
	if plan {
		query = `SELECT a.id,a.type,a.platform,ARRAY(SELECT ag.group_id FROM account_groups ag WHERE ag.account_id=a.id) FROM scheduled_test_plans p JOIN accounts a ON a.id=p.account_id AND a.deleted_at IS NULL WHERE p.id=$1 AND p.plan_kind IN ('single','whitelist_periodic')`
	}
	var resource adminaccess.Account
	if err := r.db.QueryRowContext(ctx, query, id).Scan(&resource.ID, &resource.Type, &resource.Platform, pq.Array(&resource.GroupIDs)); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrAccountNotFound
		}
		return err
	}
	if !principal.Policy.AllowsAccount(adminaccess.AccountFullPermission, resource) {
		return service.ErrAccountNotFound
	}
	return nil
}
