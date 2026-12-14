//go:build unit

package repository

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// buildSchedulerMetadataAccount 是调度候选的唯一投影出口，openAIAccountSkipReason
// 按 SupportsOpenAIEndpointCapability 判 capability_mismatch。Seedance 分支直接读
// credentials.openai_capabilities 且不走「未配置即放行」，所以该键一旦被裁掉，
// Seedance 账号在选号阶段必然被剔除，而 /v1/models 走 DB 全量仍会列出模型。
func TestSchedulerMetadataKeepsOpenAICapabilities(t *testing.T) {
	account := service.Account{
		ID:       1,
		Platform: service.PlatformOpenAI,
		Type:     service.AccountTypeAPIKey,
		Credentials: map[string]any{
			"api_key":             "sk-test",
			"base_url":            "https://relay.example.com/api/v3",
			"openai_capabilities": []string{"seedance"},
		},
	}

	projected := buildSchedulerMetadataAccount(account)

	require.Equal(t, []string{"seedance"}, projected.Credentials["openai_capabilities"])
	require.Equal(t, "https://relay.example.com/api/v3", projected.Credentials["base_url"])
	require.True(t, projected.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilitySeedance))
}

func TestSchedulerMetadataDropsUnlistedCredentials(t *testing.T) {
	account := service.Account{
		ID:       2,
		Platform: service.PlatformOpenAI,
		Type:     service.AccountTypeAPIKey,
		Credentials: map[string]any{
			"api_key":             "sk-test",
			"base_url":            "https://relay.example.com/api/v3",
			"openai_capabilities": []string{"seedance"},
			"model_mapping":       map[string]string{"seedance-2-5": "doubao-seedance-2-5-260628"},
			"unlisted_secret":     "drop-me",
		},
	}

	projected := buildSchedulerMetadataAccount(account)

	require.Equal(t, map[string]string{"seedance-2-5": "doubao-seedance-2-5-260628"}, projected.Credentials["model_mapping"])
	require.NotContains(t, projected.Credentials, "unlisted_secret")
}

func TestSchedulerMetadataKeepsDisabledVideoAccountDedicated(t *testing.T) {
	account := service.Account{ID: 3, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey}
	account.Credentials = map[string]any{
		"base_url":            "https://fixture.test",
		"openai_capabilities": []string{"videos"},
		service.OpenAIVideoRelayCredentialsKey: map[string]any{
			"resolutions": []string{"480p"}, "min_seconds": 5, "max_seconds": 30, "default_seconds": 5,
		},
	}
	projected := buildSchedulerMetadataAccount(account)
	require.True(t, projected.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityVideos))
	require.False(t, projected.SupportsOpenAIEndpointCapability(""))
	delete(account.Credentials, "openai_capabilities")
	projected = buildSchedulerMetadataAccount(account)
	require.True(t, projected.IsOpenAIVideoRelayDedicated())
	require.False(t, projected.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityVideos))
	require.False(t, projected.SupportsOpenAIEndpointCapability(""))
	require.False(t, projected.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityResponses))
}

func TestSchedulerMetadataOmitsVideoCostAndTimingButFullKeepsThem(t *testing.T) {
	account := service.Account{ID: 4, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Credentials: map[string]any{
		"base_url": "https://fixture.test", "openai_capabilities": []string{"videos"},
		service.OpenAIVideoRelayCredentialsKey: map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 15, "default_seconds": 5,
			"cost_rules":       []map[string]any{{"resolution": "", "min_seconds": 5, "max_seconds": 15, "unit": "per_item", "price": 0}},
			"expected_minutes": 2, "timing_note": "fixture",
			"model_overrides": map[string]any{"base": map[string]any{"allowed_seconds": []int{5, 10}, "default_seconds": 5,
				"models_by_seconds": map[string]string{"10": "base-10s"}, "cost_rules": []map[string]any{}, "expected_minutes": nil, "longest_observed_minutes": nil, "timing_note": ""}},
		},
	}}
	require.NoError(t, service.NormalizeOpenAIVideoRelayCredentials(account.Platform, account.Type, account.Credentials))
	full, meta, err := marshalSchedulerCacheAccount(account)
	require.NoError(t, err)
	require.Contains(t, string(full), "cost_rules")
	require.Contains(t, string(full), "timing_note")
	require.NotContains(t, string(meta), "cost_rules")
	require.NotContains(t, string(meta), "timing_note")
	require.NotContains(t, string(meta), "expected_minutes")
	require.Contains(t, string(meta), "models_by_seconds")
	projected := buildSchedulerMetadataAccount(account)
	resolved, valid := projected.VideoRelaySettingsForModel("base")
	require.True(t, valid)
	require.Equal(t, []int{5, 10}, resolved.AllowedSeconds)
	require.Equal(t, "base-10s", service.VideoRelayModelForSeconds("base", resolved.ModelsBySeconds, 10))
}

func TestSchedulerMetadataPreservesMixedVideoEndpointCapabilities(t *testing.T) {
	account := service.Account{ID: 5, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Credentials: map[string]any{
		"base_url": "https://fixture.test", "openai_capabilities": []string{"media_multi_endpoint", "chat_completions", "videos"},
		service.OpenAIVideoRelayCredentialsKey: map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 15, "default_seconds": 5},
	}}
	projected := buildSchedulerMetadataAccount(account)
	require.Equal(t, account.Credentials["openai_capabilities"], projected.Credentials["openai_capabilities"])
	require.True(t, projected.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityChatCompletions))
	require.True(t, projected.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityVideos))
	require.False(t, projected.SupportsOpenAIImageCapability(service.OpenAIImagesCapabilityBasic))
	require.False(t, projected.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapability("responses_with_images")))
}

func TestSchedulerVideoRouteIncludesHeaderOverrides(t *testing.T) {
	account := service.Account{ID: 3, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Credentials: map[string]any{
		"base_url": "https://fixture.test", "api_key": "synthetic", "header_override_enabled": true,
		"header_overrides": map[string]any{"X-Partner": "first"}, service.OpenAIVideoRelayCredentialsKey: map[string]any{"resolutions": []string{"720p"}},
	}}
	projected := buildSchedulerMetadataAccount(account)
	require.NotContains(t, projected.Credentials, "header_overrides")
	require.Equal(t, "synthetic", projected.GetCredential("api_key"))
	route := projected.GetCredential(service.VideoSuccessRouteKey)
	require.NotEmpty(t, route)
	require.Equal(t, service.VideoSuccessRoute(&account), route)
	account.Credentials["header_overrides"] = map[string]any{"X-Partner": "second"}
	changed := buildSchedulerMetadataAccount(account)
	require.NotEqual(t, route, changed.GetCredential(service.VideoSuccessRouteKey))
}
