//go:build unit

package httputil

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWSBodyMemorySharedBudgetAndOwner(t *testing.T) {
	const total = int64(1 << 20)
	budget := NewBodyMemoryBudget(total)
	httpCtx, httpRelease := WithRequestBodyMemoryBudget(context.Background(), budget)
	defer httpRelease()
	ctx, release, err := BeginWSRequestBodyMemory(httpCtx, 64<<10)
	require.NoError(t, err)
	defer release()
	count, credit, err := wsReadChunkPlan(64 << 10)
	require.NoError(t, err)
	require.Equal(t, 8, count)
	require.Equal(t, credit, budget.used)
	require.Equal(t, credit, budget.wsUsed)
	data, owner, err := ReadWSBody(ctx, bytes.NewReader([]byte(`{"input":"hello"}`)), 64<<10)
	require.NoError(t, err)
	require.Equal(t, `{"input":"hello"}`, string(data))
	require.Equal(t, int64(cap(data)), budget.used)
	second := owner.Hold()
	owner.Drop()
	require.Equal(t, int64(cap(data)), budget.wsUsed)
	copyBody, independent, err := CloneWSBody(ctx, data)
	require.NoError(t, err)
	require.Equal(t, data, copyBody)
	require.Equal(t, int64(cap(data)+cap(copyBody)), budget.used)
	second.Drop()
	independent.Drop()
	require.Zero(t, budget.used)
	require.Zero(t, budget.wsUsed)
	// Direct accounting policy: each class is bounded and the HTTP share is
	// still available; this does not allocate a request of that size.
	wsScope, wsDone := WithRequestBodyMemoryScope(ctx)
	defer wsDone()
	require.NoError(t, ReserveRequestBodyMemory(wsScope, total/2))
	require.ErrorIs(t, ReserveRequestBodyMemory(wsScope, 1), ErrRequestBodyMemoryBudget)
	require.NoError(t, ReserveRequestBodyMemory(httpCtx, total/2))
	require.Equal(t, total, budget.used)
	wsDone()
	require.Equal(t, total/2, budget.used)
	require.Zero(t, budget.wsUsed)
	ReleaseRequestBodyMemory(httpCtx, total/2)
	require.Zero(t, budget.used)
}

func TestWSBodyReadConfiguredLimit(t *testing.T) {
	budget := NewBodyMemoryBudget(1 << 20)
	httpCtx, release := WithRequestBodyMemoryBudget(context.Background(), budget)
	defer release()
	ctx, done, err := BeginWSRequestBodyMemory(httpCtx, 256)
	require.NoError(t, err)
	defer done()
	exact := bytes.Repeat([]byte("x"), 256)
	got, owner, err := ReadWSBody(ctx, bytes.NewReader(exact), 256)
	require.NoError(t, err)
	require.Equal(t, exact, got)
	owner.Drop()
	require.Zero(t, budget.used)
	_, owner, err = ReadWSBody(ctx, bytes.NewReader(append(exact, 'x')), 256)
	require.ErrorIs(t, err, ErrWSBodySizeLimit)
	require.Nil(t, owner)
	require.Zero(t, budget.used)
}

// A client that has not sent a first message must not reserve two entire
// maximum-sized frames. The old full-credit admission rejected connection 12
// despite having no actual client bodies buffered.
func TestWSIdleHandshakeDoesNotReserveWholeMessage(t *testing.T) {
	const limit = int64(64 << 20)
	const total = int64(3 << 30)
	budget := NewBodyMemoryBudget(total)
	var cleanup []func()
	defer func() {
		for i := len(cleanup) - 1; i >= 0; i-- {
			cleanup[i]()
		}
	}()
	for i := 0; i < 12; i++ {
		ctx, done := WithRequestBodyMemoryBudget(context.Background(), budget)
		cleanup = append(cleanup, done)
		_, release, err := BeginWSRequestBodyMemory(ctx, limit)
		require.NoError(t, err, "idle connection %d", i+1)
		cleanup = append(cleanup, release)
	}
	require.Equal(t, int64(12<<20), budget.used)
	require.Equal(t, budget.used, budget.wsUsed)
	for i := len(cleanup) - 1; i >= 0; i-- {
		cleanup[i]()
	}
	cleanup = nil
	require.Zero(t, budget.used)
	require.Zero(t, budget.wsUsed)
}

func TestWSFirstReadExtendsAndRefundsPartialCredit(t *testing.T) {
	const limit = int64(2 << 20)
	for _, total := range []int64{8 << 20, 2 << 20} {
		t.Run(fmt.Sprint(total), func(t *testing.T) {
			budget := NewBodyMemoryBudget(total)
			httpCtx, httpDone := WithRequestBodyMemoryBudget(context.Background(), budget)
			defer httpDone()
			ctx, done, err := BeginWSRequestBodyMemory(httpCtx, limit)
			require.NoError(t, err)
			defer done()
			require.Equal(t, int64(1<<20), budget.wsUsed)
			input := bytes.Repeat([]byte("x"), 1200000)
			body, owner, err := ReadWSBody(ctx, bytes.NewReader(input), limit)
			if total == 2<<20 {
				require.ErrorIs(t, err, ErrRequestBodyMemoryBudget)
				require.Nil(t, owner)
			} else {
				require.NoError(t, err)
				require.Equal(t, input, body)
				require.Equal(t, int64(cap(body)), budget.wsUsed)
				owner.Drop()
			}
			require.Zero(t, budget.used)
			require.Zero(t, budget.wsUsed)
		})
	}
}
