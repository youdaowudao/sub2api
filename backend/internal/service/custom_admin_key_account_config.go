package service

import (
	"encoding/json"
	"maps"
	"slices"
	"sort"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var errScopedConfigInvalid = infraerrors.BadRequest("SCOPED_ACCOUNT_CONFIG_INVALID", "模型或视频配置无效；本次未保存")
var errScopedConfigStored = infraerrors.Conflict("SCOPED_ACCOUNT_CONFIG_STORED", "现有配置包含无法安全保留的字段，请由管理员修正后重试")

type scopedMappingPatch struct {
	Upsert map[string]string `json:"upsert"`
	Remove []string          `json:"remove"`
	Order  *[]string         `json:"order"`
}

type ScopedVideoDefaults struct {
	Resolutions    []string `json:"resolutions"`
	MinSeconds     int      `json:"min_seconds"`
	MaxSeconds     int      `json:"max_seconds"`
	DefaultSeconds int      `json:"default_seconds"`
}
type scopedVideoOverrides struct {
	Upsert map[string]map[string]any `json:"upsert"`
	Remove []string                  `json:"remove"`
}
type scopedVideoPatch struct {
	Enabled   *bool                 `json:"enabled"`
	Defaults  map[string]any        `json:"defaults"`
	Overrides *scopedVideoOverrides `json:"overrides"`
}

// Internal selection used only by the scoped save path. All rows are validated
// with the original normalizer; only the submitted rows are canonicalized on disk.
type scopedVideoSelection struct {
	defaults, simple bool
	upsert           map[string]bool
}

func hasScopedConfigPatch(fields map[string]json.RawMessage) bool {
	return fields["model_mapping_patch"] != nil || fields["compact_model_mapping_patch"] != nil || fields["video_settings_patch"] != nil
}

func parseScopedMappingPatch(raw json.RawMessage) (scopedMappingPatch, error) {
	var p scopedMappingPatch
	if adminaccess.DecodeStrictJSON(raw, &p) != nil || (len(p.Upsert) == 0 && len(p.Remove) == 0 && p.Order == nil) {
		return p, errScopedConfigInvalid
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return p, errScopedConfigInvalid
	}
	for _, v := range obj {
		if string(v) == "null" {
			return p, errScopedConfigInvalid
		}
	}
	seen := map[string]bool{}
	for source, target := range p.Upsert {
		if strings.TrimSpace(source) == "" || strings.TrimSpace(target) == "" {
			return p, errScopedConfigInvalid
		}
		seen[source] = true
	}
	for _, source := range p.Remove {
		if strings.TrimSpace(source) == "" || seen[source] {
			return p, errScopedConfigInvalid
		}
		seen[source] = true
	}
	return p, nil
}

// Validate the exact public shape separately from the common business
// normalizer. Marshal of the returned map preserves absent/empty/null/zero.
func scopedVideoRowSafe(row map[string]any, root, stored bool) bool {
	if row == nil {
		return false
	}
	if root {
		for _, key := range videoRelaySpecKeys[:4] {
			if _, ok := row[key]; !ok {
				return false
			}
		}
	}
	for k, value := range row {
		b, e := json.Marshal(value)
		if e != nil {
			return false
		}
		if string(b) == "null" && k != "expected_minutes" && k != "longest_observed_minutes" {
			return false
		}
		var target any
		switch k {
		case "resolutions":
			target = new([]string)
		case "min_seconds", "max_seconds", "default_seconds":
			target = new(int)
		case "allowed_seconds":
			target = new([]int)
		case "models_by_seconds":
			target = new(map[string]string)
		case "cost_rules":
			target = new([]VideoRelayPriceRule)
		case "expected_minutes", "longest_observed_minutes":
			target = new(*int)
		case "timing_note":
			target = new(string)
		case "reference_limits":
			target = new(VideoRelayReferenceLimits)
		case "reference_upstream_limits":
			target = new(videoRelayReferenceUpstreamLimits)
		case "reference_format":
			target = new(string)
		case "status_identity":
			if !root {
				return false
			}
			target = new(string)
		case "model_overrides":
			if !root || !stored {
				return false
			}
			rows, ok := videoRelayObject(value)
			if !ok {
				return false
			}
			for name, v := range rows {
				r, ok := videoRelayObject(v)
				if !ok || !validScopedVideoModel(name) || !scopedVideoRowSafe(r, false, true) {
					return false
				}
			}
			continue
		default:
			return false
		}
		if adminaccess.DecodeStrictJSON(b, target) != nil {
			return false
		}
		switch k {
		case "status_identity":
			v, ok := target.(*string)
			if !ok || (*v != VideoRelayStatusIdentityStrict && *v != VideoRelayStatusIdentityPathBound) {
				return false
			}
		case "reference_format":
			v, ok := target.(*string)
			if !ok || !validVideoRelayReferenceFormat(*v, root) {
				return false
			}
		case "cost_rules":
			rules, ok := target.(*[]VideoRelayPriceRule)
			if !ok {
				return false
			}
			for _, rule := range *rules {
				if rule.Price == nil || (rule.Unit != VideoRelayPricePerItem && rule.Unit != VideoRelayPricePerSecond) {
					return false
				}
			}
		}
	}
	return true
}
func validScopedVideoModel(name string) bool {
	return name == strings.TrimSpace(name) && name != "" && utf8.RuneCountInString(name) <= 100
}
func parseScopedVideoPatch(raw json.RawMessage) (scopedVideoPatch, error) {
	var p scopedVideoPatch
	var obj map[string]json.RawMessage
	if adminaccess.DecodeStrictJSON(raw, &p) != nil || json.Unmarshal(raw, &obj) != nil || (p.Enabled == nil && p.Defaults == nil && p.Overrides == nil) {
		return p, errScopedConfigInvalid
	}
	for _, v := range obj {
		if string(v) == "null" {
			return p, errScopedConfigInvalid
		}
	}
	if p.Defaults != nil && !scopedVideoRowSafe(p.Defaults, true, false) {
		return p, errScopedConfigInvalid
	}
	if p.Overrides != nil {
		var fields map[string]json.RawMessage
		if json.Unmarshal(obj["overrides"], &fields) != nil {
			return p, errScopedConfigInvalid
		}
		for _, v := range fields {
			if string(v) == "null" {
				return p, errScopedConfigInvalid
			}
		}
		if len(p.Overrides.Upsert) == 0 && len(p.Overrides.Remove) == 0 {
			return p, errScopedConfigInvalid
		}
		seen := map[string]bool{}
		for name, row := range p.Overrides.Upsert {
			if !validScopedVideoModel(name) || !scopedVideoRowSafe(row, false, false) {
				return p, errScopedConfigInvalid
			}
			seen[name] = true
		}
		for _, name := range p.Overrides.Remove {
			if !validScopedVideoModel(name) || seen[name] {
				return p, errScopedConfigInvalid
			}
			seen[name] = true
		}
	}
	return p, nil
}

// ScopedVideoConfig never returns an unknown nested credential field.
func ScopedVideoConfig(a *Account) (map[string]any, bool) { return ScopedVideoConfigMode(a, false) }
func ScopedVideoConfigMode(a *Account, simple bool) (map[string]any, bool) {
	if hasMediaMultiEndpointMarker(a.Credentials) {
		return nil, false
	}
	raw, present := a.Credentials[OpenAIVideoRelayCredentialsKey]
	if !present {
		return nil, true
	}
	row, ok := videoRelayObject(raw)
	if !ok {
		return nil, false
	}
	if simple {
		row = pickVideoRelaySettings(row, nil, videoRelaySpecKeys[:4])
	}
	if !scopedVideoRowSafe(row, true, true) {
		return nil, false
	}
	return row, true
}

// JS Array.sort uses UTF-16 code units; match the existing UI order fallback.
func scopedMappingKeyLess(a, b string) bool {
	return slices.Compare(utf16.Encode([]rune(a)), utf16.Encode([]rune(b))) < 0
}
func scopedMappingOrder(mapping map[string]string, old any, requested *[]string) ([]string, error) {
	var order []string
	if requested != nil {
		order = *requested
		if len(order) != len(mapping) {
			return nil, errScopedConfigInvalid
		}
	} else if old != nil {
		b, e := json.Marshal(old)
		if e != nil || adminaccess.DecodeStrictJSON(b, &order) != nil {
			return nil, errScopedConfigStored
		}
	}
	result := make([]string, 0, len(mapping))
	seen := map[string]bool{}
	for _, key := range order {
		_, exists := mapping[key]
		if exists && !seen[key] {
			seen[key] = true
			result = append(result, key)
		} else if requested != nil {
			return nil, errScopedConfigInvalid
		}
	}
	rest := make([]string, 0)
	for key := range mapping {
		if !seen[key] {
			rest = append(rest, key)
		}
	}
	sort.Slice(rest, func(i, j int) bool { return scopedMappingKeyLess(rest[i], rest[j]) })
	return append(result, rest...), nil
}
func applyScopedAccountConfigMode(a *Account, credentials map[string]any, fields map[string]json.RawMessage, simple bool) (map[string]any, *scopedVideoSelection, error) {
	if !hasScopedConfigPatch(fields) {
		return credentials, nil, nil
	}
	if hasMediaMultiEndpointMarker(a.Credentials) {
		return nil, nil, errScopedConfigStored
	}
	if _, safe := ScopedVideoConfig(a); !safe && (fields["video_settings_patch"] != nil || !HasVideoRelayAdminExtensions(a.Credentials)) {
		return nil, nil, errScopedConfigStored
	}
	merged := maps.Clone(a.Credentials)
	if merged == nil {
		merged = map[string]any{}
	}
	maps.Copy(merged, credentials)
	for field, key := range map[string]string{"model_mapping_patch": "model_mapping", "compact_model_mapping_patch": "compact_model_mapping"} {
		raw, present := fields[field]
		if !present {
			continue
		}
		if _, conflict := credentials[key]; conflict {
			return nil, nil, errScopedConfigInvalid
		}
		p, e := parseScopedMappingPatch(raw)
		if e != nil {
			return nil, nil, e
		}
		mapping := map[string]string{}
		if stored, exists := merged[key]; exists && stored != nil {
			b, e := json.Marshal(stored)
			if e != nil || adminaccess.DecodeStrictJSON(b, &mapping) != nil || mapping == nil {
				return nil, nil, errScopedConfigStored
			}
		}
		before := maps.Clone(mapping)
		for _, source := range p.Remove {
			delete(mapping, source)
		}
		maps.Copy(mapping, p.Upsert)
		if p.Order != nil || !maps.Equal(before, mapping) {
			order, e := scopedMappingOrder(mapping, merged[key+"_order"], p.Order)
			if e != nil {
				return nil, nil, e
			}
			merged[key+"_order"] = order
		}
		merged[key] = mapping
	}
	raw, present := fields["video_settings_patch"]
	if !present {
		return merged, nil, nil
	}
	p, e := parseScopedVideoPatch(raw)
	if e != nil {
		return nil, nil, e
	}
	// Do not turn an ordinary speech-enabled account into a legacy
	// dedicated video account. Mapping edits and no-op video disable stay valid.
	if !a.HasOpenAIVideoRelaySettings() && hasOpenAIAudioSpeechConfig(a.Credentials) &&
		(p.Defaults != nil || p.Overrides != nil || p.Enabled != nil && *p.Enabled) {
		return nil, nil, errScopedConfigStored
	}
	if a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey || strings.TrimSpace((&Account{Credentials: merged}).GetCredential("base_url")) == "" {
		return nil, nil, errScopedConfigInvalid
	}
	if simple {
		if p.Overrides != nil {
			return nil, nil, errScopedConfigInvalid
		}
		for k := range p.Defaults {
			if !slices.Contains(videoRelaySpecKeys[:4], k) {
				return nil, nil, errScopedConfigInvalid
			}
		}
	}
	dedicated := a.HasOpenAIVideoRelaySettings()
	capabilities, _ := a.openAIEndpointCapabilitySet()
	if !dedicated && (p.Enabled == nil || !*p.Enabled) {
		if p.Defaults != nil || p.Overrides != nil || p.Enabled == nil {
			return nil, nil, errScopedConfigInvalid
		}
		if !capabilities[string(OpenAIEndpointCapabilityVideos)] {
			return merged, nil, nil
		}
	}
	if !dedicated && p.Enabled != nil && *p.Enabled && p.Defaults == nil {
		return nil, nil, errScopedConfigInvalid
	}
	old, _ := videoRelayObject(merged[OpenAIVideoRelayCredentialsKey])
	row := maps.Clone(old)
	if row == nil {
		row = map[string]any{}
	}
	sel := &scopedVideoSelection{defaults: p.Defaults != nil, simple: simple, upsert: map[string]bool{}}
	if p.Defaults != nil {
		if simple {
			for _, k := range videoRelaySpecKeys[:4] {
				if _, ok := p.Defaults[k]; !ok {
					return nil, nil, errScopedConfigInvalid
				}
			}
			var resolutions []string
			b, _ := json.Marshal(p.Defaults["resolutions"])
			if json.Unmarshal(b, &resolutions) != nil {
				return nil, nil, errScopedConfigInvalid
			}
			for i, v := range resolutions {
				r, ok := LookupVideoBillingResolution(v)
				if !ok {
					return nil, nil, errScopedConfigInvalid
				}
				resolutions[i] = r
			}
			p.Defaults["resolutions"] = resolutions
			maps.Copy(row, p.Defaults)
		} else {
			row = maps.Clone(p.Defaults)
			if v, ok := old["model_overrides"]; ok {
				row["model_overrides"] = v
			}
		}
	}
	if p.Overrides != nil {
		overrides, _ := videoRelayObject(row["model_overrides"])
		overrides = maps.Clone(overrides)
		if overrides == nil {
			overrides = map[string]any{}
		}
		for _, name := range p.Overrides.Remove {
			delete(overrides, name)
		}
		for name, value := range p.Overrides.Upsert {
			overrides[name] = value
			sel.upsert[name] = true
		}
		row["model_overrides"] = overrides
	}
	if dedicated || p.Defaults != nil {
		merged[OpenAIVideoRelayCredentialsKey] = row
	}
	if p.Enabled != nil {
		if *p.Enabled {
			merged[openAIEndpointCapabilitiesCredentialKey] = []string{string(OpenAIEndpointCapabilityVideos)}
		} else {
			delete(merged, openAIEndpointCapabilitiesCredentialKey)
		}
	}
	return merged, sel, nil
}

// ScopedVideoEnabled reports just the configured video capability, never an address.
func ScopedVideoEnabled(a *Account) bool {
	values, _ := a.openAIEndpointCapabilitySet()
	return values[string(OpenAIEndpointCapabilityVideos)]
}
