package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

const whitelistPlanColumns = "id,account_id,model_id,cron_expression,enabled,max_results,auto_recover,last_run_at,next_run_at,created_at,updated_at,plan_kind,batch_state"

func lockWhitelistAccount(ctx context.Context, tx *sql.Tx, id int64) (*service.Account, error) {
	a := &service.Account{ID: id}
	var credentials, extra []byte
	var proxyID, parentID, pID sql.NullInt64
	var p service.Proxy
	var protocol, host, username, password, pStatus sql.NullString
	var port sql.NullInt64
	projection := ""
	dest := []any{&a.Platform, &a.Type, &credentials, &extra, &proxyID, &parentID, &a.Status, &pID, &protocol, &host, &port, &username, &password, &pStatus}
	if adminaccess.StandardAccountPrincipal(ctx) != nil {
		projection = ", ARRAY(SELECT ag.group_id FROM account_groups ag WHERE ag.account_id=a.id)"
		dest = append(dest, pq.Array(&a.GroupIDs))
	}
	err := tx.QueryRowContext(ctx, `
		SELECT a.platform,a.type,a.credentials,a.extra,a.proxy_id,a.parent_account_id,a.status,
		       p.id,p.protocol,p.host,p.port,p.username,p.password,p.status`+projection+`
		FROM accounts a LEFT JOIN proxies p ON p.id=a.proxy_id AND p.deleted_at IS NULL
		WHERE a.id=$1 AND a.deleted_at IS NULL FOR UPDATE OF a
	`, id).Scan(dest...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrAccountNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := service.StandardAccountAccess(ctx, a); err != nil {
		return nil, err
	}
	if len(credentials) > 0 {
		if err = json.Unmarshal(credentials, &a.Credentials); err != nil {
			return nil, err
		}
	}
	if len(extra) > 0 {
		if err = json.Unmarshal(extra, &a.Extra); err != nil {
			return nil, err
		}
	}
	if a.Extra == nil {
		a.Extra = map[string]any{}
	}
	if proxyID.Valid {
		a.ProxyID = &proxyID.Int64
	}
	if parentID.Valid {
		a.ParentAccountID = &parentID.Int64
	}
	if pID.Valid {
		p.ID = pID.Int64
		p.Protocol = protocol.String
		p.Host = host.String
		p.Port = int(port.Int64)
		p.Username = username.String
		p.Password = password.String
		p.Status = pStatus.String
		a.Proxy = &p
	}
	return a, nil
}
func whitelistPlansLocked(ctx context.Context, tx *sql.Tx, accountID int64) ([]*service.ScheduledTestPlan, error) {
	rows, err := tx.QueryContext(ctx, "SELECT "+whitelistPlanColumns+" FROM scheduled_test_plans WHERE account_id=$1 AND plan_kind<>'single' ORDER BY id FOR UPDATE", accountID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanPlans(rows)
}
func writeWhitelistState(ctx context.Context, tx *sql.Tx, accountID int64, state service.ScheduledWhitelistState, changed bool) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE accounts SET extra=jsonb_set(COALESCE(extra,'{}'::jsonb),'{scheduled_whitelist_test}',$2::jsonb,true),updated_at=NOW() WHERE id=$1 AND deleted_at IS NULL`, accountID, string(raw))
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return service.ErrAccountNotFound
	}
	if changed {
		err = enqueueSchedulerOutbox(ctx, tx, service.SchedulerOutboxEventAccountChanged, &accountID, nil, nil)
	}
	return err
}
func (r *scheduledTestPlanRepository) CreateWhitelistPlan(ctx context.Context, input *service.ScheduledTestPlan) (*service.ScheduledTestPlan, error) {
	p, _, err := r.createWhitelistPlan(ctx, input, service.ManualWhitelistStartOptions{}, time.Time{})
	return p, err
}

func (r *scheduledTestPlanRepository) CreateAndClaimManualWhitelistRun(ctx context.Context, input *service.ScheduledTestPlan, options service.ManualWhitelistStartOptions, deadline time.Time) (*service.ScheduledTestPlan, bool, error) {
	if input.Kind != service.ScheduledTestWhitelistManual || options.Concurrency < 1 {
		return nil, false, infraerrors.BadRequest("INVALID_MANUAL_TEST", "无效的手动测试参数")
	}
	return r.createWhitelistPlan(ctx, input, options, deadline)
}

func (r *scheduledTestPlanRepository) createWhitelistPlan(ctx context.Context, input *service.ScheduledTestPlan, options service.ManualWhitelistStartOptions, deadline time.Time) (*service.ScheduledTestPlan, bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	a, err := lockWhitelistAccount(ctx, tx, input.AccountID)
	if err != nil {
		return nil, false, err
	}
	plans, err := whitelistPlansLocked(ctx, tx, input.AccountID)
	if err != nil {
		return nil, false, err
	}
	var existing *service.ScheduledTestPlan
	for _, p := range plans {
		if p.Kind == input.Kind {
			existing = p
		}
		if input.Kind == service.ScheduledTestWhitelistManual && p.BatchState != nil {
			if p.Kind == input.Kind {
				return p, false, nil
			}
			return nil, false, infraerrors.Conflict("WHITELIST_TEST_BUSY", "该账号已有批量检测，完成后可再次开始")
		}
	}
	if !options.Draft && len(service.WhitelistTextTestModels(a)) == 0 {
		return nil, false, infraerrors.BadRequest("WHITELIST_TEST_NO_MODELS", "请先保存至少一个可测文本白名单模型")
	}
	if options.Concurrency > 0 && time.Until(deadline) < time.Minute {
		return nil, false, infraerrors.New(503, "WHITELIST_START_TIMEOUT", "启动预算已不足，本次未启动，请重试")
	}
	state := a.ScheduledWhitelistState()
	initializeScope := state.ScopeRevision == ""
	if initializeScope {
		if options.RetryRunID != "" {
			return nil, false, service.ErrWhitelistTestStale
		}
		state.ScopeRevision = service.NewWhitelistTestToken()
	}
	var batchRaw any
	if input.Kind == service.ScheduledTestWhitelistManual {
		var source *service.WhitelistBatchState
		if options.RetryRunID != "" {
			if existing == nil {
				return nil, false, service.ErrWhitelistTestStale
			}
			var raw []byte
			if e := tx.QueryRowContext(ctx, `SELECT batch_details FROM scheduled_test_results WHERE plan_id=$1 ORDER BY created_at DESC,id DESC LIMIT 1`, existing.ID).Scan(&raw); e != nil {
				if errors.Is(e, sql.ErrNoRows) {
					return nil, false, service.ErrWhitelistTestStale
				}
				return nil, false, e
			}
			if json.Unmarshal(raw, &source) != nil || source == nil || source.RunID != options.RetryRunID || source.IsDraft() != options.Draft {
				return nil, false, service.ErrWhitelistTestStale
			}
		}
		b := &service.WhitelistBatchState{RunID: service.NewWhitelistTestToken(), ScopeRevision: state.ScopeRevision, ConnectionProof: service.WhitelistConnectionProof(a), StartedAt: time.Now()}
		if options.Draft {
			b.ScopeRevision = service.DraftWhitelistScopeRevision(state.ScopeRevision)
			models := options.Models
			if source != nil {
				models = make([]service.ManualWhitelistModelInput, 0, len(source.Models))
				for _, row := range source.Models {
					models = append(models, service.ManualWhitelistModelInput{Model: row.Model, PreviewProtocol: row.PreviewProtocol})
				}
			}
			b.Models = service.DraftWhitelistBatchModels(ctx, a, models)
			if source == nil && !slices.ContainsFunc(b.Models, func(row service.WhitelistModelResult) bool { return row.Status == "pending" }) {
				return nil, false, service.DraftWhitelistNoModelsError(b.Models)
			}
		} else {
			b.Models = service.WhitelistBatchModels(a)
		}
		if source != nil {
			if e := service.ContinueManualWhitelist(a, source, b); e != nil {
				return nil, false, e
			}
		}
		if options.Concurrency > 0 {
			b.Concurrency = options.Concurrency
			if len(b.ClaimAvailable(time.Now(), options.Concurrency)) == 0 {
				return nil, false, service.ErrWhitelistTestStale
			}
			b.LeaseToken = service.NewWhitelistTestToken()
			lease := deadline.Add(time.Minute)
			b.LeaseUntil = &lease
			input.NextRunAt = &lease
		}
		raw, e := json.Marshal(b)
		if e != nil {
			return nil, false, e
		}
		batchRaw = string(raw)
	}
	if initializeScope {
		if err = writeWhitelistState(ctx, tx, a.ID, state, false); err != nil {
			return nil, false, err
		}
	}
	var row *sql.Row
	if existing != nil {
		if input.Kind != service.ScheduledTestWhitelistManual {
			return nil, false, infraerrors.Conflict("WHITELIST_TEST_PERIODIC_EXISTS", "该账号已有白名单定时测试计划")
		}
		row = tx.QueryRowContext(ctx, `UPDATE scheduled_test_plans SET enabled=true,next_run_at=$2,batch_state=$3::jsonb,updated_at=NOW() WHERE id=$1 RETURNING `+whitelistPlanColumns, existing.ID, input.NextRunAt, batchRaw)
	} else {
		row = tx.QueryRowContext(ctx, `INSERT INTO scheduled_test_plans(account_id,model_id,cron_expression,enabled,max_results,auto_recover,next_run_at,plan_kind,batch_state) VALUES($1,'',$2,$3,$4,false,$5,$6,$7::jsonb) RETURNING `+whitelistPlanColumns, input.AccountID, input.CronExpression, input.Enabled, input.MaxResults, input.NextRunAt, input.Kind, batchRaw)
	}
	out, err := scanPlan(row)
	if err != nil {
		return nil, false, err
	}
	if err = tx.Commit(); err != nil {
		return nil, false, err
	}
	return out, options.Concurrency > 0, nil
}
func (r *scheduledTestPlanRepository) GetManualWhitelistPlan(ctx context.Context, id int64) (*service.ScheduledTestPlan, error) {
	if adminaccess.StandardAccountPrincipal(ctx) != nil {
		args := []any{id}
		scope := standardAccountScopeSQL(ctx, "a", &args)
		// Anchor on the scoped account so no plan and no access remain distinct
		// without an extra lookup. ID zero is the absent-plan sentinel only.
		plan, err := scanPlan(r.db.QueryRowContext(ctx, `SELECT
 COALESCE(p.id,0),a.id,COALESCE(p.model_id,''),COALESCE(p.cron_expression,''),COALESCE(p.enabled,false),
 COALESCE(p.max_results,0),COALESCE(p.auto_recover,false),p.last_run_at,p.next_run_at,
 COALESCE(p.created_at,a.created_at),COALESCE(p.updated_at,a.updated_at),COALESCE(p.plan_kind,'whitelist_manual'),p.batch_state
 FROM accounts a LEFT JOIN scheduled_test_plans p ON p.account_id=a.id AND p.plan_kind='whitelist_manual'
 WHERE a.id=$1 AND a.deleted_at IS NULL AND `+scope, args...))
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrAccountNotFound
		}
		if err == nil && plan.ID == 0 {
			return nil, sql.ErrNoRows
		}
		return plan, err
	}
	return scanPlan(r.db.QueryRowContext(ctx, "SELECT "+whitelistPlanColumns+" FROM scheduled_test_plans WHERE account_id=$1 AND plan_kind='whitelist_manual'", id))
}
func (r *scheduledTestPlanRepository) ControlWhitelistPlan(ctx context.Context, input *service.ScheduledTestPlan, remove bool) (*service.ScheduledTestPlan, bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	a, err := lockWhitelistAccount(ctx, tx, input.AccountID)
	if err != nil {
		return nil, false, err
	}
	plans, err := whitelistPlansLocked(ctx, tx, input.AccountID)
	if err != nil {
		return nil, false, err
	}
	var p *service.ScheduledTestPlan
	for _, candidate := range plans {
		if candidate.ID == input.ID || (input.ID == 0 && input.Kind == service.ScheduledTestWhitelistManual && candidate.Kind == input.Kind) {
			p = candidate
		}
	}
	if p == nil || p.Kind != input.Kind {
		return nil, false, service.ErrAccountNotFound
	}
	if input.Kind == service.ScheduledTestWhitelistManual {
		if p.BatchState == nil || input.BatchState == nil || p.BatchState.RunID != input.BatchState.RunID {
			return nil, false, service.ErrWhitelistTestStale
		}
		input.CronExpression = p.CronExpression
		input.MaxResults = p.MaxResults
	}
	if remove {
		input.CronExpression = p.CronExpression
		input.MaxResults = p.MaxResults
	}
	if input.Enabled && len(service.WhitelistTextTestModels(a)) == 0 {
		return nil, false, infraerrors.BadRequest("WHITELIST_TEST_NO_MODELS", "请先保存至少一个可测文本白名单模型")
	}
	if p.BatchState != nil && p.BatchState.Remove && !remove {
		return nil, false, infraerrors.Conflict("WHITELIST_TEST_STOPPING", "原测试计划正在删除，请稍后重试")
	}
	if input.Enabled && p.BatchState != nil && p.BatchState.Cancelled {
		return nil, false, infraerrors.Conflict("WHITELIST_TEST_STOPPING", "原测试正在停止，请稍后重试")
	}
	changed := false
	if !input.Enabled || remove {
		state := a.ScheduledWhitelistState()
		for model, pause := range state.Paused {
			if pause.PlanID == p.ID {
				delete(state.Paused, model)
				changed = true
			}
		}
		if changed {
			if err = writeWhitelistState(ctx, tx, a.ID, state, true); err != nil {
				return nil, false, err
			}
		}
	}
	if remove && (p.BatchState == nil || (!service.HasWhitelistInFlight(p.BatchState) && !service.HasLiveWhitelistLease(p.BatchState, time.Now()))) {
		_, err = tx.ExecContext(ctx, "DELETE FROM scheduled_test_plans WHERE id=$1", p.ID)
		if err != nil {
			return nil, false, err
		}
		return p, changed, tx.Commit()
	}
	var raw any
	next := input.NextRunAt
	enabled := input.Enabled && !remove
	if p.BatchState != nil {
		b := p.BatchState
		if p.Kind == service.ScheduledTestWhitelistManual {
			b.RequestStop(service.WhitelistStopUserRequested)
		} else {
			b.Cancelled = true
		}
		b.Remove = remove
		if p.Kind == service.ScheduledTestWhitelistManual && !service.HasWhitelistInFlight(b) && !service.HasLiveWhitelistLease(b, time.Now()) {
			prune, e := finishWhitelistRoundLocked(ctx, tx, p, b)
			if e != nil {
				return nil, false, e
			}
			models := append([]string{}, service.WhitelistTextTestModels(a)...)
			p.CurrentWhitelistModels = &models
			if e = tx.Commit(); e != nil {
				return nil, false, e
			}
			if prune {
				if e = r.pruneWhitelistResults(ctx, p); e != nil {
					logger.LegacyPrintf("repository.scheduled_test", "manual stop committed; plan=%d result pruning failed: %v", p.ID, e)
				}
			}
			return p, changed, nil
		}
		v := time.Now()
		if b.LeaseUntil != nil && b.LeaseUntil.After(v) {
			v = *b.LeaseUntil
		}
		next = &v
		buf, e := json.Marshal(b)
		if e != nil {
			return nil, false, e
		}
		raw = string(buf)
	}
	out, err := scanPlan(tx.QueryRowContext(ctx, `UPDATE scheduled_test_plans SET cron_expression=$2,enabled=$3,max_results=$4,next_run_at=$5,batch_state=$6::jsonb,updated_at=NOW() WHERE id=$1 RETURNING `+whitelistPlanColumns, p.ID, input.CronExpression, enabled, input.MaxResults, next, raw))
	if err != nil {
		return nil, false, err
	}
	if err = tx.Commit(); err != nil {
		return nil, false, err
	}
	return out, changed, nil
}
func (r *scheduledTestPlanRepository) ClaimWhitelistStep(ctx context.Context, input *service.ScheduledTestPlan, now, deadline time.Time) (*service.ScheduledTestPlan, int, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, -1, err
	}
	defer func() { _ = tx.Rollback() }()
	a, err := lockWhitelistAccount(ctx, tx, input.AccountID)
	if err != nil {
		return nil, -1, err
	}
	plans, err := whitelistPlansLocked(ctx, tx, input.AccountID)
	if err != nil {
		return nil, -1, err
	}
	var p *service.ScheduledTestPlan
	for _, other := range plans {
		if other.ID == input.ID {
			p = other
		} else if other.BatchState != nil {
			return nil, -1, nil
		}
	}
	if p == nil || p.NextRunAt == nil || p.NextRunAt.After(now) {
		return nil, -1, nil
	}
	if p.Kind != input.Kind || p.IsConcurrentManualWhitelist() || ((input.BatchState == nil) != (p.BatchState == nil)) || (input.BatchState != nil && p.BatchState != nil && input.BatchState.RunID != p.BatchState.RunID) {
		return nil, -1, nil
	}
	b := p.BatchState
	if b == nil && !p.Enabled {
		return nil, -1, nil
	}
	if b != nil && b.LeaseUntil != nil && b.LeaseUntil.After(now) {
		return nil, -1, nil
	}
	if b == nil {
		b = &service.WhitelistBatchState{RunID: service.NewWhitelistTestToken(), ScopeRevision: a.ScheduledWhitelistState().ScopeRevision, ConnectionProof: service.WhitelistConnectionProof(a), StartedAt: now}
		b.Models = service.WhitelistBatchModels(a)
		if p.Kind == service.ScheduledTestWhitelistPeriodic {
			b.FreezePausePolicy(a, p.ID)
		}
	} else if b.InFlight != "" {
		for i := range b.Models {
			if b.Models[i].Model == b.InFlight {
				b.Record(i, service.WhitelistAttempt{Status: "unknown", FinishedAt: now})
				break
			}
		}
	}
	b.InFlight = ""
	b.LeaseToken = ""
	b.LeaseUntil = nil
	if reason := service.WhitelistConfigurationStopReason(a, b); reason != "" {
		if p.Kind == service.ScheduledTestWhitelistManual {
			b.RequestStop(reason)
		} else {
			b.Cancelled = true
		}
	}
	index, retry := b.Next(now)
	if b.Cancelled {
		index = -1
		retry = nil
	}
	// Terminal recovery, cancellation, or an empty saved universe needs no
	// lease-only write/second account read; the claim already owns both locks.
	if index < 0 && retry == nil {
		prune, e := finishWhitelistRoundLocked(ctx, tx, p, b)
		if e != nil {
			return nil, -1, e
		}
		if e = tx.Commit(); e != nil {
			return nil, -1, e
		}
		if prune {
			e = r.pruneWhitelistResults(ctx, p)
		}
		return p, -1, e
	}
	if index < 0 && retry != nil {
		raw, e := json.Marshal(b)
		if e != nil {
			return nil, -1, e
		}
		_, err = tx.ExecContext(ctx, `UPDATE scheduled_test_plans SET batch_state=$2::jsonb,next_run_at=$3 WHERE id=$1`, p.ID, string(raw), retry)
		if err != nil {
			return nil, -1, err
		}
		return nil, -1, tx.Commit()
	}
	b.LeaseToken = service.NewWhitelistTestToken()
	lease := deadline.Add(time.Minute)
	b.LeaseUntil = &lease
	if index >= 0 {
		b.InFlight = b.Models[index].Model
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return nil, -1, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE scheduled_test_plans SET batch_state=$2::jsonb,next_run_at=$3 WHERE id=$1`, p.ID, string(raw), lease)
	if err != nil {
		return nil, -1, err
	}
	if err = tx.Commit(); err != nil {
		return nil, -1, err
	}
	p.BatchState = b
	return p, index, nil
}

func lockWhitelistProxy(ctx context.Context, tx *sql.Tx, a *service.Account) error {
	if a.ProxyID == nil {
		return nil
	}
	p := &service.Proxy{ID: *a.ProxyID}
	var username, password sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT protocol,host,port,username,password,status FROM proxies WHERE id=$1 AND deleted_at IS NULL FOR SHARE NOWAIT`, p.ID).Scan(&p.Protocol, &p.Host, &p.Port, &username, &password, &p.Status)
	p.Username, p.Password = username.String, password.String
	if errors.Is(err, sql.ErrNoRows) {
		a.Proxy = nil
		return nil
	}
	if err != nil {
		return err
	}
	a.Proxy = p
	return nil
}
func recordWhitelistStep(b *service.WhitelistBatchState, index int, attempt service.WhitelistAttempt, allowNext bool) (int, time.Time, error) {
	if index < 0 || index >= len(b.Models) || b.InFlight != b.Models[index].Model {
		return -1, time.Time{}, fmt.Errorf("invalid active step")
	}
	if attempt.Status != "unstarted" {
		b.Record(index, attempt)
	} else {
		allowNext = false
	}
	b.InFlight = ""
	now := time.Now()
	next, retry := b.Next(now)
	if allowNext && next >= 0 && b.LeaseUntil != nil && b.LeaseUntil.After(now.Add(2*time.Minute)) {
		b.InFlight = b.Models[next].Model
		// Each claim gets its own token, even when reusing the worker lease. A
		// duplicate/late terminal for the preceding step cannot overwrite it.
		b.LeaseToken = service.NewWhitelistTestToken()
		return next, *b.LeaseUntil, nil
	}
	b.LeaseToken = ""
	b.LeaseUntil = nil
	if retry != nil {
		return -1, *retry, nil
	}
	return -1, now, nil
}

// whitelistStepUpdate persists a nonterminal step, atomically reserving the
// next target with a new token if there is enough time. When a stop won the
// race, preserve its deletion flag and clear the lease, without any action.
// The statement itself locks the plan and returns whether it was cancelled.
func whitelistStepUpdate(ctx context.Context, db sqlExecutor, input *service.ScheduledTestPlan, token, model string, b *service.WhitelistBatchState, index int, nextRun time.Time) (*service.ScheduledTestPlan, error) {
	raw, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	stopped := *b
	stopped.Models = append([]service.WhitelistModelResult(nil), b.Models...)
	stopped.Models[index].Action = ""
	stopped.Cancelled = true
	stopped.InFlight = ""
	stopped.LeaseToken = ""
	stopped.LeaseUntil = nil
	stopRaw, err := json.Marshal(&stopped)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `UPDATE scheduled_test_plans SET
		batch_state=CASE WHEN NOT enabled OR COALESCE((batch_state->>'cancelled')::boolean,false) THEN jsonb_set(jsonb_set($5::jsonb,'{remove}',COALESCE(batch_state->'remove','false'::jsonb),true),'{stop_reason}',COALESCE(batch_state->'stop_reason','""'::jsonb),true) ELSE $3::jsonb END,
		next_run_at=CASE WHEN NOT enabled OR COALESCE((batch_state->>'cancelled')::boolean,false) THEN NOW() ELSE $4 END
		WHERE id=$1 AND batch_state->>'lease_token'=$2 AND (batch_state->>'lease_until')::timestamptz>clock_timestamp()
		  AND batch_state->>'run_id'=$6 AND batch_state->>'in_flight'=$7
		RETURNING `+whitelistPlanColumns, input.ID, token, string(raw), nextRun, string(stopRaw), b.RunID, model)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		return nil, rows.Err()
	}
	out, err := scanPlan(rows)
	if err != nil {
		return nil, err
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	return out, nil
}

// freeze a stale or cancelled round before any further upstream request.
func stopWhitelistRound(b *service.WhitelistBatchState, remove bool) {
	b.Cancelled = true
	b.Remove = remove
	b.InFlight = ""
	b.InFlightModels = nil
	b.LeaseToken = ""
	b.LeaseUntil = nil
}

func whitelistRoundTerminal(b *service.WhitelistBatchState) bool {
	if service.HasWhitelistInFlight(b) {
		return false
	}
	if b.Cancelled {
		return true
	}
	next, retry := b.NextAvailable(time.Now())
	return next < 0 && retry == nil
}

// applyWhitelistIntent validates the live account and conditions, but does not
// persist anything yet. The caller must still own and validate the plan token
// before committing either the row.Action or account change.
func applyWhitelistIntent(a *service.Account, planID int64, b *service.WhitelistBatchState, index int, intent string) (service.ScheduledWhitelistState, bool) {
	state := a.ScheduledWhitelistState()
	row := &b.Models[index]
	prev, exists := state.Paused[row.Model]
	switch intent {
	case "restored":
		if exists && prev.PlanID == planID {
			delete(state.Paused, row.Model)
			row.Action = "restored"
			return state, true
		}
	case "paused":
		if !exists && service.WhitelistCanPauseModel(a, row.Model) {
			attempt := row.Attempts[len(row.Attempts)-1]
			state.Paused[row.Model] = service.WhitelistTestPause{PlanID: planID, RunID: b.RunID, At: attempt.FinishedAt, Reason: attempt.Error}
			row.Action = "paused"
			return state, true
		}
		if !service.WhitelistCanPauseModel(a, row.Model) {
			row.Action = "fallback_preserved"
		}
	}
	return state, false
}

func (r *scheduledTestPlanRepository) FinishWhitelistStep(ctx context.Context, input *service.ScheduledTestPlan, index int, attempt service.WhitelistAttempt, allowNext bool) (*service.ScheduledTestPlan, int, bool, error) {
	b := input.BatchState
	if b == nil || b.LeaseToken == "" || b.LeaseUntil == nil || !b.LeaseUntil.After(time.Now()) {
		return nil, -1, false, nil
	}
	token, model, claimUntil := b.LeaseToken, b.InFlight, *b.LeaseUntil
	if input.Kind == service.ScheduledTestWhitelistManual && attempt.StopReason != "" {
		b.RequestStop(attempt.StopReason)
		allowNext = false
	}
	next, nextRun, err := recordWhitelistStep(b, index, attempt, allowNext)
	if err != nil {
		return nil, -1, false, err
	}
	intent := ""
	if attempt.Status != "unstarted" && input.Kind == service.ScheduledTestWhitelistPeriodic {
		intent = b.PauseIntent(index)
	}
	if intent == "fallback_preserved" {
		b.Models[index].Action = intent // known backup; display only, no lock/read
	}
	mayAct := intent == "paused" || intent == "restored"
	terminal := whitelistRoundTerminal(b)
	if !mayAct && !terminal {
		out, err := whitelistStepUpdate(ctx, r.db, input, token, model, b, index, nextRun)
		if err != nil || out == nil {
			return nil, -1, false, err
		}
		if out.BatchState.Cancelled {
			next = -1 // the runner closes the cancelled history under the account lock
		}
		return out, next, false, nil
	}

	// Only a genuine possible state change or normal round completion needs
	// the account lock. Take it before the plan on every multi-row operation.
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, -1, false, err
	}
	defer func() { _ = tx.Rollback() }()
	a, err := lockWhitelistAccount(ctx, tx, input.AccountID)
	if err != nil {
		return nil, -1, false, err
	}
	if input.Kind == service.ScheduledTestWhitelistManual {
		if reason := service.WhitelistConfigurationStopReason(a, b); reason != "" {
			b.RequestStop(reason)
			terminal = true
		}
	}
	var state service.ScheduledWhitelistState
	changed := false
	if mayAct {
		if err = lockWhitelistProxy(ctx, tx, a); err != nil {
			return nil, -1, false, err
		}
		if a.ScheduledWhitelistState().ScopeRevision == b.ScopeRevision && service.WhitelistConnectionProof(a) == b.ConnectionProof && service.IsConcreteSavedWhitelistModel(a.Credentials, model) {
			state, changed = applyWhitelistIntent(a, input.ID, b, index, intent)
		} else {
			b.Models[index].Action = "stale"
			stopWhitelistRound(b, false)
			terminal = true
		}
	}
	if terminal {
		// The final terminal is included in the one result INSERT. Never write
		// a separate final batch_state and re-read account/plans afterward.
		plans, e := whitelistPlansLocked(ctx, tx, input.AccountID)
		if e != nil {
			return nil, -1, false, e
		}
		var current *service.ScheduledTestPlan
		for _, p := range plans {
			if p.ID == input.ID {
				current = p
				break
			}
		}
		if current == nil || current.BatchState == nil || current.BatchState.RunID != b.RunID || current.BatchState.LeaseToken != token || current.BatchState.InFlight != model || current.BatchState.LeaseUntil == nil || !current.BatchState.LeaseUntil.After(time.Now()) {
			return nil, -1, false, nil
		}
		if !current.Enabled || current.BatchState.Cancelled {
			stopWhitelistRound(b, current.BatchState.Remove)
			b.StopReason = current.BatchState.StopReason
			b.Models[index].Action = ""
			changed = false
		}
		if changed {
			if e = writeWhitelistState(ctx, tx, a.ID, state, true); e != nil {
				return nil, -1, false, e
			}
		}
		prune, e := finishWhitelistRoundLocked(ctx, tx, current, b)
		if e != nil {
			return nil, -1, false, e
		}
		if e = tx.Commit(); e != nil {
			return nil, -1, false, e
		}
		if prune {
			e = r.pruneWhitelistResults(ctx, current)
		}
		return current, -1, changed, e
	}

	// A non-final action uses the conditional UPDATE itself to lock and
	// validate the current step; no extra SELECT of the plan is necessary.
	out, err := whitelistStepUpdate(ctx, tx, input, token, model, b, index, nextRun)
	if err != nil || out == nil {
		return nil, -1, false, err
	}
	if !claimUntil.After(time.Now()) {
		return nil, -1, false, nil // rollback this action if waiting consumed its lease
	}
	if out.BatchState.Cancelled {
		// The account and target plan are already locked in this transaction.
		// Reuse them to close the cancelled round; never re-read them here.
		prune, e := finishWhitelistRoundLocked(ctx, tx, out, out.BatchState)
		if e != nil {
			return nil, -1, false, e
		}
		if e = tx.Commit(); e != nil {
			return nil, -1, false, e
		}
		if prune {
			e = r.pruneWhitelistResults(ctx, out)
		}
		return out, -1, false, e
	}
	if changed {
		if err = writeWhitelistState(ctx, tx, a.ID, state, true); err != nil {
			return nil, -1, false, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, -1, false, err
	}
	return out, next, changed, nil
}

// finishWhitelistRoundLocked is called only with the account and plan row(s)
// locked. The final result and next schedule are written atomically. Current
// cron/enabled always come from the locked plan, not the old worker snapshot.
func finishWhitelistRoundLocked(ctx context.Context, tx *sql.Tx, p *service.ScheduledTestPlan, b *service.WhitelistBatchState) (bool, error) {
	if b.Remove {
		if _, err := tx.ExecContext(ctx, "DELETE FROM scheduled_test_plans WHERE id=$1", p.ID); err != nil {
			return false, err
		}
		p.Enabled, p.BatchState, p.Batch = false, nil, nil
		return false, nil
	}
	b.InFlight = ""
	b.InFlightModels = nil
	b.LeaseToken = ""
	b.LeaseUntil = nil
	// PausePolicy is only needed while a round can still perform actions.
	b.PausePolicy = nil
	raw, err := json.Marshal(b)
	if err != nil {
		return false, err
	}
	status := "success"
	if b.Cancelled || len(b.Models) == 0 {
		status = "unknown"
	}
	eligible := 0
	for _, row := range b.Models {
		if row.Status != "skipped" {
			eligible++
		}
		if row.Status == "failure" && status == "success" {
			status = "failed"
		}
		if row.Status != "failure" && row.Status != "success" && row.Status != "skipped" {
			status = "unknown"
		}
	}
	if eligible == 0 {
		status = "unknown"
	}
	finished := time.Now()
	enabled := p.Enabled && p.Kind == service.ScheduledTestWhitelistPeriodic
	nextRun := finished
	if enabled {
		nextRun, err = service.ComputeScheduledTestNextRun(p.CronExpression, finished)
		if err != nil {
			return false, err
		}
	}
	result := &service.ScheduledTestResult{PlanID: p.ID, Status: status, LatencyMs: finished.Sub(b.StartedAt).Milliseconds(), StartedAt: b.StartedAt, FinishedAt: finished, BatchDetails: b, Batch: b.View()}
	if p.Kind == service.ScheduledTestWhitelistManual {
		err = tx.QueryRowContext(ctx, `INSERT INTO scheduled_test_results(plan_id,status,response_text,error_message,latency_ms,started_at,finished_at,batch_details) VALUES($1,$2,'','',$3,$4,$5,$6::jsonb) RETURNING id,created_at`, p.ID, status, result.LatencyMs, b.StartedAt, finished, string(raw)).Scan(&result.ID, &result.CreatedAt)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO scheduled_test_results(plan_id,status,response_text,error_message,latency_ms,started_at,finished_at,batch_details) VALUES($1,$2,'','',$3,$4,$5,$6::jsonb)`, p.ID, status, result.LatencyMs, b.StartedAt, finished, string(raw))
	}
	if err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE scheduled_test_plans SET enabled=$2,batch_state=NULL,last_run_at=$3,next_run_at=$4,updated_at=NOW() WHERE id=$1`, p.ID, enabled, finished, nextRun)
	if err != nil {
		return false, err
	}
	p.Enabled, p.BatchState, p.Batch = enabled, nil, nil
	p.LastRunAt, p.NextRunAt, p.UpdatedAt = &finished, &nextRun, finished
	p.CompletedResult = result
	return true, nil
}

func (r *scheduledTestPlanRepository) pruneWhitelistResults(ctx context.Context, p *service.ScheduledTestPlan) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM scheduled_test_results WHERE plan_id=$1 AND id NOT IN (SELECT id FROM scheduled_test_results WHERE plan_id=$1 ORDER BY created_at DESC,id DESC LIMIT $2)`, p.ID, p.MaxResults)
	return err
}

// A stop can arrive while a fast nonterminal update is waiting for the plan
// lock. Its returned cancelled state needs this fallback cleanup; normal final
// steps and terminal claims are already finalized with their existing locks.
func (r *scheduledTestPlanRepository) FinishWhitelistRound(ctx context.Context, input *service.ScheduledTestPlan, _ time.Time) error {
	if input == nil || input.BatchState == nil {
		return nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = lockWhitelistAccount(ctx, tx, input.AccountID); err != nil {
		return err
	}
	plans, err := whitelistPlansLocked(ctx, tx, input.AccountID)
	if err != nil {
		return err
	}
	var p *service.ScheduledTestPlan
	for _, other := range plans {
		if other.ID == input.ID {
			p = other
			break
		}
	}
	if p == nil || p.BatchState == nil || p.BatchState.RunID != input.BatchState.RunID {
		return nil
	}
	b := p.BatchState
	if service.HasWhitelistInFlight(b) || service.HasLiveWhitelistLease(b, time.Now()) || b.LeaseToken != input.BatchState.LeaseToken || !whitelistRoundTerminal(b) {
		return nil
	}
	prune, err := finishWhitelistRoundLocked(ctx, tx, p, b)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if prune {
		return r.pruneWhitelistResults(ctx, p)
	}
	return nil
}
func (r *scheduledTestPlanRepository) EnabledScheduleAccountIDs(ctx context.Context, ids []int64, restricted bool) (map[int64]bool, error) {
	return queryEnabledScheduleAccountIDs(ctx, r.db, ids, restricted)
}
