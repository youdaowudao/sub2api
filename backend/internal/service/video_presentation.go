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

// VideoModelPresentation is display-only metadata. It is never used in
// price matching, capability validation or scheduling.
type VideoModelPresentation struct {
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

// DecodeVideoPresentation tolerates a missing field from an old database/cache.
func DecodeVideoPresentation(raw json.RawMessage) map[string]VideoModelPresentation {
	var value map[string]VideoModelPresentation
	if len(raw) == 0 || json.Unmarshal(raw, &value) != nil {
		return nil
	}
	for id, entry := range value {
		if !validVideoPresentationID(id) || !validVideoPresentationNote(entry.Note) || entry.Rank < 0 {
			delete(value, id)
		}
	}
	return value
}

func videoCatalogPresentation(group *Group, model string) *VideoModelPresentation {
	entry, ok := group.VideoPresentation[model]
	if !ok || (entry.Note == "" && entry.Rank == 0) {
		return nil
	}
	return &VideoModelPresentation{Note: entry.Note, Rank: entry.Rank}
}

// VideoPresentationForAuth keeps only the fields required to build the Key catalog.
func VideoPresentationForAuth(entries map[string]VideoModelPresentation) map[string]VideoModelPresentation {
	return projectVideoPresentation(entries, true)
}

func projectVideoPresentation(entries map[string]VideoModelPresentation, internal bool) map[string]VideoModelPresentation {
	var projected map[string]VideoModelPresentation
	for id, entry := range entries {
		if len(entry.OfficialComparisons) == 0 && (internal || entry.Success == nil) {
			continue
		}
		if projected == nil {
			projected = maps.Clone(entries)
		}
		entry.OfficialComparisons = nil
		if !internal {
			entry.Success = nil
		}
		if entry.Note == "" && entry.Rank == 0 && entry.Success == nil {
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
	var input struct {
		Success             map[string]*VideoSuccessManual `json:"success"`
		Notes               map[string]*string             `json:"notes"`
		Order               *[]string                      `json:"order"`
		OfficialComparisons json.RawMessage                `json:"official_comparisons"`
	}
	if adminaccess.DecodeStrictJSON(patch, &input) != nil || (input.Success == nil && input.Notes == nil && input.Order == nil && input.OfficialComparisons == nil) {
		return nil, ErrVideoPresentationInvalid
	}
	var officialComparisons map[string]map[string]*VideoOfficialComparison
	if input.OfficialComparisons != nil && (adminaccess.DecodeStrictJSON(input.OfficialComparisons, &officialComparisons) != nil || officialComparisons == nil) {
		return nil, ErrVideoOfficialComparisonInvalid
	}
	_, cards, err := decodeScopedPriceCards(row["model_pricing"], row.Text("platform"))
	if err != nil {
		return nil, err
	}
	group := &Group{ModelPricing: cards}
	entries := DecodeVideoPresentation(row["video_presentation"])
	if entries == nil {
		entries = map[string]VideoModelPresentation{}
	}
	matches := func(id string) bool {
		card := matchGroupModelPricingForRelay(group, id, true)
		return card != nil && card.BillingMode == BillingModeVideo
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
			value.Rank = 0
			entries[id] = value
		}
		seen := map[string]bool{}
		for i, id := range *input.Order {
			if !validVideoPresentationID(id) || seen[id] || !matches(id) {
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
			if !matches(id) || !comparison.valid() {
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
		if value.Note == "" && value.Rank == 0 && value.Success == nil && len(value.OfficialComparisons) == 0 {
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
