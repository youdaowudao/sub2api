//go:build unit && !red_old

package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestScopedVideoFourFieldContractUsesRelayNormalizer(t *testing.T) {
	account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{
		"base_url": "https://example.invalid",
	}}
	fields := map[string]json.RawMessage{
		"video_settings_patch": json.RawMessage(`{"enabled":true,"defaults":{"resolutions":[" HD ","sd","720p"],"min_seconds":2,"max_seconds":8,"default_seconds":5}}`),
	}
	merged, err := applyScopedAccountConfig(account, nil, fields)
	require.NoError(t, err)
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(account.Platform, account.Type, merged))
	account.Credentials = merged
	want := map[string]any{"resolutions": []string{"480p", "720p"}, "min_seconds": 2, "max_seconds": 8, "default_seconds": 5}
	require.Equal(t, want, merged[OpenAIVideoRelayCredentialsKey])
	cfg, ok := ScopedVideoConfig(account)
	require.True(t, ok)
	require.Equal(t, want, cfg)
	relay, ok := account.VideoRelaySettingsForModel("fixture-model")
	require.True(t, ok)
	require.Equal(t, OpenAIVideoRelaySettings{Resolutions: []string{"480p", "720p"}, MinSeconds: 2, MaxSeconds: 8, DefaultSeconds: 5}, relay)
	// Preserve the old restricted vocabulary although the full relay now
	// accepts additional resolution values in the same four-field shape.
	for _, resolution := range []string{"4k", "2160p", "1440p"} {
		payload, err := json.Marshal(map[string]any{"defaults": ScopedVideoDefaults{
			Resolutions: []string{resolution}, MinSeconds: 2, MaxSeconds: 8, DefaultSeconds: 5,
		}})
		require.NoError(t, err)
		_, _, err = applyScopedAccountConfigMode(account, nil, map[string]json.RawMessage{"video_settings_patch": payload}, true)
		require.Error(t, err)
		advanced, selection, err := applyScopedAccountConfigMode(account, nil, map[string]json.RawMessage{"video_settings_patch": payload}, false)
		require.NoError(t, err)
		require.NoError(t, normalizeOpenAIVideoRelayCredentials(account.Platform, account.Type, advanced, selection))
		require.Equal(t, want, account.Credentials[OpenAIVideoRelayCredentialsKey])
		_, fullOK := NormalizeVideoRelayResolution(resolution)
		require.True(t, fullOK)
	}
}

func TestScopedVideoContractRejectsExtensionsWithoutMutatingStoredSettings(t *testing.T) {
	extensions := []struct{ key, value string }{
		{"future_field", "true"}, {"cost_rules", `{"secret":"fixture"}`}, {"allowed_seconds", `{"secret":"fixture"}`}, {"reference_limits", `{"secret":"fixture"}`},
	}
	for _, extension := range extensions {
		for _, value := range []string{extension.value, "null"} {
			t.Run(extension.key+"/"+value, func(t *testing.T) {
				var row map[string]json.RawMessage
				require.NoError(t, json.Unmarshal([]byte(`{"resolutions":["720p"],"min_seconds":2,"max_seconds":8,"default_seconds":5}`), &row))
				row[extension.key] = json.RawMessage(value)
				defaults, err := json.Marshal(row)
				require.NoError(t, err)
				patch, err := json.Marshal(map[string]any{"enabled": true, "defaults": json.RawMessage(defaults)})
				require.NoError(t, err)
				account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{
					"base_url":      "https://example.invalid",
					"model_mapping": map[string]any{"old": "original"},
				}}
				_, err = applyScopedAccountConfig(account, nil, map[string]json.RawMessage{"video_settings_patch": patch})
				require.ErrorIs(t, err, errScopedConfigInvalid)
				var stored map[string]any
				require.NoError(t, json.Unmarshal(defaults, &stored))
				account.Credentials[OpenAIVideoRelayCredentialsKey] = stored
				before, err := json.Marshal(account.Credentials)
				require.NoError(t, err)
				cfg, safe := ScopedVideoConfig(account)
				require.False(t, safe)
				require.Nil(t, cfg)
				for key, body := range map[string]string{
					"video_settings_patch":        `{"enabled":false}`,
					"model_mapping_patch":         `{"remove":["old"]}`,
					"compact_model_mapping_patch": `{"upsert":{"fixture":"target"}}`,
				} {
					_, err := applyScopedAccountConfig(account, nil, map[string]json.RawMessage{key: json.RawMessage(body)})
					if key == "video_settings_patch" || !HasVideoRelayAdminExtensions(account.Credentials) {
						require.ErrorIs(t, err, errScopedConfigStored)
					} else {
						require.NoError(t, err)
					}
					after, err := json.Marshal(account.Credentials)
					require.NoError(t, err)
					require.Equal(t, before, after)
				}
			})
		}
	}
}

func TestScopedPriceCardContractKeepsAdvancedRulesForFullAdmin(t *testing.T) {
	validRule := `[{"resolution":"720p","min_seconds":2,"max_seconds":8,"unit":"per_item","price":1}]`
	for _, tc := range []struct{ name, key, value string }{
		{"valid_rule", "video_rules", validRule},
		{"empty_rules", "video_rules", "[]"},
		{"null_rules", "video_rules", "null"},
		{"future_field", "future_field", "null"},
		{"wrong_case", "Models", `["fixture"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var card map[string]json.RawMessage
			require.NoError(t, json.Unmarshal([]byte(`{"platform":"openai","models":["fixture"],"billing_mode":"video"}`), &card))
			card[tc.key] = json.RawMessage(tc.value)
			raw, err := json.Marshal([]map[string]json.RawMessage{card})
			require.NoError(t, err)
			before := append([]byte(nil), raw...)
			if tc.name == "valid_rule" {
				var full []ChannelModelPricing
				require.NoError(t, json.Unmarshal(raw, &full))
				normalized, err := normalizeGroupModelPricing(PlatformOpenAI, full)
				require.NoError(t, err, "complete admin still accepts the advanced rule")
				require.Len(t, normalized[0].VideoRules, 1)
			}
			row := ScopedGroupPriceRow{"platform": json.RawMessage(`"openai"`), "model_pricing": raw}
			if tc.name == "valid_rule" {
				require.NoError(t, ValidateScopedGroupPriceRead(row))
				patch, err := json.Marshal(map[string]any{"upsert": json.RawMessage(raw)})
				require.NoError(t, err)
				_, err = scopedPriceCardPatch(nil, patch, PlatformOpenAI)
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, ValidateScopedGroupPriceRead(row), ErrScopedGroupPricingStored)
			_, err = scopedPriceCardPatch(raw, json.RawMessage(`{"remove":[{"models":["fixture"]}]}`), PlatformOpenAI)
			require.ErrorIs(t, err, ErrScopedGroupPricingStored)
			patch, err := json.Marshal(map[string]any{"upsert": json.RawMessage(raw)})
			require.NoError(t, err)
			_, err = scopedPriceCardPatch(nil, patch, PlatformOpenAI)
			if tc.name == "empty_rules" {
				require.Error(t, err)
			} else {
				require.ErrorIs(t, err, errScopedGroupPricingStructure)
			}
			require.Equal(t, json.RawMessage(before), row["model_pricing"])
		})
	}
	// Reuse the original strict decoder: duplicate and nested unknown keys
	// are still rejected even though their top-level names are permitted.
	for _, patch := range []string{
		`{"upsert":[{"models":["a"],"models":["b"]}]}`,
		`{"upsert":[{"models":["a"],"intervals":[{"future_field":null}]}]}`,
	} {
		_, err := scopedPriceCardPatch(nil, json.RawMessage(patch), PlatformOpenAI)
		require.ErrorIs(t, err, errScopedGroupPricingStructure)
	}
	_, err := scopedPriceCardPatch(nil, json.RawMessage(`{"upsert":[{"models":["a"],"id":0}]}`), PlatformOpenAI)
	require.ErrorIs(t, err, ErrScopedGroupPricingInvalid, "existing patch metadata restriction remains")
}

func TestScopedVideoSelectiveNormalizationRetainsUneditedOverrides(t *testing.T) {
	a := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://fixture.invalid", "openai_capabilities": []string{"videos"}, "openai_videos": map[string]any{"resolutions": []string{"720p"}, "min_seconds": 2, "max_seconds": 8, "default_seconds": 5, "model_overrides": map[string]any{"old": map[string]any{"min_seconds": 2, "max_seconds": 8}, "other": map[string]any{"cost_rules": []any{}}}}}}
	fields := map[string]json.RawMessage{"video_settings_patch": json.RawMessage(`{"defaults":{"resolutions":["720p"],"min_seconds":5,"max_seconds":10,"default_seconds":5,"allowed_seconds":[5,10]},"overrides":{"upsert":{"new":{"cost_rules":[]}}}}`)}
	next, selection, err := applyScopedAccountConfigMode(a, nil, fields, false)
	require.NoError(t, err)
	require.NoError(t, normalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, next, selection))
	rows := next[OpenAIVideoRelayCredentialsKey].(map[string]any)["model_overrides"].(map[string]any)
	require.Equal(t, map[string]any{"min_seconds": 2, "max_seconds": 8}, rows["old"])
	b, err := json.Marshal(rows["new"])
	require.NoError(t, err)
	require.JSONEq(t, `{"cost_rules":[]}`, string(b))
}

func TestScopedScheduleOnlyAuditIncludesExplicitZeroCreation(t *testing.T) {
	fields := map[string]json.RawMessage{"concurrency": json.RawMessage("0"), "schedulable": json.RawMessage("false")}
	require.True(t, scopedAccountHasAuditFields(map[string]json.RawMessage{"priority": json.RawMessage("2")}))
	change := scopedAccountCreatedConfigChange(&Account{ID: 1, Concurrency: 0, Schedulable: false}, fields)
	require.False(t, change.NoChange)
	require.Len(t, change.Fields, 2)
	for _, field := range change.Fields {
		require.Nil(t, field.Before)
		require.NotNil(t, field.After)
	}
}

// The old entry point remains as a test-only compatibility helper; the RED
// baseline already has its original production implementation.
func applyScopedAccountConfig(a *Account, credentials map[string]any, fields map[string]json.RawMessage) (map[string]any, error) {
	result, _, err := applyScopedAccountConfigMode(a, credentials, fields, false)
	return result, err
}
