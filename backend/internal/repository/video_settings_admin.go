package repository

import (
	"context"
	"database/sql"
	"encoding/json"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	dbaccount "github.com/Wei-Shaw/sub2api/ent/account"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *accountRepository) GetVideoSettingsAccountForUpdate(ctx context.Context, id int64) (*service.Account, error) {
	r = r.accountTransactionScope(ctx)
	m, err := r.client.Account.Query().Where(dbaccount.IDEQ(id)).ForUpdate().Only(ctx)
	if err != nil {
		return nil, translatePersistenceError(err, service.ErrAccountNotFound, nil)
	}
	accounts, err := r.accountsToServiceWithGroupLock(ctx, []*dbent.Account{m}, true)
	if err != nil {
		return nil, err
	}
	if len(accounts) == 0 {
		return nil, service.ErrAccountNotFound
	}
	return &accounts[0], nil
}

func (r *accountRepository) PatchVideoSettingsLocked(ctx context.Context, account *service.Account) error {
	r = r.accountTransactionScope(ctx)
	extra, err := lockAndMergeAccountProbeExtra(ctx, r.client, account, service.AccountBillingSettingsUpdate{})
	if err != nil {
		return err
	}
	updated, err := r.client.Account.UpdateOneID(account.ID).SetCredentials(normalizeJSONMap(account.Credentials)).SetExtra(extra).Save(ctx)
	if err != nil {
		return translatePersistenceError(err, service.ErrAccountNotFound, nil)
	}
	if err = enqueueSchedulerOutbox(ctx, r.client, service.SchedulerOutboxEventAccountChanged, &account.ID, nil, buildSchedulerGroupPayload(account.GroupIDs)); err != nil {
		return err
	}
	account.UpdatedAt = updated.UpdatedAt
	account.Extra = extra
	return nil
}

// The selected group and its page of accounts are read together. No account
// count, running metrics, or actual API key is selected.
func (r *accountRepository) ListVideoRepairAccounts(ctx context.Context, groupID int64, limit, offset int) ([]service.Account, error) {
	rows, err := r.sql.QueryContext(ctx, `
	SELECT a.id,a.name,a.status,a.parent_account_id,a.config,a.has_key
	FROM groups g
	LEFT JOIN LATERAL (
		SELECT ac.id,ac.name,ac.status,ac.parent_account_id,
		  (CASE WHEN ac.credentials ? 'openai_videos' THEN jsonb_build_object('openai_videos',ac.credentials->'openai_videos') ELSE '{}'::jsonb END
		  || CASE WHEN ac.credentials ? 'model_mapping' THEN jsonb_build_object('model_mapping',ac.credentials->'model_mapping') ELSE '{}'::jsonb END
		  || CASE WHEN ac.credentials ? 'openai_capabilities' THEN jsonb_build_object('openai_capabilities',ac.credentials->'openai_capabilities') ELSE '{}'::jsonb END
		  || CASE WHEN ac.credentials ? 'base_url' THEN jsonb_build_object('base_url',ac.credentials->'base_url') ELSE '{}'::jsonb END) AS config,
		  (COALESCE(btrim(ac.credentials->>'api_key'),'') <> '' AND COALESCE(ac.credentials->>'api_key','') !~ E'[\\r\\n]') AS has_key
		FROM account_groups ag JOIN accounts ac ON ac.id=ag.account_id
		WHERE ag.group_id=g.id AND ac.deleted_at IS NULL AND ac.platform='openai' AND ac.type='apikey'
		ORDER BY ac.id LIMIT $2 OFFSET $3
	) a ON TRUE
	WHERE g.id=$1 AND g.deleted_at IS NULL AND g.platform IN ('openai','composite') AND g.subscription_type='standard'`, groupID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var accounts []service.Account
	found := false
	for rows.Next() {
		found = true
		var id, parent sql.NullInt64
		var name, status sql.NullString
		var raw []byte
		var hasKey sql.NullBool
		if err = rows.Scan(&id, &name, &status, &parent, &raw, &hasKey); err != nil {
			return nil, err
		}
		if !id.Valid {
			continue
		}
		a := service.Account{ID: id.Int64, Name: name.String, Status: status.String, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, GroupIDs: []int64{groupID}}
		if parent.Valid {
			a.ParentAccountID = &parent.Int64
		}
		if err = json.Unmarshal(raw, &a.Credentials); err != nil {
			return nil, err
		}
		if a.Credentials == nil {
			a.Credentials = map[string]any{}
		}
		if hasKey.Bool {
			a.Credentials["api_key"] = "configured"
		}
		accounts = append(accounts, a)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if !found {
		return nil, service.ErrGroupNotFound
	}
	return accounts, nil
}
