//go:build unit && !red_old

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVideoRelayInvalidatesMemberKeysForCompanyPayer(t *testing.T) {
	cache, userKeys, svc, task := videoRelayCacheFixture()
	task.HoldAmount = 1
	svc.invalidateFunds(context.Background(), task, true)
	keyID := task.APIKeyID
	task.PayerID = 9
	cache.balances[task.PayerID] = 10
	cache.windows[keyID] = 4
	svc.invalidateFunds(context.Background(), task, true)
	require.Equal(t, 2, userKeys.reads)
	require.Equal(t, task.UserID, userKeys.lastID)
	require.NotContains(t, cache.windows, keyID)
}
