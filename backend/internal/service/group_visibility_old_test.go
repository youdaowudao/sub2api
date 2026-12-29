//go:build unit && red_old

package service

import (
	"context"
	"testing"
)

func visiblePublicPlazaGroup(_ int64, exclusive bool) bool { return !exclusive }

func testGroupVisibility(t *testing.T, svc *APIKeyService, subscriptions map[int64]struct{}) (map[int64]struct{}, bool, error) {
	t.Helper()
	return svc.GetUserGroupVisibility(context.Background(), 1)
}
