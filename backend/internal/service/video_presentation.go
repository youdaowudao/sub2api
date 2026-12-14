package service

import (
	"encoding/json"
	"maps"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

type VideoCategory struct {
	Family  string `json:"family,omitempty"`
	Variant string `json:"variant,omitempty"`
}

func (c VideoCategory) valid() bool {
	return validVideoPresentationNote(c.Family) && validVideoPresentationNote(c.Variant)
}

// Only explicit sales actions may change Paused or PausedSpecs.
type VideoModelPresentation struct {
	VideoCategory
	SlotNotes           map[string]string                  `json:"slot_notes,omitempty"`
	PausedSpecs         []VideoSpecPause                   `json:"paused_specs,omitempty"`
	Paused              bool                               `json:"paused,omitempty"`
	Success             *VideoSuccessManual                `json:"success,omitempty"`
	Note                string                             `json:"note,omitempty"`
	Rank                int                                `json:"rank,omitempty"`
	OfficialComparisons map[string]VideoOfficialComparison `json:"official_comparisons,omitempty"`
}

var ErrVideoPresentationConflict = infraerrors.Conflict("VIDEO_PRESENTATION_CONFLICT", "配置已变化，本次未保存，请刷新后重新修改")
var ErrVideoPriceAlreadyExists = infraerrors.Conflict("VIDEO_PRICE_ALREADY_EXISTS", "已有价卡匹配此模型，本次未新增；请编辑现有视频价卡或在原分组管理核实冲突")
var ErrVideoPresentationInvalid = infraerrors.BadRequest("VIDEO_PRESENTATION_INVALID", "说明或顺序无效，本次未保存，请核对模型及文本")

func validVideoPresentationID(id string) bool {
	return id != "" && strings.TrimSpace(id) == id && utf8.ValidString(id) && utf8.RuneCountInString(id) <= 100 && !strings.Contains(id, "*") &&
		strings.IndexFunc(id, unicode.IsControl) < 0
}

func validVideoPresentationNote(note string) bool {
	return utf8.ValidString(note) && utf8.RuneCountInString(note) <= 300 && strings.IndexFunc(note, func(r rune) bool {
		return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t'
	}) < 0
}

func DecodeVideoPresentation(raw json.RawMessage) map[string]VideoModelPresentation {
	value, _ := DecodeVideoPresentationChecked(raw)
	return value
}

// DecodeVideoPresentationChecked returns the same projection for older rows
// and reports whether editing it would discard malformed metadata.
func DecodeVideoPresentationChecked(raw json.RawMessage) (map[string]VideoModelPresentation, bool) {
	var value map[string]VideoModelPresentation
	if len(raw) == 0 {
		return nil, false
	}
	invalid := json.Unmarshal(raw, &value) != nil
	if invalid {
		// Salvage explicit pauses even when unrelated display metadata cannot decode.
		var entries map[string]json.RawMessage
		if json.Unmarshal(raw, &entries) != nil {
			return nil, true
		}
		value = map[string]VideoModelPresentation{}
		for id, v := range entries {
			entry := recoverVideoPauses(v)
			if entry.Paused || len(entry.PausedSpecs) > 0 {
				value[id] = entry
			}
		}
	}
	for id, entry := range value {
		bad := !validVideoPresentationID(id) || !validVideoPresentationNote(entry.Note) || entry.Rank < 0 || !entry.VideoCategory.valid()
		for k, n := range entry.SlotNotes {
			if !validVideoOfficialKey(k) || !validVideoPresentationNote(n) {
				bad = true
			}
		}
		for _, p := range entry.PausedSpecs {
			if !p.valid() {
				bad = true
			}
		}
		if bad {
			invalid = true
			safe := recoverVideoPauses(mustVideoJSON(entry))
			if safe.Paused || len(safe.PausedSpecs) > 0 {
				value[id] = safe
			} else {
				delete(value, id)
			}
		}
	}
	return value, invalid
}

func videoCatalogPresentation(group *Group, model string) *VideoModelPresentation {
	entry, ok := group.VideoPresentation[model]
	if !ok || (entry.Note == "" && entry.Rank == 0 && entry.VideoCategory == (VideoCategory{})) {
		return nil
	}
	return &VideoModelPresentation{VideoCategory: entry.VideoCategory, Note: entry.Note, Rank: entry.Rank}
}

// VideoPresentationForAuth keeps only the fields required to build the Key catalog.
func VideoPresentationForAuth(entries map[string]VideoModelPresentation) map[string]VideoModelPresentation {
	return projectVideoPresentation(entries, true)
}

func projectVideoPresentation(entries map[string]VideoModelPresentation, internal bool) map[string]VideoModelPresentation {
	var projected map[string]VideoModelPresentation
	for id, entry := range entries {
		if len(entry.OfficialComparisons) == 0 && len(entry.SlotNotes) == 0 && entry.VideoCategory == (VideoCategory{}) && (internal || (entry.Success == nil && !entry.Paused && len(entry.PausedSpecs) == 0)) {
			continue
		}
		if projected == nil {
			projected = maps.Clone(entries)
		}
		entry.OfficialComparisons = nil
		entry.VideoCategory = VideoCategory{}
		entry.SlotNotes = nil
		if !internal {
			entry.Success = nil
			entry.Paused = false
			entry.PausedSpecs = nil
		}
		if !entry.Paused && len(entry.PausedSpecs) == 0 && entry.Note == "" && entry.Rank == 0 && entry.Success == nil {
			delete(projected, id)
		} else {
			projected[id] = entry
		}
	}
	if projected != nil {
		return projected
	}
	return entries
}

func videoPresentationPatch(row ScopedGroupPriceRow, patch json.RawMessage) (json.RawMessage, error) {
	entries, invalid := DecodeVideoPresentationChecked(row["video_presentation"])
	if invalid {
		return nil, ErrVideoPresentationInvalid
	}
	var input struct {
		Categories map[string]*struct {
			Family  *string `json:"family"`
			Variant *string `json:"variant"`
		} `json:"categories"`
		SlotNotes           map[string]map[string]*string  `json:"slot_notes"`
		Success             map[string]*VideoSuccessManual `json:"success"`
		Notes               map[string]*string             `json:"notes"`
		Order               *[]string                      `json:"order"`
		OfficialComparisons json.RawMessage                `json:"official_comparisons"`
	}
	if adminaccess.DecodeStrictJSON(patch, &input) != nil || (input.Categories == nil && input.SlotNotes == nil && input.Success == nil && input.Notes == nil && input.Order == nil && input.OfficialComparisons == nil) {
		return nil, ErrVideoPresentationInvalid
	}
	var officialComparisons map[string]map[string]*VideoOfficialComparison
	if input.OfficialComparisons != nil {
		var err error
		officialComparisons, err = decodeVideoComparisons(input.OfficialComparisons)
		if err != nil {
			return nil, err
		}
	}
	_, cards, err := decodeScopedPriceCards(row["model_pricing"], row.Text("platform"))
	if err != nil {
		return nil, err
	}
	group := &Group{ModelPricing: cards}
	if entries == nil {
		entries = map[string]VideoModelPresentation{}
	}
	matches := func(id string) bool {
		card := matchGroupModelPricingForRelay(group, id, true)
		return card != nil && card.BillingMode == BillingModeVideo
	}
	for id, c := range input.Categories {
		if !validVideoPresentationID(id) || c != nil && !matches(id) {
			return nil, ErrVideoPresentationInvalid
		}
		entry := entries[id]
		if c == nil {
			entry.VideoCategory = VideoCategory{}
		} else {
			if c.Family != nil {
				entry.Family = strings.TrimSpace(*c.Family)
			}
			if c.Variant != nil {
				entry.Variant = strings.TrimSpace(*c.Variant)
			}
			if !entry.VideoCategory.valid() {
				return nil, ErrVideoPresentationInvalid
			}
		}
		entries[id] = entry
	}
	for id, notes := range input.SlotNotes {
		if !validVideoPresentationID(id) || len(notes) == 0 {
			return nil, ErrVideoPresentationInvalid
		}
		entry := entries[id]
		if entry.SlotNotes == nil {
			entry.SlotNotes = map[string]string{}
		}
		for k, n := range notes {
			if !validVideoOfficialKey(k) || n != nil && (!matches(id) || !validVideoPresentationNote(*n)) {
				return nil, ErrVideoPresentationInvalid
			}
			if n == nil || strings.TrimSpace(*n) == "" {
				delete(entry.SlotNotes, k)
			} else {
				entry.SlotNotes[k] = strings.TrimSpace(*n)
			}
		}
		entries[id] = entry
	}
	for id, config := range input.Success {
		if !validVideoPresentationID(id) {
			return nil, errVideoSuccessInvalid
		}
		if config != nil {
			if !matches(id) || len(config.Supply) != 64 || len(config.Manual) == 0 {
				return nil, errVideoSuccessInvalid
			}
			for _, record := range config.Manual {
				if record.display("", time.Now()) == nil {
					return nil, errVideoSuccessInvalid
				}
			}
		}
		value := entries[id]
		value.Success = config
		entries[id] = value
	}
	for id, note := range input.Notes {
		if !validVideoPresentationID(id) || note == nil || !validVideoPresentationNote(*note) {
			return nil, ErrVideoPresentationInvalid
		}
		value, present := entries[id]
		n := strings.TrimSpace(*note)
		if !matches(id) && (!present || n != "") {
			return nil, ErrVideoPresentationInvalid
		}
		value.Note = n
		entries[id] = value
	}
	if input.Order != nil {
		for id, value := range entries {
			if value.Paused || len(value.PausedSpecs) > 0 {
				continue
			}
			value.Rank = 0
			entries[id] = value
		}
		seen := map[string]bool{}
		for i, id := range *input.Order {
			if !validVideoPresentationID(id) || seen[id] || entries[id].Paused || !matches(id) {
				return nil, ErrVideoPresentationInvalid
			}
			seen[id] = true
			value := entries[id]
			value.Rank = i + 1
			entries[id] = value
		}
	}
	for id, patch := range officialComparisons {
		if !validVideoPresentationID(id) || patch == nil {
			return nil, ErrVideoOfficialComparisonInvalid
		}
		value := entries[id]
		for key, comparison := range patch {
			if !validVideoOfficialKey(key) {
				return nil, ErrVideoOfficialComparisonInvalid
			}
			if comparison == nil {
				delete(value.OfficialComparisons, key)
				continue
			}
			if !matches(id) || !comparison.validFor(key) {
				return nil, ErrVideoOfficialComparisonInvalid
			}
			if value.OfficialComparisons == nil {
				value.OfficialComparisons = make(map[string]VideoOfficialComparison)
			}
			value.OfficialComparisons[key] = *comparison
		}
		entries[id] = value
	}
	for id, value := range entries {
		if !value.Paused && len(value.PausedSpecs) == 0 && len(value.SlotNotes) == 0 && value.VideoCategory == (VideoCategory{}) && value.Note == "" && value.Rank == 0 && value.Success == nil && len(value.OfficialComparisons) == 0 {
			delete(entries, id)
		}
	}
	if len(entries) == 0 {
		return json.RawMessage("null"), nil
	}
	return json.Marshal(entries)
}

func validateVideoGroupPatchTime(row, fields ScopedGroupPriceRow, policy *adminaccess.Policy) error {
	if fields["expected_updated_at"] == nil && fields["video_presentation_patch"] == nil {
		return nil
	}
	if policy != nil {
		return infraerrors.Forbidden("SCOPED_GROUP_FORBIDDEN", "分组字段未授权")
	}
	var expected, current time.Time
	if json.Unmarshal(fields["expected_updated_at"], &expected) != nil || expected.IsZero() ||
		json.Unmarshal(row["updated_at"], &current) != nil {
		return ErrVideoPresentationInvalid
	}
	if row.Text("platform") != PlatformOpenAI || row.Text("subscription_type") != "standard" {
		return ErrVideoPresentationInvalid
	}
	if !expected.Equal(current) {
		return ErrVideoPresentationConflict
	}
	return nil
}

func scopedOfficialPatch(row, fields ScopedGroupPriceRow, allowed map[string]bool) (ScopedGroupPriceRow, error) {
	denied := infraerrors.Forbidden("SCOPED_GROUP_FORBIDDEN", "分组字段未授权")
	var input struct {
		Official map[string]map[string]json.RawMessage `json:"official_comparisons"`
	}
	patch := fields["video_presentation_patch"]
	if len(fields) != 2 || fields["expected_updated_at"] == nil || adminaccess.DecodeStrictJSON(patch, &input) != nil || len(input.Official) == 0 {
		return nil, denied
	}
	for model := range input.Official {
		if !allowed[model] {
			return nil, denied
		}
	}
	if err := validateVideoGroupPatchTime(row, fields, nil); err != nil {
		return nil, err
	}
	if _, err := videoPresentationPatch(row, patch); err != nil {
		return nil, err
	}
	entries, err := rawVideoEntries(row["video_presentation"])
	if err != nil {
		return nil, err
	}
	for model, updates := range input.Official {
		entry, err := rawVideoEntries(entries[model])
		if err != nil {
			return nil, err
		}
		slots, err := rawVideoEntries(entry["official_comparisons"])
		if err != nil {
			return nil, err
		}
		for k, v := range updates {
			if string(v) == "null" {
				delete(slots, k)
			} else {
				slots[k] = v
			}
		}
		if len(slots) == 0 {
			delete(entry, "official_comparisons")
		} else {
			entry.Set("official_comparisons", slots)
		}
		if len(entry) == 0 {
			delete(entries, model)
		} else {
			entries.Set(model, entry)
		}
	}
	return videoEntryChanges(row, entries), nil
}

func rawVideoEntries(raw json.RawMessage) (ScopedGroupPriceRow, error) {
	var entries ScopedGroupPriceRow
	if len(raw) > 0 && json.Unmarshal(raw, &entries) != nil {
		return nil, ErrVideoPresentationInvalid
	}
	if entries == nil {
		entries = ScopedGroupPriceRow{}
	}
	return entries, nil
}
func videoEntryChanges(row, entries ScopedGroupPriceRow) ScopedGroupPriceRow {
	if len(entries) == 0 {
		entries = nil
	}
	b, _ := json.Marshal(entries)
	out := ScopedGroupPriceRow{}
	if !ScopedGroupJSONEqual(row["video_presentation"], b) {
		out["video_presentation"] = b
	}
	return out
}

// Restricted edits must preserve all other JSON, including fields from newer versions.
func scopedVideoNotesPatch(row, fields ScopedGroupPriceRow, allowed map[string]bool) (ScopedGroupPriceRow, error) {
	var input struct {
		Notes map[string]*string `json:"notes"`
	}
	patch := fields["video_presentation_patch"]
	denied := infraerrors.Forbidden("SCOPED_GROUP_FORBIDDEN", "分组字段未授权")
	if len(fields) != 2 || fields["expected_updated_at"] == nil || adminaccess.DecodeStrictJSON(patch, &input) != nil || len(input.Notes) == 0 {
		return nil, denied
	}
	for model := range input.Notes {
		if !allowed[model] {
			return nil, denied
		}
	}
	if err := validateVideoGroupPatchTime(row, fields, nil); err != nil {
		return nil, err
	}
	if _, err := videoPresentationPatch(row, patch); err != nil {
		return nil, err
	}
	original := row["video_presentation"]
	var entries map[string]json.RawMessage
	if len(original) > 0 && json.Unmarshal(original, &entries) != nil {
		return nil, ErrVideoPresentationInvalid
	}
	if entries == nil {
		entries = make(map[string]json.RawMessage)
	}
	for id, note := range input.Notes {
		entry := ScopedGroupPriceRow{}
		if raw, ok := entries[id]; ok && (json.Unmarshal(raw, &entry) != nil || entry == nil) {
			return nil, ErrVideoPresentationInvalid
		}
		if n := strings.TrimSpace(*note); n != "" {
			entry.Set("note", n)
		} else {
			delete(entry, "note")
		}
		if len(entry) == 0 {
			delete(entries, id)
		} else {
			entries[id], _ = json.Marshal(entry)
		}
	}
	if len(entries) == 0 {
		entries = nil
	}
	updated, err := json.Marshal(entries)
	if err != nil {
		return nil, ErrVideoPresentationInvalid
	}
	if ScopedGroupJSONEqual(original, updated) {
		return nil, nil
	}
	return ScopedGroupPriceRow{"video_presentation": updated}, nil
}
