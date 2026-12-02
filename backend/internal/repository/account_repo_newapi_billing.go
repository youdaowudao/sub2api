package repository

import (
	"context"
	"encoding/json"
	"errors"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// UpdateUpstreamNewAPIGroup changes only the registered group and the
// now-obsolete probe projection. The already-loaded credentials and group are
// compared again to prevent a concurrent credential or registration change.
func (r *accountRepository) UpdateUpstreamNewAPIGroup(ctx context.Context, account *service.Account, group string) error {
	if account == nil {
		return service.ErrAccountNilInput
	}
	if dbent.TxFromContext(ctx) != nil {
		return r.updateUpstreamNewAPIGroupInTx(ctx, account, group)
	}
	tx, err := r.client.Tx(ctx)
	if errors.Is(err, dbent.ErrTxStarted) {
		return r.updateUpstreamNewAPIGroupInTx(ctx, account, group)
	}
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := r.updateUpstreamNewAPIGroupInTx(dbent.NewTxContext(ctx, tx), account, group); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	r.syncSchedulerAccountSnapshot(ctx, account.ID)
	return nil
}

func (r *accountRepository) updateUpstreamNewAPIGroupInTx(ctx context.Context, account *service.Account, group string) error {
	credentials, err := json.Marshal(account.Credentials)
	if err != nil {
		return err
	}
	expectedGroup, err := json.Marshal(account.Extra[service.UpstreamBillingNewAPIGroupExtraKey])
	if err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]any{
		service.UpstreamBillingNewAPIGroupExtraKey:      group,
		service.UpstreamBillingRateSyncEnabledExtraKey:  false,
		service.UpstreamBillingGroupSyncEnabledExtraKey: false,
	})
	if err != nil {
		return err
	}
	client := clientFromContext(ctx, r.client)
	result, err := client.ExecContext(ctx, `
 UPDATE accounts SET extra = `+resetBillingProbeSQL("COALESCE(extra, '{}'::jsonb) || $1::jsonb", billingProbeEnabledSQL)+`,
 updated_at = NOW()
 WHERE id = $2 AND deleted_at IS NULL AND platform = $3 AND type = $4 AND type = 'apikey'
 AND credentials = $5::jsonb
 AND COALESCE(extra -> 'upstream_newapi_group','null'::jsonb) = $6::jsonb
 `, string(payload), account.ID, account.Platform, account.Type, string(credentials), string(expectedGroup))
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return service.ErrNewAPIGroupIdentityChanged
	}
	return enqueueSchedulerOutbox(ctx, client, service.SchedulerOutboxEventAccountChanged, &account.ID, nil, nil)
}
