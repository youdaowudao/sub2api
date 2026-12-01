//go:build unit

package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckinLayeredRewardFullRangeWithLegacyLuck(t *testing.T) {
	c := defaultCheckinConfig()
	c.VeteranMin, c.VeteranMax = 1, 40
	c.RewardPolicy.Enabled = true
	c.RewardPolicy.Tiers = []CheckinRewardTier{}
	c.RewardPolicy.LuckyEnabled = true
	c.RewardPolicy.LuckyProbability, c.RewardPolicy.LuckyMin = 300, 30
	for _, mean := range []int64{1, 10, 30, 40} {
		c.RewardPolicy.BaseMean = mean
		raw, err := json.Marshal(c)
		require.NoError(t, err)
		loaded, err := parseCheckinConfig(raw, true)
		require.NoError(t, err)
		require.False(t, loaded.RewardPolicy.LuckyEnabled)
		require.Equal(t, int64(300), loaded.RewardPolicy.LuckyProbability)
		require.Equal(t, int64(30), loaded.RewardPolicy.LuckyMin)
		require.Equal(t, mean, loaded.RewardPolicy.BaseMean)
	}
}
