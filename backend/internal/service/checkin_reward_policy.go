package service

import (
	"encoding/json"
	"fmt"

	"github.com/shopspring/decimal"
)

const (
	checkinRewardProbabilityScale = int64(10000)
	checkinMaxRewardTiers         = 20
)

type CheckinRewardTier struct {
	MinRecharge decimal.Decimal
	Mean        int64 // cents
}

type CheckinRewardPolicy struct {
	Enabled          bool
	BaseMean         int64 // cents
	Tiers            []CheckinRewardTier
	Concentration    int
	LuckyEnabled     bool
	LuckyProbability int64 // basis points (3% = 300)
	LuckyMin         int64 // cents
}

type CheckinRewardPreset struct {
	VeteranMin   int64
	VeteranMax   int64
	RewardPolicy CheckinRewardPolicy
}

func recommendedCheckinRewardPreset() CheckinRewardPreset {
	return CheckinRewardPreset{
		VeteranMin: 10, VeteranMax: 40,
		RewardPolicy: CheckinRewardPolicy{
			Enabled: true, BaseMean: 13, Concentration: 19,
			Tiers: []CheckinRewardTier{
				{MinRecharge: decimal.NewFromInt(100), Mean: 16},
				{MinRecharge: decimal.NewFromInt(500), Mean: 20},
				{MinRecharge: decimal.NewFromInt(2000), Mean: 27},
			},
			LuckyEnabled: true, LuckyProbability: 300, LuckyMin: 30,
		},
	}
}

func (t CheckinRewardTier) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]any{
		"min_recharge": json.Number(t.MinRecharge.StringFixed(2)), "mean": checkinAmountJSON(t.Mean),
	})
}

func (p CheckinRewardPolicy) MarshalJSON() ([]byte, error) {
	tiers := p.Tiers
	if tiers == nil {
		tiers = []CheckinRewardTier{}
	}
	return json.Marshal(map[string]any{
		"enabled": p.Enabled, "base_mean": checkinAmountJSON(p.BaseMean), "tiers": tiers,
		"concentration": p.Concentration, "lucky_enabled": p.LuckyEnabled,
		"lucky_probability": checkinAmountJSON(p.LuckyProbability), "lucky_min": checkinAmountJSON(p.LuckyMin),
	})
}

func (p CheckinRewardPreset) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]any{
		"veteran_min": checkinAmountJSON(p.VeteranMin), "veteran_max": checkinAmountJSON(p.VeteranMax), "reward_policy": p.RewardPolicy,
	})
}

func parseCheckinRewardPolicy(raw []byte) (CheckinRewardPolicy, error) {
	var p CheckinRewardPolicy
	fields, err := parseCheckinFields(raw, "reward_policy")
	if err != nil {
		return p, err
	}
	if len(fields.values) != 7 {
		return p, checkinConfigInvalid("reward_policy", "must contain exactly the supported reward fields")
	}
	if err = fields.boolean("enabled", &p.Enabled); err != nil {
		return p, err
	}
	if err = fields.boolean("lucky_enabled", &p.LuckyEnabled); err != nil {
		return p, err
	}
	for _, f := range []struct {
		key string
		dst *int64
	}{{"base_mean", &p.BaseMean}, {"lucky_min", &p.LuckyMin}, {"lucky_probability", &p.LuckyProbability}} {
		n, e := fields.amount(f.key, 100)
		if e != nil {
			return p, e
		}
		*f.dst = n.Shift(2).IntPart()
	}
	if err = fields.integer("concentration", &p.Concentration, 2, 100); err != nil {
		return p, err
	}
	var rows []json.RawMessage
	if err = json.Unmarshal(fields.values["tiers"], &rows); err != nil || rows == nil || len(rows) >= checkinMaxRewardTiers {
		return p, checkinConfigInvalid("reward_policy.tiers", "must be an array with at most 19 additional tiers")
	}
	p.Tiers = make([]CheckinRewardTier, 0, len(rows))
	for i, rawTier := range rows {
		path := fmt.Sprintf("reward_policy.tiers[%d]", i)
		f, e := parseCheckinFields(rawTier, path)
		if e != nil {
			return p, e
		}
		if len(f.values) != 2 {
			return p, checkinConfigInvalid(path, "must contain exactly min_recharge and mean")
		}
		minRecharge, e := f.amount("min_recharge", 1000000)
		if e != nil {
			return p, e
		}
		mean, e := f.amount("mean", 100)
		if e != nil {
			return p, e
		}
		p.Tiers = append(p.Tiers, CheckinRewardTier{MinRecharge: minRecharge, Mean: mean.Shift(2).IntPart()})
	}
	return p, nil
}

// ordinaryRewardParameters represents the probability of success a/b for
// each Bernoulli draw, after including the lucky branch in the target mean.
// All arithmetic is integral; valid inputs have b <= 200,000,000.
func ordinaryRewardParameters(c CheckinConfig, mean int64) (upper, a, b int64) {
	upper = c.VeteranMax
	q := int64(0)
	luckyContribution := int64(0)
	if c.RewardPolicy.LuckyEnabled {
		q = c.RewardPolicy.LuckyProbability
		upper = c.RewardPolicy.LuckyMin - 1
		luckyContribution = q * (c.RewardPolicy.LuckyMin + c.VeteranMax)
	}
	d := 2 * (checkinRewardProbabilityScale - q)
	a = 2*checkinRewardProbabilityScale*mean - luckyContribution - d*c.VeteranMin
	b = d * (upper - c.VeteranMin)
	return
}

func validateCheckinRewardPolicy(c CheckinConfig) error {
	p := c.RewardPolicy
	if !p.Enabled {
		return nil
	}
	if p.LuckyEnabled {
		if p.LuckyProbability <= 0 || p.LuckyProbability >= checkinRewardProbabilityScale {
			return checkinConfigInvalid("reward_policy.lucky_probability", "must be greater than 0 and less than 100 when lucky rewards are enabled")
		}
		if p.LuckyMin <= c.VeteranMin || p.LuckyMin > c.VeteranMax {
			return checkinConfigInvalid("reward_policy.lucky_min", "must exceed the veteran minimum and not exceed the veteran maximum")
		}
	}
	validMean := func(mean int64, path string) error {
		_, a, b := ordinaryRewardParameters(c, mean)
		if a < 0 || a > b {
			return checkinConfigInvalid(path, "target average cannot be achieved within the reward ranges and lucky probability")
		}
		return nil
	}
	if err := validMean(p.BaseMean, "reward_policy.base_mean"); err != nil {
		return err
	}
	prevRecharge, prevMean := c.VeteranThreshold, p.BaseMean
	for i, tier := range p.Tiers {
		path := fmt.Sprintf("reward_policy.tiers[%d]", i)
		if !tier.MinRecharge.GreaterThan(prevRecharge) {
			return checkinConfigInvalid(path+".min_recharge", "must exceed the previous recharge threshold")
		}
		if tier.Mean < prevMean {
			return checkinConfigInvalid(path+".mean", "must not be less than the previous average reward")
		}
		if err := validMean(tier.Mean, path+".mean"); err != nil {
			return err
		}
		prevRecharge, prevMean = tier.MinRecharge, tier.Mean
	}
	return nil
}

func resolveCheckinRewardMean(c CheckinConfig, recharge decimal.Decimal) int64 {
	mean := c.RewardPolicy.BaseMean
	for _, tier := range c.RewardPolicy.Tiers {
		if recharge.LessThan(tier.MinRecharge) {
			break
		}
		mean = tier.Mean
	}
	return mean
}

// sampleCheckinLayeredReward is called only with an enabled, validated
// configuration. The credit is integral cents; unbiased stochastic rounding
// preserves the configured unconditional mean for every permitted span and n.
func sampleCheckinLayeredReward(c CheckinConfig, mean int64, random func(int64) int64) int64 {
	p := c.RewardPolicy
	if p.LuckyEnabled && random(checkinRewardProbabilityScale) < p.LuckyProbability {
		return p.LuckyMin + random(c.VeteranMax-p.LuckyMin+1)
	}
	upper, a, b := ordinaryRewardParameters(c, mean)
	if a == 0 || upper == c.VeteranMin {
		return c.VeteranMin
	}
	if a == b {
		return upper
	}
	n := int64(p.Concentration)
	var k int64
	for i := int64(0); i < n; i++ {
		if random(b) < a {
			k++
		}
	}
	scaled := (upper - c.VeteranMin) * k
	reward, remainder := c.VeteranMin+scaled/n, scaled%n
	if remainder != 0 && random(n) < remainder {
		reward++
	}
	return reward
}

func checkinRechargeTotal(u CheckinUser, stats CheckinStats) decimal.Decimal {
	return u.TotalRecharged.Add(stats.AdminNet)
}
