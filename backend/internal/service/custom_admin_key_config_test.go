//go:build unit

package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/stretchr/testify/require"
)

func TestScopedPricePatchPreservesOtherModels(t *testing.T) {
	raw := json.RawMessage(`[{"platform":"openai","models":["a","b"],"billing_mode":"token","input_price":0.1},{"platform":"anthropic","models":["a"],"billing_mode":"token","input_price":0.2}]`)
	patch := json.RawMessage(`{"upsert":[{"platform":"openai","models":["a"],"billing_mode":"per_request","per_request_price":0.5}]}`)
	result, err := scopedPriceCardPatch(raw, patch, "openai")
	require.NoError(t, err)
	var cards []ChannelModelPricing
	require.NoError(t, json.Unmarshal(result, &cards))
	require.Len(t, cards, 3)
	require.Equal(t, []string{"b"}, cards[0].Models)
	require.Equal(t, 0.1, *cards[0].InputPrice)
	require.Equal(t, BillingModePerRequest, cards[1].BillingMode)
	require.Equal(t, 0.5, *cards[1].PerRequestPrice)
	require.Equal(t, "anthropic", cards[2].Platform)
	require.Equal(t, 0.2, *cards[2].InputPrice)
	_, err = scopedPriceCardPatch(raw, json.RawMessage(`{"remove":[{"models":["a"]}],"upsert":[{"models":["a"]}]}`), "openai")
	require.Error(t, err)
}
func TestScopedPricePatchRejectsUnknownStoredFields(t *testing.T) {
	row := ScopedGroupPriceRow{"platform": json.RawMessage(`"openai"`), "status": json.RawMessage(`"active"`), "model_pricing": json.RawMessage(`[{"models":["a"],"video_rules":[] }]`)}
	require.ErrorIs(t, ValidateScopedGroupPriceRead(row), ErrScopedGroupPricingStored)
	p := adminaccess.Policy{Rules: []adminaccess.Rule{{AllGroups: true, Permissions: []string{"groups.status.write"}}}}
	changes, err := ApplyScopedGroupPricePatch(row, ScopedGroupPriceRow{"status": json.RawMessage(`"inactive"`)}, &p, 1)
	require.NoError(t, err)
	require.Len(t, changes, 1)
	require.JSONEq(t, `"inactive"`, string(changes["status"]))
	_, err = ApplyScopedGroupPricePatch(row, ScopedGroupPriceRow{"status": json.RawMessage(`"inactive"`), "rate_multiplier": json.RawMessage(`2`)}, &p, 1)
	require.Error(t, err)
}
func TestScopedAccountConfigPatchKeepsSecretsAndUntouchedMappings(t *testing.T) {
	a := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "fake-secret-marker", "base_url": "https://example.invalid", "model_mapping": map[string]any{"a": "A", "b": "B"}, "compact_model_mapping": map[string]any{"old": "old-target"}, "openai_capabilities": []string{"responses"}}}
	fields := map[string]json.RawMessage{"model_mapping_patch": json.RawMessage(`{"upsert":{"a":"AA"}}`), "compact_model_mapping_patch": json.RawMessage(`{"remove":["old"],"upsert":{"new":"new-target"}}`), "video_settings_patch": json.RawMessage(`{"enabled":false}`)}
	result, err := applyScopedAccountConfig(a, nil, fields)
	require.NoError(t, err)
	require.Equal(t, "fake-secret-marker", result["api_key"])
	require.Equal(t, map[string]string{"a": "AA", "b": "B"}, result["model_mapping"])
	require.Equal(t, map[string]string{"new": "new-target"}, result["compact_model_mapping"])
	require.Equal(t, []string{"responses"}, result["openai_capabilities"])
	a.Credentials[OpenAIVideoRelayCredentialsKey] = map[string]any{"cost_rules": []any{}}
	_, err = applyScopedAccountConfig(a, nil, fields)
	require.ErrorIs(t, err, errScopedConfigStored)
	delete(a.Credentials, OpenAIVideoRelayCredentialsKey)
	fields["video_settings_patch"] = json.RawMessage(`{"defaults":{"resolutions":["720p"],"min_seconds":2,"max_seconds":5,"default_seconds":3}}`)
	_, err = applyScopedAccountConfig(a, nil, fields)
	require.Error(t, err)
	fields["video_settings_patch"] = json.RawMessage(`{"enabled":true,"defaults":{"resolutions":["720p"],"min_seconds":2,"max_seconds":5,"default_seconds":3}}`)
	result, err = applyScopedAccountConfig(a, nil, fields)
	require.NoError(t, err)
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, result))
	require.Equal(t, []string{"videos"}, result["openai_capabilities"])
	before := a
	after := &Account{Credentials: result}
	b, _ := json.Marshal(scopedAccountConfigChange(before, after, fields))
	require.NotContains(t, string(b), "fake-secret-marker")
	require.NotContains(t, string(b), "new-target")
	require.True(t, strings.Contains(string(b), "sha256"))
}
func TestScopedAdminKeyTemporaryWindow(t *testing.T) {
	repo := &scopedKeyMemoryRepo{}
	s := &SettingService{scopedAdminKeyRepo: repo}
	ctx := context.Background()
	expiry := time.Now().Add(24 * time.Hour).UTC()
	key, item, err := s.CreateScopedAdminKey(ctx, ScopedAdminKeyInput{Name: "example", Enabled: true, ExpiresAt: &expiry, AllowedIPs: []string{"192.0.2.1"}}, 1)
	require.NoError(t, err)
	enabled := false
	paused, err := s.UpdateScopedAdminKeyStatus(ctx, item.ID, ScopedAdminKeyStatusInput{Enabled: &enabled, ExpectedUpdatedAt: &item.UpdatedAt})
	require.NoError(t, err)
	rejected, err := s.AuthenticateScopedAdminKey(ctx, key, "192.0.2.1")
	require.ErrorIs(t, err, ErrScopedAdminKeyInvalid)
	require.Equal(t, "paused", rejected.DenialReason)
	enabled = true
	hours := int64(2)
	active, err := s.UpdateScopedAdminKeyStatus(ctx, item.ID, ScopedAdminKeyStatusInput{Enabled: &enabled, Hours: &hours, ExpectedUpdatedAt: &paused.UpdatedAt})
	require.NoError(t, err)
	require.Equal(t, expiry, *active.ExpiresAt)
	require.NotNil(t, active.EnabledUntil)
	past := time.Now().Add(-time.Second)
	repo.item.EnabledUntil = &past
	rejected, err = s.AuthenticateScopedAdminKey(ctx, key, "192.0.2.1")
	require.ErrorIs(t, err, ErrScopedAdminKeyInvalid)
	require.Equal(t, "window_elapsed", rejected.DenialReason)
	rejected, err = s.AuthenticateScopedAdminKey(ctx, key, "198.51.100.1")
	require.ErrorIs(t, err, ErrScopedAdminKeyInvalid)
	require.Equal(t, "ip_denied", rejected.DenialReason)
}

func TestScopedGroupConfigAuditUsesStoredNumericValuesAndHashesModels(t *testing.T) {
	before := ScopedGroupPriceRow{
		"model_pricing":   json.RawMessage(`[{"platform":"openai","models":["synthetic-model"],"billing_mode":"video","per_request_price":0.1}]`),
		"rate_multiplier": json.RawMessage("1.2"), "status": json.RawMessage(`"active"`),
	}
	after := ScopedGroupPriceRow{
		"model_pricing":   json.RawMessage(`[{"platform":"openai","models":["synthetic-model"],"billing_mode":"video","per_request_price":0.3}]`),
		"rate_multiplier": json.RawMessage("1.25"), "status": json.RawMessage(`"active"`),
	}
	change := ScopedGroupConfigChange(7, before, after)
	require.False(t, change.NoChange)
	require.Len(t, change.Fields, 2)
	b, err := json.Marshal(change)
	require.NoError(t, err)
	require.NotContains(t, string(b), "synthetic-model")
	require.Contains(t, string(b), scopedConfigDigest("synthetic-model"))
	require.Contains(t, string(b), `"number":0.3`)
	require.Contains(t, string(b), `"number":1.25`)
	require.True(t, ScopedGroupConfigChange(7, before, before).NoChange)
}

// The old restricted schema rejected a legal video configuration even when
// the request only changed an unrelated mapping.
func TestScopedAdvancedVideoAllowsMappingPatch(t *testing.T) {
	a := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{
		"openai_videos": map[string]any{"resolutions": []string{"720p"}, "min_seconds": 2, "max_seconds": 8, "default_seconds": 5, "model_overrides": map[string]any{"video-base": map[string]any{"cost_rules": []any{map[string]any{"resolution": "720p", "min_seconds": 2, "max_seconds": 8, "unit": "per_item", "price": 0.2, "has_reference_video": false}}}}},
	}}
	original, err := json.Marshal(a.Credentials[OpenAIVideoRelayCredentialsKey])
	require.NoError(t, err)
	result, err := applyScopedAccountConfig(a, nil, map[string]json.RawMessage{"model_mapping_patch": json.RawMessage(`{"upsert":{"public":"video-base"}}`)})
	require.NoError(t, err)
	after, err := json.Marshal(result[OpenAIVideoRelayCredentialsKey])
	require.NoError(t, err)
	require.JSONEq(t, string(original), string(after))
	_, safe := ScopedVideoConfig(a)
	require.True(t, safe)
}

func TestScopedGroupAdvancedVideoPricePatch(t *testing.T) {
	raw := json.RawMessage(`[{"platform":"openai","models":["a","b"],"billing_mode":"video","video_rules":[{"resolution":"720p","min_seconds":5,"max_seconds":10,"unit":"per_item","price":0.5,"has_reference_video":false}]}]`)
	require.NoError(t, ValidateScopedGroupPriceRead(ScopedGroupPriceRow{"platform": json.RawMessage(`"openai"`), "model_pricing": raw}))
	patched, err := scopedPriceCardPatch(raw, json.RawMessage(`{"upsert":[{"platform":"openai","models":["a"],"billing_mode":"video","video_rules":[{"resolution":"1080p","min_seconds":5,"max_seconds":10,"unit":"per_second","price":0.1,"has_reference_video":true}]}]}`), PlatformOpenAI)
	require.NoError(t, err)
	var cards []ChannelModelPricing
	require.NoError(t, json.Unmarshal(patched, &cards))
	require.Len(t, cards, 2)
	require.Equal(t, []string{"b"}, cards[0].Models)
	require.Equal(t, 0.5, *cards[0].VideoRules[0].Price)
	require.Equal(t, []string{"a"}, cards[1].Models)
	require.True(t, cards[1].VideoRules[0].HasReferenceVideo)
}

// Shared test compatibility helper also used by old-code RED runs. Both
// the current and previous baseline expose applyScopedAccountConfigMode.
func applyScopedAccountConfig(a *Account, credentials map[string]any, fields map[string]json.RawMessage) (map[string]any, error) {
	result, _, err := applyScopedAccountConfigMode(a, credentials, fields, false)
	return result, err
}
