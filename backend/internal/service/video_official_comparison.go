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
	return !c.Unavailable && c.Amount > 0 && videoRelayFiniteNonnegative(c.Amount) &&
		(c.Discount == nil || videoRelayFiniteNonnegative(*c.Discount))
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
	if seconds == 0 && c.originalSlot != "" {
		return c.originalSlot
	}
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

func officialFold(total decimal.Decimal, amount float64) *float64 {
	if amount <= 0 || !videoRelayFiniteNonnegative(amount) || total.IsNegative() {
		return nil
	}
	official := decimal.NewFromFloat(amount)
	d, _ := total.Shift(1).DivRound(official, 1).Float64()
	if total.IsPositive() && total.Shift(2).LessThan(official) {
		d = .01
	}
	if !videoRelayFiniteNonnegative(d) {
		return nil
	}
	return &d
}

func videoOfficialOffers(combinations []VideoModelCombination, configured map[string]VideoOfficialComparison) []VideoOfficialOffer {
	if len(configured) == 0 {
		return nil
	}
	var offers []VideoOfficialOffer
	for _, slot := range videoOfficialSlots(combinations) {
		comparison, ok := configured[slot.Key]
		if !ok || !comparison.valid() || !comparison.validFor(slot.Key) {
			continue
		}
		comparison.Examples = nil
		comparison.Discount = officialFold(decimal.NewFromFloat(combinations[slot.CombinationIndex].Price.Amount), comparison.Amount)
		offers = append(offers, VideoOfficialOffer{VideoOfficialPosition: slot.VideoOfficialPosition, VideoOfficialComparison: comparison})
	}
	return offers
}

type VideoOfficialExample struct {
	Output         int      `json:"output_seconds"`
	Reference      float64  `json:"reference_seconds"`
	Aspect         string   `json:"aspect_ratio,omitempty"`
	Amount         float64  `json:"amount,omitempty"`
	OutputUnit     string   `json:"output_unit,omitempty"`
	OutputPrice    *float64 `json:"output_price,omitempty"`
	ReferencePrice *float64 `json:"reference_price_per_second,omitempty"`
}
type VideoExampleOffer struct {
	VideoOfficialExample
	Discount float64 `json:"discount"`
}
type VideoOfficialContext struct {
	Mismatch bool `json:"mismatch,omitempty"`
	VideoOfficialPosition
	Unavailable bool                `json:"unavailable,omitempty"`
	Examples    []VideoExampleOffer `json:"examples,omitempty"`
}

func (e VideoOfficialExample) officialTotal(withVideo bool) (float64, bool) {
	if e.OutputPrice == nil && e.ReferencePrice == nil && e.OutputUnit == "" {
		return e.Amount, e.Amount > 0 && videoRelayFiniteNonnegative(e.Amount)
	}
	if e.Amount != 0 || e.OutputPrice == nil || e.ReferencePrice == nil || !videoRelayFiniteNonnegative(*e.OutputPrice) || !videoRelayFiniteNonnegative(*e.ReferencePrice) || (*e.ReferencePrice > 0 && (!withVideo || e.Reference <= 0)) {
		return 0, false
	}
	total := decimal.NewFromFloat(*e.OutputPrice)
	switch e.OutputUnit {
	case VideoRelayPricePerSecond:
		total = total.Mul(decimal.NewFromInt(int64(e.Output)))
	case VideoRelayPricePerItem:
	default:
		return 0, false
	}
	value, _ := total.Add(decimal.NewFromFloat(*e.ReferencePrice).Mul(decimal.NewFromFloat(e.Reference))).Float64()
	return value, value > 0 && videoRelayFiniteNonnegative(value)
}

func (c VideoOfficialComparison) validFor(key string) bool {
	if !validVideoOfficialKey(key) {
		return false
	}
	if c.Unavailable {
		return c.Amount == 0 && c.Discount == nil && c.Examples == nil
	}
	if c.Examples == nil {
		return c.valid()
	}
	if len(c.Examples) == 0 || ((c.Amount != 0 || c.Discount != nil) && !c.valid()) {
		return false
	}
	parts := strings.Split(key, "/")
	lo, _ := strconv.Atoi(parts[1])
	hi, _ := strconv.Atoi(parts[2])
	seen := map[VideoOfficialExample]bool{}
	for _, e := range c.Examples {
		if e.Output < lo || e.Output > hi || !videoRelayFiniteNonnegative(e.Reference) || e.Reference > 0 && parts[3] != "true" || e.Reference == 0 && parts[5] == VideoRelayReferenceSecondsMode {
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
		if _, ok := e.officialTotal(parts[3] == "true"); !ok {
			return false
		}
		e.Amount, e.OutputUnit, e.OutputPrice, e.ReferencePrice = 0, "", nil, nil
		if seen[e] {
			return false
		}
		seen[e] = true
	}
	return true
}

// Reject ambiguous comparisons even when a stray property has its zero value.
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

			if (fields["unavailable"] != nil && (!c.Unavailable || len(fields) != 1)) || (fields["amount"] != nil && !c.valid()) || (fields["discount"] != nil && c.Discount == nil) || (fields["examples"] != nil && c.Examples == nil) {
				return nil, ErrVideoOfficialComparisonInvalid
			}
			if c.Examples != nil {
				var rows []map[string]json.RawMessage
				if json.Unmarshal(fields["examples"], &rows) != nil {
					return nil, errVideoExampleInvalid
				}
				for i, r := range rows {
					split := c.Examples[i].OutputUnit != ""
					if (r["amount"] != nil) == split || (!split && (r["output_price"] != nil || r["reference_price_per_second"] != nil || r["output_unit"] != nil)) {
						return nil, errVideoExampleInvalid
					}
				}
			}
			out[id][key] = &c
		}
	}
	return out, nil
}

func exampleReferenceAllowed(c VideoModelCombination, e VideoOfficialExample) bool {
	if e.Reference == 0 {
		return c.Price.ReferenceBillingMode == ""
	}
	r := c.References
	if r.MinVideos <= 0 {
		return false
	}
	n := videoRelayMaxVideos
	if r.MaxVideos != nil {
		n = min(n, *r.MaxVideos)
	}
	if r.MaxTotal != nil {
		n = min(n, *r.MaxTotal)
	}
	if n < 1 {
		return false
	}
	l := r.UpstreamDurationLimits
	ref := decimal.NewFromFloat(e.Reference)
	if c.Price.ReferenceBillingMode == VideoRelayReferenceSecondsMode {
		if c.Price.ReferencePricePerSecond == nil || r.MaxVideos == nil || l == nil {
			return false
		}
		cap, err := videoRelayReferenceCap(n, e.Output, (*videoRelayReferenceUpstreamLimits)(l))
		if err != nil || ref.GreaterThan(cap) {
			return false
		}
	}
	if l == nil {
		return true
	}
	if l.VideoTotalLEOutput != nil && *l.VideoTotalLEOutput && e.Reference > float64(e.Output) || l.VideoTotalMaxSeconds != nil && e.Reference > *l.VideoTotalMaxSeconds {
		return false
	}
	for i := r.MinVideos; i <= n; i++ {
		count := decimal.NewFromInt(int64(i))
		if l.VideoMinSeconds != nil && ref.LessThan(decimal.NewFromFloat(*l.VideoMinSeconds).Mul(count)) {
			continue
		}
		if l.VideoMaxSeconds == nil || !ref.GreaterThan(decimal.NewFromFloat(*l.VideoMaxSeconds).Mul(count)) {
			return true
		}
	}
	return false
}

func videoOfficialContexts(combos []VideoModelCombination, saved map[string]VideoOfficialComparison) []VideoOfficialContext {
	if len(saved) == 0 {
		return nil
	}
	var out []VideoOfficialContext
	for _, slot := range videoOfficialSlots(combos) {
		c, ok := saved[slot.Key]
		if !ok {
			continue
		}
		combo := combos[slot.CombinationIndex]
		context := VideoOfficialContext{VideoOfficialPosition: slot.VideoOfficialPosition, Unavailable: c.Unavailable}
		if !c.validFor(slot.Key) {
			out = append(out, VideoOfficialContext{VideoOfficialPosition: slot.VideoOfficialPosition, Mismatch: true})
			continue
		}
		for _, e := range c.Examples {
			if !combo.Seconds.allowsOfficial(e.Output) || !exampleReferenceAllowed(combo, e) {
				continue
			}
			if len(combo.RequiredAspectRatios) > 0 && !slices.Contains(combo.RequiredAspectRatios, e.Aspect) {
				continue
			}
			total := decimal.NewFromFloat(combo.Price.Amount)
			if combo.Price.Unit == "per_output_second" {
				total = total.Mul(decimal.NewFromInt(int64(e.Output)))
			}

			if combo.Price.ReferenceBillingMode == VideoRelayReferenceSecondsMode {
				total = total.Add(decimal.NewFromFloat(*combo.Price.ReferencePricePerSecond).Mul(decimal.NewFromFloat(e.Reference)))
			}
			e.Amount, _ = e.officialTotal(combo.References.MinVideos > 0)
			e.OutputPrice, e.ReferencePrice, e.OutputUnit = nil, nil, ""
			if d := officialFold(total, e.Amount); d != nil {
				context.Examples = append(context.Examples, VideoExampleOffer{e, *d})
			}
		}
		context.Mismatch = !c.valid() && !c.Unavailable && len(context.Examples) == 0
		if context.Mismatch || context.Unavailable || len(context.Examples) > 0 {
			out = append(out, context)
		}
	}
	return out
}

func (s VideoModelSeconds) allowsOfficial(sec int) bool {
	if len(s.Values) > 0 {
		return slices.Contains(s.Values, sec)
	}
	return sec >= s.Min && sec <= s.Max
}
