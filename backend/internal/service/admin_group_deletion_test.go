//go:build unit && !red_old

package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type groupDeletionRepoStub struct {
	GroupRepository
	impact        GroupDeletionImpact
	query         GroupOptionsQuery
	groups        []GroupOption
	optionCalls   int
	result        *GroupDeletionResult
	deleteErr     error
	deleteOptions GroupDeleteOptions
	simple        bool
}

func (s *groupDeletionRepoStub) GetDeletionImpact(context.Context, int64) (*GroupDeletionImpact, error) {
	return &s.impact, nil
}
func (s *groupDeletionRepoStub) ListGroupOptions(_ context.Context, q GroupOptionsQuery) ([]GroupOption, int64, error) {
	s.query = q
	s.optionCalls++
	return s.groups, 0, nil
}
func (s *groupDeletionRepoStub) DeleteCascadeWithOptions(_ context.Context, _ int64, o GroupDeleteOptions, simple bool) (*GroupDeletionResult, error) {
	s.deleteOptions = o
	s.simple = simple
	return s.result, s.deleteErr
}

func TestAdminGroupDeletionPreviewOnlyReadsEligibleOptions(t *testing.T) {
	repo := &groupDeletionRepoStub{impact: GroupDeletionImpact{Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard, BoundKeyCount: 5}, groups: []GroupOption{{ID: 1, Platform: PlatformOpenAI}, {ID: 2, Platform: PlatformAnthropic}}}
	svc := &adminServiceImpl{groupRepo: repo}
	result, err := svc.GetGroupDeletionPreview(context.Background(), 1)
	require.NoError(t, err)
	require.EqualValues(t, 5, result.BoundKeyCount)
	require.True(t, result.MigrationSupported)
	require.Equal(t, []GroupOption{{ID: 2, Platform: PlatformAnthropic}}, result.Targets)
	require.Equal(t, GroupOptionsQuery{All: true, StandardOnly: true}, repo.query)
	repo.impact.BoundKeyCount = 0
	result, err = svc.GetGroupDeletionPreview(context.Background(), 1)
	require.NoError(t, err)
	require.Empty(t, result.Targets)
	require.Equal(t, 1, repo.optionCalls)
	repo.impact.BoundKeyCount = 1
	repo.impact.SubscriptionType = SubscriptionTypeSubscription
	result, err = svc.GetGroupDeletionPreview(context.Background(), 1)
	require.NoError(t, err)
	require.False(t, result.MigrationSupported)
	require.Equal(t, 1, repo.optionCalls)
	svc.cfg = &config.Config{RunMode: config.RunModeSimple}
	repo.impact.Platform = PlatformComposite
	_, err = svc.GetGroupDeletionPreview(context.Background(), 1)
	require.ErrorContains(t, err, "SIMPLE_MODE_GROUP_NOT_BINDABLE")
}

func TestAdminGroupDeletionInvalidatesAfterSuccessOnly(t *testing.T) {
	repo := &groupDeletionRepoStub{result: &GroupDeletionResult{MigratedKeys: 2, AuthKeys: []string{"fixture-a", "fixture-b"}}}
	cache := &authCacheInvalidatorStub{}
	svc := &adminServiceImpl{cfg: &config.Config{RunMode: config.RunModeSimple}, groupRepo: repo, authCacheInvalidator: cache}
	opts := GroupDeleteOptions{Mode: GroupDeleteMigrate, TargetGroupID: 2}
	repo.deleteErr = ErrGroupHasBoundKeys
	_, err := svc.DeleteGroupWithOptions(context.Background(), 1, opts)
	require.ErrorIs(t, err, ErrGroupHasBoundKeys)
	require.Empty(t, cache.keys)
	repo.deleteErr = nil
	count, err := svc.DeleteGroupWithOptions(context.Background(), 1, opts)
	require.NoError(t, err)
	require.EqualValues(t, 2, count)
	require.Equal(t, opts, repo.deleteOptions)
	require.True(t, repo.simple)
	require.Equal(t, repo.result.AuthKeys, cache.keys)
}
