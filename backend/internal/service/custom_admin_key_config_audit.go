package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"slices"
	"sort"
)

// Dedicated audit channel for committed configuration changes. Only these
// typed, sanitized summaries are handed to the existing asynchronous audit.
type ScopedConfigAudit struct {
	Changes   []ScopedConfigAuditChange `json:"changes,omitempty"`
	FailedIDs []int64                   `json:"failed_ids,omitempty"`
}
type ScopedConfigAuditChange struct {
	ID       int64                    `json:"id"`
	Fields   []ScopedConfigAuditField `json:"fields,omitempty"`
	NoChange bool                     `json:"no_change"`
}
type ScopedConfigAuditField struct {
	Field  string                  `json:"field"`
	Before *ScopedConfigAuditValue `json:"before,omitempty"`
	After  *ScopedConfigAuditValue `json:"after,omitempty"`
}
type ScopedConfigAuditValue struct {
	Number *float64                  `json:"number,omitempty"`
	Bool   *bool                     `json:"bool,omitempty"`
	Enum   string                    `json:"enum,omitempty"`
	Digest string                    `json:"sha256,omitempty"`
	Items  []ScopedConfigAuditValue  `json:"items,omitempty"`
	Fields []ScopedConfigAuditMember `json:"fields,omitempty"`
}
type ScopedConfigAuditMember struct {
	Key       string                 `json:"key,omitempty"`
	KeyDigest string                 `json:"key_sha256,omitempty"`
	Value     ScopedConfigAuditValue `json:"value"`
}
type scopedConfigAuditContextKey struct{}

func WithScopedConfigAudit(ctx context.Context, a *ScopedConfigAudit) context.Context {
	return context.WithValue(ctx, scopedConfigAuditContextKey{}, a)
}
func RecordScopedConfigAudit(ctx context.Context, change ScopedConfigAuditChange) {
	if a, ok := ctx.Value(scopedConfigAuditContextKey{}).(*ScopedConfigAudit); ok && a != nil {
		a.Changes = append(a.Changes, change)
	}
}
func RecordScopedConfigFailure(ctx context.Context, id int64) {
	if a, ok := ctx.Value(scopedConfigAuditContextKey{}).(*ScopedConfigAudit); ok && a != nil {
		a.FailedIDs = append(a.FailedIDs, id)
	}
}
func scopedConfigDigest(text string) string {
	hash := sha256.Sum256([]byte(text))
	return hex.EncodeToString(hash[:])
}
func scopedAuditValue(v any, field string) ScopedConfigAuditValue {
	switch val := v.(type) {
	case float64:
		return ScopedConfigAuditValue{Number: &val}
	case bool:
		return ScopedConfigAuditValue{Bool: &val}
	case string:
		// The only plaintext values are a closed set of known enums.
		if (field == "billing_mode" && BillingMode(val).IsValid()) || (field == "status" && slices.Contains([]string{"active", "inactive", "error"}, val)) || ((field == "resolutions" || field == "tier_label") && slices.Contains([]string{"480p", "720p", "1080p"}, val)) {
			return ScopedConfigAuditValue{Enum: val}
		}
		return ScopedConfigAuditValue{Digest: scopedConfigDigest(val)}
	case []any:
		out := ScopedConfigAuditValue{Items: make([]ScopedConfigAuditValue, 0, len(val))}
		for _, item := range val {
			out.Items = append(out.Items, scopedAuditValue(item, field))
		}
		return out
	case map[string]any:
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := ScopedConfigAuditValue{Fields: make([]ScopedConfigAuditMember, 0, len(keys))}
		for _, k := range keys {
			// Only known schema names are exposed, all model identifiers and
			// arbitrary map keys are hashed, never serialized verbatim.
			valueField := k
			if field == "model_mapping" || field == "compact_model_mapping" {
				valueField = "model_id"
			}
			member := ScopedConfigAuditMember{KeyDigest: scopedConfigDigest(k), Value: scopedAuditValue(val[k], valueField)}
			if field != "model_mapping" && field != "compact_model_mapping" && field != "video_model_prices" && slices.Contains([]string{"platform", "models", "billing_mode", "input_price", "output_price", "cache_write_price", "cache_write_1h_price", "cache_write_12h_price", "cache_read_price", "fast_multiplier", "flex_multiplier", "ultrafast_multiplier", "reasoning_effort_multipliers", "image_input_price", "image_output_price", "per_request_price", "intervals", "min_tokens", "max_tokens", "tier_label", "input_multiplier", "output_multiplier", "cache_write_multiplier", "cache_read_multiplier", "sort_order", "resolutions", "min_seconds", "max_seconds", "default_seconds", "enabled", "480p", "720p", "1080p"}, k) {
				member.Key = k
				member.KeyDigest = ""
			}
			out.Fields = append(out.Fields, member)
		}
		return out
	default:
		return ScopedConfigAuditValue{}
	}
}
func scopedAuditField(key string, before, after any) (ScopedConfigAuditField, bool) {
	// Only explicitly selected config fields may enter this function.
	b, err := json.Marshal(before)
	if err != nil {
		return ScopedConfigAuditField{}, false
	}
	a, err := json.Marshal(after)
	if err != nil {
		return ScopedConfigAuditField{}, false
	}
	if bytes.Equal(b, a) {
		return ScopedConfigAuditField{}, false
	}
	var x, y any
	if json.Unmarshal(b, &x) != nil || json.Unmarshal(a, &y) != nil || reflect.DeepEqual(x, y) {
		return ScopedConfigAuditField{}, false
	}
	bv, av := scopedAuditValue(x, key), scopedAuditValue(y, key)
	return ScopedConfigAuditField{Field: key, Before: &bv, After: &av}, true
}
func ScopedGroupConfigChange(id int64, before, after ScopedGroupPriceRow) ScopedConfigAuditChange {
	change := ScopedConfigAuditChange{ID: id}
	for _, key := range append([]string{"status", "model_allowlist"}, ScopedGroupPriceColumns...) {
		if b, ok := before[key]; ok {
			if a, ok := after[key]; ok {
				if f, changed := scopedAuditField(key, b, a); changed {
					change.Fields = append(change.Fields, f)
				}
			}
		}
	}
	change.NoChange = len(change.Fields) == 0
	return change
}
func scopedAccountConfigChange(before, after *Account, fields map[string]json.RawMessage) ScopedConfigAuditChange {
	change := ScopedConfigAuditChange{ID: before.ID}
	add := func(key string, b, a any) {
		if f, changed := scopedAuditField(key, b, a); changed {
			change.Fields = append(change.Fields, f)
		}
	}
	if fields["status"] != nil {
		add("status", before.Status, after.Status)
	}
	if fields["status"] != nil || fields["schedulable"] != nil {
		add("schedulable", before.Schedulable, after.Schedulable)
	}
	if fields["rate_multiplier"] != nil {
		add("rate_multiplier", before.RateMultiplier, after.RateMultiplier)
	}
	if scopedOldMappingSubmitted(fields) || fields["model_mapping_patch"] != nil {
		add("model_mapping", before.Credentials["model_mapping"], after.Credentials["model_mapping"])
	}
	if fields["compact_model_mapping_patch"] != nil {
		add("compact_model_mapping", before.Credentials["compact_model_mapping"], after.Credentials["compact_model_mapping"])
	}
	if fields["video_settings_patch"] != nil {
		b, _ := ScopedVideoConfig(before)
		a, _ := ScopedVideoConfig(after)
		add("openai_videos", b, a)
		add("videos_enabled", ScopedVideoEnabled(before), ScopedVideoEnabled(after))
	}
	change.NoChange = len(change.Fields) == 0
	return change
}

func scopedOldMappingSubmitted(fields map[string]json.RawMessage) bool {
	var credentials map[string]json.RawMessage
	return json.Unmarshal(fields["credentials"], &credentials) == nil && credentials["model_mapping"] != nil
}
