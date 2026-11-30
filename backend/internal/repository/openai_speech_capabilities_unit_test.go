//go:build unit && !red_old

package repository

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestSchedulerMetadataPreservesSpeechOptIn(t *testing.T) {
	for _, mixed := range []bool{false, true} {
		account := service.Account{ID: 5, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Credentials: map[string]any{
			"base_url": "https://fixture.test", "openai_capabilities": []string{"audio_speech", "chat_completions"},
		}}
		if mixed {
			account.Credentials["openai_capabilities"] = []string{"media_multi_endpoint", "audio_speech", "chat_completions", "videos"}
			account.Credentials[service.OpenAIVideoRelayCredentialsKey] = map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 15, "default_seconds": 5}
		}
		projected := buildSchedulerMetadataAccount(account)
		require.Equal(t, account.Credentials["openai_capabilities"], projected.Credentials["openai_capabilities"])
		require.True(t, projected.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityAudioSpeech))
		require.True(t, projected.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityChatCompletions))
		require.Equal(t, mixed, projected.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityVideos))
		require.Equal(t, !mixed, projected.SupportsOpenAIImageCapability(service.OpenAIImagesCapabilityBasic))
	}
}
