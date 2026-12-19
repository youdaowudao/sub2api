package service

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/util/urlvalidator"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const OpenAIVideoRelayCredentialsKey = "openai_videos"

const (
	VideoRelayStatusIdentityStrict    = "strict"
	VideoRelayStatusIdentityPathBound = "path_bound"
)

// VideoRelayStatusIdentity reads only the root setting of the already loaded
// original account. Missing or invalid stored values retain strict behavior.
func (a *Account) VideoRelayStatusIdentity() string {
	if a != nil {
		if row, ok := videoRelayObject(a.Credentials[OpenAIVideoRelayCredentialsKey]); ok {
			if mode, ok := row["status_identity"].(string); ok && mode == VideoRelayStatusIdentityPathBound {
				return mode
			}
		}
	}
	return VideoRelayStatusIdentityStrict
}

type OpenAIVideoRelaySettings struct {
	Resolutions     []string                   `json:"resolutions"`
	MinSeconds      int                        `json:"min_seconds"`
	MaxSeconds      int                        `json:"max_seconds"`
	DefaultSeconds  int                        `json:"default_seconds"`
	AllowedSeconds  []int                      `json:"allowed_seconds,omitempty"`
	ModelsBySeconds map[string]string          `json:"models_by_seconds,omitempty"`
	ReferenceFormat string                     `json:"reference_format,omitempty"`
	ReferenceLimits *VideoRelayReferenceLimits `json:"reference_limits,omitempty"`
}

var videoRelaySpecKeys = []string{"resolutions", "min_seconds", "max_seconds", "default_seconds", "allowed_seconds", "models_by_seconds"}
var videoRelayMetadataKeys = []string{"cost_rules", "expected_minutes", "longest_observed_minutes", "timing_note"}

// Keep both lists above unchanged: B8 public pricing preview accepts only
// the historical output, price and observational timing draft fields.
// Material capability is present in the account/candidate projection only.
var videoRelayLocalSpecKeys = append(slices.Clone(videoRelaySpecKeys), "reference_format", "reference_limits")

// HasOpenAIVideoRelaySettings is a presence test (including JSON null).
// Keep this protection independent of the currently enabled endpoints.
func (a *Account) HasOpenAIVideoRelaySettings() bool {
	if a == nil {
		return false
	}
	_, present := a.Credentials[OpenAIVideoRelayCredentialsKey]
	return present
}

func (a *Account) IsOpenAIVideoRelayDedicated() bool {
	return a.HasOpenAIVideoRelaySettings() && !a.IsOpenAIMediaMultiEndpoint()
}

const openAIMediaMultiEndpointMarker = "media_multi_endpoint"

// Explicit arrays only. Historic maps or unknown/malformed combinations must
// not grant permissions that previously were unavailable.
func mediaMultiEndpointArray(raw any) ([]string, bool) {
	switch values := raw.(type) {
	case []string:
		return values, true
	case []any:
		result := make([]string, 0, len(values))
		for _, value := range values {
			name, ok := value.(string)
			if !ok {
				return nil, false
			}
			result = append(result, name)
		}
		return result, true
	default:
		return nil, false
	}
}

func validMediaMultiEndpointValue(value string) bool {
	switch value {
	case openAIMediaMultiEndpointMarker,
		string(OpenAIEndpointCapabilityVideos),
		string(OpenAIEndpointCapabilityChatCompletions),
		string(OpenAIEndpointCapabilityEmbeddings),
		string(OpenAIEndpointCapabilityImages),
		string(OpenAIEndpointCapabilityAudioSpeech),
		string(OpenAIEndpointCapabilitySeedance):
		return true
	default:
		return false
	}
}

// IsOpenAIMediaMultiEndpoint is deliberately independent of video specification
// parsing: a text candidate needs only its existing credential metadata.
func (a *Account) IsOpenAIMediaMultiEndpoint() bool {
	if !a.HasOpenAIVideoRelaySettings() || a.Credentials[OpenAIVideoRelayCredentialsKey] == nil ||
		a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey ||
		a.IsShadow() || strings.TrimSpace(a.GetCredential("base_url")) == "" {
		return false
	}
	raw, ok := mediaMultiEndpointArray(a.Credentials[openAIEndpointCapabilitiesCredentialKey])
	if !ok {
		return false
	}
	marked := false
	for _, value := range raw {
		if !validMediaMultiEndpointValue(value) {
			return false
		}
		marked = marked || value == openAIMediaMultiEndpointMarker
	}
	return marked
}

// Mixed-account image policy is separate from the group's existing image permission.
func (a *Account) MixedOpenAIAccountDisallowsImages() bool {
	return a.IsOpenAIMediaMultiEndpoint() && !a.SupportsOpenAIImageCapability(OpenAIImagesCapabilityBasic)
}

// A public alias can become an image model only after account mapping.
// This is the same existing model chain used by the Responses forwarder.
func mixedOpenAIAccountRejectsMappedImageModel(a *Account, required OpenAIEndpointCapability, requested string, compact bool) bool {
	if required != OpenAIEndpointCapabilityChatCompletions && required != OpenAIEndpointCapabilityResponses {
		return false
	}
	if !a.MixedOpenAIAccountDisallowsImages() {
		return false
	}
	billingModel, upstreamModel := resolveOpenAIForwardMappedModels(a, requested, compact)
	return isOpenAIImageGenerationModel(billingModel) || isOpenAIImageGenerationModel(upstreamModel)
}

const MixedOpenAIImagePermissionMessage = "The selected account does not have image generation enabled. Please reconnect or retry with an image-enabled account."

func hasMediaMultiEndpointMarker(credentials map[string]any) bool {
	account := &Account{Credentials: credentials}
	configured, _ := account.openAIEndpointCapabilitySet()
	return configured[openAIMediaMultiEndpointMarker]
}

// hasOpenAIAudioSpeechConfig reads the explicitly stored capability, not the
// legacy nil/empty default. It also guards edits that would overwrite it.
func hasOpenAIAudioSpeechConfig(credentials map[string]any) bool {
	account := &Account{Credentials: credentials}
	configured, _ := account.openAIEndpointCapabilitySet()
	return configured[string(OpenAIEndpointCapabilityAudioSpeech)]
}

func normalizeOpenAIAudioSpeechCredentials(a *Account) error {
	if !hasOpenAIAudioSpeechConfig(a.Credentials) {
		return nil
	}
	// A historical video-only object may contain ineffective old endpoint
	// flags. No marker means no speech eligibility; do not activate or
	// invalidate such legacy settings on an unrelated save.
	if a.HasOpenAIVideoRelaySettings() && !hasMediaMultiEndpointMarker(a.Credentials) {
		return nil
	}
	if a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey || a.IsShadow() {
		return invalidMediaMultiEndpoint()
	}
	if a.IsOpenAIMediaMultiEndpoint() {
		// The existing marker normalizer validates the same base URL.
		return nil
	}
	if strings.TrimSpace(a.GetCredential("base_url")) == "" {
		return invalidMediaMultiEndpoint()
	}
	if _, err := urlvalidator.ValidateURLFormat(a.GetCredential("base_url"), true); err != nil {
		return invalidMediaMultiEndpoint()
	}
	return nil
}

func invalidMediaMultiEndpoint() error {
	return infraerrors.BadRequest("OPENAI_MEDIA_CAPABILITIES_INVALID", "Choose supported OpenAI API Key accounts. Existing settings have not changed.")
}

func normalizeMediaMultiEndpointCredentials(account *Account) error {
	if !hasMediaMultiEndpointMarker(account.Credentials) {
		return nil
	}
	if !account.IsOpenAIMediaMultiEndpoint() {
		return invalidMediaMultiEndpoint()
	}
	// URL format only; the original outbound security policy still applies
	// independently to every actual upstream request.
	if _, err := urlvalidator.ValidateURLFormat(account.GetCredential("base_url"), true); err != nil {
		return invalidMediaMultiEndpoint()
	}
	values, _ := mediaMultiEndpointArray(account.Credentials[openAIEndpointCapabilitiesCredentialKey])
	// Preserve first occurrence order, deduplicating all values.
	unique := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		if !seen[value] {
			unique = append(unique, value)
			seen[value] = true
		}
	}
	account.Credentials[openAIEndpointCapabilitiesCredentialKey] = unique
	return nil
}

// videoRelayObject keeps the common decoded JSON path free of whole-table
// encoding; the typed settings form is also used by callers and fixtures.
func videoRelayObject(raw any) (map[string]any, bool) {
	switch v := raw.(type) {
	case map[string]any:
		return v, v != nil
	case OpenAIVideoRelaySettings:
		m := map[string]any{"resolutions": v.Resolutions, "min_seconds": v.MinSeconds, "max_seconds": v.MaxSeconds, "default_seconds": v.DefaultSeconds}
		if v.AllowedSeconds != nil {
			m["allowed_seconds"] = v.AllowedSeconds
		}
		if v.ModelsBySeconds != nil {
			m["models_by_seconds"] = v.ModelsBySeconds
		}
		if v.ReferenceFormat != "" {
			m["reference_format"] = v.ReferenceFormat
		}
		if v.ReferenceLimits != nil {
			m["reference_limits"] = v.ReferenceLimits
		}
		return m, true
	case map[string]map[string]any:
		m := make(map[string]any, len(v))
		for k, row := range v {
			m[k] = row
		}
		return m, v != nil
	default:
		return nil, false
	}
}

func videoRelayOverride(raw map[string]any, model string) (map[string]any, bool) {
	if model == "" {
		return nil, true
	}
	switch overrides := raw["model_overrides"].(type) {
	case nil:
		return nil, true
	case map[string]any:
		v, exists := overrides[model]
		if !exists {
			return nil, true
		}
		return videoRelayObject(v)
	case map[string]map[string]any:
		return overrides[model], true
	default:
		return nil, false
	}
}

func pickVideoRelaySettings(defaults, override map[string]any, keys []string) map[string]any {
	result := make(map[string]any, len(keys))
	for _, key := range keys {
		if v, ok := override[key]; ok {
			result[key] = v
		} else if v, ok := defaults[key]; ok {
			result[key] = v
		}
	}
	return result
}

func (a *Account) OpenAIVideoRelaySettings() (OpenAIVideoRelaySettings, bool) {
	return a.VideoRelaySettingsForModel("")
}

func (a *Account) VideoRelaySettingsForModel(model string) (OpenAIVideoRelaySettings, bool) {
	if a == nil {
		return OpenAIVideoRelaySettings{}, false
	}
	raw, ok := videoRelayObject(a.Credentials[OpenAIVideoRelayCredentialsKey])
	if !ok {
		return OpenAIVideoRelaySettings{}, false
	}
	override, ok := videoRelayOverride(raw, model)
	if !ok {
		return OpenAIVideoRelaySettings{}, false
	}
	effective, err := effectiveVideoRelaySpec(raw, override)
	if err != nil {
		return OpenAIVideoRelaySettings{}, false
	}
	settings, err := parseVideoRelaySpec(effective)
	return settings, err == nil
}

// Check each explicit format in its own scope before applying inheritance.
// In particular a valid model override must not mask an invalid root format.
func effectiveVideoRelaySpec(defaults, override map[string]any) (map[string]any, error) {
	if value, exists := defaults["reference_format"]; exists && !validVideoRelayReferenceFormat(value, true) {
		return nil, fmt.Errorf("reference_format must be arrays or frame_and_references at account level")
	}
	if value, exists := override["reference_format"]; exists {
		if !validVideoRelayReferenceFormat(value, false) {
			return nil, fmt.Errorf("model reference_format must be arrays, frame_and_references, single_video_url, fit_h3 or omitted")
		}
		if override["reference_limits"] == nil {
			switch value {
			case VideoRelayReferenceFitH3:
				return nil, errFitH3Limits
			case VideoRelayReferenceSingleVideoURL:
				return nil, errVideoRelaySingleSourceLimits
			}
		}
	}
	return pickVideoRelaySettings(defaults, override, videoRelayLocalSpecKeys), nil
}

func parseVideoRelaySpec(raw map[string]any) (OpenAIVideoRelaySettings, error) {
	var result OpenAIVideoRelaySettings
	payload, err := json.Marshal(raw)
	if err != nil {
		return result, err
	}
	if err = json.Unmarshal(payload, &result); err != nil {
		return result, err
	}
	duration, err := (VideoRelayDurationSpec{MinSeconds: result.MinSeconds, MaxSeconds: result.MaxSeconds, DefaultSeconds: result.DefaultSeconds, AllowedSeconds: result.AllowedSeconds}).Normalize()
	if err != nil {
		return result, err
	}
	result.Resolutions, err = NormalizeVideoRelayResolutions(result.Resolutions)
	if err != nil {
		return result, err
	}
	result.MinSeconds, result.MaxSeconds, result.AllowedSeconds = duration.MinSeconds, duration.MaxSeconds, duration.AllowedSeconds
	result.ModelsBySeconds, err = NormalizeVideoRelayModelsBySeconds(result.ModelsBySeconds, duration)
	if err != nil {
		return result, err
	}
	if format, present := raw["reference_format"]; present {
		v, ok := format.(string)
		if !ok || !validVideoRelayEffectiveFormat(v) {
			return result, fmt.Errorf("invalid effective reference_format")
		}
		result.ReferenceFormat = v
	}
	if result.referenceFormat() == VideoRelayReferenceFitH3 {
		if result.MaxSeconds > fitH3MaxSeconds {
			return result, errFitH3Seconds
		}
		for _, res := range result.Resolutions {
			if !fitH3Resolution(res) {
				return result, errFitH3Resolution
			}
		}
		if raw["reference_limits"] == nil {
			return result, errFitH3Limits
		}
	}
	if limits, present := raw["reference_limits"]; present {
		result.ReferenceLimits, err = normalizeVideoRelayReferenceLimits(limits, result)
	} else if result.referenceFormat() == VideoRelayReferenceSingleVideoURL {
		err = errVideoRelaySingleSourceLimits
	}
	return result, err
}

func (config OpenAIVideoRelaySettings) duration() VideoRelayDurationSpec {
	return VideoRelayDurationSpec{MinSeconds: config.MinSeconds, MaxSeconds: config.MaxSeconds, DefaultSeconds: config.DefaultSeconds, AllowedSeconds: config.AllowedSeconds}
}

func (config OpenAIVideoRelaySettings) resolve(request VideoRelayRequest) (seconds int, resolution string, allowed bool) {
	seconds, resolution = request.Seconds, request.Resolution
	if seconds == 0 {
		seconds = config.DefaultSeconds
	}
	if resolution == "" {
		resolution = config.Resolutions[0]
	}
	allowed = config.duration().Allows(seconds) && slices.Contains(config.Resolutions, resolution)
	return
}

// EstimateVideoRelayAccountCost is called only after accepting a route.
// The scheduler's selected account is hydrated with full credentials by its
// existing path. Never use a trimmed candidate projection to calculate a cost.
func (a *Account) EstimateVideoRelayAccountCost(base string, resolution string, seconds int, reference ...bool) (*float64, error) {
	rules, err := a.videoRelayCostRules(base)
	if err != nil {
		return nil, err
	}
	return EstimateVideoRelayCost(rules, resolution, seconds, len(reference) > 0 && reference[0])
}

func decodeVideoRelayCostRules(value any) ([]VideoRelayPriceRule, error) {
	if value == nil {
		return nil, nil
	}
	if rules, ok := value.([]VideoRelayPriceRule); ok {
		return rules, nil
	}
	payload, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var rules []VideoRelayPriceRule
	if err = json.Unmarshal(payload, &rules); err != nil {
		return nil, err
	}
	return rules, nil
}

// VideoRelaySchedulerProjection drops observational timing and unused cost data.
// Dynamic reference tiers keep only internal reference cost rules needed to quote.
func VideoRelaySchedulerProjection(raw any) any {
	defaults, ok := videoRelayObject(raw)
	if !ok {
		return raw
	}
	result := pickVideoRelaySettings(defaults, nil, videoRelayLocalSpecKeys)
	if limits, ok := defaults["reference_upstream_limits"]; ok {
		result["reference_upstream_limits"] = limits
	}
	if overrides, ok := videoRelayObject(defaults["model_overrides"]); ok {
		rows := make(map[string]any)
		for name, value := range overrides {
			if row, ok := videoRelayObject(value); ok {
				spec := pickVideoRelaySettings(row, nil, videoRelayLocalSpecKeys)
				if limits, ok := row["reference_upstream_limits"]; ok {
					spec["reference_upstream_limits"] = limits
				}
				if len(spec) != 0 {
					rows[name] = spec
				}
			}
		}
		if len(rows) != 0 {
			result["model_overrides"] = rows
		}
	}
	projectVideoRelayDynamicCosts(defaults, result)
	return result
}

// Validate raw sizes before encoding, copying or sorting the submitted settings.
func validateVideoRelayCollectionLimit(raw any, key string, limit int) error {
	if raw == nil {
		return nil
	}
	value := reflect.ValueOf(raw)
	if (value.Kind() == reflect.Slice || value.Kind() == reflect.Array || value.Kind() == reflect.Map) && value.Len() > limit {
		return fmt.Errorf("%s supports at most %d entries", key, limit)
	}
	return nil
}
func validateVideoRelayRawRow(row map[string]any) error {
	for _, entry := range []struct {
		key   string
		limit int
	}{{"allowed_seconds", 32}, {"models_by_seconds", 32}, {"cost_rules", 64}, {"model_overrides", 500}} {
		if err := validateVideoRelayCollectionLimit(row[entry.key], entry.key, entry.limit); err != nil {
			return err
		}
	}
	if note, ok := row["timing_note"].(string); ok && utf8.RuneCountInString(note) > 200 {
		return fmt.Errorf("timing_note supports at most 200 characters")
	}
	return nil
}

func normalizeVideoRelayRow(row, defaults map[string]any, preview bool) (map[string]any, error) {
	if err := validateVideoRelayRawRow(row); err != nil {
		return nil, err
	}
	for key := range row {
		if key == "status_identity" && defaults != nil {
			return nil, fmt.Errorf("%s is an account-level setting, not a model override", key)
		}
		if slices.Contains(videoRelayLocalSpecKeys, key) || slices.Contains(videoRelayMetadataKeys, key) ||
			key == "reference_upstream_limits" || defaults == nil && (key == "status_identity" || key == "model_overrides") {
			continue
		}
		return nil, fmt.Errorf("unsupported video setting %q", key)
	}
	var effective map[string]any
	var err error
	if defaults == nil {
		effective, err = effectiveVideoRelaySpec(row, nil)
	} else {
		effective, err = effectiveVideoRelaySpec(defaults, row)
	}
	if err != nil {
		return nil, err
	}
	for _, key := range videoRelayLocalSpecKeys {
		if value, exists := row[key]; exists && value == nil {
			return nil, fmt.Errorf("%s cannot be null", key)
		}
	}
	spec, err := parseVideoRelaySpec(effective)
	if err != nil {
		return nil, err
	}
	normalized := map[string]any{"resolutions": spec.Resolutions, "min_seconds": spec.MinSeconds, "max_seconds": spec.MaxSeconds, "default_seconds": spec.DefaultSeconds}
	if _, ok := effective["allowed_seconds"]; ok {
		normalized["allowed_seconds"] = spec.AllowedSeconds
	}
	if _, ok := effective["models_by_seconds"]; ok {
		normalized["models_by_seconds"] = spec.ModelsBySeconds
	}
	out := make(map[string]any)
	for key, value := range normalized {
		if defaults == nil {
			out[key] = value
		} else if _, ok := row[key]; ok {
			out[key] = value
		}
	}
	if value, exists := row["status_identity"]; exists {
		mode, ok := value.(string)
		if !ok || (mode != VideoRelayStatusIdentityStrict && mode != VideoRelayStatusIdentityPathBound) {
			return nil, fmt.Errorf("status_identity must be strict or path_bound")
		}
		if mode == VideoRelayStatusIdentityPathBound {
			out["status_identity"] = mode
		}
	}
	if value, exists := row["reference_format"]; exists {
		out["reference_format"] = value
	}
	if _, exists := row["reference_limits"]; exists {
		out["reference_limits"] = spec.ReferenceLimits
	}
	if value, exists := row["reference_upstream_limits"]; exists {
		limits, err := normalizeVideoRelayReferenceUpstreamLimits(value)
		if err != nil {
			return nil, err
		}
		out["reference_upstream_limits"] = limits
	}
	// Default boundaries are canonical; an override stores only explicitly
	// supplied fields, preserving inheritance and explicit empty collections.
	metadata := pickVideoRelaySettings(defaults, row, videoRelayMetadataKeys)
	if value, ok := row["cost_rules"]; ok {
		if value == nil {
			return nil, fmt.Errorf("cost_rules must be an array")
		}
		payload, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		var rules []VideoRelayPriceRule
		if err = json.Unmarshal(payload, &rules); err != nil {
			return nil, err
		}
		if preview {
			rules, err = NormalizeVideoRelayPriceRules(rules, true)
		} else {
			rules, err = normalizeVideoRelayPriceRulesForSave(rules, true)
		}
		if err != nil {
			return nil, err
		}
		out["cost_rules"] = rules
	}
	var timing struct {
		Expected *int   `json:"expected_minutes"`
		Longest  *int   `json:"longest_observed_minutes"`
		Note     string `json:"timing_note"`
	}
	payload, err := json.Marshal(metadata)
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(payload, &timing); err != nil {
		return nil, err
	}
	if utf8.RuneCountInString(timing.Note) > 200 {
		return nil, fmt.Errorf("timing_note supports at most 200 characters")
	}
	timing.Note = strings.TrimSpace(timing.Note)
	if timing.Expected != nil && *timing.Expected <= 0 || timing.Longest != nil && *timing.Longest <= 0 ||
		timing.Expected != nil && timing.Longest != nil && *timing.Longest < *timing.Expected ||
		(timing.Expected != nil || timing.Longest != nil) && timing.Note == "" {
		return nil, fmt.Errorf("provide positive waiting times, longest not shorter than expected, and sample conditions")
	}
	for _, key := range []string{"expected_minutes", "longest_observed_minutes", "timing_note"} {
		if value, ok := row[key]; ok {
			if key == "timing_note" {
				value = timing.Note
			}
			out[key] = value
		}
	}
	return out, nil
}

func NormalizeOpenAIVideoRelayCredentials(platform, accountType string, credentials map[string]any) error {
	return normalizeOpenAIVideoRelayCredentials(platform, accountType, credentials, nil)
}
func normalizeOpenAIVideoRelayCredentials(platform, accountType string, credentials map[string]any, selection *scopedVideoSelection) error {
	return normalizeVideoRelayCredentialsDraft(platform, accountType, credentials, selection, false)
}
func normalizeVideoRelayCredentialsDraft(platform, accountType string, credentials map[string]any, selection *scopedVideoSelection, preview bool) error {
	account := &Account{Platform: platform, Type: accountType, Credentials: credentials}
	if err := normalizeMediaMultiEndpointCredentials(account); err != nil {
		return err
	}
	if err := normalizeOpenAIAudioSpeechCredentials(account); err != nil {
		return err
	}
	configured, _ := account.openAIEndpointCapabilitySet()
	enabled := configured[string(OpenAIEndpointCapabilityVideos)]
	if !enabled && !account.HasOpenAIVideoRelaySettings() {
		return nil
	}
	raw, ok := videoRelayObject(credentials[OpenAIVideoRelayCredentialsKey])
	if !ok {
		return infraerrors.BadRequest("INVALID_OPENAI_VIDEO_SETTINGS", "Choose at least one video resolution and keep the minimum, default, and maximum seconds in order.")
	}
	normalized, err := normalizeVideoRelayRow(raw, nil, preview)
	if err != nil {
		return infraerrors.BadRequest("INVALID_OPENAI_VIDEO_SETTINGS", err.Error())
	}
	if value, exists := raw["model_overrides"]; exists {
		overrides, ok := videoRelayObject(value)
		if !ok {
			return infraerrors.BadRequest("INVALID_OPENAI_VIDEO_SETTINGS", "Model overrides must be an object.")
		}
		if len(overrides) > 500 {
			return infraerrors.BadRequest("INVALID_OPENAI_VIDEO_SETTINGS", "model_overrides supports at most 500 entries.")
		}
		rows := make(map[string]any, len(overrides))
		for name, value := range overrides {
			name = strings.TrimSpace(name)
			row, ok := videoRelayObject(value)
			if !ok || name == "" || utf8.RuneCountInString(name) > 100 {
				return infraerrors.BadRequest("INVALID_OPENAI_VIDEO_SETTINGS", "Invalid video model override.")
			}
			if _, exists := rows[name]; exists {
				return infraerrors.BadRequest("INVALID_OPENAI_VIDEO_SETTINGS", "Duplicate video model override.")
			}
			normalizedRow, err := normalizeVideoRelayRow(row, normalized, preview)
			if err != nil {
				failure := infraerrors.BadRequest("INVALID_OPENAI_VIDEO_SETTINGS", fmt.Sprintf("%s: %v", name, err))
				switch err {
				case errVideoRelaySingleSourceLimits, errFitH3Limits, errFitH3Resolution, errFitH3Seconds:
					// The specification panel can report this fixed, safe cause
					// without echoing the model name or raw configuration.
					return failure.WithCause(err)
				}
				return failure
			}
			rows[name] = normalizedRow
		}
		normalized["model_overrides"] = rows
	}
	if enabled && (platform != PlatformOpenAI || accountType != AccountTypeAPIKey || strings.TrimSpace(account.GetCredential("base_url")) == "") {
		return infraerrors.BadRequest("INVALID_OPENAI_VIDEO_ACCOUNT", "Enable video only for an OpenAI API Key account with a base URL.")
	}
	if selection != nil {
		// Preserve the explicit values of unsubmitted rows after validation of the
		// entire effective configuration. In particular, inherited duration bounds
		// must not rewrite an unrelated model's stored explicit min/max.
		out := maps.Clone(raw)
		if selection.defaults {
			if selection.simple {
				for _, key := range videoRelaySpecKeys[:4] {
					out[key] = normalized[key]
				}
			} else {
				out = maps.Clone(normalized)
				delete(out, "model_overrides")
				if v, ok := raw["model_overrides"]; ok {
					out["model_overrides"] = v
				}
			}
		}
		if len(selection.upsert) > 0 {
			rows, _ := videoRelayObject(raw["model_overrides"])
			rows = maps.Clone(rows)
			normalizedRows, _ := videoRelayObject(normalized["model_overrides"])
			for name := range selection.upsert {
				rows[name] = normalizedRows[name]
			}
			out["model_overrides"] = rows
		}
		normalized = out
	}
	credentials[OpenAIVideoRelayCredentialsKey] = normalized
	return nil
}

// StripVideoRelayAdminSettings keeps the legacy four-field account response
// without mutating service credentials. It is also used in idempotent
// confirmation responses; full authorized readback remains available.
func StripVideoRelayAdminSettings(credentials map[string]any) map[string]any {
	result := maps.Clone(credentials)
	delete(result, VideoRelayEvidenceProfileKey)
	delete(result, VideoRelayEvidenceProjectionKey)
	if raw, ok := videoRelayObject(credentials[OpenAIVideoRelayCredentialsKey]); ok {
		result[OpenAIVideoRelayCredentialsKey] = pickVideoRelaySettings(raw, nil, videoRelaySpecKeys[:4])
	}
	return result
}

func HasVideoRelayAdminExtensions(credentials map[string]any) bool {
	raw, ok := videoRelayObject(credentials[OpenAIVideoRelayCredentialsKey])
	if !ok {
		return false
	}
	for _, key := range []string{"allowed_seconds", "models_by_seconds", "model_overrides", "cost_rules", "expected_minutes", "longest_observed_minutes", "timing_note", "reference_format", "reference_limits", "reference_upstream_limits", "status_identity"} {
		if _, exists := raw[key]; exists {
			return true
		}
	}
	return false
}

// PreserveVideoRelayExtensions merges only the old fields into the existing
// stored settings for a simple-mode form.
func PreserveVideoRelayExtensions(input, existing map[string]any) {
	next, ok := videoRelayObject(input[OpenAIVideoRelayCredentialsKey])
	if !ok {
		return
	}
	old, ok := videoRelayObject(existing[OpenAIVideoRelayCredentialsKey])
	if !ok {
		return
	}
	merged := maps.Clone(old)
	for _, key := range videoRelaySpecKeys[:4] {
		if value, exists := next[key]; exists {
			merged[key] = value
		}
	}
	input[OpenAIVideoRelayCredentialsKey] = merged
}
