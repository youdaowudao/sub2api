package service

import (
	"encoding/json"
	"fmt"

	"github.com/shopspring/decimal"
)

const checkinMaxRewardTiers = 20

type CheckinRewardTier struct {
	MinRecharge decimal.Decimal
	Mean        int64 // cents
}

type CheckinRewardPolicy struct {
	Enabled       bool
	BaseMean      int64 // cents
	Tiers         []CheckinRewardTier
	Concentration int
	// Deprecated fields retained for saved JSON and older clients.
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
		VeteranMin: 1, VeteranMax: 40,
		RewardPolicy: CheckinRewardPolicy{
			Enabled: true, BaseMean: 2, Concentration: 19,
			Tiers: []CheckinRewardTier{
				{MinRecharge: decimal.NewFromInt(10), Mean: 5},
				{MinRecharge: decimal.NewFromInt(100), Mean: 13},
				{MinRecharge: decimal.NewFromInt(500), Mean: 20},
			},
			LuckyEnabled: false, LuckyProbability: 300, LuckyMin: 30,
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
	// Lucky ranges no longer affect rewards. Persist a compatible off state
	// on the next explicit save while retaining the historical numeric fields.
	p.LuckyEnabled = false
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

func validateCheckinRewardPolicy(c CheckinConfig) error {
	p := c.RewardPolicy
	if !p.Enabled {
		return nil
	}
	validMean := func(mean int64, path string) error {
		if mean < c.VeteranMin || mean > c.VeteranMax {
			return checkinConfigInvalid(path, "target average must be within the minimum and maximum reward")
		}
		return nil
	}
	if err := validMean(p.BaseMean, "reward_policy.base_mean"); err != nil {
		return err
	}
	// The first recent-recharge tier starts at zero independently of the
	// historical threshold used to identify veteran users.
	prevRecharge, prevMean := decimal.Zero, p.BaseMean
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

// sampleCheckinLayeredReward is called only with an enabled, validated config.
// Each of the endpoint and symmetric near-target distributions has mean M.
// Their integer ticket blocks yield the exact mean in one random draw.
func sampleCheckinLayeredReward(c CheckinConfig, mean int64, random func(int64) int64) int64 {
	a, b := mean-c.VeteranMin, c.VeteranMax-c.VeteranMin
	if a == 0 || a == b {
		return mean
	}
	concentration := int64(c.RewardPolicy.Concentration)
	d := min(a, b-a)
	w := (d + concentration - 1) / concentration
	s := 2*w + 1
	r := random(concentration * b * s)
	if r < a*s {
		return c.VeteranMax
	}
	if r < b*s {
		return c.VeteranMin
	}
	return mean - w + r%s
}

func checkinRechargeTotal(u CheckinUser, stats CheckinStats) decimal.Decimal {
	return u.TotalRecharged.Add(stats.AdminNet)
}
