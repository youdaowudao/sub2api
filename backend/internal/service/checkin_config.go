package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/shopspring/decimal"
)

const SettingKeyCheckinConfig = "checkin_config"

// Reward values are integral cents internally. The threshold retains decimal
// precision because existing recharge and administrator adjustment data do.
type CheckinConfig struct {
	Enabled                 bool                `json:"enabled"`
	VeteranThreshold        decimal.Decimal     `json:"veteran_threshold"`
	VeteranMin              int64               `json:"veteran_min"`
	VeteranMax              int64               `json:"veteran_max"`
	NewcomerMin             int64               `json:"newcomer_min"`
	NewcomerMax             int64               `json:"newcomer_max"`
	NewcomerCap             int64               `json:"newcomer_cap"`
	NewcomerAfterCap        int64               `json:"newcomer_after_cap"`
	NewcomerCaptcha         bool                `json:"newcomer_captcha"`
	MinAccountAgeDays       int                 `json:"min_account_age_days"`
	IPDailyLimit            int                 `json:"ip_daily_limit"`
	EmailVerifyEnabled      bool                `json:"email_verify_enabled"`
	EmailVerifyFirst        int                 `json:"email_verify_first"`
	EmailVerifyEvery        int                 `json:"email_verify_every"`
	EmailVerifySkipReserved bool                `json:"email_verify_skip_reserved"`
	RewardPolicy            CheckinRewardPolicy `json:"reward_policy"`
}

func defaultCheckinConfig() CheckinConfig {
	// Preserve the original inactive default for old/missing policies. The
	// explicit recommended preset may have a different reward range.
	policy := CheckinRewardPolicy{
		Enabled: false, BaseMean: 13, Concentration: 19,
		Tiers: []CheckinRewardTier{
			{MinRecharge: decimal.NewFromInt(100), Mean: 16},
			{MinRecharge: decimal.NewFromInt(500), Mean: 20},
			{MinRecharge: decimal.NewFromInt(2000), Mean: 27},
		},
		LuckyEnabled: false, LuckyProbability: 300, LuckyMin: 30,
	}
	return CheckinConfig{RewardPolicy: policy, VeteranThreshold: decimal.NewFromInt(20), VeteranMin: 5, VeteranMax: 30, NewcomerMin: 1, NewcomerMax: 5, NewcomerCap: 5, NewcomerAfterCap: 1, NewcomerCaptcha: true, MinAccountAgeDays: 1, IPDailyLimit: 3, EmailVerifyFirst: 3, EmailVerifyEvery: 7, EmailVerifySkipReserved: true}
}

func checkinCentsString(cents int64) string  { return decimal.New(cents, -2).StringFixed(2) }
func checkinCentsAmount(cents int64) float64 { return decimal.New(cents, -2).InexactFloat64() }

// MarshalJSON writes currency amounts as decimal JSON numbers, not cents or strings.
func checkinAmountJSON(cents int64) json.Number { return json.Number(checkinCentsString(cents)) }

func (c CheckinConfig) MarshalJSON() ([]byte, error) {
	amount := checkinAmountJSON
	return json.Marshal(map[string]any{
		"enabled": c.Enabled, "veteran_threshold": json.Number(c.VeteranThreshold.StringFixed(2)),
		"veteran_min": amount(c.VeteranMin), "veteran_max": amount(c.VeteranMax),
		"newcomer_min": amount(c.NewcomerMin), "newcomer_max": amount(c.NewcomerMax), "newcomer_cap": amount(c.NewcomerCap), "newcomer_after_cap": amount(c.NewcomerAfterCap),
		"newcomer_captcha": c.NewcomerCaptcha, "min_account_age_days": c.MinAccountAgeDays, "ip_daily_limit": c.IPDailyLimit,
		"email_verify_enabled": c.EmailVerifyEnabled, "email_verify_first": c.EmailVerifyFirst, "email_verify_every": c.EmailVerifyEvery, "email_verify_skip_reserved": c.EmailVerifySkipReserved, "reward_policy": c.RewardPolicy,
	})
}

var checkinAmountPattern = regexp.MustCompile(`^\d+(\.\d{1,2})?$`)
var checkinIntegerPattern = regexp.MustCompile(`^\d+$`)

func checkinConfigInvalid(field, reason string) error {
	return infraerrors.BadRequest("CHECKIN_CONFIG_INVALID", fmt.Sprintf("%s: %s", field, reason)).WithMetadata(map[string]string{"field": field})
}

func readCheckinConfig(values map[string]string) (CheckinConfig, error) {
	raw, ok := values[SettingKeyCheckinConfig]
	if !ok {
		return defaultCheckinConfig(), nil
	}
	return parseCheckinConfig([]byte(raw), false)
}

// A saved legacy object is still readable. Administrative writes must carry
// the expanded configuration so an old form cannot silently disable layering.
func parseCheckinConfig(raw []byte, requirePolicy bool) (CheckinConfig, error) {
	fields, err := parseCheckinFields(raw, "config")
	if err != nil {
		return CheckinConfig{}, err
	}
	var c CheckinConfig
	boolean, amount, integer := fields.boolean, fields.amount, fields.integer
	for _, f := range []struct {
		k string
		v *bool
	}{{"enabled", &c.Enabled}, {"newcomer_captcha", &c.NewcomerCaptcha}, {"email_verify_enabled", &c.EmailVerifyEnabled}, {"email_verify_skip_reserved", &c.EmailVerifySkipReserved}} {
		if e := boolean(f.k, f.v); e != nil {
			return c, e
		}
	}
	c.VeteranThreshold, err = amount("veteran_threshold", 1000000)
	if err != nil {
		return c, err
	}
	for _, f := range []struct {
		k string
		v *int64
	}{{"veteran_min", &c.VeteranMin}, {"veteran_max", &c.VeteranMax}, {"newcomer_min", &c.NewcomerMin}, {"newcomer_max", &c.NewcomerMax}, {"newcomer_cap", &c.NewcomerCap}, {"newcomer_after_cap", &c.NewcomerAfterCap}} {
		n, e := amount(f.k, 100)
		if e != nil {
			return c, e
		}
		*f.v = n.Shift(2).IntPart()
	}
	for _, f := range []struct {
		k        string
		v        *int
		min, max int
	}{{"min_account_age_days", &c.MinAccountAgeDays, 0, 3650}, {"ip_daily_limit", &c.IPDailyLimit, 0, 1000}, {"email_verify_first", &c.EmailVerifyFirst, 1, 3650}, {"email_verify_every", &c.EmailVerifyEvery, 0, 3650}} {
		if e := integer(f.k, f.v, f.min, f.max); e != nil {
			return c, e
		}
	}
	if c.VeteranMin > c.VeteranMax {
		return c, checkinConfigInvalid("veteran_min", "must not exceed veteran_max")
	}
	if c.NewcomerMin > c.NewcomerMax {
		return c, checkinConfigInvalid("newcomer_min", "must not exceed newcomer_max")
	}
	policyRaw, hasPolicy := fields.values["reward_policy"]
	if hasPolicy {
		if len(fields.values) != 16 {
			return c, checkinConfigInvalid("config", "must contain exactly the supported configuration fields")
		}
		c.RewardPolicy, err = parseCheckinRewardPolicy(policyRaw)
		if err != nil {
			return c, err
		}
		if err = validateCheckinRewardPolicy(c); err != nil {
			return c, err
		}
	} else {
		if len(fields.values) != 15 {
			return c, checkinConfigInvalid("config", "must contain exactly the supported configuration fields")
		}
		if requirePolicy {
			return c, checkinConfigInvalid("reward_policy", "missing reward settings; reload check-in settings and try again")
		}
		c.RewardPolicy = defaultCheckinConfig().RewardPolicy
	}
	return c, nil
}

// Reuse the precise legacy validation for each configuration object.
type checkinConfigFields struct {
	values map[string]json.RawMessage
	path   string
}

func parseCheckinFields(raw []byte, path string) (checkinConfigFields, error) {
	fields := checkinConfigFields{path: path}
	if err := json.Unmarshal(raw, &fields.values); err != nil || fields.values == nil {
		return fields, checkinConfigInvalid(path, "must be a JSON object")
	}
	return fields, nil
}

func (f checkinConfigFields) field(key string) string {
	if f.path == "config" {
		return key
	}
	return f.path + "." + key
}

func (f checkinConfigFields) boolean(key string, dst *bool) error {
	switch string(bytes.TrimSpace(f.values[key])) {
	case "true":
		*dst = true
	case "false":
		*dst = false
	default:
		return checkinConfigInvalid(f.field(key), "must be a boolean")
	}
	return nil
}

func (f checkinConfigFields) amount(key string, maxValue int64) (decimal.Decimal, error) {
	b := bytes.TrimSpace(f.values[key])
	if !checkinAmountPattern.Match(b) {
		return decimal.Zero, checkinConfigInvalid(f.field(key), "must be a nonnegative number with at most two decimal places")
	}
	var number json.Number
	if err := json.Unmarshal(b, &number); err != nil {
		return decimal.Zero, checkinConfigInvalid(f.field(key), "must be a JSON number")
	}
	n, err := decimal.NewFromString(number.String())
	if err != nil || n.GreaterThan(decimal.NewFromInt(maxValue)) {
		return decimal.Zero, checkinConfigInvalid(f.field(key), fmt.Sprintf("must be between 0 and %d", maxValue))
	}
	return decimal.RequireFromString(n.String()), nil
}

func (f checkinConfigFields) integer(key string, dst *int, low, high int) error {
	b := bytes.TrimSpace(f.values[key])
	if !checkinIntegerPattern.Match(b) {
		return checkinConfigInvalid(f.field(key), "must be an integer")
	}
	n, err := strconv.ParseInt(string(b), 10, 64)
	if err != nil || n < int64(low) || n > int64(high) {
		return checkinConfigInvalid(f.field(key), fmt.Sprintf("must be between %d and %d", low, high))
	}
	*dst = int(n)
	return nil
}
