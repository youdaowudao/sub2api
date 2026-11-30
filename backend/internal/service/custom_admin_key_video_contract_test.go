//go:build unit

package service

import (
	"encoding/json"
	"testing"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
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
	require.Equal(t, &ScopedVideoDefaults{Resolutions: []string{"480p", "720p"}, MinSeconds: 2, MaxSeconds: 8, DefaultSeconds: 5}, cfg)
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
		_, err = applyScopedAccountConfig(account, nil, map[string]json.RawMessage{"video_settings_patch": payload})
		require.Equal(t, "INVALID_OPENAI_VIDEO_SETTINGS", infraerrors.Reason(err))
		require.Equal(t, want, account.Credentials[OpenAIVideoRelayCredentialsKey])
		_, fullOK := NormalizeVideoRelayResolution(resolution)
		require.True(t, fullOK)
	}
}

func TestScopedVideoContractRejectsExtensionsWithoutMutatingStoredSettings(t *testing.T) {
	extensions := []struct{ key, value string }{
		{"allowed_seconds", "[2,5,8]"},
		{"allowed_seconds", "[]"},
		{"models_by_seconds", `{"5":"fixture-model"}`},
		{"models_by_seconds", "{}"},
		{"model_overrides", "{}"},
		{"cost_rules", "[]"},
		{"expected_minutes", "1"},
		{"longest_observed_minutes", "2"},
		{"timing_note", `"fixture"`},
		{"future_field", "true"},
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
					require.ErrorIs(t, err, errScopedConfigStored)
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
			require.ErrorIs(t, ValidateScopedGroupPriceRead(row), ErrScopedGroupPricingStored)
			_, err = scopedPriceCardPatch(raw, json.RawMessage(`{"remove":[{"models":["fixture"]}]}`), PlatformOpenAI)
			require.ErrorIs(t, err, ErrScopedGroupPricingStored)
			patch, err := json.Marshal(map[string]any{"upsert": json.RawMessage(raw)})
			require.NoError(t, err)
			_, err = scopedPriceCardPatch(nil, patch, PlatformOpenAI)
			require.ErrorIs(t, err, errScopedGroupPricingStructure)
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
