package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/shopspring/decimal"
)

const (
	VideoRelayReferenceSecondsMode = "reference_seconds"
	// Actual admission still requires the verified evidence contract and
	// positive cost/hard caps. No existing fixed card is auto-activated.
	videoRelayDynamicBillingAvailable = true
	videoRelayDynamicAmountLimit      = 10000000
)

func (r VideoRelayPriceRule) validateReferencePricing(cost bool) error {
	switch r.ReferenceBillingMode {
	case "":
		if r.ReferencePrice != nil {
			return errors.New("reference_price requires reference_seconds mode")
		}
	case VideoRelayReferenceSecondsMode:
		if !r.HasReferenceVideo || (!cost && r.ReferencePrice == nil) {
			return errors.New("reference_seconds requires a reference video rule and an explicit selling reference_price")
		}
		if r.ReferencePrice != nil && (!videoRelayFiniteNonnegative(*r.ReferencePrice)) {
			return errors.New("invalid reference_price")
		}
	default:
		return errors.New("unknown reference_billing_mode")
	}
	return nil
}

func normalizeVideoRelayPriceRulesForSave(raw []VideoRelayPriceRule, cost bool) ([]VideoRelayPriceRule, error) {
	rules, err := NormalizeVideoRelayPriceRules(raw, cost)
	if err != nil {
		return nil, err
	}
	if !videoRelayDynamicBillingAvailable && slices.ContainsFunc(rules, func(r VideoRelayPriceRule) bool { return r.ReferenceBillingMode != "" }) {
		return nil, errors.New("dynamic reference billing is not available yet. 动态参考计费尚未开放，原固定价不变。")
	}
	return rules, nil
}

// Price-only snapshot, written with the reservation. All amounts are
// multiplier-before except the multiplier itself, and retain exact factors.
type VideoRelayBillingSnapshot struct {
	Version         int                         `json:"version"`
	EvidenceProfile *VideoRelayEvidenceContract `json:"evidence_profile,omitempty"`
	Mode            string                      `json:"mode"`
	BaseSale        string                      `json:"base_sale"`
	BaseCost        string                      `json:"base_cost"`
	ReferenceSale   string                      `json:"reference_sale_per_second"`
	ReferenceCost   string                      `json:"reference_cost_per_second"`
	RateMultiplier  string                      `json:"rate_multiplier"`
	ReferenceCap    string                      `json:"reference_cap_seconds"`
	ReferenceCount  int                         `json:"reference_count"`
	LimitTotal      *string                     `json:"limit_total_seconds,omitempty"`
	LimitPerVideo   *string                     `json:"limit_per_video_seconds,omitempty"`
	LimitLEOutput   bool                        `json:"limit_le_output"`
}

type videoRelayDynamicQuote struct {
	Snapshot     VideoRelayBillingSnapshot
	Cost         CostBreakdown
	UpstreamCost float64
	Reservation  *VideoRelayReservationQuote
}

func videoRelayReferenceCap(n, seconds int, l *videoRelayReferenceUpstreamLimits) (decimal.Decimal, error) {
	cap := decimal.Zero
	if n <= 0 || n > 10 || seconds <= 0 || seconds > math.MaxInt32 || l == nil {
		return cap, errors.New("reference count or limits unavailable")
	}
	for _, v := range []struct {
		value *float64
		count int
	}{{l.VideoTotalMaxSeconds, 1}, {l.VideoMaxSeconds, n}} {
		if v.value == nil {
			continue
		}
		if !videoRelayFiniteNonnegative(*v.value) || *v.value == 0 {
			return decimal.Zero, errors.New("invalid reference limit")
		}
		d := decimal.NewFromFloat(*v.value).Mul(decimal.NewFromInt(int64(v.count)))
		if cap.IsZero() || d.LessThan(cap) {
			cap = d
		}
	}
	if l.VideoTotalLEOutput != nil && *l.VideoTotalLEOutput {
		d := decimal.NewFromInt(int64(seconds))
		if cap.IsZero() || d.LessThan(cap) {
			cap = d
		}
	}
	if cap.IsZero() {
		return cap, errors.New("reference billing maximum is unknown")
	}
	return cap, nil
}

func videoRelayDynamicAmount(d decimal.Decimal) (float64, error) {
	limit := decimal.NewFromInt(videoRelayDynamicAmountLimit)
	q := d.Round(UsageBillingMonetaryScale)
	f, _ := q.Float64()
	if d.IsNegative() || !d.LessThan(limit) || !q.LessThan(limit) || !decimal.NewFromFloat(f).Equal(q) {
		return 0, errors.New("dynamic video amount exceeds exact storage precision")
	}
	return f, nil
}

func validateDynamicVideoPricePair(sale, cost *VideoRelayPriceRule, seconds int) error {
	if sale == nil || cost == nil || sale.ReferenceBillingMode != VideoRelayReferenceSecondsMode || cost.ReferenceBillingMode != VideoRelayReferenceSecondsMode ||
		sale.validateReferencePricing(false) != nil || cost.validateReferencePricing(true) != nil ||
		cost.ReferencePrice == nil || *cost.ReferencePrice <= 0 ||
		sale.Price == nil || *sale.Price <= 0 {
		return errors.New("dynamic reference sale and cost must be paired")
	}
	if _, _, err := sale.baseAmount(seconds, 1); err != nil {
		return err
	}
	if _, _, err := cost.baseAmount(seconds, 1); err != nil {
		return err
	}
	return nil
}

func quoteVideoRelayDynamic(sale, cost *VideoRelayPriceRule, l *videoRelayReferenceUpstreamLimits, seconds, n int, multiplier float64) (*videoRelayDynamicQuote, error) {
	if !videoRelayFiniteNonnegative(multiplier) {
		return nil, errors.New("invalid video multiplier")
	}
	if err := validateDynamicVideoPricePair(sale, cost, seconds); err != nil {
		return nil, err
	}
	cap, err := videoRelayReferenceCap(n, seconds, l)
	if err != nil {
		return nil, err
	}
	bs, bc := relayRuleDecimalAmount(sale, seconds), relayRuleDecimalAmount(cost, seconds)
	ps, pc, m := decimal.NewFromFloat(*sale.ReferencePrice), decimal.NewFromFloat(*cost.ReferencePrice), decimal.NewFromFloat(multiplier)
	g := bs.Add(ps.Mul(cap))
	h := g.Mul(m)
	c := bc.Add(pc.Mul(cap))
	q := &videoRelayDynamicQuote{}
	if q.Cost.TotalCost, err = videoRelayDynamicAmount(g); err != nil {
		return nil, err
	}
	if q.Cost.ActualCost, err = videoRelayDynamicAmount(h); err != nil {
		return nil, err
	}
	if q.UpstreamCost, err = videoRelayDynamicAmount(c); err != nil {
		return nil, err
	}
	if _, err = videoRelayDynamicAmount(bs.Mul(m)); err != nil {
		return nil, err
	}
	b := bs.Mul(m).Round(UsageBillingMonetaryScale)
	roundedH := h.Round(UsageBillingMonetaryScale)
	q.Reservation = &VideoRelayReservationQuote{HasReference: true, RequiredAmount: roundedH.StringFixed(8),
		BaseAmount: videoTextPtr(b.StringFixed(8)), ReferenceMaxAmount: videoTextPtr(roundedH.Sub(b).StringFixed(8))}
	q.Snapshot = VideoRelayBillingSnapshot{Version: 1, Mode: VideoRelayReferenceSecondsMode, BaseSale: bs.String(), BaseCost: bc.String(), ReferenceSale: ps.String(), ReferenceCost: pc.String(), RateMultiplier: m.String(), ReferenceCap: cap.String(), ReferenceCount: n, LimitLEOutput: l.VideoTotalLEOutput != nil && *l.VideoTotalLEOutput}
	if l.VideoTotalMaxSeconds != nil {
		q.Snapshot.LimitTotal = videoTextPtr(decimal.NewFromFloat(*l.VideoTotalMaxSeconds).String())
	}
	if l.VideoMaxSeconds != nil {
		q.Snapshot.LimitPerVideo = videoTextPtr(decimal.NewFromFloat(*l.VideoMaxSeconds).String())
	}
	return q, nil
}

// A non-NULL malformed snapshot is never mistaken for a fixed order.
func (t *VideoRelayTask) HasDynamicBilling() bool {
	return t.BillingSnapshotRaw != nil || t.BillingSnapshotPresent
}
func (t *VideoRelayTask) DynamicBillingSnapshot() (*VideoRelayBillingSnapshot, error) {
	var s VideoRelayBillingSnapshot
	if err := json.Unmarshal(t.BillingSnapshotRaw, &s); err != nil {
		return nil, err
	}
	if s.Version != 1 || s.Mode != VideoRelayReferenceSecondsMode || s.ReferenceCount <= 0 || s.ReferenceCount > 10 {
		return nil, errors.New("invalid video billing snapshot")
	}
	var values [6]decimal.Decimal
	for i, v := range []string{s.BaseSale, s.BaseCost, s.ReferenceSale, s.ReferenceCost, s.RateMultiplier, s.ReferenceCap} {
		d, err := videoRelaySnapshotDecimal(v, i == 0 || i == 3 || i == 5)
		if err != nil {
			return nil, err
		}
		values[i] = d
	}
	// Validate the recorded upper bound without converting the frozen exact
	// decimal sources back through floating point.
	cap := decimal.Zero
	include := func(v decimal.Decimal) {
		if cap.IsZero() || v.LessThan(cap) {
			cap = v
		}
	}
	if s.LimitTotal != nil {
		d, e := videoRelaySnapshotDecimal(*s.LimitTotal, true)
		if e != nil {
			return nil, e
		}
		include(d)
	}
	if s.LimitPerVideo != nil {
		d, e := videoRelaySnapshotDecimal(*s.LimitPerVideo, true)
		if e != nil {
			return nil, e
		}
		include(d.Mul(decimal.NewFromInt(int64(s.ReferenceCount))))
	}
	if s.LimitLEOutput {
		if t.Seconds < 1 {
			return nil, errors.New("invalid snapshot output seconds")
		}
		include(decimal.NewFromInt(int64(t.Seconds)))
	}
	if cap.IsZero() || cap.String() != s.ReferenceCap {
		return nil, errors.New("invalid snapshot reference cap")
	}

	g := values[0].Add(values[2].Mul(cap))
	h := g.Mul(values[4])
	c := values[1].Add(values[3].Mul(cap))
	for _, d := range []decimal.Decimal{g, h, c, values[0].Mul(values[4])} {
		if _, err := videoRelayDynamicAmount(d); err != nil {
			return nil, err
		}
	}
	// The snapshot factors must reproduce the exact locked budget columns.
	gt, ht := t.TotalCostText, t.HoldAmountText
	if gt == "" {
		gt = VideoRelayMoneyText(t.TotalCost)
	}
	if ht == "" {
		ht = VideoRelayMoneyText(t.HoldAmount)
	}
	gp, e := decimal.NewFromString(gt)
	hp, e2 := decimal.NewFromString(ht)
	if e != nil || e2 != nil || !gp.Equal(g.Round(UsageBillingMonetaryScale)) || !hp.Equal(h.Round(UsageBillingMonetaryScale)) ||
		t.UpstreamCost == nil || !videoRelayFiniteNonnegative(*t.UpstreamCost) || !decimal.NewFromFloat(*t.UpstreamCost).Equal(c.Round(UsageBillingMonetaryScale)) {
		return nil, errors.New("video billing snapshot does not match frozen budget")
	}
	return &s, nil
}

func videoRelaySnapshotDecimal(v string, positive bool) (decimal.Decimal, error) {
	if len(v) > 400 || strings.IndexFunc(v, func(r rune) bool { return r != '.' && (r < '0' || r > '9') }) >= 0 {
		return decimal.Zero, errors.New("invalid snapshot decimal")
	}
	d, err := decimal.NewFromString(v)
	if err != nil || d.IsNegative() || d.String() != v || positive && d.IsZero() {
		return decimal.Zero, errors.New("invalid snapshot decimal")
	}
	return d, nil
}

func videoRelayDynamicConfigError() *VideoRelayError {
	return &VideoRelayError{Status: 503, Code: "billing_error", Message: "Video billing configuration changed. The request was not submitted or charged; retry later. 线路计费配置已变化，本次未提交、未扣费，请稍后重试。"}
}
func videoRelayDynamicUnavailable() *VideoRelayError {
	if !videoRelayDynamicBillingAvailable {
		return invalidVideoRelayRequest("Dynamic reference billing is not available yet. 动态参考计费尚未开放，本次未提交、未扣费。")
	}
	return invalidVideoRelayRequest("No dynamic reference billing route is available. 当前无可用的动态参考计费线路，本次未提交、未扣费，请联系管理员。")
}

func (a *Account) quoteDynamicVideo(sale *VideoRelayPriceRule, base, res string, sec, n int, m float64, full bool) (*videoRelayDynamicQuote, error) {
	var rules []VideoRelayPriceRule
	var err error
	if full {
		rules, err = a.videoRelayCostRules(base)
	} else {
		rules, err = a.videoRelayDynamicCostRules(base)
	}
	if err != nil {
		return nil, err
	}
	if full {
		rules, err = NormalizeVideoRelayPriceRules(rules, true)
		if err != nil {
			return nil, err
		}
	}
	return quoteVideoRelayDynamic(sale, MatchVideoRelayPriceRule(rules, res, sec, true), effectiveVideoRelayUpstreamLimits(a, base), sec, n, m)
}

func videoRelayDynamicSnapshotJSON(q *videoRelayDynamicQuote) ([]byte, error) {
	if q == nil {
		return nil, fmt.Errorf("missing dynamic quote")
	}
	return json.Marshal(q.Snapshot)
}

const dynamicCostRulesKey = "reference_dynamic_cost_rules"
const dynamicCostVersionKey = "reference_dynamic_cost_rules_version"

// Ordinary DB and in-memory cost arrays need no JSON round trip.
func hasDynamicCostMode(v any) bool {
	switch rows := v.(type) {
	case []VideoRelayPriceRule:
		return slices.ContainsFunc(rows, func(r VideoRelayPriceRule) bool { return r.ReferenceBillingMode == VideoRelayReferenceSecondsMode })
	case []any:
		for _, v := range rows {
			if row, ok := videoRelayObject(v); ok && row["reference_billing_mode"] == VideoRelayReferenceSecondsMode {
				return true
			}
		}
		return false
	default:
		// Other trusted decoded shapes are uncommon; decode once for correctness.
		rules, err := decodeVideoRelayCostRules(v)
		return err == nil && slices.ContainsFunc(rules, func(r VideoRelayPriceRule) bool { return r.ReferenceBillingMode == VideoRelayReferenceSecondsMode })
	}
}

func dynamicCostProjectionVersion(raw map[string]any) bool {
	return fmt.Sprint(raw[dynamicCostVersionKey]) == "1"
}

// Keep explicit overrides (including empty rules) to preserve exact-over-
// wildcard matching and whole-list inheritance. Internal-only cache fields.
func projectVideoRelayDynamicCosts(defaults, result map[string]any) {
	switch defaults["model_overrides"].(type) {
	case nil, map[string]any, map[string]map[string]any:
	default:
		return // malformed override container: all nonempty base scopes are unknown
	}
	if dynamicCostProjectionVersion(defaults) {
		result[dynamicCostVersionKey] = 1
		if v, ok := defaults[dynamicCostRulesKey]; ok {
			result[dynamicCostRulesKey] = v
		}
	}
	overrides, _ := videoRelayObject(defaults["model_overrides"])
	rows, _ := videoRelayObject(result["model_overrides"])
	if rows == nil {
		rows = map[string]any{}
	}
	hasDynamic := dynamicCostProjectionVersion(defaults)
	project := func(src map[string]any) ([]VideoRelayPriceRule, bool, bool) {
		v, exists := src["cost_rules"]
		if !exists {
			return nil, false, false
		}
		if !hasDynamicCostMode(v) {
			return []VideoRelayPriceRule{}, true, false
		}
		rules, err := decodeVideoRelayCostRules(v)
		if err != nil {
			return []VideoRelayPriceRule{}, true, false
		}
		if !slices.ContainsFunc(rules, func(r VideoRelayPriceRule) bool { return r.ReferenceBillingMode == VideoRelayReferenceSecondsMode }) {
			return []VideoRelayPriceRule{}, true, false
		}
		rules, err = NormalizeVideoRelayPriceRules(rules, true)
		if err != nil {
			return []VideoRelayPriceRule{}, true, false
		}
		refs := make([]VideoRelayPriceRule, 0, len(rules))
		for _, r := range rules {
			if r.HasReferenceVideo {
				refs = append(refs, r)
			}
		}
		return refs, true, true
	}
	root, _, dynamic := project(defaults)
	if dynamic {
		result[dynamicCostRulesKey] = root
		hasDynamic = true
	}
	type projection struct {
		rules    []VideoRelayPriceRule
		explicit bool
	}
	projected := make(map[string]projection)
	for name, v := range overrides {
		if row, ok := videoRelayObject(v); ok {
			rules, explicit, dynamic := project(row)
			hasDynamic = hasDynamic || dynamic
			if explicit {
				projected[name] = projection{rules, explicit}
			}
		}
	}

	if !hasDynamic {
		return
	}
	result[dynamicCostVersionKey] = 1
	for name, v := range overrides {
		row, ok := videoRelayObject(v)
		if !ok {
			// The existing typed override map treats a nil row as inheritance.
			if _, typed := defaults["model_overrides"].(map[string]map[string]any); typed {
				continue
			}
			// Preserve the full account's fail-closed dynamic scope without
			// changing legacy fixed spec inheritance for malformed rows.
			rows[name] = map[string]any{dynamicCostRulesKey: []VideoRelayPriceRule{}}
			continue
		}
		spec, _ := videoRelayObject(rows[name])
		if spec == nil {
			spec = map[string]any{}
		}
		if p, found := projected[name]; found && p.explicit {
			spec[dynamicCostRulesKey] = p.rules
		} else if dynamicCostProjectionVersion(defaults) {
			if v, ok := row[dynamicCostRulesKey]; ok {
				spec[dynamicCostRulesKey] = v
			}
		}
		if len(spec) > 0 {
			rows[name] = spec
		}
	}
	if len(rows) > 0 {
		result["model_overrides"] = rows
	}
}

func (a *Account) videoRelayDynamicCostRules(base string) ([]VideoRelayPriceRule, error) {
	raw, ok := videoRelayObject(a.Credentials[OpenAIVideoRelayCredentialsKey])
	if !ok {
		return nil, errors.New("invalid video settings")
	}
	override, ok := videoRelayOverride(raw, base)
	if !ok {
		return nil, errors.New("invalid video override")
	}
	if _, present := raw["cost_rules"]; present {
		return a.normalizedDynamicCostRules(base)
	}
	if _, present := override["cost_rules"]; present {
		return a.normalizedDynamicCostRules(base)
	}
	if !dynamicCostProjectionVersion(raw) {
		return a.normalizedDynamicCostRules(base)
	}
	v, exists := override[dynamicCostRulesKey]
	if !exists {
		v = raw[dynamicCostRulesKey]
	}
	rules, err := decodeVideoRelayCostRules(v)
	if err != nil {
		return nil, err
	}
	return NormalizeVideoRelayPriceRules(rules, true)
}

func (a *Account) normalizedDynamicCostRules(base string) ([]VideoRelayPriceRule, error) {
	r, e := a.videoRelayCostRules(base)
	if e != nil {
		return nil, e
	}
	return NormalizeVideoRelayPriceRules(r, true)
}

func videoRelayCapWithinSnapshot(current, frozen string) bool {
	a, e := decimal.NewFromString(current)
	b, e2 := decimal.NewFromString(frozen)
	return e == nil && e2 == nil && a.IsPositive() && b.IsPositive() && !a.GreaterThan(b)
}

// The repository's existing send grant also fails closed while unavailable.
func VideoRelayDynamicSendAvailable() bool { return videoRelayDynamicBillingAvailable }
