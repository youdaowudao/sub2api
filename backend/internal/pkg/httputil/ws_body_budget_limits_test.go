//go:build unit && !red_old

package httputil

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWSBodyMemoryConnectionAndUserLimits(t *testing.T) {
	const mib = int64(1 << 20)
	budget := NewBodyMemoryBudgetWithLimits(6*mib, 4*mib, mib, 2*mib)
	root, done := WithRequestBodyMemoryBudget(context.Background(), budget)
	defer done()
	first, firstDone, err := BeginWSRequestBodyMemory(root, 64<<10, 7)
	require.NoError(t, err)
	defer firstDone()
	second, secondDone, err := BeginWSRequestBodyMemory(root, 64<<10, 7)
	require.NoError(t, err)
	defer secondDone()
	other, otherDone, err := BeginWSRequestBodyMemory(root, 64<<10, 8)
	require.NoError(t, err)
	defer otherDone()
	_, credit, err := wsReadChunkPlan(64 << 10)
	require.NoError(t, err)
	for _, ctx := range []context.Context{first, second} {
		require.NoError(t, ReserveRequestBodyMemory(ctx, mib-credit))
		var denied *BodyMemoryBudgetRejection
		require.ErrorAs(t, ReserveRequestBodyMemory(ctx, 1), &denied)
		require.True(t, denied.ConnectionExceeded)
		require.Equal(t, mib, denied.ConnectionUsed)
	}
	_, thirdDone, err := BeginWSRequestBodyMemory(root, 64<<10, 7)
	require.ErrorIs(t, err, ErrRequestBodyMemoryBudget)
	thirdDone()
	var denied *BodyMemoryBudgetRejection
	require.ErrorAs(t, err, &denied)
	require.True(t, denied.UserExceeded)
	require.False(t, denied.ConnectionExceeded)
	require.Equal(t, 2*mib, denied.UserWSUsed)
	require.NoError(t, ReserveRequestBodyMemory(other, mib-credit))
	require.NoError(t, ReserveRequestBodyMemory(root, 3*mib))
	require.Equal(t, 6*mib, budget.Snapshot().Used)
	require.True(t, budget.SetLimits(4*mib, 3*mib, mib/2, mib))
	require.ErrorIs(t, ReserveRequestBodyMemory(other, 1), ErrRequestBodyMemoryBudget)
	firstDone()
	secondDone()
	otherDone()
	require.Empty(t, budget.userWSUsed)
	require.Zero(t, budget.Snapshot().WSUsed)
	ReleaseRequestBodyMemory(root, 3*mib)
	require.Zero(t, budget.Snapshot().Used)
}

func TestWSBudgetThirtySmallConnectionsShareUserQuota(t *testing.T) {
	budget := NewBodyMemoryBudgetWithLimits(3<<30, 2<<30, 768<<20, 1<<30)
	root, done := WithRequestBodyMemoryBudget(context.Background(), budget)
	defer done()
	closes := make([]func(), 0, 30)
	for i := 0; i < 30; i++ {
		conn, closeConn, err := BeginWSRequestBodyMemory(root, 64<<20, 123)
		require.NoError(t, err)
		closes = append(closes, closeConn)
		owner, err := ReserveWSBodyMemoryOwner(conn, 64<<10)
		require.NoError(t, err)
		owner.Hold()
		owner.Drop()
		owner.Drop()
	}
	require.Equal(t, budget.Snapshot().WSUsed, budget.userWSUsed[123])
	for _, closeConn := range closes {
		closeConn()
	}
	require.Zero(t, budget.Snapshot().Used)
	require.Empty(t, budget.userWSUsed)
}
