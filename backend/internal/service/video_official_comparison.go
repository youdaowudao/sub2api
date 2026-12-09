package service

import (
	"fmt"
	"strconv"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/shopspring/decimal"
)

var ErrVideoOfficialComparisonInvalid = infraerrors.BadRequest("VIDEO_OFFICIAL_COMPARISON_INVALID", "官方价或折数无效，本次未保存，请核对该档")

// A discount is expressed in tenths of the official price. Zero is a valid
// value, so nil is reserved for an absent input or a hidden discount.
type VideoOfficialComparison struct {
	Amount   float64  `json:"amount"`
	Discount *float64 `json:"discount,omitempty"`
}

func (c VideoOfficialComparison) valid() bool {
	return c.Amount > 0 && videoRelayFiniteNonnegative(c.Amount) &&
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
	return parts[5] == "" || (parts[3] == "true" && parts[4] == "per_output_second" && parts[5] == VideoRelayReferenceSecondsMode)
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
