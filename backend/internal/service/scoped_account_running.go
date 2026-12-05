package service

import (
	"context"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
)

// ScopeAccountRunningSnapshot reuses the current page's already scoped accounts.
func ScopeAccountRunningSnapshot(ctx context.Context, snapshot RunningSnapshot, accounts []Account) RunningSnapshot {
	if adminaccess.StandardAccountPrincipal(ctx) == nil {
		return snapshot
	}
	resources := make(map[int64]adminaccess.Account, len(accounts))
	for i := range accounts {
		resources[accounts[i].ID] = scopedAccountResource(&accounts[i])
	}
	rows := make([]RunningRequestRow, 0)
	for _, row := range snapshot.Rows {
		a, ok := resources[row.AccountID]
		if ok && StandardAccountRecordAllowed(ctx, a, row.GroupID) {
			rows = append(rows, row)
		}
	}
	snapshot.Rows = rows
	return snapshot
}

// ScopedRunningRequests reads only current scope metadata, once for all candidate
// accounts. Request sampling and the gateway hot path remain unchanged.
func (s *OpsService) ScopedRunningRequests(ctx context.Context, snapshot RunningSnapshot, filter RunningFilter) ([]RunningRequestRow, error) {
	query := strings.ToLower(strings.TrimSpace(filter.Query))
	filter.Query, filter.UserID, filter.APIKeyID = "", 0, 0
	rows := make([]RunningRequestRow, 0)
	ids := make([]int64, 0)
	seen := make(map[int64]bool)
	for _, row := range snapshot.Rows {
		groupID := int64(AccountListGroupUngrouped)
		if row.GroupID != nil {
			groupID = *row.GroupID
		}
		// The original group is already authoritative in the record. Current
		// account type/platform are resolved by the one metadata read below.
		if StandardAccountGroupFilter(ctx, groupID, "", "") != nil {
			continue
		}
		if !filter.Matches(row) {
			continue
		}
		if query != "" {
			matches := false
			for _, value := range []string{row.AccountName, row.GroupName, row.RequestedModel, row.UpstreamModel} {
				matches = matches || strings.Contains(strings.ToLower(value), query)
			}
			if !matches {
				continue
			}
		}
		rows = append(rows, row)
		if !seen[row.AccountID] {
			ids = append(ids, row.AccountID)
			seen[row.AccountID] = true
		}
	}
	if len(ids) == 0 {
		return rows, nil
	}
	reader, ok := s.accountRepo.(standardAccountScopeRepository)
	if !ok {
		return nil, ErrAccountNotFound
	}
	accounts, err := reader.AccountAccessResources(ctx, ids)
	if err != nil {
		return nil, err
	}
	resources := make(map[int64]adminaccess.Account, len(accounts))
	for _, a := range accounts {
		resources[a.ID] = a
	}
	visible := make([]RunningRequestRow, 0, len(rows))
	for _, row := range rows {
		a, ok := resources[row.AccountID]
		if ok && StandardAccountRecordAllowed(ctx, a, row.GroupID) {
			visible = append(visible, row)
		}
	}
	return visible, nil
}
