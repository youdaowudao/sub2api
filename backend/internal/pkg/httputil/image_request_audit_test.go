package httputil

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestImageRequestAuditMemoryScopeChargesOnlyActiveAudit(t *testing.T) {
	budget := NewBodyMemoryBudget(1 << 20)
	ctx, finish := WithRequestBodyMemoryBudget(context.Background(), budget)
	defer finish()
	ctx, state := WithImageRequestAuditMemory(ctx)
	largeStructure := []byte("[" + strings.Repeat(`{"text":"a"},`, 11999) + `{"text":"a"}]`)
	require.Zero(t, budget.Snapshot().Used)
	_, err := ReserveImageRequestAuditMemory(ctx, largeStructure)
	require.ErrorIs(t, err, ErrRequestBodyMemoryBudget)
	require.True(t, state.Exhausted())
	require.Zero(t, budget.Snapshot().Used)

	auditCtx, state := WithImageRequestAuditMemory(ctx)
	literal := []byte(`{"text":"` + strings.Repeat(`\"[{},:]`, 2048) + `"}`)
	release, err := ReserveImageRequestAuditMemory(auditCtx, literal)
	require.NoError(t, err)
	defer release()
	require.False(t, state.Exhausted())
	require.Less(t, budget.Snapshot().Used, int64(256<<10), "structure inside JSON strings must not be charged as objects")
	finish()
	require.Positive(t, budget.Snapshot().Used)
	release()
	require.Zero(t, budget.Snapshot().Used)
}
