//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func speechCapabilityFixture(id int64, values any, present bool) *Account {
	a := &Account{ID: id, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://fixture.test", "api_key": "fixture-only"}}
	if present {
		a.Credentials[openAIEndpointCapabilitiesCredentialKey] = values
	}
	return a
}

func TestOpenAISpeechCapabilityIsExplicitAndPreservesOtherInterfaces(t *testing.T) {
	for _, raw := range []any{nil, []string{}, map[string]bool{}, []string{"chat_completions", "embeddings"}} {
		a := speechCapabilityFixture(1, raw, true)
		require.False(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityAudioSpeech))
		require.True(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatCompletions))
		require.True(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityEmbeddings))
		require.True(t, a.SupportsOpenAIImageCapability(OpenAIImagesCapabilityBasic))
	}
	a := speechCapabilityFixture(1, []string{"audio_speech"}, true)
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials))
	require.True(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityAudioSpeech))
	require.False(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatCompletions))
	require.False(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityEmbeddings))
	require.True(t, a.SupportsOpenAIImageCapability(OpenAIImagesCapabilityBasic), "ordinary implicit images are not changed by audio opt-in")
	parent := int64(2)
	a.ParentAccountID = &parent
	require.False(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityAudioSpeech))
	a.ParentAccountID = nil
	a.Type = AccountTypeOAuth
	require.False(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityAudioSpeech))
	require.Error(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials))
	a.Type, a.Platform = AccountTypeAPIKey, PlatformGrok
	require.False(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityAudioSpeech))
	require.Error(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials))
	a.Platform = PlatformOpenAI
	a.Credentials["base_url"] = "not-a-url"
	require.Error(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials))

	video := videoMultiCapabilityFixture([]string{"videos", "audio_speech", "chat_completions"})
	require.False(t, video.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityAudioSpeech), "old dedicated account must not activate historically ineffective flags")
	video.Credentials[openAIEndpointCapabilitiesCredentialKey] = []string{"media_multi_endpoint", "videos", "audio_speech", "chat_completions", "images"}
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(video.Platform, video.Type, video.Credentials))
	for _, capability := range []OpenAIEndpointCapability{OpenAIEndpointCapabilityAudioSpeech, OpenAIEndpointCapabilityVideos, OpenAIEndpointCapabilityChatCompletions, OpenAIEndpointCapabilityImages} {
		require.True(t, video.SupportsOpenAIEndpointCapability(capability), capability)
	}
}

func TestOpenAISpeechBulkAppendAndOverwriteProtectOriginalCapabilities(t *testing.T) {
	ordinary := speechCapabilityFixture(1, nil, false)
	restricted := speechCapabilityFixture(2, []string{"embeddings", "alpha_search"}, true)
	video := videoMultiCapabilityFixture([]string{"videos", "chat_completions"})
	repo := &accountRepoStubForBulkUpdate{getByIDsAccounts: []*Account{ordinary, restricted, video}}
	admin := &adminServiceImpl{accountRepo: repo}
	ctx := context.Background()
	result, err := admin.BulkUpdateAccounts(ctx, &BulkUpdateAccountsInput{AccountIDs: []int64{ordinary.ID, restricted.ID, video.ID}, AddOpenAICapabilities: []string{"audio_speech"}})
	require.NoError(t, err)
	require.Equal(t, 3, result.Success)
	require.Len(t, repo.lastBulkUpdate.CapabilityUpdates, 3)
	require.ElementsMatch(t, []string{"chat_completions", "embeddings", "audio_speech"}, repo.lastBulkUpdate.CapabilityUpdates[0].Next)
	require.ElementsMatch(t, []string{"embeddings", "alpha_search", "audio_speech"}, repo.lastBulkUpdate.CapabilityUpdates[1].Next)
	require.ElementsMatch(t, []string{"media_multi_endpoint", "videos", "audio_speech"}, repo.lastBulkUpdate.CapabilityUpdates[2].Next)
	require.NotContains(t, repo.lastBulkUpdate.CapabilityUpdates[0].Expected, openAIEndpointCapabilitiesCredentialKey)
	require.NotContains(t, ordinary.Credentials, openAIEndpointCapabilitiesCredentialKey)
	require.Error(t, buildSpeechIneligibleAppend(ctx, admin, ordinary.ID))

	ordinary.Credentials[openAIEndpointCapabilitiesCredentialKey] = []string{"audio_speech"}
	_, err = admin.BulkUpdateAccounts(ctx, &BulkUpdateAccountsInput{AccountIDs: []int64{ordinary.ID}, Credentials: map[string]any{openAIEndpointCapabilitiesCredentialKey: nil}})
	require.Error(t, err)
	require.Equal(t, 1, repo.bulkUpdateCalls)
}

func buildSpeechIneligibleAppend(ctx context.Context, admin *adminServiceImpl, id int64) error {
	_, err := admin.BulkUpdateAccounts(ctx, &BulkUpdateAccountsInput{AccountIDs: []int64{id}, AddOpenAICapabilities: []string{"embeddings"}})
	return err
}

func TestOpenAISpeechSimpleModeAndScopedVideoPatchProtection(t *testing.T) {
	ctx := context.Background()
	a := speechCapabilityFixture(1, []string{"chat_completions", "audio_speech"}, true)
	repo := &videoRelayAccountAdminRepo{saved: *a}
	admin := &adminServiceImpl{accountRepo: repo, cfg: &config.Config{RunMode: config.RunModeSimple}}
	_, err := admin.CreateAccount(ctx, &CreateAccountInput{OrdinaryVideoForm: true, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: a.Credentials})
	require.Error(t, err)
	updated, err := admin.UpdateAccount(ctx, a.ID, &UpdateAccountInput{OrdinaryVideoForm: true, Credentials: map[string]any{"base_url": "https://fixture.test"}})
	require.NoError(t, err)
	require.True(t, updated.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityAudioSpeech))
	_, err = admin.UpdateAccount(ctx, a.ID, &UpdateAccountInput{OrdinaryVideoForm: true, Credentials: map[string]any{"base_url": "https://fixture.test", "openai_capabilities": nil}})
	require.Error(t, err)
	_, err = applyScopedAccountConfig(a, nil, map[string]json.RawMessage{"video_settings_patch": json.RawMessage(`{"enabled":true,"defaults":{"resolutions":["480p"],"min_seconds":5,"max_seconds":30,"default_seconds":5}}`)})
	require.Error(t, err)
	merged, err := applyScopedAccountConfig(a, nil, map[string]json.RawMessage{"model_mapping_patch": json.RawMessage(`{"upsert":{"public":"base"}}`)})
	require.NoError(t, err, "existing ordinary mapping patch remains available")
	require.Equal(t, a.Credentials[openAIEndpointCapabilitiesCredentialKey], merged[openAIEndpointCapabilitiesCredentialKey])

	admin.cfg.RunMode = config.RunModeStandard
	updated, err = admin.UpdateAccount(ctx, a.ID, &UpdateAccountInput{OrdinaryVideoForm: true, Credentials: map[string]any{"base_url": "https://fixture.test", "openai_capabilities": nil}})
	require.NoError(t, err)
	require.False(t, updated.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityAudioSpeech))
	require.True(t, updated.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatCompletions))
	require.True(t, updated.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityEmbeddings))
}
