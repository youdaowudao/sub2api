//go:build !red_old

package securityaudit

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/stretchr/testify/require"
)

func TestImageRequestAuditMemoryChargesDenseGeminiBody(t *testing.T) {
	const parts = 12000
	body := []byte(`{"contents":[{"parts":[` + strings.Repeat(`{"text":"a"},`, parts-1) + `{"text":"a"}]}]}`)
	tooSmall := httputil.NewBodyMemoryBudget(4*int64(len(body)) + 64<<10)
	ctx, release := httputil.WithRequestBodyMemoryBudget(context.Background(), tooSmall)
	defer release()
	ctx, memory := httputil.WithImageRequestAuditMemory(ctx)
	_, err := httputil.ReserveImageRequestAuditMemory(ctx, body)
	require.ErrorIs(t, err, httputil.ErrRequestBodyMemoryBudget)
	require.True(t, memory.Exhausted())
	require.Zero(t, tooSmall.Snapshot().Used)

	budget := httputil.NewBodyMemoryBudget(32 << 20)
	ctx, finish := httputil.WithRequestBodyMemoryBudget(context.Background(), budget)
	defer finish()
	ctx, _ = httputil.WithImageRequestAuditMemory(ctx)
	finishAudit, err := httputil.ReserveImageRequestAuditMemory(ctx, body)
	require.NoError(t, err)
	defer finishAudit()
	require.Greater(t, budget.Snapshot().Used, tooSmall.Snapshot().Limit)
	snapshot, err := ExtractPromptSnapshot(Request{Protocol: "gemini", Body: body})
	require.NoError(t, err)
	require.Equal(t, parts, snapshot.MessageCount)
}

func TestAsyncImageRequestAuditKeepsMemoryUntilEnqueueReturns(t *testing.T) {
	cfg := asyncConfig()
	resume := make(chan struct{})
	var once sync.Once
	open := func() { once.Do(func() { close(resume) }) }
	store := &memoryTestGatedConfig{fakeConfigStore: &fakeConfigStore{cfg: cfg, active: true}, resume: resume}
	svc := memoryTestPromptService(cfg, &fakeJobRepository{})
	defer func() { open(); svc.enqueueWG.Wait() }()
	svc.config, svc.enqueuer.config = store, store
	req := asyncRequest()

	budget := httputil.NewBodyMemoryBudget(1 << 20)
	ctx, release := httputil.WithRequestBodyMemoryBudget(context.Background(), budget)
	defer release()
	auditCtx, memory := httputil.WithImageRequestAuditMemory(ctx)
	require.NoError(t, svc.Enqueue(auditCtx, req))
	require.False(t, memory.Exhausted())
	require.Positive(t, budget.Snapshot().Used)
	open()
	svc.enqueueWG.Wait()
	require.Zero(t, budget.Snapshot().Used)
	require.Equal(t, AuditMetricsSnapshot{Enqueued: 1}, svc.metrics.AuditSnapshot())
}

func TestImageRequestAuditMemoryDoesNotChargeExcludedPromptAudit(t *testing.T) {
	cfg := asyncConfig()
	cfg.BlockingEnabled = true
	cfg.AllGroups = false
	cfg.GroupIDs = []int64{17}
	svc := memoryTestPromptService(cfg, &fakeJobRepository{})
	svc.evaluator = &GuardEvaluator{}
	req := asyncRequest()
	budget := httputil.NewBodyMemoryBudget(1)
	ctx, release := httputil.WithRequestBodyMemoryBudget(context.Background(), budget)
	defer release()
	ctx, memory := httputil.WithImageRequestAuditMemory(ctx)
	decision := NewCoordinator(nil, svc).Check(ctx, req)
	require.True(t, decision.AllowNextStage)
	require.False(t, memory.Exhausted(), "the excluded group must not need an audit body copy")
}
