package securityaudit

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

type groupProbeLegacyEngine struct {
	LegacyEngine
	allowed bool
	reason  string
	calls   int
}

func (s *groupProbeLegacyEngine) GroupProbeAuditNotApplicable(context.Context, *int64, string) (bool, string) {
	s.calls++
	return s.allowed, s.reason
}

type groupProbePromptEngine struct {
	PromptEngine
	allowed bool
	reason  string
	calls   int
}

func (s *groupProbePromptEngine) GroupProbeAuditNotApplicable(*int64) (bool, string) {
	s.calls++
	return s.allowed, s.reason
}

func TestGroupProbeCoordinatorPreservesReasonAndAuditOrder(t *testing.T) {
	legacy := &groupProbeLegacyEngine{reason: "synthetic legacy audit applies"}
	prompt := &groupProbePromptEngine{reason: "synthetic prompt audit applies"}
	coordinator := NewCoordinator(legacy, prompt)
	allowed, reason := coordinator.GroupProbeAuditNotApplicable(context.Background(), nil, "text-model")
	require.False(t, allowed)
	require.Equal(t, legacy.reason, reason)
	require.Equal(t, 1, legacy.calls)
	require.Zero(t, prompt.calls)
	legacy.allowed = true
	allowed, reason = coordinator.GroupProbeAuditNotApplicable(context.Background(), nil, "text-model")
	require.False(t, allowed)
	require.Equal(t, prompt.reason, reason)
	require.Equal(t, 1, prompt.calls)
	prompt.allowed, prompt.reason = true, ""
	allowed, reason = coordinator.GroupProbeAuditNotApplicable(context.Background(), nil, "text-model")
	require.True(t, allowed)
	require.Empty(t, reason)
}

func TestGroupProbeCoordinatorRequiresItsConfiguredAuditDependencies(t *testing.T) {
	for _, coordinator := range []*Coordinator{
		nil,
		NewCoordinator(nil, &groupProbePromptEngine{allowed: true}),
		NewCoordinator(&groupProbeLegacyEngine{allowed: true}, nil),
		NewCoordinator(&LegacyModerationAdapter{}, &groupProbePromptEngine{allowed: true}),
		NewCoordinator(&groupProbeLegacyEngine{allowed: true}, &PromptService{}),
	} {
		allowed, reason := coordinator.GroupProbeAuditNotApplicable(context.Background(), nil, "text-model")
		require.False(t, allowed)
		require.Contains(t, reason, "无法确认")
	}
}
