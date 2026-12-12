package service

import (
	"fmt"
	"maps"
	"slices"
	"strconv"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
)

type bulkOpenAISettings struct {
	longContextBilling                bool
	ignoreDefaultServiceTierDowngrade bool
	endpointCapabilities              bool
	responsesMode                     bool
	capabilitiesIncludeChat           bool
	forcedResponsesMode               bool
}

func (s bulkOpenAISettings) any() bool {
	return s.longContextBilling || s.ignoreDefaultServiceTierDowngrade || s.endpointCapabilities || s.responsesMode
}

func normalizeBulkOpenAISettings(input *BulkUpdateAccountsInput) (bulkOpenAISettings, error) {
	var settings bulkOpenAISettings
	if input == nil {
		return settings, nil
	}

	if _, exists := input.Extra[openAILongContextBillingEnabledKey]; exists {
		settings.longContextBilling = true
		if err := ValidateOpenAILongContextBillingExtra(PlatformOpenAI, input.Extra); err != nil {
			return settings, err
		}
	}

	if _, exists := input.Extra[OpenAIIgnoreDefaultServiceTierDowngradeExtraKey]; exists {
		settings.ignoreDefaultServiceTierDowngrade = true
		if err := ValidateOpenAIIgnoreDefaultServiceTierDowngradeExtra(PlatformOpenAI, input.Extra); err != nil {
			return settings, err
		}
	}

	if raw, exists := input.Credentials[openAIEndpointCapabilitiesCredentialKey]; exists {
		settings.endpointCapabilities = true
		capabilities, includeChat, err := normalizeBulkOpenAIEndpointCapabilities(raw)
		if err != nil {
			return settings, err
		}
		settings.capabilitiesIncludeChat = includeChat
		input.Credentials[openAIEndpointCapabilitiesCredentialKey] = capabilities
	}

	if raw, exists := input.Extra[openai_compat.ExtraKeyResponsesMode]; exists {
		settings.responsesMode = true
		mode, forced, err := normalizeBulkOpenAIResponsesMode(raw)
		if err != nil {
			return settings, err
		}
		settings.forcedResponsesMode = forced
		input.Extra[openai_compat.ExtraKeyResponsesMode] = mode
	}

	if settings.endpointCapabilities && !settings.capabilitiesIncludeChat {
		if settings.forcedResponsesMode {
			return settings, infraerrors.BadRequest(
				"OPENAI_RESPONSES_MODE_INVALID",
				"a forced Responses route requires the chat_completions endpoint capability",
			)
		}
		if input.Extra == nil {
			input.Extra = make(map[string]any, 1)
		}
		input.Extra[openai_compat.ExtraKeyResponsesMode] = nil
		settings.responsesMode = true
	}

	return settings, nil
}

func normalizeBulkOpenAIEndpointCapabilities(raw any) (any, bool, error) {
	if raw == nil {
		return nil, true, nil
	}

	values := make([]string, 0, 2)
	switch typed := raw.(type) {
	case []any:
		for _, item := range typed {
			value, ok := item.(string)
			if !ok {
				return nil, false, invalidBulkOpenAIEndpointCapabilities()
			}
			values = append(values, value)
		}
	case []string:
		values = append(values, typed...)
	default:
		return nil, false, invalidBulkOpenAIEndpointCapabilities()
	}

	selected := make(map[string]bool, 2)
	for _, value := range values {
		switch OpenAIEndpointCapability(value) {
		case OpenAIEndpointCapabilityChatCompletions, OpenAIEndpointCapabilityEmbeddings:
			selected[value] = true
		default:
			return nil, false, invalidBulkOpenAIEndpointCapabilities()
		}
	}
	if len(selected) == 0 {
		return nil, false, invalidBulkOpenAIEndpointCapabilities()
	}

	includeChat := selected[string(OpenAIEndpointCapabilityChatCompletions)]
	if includeChat && selected[string(OpenAIEndpointCapabilityEmbeddings)] {
		return nil, true, nil
	}
	if includeChat {
		return []string{string(OpenAIEndpointCapabilityChatCompletions)}, true, nil
	}
	return []string{string(OpenAIEndpointCapabilityEmbeddings)}, false, nil
}

func invalidBulkOpenAIEndpointCapabilities() error {
	return infraerrors.BadRequest(
		"OPENAI_ENDPOINT_CAPABILITIES_INVALID",
		"openai_capabilities must contain chat_completions, embeddings, or both",
	)
}

func normalizeBulkOpenAIResponsesMode(raw any) (any, bool, error) {
	if raw == nil {
		return nil, false, nil
	}
	mode, ok := raw.(string)
	if !ok {
		return nil, false, invalidBulkOpenAIResponsesMode()
	}
	switch openai_compat.ResponsesSupportMode(mode) {
	case openai_compat.ResponsesSupportModeAuto:
		return nil, false, nil
	case openai_compat.ResponsesSupportModeForceResponses,
		openai_compat.ResponsesSupportModeForceChatCompletions:
		return mode, true, nil
	default:
		return nil, false, invalidBulkOpenAIResponsesMode()
	}
}

func invalidBulkOpenAIResponsesMode() error {
	return infraerrors.BadRequest(
		"OPENAI_RESPONSES_MODE_INVALID",
		"openai_responses_mode must be auto, force_responses, force_chat_completions, or null",
	)
}

func validateOpenAITierEndpoint(credentials map[string]any) error {
	baseURL, _ := credentials["base_url"].(string)
	if !isCustomOpenAITierEndpoint(baseURL) {
		return infraerrors.BadRequest("OPENAI_TIER_CUSTOM_ENDPOINT_REQUIRED", "ignoring default service_tier downgrade requires a custom HTTP(S) base URL")
	}
	return nil
}

func validateBulkOpenAISettingsTargets(
	input *BulkUpdateAccountsInput,
	settings bulkOpenAISettings,
	targetsByID map[int64]*Account,
) (int, error) {
	if input == nil || !settings.any() {
		return 0, nil
	}

	inheritedCount := 0
	for _, accountID := range input.AccountIDs {
		account, ok := targetsByID[accountID]
		if !ok || account == nil {
			return 0, invalidBulkOpenAITarget(accountID, "account does not exist")
		}

		if settings.longContextBilling {
			if account.Platform != PlatformOpenAI || !supportsOpenAILongContextBilling(account.Type) {
				return 0, invalidBulkOpenAITarget(accountID, "long-context billing requires an OpenAI OAuth, setup-token, or API-key account")
			}
			if account.IsShadow() {
				inheritedCount++
			}
		}

		if settings.ignoreDefaultServiceTierDowngrade {
			if account.Platform != PlatformOpenAI || account.Type != AccountTypeAPIKey {
				return 0, invalidBulkOpenAITarget(accountID, "ignoring default service_tier downgrade requires an OpenAI API-key account")
			}
			if input.Extra[OpenAIIgnoreDefaultServiceTierDowngradeExtraKey] == true {
				credentials := account.Credentials
				if _, changed := input.Credentials["base_url"]; changed {
					credentials = input.Credentials
				}
				if err := validateOpenAITierEndpoint(credentials); err != nil {
					return 0, invalidBulkOpenAITarget(accountID, err.Error())
				}
			}
		}

		if settings.endpointCapabilities || settings.responsesMode {
			if account.Platform != PlatformOpenAI || account.Type != AccountTypeAPIKey {
				return 0, invalidBulkOpenAITarget(accountID, "endpoint capabilities and Responses routing require an OpenAI API-key account")
			}
		}

		if settings.endpointCapabilities && account.HasOpenAIVideoRelaySettings() {
			return 0, invalidBulkOpenAITarget(accountID, "video-configured accounts require the additive endpoint capability operation or individual editing")
		}

		if settings.endpointCapabilities && hasOpenAIAudioSpeechConfig(account.Credentials) {
			return 0, invalidBulkOpenAITarget(accountID, "speech-enabled accounts cannot be replaced in bulk; none of the selected accounts were modified. Use the additive endpoint capability operation or individual editing")
		}

		if settings.forcedResponsesMode && !settings.capabilitiesIncludeChat &&
			!settings.endpointCapabilities &&
			!account.supportsOpenAIEndpointCapabilityConfigured(OpenAIEndpointCapabilityChatCompletions) {
			return 0, invalidBulkOpenAITarget(accountID, "a forced Responses route requires the chat_completions endpoint capability")
		}
	}

	if settings.longContextBilling && inheritedCount == len(input.AccountIDs) && bulkUpdateOnlyChangesLongContext(input) {
		return 0, infraerrors.BadRequest(
			"OPENAI_LONG_CONTEXT_PARENT_REQUIRED",
			"long-context billing is owned by parent accounts; select at least one parent account",
		)
	}
	return inheritedCount, nil
}

func supportsOpenAILongContextBilling(accountType string) bool {
	switch accountType {
	case AccountTypeOAuth, AccountTypeSetupToken, AccountTypeAPIKey:
		return true
	default:
		return false
	}
}

func invalidBulkOpenAITarget(accountID int64, message string) error {
	return infraerrors.BadRequest(
		"OPENAI_BULK_TARGET_INVALID",
		fmt.Sprintf("account %d: %s", accountID, message),
	).WithMetadata(map[string]string{"account_id": strconv.FormatInt(accountID, 10)})
}

func bulkUpdateOnlyChangesLongContext(input *BulkUpdateAccountsInput) bool {
	if input == nil || input.Name != "" || input.ProxyID != nil || input.Concurrency != nil ||
		input.Priority != nil || input.RateMultiplier != nil || input.LoadFactor != nil ||
		input.Status != "" || input.Schedulable != nil || input.GroupIDs != nil ||
		len(input.Credentials) != 0 || input.ProbeEnabled != nil {
		return false
	}
	if len(input.Extra) != 1 {
		return false
	}
	_, ok := input.Extra[openAILongContextBillingEnabledKey]
	return ok
}

var ErrBulkOpenAICapabilitiesChanged = infraerrors.Conflict(
	"OPENAI_BULK_CAPABILITIES_CHANGED",
	"Account capabilities changed while saving. No selected accounts were modified. Please refresh and select the accounts again.",
)

func validateAddOpenAICapabilities(input *BulkUpdateAccountsInput) error {
	if input.AddOpenAICapabilities == nil {
		return nil
	}
	if input.Name != "" || input.ProxyID != nil || input.Concurrency != nil ||
		input.Priority != nil || input.RateMultiplier != nil || input.LoadFactor != nil ||
		input.Status != "" || input.Schedulable != nil || input.GroupIDs != nil ||
		len(input.Credentials) != 0 || len(input.Extra) != 0 || input.ProbeEnabled != nil ||
		len(input.AddOpenAICapabilities) == 0 {
		return invalidMediaMultiEndpoint()
	}
	for _, value := range input.AddOpenAICapabilities {
		switch OpenAIEndpointCapability(value) {
		case OpenAIEndpointCapabilityChatCompletions, OpenAIEndpointCapabilityEmbeddings, OpenAIEndpointCapabilityImages, OpenAIEndpointCapabilitySeedance, OpenAIEndpointCapabilityAudioSpeech:
		default:
			return invalidMediaMultiEndpoint()
		}
	}
	return nil
}

// A legacy overwrite uses the same prefetched rows as the additive update.
// Capture only the raw capability key. Missing and JSON null are distinct
// database values; the repository checks each expectation in the UPDATE.
func buildOverwriteOpenAICapabilityExpectations(ids []int64, accounts map[int64]*Account) []AccountCapabilityUpdate {
	updates := make([]AccountCapabilityUpdate, 0, len(ids))
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		a := accounts[id] // validated by validateBulkOpenAISettingsTargets
		expected := make(map[string]any, 1)
		if value, exists := a.Credentials[openAIEndpointCapabilitiesCredentialKey]; exists {
			expected[openAIEndpointCapabilitiesCredentialKey] = value
		}
		updates = append(updates, AccountCapabilityUpdate{ID: id, Expected: expected})
	}
	return updates
}

func buildAddOpenAICapabilityUpdates(input *BulkUpdateAccountsInput, accounts map[int64]*Account) ([]AccountCapabilityUpdate, error) {
	if input.AddOpenAICapabilities == nil {
		return nil, nil
	}
	updates := make([]AccountCapabilityUpdate, 0, len(input.AccountIDs))
	for _, id := range input.AccountIDs {
		a := accounts[id]
		if a == nil || a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey || a.IsShadow() {
			return nil, invalidMediaMultiEndpoint()
		}
		values := []string{}
		if a.HasOpenAIVideoRelaySettings() {
			_, valid := a.OpenAIVideoRelaySettings()
			if !valid || (hasMediaMultiEndpointMarker(a.Credentials) && !a.IsOpenAIMediaMultiEndpoint()) {
				return nil, invalidMediaMultiEndpoint()
			}
			values = []string{openAIMediaMultiEndpointMarker}
			if a.IsOpenAIMediaMultiEndpoint() {
				current, _ := mediaMultiEndpointArray(a.Credentials[openAIEndpointCapabilitiesCredentialKey])
				values = slices.Clone(current)
			} else if a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityVideos) {
				// Do not re-enable flags that were ineffective for old video-only accounts.
				values = append(values, string(OpenAIEndpointCapabilityVideos))
			}
		} else {
			// Only the new speech opt-in permits an ordinary account in this
			// additive operation. Preserve its effective old chat/embedding
			// defaults and independent explicitly enabled endpoints. Images
			// stay implicit; Alpha Search is implicit when chat is present.
			if !slices.Contains(input.AddOpenAICapabilities, string(OpenAIEndpointCapabilityAudioSpeech)) || hasMediaMultiEndpointMarker(a.Credentials) {
				return nil, invalidMediaMultiEndpoint()
			}
			for _, capability := range []OpenAIEndpointCapability{OpenAIEndpointCapabilityChatCompletions, OpenAIEndpointCapabilityEmbeddings, OpenAIEndpointCapabilitySeedance, OpenAIEndpointCapabilityAudioSpeech} {
				if a.supportsOpenAIEndpointCapabilityConfigured(capability) {
					values = append(values, string(capability))
				}
			}
			configured, _ := a.openAIEndpointCapabilitySet()
			if configured[string(OpenAIEndpointCapabilityAlphaSearch)] {
				values = append(values, string(OpenAIEndpointCapabilityAlphaSearch))
			}
		}
		for _, value := range input.AddOpenAICapabilities {
			if value == string(OpenAIEndpointCapabilityImages) && !a.HasOpenAIVideoRelaySettings() {
				continue // already implicitly enabled for ordinary API-key accounts
			}
			if !slices.Contains(values, value) {
				values = append(values, value)
			}
		}
		candidate := *a
		candidate.Credentials = maps.Clone(a.Credentials)
		if candidate.Credentials == nil {
			candidate.Credentials = make(map[string]any)
		}
		candidate.Credentials[openAIEndpointCapabilitiesCredentialKey] = values
		if err := normalizeMediaMultiEndpointCredentials(&candidate); err != nil {
			return nil, err
		}
		if err := normalizeOpenAIAudioSpeechCredentials(&candidate); err != nil {
			return nil, err
		}
		expected := make(map[string]any, 3)
		for _, key := range []string{openAIEndpointCapabilitiesCredentialKey, OpenAIVideoRelayCredentialsKey, "base_url"} {
			if value, exists := a.Credentials[key]; exists {
				expected[key] = value
			}
		}
		next, ok := candidate.Credentials[openAIEndpointCapabilitiesCredentialKey].([]string)
		if !ok {
			return nil, invalidMediaMultiEndpoint()
		}
		updates = append(updates, AccountCapabilityUpdate{ID: id, Expected: expected, Next: next})
	}
	return updates, nil
}
