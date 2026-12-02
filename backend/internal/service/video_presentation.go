package service

import (
	"encoding/json"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// VideoModelPresentation is public, display-only metadata. It is never used in
// price matching, capability validation or scheduling.
type VideoModelPresentation struct {
	Note string `json:"note,omitempty"`
	Rank int    `json:"rank,omitempty"`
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
	return &entry
}

func videoPresentationPatch(row ScopedGroupPriceRow, patch json.RawMessage) (json.RawMessage, error) {
	var input struct {
		Notes map[string]*string `json:"notes"`
		Order *[]string          `json:"order"`
	}
	if adminaccess.DecodeStrictJSON(patch, &input) != nil || (input.Notes == nil && input.Order == nil) {
		return nil, ErrVideoPresentationInvalid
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
	for id, note := range input.Notes {
		if !validVideoPresentationID(id) || note == nil || !validVideoPresentationNote(*note) {
			return nil, ErrVideoPresentationInvalid
		}
		value, present := entries[id]
		n := strings.TrimSpace(*note)
		if !matches(id) && !(present && n == "") {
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
	for id, value := range entries {
		if value.Note == "" && value.Rank == 0 {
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
