//go:build unit

package service

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVideoRelayResolutionNormalizationIsSpecificToRelay(t *testing.T) {
	for raw, want := range map[string]string{
		" SD ": "480p", "HD": "720p", "full_hd": "1080p", "full-hd": "1080p", "fhd": "1080p",
		"2K": "1440p", "UHD": "2160p", " 4k ": "2160p", "1440P": "1440p", "9999": "9999p", "100": "100p",
	} {
		got, ok := NormalizeVideoRelayResolution(raw)
		require.True(t, ok, raw)
		require.Equal(t, want, got, raw)
	}
	for _, raw := range []string{"", "1080i", "4Kp", "0p", "099p", "10000p", "99p", "100.5p", "1080 p", "一二三p"} {
		_, ok := NormalizeVideoRelayResolution(raw)
		require.False(t, ok, raw)
	}
	input := []string{"2160", "sd", "720p", "HD", "2k", "100p", "999"}
	got, err := NormalizeVideoRelayResolutions(input)
	require.NoError(t, err)
	require.Equal(t, []string{"100p", "480p", "720p", "999p", "1440p", "2160p"}, got)
	require.Equal(t, "2160", input[0])
	_, err = NormalizeVideoRelayResolutions(nil)
	require.Error(t, err)
	_, err = NormalizeVideoRelayResolutions([]string{"720p", "bad"})
	require.Error(t, err)

	for _, raw := range []string{"2k", "4k", "uhd", "1440p", "2160p"} {
		_, ok := LookupVideoBillingResolution(raw)
		require.False(t, ok, "do not extend Grok/Seedance billing resolution: %s", raw)
	}
}

func TestVideoRelayEffectiveDurationAndModelSwitch(t *testing.T) {
	input := VideoRelayDurationSpec{MinSeconds: 1, MaxSeconds: 99, DefaultSeconds: 10, AllowedSeconds: []int{10, 5, 10, math.MaxInt32}}
	normalized, err := input.Normalize()
	require.NoError(t, err)
	require.Equal(t, []int{5, 10, math.MaxInt32}, normalized.AllowedSeconds)
	require.Equal(t, 5, normalized.MinSeconds)
	require.Equal(t, math.MaxInt32, normalized.MaxSeconds)
	require.Equal(t, 10, input.AllowedSeconds[0])
	require.True(t, normalized.Allows(math.MaxInt32))
	require.True(t, normalized.Allows(5))
	require.False(t, normalized.Allows(6))
	require.False(t, normalized.Allows(0))
	require.False(t, normalized.Allows(math.MaxInt32+1))

	for _, invalid := range []VideoRelayDurationSpec{
		{MinSeconds: 0, MaxSeconds: 20, DefaultSeconds: 5},
		{MinSeconds: 10, MaxSeconds: 5, DefaultSeconds: 6},
		{MinSeconds: 1, MaxSeconds: math.MaxInt32 + 1, DefaultSeconds: 5},
		{AllowedSeconds: []int{5, 10}, DefaultSeconds: 6},
		{AllowedSeconds: []int{5, 0}, DefaultSeconds: 5},
		{AllowedSeconds: []int{math.MaxInt32 + 1}, DefaultSeconds: math.MaxInt32 + 1},
	} {
		_, err := invalid.Normalize()
		require.Error(t, err)
	}
	for _, allowed := range [][]int{nil, {}} {
		continuous, err := (VideoRelayDurationSpec{MinSeconds: 5, MaxSeconds: 15, DefaultSeconds: 10, AllowedSeconds: allowed}).Normalize()
		require.NoError(t, err)
		require.Equal(t, allowed, continuous.AllowedSeconds)
		require.True(t, continuous.Allows(6))
		require.False(t, continuous.Allows(16))
	}
	raw := map[string]string{"05": "  model-5s ", "10": "model-10s"}
	models, err := NormalizeVideoRelayModelsBySeconds(raw, normalized)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"5": "model-5s", "10": "model-10s"}, models)
	require.Equal(t, "  model-5s ", raw["05"])
	require.Equal(t, "model-5s", VideoRelayModelForSeconds("base", models, 5))
	require.Equal(t, "model-10s", VideoRelayModelForSeconds("model-5s", models, 10))
	require.Equal(t, "base", VideoRelayModelForSeconds("base", models, math.MaxInt32))
	for _, invalid := range []map[string]string{
		{"6": "model"}, {"0": "model"}, {"2147483648": "model"}, {"5.0": "model"}, {"+5": "model"},
		{"5": ""}, {"5": strings.Repeat("模", 101)}, {"05": "one", "5": "two"},
	} {
		_, err := NormalizeVideoRelayModelsBySeconds(invalid, normalized)
		require.Error(t, err)
	}
	models, err = NormalizeVideoRelayModelsBySeconds(map[string]string{}, normalized)
	require.NoError(t, err)
	require.NotNil(t, models)
	require.Empty(t, models)
	models, err = NormalizeVideoRelayModelsBySeconds(nil, normalized)
	require.NoError(t, err)
	require.Nil(t, models)
}

func TestVideoRelayPriceRuleValidationAndMatch(t *testing.T) {
	perSecond, item, zero := 0.48, 7.20, 0.0
	raw := []VideoRelayPriceRule{
		{MinSeconds: 1, MaxSeconds: 30, Unit: VideoRelayPricePerSecond, Price: &perSecond},
		{Resolution: " HD ", MinSeconds: 15, MaxSeconds: 15, Unit: VideoRelayPricePerItem, Price: &item},
		{Resolution: "720", MinSeconds: 15, MaxSeconds: 15, Unit: VideoRelayPricePerItem, Price: &item, HasReferenceVideo: true},
		{Resolution: "720p", MinSeconds: 16, MaxSeconds: 20, Unit: VideoRelayPricePerItem, Price: &item},
	}
	rules, err := NormalizeVideoRelayPriceRules(raw, false)
	require.NoError(t, err)
	require.Equal(t, "720p", rules[1].Resolution)
	require.Equal(t, " HD ", raw[1].Resolution)
	require.NotSame(t, raw[0].Price, rules[0].Price)
	for _, tc := range []struct {
		resolution string
		seconds    int
		ref        bool
		index      int
	}{
		{"720p", 15, false, 1}, {"hd", 5, false, 0},
		{"720p", 15, true, 2}, {"720p", 16, false, 3}, {"720p", 20, false, 3},
		{"720p", 21, false, 0}, {"1080p", 15, false, 0},
		{"1080p", 15, true, -1}, {"720p", 14, true, -1},
		{"720p", 31, false, -1}, {"bad", 15, false, -1},
	} {
		matched := MatchVideoRelayPriceRule(rules, tc.resolution, tc.seconds, tc.ref)
		if tc.index < 0 {
			require.Nil(t, matched)
		} else {
			require.Same(t, &rules[tc.index], matched)
		}
	}
	for _, tc := range []struct {
		raw  []VideoRelayPriceRule
		cost bool
	}{
		{[]VideoRelayPriceRule{}, false},
		{[]VideoRelayPriceRule{{MinSeconds: 1, MaxSeconds: 5, Unit: VideoRelayPricePerSecond}}, true},
		{[]VideoRelayPriceRule{{MinSeconds: 1, MaxSeconds: 5, Unit: VideoRelayPricePerSecond, Price: &zero}}, false},
		{[]VideoRelayPriceRule{{MinSeconds: 1, MaxSeconds: 5, Unit: "bad", Price: &item}}, true},
		{[]VideoRelayPriceRule{{MinSeconds: 0, MaxSeconds: 5, Unit: VideoRelayPricePerItem, Price: &item}}, true},
		{[]VideoRelayPriceRule{{MinSeconds: 6, MaxSeconds: 5, Unit: VideoRelayPricePerItem, Price: &item}}, true},
		{[]VideoRelayPriceRule{{MinSeconds: 1, MaxSeconds: math.MaxInt32 + 1, Unit: VideoRelayPricePerItem, Price: &item}}, true},
		{[]VideoRelayPriceRule{{Resolution: "bad", MinSeconds: 1, MaxSeconds: 5, Unit: VideoRelayPricePerItem, Price: &item}}, true},
		{[]VideoRelayPriceRule{raw[1], raw[1]}, false},
		{[]VideoRelayPriceRule{raw[0], {MinSeconds: 30, MaxSeconds: 31, Unit: VideoRelayPricePerItem, Price: &item}}, false},
	} {
		_, err := NormalizeVideoRelayPriceRules(tc.raw, tc.cost)
		require.Error(t, err)
	}
	for _, value := range []float64{-1, math.NaN(), math.Inf(1), math.Inf(-1), 10000000000} {
		_, err := NormalizeVideoRelayPriceRules([]VideoRelayPriceRule{{MinSeconds: 1, MaxSeconds: 5, Unit: VideoRelayPricePerItem, Price: &value}}, true)
		require.Error(t, err)
	}
	for _, rawJSON := range []string{
		`[{"min_seconds":1,"max_seconds":5,"unit":"per_item"}]`,
		`[{"min_seconds":1,"max_seconds":5,"unit":"per_item","price":null}]`,
	} {
		var input []VideoRelayPriceRule
		require.NoError(t, json.Unmarshal([]byte(rawJSON), &input))
		_, err := NormalizeVideoRelayPriceRules(input, true)
		require.Error(t, err)
	}
	absent, err := NormalizeVideoRelayPriceRules(nil, false)
	require.NoError(t, err)
	require.Nil(t, absent)
	cleared, err := NormalizeVideoRelayPriceRules([]VideoRelayPriceRule{}, true)
	require.NoError(t, err)
	require.NotNil(t, cleared)
	require.Empty(t, cleared)
	costs, err := NormalizeVideoRelayPriceRules([]VideoRelayPriceRule{{MinSeconds: 1, MaxSeconds: 5, Unit: VideoRelayPricePerItem, Price: &zero}}, true)
	require.NoError(t, err)
	matched := MatchVideoRelayPriceRule(costs, "720p", 5, false)
	require.NotNil(t, matched)
	require.NotNil(t, matched.Price)
	require.Zero(t, *matched.Price)
	require.Nil(t, MatchVideoRelayPriceRule(costs, "720p", 6, false))
	unknown, err := EstimateVideoRelayCost(nil, "720p", 5, false)
	require.NoError(t, err)
	require.Nil(t, unknown)
	unknown, err = EstimateVideoRelayCost(costs, "720p", 6, false)
	require.NoError(t, err)
	require.Nil(t, unknown)
	known, err := EstimateVideoRelayCost(costs, "720p", 5, false)
	require.NoError(t, err)
	require.NotNil(t, known)
	require.Zero(t, *known)
	known, err = EstimateVideoRelayCost(rules, "720p", 5, false)
	require.NoError(t, err)
	require.Equal(t, 2.40, *known)
	_, err = EstimateVideoRelayCost([]VideoRelayPriceRule{{MinSeconds: 1, MaxSeconds: 5, Unit: VideoRelayPricePerItem}}, "720p", 5, false)
	require.Error(t, err)
}

func TestVideoRelayRuleAmountsAndUsagePrecision(t *testing.T) {
	perItem, perSecond := 7.20, 0.48
	for _, tc := range []struct {
		price                     float64
		unit                      string
		seconds                   int
		multiplier, total, actual float64
	}{
		{perItem, VideoRelayPricePerItem, 15, 1, 7.20, 7.20},
		{perSecond, VideoRelayPricePerSecond, 15, 1, 7.20, 7.20},
		{perItem, VideoRelayPricePerItem, 5, 2, 7.20, 14.40},
		{perSecond, VideoRelayPricePerSecond, 5, 2, 2.40, 4.80},
		{perSecond, VideoRelayPricePerSecond, 5, 0, 2.40, 0},
		{0, VideoRelayPricePerItem, 5, 1, 0, 0},
		{0.000000005, VideoRelayPricePerItem, 1, 1, 0.000000005, 0.00000001},
		{9999999999, VideoRelayPricePerItem, 1, 1, 9999999999, 9999999999},
	} {
		rule := VideoRelayPriceRule{MinSeconds: 1, MaxSeconds: 15, Price: &tc.price, Unit: tc.unit}
		total, actual, err := rule.Amount(tc.seconds, tc.multiplier)
		require.NoError(t, err)
		require.Equal(t, tc.total, total)
		require.Equal(t, tc.actual, actual)
	}
	for _, tc := range []struct {
		price      float64
		unit       string
		seconds    int
		multiplier float64
	}{
		{10000000000, VideoRelayPricePerItem, 1, 1},
		{2000000000, VideoRelayPricePerSecond, 5, 1},
		{5000000000, VideoRelayPricePerItem, 1, 2},
		{9999999999, VideoRelayPricePerItem, 1, 1.0000000002},
		// Exact decimal product is just below the limit, but 8-place
		// quantization rounds it to the excluded upper bound.
		{9999999999, VideoRelayPricePerItem, 1, 1.0000000001},
		{3333333333.3333335, VideoRelayPricePerSecond, 3, 1},
		{1, VideoRelayPricePerItem, 1, math.Inf(1)},
		{1, VideoRelayPricePerItem, 1, -1},
	} {
		rule := VideoRelayPriceRule{MinSeconds: 1, MaxSeconds: 15, Price: &tc.price, Unit: tc.unit}
		_, _, err := rule.Amount(tc.seconds, tc.multiplier)
		require.Error(t, err)
	}
	price := 5.0
	_, err := NormalizeVideoRelayPriceRules([]VideoRelayPriceRule{{MinSeconds: 1, MaxSeconds: math.MaxInt32, Unit: VideoRelayPricePerSecond, Price: &price}}, false)
	require.Error(t, err, "validate the highest amount in the whole interval at save time")
}
