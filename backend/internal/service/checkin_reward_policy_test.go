//go:build unit && !red_old

package service

import (
	"encoding/json"
	"errors"
	"math"
	"math/rand/v2"
	"testing"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func layeredCheckinConfig(t *testing.T) CheckinConfig {
	t.Helper()
	c := checkinConfigForTest()
	// Keep the earlier legal distribution fixture independent of the
	// changing recommended preset.
	c.VeteranMin, c.VeteranMax = 10, 40
	c.RewardPolicy.Enabled = true
	c.VeteranThreshold = decimal.NewFromInt(5)
	return c
}

func TestCheckinRewardPolicyLegacyCompatibility(t *testing.T) {
	s, f := newCheckinTestFixture(t)
	original := checkinConfigForTest()
	original.VeteranThreshold = decimal.NewFromInt(5)
	raw, err := json.Marshal(original)
	require.NoError(t, err)
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &fields))
	delete(fields, "reward_policy")
	legacy, err := json.Marshal(fields)
	require.NoError(t, err)
	f.setting.values[SettingKeyCheckinConfig] = string(legacy)

	loaded, err := s.GetConfig(f.ctx)
	require.NoError(t, err)
	require.True(t, loaded.ConfigValid)
	require.Equal(t, original, loaded.Config)
	require.False(t, loaded.Config.RewardPolicy.Enabled)
	require.Equal(t, "5", loaded.Config.VeteranThreshold.String())
	require.Equal(t, int64(5), loaded.Config.VeteranMin)
	require.Equal(t, int64(30), loaded.Config.VeteranMax)
	require.NotNil(t, loaded.RecommendedReward)
	require.True(t, loaded.RecommendedReward.RewardPolicy.Enabled)
	require.Equal(t, int64(1), loaded.RecommendedReward.VeteranMin)
	require.Equal(t, int64(40), loaded.RecommendedReward.VeteranMax)
	require.Equal(t, int64(2), loaded.RecommendedReward.RewardPolicy.BaseMean)
	require.Equal(t, []CheckinRewardTier{
		{MinRecharge: decimal.NewFromInt(10), Mean: 5},
		{MinRecharge: decimal.NewFromInt(100), Mean: 13},
		{MinRecharge: decimal.NewFromInt(500), Mean: 20},
	}, loaded.RecommendedReward.RewardPolicy.Tiers)
	require.Equal(t, int64(13), loaded.Config.RewardPolicy.BaseMean)
	require.Equal(t, []CheckinRewardTier{
		{MinRecharge: decimal.NewFromInt(100), Mean: 16},
		{MinRecharge: decimal.NewFromInt(500), Mean: 20},
		{MinRecharge: decimal.NewFromInt(2000), Mean: 27},
	}, loaded.Config.RewardPolicy.Tiers)
	enabledDefault := loaded.Config
	enabledDefault.RewardPolicy.Enabled = true
	require.NoError(t, validateCheckinRewardPolicy(enabledDefault))
	presetJSON, err := json.Marshal(loaded.RecommendedReward)
	require.NoError(t, err)
	require.NotContains(t, string(presetJSON), "veteran_threshold")
	require.Nil(t, checkinConfigResultFromSettings(f.setting.values).RecommendedReward)
	for _, revision := range []bool{false, true} {
		if revision {
			_, err = s.SaveConfigWithRevision(f.ctx, legacy, loaded.ConfigRevision)
		} else {
			_, err = s.SaveConfig(f.ctx, legacy)
		}
		require.Equal(t, "CHECKIN_CONFIG_INVALID", infraerrors.Reason(err))
		require.Equal(t, "reward_policy", infraerrors.FromError(err).Metadata["field"])
		require.Equal(t, string(legacy), f.setting.values[SettingKeyCheckinConfig])
	}
	require.Zero(t, f.setting.writes)
	saved, err := s.SaveConfigWithRevision(f.ctx, raw, loaded.ConfigRevision)
	require.NoError(t, err)
	require.Equal(t, original, saved.Config)
	require.Equal(t, 1, f.setting.writes)
	_, err = s.SaveConfigWithRevision(f.ctx, raw, loaded.ConfigRevision)
	require.Equal(t, "CHECKIN_CONFIG_CHANGED", infraerrors.Reason(err))
}

func TestCheckinRewardPolicyConfigValidation(t *testing.T) {
	s, f := newCheckinTestFixture(t)
	c := layeredCheckinConfig(t)
	raw, err := json.Marshal(c)
	require.NoError(t, err)
	saved, err := s.SaveConfig(f.ctx, raw)
	require.NoError(t, err)
	require.Equal(t, c, saved)
	before := f.setting.values[SettingKeyCheckinConfig]
	for _, tc := range []struct {
		name, key, value string
	}{
		{"missing", "base_mean", ""},
		{"upper", "base_mean", "0.41"},
		{"lower", "base_mean", "0.09"},
		{"precision", "base_mean", "0.131"},
		{"legacy probability format", "lucky_probability", "100.01"},
		{"legacy lucky amount format", "lucky_min", "0.001"},
		{"legacy toggle type", "lucky_enabled", "null"},
		{"concentration bounds", "concentration", "101"},
		{"concentration zero", "concentration", "0"},
		{"descending mean", "tiers", `[{"min_recharge":100,"mean":0.12}]`},
		{"zero boundary", "tiers", `[{"min_recharge":0,"mean":0.20}]`},
		{"duplicate gate", "tiers", `[{"min_recharge":100,"mean":0.15},{"min_recharge":100,"mean":0.16}]`},
		{"reverse gate", "tiers", `[{"min_recharge":500,"mean":0.16},{"min_recharge":100,"mean":0.20}]`},
		{"null tiers", "tiers", "null"},
		{"unknown tier", "tiers", `[{"min_recharge":100,"mean":0.20,"other":0}]`},
		{"unknown field", "other", "1"},
		{"type", "enabled", "null"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var fields, policy map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(raw, &fields))
			require.NoError(t, json.Unmarshal(fields["reward_policy"], &policy))
			if tc.value == "" {
				delete(policy, tc.key)
			} else {
				policy[tc.key] = json.RawMessage(tc.value)
			}
			fields["reward_policy"], err = json.Marshal(policy)
			require.NoError(t, err)
			input, err := json.Marshal(fields)
			require.NoError(t, err)
			_, err = s.SaveConfig(f.ctx, input)
			require.Equal(t, "CHECKIN_CONFIG_INVALID", infraerrors.Reason(err))
			require.Contains(t, infraerrors.FromError(err).Metadata["field"], "reward_policy")
			require.Equal(t, before, f.setting.values[SettingKeyCheckinConfig])
			require.Equal(t, 1, f.setting.writes)
		})
	}
	c.VeteranThreshold = decimal.NewFromInt(100)
	c.RewardPolicy.Tiers[0].MinRecharge = decimal.NewFromInt(5)
	raw, err = json.Marshal(c)
	require.NoError(t, err)
	saved, err = s.SaveConfig(f.ctx, raw)
	require.NoError(t, err, "recent thresholds are independent of the historical qualification threshold")
	require.True(t, saved.RewardPolicy.Tiers[0].MinRecharge.Equal(decimal.NewFromInt(5)))
	c.RewardPolicy.Enabled = false
	c.RewardPolicy.Tiers[0].MinRecharge = decimal.Zero
	raw, err = json.Marshal(c)
	require.NoError(t, err)
	_, err = s.SaveConfig(f.ctx, raw)
	require.NoError(t, err, "disabled policy must not block legacy settings")
	c.RewardPolicy.Enabled = true
	c.RewardPolicy.Tiers = []CheckinRewardTier{}
	c.RewardPolicy.LuckyEnabled = false
	c.RewardPolicy.LuckyProbability = 10000
	c.RewardPolicy.LuckyMin = 10000
	c.VeteranMin, c.VeteranMax, c.RewardPolicy.BaseMean = 13, 13, 13
	raw, err = json.Marshal(c)
	require.NoError(t, err)
	_, err = s.SaveConfig(f.ctx, raw)
	require.NoError(t, err, "disabled luck parameters do not constrain ordinary reward")
	require.Equal(t, int64(13), sampleCheckinLayeredReward(c, 13, func(int64) int64 { t.Fatal("fixed reward should not draw"); return 0 }))
	c.RewardPolicy.Tiers = make([]CheckinRewardTier, 20)
	for i := range c.RewardPolicy.Tiers {
		c.RewardPolicy.Tiers[i] = CheckinRewardTier{MinRecharge: decimal.NewFromInt(101 + int64(i)), Mean: 13}
	}
	raw, err = json.Marshal(c)
	require.NoError(t, err)
	_, err = s.SaveConfig(f.ctx, raw)
	require.Equal(t, "CHECKIN_CONFIG_INVALID", infraerrors.Reason(err))
}

func TestCheckinLegacyLuckyConfigNormalizesOnSave(t *testing.T) {
	s, f := newCheckinTestFixture(t)
	c := layeredCheckinConfig(t)
	c.RewardPolicy.LuckyEnabled = true
	raw, err := json.Marshal(c)
	require.NoError(t, err)
	f.setting.values[SettingKeyCheckinConfig] = string(raw)

	loaded, err := s.GetConfig(f.ctx)
	require.NoError(t, err)
	require.True(t, loaded.ConfigValid)
	require.False(t, loaded.Config.RewardPolicy.LuckyEnabled)
	require.Equal(t, string(raw), f.setting.values[SettingKeyCheckinConfig])
	require.Zero(t, f.setting.writes)
	require.Equal(t, c.RewardPolicy.LuckyProbability, loaded.Config.RewardPolicy.LuckyProbability)
	require.Equal(t, c.RewardPolicy.LuckyMin, loaded.Config.RewardPolicy.LuckyMin)
	c.RewardPolicy.BaseMean = c.VeteranMin
	c.RewardPolicy.Tiers[len(c.RewardPolicy.Tiers)-1].Mean = c.VeteranMax
	raw, err = json.Marshal(c)
	require.NoError(t, err)
	saved, err := s.SaveConfigWithRevision(f.ctx, raw, loaded.ConfigRevision)
	require.NoError(t, err)
	require.False(t, saved.Config.RewardPolicy.LuckyEnabled)
	require.Contains(t, f.setting.values[SettingKeyCheckinConfig], `"lucky_enabled":false`)
	require.Equal(t, c.RewardPolicy.BaseMean, saved.Config.RewardPolicy.BaseMean)
	require.Equal(t, c.VeteranMax, saved.Config.RewardPolicy.Tiers[len(c.RewardPolicy.Tiers)-1].Mean)
	require.Equal(t, 1, f.setting.writes)
}

func TestCheckinRewardPolicyTierAndTransaction(t *testing.T) {
	c := layeredCheckinConfig(t)
	for _, threshold := range []int64{5, 10, 20} {
		c.VeteranThreshold = decimal.NewFromInt(threshold)
		for _, tc := range []struct {
			recent   string
			wantMean int64
		}{
			{"0", 13},
			{"99.99", 13},
			{"100", 16},
			{"499.99", 16},
			{"500", 20},
			{"1999.99", 20},
			{"2000", 27},
			{"1000000", 27},
		} {
			require.Equal(t, tc.wantMean, resolveCheckinRewardMean(c, decimal.RequireFromString(tc.recent)))
		}
	}
	c.VeteranThreshold = decimal.NewFromInt(5)
	for _, tc := range []struct {
		name, total, admin, recent, tier string
		enabled                          bool
		want                             int64
	}{
		{"legacy", "20", "0", "", "veteran", false, 25},
		{"base", "5", "0", "0", "veteran", true, 12},
		{"lifetime high but inactive", "2000", "0", "0", "veteran", true, 12},
		{"high", "1999.99999999", "0.00000001", "2000", "veteran", true, 26},
		{"new", "4.99999999", "0", "", "new_funded", true, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newCheckinTestFixture(t)
			c.RewardPolicy.Enabled = tc.enabled
			c.NewcomerCaptcha = false
			f.user.TotalRecharged = decimal.RequireFromString(tc.total)
			f.stats.AdminNet = decimal.RequireFromString(tc.admin)
			if tc.recent != "" {
				recent := decimal.RequireFromString(tc.recent)
				f.stats.RecentPaidRecharge = &recent
			}
			f.setConfig(t, c)
			s.Random = func(n int64) int64 { return n / 2 }
			result, err := s.Checkin(f.ctx, 1, "", CheckinProof{}, "")
			require.NoError(t, err)
			require.Equal(t, tc.want, f.record.AmountCents)
			require.Equal(t, tc.tier, f.record.Tier)
			require.Equal(t, checkinCentsAmount(tc.want), result.Amount)
			if tc.enabled {
				require.NotNil(t, f.recentQuery)
				require.True(t, f.recentQuery.MinAdminNet.Equal(c.VeteranThreshold.Sub(f.user.TotalRecharged)))
				require.Equal(t, timezone.StartOfDay(checkinTestNow).AddDate(0, 0, -29), f.recentQuery.Start)
				require.Equal(t, checkinTestNow, f.recentQuery.End)
			} else {
				require.Nil(t, f.recentQuery)
			}
			wantSequence := []string{"begin", "lock_user", "stats", "write", "commit"}
			if tc.tier != "veteran" {
				wantSequence = []string{"begin", "lock_user", "stats", "lock_ip", "write", "commit"}
			}
			require.Equal(t, wantSequence, f.sequence)
			require.Zero(t, f.setting.reads)
			require.Zero(t, f.setting.writes)
			require.Zero(t, f.setting.valueReads)
			require.Zero(t, f.email.calls)
			require.Zero(t, f.verifyCalls)
			require.Equal(t, 1, f.attempts)
		})
	}
}

func TestCheckinRecentRechargeOnlyRequiredForDistinctVeteranRewards(t *testing.T) {
	for _, mode := range []string{"base only", "same means", "missing result", "negative result", "query failure", "already done", "later record"} {
		t.Run(mode, func(t *testing.T) {
			s, f := newCheckinTestFixture(t)
			c := layeredCheckinConfig(t)
			f.user.TotalRecharged = decimal.NewFromInt(2000)
			switch mode {
			case "base only":
				c.RewardPolicy.Tiers = []CheckinRewardTier{}
			case "same means":
				for i := range c.RewardPolicy.Tiers {
					c.RewardPolicy.Tiers[i].Mean = c.RewardPolicy.BaseMean
				}
			case "negative result":
				amount := decimal.NewFromInt(-1)
				f.stats.RecentPaidRecharge = &amount
			case "query failure":
				f.statsErr = errors.New("fixture order query failure")
			case "already done":
				amount := int64(0)
				f.stats.TodayCents = &amount
			case "later record":
				f.stats.LaterExists = true
			}
			f.setConfig(t, c)
			s.Random = func(n int64) int64 { return n / 2 }
			result, err := s.Checkin(f.ctx, 1, "", CheckinProof{}, "")
			if mode == "base only" || mode == "same means" {
				require.NoError(t, err)
				require.Nil(t, f.recentQuery)
				require.Equal(t, .12, result.Amount)
				require.Equal(t, 1, f.attempts)
			} else {
				require.NotNil(t, f.recentQuery)
				if mode == "already done" || mode == "later record" {
					require.Equal(t, "CHECKIN_ALREADY_DONE", infraerrors.Reason(err))
				} else {
					require.Equal(t, "CHECKIN_FAILED", infraerrors.Reason(err))
				}
				require.Zero(t, f.attempts, "failed or duplicate check-in must not write a reward")
			}
		})
	}
}

func TestCheckinLayeredRewardBoundsAndDistribution(t *testing.T) {
	c := layeredCheckinConfig(t)
	for _, mean := range []int64{13, 16, 20, 27} {
		calls := 0
		high := sampleCheckinLayeredReward(c, mean, func(int64) int64 {
			calls++
			return 0
		})
		require.Equal(t, int64(40), high)
		require.Equal(t, 1, calls)
		// With the default range and concentration, w=1, s=3.
		require.Equal(t, int64(10), sampleCheckinLayeredReward(c, mean, func(int64) int64 { return (mean - 10) * 3 }))
		require.Equal(t, mean-1, sampleCheckinLayeredReward(c, mean, func(int64) int64 { return 90 }))
		require.Equal(t, mean, sampleCheckinLayeredReward(c, mean, func(int64) int64 { return 91 }))
		require.Equal(t, mean+1, sampleCheckinLayeredReward(c, mean, func(int64) int64 { return 92 }))
		// Fixed seed and a six-standard-error tolerance verify the distribution.
		rng := rand.New(rand.NewPCG(42, uint64(mean)))
		const count = 40000
		var sum, highest int64
		for i := 0; i < count; i++ {
			got := sampleCheckinLayeredReward(c, mean, rng.Int64N)
			require.GreaterOrEqual(t, got, int64(10))
			require.LessOrEqual(t, got, int64(40))
			sum += got
			if got == 40 {
				highest++
			}
		}
		variance := float64((mean-10)*(40-mean))/19 + 18.0/19*(2.0/3)
		require.InDelta(t, float64(mean), float64(sum)/count, 6*math.Sqrt(variance/count))
		highProbability := float64(mean-10) / (19 * 30)
		require.InDelta(t, highProbability, float64(highest)/count, 6*math.Sqrt(highProbability*(1-highProbability)/count))
	}

	// Exhaust the tickets of small integer ranges, including asymmetric means.
	c.VeteranMin, c.VeteranMax = 10, 15
	for _, concentration := range []int{2, 3, 19, 100} {
		c.RewardPolicy.Concentration = concentration
		for mean := int64(11); mean < 15; mean++ {
			var tickets, sum int64
			sampleCheckinLayeredReward(c, mean, func(n int64) int64 { tickets = n; return 0 })
			require.Positive(t, tickets)
			for r := int64(0); r < tickets; r++ {
				calls := 0
				got := sampleCheckinLayeredReward(c, mean, func(n int64) int64 {
					calls++
					require.Equal(t, tickets, n)
					return r
				})
				require.Equal(t, 1, calls)
				require.GreaterOrEqual(t, got, c.VeteranMin)
				require.LessOrEqual(t, got, c.VeteranMax)
				sum += got
			}
			require.Equal(t, tickets*mean, sum)
		}
	}

	// Endpoint goals remain possible even if a legacy lucky flag is present.
	c.RewardPolicy.LuckyEnabled = true
	for _, mean := range []int64{10, 15} {
		require.Equal(t, mean, sampleCheckinLayeredReward(c, mean, func(int64) int64 { t.Fatal("endpoint should not draw"); return 0 }))
	}
	c.VeteranMin, c.VeteranMax = 0, 10000
	for _, mean := range []int64{1, 5000, 9999} {
		calls := 0
		got := sampleCheckinLayeredReward(c, mean, func(n int64) int64 {
			calls++
			require.Positive(t, n)
			require.LessOrEqual(t, n, int64(5001000000))
			return n - 1
		})
		require.Equal(t, 1, calls)
		require.GreaterOrEqual(t, got, c.VeteranMin)
		require.LessOrEqual(t, got, c.VeteranMax)
	}
}

func TestCheckinRewardConcentrationChangesVarianceNotMean(t *testing.T) {
	c := layeredCheckinConfig(t)
	c.RewardPolicy.LuckyEnabled = false
	moments := func(n int) (float64, float64) {
		c.RewardPolicy.Concentration = n
		rng := rand.New(rand.NewPCG(33, 44))
		const count = 10000
		var sum, squares float64
		for i := 0; i < count; i++ {
			v := float64(sampleCheckinLayeredReward(c, 20, rng.Int64N))
			sum += v
			squares += v * v
		}
		mean := sum / count
		return mean, squares/count - mean*mean
	}
	lowMean, lowVariance := moments(2)
	highMean, highVariance := moments(100)
	require.InDelta(t, 20, lowMean, 6*math.Sqrt(lowVariance/10000))
	require.InDelta(t, 20, highMean, 6*math.Sqrt(highVariance/10000))
	require.Less(t, highVariance, lowVariance/10)
}
