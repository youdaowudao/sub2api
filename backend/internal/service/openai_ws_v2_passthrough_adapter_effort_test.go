//go:build unit

package service

import (
	"context"
	"testing"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/stretchr/testify/require"
)

func TestWSPassthroughUsageMeta_InitFromFirstFrame_MappedModelCandidate(t *testing.T) {
	body := []byte(`{"type":"response.create","model":"sol","reasoning":{"effort":"max"}}`)

	meta := newOpenAIWSPassthroughUsageMeta("sol", body)
	meta.initFromFirstFrame(body, "gpt-5.6-sol")

	got := meta.reasoningEffort.Load()
	require.NotNil(t, got, "reasoning effort should be set")
	require.Equal(t, "max", *got, "mapped model gpt-5.6-sol should preserve max")
}

func TestWSPassthroughUsageMeta_InitFromFirstFrame_LegacyMax(t *testing.T) {
	body := []byte(`{"type":"response.create","model":"gpt-5.4","reasoning":{"effort":"max"}}`)

	meta := newOpenAIWSPassthroughUsageMeta("gpt-5.4", body)
	meta.initFromFirstFrame(body, "gpt-5.4")
	meta.captureRequestedReasoningEffortWithMemory(nil, body, "gpt-5.4")

	got := meta.reasoningEffort.Load()
	require.NotNil(t, got)
	require.Equal(t, "xhigh", *got)
	requested := meta.requestedReasoningEffort.Load()
	require.NotNil(t, requested)
	require.Equal(t, "max", *requested, "usage should keep the pre-mapping requested effort")

	meta.updateFromResponseCreate(body, "future-model", "gpt-5.4")
	require.Equal(t, "max", *meta.reasoningEffort.Load())
}

func TestWSPassthroughUsageMeta_UpdateFromResponseCreate_MappedModelCandidate(t *testing.T) {
	body := []byte(`{"type":"response.create","model":"sol","reasoning":{"effort":"max"}}`)

	meta := newOpenAIWSPassthroughUsageMeta("sol", body)
	meta.updateFromResponseCreate(body, "gpt-5.6-sol", "sol")

	got := meta.reasoningEffort.Load()
	require.NotNil(t, got)
	require.Equal(t, "max", *got, "mapped model should preserve max on multi-turn update")
}

func TestWSPassthroughUsageMeta_GPT63PersistentAndDowngradedAlias(t *testing.T) {
	original := []byte(`{"type":"response.create","model":"public","reasoning":{"effort":"disabled"}}`)
	downgraded := []byte(`{"type":"response.create","model":"gpt-6.3-astra","reasoning":{"effort":"high"}}`)

	meta := newOpenAIWSPassthroughUsageMeta("public", original)
	meta.initFromFirstFrame(downgraded, "gpt-6.3-astra")
	meta.captureRequestedReasoningEffortWithMemory(nil, original, "gpt-6.3-astra")

	require.NotNil(t, meta.requestedReasoningEffort.Load())
	require.Equal(t, "persistent", *meta.requestedReasoningEffort.Load())
	require.NotNil(t, meta.reasoningEffort.Load())
	require.Equal(t, "high", *meta.reasoningEffort.Load())

	// Unbounded follow-up turn omitting model with experimental.persistent
	followUp := []byte(`{"type":"response.create","reasoning":{"experimental":{"persistent":{"deadline":"24h"}}}}`)
	meta.captureRequestedReasoningEffortWithMemory(nil, followUp, "gpt-6.3-astra", "public")
	meta.updateFromResponseCreate(followUp, "gpt-6.3-astra", "public")

	require.NotNil(t, meta.requestedReasoningEffort.Load())
	require.Equal(t, "persistent", *meta.requestedReasoningEffort.Load())
	require.NotNil(t, meta.reasoningEffort.Load())
	require.Equal(t, "persistent", *meta.reasoningEffort.Load())

	// Follow-up turn without explicit effort mapped to suffix model must NOT leak admin suffix into requested effort.
	plainFollowUp := []byte(`{"type":"response.create","model":"public","input":"hi"}`)
	meta.captureRequestedReasoningEffortWithMemory(nil, plainFollowUp, "gpt-5.4-max", "public")
	require.Nil(t, meta.requestedReasoningEffort.Load())
}

func TestWSPassthroughRequestedEffortBudget(t *testing.T) {
	budget := pkghttputil.NewBodyMemoryBudgetWithLimits(16<<20, 12<<20, 8<<20, 8<<20)
	root, releaseRoot := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
	defer releaseRoot()
	ctx, releaseWS, err := pkghttputil.BeginWSRequestBodyMemory(root, 4096, 1)
	require.NoError(t, err)
	defer releaseWS()
	meta := newOpenAIWSPassthroughUsageMeta("public", nil)
	meta.captureRequestedReasoningEffortWithMemory(nil, []byte(`{"reasoning":{"effort":"high"}}`), "gpt-5.4")
	baseline := budget.Snapshot().WSUsed
	require.True(t, budget.SetLimits(16<<20, 12<<20, baseline+1024, 8<<20))
	mem := newWSMaterializer(ctx)
	body := []byte(`{"type":"response.create","input":[{"type":"configuration_update","reasoning":{"effort":"l\u006fw"}}]}`)
	meta.captureRequestedReasoningEffortWithMemory(mem, body, "gpt-5.4", "public")
	require.ErrorIs(t, mem.err, pkghttputil.ErrRequestBodyMemoryBudget)
	require.NotNil(t, meta.requestedReasoningEffort.Load())
	require.Equal(t, "high", *meta.requestedReasoningEffort.Load())
	mem.close()
	require.Equal(t, baseline, budget.Snapshot().WSUsed)
}
