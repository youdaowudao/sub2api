package service

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var ErrScopedGroupPricingInvalid = infraerrors.BadRequest("SCOPED_GROUP_PRICING_INVALID", "定价参数无效")
var errScopedGroupPricingStructure = infraerrors.BadRequest("SCOPED_GROUP_PRICING_STRUCTURE", "定价补丁格式或字段无效；本次未保存")

func scopedGroupPricingValidationError(err error) error {
	if infraerrors.Reason(err) == "MODEL_PATTERN_CONFLICT" {
		return infraerrors.BadRequest("SCOPED_GROUP_PRICE_CONFLICT", "价卡模型冲突")
	}
	return ErrScopedGroupPricingInvalid
}

var ErrScopedGroupPricingStored = infraerrors.Conflict("SCOPED_GROUP_PRICING_STORED", "现有定价不能安全备份或修改，请由管理员修正")

// These are the only columns exposed or writable via the new API.
var ScopedGroupPriceColumns = []string{
	"rate_multiplier", "long_context_pricing_enabled", "image_count_billing",
	"image_rate_independent", "image_rate_multiplier", "batch_image_discount_multiplier",
	"batch_image_hold_multiplier", "video_rate_independent", "video_rate_multiplier",
	"peak_rate_enabled", "peak_start", "peak_end", "peak_rate_multiplier",
	"image_price_1k", "image_price_2k", "image_price_4k", "image_price_8k",
	"video_price_480p", "video_price_720p", "video_price_1080p", "web_search_price_per_call",
	"search_price_per_1k", "audio_realtime_price_per_min", "audio_tts_price_per_million_chars",
	"audio_stt_price_per_hour", "free_openai_fast", "model_pricing", "video_model_prices",
}

var ScopedGroupPriceContextColumns = []string{"subscription_type", "allow_image_generation", "allow_batch_image_generation", "force_openai_fast", "force_openai_ultrafast"}

type ScopedGroupPriceRow map[string]json.RawMessage

func (r ScopedGroupPriceRow) Text(key string) string {
	var s string
	_ = json.Unmarshal(r[key], &s)
	return s
}
func (r ScopedGroupPriceRow) Number(key string) float64 {
	var n float64
	_ = json.Unmarshal(r[key], &n)
	return n
}
func (r ScopedGroupPriceRow) Bool(key string) bool {
	var b bool
	_ = json.Unmarshal(r[key], &b)
	return b
}
func (r ScopedGroupPriceRow) Set(key string, v any) {
	r[key], _ = json.Marshal(v)
}
func ScopedGroupJSONEqual(a, b json.RawMessage) bool {
	if bytes.Equal(a, b) {
		return true
	}
	var left, right any
	return json.Unmarshal(a, &left) == nil && json.Unmarshal(b, &right) == nil && reflect.DeepEqual(left, right)
}

type scopedPriceTarget struct {
	Platform string   `json:"platform"`
	Models   []string `json:"models"`
}
type scopedPriceKey struct{ platform, model string }

func scopedPriceKeys(platform string, t scopedPriceTarget) ([]scopedPriceKey, error) {
	if strings.TrimSpace(t.Platform) == "" {
		t.Platform = platform
	}
	if len(t.Models) == 0 {
		return nil, ErrScopedGroupPricingInvalid
	}
	keys := make([]scopedPriceKey, 0, len(t.Models))
	for _, m := range t.Models {
		model := normalizeChannelPricingModelName(m)
		if model == "" {
			return nil, ErrScopedGroupPricingInvalid
		}
		keys = append(keys, scopedPriceKey{t.Platform, model})
	}
	return keys, nil
}

// Explicit safe price-card fields, including the existing relay video rules.
func scopedPriceCardFieldsAllowed(obj map[string]json.RawMessage) bool {
	for key, value := range obj {
		if key == "video_rules" && string(value) == "null" {
			return false
		}
		switch key {
		case "id", "channel_id", "platform", "models", "billing_mode",
			"input_price", "output_price", "cache_write_price", "cache_write_1h_price",
			"cache_write_12h_price", "cache_read_price", "fast_multiplier",
			"flex_multiplier", "ultrafast_multiplier", "reasoning_effort_multipliers",
			"image_input_price", "image_output_price", "per_request_price",
			"intervals", "time_pricing", "video_rules", "created_at", "updated_at":
		default:
			return false
		}
	}
	return true
}

// Decode the stored entries strictly, but retain their raw JSON when untouched.
func decodeScopedPriceCards(raw json.RawMessage, platform string) ([]json.RawMessage, []ChannelModelPricing, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil, nil
	}
	var entries []json.RawMessage
	if json.Unmarshal(raw, &entries) != nil {
		return nil, nil, ErrScopedGroupPricingStored
	}
	cards := make([]ChannelModelPricing, len(entries))
	seen := map[scopedPriceKey]bool{}
	for i, entry := range entries {
		var obj map[string]json.RawMessage
		if json.Unmarshal(entry, &obj) != nil || !scopedPriceCardFieldsAllowed(obj) {
			return nil, nil, ErrScopedGroupPricingStored
		}
		if adminaccess.DecodeStrictJSON(entry, &cards[i]) != nil || !cards[i].BillingMode.IsValid() {
			return nil, nil, ErrScopedGroupPricingStored
		}
		keys, err := scopedPriceKeys(platform, scopedPriceTarget{cards[i].Platform, cards[i].Models})
		if err != nil {
			return nil, nil, ErrScopedGroupPricingStored
		}
		for _, key := range keys {
			if seen[key] {
				return nil, nil, ErrScopedGroupPricingStored
			}
			seen[key] = true
		}
	}
	if _, err := normalizeGroupModelPricing(platform, cards); err != nil {
		return nil, nil, ErrScopedGroupPricingStored
	}
	return entries, cards, nil
}

func scopedPriceCardPatch(raw, patch json.RawMessage, platform string) (json.RawMessage, error) {
	return patchScopedCards(raw, patch, platform, false)
}

func patchScopedCards(raw, patch json.RawMessage, platform string, videoOnly bool) (json.RawMessage, error) {
	entries, cards, err := decodeScopedPriceCards(raw, platform)
	if err != nil {
		return nil, err
	}
	var original struct {
		Upsert []map[string]json.RawMessage `json:"upsert"`
	}
	if json.Unmarshal(patch, &original) != nil {
		return nil, errScopedGroupPricingStructure
	}
	for _, obj := range original.Upsert {
		if !scopedPriceCardFieldsAllowed(obj) {
			return nil, errScopedGroupPricingStructure
		}
	}
	var input struct {
		Upsert     []ChannelModelPricing `json:"upsert"`
		Remove     []scopedPriceTarget   `json:"remove"`
		CreateOnly *bool                 `json:"create_only"`
	}
	if adminaccess.DecodeStrictJSON(patch, &input) != nil {
		return nil, errScopedGroupPricingStructure
	}
	if len(input.Upsert)+len(input.Remove) == 0 {
		return nil, ErrScopedGroupPricingInvalid
	}
	for _, obj := range original.Upsert {
		for _, key := range []string{"id", "channel_id", "created_at", "updated_at"} {
			if _, ok := obj[key]; ok {
				return nil, ErrScopedGroupPricingInvalid
			}
		}
		var intervals []map[string]json.RawMessage
		if obj["intervals"] != nil && json.Unmarshal(obj["intervals"], &intervals) != nil {
			return nil, ErrScopedGroupPricingInvalid
		}
		for _, iv := range intervals {
			for _, key := range []string{"id", "pricing_id", "created_at", "updated_at"} {
				if _, ok := iv[key]; ok {
					return nil, ErrScopedGroupPricingInvalid
				}
			}
		}
	}
	for _, card := range input.Upsert {
		if card.ID != 0 || card.ChannelID != 0 || !card.CreatedAt.IsZero() || !card.UpdatedAt.IsZero() {
			return nil, ErrScopedGroupPricingInvalid
		}
		switch card.BillingMode {
		case "", BillingModeToken, BillingModePerRequest, BillingModeImage, BillingModeVideo:
		default:
			return nil, ErrScopedGroupPricingInvalid
		}
		for _, iv := range card.Intervals {
			if iv.ID != 0 || iv.PricingID != 0 || !iv.CreatedAt.IsZero() || !iv.UpdatedAt.IsZero() {
				return nil, ErrScopedGroupPricingInvalid
			}
		}
	}
	newCards, err := normalizeGroupModelPricing(platform, input.Upsert)
	if err != nil {
		return nil, scopedGroupPricingValidationError(err)
	}
	if input.CreateOnly != nil {
		if !*input.CreateOnly || !isVideoRelayGroupPlatform(platform) || len(newCards) != 1 || len(input.Remove) != 0 ||
			newCards[0].BillingMode != BillingModeVideo || newCards[0].Platform != PlatformOpenAI ||
			len(newCards[0].Models) != 1 || !validVideoPresentationID(newCards[0].Models[0]) {
			return nil, ErrVideoPresentationInvalid
		}
		if matchGroupModelPricingForRelay(&Group{ModelPricing: cards}, newCards[0].Models[0], true) != nil {
			return nil, ErrVideoPriceAlreadyExists
		}
	}
	// Target index: -1 removes, >=0 points at the corresponding new card.
	targets := map[scopedPriceKey]int{}
	for i, card := range newCards {
		if videoOnly && (card.BillingMode != BillingModeVideo || card.Platform != PlatformOpenAI) {
			return nil, ErrGroupNotFound
		}
		keys, e := scopedPriceKeys(platform, scopedPriceTarget{card.Platform, card.Models})
		if e != nil {
			return nil, e
		}
		for _, key := range keys {
			if _, exists := targets[key]; exists {
				return nil, ErrScopedGroupPricingInvalid
			}
			targets[key] = i
		}
	}
	for _, target := range input.Remove {
		keys, e := scopedPriceKeys(platform, target)
		if e != nil {
			return nil, e
		}
		for _, key := range keys {
			if _, exists := targets[key]; exists {
				return nil, ErrScopedGroupPricingInvalid
			}
			targets[key] = -1
		}
	}
	if videoOnly {
		// Match the exact normalized targets used below, including multi-model cards.
		found := map[scopedPriceKey]bool{}
		for _, card := range cards {
			keys, _ := scopedPriceKeys(platform, scopedPriceTarget{card.Platform, card.Models})
			for _, k := range keys {
				if j, ok := targets[k]; ok {
					// Legacy per-request video pricing is also considered by the non-relay resolver.
					// Keep its existing mode, never make a relay-only card match text requests.
					if j >= 0 && (card.VideoRules == nil) != (newCards[j].VideoRules == nil) {
						return nil, ErrGroupNotFound
					}
					if card.BillingMode != BillingModeVideo || k.platform != PlatformOpenAI {
						return nil, ErrGroupNotFound
					}
					found[k] = true
				}
			}
		}
		for k, j := range targets {
			if !found[k] && (j < 0 || strings.Contains(k.model, "*") || newCards[j].VideoRules == nil) {
				return nil, ErrGroupNotFound
			}
		}
	}
	positions := make([]int, len(newCards))
	for i := range positions {
		positions[i] = len(cards)
	}
	for i, card := range cards {
		keys, _ := scopedPriceKeys(platform, scopedPriceTarget{card.Platform, card.Models})
		for _, key := range keys {
			if j, ok := targets[key]; ok && j >= 0 && positions[j] > i {
				positions[j] = i
			}
		}
	}
	result := make([]json.RawMessage, 0, len(entries)+len(newCards))
	for i := 0; i <= len(cards); i++ {
		if i < len(cards) {
			card := cards[i]
			keys, _ := scopedPriceKeys(platform, scopedPriceTarget{card.Platform, card.Models})
			remaining := []string{}
			for j, key := range keys {
				if _, ok := targets[key]; !ok {
					remaining = append(remaining, card.Models[j])
				}
			}
			if len(remaining) == len(card.Models) {
				result = append(result, entries[i])
			} else if len(remaining) > 0 {
				var obj ScopedGroupPriceRow
				if json.Unmarshal(entries[i], &obj) != nil {
					return nil, ErrScopedGroupPricingStored
				}
				obj.Set("models", remaining)
				b, _ := json.Marshal(obj)
				result = append(result, b)
			}
		}
		for j, pos := range positions {
			if pos == i {
				card := newCards[j]
				// A full-card upsert of identical business values preserves the
				// original JSON, including harmless optional field omissions.
				if i < len(cards) && slices.Equal(cards[i].Models, card.Models) && scopedPriceCardEqual(platform, cards[i], card) {
					result = append(result, entries[i])
					continue
				}
				b, e := json.Marshal(card)
				if e != nil {
					return nil, ErrScopedGroupPricingInvalid
				}
				result = append(result, b)
			}
		}
	}
	final := make([]ChannelModelPricing, len(result))
	for i, b := range result {
		if json.Unmarshal(b, &final[i]) != nil {
			return nil, ErrScopedGroupPricingStored
		}
	}
	if _, err = normalizeGroupModelPricing(platform, final); err != nil {
		return nil, scopedGroupPricingValidationError(err)
	}
	if len(entries) == 0 && len(result) == 0 {
		return raw, nil
	}
	return json.Marshal(result)
}

func scopedVideoFamily(model string) string {
	if family := CanonicalGrokImagineVideoPriceFamily(model); family != "" {
		return family
	}
	return strings.ToLower(strings.TrimSpace(model))
}

func decodeScopedVideoPrices(raw json.RawMessage) (map[string]map[string]float64, error) {
	var result map[string]map[string]float64
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var shape map[string]map[string]*float64
	if json.Unmarshal(raw, &shape) != nil || json.Unmarshal(raw, &result) != nil {
		return nil, ErrScopedGroupPricingStored
	}
	for model, tiers := range shape {
		if scopedVideoFamily(model) != model || len(tiers) == 0 {
			return nil, ErrScopedGroupPricingStored
		}
		for tier, price := range tiers {
			n, ok := LookupVideoBillingResolution(tier)
			if !ok || n != tier || price == nil || *price < 0 {
				return nil, ErrScopedGroupPricingStored
			}
		}
	}
	return result, nil
}
func scopedVideoPricePatch(raw, patch json.RawMessage) (json.RawMessage, error) {
	existing, err := decodeScopedVideoPrices(raw)
	if err != nil {
		return nil, err
	}
	var p struct {
		Upsert map[string]map[string]*float64 `json:"upsert"`
		Remove []string                       `json:"remove"`
	}
	if adminaccess.DecodeStrictJSON(patch, &p) != nil || len(p.Upsert)+len(p.Remove) == 0 {
		return nil, ErrScopedGroupPricingInvalid
	}
	var rawExisting map[string]json.RawMessage
	if err = json.Unmarshal(raw, &rawExisting); err != nil && len(raw) > 0 {
		return nil, ErrScopedGroupPricingStored
	}
	if rawExisting == nil {
		rawExisting = map[string]json.RawMessage{}
	}
	if existing == nil {
		existing = map[string]map[string]float64{}
	}
	seen := map[string]bool{}
	for model, tiers := range p.Upsert {
		family := scopedVideoFamily(model)
		if family == "" || seen[family] || len(tiers) == 0 {
			return nil, ErrScopedGroupPricingInvalid
		}
		seen[family] = true
		prices := map[string]float64{}
		for tier, price := range tiers {
			n, ok := LookupVideoBillingResolution(tier)
			if !ok || price == nil || *price < 0 {
				return nil, ErrScopedGroupPricingInvalid
			}
			if _, duplicate := prices[n]; duplicate {
				return nil, ErrScopedGroupPricingInvalid
			}
			prices[n] = *price
		}
		existing[family] = prices
		b, _ := json.Marshal(prices)
		rawExisting[family] = b
	}
	for _, model := range p.Remove {
		family := scopedVideoFamily(model)
		if family == "" || seen[family] {
			return nil, ErrScopedGroupPricingInvalid
		}
		seen[family] = true
		delete(existing, family)
		delete(rawExisting, family)
	}
	if len(rawExisting) == 0 {
		if len(existing) == 0 && (len(raw) == 0 || string(raw) == "null" || string(raw) == "{}") {
			return raw, nil
		}
		return json.RawMessage("null"), nil
	}
	// Reuse the established family/tier validation, but do not reserialize
	// untouched stored prices through float64.
	if len(NormalizeVideoModelPrices(existing)) != len(rawExisting) {
		return nil, ErrScopedGroupPricingInvalid
	}
	return json.Marshal(rawExisting)
}

func ValidateScopedGroupPriceRead(row ScopedGroupPriceRow) error {
	if _, _, err := decodeScopedPriceCards(row["model_pricing"], row.Text("platform")); err != nil {
		return err
	}
	_, err := decodeScopedVideoPrices(row["video_model_prices"])
	return err
}

// ApplyScopedGroupPricePatch operates on the already locked row. Only changed
// allowed fields are returned to the repository for a single partial update.
func ApplyScopedGroupPricePatch(row, fields ScopedGroupPriceRow, policy *adminaccess.Policy, id int64) (ScopedGroupPriceRow, error) {
	if len(fields) == 0 {
		return nil, ErrScopedGroupPricingInvalid
	}
	platform := row.Text("platform")
	if _, sale := fields["video_sale_patch"]; sale {
		return applyVideoSale(row, fields, policy, id, nil)
	}
	// Scope the ordinary versioned video contract to a single video patch.
	videoOnly := false
	if policy != nil && policy.HasGroupFull(id) {
		policy = nil
	} else if policy != nil && policy.HasVideoFull() && len(fields) == 2 && fields["expected_updated_at"] != nil && (fields["video_presentation_patch"] != nil || fields["model_pricing_patch"] != nil) {
		videoOnly = true
		policy = nil
	}
	if policy != nil && fields["video_presentation_patch"] != nil {
		var raw map[string]json.RawMessage
		if json.Unmarshal(fields["video_presentation_patch"], &raw) == nil && raw["official_comparisons"] != nil {
			if row.Text("subscription_type") != "standard" {
				return nil, ErrGroupNotFound
			}
			return scopedOfficialPatch(row, fields, policy.VideoModels(adminaccess.VideoOfficialWrite, id, platform))
		}
		return scopedVideoNotesPatch(row, fields, policy.VideoNoteModels(id, platform))
	}
	if err := validateVideoGroupPatchTime(row, fields, policy); err != nil {
		return nil, err
	}
	out := maps.Clone(row)
	touchedPeak, touchedBatch := false, false
	for key, raw := range fields {
		if key == "expected_updated_at" || key == "video_presentation_patch" {
			continue
		}
		permission := "groups.pricing.write"
		if key == "status" {
			permission = "groups.status.write"
		}
		if policy != nil && !policy.AllowsGroupConfig(permission, id, platform) {
			return nil, infraerrors.Forbidden("SCOPED_GROUP_FORBIDDEN", "分组字段未授权")
		}
		switch key {
		case "model_pricing_patch":
			var flags map[string]json.RawMessage
			if json.Unmarshal(raw, &flags) != nil {
				return nil, errScopedGroupPricingStructure
			}
			if _, present := flags["create_only"]; present {
				if policy != nil {
					return nil, infraerrors.Forbidden("SCOPED_GROUP_FORBIDDEN", "分组字段未授权")
				}
				if fields["expected_updated_at"] == nil || string(flags["create_only"]) != "true" {
					return nil, ErrVideoPresentationInvalid
				}
			}
			b, err := patchScopedCards(row["model_pricing"], raw, platform, videoOnly)
			if err != nil {
				return nil, err
			}
			out["model_pricing"] = b
		case "video_model_prices_patch":
			b, err := scopedVideoPricePatch(row["video_model_prices"], raw)
			if err != nil {
				return nil, err
			}
			out["video_model_prices"] = b
		case "status":
			var status string
			if json.Unmarshal(raw, &status) != nil || !slices.Contains([]string{StatusActive, "inactive"}, status) {
				return nil, ErrScopedGroupPricingInvalid
			}
			out[key] = raw
		case "long_context_pricing_enabled", "image_count_billing", "image_rate_independent", "video_rate_independent", "peak_rate_enabled", "free_openai_fast":
			var b *bool
			if json.Unmarshal(raw, &b) != nil || b == nil {
				return nil, ErrScopedGroupPricingInvalid
			}
			if key == "image_count_billing" && (!row.Bool("allow_image_generation") || (platform != PlatformComposite && platform != PlatformOpenAI)) {
				*b = false
			}
			if key == "free_openai_fast" && !groupSupportsOpenAIFast(platform) {
				*b = false
			}
			out.Set(key, *b)
		case "peak_start", "peak_end":
			var value *string
			if json.Unmarshal(raw, &value) != nil || value == nil {
				return nil, ErrScopedGroupPricingInvalid
			}
			out.Set(key, *value)
		case "rate_multiplier", "image_rate_multiplier", "batch_image_discount_multiplier", "batch_image_hold_multiplier", "video_rate_multiplier", "peak_rate_multiplier":
			var value *float64
			if json.Unmarshal(raw, &value) != nil || value == nil || (key == "rate_multiplier" && *value <= 0) || (key != "peak_rate_multiplier" && *value < 0) {
				return nil, ErrScopedGroupPricingInvalid
			}
			out.Set(key, *value)
		case "image_price_1k", "image_price_2k", "image_price_4k", "image_price_8k", "video_price_480p", "video_price_720p", "video_price_1080p", "web_search_price_per_call", "search_price_per_1k", "audio_realtime_price_per_min", "audio_tts_price_per_million_chars", "audio_stt_price_per_hour":
			var value *float64
			if json.Unmarshal(raw, &value) != nil || value == nil {
				return nil, ErrScopedGroupPricingInvalid
			}
			out.Set(key, normalizePrice(value))
		default:
			return nil, errScopedGroupPricingStructure
		}
		touchedPeak = touchedPeak || strings.HasPrefix(key, "peak_")
		touchedBatch = touchedBatch || key == "batch_image_discount_multiplier" || key == "batch_image_hold_multiplier"
	}
	if touchedBatch && out.Number("batch_image_hold_multiplier") < out.Number("batch_image_discount_multiplier") {
		return nil, infraerrors.BadRequest("SCOPED_GROUP_BATCH_MULTIPLIER", "冻结倍率不能小于折扣倍率")
	}
	if touchedPeak {
		sub := out.Text("subscription_type")
		enabled, start, end, mult := NormalizePeakRateConfig(sub, out.Bool("peak_rate_enabled"), out.Text("peak_start"), out.Text("peak_end"), out.Number("peak_rate_multiplier"))
		if ValidatePeakRateConfig(sub, enabled, start, end, mult) != nil {
			return nil, infraerrors.BadRequest("SCOPED_GROUP_PEAK_CONFIG", "高峰时段或倍率无效")
		}
		out.Set("peak_rate_enabled", enabled)
		out.Set("peak_start", start)
		out.Set("peak_end", end)
		out.Set("peak_rate_multiplier", mult)
	}
	if raw, ok := fields["video_presentation_patch"]; ok {
		b, err := videoPresentationPatch(out, raw)
		if err != nil {
			return nil, err
		}
		out["video_presentation"] = b
	}
	changes := ScopedGroupPriceRow{}
	for key, value := range out {
		if !ScopedGroupJSONEqual(row[key], value) {
			changes[key] = value
		}
	}
	return changes, nil
}

type ScopedGroupPricingResult struct {
	ID                     int64                              `json:"id"`
	UpdatedAt              time.Time                          `json:"updated_at"`
	VideoPresentation      *map[string]VideoModelPresentation `json:"video_presentation,omitempty"`
	OfficialComparisonOnly bool                               `json:"-"`
}
type scopedGroupPricingRepository interface {
	ScopedAdminReadGroupPricing(context.Context, int64, bool, bool) (ScopedGroupPriceRow, *Group, error)
	ScopedAdminPatchGroupPricing(context.Context, int64, ScopedGroupPriceRow) (ScopedGroupPricingResult, bool, error)
}

func (s *adminServiceImpl) ScopedAdminReadGroupPricing(ctx context.Context, id int64, full, channel bool) (ScopedGroupPriceRow, *Group, error) {
	if err := s.ValidateSimpleModeGroupOperation(AdminGroupOperationCompositeRoute); err != nil {
		return nil, nil, err
	}
	repo, ok := s.groupRepo.(scopedGroupPricingRepository)
	if !ok {
		return nil, nil, infraerrors.ServiceUnavailable("SCOPED_GROUP_UNAVAILABLE", "分组定价服务不可用")
	}
	return repo.ScopedAdminReadGroupPricing(ctx, id, full, channel)
}
func (s *adminServiceImpl) ScopedAdminPatchGroupPricing(ctx context.Context, id int64, fields ScopedGroupPriceRow) (ScopedGroupPricingResult, error) {
	if err := s.ValidateSimpleModeGroupOperation(AdminGroupOperationCompositeRoute); err != nil {
		return ScopedGroupPricingResult{}, err
	}
	repo, ok := s.groupRepo.(scopedGroupPricingRepository)
	if !ok {
		return ScopedGroupPricingResult{}, infraerrors.ServiceUnavailable("SCOPED_GROUP_UNAVAILABLE", "分组定价服务不可用")
	}
	result, changed, err := repo.ScopedAdminPatchGroupPricing(ctx, id, fields)
	if err == nil && changed && !result.OfficialComparisonOnly && s.authCacheInvalidator != nil {
		s.authCacheInvalidator.InvalidateAuthCacheByGroupID(ctx, id)
	}
	return result, err
}

func scopedPriceCardEqual(platform string, left, right ChannelModelPricing) bool {
	canonical := func(p ChannelModelPricing) ChannelModelPricing {
		p = p.Clone()
		p.ID = 0
		p.ChannelID = 0
		p.CreatedAt = time.Time{}
		p.UpdatedAt = time.Time{}
		if p.Platform == "" {
			p.Platform = platform
		}
		if p.BillingMode == "" {
			p.BillingMode = BillingModeToken
		}
		for i := range p.Intervals {
			p.Intervals[i].ID = 0
			p.Intervals[i].PricingID = 0
			p.Intervals[i].CreatedAt = time.Time{}
			p.Intervals[i].UpdatedAt = time.Time{}
		}
		return p
	}
	return reflect.DeepEqual(canonical(left), canonical(right))
}
