package service

import (
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func videoSettingsTestAccount() *Account {
	return &Account{
		ID: 42, Name: "fixture", Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusError, Schedulable: true,
		GroupIDs: []int64{7}, Groups: []*Group{{ID: 7, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard}},
		Credentials: map[string]any{
			"api_key": "synthetic-value", "base_url": "https://example.com/v1",
			"openai_capabilities": []any{"videos", "chat_completions", "media_multi_endpoint"},
			"model_mapping":       map[string]any{"video-public": "video-upstream"},
			OpenAIVideoRelayCredentialsKey: map[string]any{
				"resolutions": []any{"720p"}, "min_seconds": float64(5), "max_seconds": float64(15), "default_seconds": float64(5),
				"cost_rules": []any{}, "timing_note": "synthetic observation",
				"model_overrides": map[string]any{"other-model": map[string]any{"resolutions": []any{"480p"}}},
			},
		},
	}
}
func TestVideoSettingsPatchPreservesUnrelatedConfig(t *testing.T) {
	account := videoSettingsTestAccount()
	before, err := json.Marshal(account.Credentials)
	require.NoError(t, err)
	source := videoSettingsSource(account, nil)
	require.True(t, source.HasValidRoute)
	require.True(t, source.VideosConfigured)
	require.Equal(t, "valid", source.SpecState)
	require.True(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatCompletions))
	payload, err := json.Marshal(source)
	require.NoError(t, err)
	require.NotContains(t, string(payload), "synthetic-value")
	require.NotContains(t, string(payload), "cost_rules")
	require.NotContains(t, string(payload), "timing_note")
	require.NotContains(t, string(payload), "example.com")

	// The scheduler and locked full source must agree on the same revision.
	var projected map[string]any
	require.NoError(t, json.Unmarshal(before, &projected))
	projected[OpenAIVideoRelayCredentialsKey] = VideoRelaySchedulerProjection(projected[OpenAIVideoRelayCredentialsKey])
	scheduler := *account
	scheduler.Credentials = projected
	require.Equal(t, source.ExpectedRevision, videoSettingsSource(&scheduler, nil).ExpectedRevision)
	patch := VideoSettingsPatch{GroupID: 7, Target: "override", BaseModel: "video-upstream", ExpectedRevision: source.ExpectedRevision, Spec: map[string]any{"resolutions": []any{"1080p"}}}
	_, changed, err := applyVideoSettingsPatch(account, patch, nil)
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, StatusError, account.Status)
	require.True(t, account.Schedulable)
	require.True(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatCompletions))
	var old map[string]any
	require.NoError(t, json.Unmarshal(before, &old))
	for k, v := range old {
		if k != OpenAIVideoRelayCredentialsKey {
			require.Equal(t, v, account.Credentials[k])
		}
	}
	root, _ := videoRelayObject(account.Credentials[OpenAIVideoRelayCredentialsKey])
	oldRoot, _ := videoRelayObject(old[OpenAIVideoRelayCredentialsKey])
	require.Equal(t, oldRoot["cost_rules"], root["cost_rules"])
	require.Equal(t, oldRoot["timing_note"], root["timing_note"])
	other, _ := videoRelayOverride(root, "other-model")
	oldOther, _ := videoRelayOverride(oldRoot, "other-model")
	require.Equal(t, oldOther, other)
	got, valid := account.VideoRelaySettingsForModel("video-upstream")
	require.True(t, valid)
	require.Equal(t, []string{"1080p"}, got.Resolutions)
	_, _, err = applyVideoSettingsPatch(account, patch, nil)
	require.Error(t, err)
}

func TestVideoSettingsPatchRequiresExistingRootAndGroup(t *testing.T) {
	a := videoSettingsTestAccount()
	patch := VideoSettingsPatch{GroupID: 8, Target: "defaults", ExpectedRevision: videoSettingsSource(a, nil).ExpectedRevision,
		Spec: map[string]any{"resolutions": []any{"720p"}, "min_seconds": 5, "max_seconds": 15, "default_seconds": 5}}
	_, _, err := applyVideoSettingsPatch(a, patch, nil)
	require.ErrorIs(t, err, errVideoSettingsConflict)
	patch.GroupID = 7
	delete(a.Credentials, OpenAIVideoRelayCredentialsKey)
	patch.ExpectedRevision = videoSettingsSource(a, nil).ExpectedRevision
	_, _, err = applyVideoSettingsPatch(a, patch, nil)
	require.ErrorIs(t, err, errVideoSettingsUnavailable)
	require.False(t, a.HasOpenAIVideoRelaySettings())
}

func TestVideoPresentationAuthSnapshotRoundtrip(t *testing.T) {
	groupID := int64(9)
	g := &Group{ID: groupID, VideoPresentation: map[string]VideoModelPresentation{"video-a": {Note: "Recommended", Rank: 1}}}
	key := &APIKey{ID: 3, UserID: 4, GroupID: &groupID, Status: StatusActive, User: &User{ID: 4, Status: StatusActive}, Group: g}
	svc := &APIKeyService{}
	snap := svc.snapshotFromAPIKey(t.Context(), key)
	require.Equal(t, g.VideoPresentation, snap.Group.VideoPresentation)
	// A preexisting cache entry without the new field remains readable.
	b, err := json.Marshal(&APIKeyAuthCacheEntry{Snapshot: snap})
	require.NoError(t, err)
	var entry APIKeyAuthCacheEntry
	require.NoError(t, json.Unmarshal(b, &entry))
	got, used, err := svc.applyAuthCacheEntry("synthetic", &entry)
	require.NoError(t, err)
	require.True(t, used)
	require.Equal(t, g.VideoPresentation, got.Group.VideoPresentation)
	entry.Snapshot.Group.VideoPresentation = nil
	got, used, err = svc.applyAuthCacheEntry("synthetic", &entry)
	require.NoError(t, err)
	require.True(t, used)
	require.Empty(t, got.Group.VideoPresentation)
}

func TestVideoSettingsRejectRestrictedAdminBeforeReading(t *testing.T) {
	ctx := adminaccess.WithPrincipal(t.Context(), &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"accounts.full"}, AllGroups: true}}}})
	_, err := (&adminServiceImpl{}).PatchAccountVideoSettings(ctx, 42, VideoSettingsPatch{GroupID: 7})
	require.Equal(t, 403, infraerrors.Code(err))
}

func TestVideoSettingsSourceMarksMalformedReferencesAndKeepsSafeFields(t *testing.T) {
	a := videoSettingsTestAccount()
	raw, _ := videoRelayObject(a.Credentials[OpenAIVideoRelayCredentialsKey])
	raw["reference_limits"] = map[string]any{"max_images": 2}
	raw["reference_upstream_limits"] = map[string]any{"video_max_seconds": "invalid"}
	source := videoSettingsSource(a, nil)
	require.Equal(t, "invalid", source.SpecState)
	b, err := json.Marshal(source.Defaults)
	require.NoError(t, err)
	require.Contains(t, string(b), `"reference_resolutions":[]`)
	require.NotContains(t, string(b), `"invalid"`)
}
