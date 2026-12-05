package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *scheduledTestPlanRepository) ClaimManualWhitelistWork(ctx context.Context, input *service.ScheduledTestPlan, now, deadline time.Time) (*service.ScheduledTestPlan, error) {
	if !input.IsConcurrentManualWhitelist() || time.Until(deadline) < time.Minute {
		return nil, nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	a, err := lockWhitelistAccount(ctx, tx, input.AccountID)
	if err != nil {
		return nil, err
	}
	plans, err := whitelistPlansLocked(ctx, tx, input.AccountID)
	if err != nil {
		return nil, err
	}
	var p *service.ScheduledTestPlan
	for _, other := range plans {
		if other.ID == input.ID {
			p = other
		} else if other.BatchState != nil {
			return nil, nil
		}
	}
	if p == nil || !p.IsConcurrentManualWhitelist() || p.BatchState.RunID != input.BatchState.RunID ||
		p.BatchState.Concurrency != input.BatchState.Concurrency || p.NextRunAt == nil || p.NextRunAt.After(now) ||
		service.HasLiveWhitelistLease(p.BatchState, time.Now()) || time.Until(deadline) < time.Minute {
		return nil, nil
	}
	b := p.BatchState
	for _, model := range service.ActiveWhitelistModels(b) {
		for i := range b.Models {
			if b.Models[i].Model == model {
				b.Record(i, service.WhitelistAttempt{Model: model, Status: "unknown", Error: "后台执行中断，未取得完整结果", FinishedAt: now})
				break
			}
		}
	}
	b.InFlight, b.InFlightModels, b.LeaseToken, b.LeaseUntil = "", nil, "", nil
	if reason := service.WhitelistConfigurationStopReason(a, b); reason != "" {
		b.RequestStop(reason)
	}
	if !p.Enabled && !b.Cancelled {
		b.RequestStop("") // old/inconsistent state does not prove an administrator stopped it
	}
	indexes := b.ClaimAvailable(now, b.Concurrency)
	if len(indexes) == 0 {
		_, retry := b.NextAvailable(now)
		if retry == nil {
			prune, e := finishWhitelistRoundLocked(ctx, tx, p, b)
			if e != nil {
				return nil, e
			}
			if e = tx.Commit(); e != nil {
				return nil, e
			}
			if prune {
				e = r.pruneWhitelistResults(ctx, p)
			}
			return p, e
		}
		raw, e := json.Marshal(b)
		if e != nil {
			return nil, e
		}
		if _, e = tx.ExecContext(ctx, `UPDATE scheduled_test_plans SET batch_state=$2::jsonb,next_run_at=$3,updated_at=NOW() WHERE id=$1`, p.ID, string(raw), retry); e != nil {
			return nil, e
		}
		return nil, tx.Commit()
	}
	b.LeaseToken = service.NewWhitelistTestToken()
	lease := deadline.Add(time.Minute)
	b.LeaseUntil = &lease
	raw, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE scheduled_test_plans SET batch_state=$2::jsonb,next_run_at=$3,updated_at=NOW() WHERE id=$1`, p.ID, string(raw), lease); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	p.NextRunAt, p.Batch = &lease, b.View()
	return p, nil
}

func manualNextRun(b *service.WhitelistBatchState, now time.Time) time.Time {
	if service.HasWhitelistInFlight(b) && b.LeaseUntil != nil {
		return *b.LeaseUntil
	}
	_, retry := b.NextAvailable(now)
	if retry != nil {
		return *retry
	}
	return now
}

func releaseIdleManualLease(b *service.WhitelistBatchState) {
	if !service.HasWhitelistInFlight(b) {
		b.LeaseToken, b.LeaseUntil = "", nil
	}
}

func (r *scheduledTestPlanRepository) FinishManualWhitelistProbe(ctx context.Context, input *service.ScheduledTestPlan, index int, attempt service.WhitelistAttempt, allowNext bool) (*service.ScheduledTestPlan, int, error) {
	if !input.IsConcurrentManualWhitelist() {
		return nil, -1, nil
	}
	b := input.BatchState
	if b.LeaseToken == "" || b.LeaseUntil == nil || !b.LeaseUntil.After(time.Now()) {
		return nil, -1, nil
	}
	if index < 0 || index >= len(b.Models) || !slices.Contains(b.InFlightModels, b.Models[index].Model) {
		return nil, -1, fmt.Errorf("invalid manual whitelist completion")
	}
	token, model := b.LeaseToken, b.Models[index].Model
	if attempt.StopReason != "" {
		b.RequestStop(attempt.StopReason)
	}
	if attempt.Status != "unstarted" {
		b.Record(index, attempt)
	} else {
		allowNext = false // keep the original pending/retry evidence unchanged
	}
	b.InFlightModels = slices.DeleteFunc(b.InFlightModels, func(value string) bool { return value == model })
	// B1 contains only this completion. B2 additionally reserves one replacement.
	b1 := *b
	b1.InFlightModels = slices.Clone(b.InFlightModels)
	b2 := b1
	b2.InFlightModels = slices.Clone(b1.InFlightModels)
	next := -1
	now := time.Now()
	if allowNext && b2.LeaseUntil.After(now.Add(2*time.Minute)) {
		if indexes := b2.ClaimAvailable(now, 1); len(indexes) == 1 {
			next = indexes[0]
		}
	}
	if !service.HasWhitelistInFlight(&b2) {
		i, retry := b2.NextAvailable(now)
		if b2.Cancelled || (i < 0 && retry == nil) {
			return r.finishManualProbeLocked(ctx, input, &b1, token, model)
		}
	}
	releaseIdleManualLease(&b1)
	releaseIdleManualLease(&b2)
	stopped := b1
	stopped.Cancelled = true
	raw, err := json.Marshal(&b2)
	if err != nil {
		return nil, -1, err
	}
	stopRaw, err := json.Marshal(&stopped)
	if err != nil {
		return nil, -1, err
	}
	stopNext := manualNextRun(&stopped, now)
	out, err := scanPlan(r.db.QueryRowContext(ctx, `UPDATE scheduled_test_plans SET
		batch_state=CASE WHEN NOT enabled OR COALESCE((batch_state->>'cancelled')::boolean,false)
		 THEN jsonb_set(jsonb_set($4::jsonb,'{remove}',COALESCE(batch_state->'remove','false'::jsonb),true),'{stop_reason}',COALESCE(batch_state->'stop_reason','""'::jsonb),true)
		 ELSE $3::jsonb END,
		next_run_at=CASE WHEN NOT enabled OR COALESCE((batch_state->>'cancelled')::boolean,false) THEN $5::timestamptz ELSE $6::timestamptz END,
		updated_at=NOW()
		WHERE id=$1 AND plan_kind='whitelist_manual' AND batch_state->>'lease_token'=$2
		 AND batch_state->>'run_id'=$7 AND batch_state->>'concurrency'=$8
		 AND (batch_state->>'lease_until')::timestamptz>clock_timestamp()
		 AND (batch_state->'in_flight_models') ? $9
		RETURNING `+whitelistPlanColumns, input.ID, token, string(raw), string(stopRaw), stopNext, manualNextRun(&b2, now), b.RunID, strconv.Itoa(b.Concurrency), model))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, -1, nil
	}
	if err != nil {
		return nil, -1, err
	}
	if out.BatchState.Cancelled {
		next = -1
		if !service.HasWhitelistInFlight(out.BatchState) {
			// The B1 stop race must close now, not wait for another minute scan.
			if err := r.FinishWhitelistRound(ctx, out, time.Now()); err != nil {
				return nil, -1, err
			}
			return nil, -1, nil // closed, or superseded by another finalizer
		}
	}
	return out, next, nil
}

func (r *scheduledTestPlanRepository) finishManualProbeLocked(ctx context.Context, input *service.ScheduledTestPlan, completed *service.WhitelistBatchState, token, model string) (*service.ScheduledTestPlan, int, error) {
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
	for _, candidate := range plans {
		if candidate.ID == input.ID {
			p = candidate
			break
		}
	}
	if p == nil || !p.IsConcurrentManualWhitelist() || p.BatchState.Concurrency != completed.Concurrency || p.BatchState.RunID != completed.RunID || p.BatchState.LeaseToken != token ||
		!service.HasLiveWhitelistLease(p.BatchState, time.Now()) || len(service.ActiveWhitelistModels(p.BatchState)) != 1 ||
		!slices.Contains(p.BatchState.InFlightModels, model) {
		return nil, -1, nil
	}
	if p.BatchState.Cancelled || !p.Enabled {
		completed.Cancelled, completed.StopReason, completed.Remove = true, p.BatchState.StopReason, p.BatchState.Remove
	} else if reason := service.WhitelistConfigurationStopReason(a, completed); reason != "" {
		completed.RequestStop(reason)
	}
	prune, err := finishWhitelistRoundLocked(ctx, tx, p, completed)
	if err != nil {
		return nil, -1, err
	}
	if err = tx.Commit(); err != nil {
		return nil, -1, err
	}
	if prune {
		err = r.pruneWhitelistResults(ctx, p)
	}
	return p, -1, err
}
