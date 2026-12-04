package service

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/shopspring/decimal"
)

// NormalizeVideoRelayResolution accepts the relay-only resolution vocabulary.
// The existing Grok and Seedance billing resolution helpers stay unchanged.
func NormalizeVideoRelayResolution(raw string) (string, bool) {
	if resolution, ok := LookupVideoBillingResolution(raw); ok {
		return resolution, true
	}
	raw = strings.ToLower(strings.TrimSpace(raw))
	switch raw {
	case "2k":
		return "1440p", true
	case "4k", "uhd":
		return "2160p", true
	}
	digits := strings.TrimSuffix(raw, "p")
	if len(digits) < 3 || len(digits) > 4 || digits[0] < '1' || digits[0] > '9' {
		return "", false
	}
	for i := 1; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return "", false
		}
	}
	return digits + "p", true
}

// NormalizeVideoRelayResolutions normalizes and sorts the nonempty resolution
// set numerically. It never mutates the original slice.
func NormalizeVideoRelayResolutions(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("choose at least one video resolution")
	}
	result := make([]string, 0, len(raw))
	for i, value := range raw {
		resolution, ok := NormalizeVideoRelayResolution(value)
		if !ok {
			return nil, fmt.Errorf("invalid video resolution at position %d", i+1)
		}
		result = append(result, resolution)
	}
	// The canonical values consist of 3–4 digits followed by p. Sorting first
	// by length and then lexically is exactly numeric height order.
	slices.SortFunc(result, func(a, b string) int {
		if d := cmp.Compare(len(a), len(b)); d != 0 {
			return d
		}
		return cmp.Compare(a, b)
	})
	return slices.Compact(result), nil
}

// VideoRelayDurationSpec is an effective (already merged) duration setting.
// A nil or explicitly empty list uses the continuous range.
type VideoRelayDurationSpec struct {
	MinSeconds     int
	MaxSeconds     int
	DefaultSeconds int
	AllowedSeconds []int
}

// Normalize validates effective boundaries, preserving a nil or explicit empty
// list in memory. Nonempty lists define their own endpoints.
func (spec VideoRelayDurationSpec) Normalize() (VideoRelayDurationSpec, error) {
	if len(spec.AllowedSeconds) > 32 {
		return VideoRelayDurationSpec{}, fmt.Errorf("allowed_seconds supports at most 32 values")
	}
	spec.AllowedSeconds = slices.Clone(spec.AllowedSeconds)
	for _, seconds := range spec.AllowedSeconds {
		if seconds < 1 || seconds > math.MaxInt32 {
			return VideoRelayDurationSpec{}, fmt.Errorf("allowed video seconds must be between 1 and %d", math.MaxInt32)
		}
	}
	if len(spec.AllowedSeconds) > 0 {
		slices.Sort(spec.AllowedSeconds)
		spec.AllowedSeconds = slices.Compact(spec.AllowedSeconds)
		spec.MinSeconds = spec.AllowedSeconds[0]
		spec.MaxSeconds = spec.AllowedSeconds[len(spec.AllowedSeconds)-1]
	}
	if spec.MinSeconds < 1 || spec.MaxSeconds > math.MaxInt32 ||
		spec.MinSeconds > spec.DefaultSeconds || spec.DefaultSeconds > spec.MaxSeconds ||
		!spec.Allows(spec.DefaultSeconds) {
		return VideoRelayDurationSpec{}, fmt.Errorf("default video seconds must be within the allowed duration")
	}
	return spec, nil
}

// Allows reports membership in a normalized effective duration specification.
func (spec VideoRelayDurationSpec) Allows(seconds int) bool {
	if seconds < spec.MinSeconds || seconds > spec.MaxSeconds {
		return false
	}
	if len(spec.AllowedSeconds) == 0 {
		return true
	}
	_, found := slices.BinarySearch(spec.AllowedSeconds, seconds)
	return found
}

// NormalizeVideoRelayModelsBySeconds validates the model-name switch against
// its effective duration specification. An explicit empty map stays empty.
func NormalizeVideoRelayModelsBySeconds(raw map[string]string, spec VideoRelayDurationSpec) (map[string]string, error) {
	if raw == nil {
		return nil, nil
	}
	if len(raw) > 32 {
		return nil, fmt.Errorf("models_by_seconds supports at most 32 entries")
	}
	result := make(map[string]string, len(raw))
	for key, model := range raw {
		seconds, err := strconv.ParseInt(key, 10, 32)
		if err != nil || !videoRelayPositiveDigits(key) || !spec.Allows(int(seconds)) {
			return nil, fmt.Errorf("model name switch must use allowed video seconds")
		}
		model = strings.TrimSpace(model)
		if model == "" || utf8.RuneCountInString(model) > 100 {
			return nil, fmt.Errorf("video model name must contain 1 to 100 characters")
		}
		canonical := strconv.FormatInt(seconds, 10)
		if _, exists := result[canonical]; exists {
			return nil, fmt.Errorf("duplicate video model name switch for %s seconds", canonical)
		}
		result[canonical] = model
	}
	return result, nil
}

// VideoRelayModelForSeconds selects a single final model from a normalized
// switch map. It never follows a second mapping or selects another override.
func VideoRelayModelForSeconds(base string, models map[string]string, seconds int) string {
	if model, ok := models[strconv.Itoa(seconds)]; ok {
		return model
	}
	return base
}

const (
	VideoRelayPricePerSecond = "per_second"
	VideoRelayPricePerItem   = "per_item"
)

// VideoRelayPriceRule is one relay-specific price or cost interval. A pointer
// to the configured price distinguishes a missing/null price from zero.
type VideoRelayPriceRule struct {
	Resolution           string   `json:"resolution"`
	MinSeconds           int      `json:"min_seconds"`
	MaxSeconds           int      `json:"max_seconds"`
	Unit                 string   `json:"unit"`
	Price                *float64 `json:"price"`
	HasReferenceVideo    bool     `json:"has_reference_video"`
	ReferenceBillingMode string   `json:"reference_billing_mode,omitempty"`
	ReferencePrice       *float64 `json:"reference_price,omitempty"`
}

// NormalizeVideoRelayPriceRules validates all rows for costs or selling prices,
// returning a detached normalized copy in the original order. Nil means absent;
// an explicit empty list is only valid for costs (clears inherited cost rules).
func NormalizeVideoRelayPriceRules(raw []VideoRelayPriceRule, isCost bool) ([]VideoRelayPriceRule, error) {
	if raw == nil {
		return nil, nil
	}
	if len(raw) > 64 {
		if isCost {
			return nil, fmt.Errorf("cost_rules supports at most 64 rows")
		}
		return nil, fmt.Errorf("video_rules supports at most 64 rows")
	}
	if len(raw) == 0 && !isCost {
		return nil, fmt.Errorf("add at least one video selling price rule")
	}
	result := slices.Clone(raw)
	for i := range result {
		row := &result[i]
		if row.Resolution != "" {
			normalized, ok := NormalizeVideoRelayResolution(row.Resolution)
			if !ok {
				return nil, fmt.Errorf("video price rule %d: invalid resolution", i+1)
			}
			row.Resolution = normalized
		}
		if row.MinSeconds < 1 || row.MaxSeconds < row.MinSeconds || row.MaxSeconds > math.MaxInt32 {
			return nil, fmt.Errorf("video price rule %d: invalid duration interval", i+1)
		}
		if row.Price == nil || !isCost && *row.Price <= 0 {
			return nil, fmt.Errorf("video price rule %d: a price is required (selling prices must be positive)", i+1)
		}
		if err := row.validateReferencePricing(isCost); err != nil {
			return nil, fmt.Errorf("video price rule %d: %w", i+1, err)
		}
		if _, _, err := row.baseAmount(row.MaxSeconds, 1); err != nil {
			return nil, fmt.Errorf("video price rule %d: %w", i+1, err)
		}
		price := *row.Price
		row.Price = &price
		if row.ReferencePrice != nil {
			v := *row.ReferencePrice
			row.ReferencePrice = &v
		}
	}
	// Check overlap in each resolution/reference bucket, preserving the saved
	// order of the original rows.
	indices := make([]int, len(result))
	for i := range indices {
		indices[i] = i
	}
	slices.SortFunc(indices, func(i, j int) int {
		a, b := result[i], result[j]
		if a.HasReferenceVideo != b.HasReferenceVideo {
			if !a.HasReferenceVideo {
				return -1
			}
			return 1
		}
		if d := cmp.Compare(a.Resolution, b.Resolution); d != 0 {
			return d
		}
		return cmp.Compare(a.MinSeconds, b.MinSeconds)
	})
	for i := 1; i < len(indices); i++ {
		prev, curr := result[indices[i-1]], result[indices[i]]
		if prev.HasReferenceVideo == curr.HasReferenceVideo && prev.Resolution == curr.Resolution &&
			curr.MinSeconds <= prev.MaxSeconds {
			return nil, fmt.Errorf("video price rules %d and %d overlap", indices[i-1]+1, indices[i]+1)
		}
	}
	return result, nil
}

// MatchVideoRelayPriceRule finds the applicable row in normalized rules. An
// exact resolution takes precedence over an applicable wildcard resolution.
func MatchVideoRelayPriceRule(rules []VideoRelayPriceRule, resolution string, seconds int, hasReferenceVideo bool) *VideoRelayPriceRule {
	resolution, valid := NormalizeVideoRelayResolution(resolution)
	if !valid {
		return nil
	}
	var wildcard *VideoRelayPriceRule
	for i := range rules {
		rule := &rules[i]
		if rule.HasReferenceVideo != hasReferenceVideo || seconds < rule.MinSeconds || seconds > rule.MaxSeconds {
			continue
		}
		if rule.Resolution == resolution {
			return rule
		}
		if rule.Resolution == "" {
			wildcard = rule
		}
	}
	return wildcard
}

// EstimateVideoRelayCost converts the applicable cost rule into the optional
// per-order snapshot. No matching rule is unknown, not a known zero. A malformed
// matched rule returns an error rather than silently treating it as unknown.
func EstimateVideoRelayCost(rules []VideoRelayPriceRule, resolution string, seconds int, hasReferenceVideo bool) (*float64, error) {
	rule := MatchVideoRelayPriceRule(rules, resolution, seconds, hasReferenceVideo)
	if rule == nil || rule.ReferenceBillingMode != "" {
		return nil, nil
	}
	_, amount, err := rule.Amount(seconds, 1)
	if err != nil {
		return nil, err
	}
	return &amount, nil
}

const videoRelayUsageAmountLimit = 10000000000

// Amount calculates the multiplier-before total and the quantized charge (or
// cost with multiplier 1). Validate both the exact decimal result and the
// float64 representation passed to the task and usage record SQL.
func (rule VideoRelayPriceRule) Amount(seconds int, multiplier float64) (total, actual float64, err error) {
	if rule.ReferenceBillingMode != "" || rule.ReferencePrice != nil {
		return 0, 0, fmt.Errorf("dynamic reference pricing requires a reference budget")
	}
	return rule.baseAmount(seconds, multiplier)
}
func (rule VideoRelayPriceRule) baseAmount(seconds int, multiplier float64) (total, actual float64, err error) {
	if rule.Price == nil || !videoRelayFiniteNonnegative(*rule.Price) ||
		!videoRelayFiniteNonnegative(multiplier) || seconds < 1 ||
		seconds < rule.MinSeconds || seconds > rule.MaxSeconds || seconds > math.MaxInt32 {
		return 0, 0, fmt.Errorf("invalid video price, duration or multiplier")
	}
	base := decimal.NewFromFloat(*rule.Price)
	switch rule.Unit {
	case VideoRelayPricePerSecond:
		base = base.Mul(decimal.NewFromInt(int64(seconds)))
	case VideoRelayPricePerItem:
	default:
		return 0, 0, fmt.Errorf("video price unit must be per_second or per_item")
	}
	total, _, err = videoRelaySQLAmount(base)
	if err != nil {
		return 0, 0, err
	}
	_, actual, err = videoRelaySQLAmount(base.Mul(decimal.NewFromFloat(multiplier)))
	if err != nil {
		return 0, 0, err
	}
	return total, actual, nil
}

func videoRelayFiniteNonnegative(value float64) bool {
	return value >= 0 && !math.IsNaN(value) && !math.IsInf(value, 0)
}

func videoRelaySQLAmount(amount decimal.Decimal) (float64, float64, error) {
	limit := decimal.NewFromInt(videoRelayUsageAmountLimit)
	if amount.IsNegative() || amount.GreaterThanOrEqual(limit) ||
		amount.Round(UsageBillingMonetaryScale).GreaterThanOrEqual(limit) {
		return 0, 0, fmt.Errorf("video amount must be nonnegative and below %d after rounding", int64(videoRelayUsageAmountLimit))
	}
	value, _ := amount.Float64()
	quantized := QuantizeUsageBillingAmount(value)
	if !videoRelayFiniteNonnegative(value) || value >= videoRelayUsageAmountLimit ||
		!videoRelayFiniteNonnegative(quantized) || quantized >= videoRelayUsageAmountLimit {
		return 0, 0, fmt.Errorf("video amount exceeds the stored precision")
	}
	return value, quantized, nil
}
