package service

import (
	"encoding/json"
	"maps"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var errScopedConfigInvalid = infraerrors.BadRequest("SCOPED_ACCOUNT_CONFIG_INVALID", "模型或视频配置无效；当前版本不支持顺序、高级视频规格或成本配置")
var errScopedConfigStored = infraerrors.Conflict("SCOPED_ACCOUNT_CONFIG_STORED", "现有配置包含无法安全保留的字段，请由管理员修正后重试")

type scopedMappingPatch struct {
	Upsert map[string]string `json:"upsert"`
	Remove []string          `json:"remove"`
}

// ScopedVideoDefaults is the frozen four-field restricted configuration
// contract, independent of the full administrator's video settings.
type ScopedVideoDefaults struct {
	Resolutions    []string `json:"resolutions"`
	MinSeconds     int      `json:"min_seconds"`
	MaxSeconds     int      `json:"max_seconds"`
	DefaultSeconds int      `json:"default_seconds"`
}

type scopedVideoPatch struct {
	Enabled  *bool                `json:"enabled"`
	Defaults *ScopedVideoDefaults `json:"defaults"`
}

func hasScopedConfigPatch(fields map[string]json.RawMessage) bool {
	return fields["model_mapping_patch"] != nil || fields["compact_model_mapping_patch"] != nil || fields["video_settings_patch"] != nil
}

func parseScopedMappingPatch(raw json.RawMessage) (scopedMappingPatch, error) {
	var p scopedMappingPatch
	if adminaccess.DecodeStrictJSON(raw, &p) != nil || (len(p.Upsert) == 0 && len(p.Remove) == 0) {
		return p, errScopedConfigInvalid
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

func parseScopedVideoPatch(raw json.RawMessage) (scopedVideoPatch, error) {
	var p scopedVideoPatch
	if adminaccess.DecodeStrictJSON(raw, &p) != nil || (p.Enabled == nil && p.Defaults == nil) {
		return p, errScopedConfigInvalid
	}
	// Null is not an explicit enable or a full defaults row.
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return p, errScopedConfigInvalid
	}
	for _, v := range obj {
		if string(v) == "null" {
			return p, errScopedConfigInvalid
		}
	}
	return p, nil
}

// ScopedVideoConfig projects the current schema only. Unknown stored fields
// must never be silently stripped by the existing full-object normalizer.
func ScopedVideoConfig(a *Account) (*ScopedVideoDefaults, bool) {
	if hasMediaMultiEndpointMarker(a.Credentials) {
		return nil, false
	}
	raw, present := a.Credentials[OpenAIVideoRelayCredentialsKey]
	if !present {
		return nil, true
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, false
	}
	var cfg *ScopedVideoDefaults
	if adminaccess.DecodeStrictJSON(b, &cfg) != nil || cfg == nil {
		return nil, false
	}
	return cfg, true
}

func applyScopedAccountConfig(a *Account, credentials map[string]any, fields map[string]json.RawMessage) (map[string]any, error) {
	if !hasScopedConfigPatch(fields) {
		return credentials, nil
	}
	// UpdateAccount always invokes the video normalizer, even for mapping
	// updates. Guard any existing object that it would otherwise rewrite.
	if _, safe := ScopedVideoConfig(a); !safe {
		return nil, errScopedConfigStored
	}
	merged := maps.Clone(a.Credentials)
	if merged == nil {
		merged = map[string]any{}
	}
	maps.Copy(merged, credentials)
	for field, key := range map[string]string{
		"model_mapping_patch": "model_mapping", "compact_model_mapping_patch": "compact_model_mapping",
	} {
		raw, present := fields[field]
		if !present {
			continue
		}
		if _, conflict := credentials[key]; conflict {
			return nil, errScopedConfigInvalid
		}
		p, err := parseScopedMappingPatch(raw)
		if err != nil {
			return nil, err
		}
		mapping := map[string]string{}
		if stored, exists := merged[key]; exists && stored != nil {
			b, err := json.Marshal(stored)
			if err != nil || adminaccess.DecodeStrictJSON(b, &mapping) != nil || mapping == nil {
				return nil, errScopedConfigStored
			}
		}
		for _, source := range p.Remove {
			delete(mapping, source)
		}
		maps.Copy(mapping, p.Upsert)
		merged[key] = mapping
	}
	if raw, present := fields["video_settings_patch"]; present {
		p, err := parseScopedVideoPatch(raw)
		if err != nil {
			return nil, err
		}
		// Do not turn an ordinary speech-enabled account into a legacy
		// dedicated video account. Other allowed mapping edits and the
		// original no-op disable for ordinary non-video accounts stay valid.
		if !a.HasOpenAIVideoRelaySettings() && hasOpenAIAudioSpeechConfig(a.Credentials) &&
			(p.Defaults != nil || p.Enabled != nil && *p.Enabled) {
			return nil, errScopedConfigStored
		}
		if a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey || strings.TrimSpace(a.GetCredential("base_url")) == "" {
			return nil, errScopedConfigInvalid
		}
		dedicated := a.HasOpenAIVideoRelaySettings()
		capabilities, _ := a.openAIEndpointCapabilitySet()
		if !dedicated && (p.Enabled == nil || !*p.Enabled) {
			if p.Defaults != nil || p.Enabled == nil {
				return nil, errScopedConfigInvalid
			}
			// Disabling videos on an ordinary account must not clear
			// unrelated endpoint capabilities.
			if !capabilities[string(OpenAIEndpointCapabilityVideos)] {
				return merged, nil
			}
		}
		if !dedicated && p.Enabled != nil && *p.Enabled && p.Defaults == nil {
			return nil, errScopedConfigInvalid
		}
		if p.Defaults != nil {
			// The restricted endpoint also retains the original resolution
			// vocabulary, even when the full relay accepts more resolutions.
			for i, raw := range p.Defaults.Resolutions {
				resolution, ok := LookupVideoBillingResolution(raw)
				if !ok {
					return nil, infraerrors.BadRequest("INVALID_OPENAI_VIDEO_SETTINGS",
						"Choose at least one video resolution and keep the minimum, default, and maximum seconds in order.")
				}
				p.Defaults.Resolutions[i] = resolution
			}
			// Use the full normalizer's ordinary map input, without broadening
			// the restricted endpoint to any of its additional fields.
			merged[OpenAIVideoRelayCredentialsKey] = map[string]any{
				"resolutions":     p.Defaults.Resolutions,
				"min_seconds":     p.Defaults.MinSeconds,
				"max_seconds":     p.Defaults.MaxSeconds,
				"default_seconds": p.Defaults.DefaultSeconds,
			}
		}
		if p.Enabled != nil {
			if *p.Enabled {
				merged[openAIEndpointCapabilitiesCredentialKey] = []string{string(OpenAIEndpointCapabilityVideos)}
			} else {
				delete(merged, openAIEndpointCapabilitiesCredentialKey)
			}
		}
	}
	return merged, nil
}

// ScopedVideoEnabled reports just the configured video capability, never an address.
func ScopedVideoEnabled(a *Account) bool {
	values, _ := a.openAIEndpointCapabilitySet()
	return values[string(OpenAIEndpointCapabilityVideos)]
}
