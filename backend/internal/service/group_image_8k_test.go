//go:build unit && !red_old

package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/stretchr/testify/require"
)

func TestGroupImage8KLifecycleAndScopedPricing(t *testing.T) {
	ctx := context.Background()
	paid, free, clear := 0.42, 0.0, -1.0
	repo := &groupRepoStubForAdmin{createID: 1}
	svc := &adminServiceImpl{groupRepo: repo}
	group, err := svc.CreateGroup(ctx, &CreateGroupInput{
		Name: "image-tier", Platform: PlatformGemini, RateMultiplier: 1,
		ImagePrice8K: &paid,
	})
	require.NoError(t, err)
	require.Equal(t, &paid, repo.created.ImagePrice8K)
	duplicate := cloneGroupForDuplicate(group, "synthetic")
	require.Equal(t, &paid, duplicate.ImagePrice8K)
	require.NotSame(t, group.ImagePrice8K, duplicate.ImagePrice8K)
	require.False(t, groupMediaPricingLooksIncomplete(&Group{ImagePrice8K: &free}))

	repo.getByID = group
	for _, tc := range []struct{ input, want *float64 }{
		{&free, &free}, {nil, &free}, {&clear, nil},
	} {
		updated, err := svc.UpdateGroup(ctx, group.ID, &UpdateGroupInput{ImagePrice8K: tc.input})
		require.NoError(t, err)
		require.Equal(t, tc.want, updated.ImagePrice8K)
		require.Equal(t, tc.want, repo.updated.ImagePrice8K)
		repo.getByID = updated
	}

	row := ScopedGroupPriceRow{}
	row.Set("platform", PlatformGemini)
	row.Set("image_price_8k", paid)
	policy := &adminaccess.Policy{Rules: []adminaccess.Rule{{
		Permissions: []string{"groups.pricing.write"}, GroupIDs: []int64{1}, Platforms: []string{PlatformGemini},
	}}}
	fields := ScopedGroupPriceRow{}
	fields.Set("image_price_8k", free)
	changes, err := ApplyScopedGroupPricePatch(row, fields, policy, 1)
	require.NoError(t, err)
	require.JSONEq(t, "0", string(changes["image_price_8k"]))
	_, err = ApplyScopedGroupPricePatch(row, fields, policy, 2)
	require.Error(t, err)
	fields.Set("image_price_8k", clear)
	changes, err = ApplyScopedGroupPricePatch(row, fields, policy, 1)
	require.NoError(t, err)
	require.JSONEq(t, "null", string(changes["image_price_8k"]))
	require.Contains(t, ScopedGroupPriceColumns, "image_price_8k")
}
