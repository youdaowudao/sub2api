package repository

import (
	"context"
	"encoding/json"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type upstreamRequestIDAttemptKey struct {
	accountID int64
	expected  string
}

type upstreamRequestIDAttempt struct {
	state    map[string]any
	proposed map[string]any
	retryAt  time.Time
}

// Keep a separate attempt for the pending and checked snapshots of a
// configuration. Older requests cannot replace a later warning observation.
// Infrastructure failures retain the first proposed decision and can recover
// at most once a minute, only while an ordinary request needs the initial save.
func (r *accountRepository) SaveUpstreamRequestIDDetection(ctx context.Context, account *service.Account, next map[string]any) (map[string]any, error) {
	expected, err := json.Marshal(account.Extra[service.AccountExtraUpstreamRequestIDDetection])
	if err != nil {
		return nil, err
	}
	key := upstreamRequestIDAttemptKey{accountID: account.ID, expected: string(expected)}
	previousAttempt := func() (upstreamRequestIDAttempt, bool) {
		if r.upstreamRequestIDAttempts == nil {
			return upstreamRequestIDAttempt{}, false
		}
		raw, _ := r.upstreamRequestIDAttempts.Load(key)
		attempt, ok := raw.(upstreamRequestIDAttempt)
		return attempt, ok
	}
	if attempt, ok := previousAttempt(); ok && (attempt.retryAt.IsZero() || time.Now().Before(attempt.retryAt)) {
		return attempt.state, nil
	}
	save := func() (any, error) {
		if attempt, ok := previousAttempt(); ok {
			if attempt.retryAt.IsZero() || time.Now().Before(attempt.retryAt) {
				return attempt.state, nil
			}
			next = attempt.proposed
		}
		writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		state, err := r.saveUpstreamRequestIDDetection(writeCtx, account, next, expected)
		attempt := upstreamRequestIDAttempt{state: state}
		if err != nil {
			attempt.proposed = next
			attempt.retryAt = time.Now().Add(time.Minute)
			slog.Warn("upstream_request_id_detection_save_failed", "account_id", account.ID, "error", err)
		}
		if r.upstreamRequestIDAttempts != nil {
			r.upstreamRequestIDAttempts.Store(key, attempt)
		}
		return state, err
	}
	if r.upstreamRequestIDFlights == nil {
		result, err := save()
		state, _ := result.(map[string]any)
		return state, err
	}
	result, err, _ := r.upstreamRequestIDFlights.Do(strconv.FormatInt(key.accountID, 10)+":"+key.expected, save)
	state, _ := result.(map[string]any)
	return state, err
}

func (r *accountRepository) saveUpstreamRequestIDDetection(ctx context.Context, account *service.Account, next map[string]any, expected []byte) (map[string]any, error) {
	payload, err := json.Marshal(next)
	if err != nil {
		return nil, err
	}
	result, err := clientFromContext(ctx, r.client).ExecContext(ctx, `
		UPDATE accounts
		SET extra = jsonb_set(COALESCE(extra, '{}'::jsonb), '{upstream_request_id_detection}', $3::jsonb, true),
		    updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL
		  AND COALESCE(extra -> 'upstream_request_id_detection', 'null'::jsonb) = $2::jsonb
		  AND lower(COALESCE(btrim(extra ->> 'upstream_request_id_header'), '')) = lower($4)
	`, account.ID, string(expected), string(payload), service.UpstreamRequestIDHeaderName(account))
	if err != nil {
		return nil, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		// A concurrent first bill may already have committed this generation.
		// Resolve its fixed decision once, using the same account and generation.
		rows, readErr := clientFromContext(ctx, r.client).QueryContext(ctx, `
			SELECT extra -> 'upstream_request_id_detection'
			FROM accounts
			WHERE id = $1 AND deleted_at IS NULL
			  AND lower(COALESCE(btrim(extra ->> 'upstream_request_id_header'), '')) = lower($2)
			  AND COALESCE(extra -> 'upstream_request_id_detection' -> 'generation', 'null'::jsonb)
			      = COALESCE($3::jsonb -> 'generation', 'null'::jsonb)
			  AND extra -> 'upstream_request_id_detection' ->> 'checked' = 'true'
		`, account.ID, service.UpstreamRequestIDHeaderName(account), string(expected))
		if readErr != nil {
			return nil, readErr
		}
		defer func() { _ = rows.Close() }()
		if !rows.Next() {
			return nil, rows.Err()
		}
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var state map[string]any
		if err := json.Unmarshal(raw, &state); err != nil {
			return nil, err
		}
		return state, rows.Err()
	}
	r.syncSchedulerAccountSnapshot(ctx, account.ID)
	return next, nil
}

// Only endpoint/protocol changes invalidate a locked header decision. Model
// mappings, quotas, credentials refreshes and other account edits are irrelevant.
func upstreamRequestIDRouteChangedSQL(previous, next string) string {
	changes := make([]string, 0, 4)
	for _, key := range []string{"base_url", "api_base_urls", "api_protocol", "account_mode"} {
		changes = append(changes, previous+" -> '"+key+"' IS DISTINCT FROM "+next+" -> '"+key+"'")
	}
	return "(" + strings.Join(changes, " OR ") + ")"
}

// Apply the same reset to partial and bulk edits, in their existing UPDATE.
// Add a new generation even if the account has never been observed, so an old
// in-flight request cannot reintroduce a result from the previous settings.
func resetUpstreamRequestIDDetectionSQL(expression, changed string) string {
	if changed == "" {
		return expression
	}
	return "CASE WHEN " + changed + " THEN jsonb_set(COALESCE((" + expression + "), '{}'::jsonb), '{upstream_request_id_detection}', jsonb_build_object('generation', gen_random_uuid()::text), true) ELSE (" + expression + ") END"
}

// The Anthropic OAuth/SetupToken custom relay uses extra rather than credentials.
func upstreamRequestIDExtraChangesSQL(updates map[string]any, placeholder string) []string {
	var changes []string
	if _, provided := updates[service.AccountExtraUpstreamRequestIDHeader]; provided {
		changes = append(changes, "lower(btrim(COALESCE(extra ->> 'upstream_request_id_header', ''))) IS DISTINCT FROM lower(btrim(COALESCE("+placeholder+"::jsonb ->> 'upstream_request_id_header', '')))")
	}
	_, urlChanged := updates["custom_base_url"]
	_, enableChanged := updates["custom_base_url_enabled"]
	if urlChanged || enableChanged {
		next := "(COALESCE(extra, '{}'::jsonb) || " + placeholder + "::jsonb)"
		base := func(expression string) string {
			return "CASE WHEN (" + expression + " -> 'custom_base_url_enabled') = 'true'::jsonb THEN COALESCE(btrim(" + expression + " ->> 'custom_base_url'), '') ELSE '' END"
		}
		changes = append(changes, "("+base("extra")+") IS DISTINCT FROM ("+base(next)+")")
	}
	return changes
}
