package service

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/shopspring/decimal"
)

var errVideoExampleInvalid = infraerrors.BadRequest("VIDEO_OFFICIAL_EXAMPLE_INVALID", "示例条件或金额无效，本次未保存，请核对时长、画幅和官价")

var ErrVideoOfficialComparisonInvalid = infraerrors.BadRequest("VIDEO_OFFICIAL_COMPARISON_INVALID", "官方价或折数无效，本次未保存，请核对该档")

// A discount is expressed in tenths of the official price. Zero is a valid
// value, so nil is reserved for an absent input or a hidden discount.
type VideoOfficialComparison struct {
	Amount      float64                `json:"amount,omitempty"`
	Examples    []VideoOfficialExample `json:"examples,omitempty"`
	Unavailable bool                   `json:"unavailable,omitempty"`
	Discount    *float64               `json:"discount,omitempty"`
}

func (c VideoOfficialComparison) valid() bool {
	return !c.Unavailable && c.Examples == nil && c.Amount > 0 && videoRelayFiniteNonnegative(c.Amount) &&
		c.Discount != nil && videoRelayFiniteNonnegative(*c.Discount)
}

type VideoOfficialPosition struct {
	CombinationIndex int `json:"combination_index"`
	Seconds          int `json:"seconds,omitempty"`
}

type VideoOfficialSlot struct {
	VideoOfficialPosition
	Key string `json:"key"`
}

type VideoOfficialOffer struct {
	VideoOfficialPosition
	VideoOfficialComparison
}

func videoOfficialKey(c VideoModelCombination, seconds int) string {
	minSeconds, maxSeconds := c.Seconds.Min, c.Seconds.Max
	if seconds > 0 {
		minSeconds, maxSeconds = seconds, seconds
	}
	return fmt.Sprintf("%s/%d/%d/%t/%s/%s", c.Resolution, minSeconds, maxSeconds,
		c.References.MinVideos > 0, c.Price.Unit, c.Price.ReferenceBillingMode)
}

func validVideoOfficialKey(key string) bool {
	parts := strings.Split(key, "/")
	if len(parts) != 6 {
		return false
	}
	resolution, ok := NormalizeVideoRelayResolution(parts[0])
	if !ok || resolution != parts[0] {
		return false
	}
	minSeconds, minErr := strconv.Atoi(parts[1])
	maxSeconds, maxErr := strconv.Atoi(parts[2])
	if minErr != nil || maxErr != nil || minSeconds <= 0 || maxSeconds < minSeconds ||
		strconv.Itoa(minSeconds) != parts[1] || strconv.Itoa(maxSeconds) != parts[2] {
		return false
	}
	if parts[3] != "true" && parts[3] != "false" {
		return false
	}
	if parts[4] != "per_item" && parts[4] != "per_output_second" {
		return false
	}
	return parts[5] == "" || (parts[3] == "true" && parts[5] == VideoRelayReferenceSecondsMode)
}

func videoOfficialSlots(combinations []VideoModelCombination) []VideoOfficialSlot {
	var slots []VideoOfficialSlot
	for index, combo := range combinations {
		if len(combo.Seconds.Values) == 0 {
			slots = append(slots, VideoOfficialSlot{VideoOfficialPosition: VideoOfficialPosition{CombinationIndex: index}, Key: videoOfficialKey(combo, 0)})
			continue
		}
		for _, seconds := range combo.Seconds.Values {
			slots = append(slots, VideoOfficialSlot{VideoOfficialPosition: VideoOfficialPosition{CombinationIndex: index, Seconds: seconds}, Key: videoOfficialKey(combo, seconds)})
		}
	}
	return slots
}

func videoOfficialDiscountMatches(amount float64, comparison VideoOfficialComparison) bool {
	if !comparison.valid() || !videoRelayFiniteNonnegative(amount) {
		return false
	}
	entered := decimal.NewFromFloat(*comparison.Discount)
	if amount == 0 || entered.IsZero() {
		return amount == 0 && entered.IsZero()
	}
	official := decimal.NewFromFloat(comparison.Amount)
	scaled := decimal.NewFromFloat(amount).Shift(1)
	actualBelowTenth := scaled.LessThan(official.Shift(-1))
	enteredBelowTenth := entered.LessThan(decimal.New(1, -1))
	if actualBelowTenth || enteredBelowTenth {
		return actualBelowTenth && enteredBelowTenth
	}
	return scaled.DivRound(official, 1).Equal(entered.Round(1))
}

func videoOfficialOffers(combinations []VideoModelCombination, configured map[string]VideoOfficialComparison) []VideoOfficialOffer {
	if len(configured) == 0 {
		return nil
	}
	var offers []VideoOfficialOffer
	for _, slot := range videoOfficialSlots(combinations) {
		comparison, ok := configured[slot.Key]
		if !ok || !comparison.valid() {
			continue
		}
		if !videoOfficialDiscountMatches(combinations[slot.CombinationIndex].Price.Amount, comparison) {
			comparison.Discount = nil
		}
		offers = append(offers, VideoOfficialOffer{VideoOfficialPosition: slot.VideoOfficialPosition, VideoOfficialComparison: comparison})
	}
	return offers
}

type VideoOfficialExample struct {
	Output    int     `json:"output_seconds"`
	Reference float64 `json:"reference_seconds"`
	Aspect    string  `json:"aspect_ratio,omitempty"`
	Amount    float64 `json:"amount"`
}
type VideoExampleOffer struct {
	VideoOfficialExample
	Discount float64 `json:"discount"`
}
type VideoOfficialContext struct {
	VideoOfficialPosition
	Unavailable bool                `json:"unavailable,omitempty"`
	Examples    []VideoExampleOffer `json:"examples,omitempty"`
}

func (c VideoOfficialComparison) validFor(key string) bool {
	if c.valid() {
		return true
	}
	if c.Amount != 0 || c.Discount != nil {
		return false
	}
	if c.Unavailable {
		return c.Examples == nil
	}
	if len(c.Examples) == 0 || !validVideoOfficialKey(key) {
		return false
	}
	parts := strings.Split(key, "/")
	lo, _ := strconv.Atoi(parts[1])
	hi, _ := strconv.Atoi(parts[2])
	seen := map[VideoOfficialExample]bool{}
	for _, e := range c.Examples {
		if e.Output < lo || e.Output > hi || e.Amount <= 0 || !videoRelayFiniteNonnegative(e.Amount) || !videoRelayFiniteNonnegative(e.Reference) || (e.Reference > 0) != (parts[5] == VideoRelayReferenceSecondsMode) {
			return false
		}
		if e.Aspect != "" {
			w, h, ok := strings.Cut(e.Aspect, ":")
			a, _ := strconv.Atoi(w)
			b, _ := strconv.Atoi(h)
			if !ok || a <= 0 || b <= 0 || strconv.Itoa(a) != w || strconv.Itoa(b) != h {
				return false
			}
		}
		e.Amount = 0
		if seen[e] {
			return false
		}
		seen[e] = true
	}
	return true
}

// Reject mixed modes even when a stray property has its zero value.
func decodeVideoComparisons(raw json.RawMessage) (map[string]map[string]*VideoOfficialComparison, error) {
	var input map[string]map[string]json.RawMessage
	if adminaccess.DecodeStrictJSON(raw, &input) != nil || len(input) == 0 {
		return nil, ErrVideoOfficialComparisonInvalid
	}
	out := make(map[string]map[string]*VideoOfficialComparison)
	for id, entries := range input {
		if len(entries) == 0 {
			return nil, ErrVideoOfficialComparisonInvalid
		}
		out[id] = map[string]*VideoOfficialComparison{}
		for key, v := range entries {
			if string(v) == "null" {
				out[id][key] = nil
				continue
			}
			var c VideoOfficialComparison
			var fields map[string]json.RawMessage
			if json.Unmarshal(v, &fields) != nil || adminaccess.DecodeStrictJSON(v, &c) != nil || !c.validFor(key) {
				if fields["examples"] != nil {
					return nil, errVideoExampleInvalid
				}
				return nil, ErrVideoOfficialComparisonInvalid
			}
			if c.valid() {
				if len(fields) != 2 || fields["amount"] == nil || fields["discount"] == nil {
					return nil, ErrVideoOfficialComparisonInvalid
				}
			} else if len(fields) != 1 || (fields["examples"] == nil && fields["unavailable"] == nil) {
				return nil, ErrVideoOfficialComparisonInvalid
			}
			out[id][key] = &c
		}
	}
	return out, nil
}

func videoOfficialContexts(combos []VideoModelCombination, saved map[string]VideoOfficialComparison) []VideoOfficialContext {
	if len(saved) == 0 {
		return nil
	}
	var out []VideoOfficialContext
	for _, slot := range videoOfficialSlots(combos) {
		c, ok := saved[slot.Key]
		if !ok || c.valid() || !c.validFor(slot.Key) {
			continue
		}
		combo := combos[slot.CombinationIndex]
		context := VideoOfficialContext{VideoOfficialPosition: slot.VideoOfficialPosition, Unavailable: c.Unavailable}
		for _, e := range c.Examples {
			if len(combo.RequiredAspectRatios) > 0 && !slices.Contains(combo.RequiredAspectRatios, e.Aspect) {
				continue
			}
			total := decimal.NewFromFloat(combo.Price.Amount)
			if combo.Price.Unit == "per_output_second" {
				total = total.Mul(decimal.NewFromInt(int64(e.Output)))
			}
			if e.Reference > 0 {
				r := combo.References
				if combo.Price.ReferencePricePerSecond == nil || r.UpstreamDurationLimits == nil || r.MaxVideos == nil {
					continue
				}
				n := *r.MaxVideos
				if r.MaxTotal != nil {
					n = min(n, *r.MaxTotal)
				}
				cap, err := videoRelayReferenceCap(n, e.Output, (*videoRelayReferenceUpstreamLimits)(r.UpstreamDurationLimits))
				if err != nil || decimal.NewFromFloat(e.Reference).GreaterThan(cap) {
					continue
				}
				total = total.Add(decimal.NewFromFloat(*combo.Price.ReferencePricePerSecond).Mul(decimal.NewFromFloat(e.Reference)))
			}
			fold := total.Shift(1).DivRound(decimal.NewFromFloat(e.Amount), 1)
			d, _ := fold.Float64()
			if total.IsPositive() && total.Shift(2).LessThan(decimal.NewFromFloat(e.Amount)) {
				d = 0.01
			}
			if videoRelayFiniteNonnegative(d) {
				context.Examples = append(context.Examples, VideoExampleOffer{e, d})
			}
		}
		if context.Unavailable || len(context.Examples) > 0 {
			out = append(out, context)
		}
	}
	return out
}
