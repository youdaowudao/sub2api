//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/stretchr/testify/require"
)

func TestGPT63PinnedUpstreamModel(t *testing.T) {
	const dated = "gpt-6.3-astra-2026-12-11"
	for _, accountType := range []string{AccountTypeOAuth, AccountTypeAPIKey} {
		account := &Account{Platform: PlatformOpenAI, Type: accountType, Credentials: map[string]any{
			"model_mapping": map[string]any{"public": dated},
		}}
		billing, upstream := resolveOpenAIForwardMappedModels(account, "public", false)
		require.Equal(t, dated, billing, accountType)
		require.Equal(t, dated, upstream, accountType)
		require.Equal(t, dated, normalizeOpenAIModelForUpstream(account, dated), accountType)
	}
}

func TestGPT63PricingAcrossTiersCacheTTLAndLongContext(t *testing.T) {
	const model = "gpt-6.3-astra"
	const unit = 8e-6

	embeddedJSON, err := os.ReadFile("../../resources/model-pricing/model_prices_and_context_window.json")
	require.NoError(t, err)
	embeddedCatalog := &PricingService{}
	embeddedCatalog.pricingData, err = embeddedCatalog.parsePricingData(embeddedJSON)
	require.NoError(t, err)

	for name, svc := range map[string]*BillingService{
		"fallback":         newTestBillingService(),
		"catalog fallback": NewBillingService(nil, newStubPricingServiceFromJSON(t, `{"other":{"input_cost_per_token":1}}`)),
		"embedded catalog": NewBillingService(&config.Config{}, embeddedCatalog),
	} {
		t.Run(name, func(t *testing.T) {
			for _, billedModel := range []string{model, "gpt-6.3-astra-2026-12-11"} {
				for _, resolver := range []*ModelPricingResolver{nil, NewModelPricingResolver(nil, svc)} {
					enabled := true
					tokens := UsageTokens{
						InputTokens:            100,
						OutputTokens:           50,
						CacheCreationTokens:    60,
						CacheCreation30mTokens: 40,
						CacheCreation12hTokens: 20,
						CacheReadTokens:        30,
					}
					// Standard: $8/1M input, $40/1M output, $10/1M 30m cache write,
					// $20/1M 12h cache write, $0.40/1M cache read.
					standard, err := svc.CalculateCostUnified(CostInput{
						Model:                     billedModel,
						Tokens:                    tokens,
						RateMultiplier:            1,
						Resolver:                  resolver,
						LongContextBillingEnabled: &enabled,
					})
					require.NoError(t, err)
					require.InDelta(t, 100*unit, standard.InputCost, 1e-12)
					require.InDelta(t, 50*unit*5, standard.OutputCost, 1e-12)
					require.InDelta(t, 40*unit*1.25+20*unit*2.5, standard.CacheCreationCost, 1e-12)
					require.InDelta(t, 30*unit*0.05, standard.CacheReadCost, 1e-12)

					// Priority (Fast): 2x across all token buckets including 30m & 12h cache writes.
					priority, err := svc.CalculateCostUnified(CostInput{
						Model:                     billedModel,
						Tokens:                    tokens,
						RateMultiplier:            1,
						ServiceTier:               OpenAIFastTierPriority,
						Resolver:                  resolver,
						LongContextBillingEnabled: &enabled,
					})
					require.NoError(t, err)
					require.InDelta(t, standard.InputCost*2, priority.InputCost, 1e-12)
					require.InDelta(t, standard.OutputCost*2, priority.OutputCost, 1e-12)
					require.InDelta(t, standard.CacheCreationCost*2, priority.CacheCreationCost, 1e-12)
					require.InDelta(t, standard.CacheReadCost*2, priority.CacheReadCost, 1e-12)

					// Long-context threshold: 272k standard vs 272,001 -> 2x input / 1.5x output.
					lcInput := CostInput{
						Model:                     billedModel,
						Tokens:                    UsageTokens{InputTokens: 272000, OutputTokens: 50},
						RateMultiplier:            1,
						Resolver:                  resolver,
						LongContextBillingEnabled: &enabled,
					}
					atThreshold, err := svc.CalculateCostUnified(lcInput)
					require.NoError(t, err)
					require.InDelta(t, 272000*unit, atThreshold.InputCost, 1e-12)
					require.InDelta(t, 50*unit*5, atThreshold.OutputCost, 1e-12)

					lcInput.Tokens.InputTokens++
					overThreshold, err := svc.CalculateCostUnified(lcInput)
					require.NoError(t, err)
					require.InDelta(t, 272001*unit*2, overThreshold.InputCost, 1e-12)
					require.InDelta(t, 50*unit*5*1.5, overThreshold.OutputCost, 1e-12)

					// Subscription OAuth accounts are exempt from long-context surcharge; API keys are billed.
					for _, kind := range []string{AccountTypeOAuth, AccountTypeAPIKey} {
						lcInput.DisableModelLongContextPricing = openAISubscriptionLongContextExempt(
							&Account{Platform: PlatformOpenAI, Type: kind},
							&OpenAIForwardResult{Model: "public", UpstreamModel: billedModel},
						)
						cost, err := svc.CalculateCostUnified(lcInput)
						require.NoError(t, err)
						factor := 2.0
						if kind == AccountTypeOAuth {
							factor = 1.0
						}
						require.InDelta(t, 272001*unit*factor, cost.InputCost, 1e-12)
					}
				}
			}
			// Request-specific calculation must not mutate shared fallback pricing.
			require.Zero(t, svc.fallbackPrices[model].UltrafastMultiplier)
		})
	}
}

func TestGPT63RelayManifestTemplate(t *testing.T) {
	const model = "gpt-6.3-astra"
	legacy := openai.CodexBaseInstructionsForModel("gpt-5.5")
	official := openai.CodexBaseInstructionsForModel(model)
	for _, tc := range []struct{ name, slug, target, input, want string }{
		{"旧模板", model, model, legacy, official},
		{"公开别名", "public", model, legacy, official},
		{"别名缺少模板", "public", model, "", official},
		{"保留自定义模板", model, model, legacy + " 自定义", legacy + " 自定义"},
		{"其他型号", "gpt-5.5", "gpt-5.5", legacy, legacy},
		{"映射到旧型号", model, "gpt-5.5", legacy, legacy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := rawGPT56ResponsesAPIKeyAccount(tc.slug, tc.target)
			messages := map[string]any{"custom": true}
			if tc.input != "" {
				messages["instructions_template"] = tc.input
			}
			body, err := json.Marshal(map[string]any{"models": []any{map[string]any{"slug": tc.slug, "model_messages": messages}}})
			require.NoError(t, err)
			response := &OpenAIModelsResponse{Body: body}
			require.NoError(t, (&OpenAIGatewayService{}).CompleteAPIKeyCodexModelsManifestForClient(response, account))
			entry := decodeCodexManifestModels(t, response.Body)[0]
			require.Equal(t, tc.slug, entry["slug"])
			got := entry["model_messages"].(map[string]any)
			require.Equal(t, true, got["custom"])
			require.True(t, tc.want == got["instructions_template"], "清单模板不符")
			require.Equal(t, CodexModelsManifestETag(response.Body), response.ETag)
		})
	}
}

func requireGPT63Instructions(t *testing.T, entry map[string]any) {
	t.Helper()
	messages, ok := entry["model_messages"].(map[string]any)
	require.True(t, ok)
	template, ok := messages["instructions_template"].(string)
	require.True(t, ok)
	require.True(t, strings.HasPrefix(template, "You are Codex, an agent based on GPT-6."), "模型 %v 返回了错误的提示词", entry["slug"])
	require.Equal(t, openai.CodexBaseInstructionsForModel("gpt-6.3-astra"), template)
}

func TestGPT63CodexCatalogPriorityAudioAndCapabilities(t *testing.T) {
	const model = "gpt-6.3-astra"
	descriptor := newConfiguredCodexModelDescriptor(model)
	require.Equal(t, model, descriptor.Slug)
	require.Equal(t, 1, descriptor.Priority)
	require.Equal(t, int64(272000), descriptor.ContextWindow)
	require.Equal(t, int64(872000), descriptor.MaxContextWindow)
	require.NotNil(t, descriptor.DefaultReasoningLevel)
	require.Equal(t, "low", *descriptor.DefaultReasoningLevel)
	require.NotEmpty(t, descriptor.officialMetadata)

	// Offline catalog priority slots align with openai/codex rust-v0.177.3 both on
	// the struct and after MarshalJSON (which merges officialMetadata).
	for _, tc := range []struct {
		slug     string
		priority int
	}{
		{"gpt-6.3-astra", 1},
		{"gpt-6.2-sol", 2},
		{"gpt-6.2-astra", 3},
		{"gpt-6.1-terra", 4},
		{"gpt-6.1-sol", 5},
	} {
		d := newConfiguredCodexModelDescriptor(tc.slug)
		require.Equal(t, tc.priority, d.Priority, tc.slug)
		encoded, err := json.Marshal(d)
		require.NoError(t, err)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(encoded, &decoded))
		require.EqualValues(t, tc.priority, decoded["priority"], tc.slug)
	}

	// Synced upstream Codex catalog preserves "persistent" level and its description.
	syncedManifest, err := json.Marshal(map[string][]json.RawMessage{"models": {openai.CodexGPT63AstraMetadata}})
	require.NoError(t, err)
	_, syncedMeta, err := extractUpstreamModelCatalog(syncedManifest, false)
	require.NoError(t, err)
	require.Equal(t, []string{"low", "medium", "high", "xhigh", "max", "ultra", "persistent"}, syncedMeta[model].SupportedReasoningLevels)
	require.Equal(t, []string{"text", "image", "audio"}, syncedMeta[model].InputModalities)
	syncedOAuth := Account{ID: 10, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	syncedOAuth.SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{Models: syncedMeta})
	syncedBody, err := (&GatewayService{accountRepo: codexModelsVisibilityAccountRepo{byGroup: map[int64][]Account{1: {syncedOAuth}}}}).
		BuildCodexModelsManifestForGroup(context.Background(), &Group{ID: 1, Platform: PlatformOpenAI}, "", []string{model})
	require.NoError(t, err)
	syncedModel := decodeCodexManifestModels(t, syncedBody)[0]
	requireGPT63Instructions(t, syncedModel)
	require.Equal(t, []string{"low", "medium", "high", "xhigh", "max", "ultra", "persistent"}, effortsFromManifestModel(t, syncedModel))
	syncedLevels := syncedModel["supported_reasoning_levels"].([]any)
	lastLevel := syncedLevels[len(syncedLevels)-1].(map[string]any)
	require.Equal(t, "persistent", lastLevel["effort"])
	require.Equal(t, "Keep working on long-running tasks", lastLevel["description"])
	require.Equal(t, []any{"text", "image", "audio"}, syncedModel["input_modalities"])

	var raw map[string]any
	require.NoError(t, json.Unmarshal(descriptor.officialMetadata, &raw))
	require.Equal(t, model, raw["slug"])
	require.Equal(t, []string{"low", "medium", "high", "xhigh", "max", "ultra", "persistent"}, effortsFromManifestModel(t, raw))
	require.Equal(t, "xhigh", raw["multi_agent_reasoning_effort"])
	require.Equal(t, "v2", raw["multi_agent_version"])
	require.Equal(t, true, raw["use_responses_lite"])
	require.Equal(t, "code_mode_only", raw["tool_mode"])

	// Neither OAuth nor official API key should synthesize an Ultrafast tier.
	for _, kind := range []string{AccountTypeOAuth, AccountTypeAPIKey} {
		account := &Account{Platform: PlatformOpenAI, Type: kind}
		caps := accountCodexToolCapabilities(account, model)
		require.NotContains(t, string(caps["service_tiers"]), "ultrafast")
		if kind == AccountTypeAPIKey {
			require.Equal(t, "false", string(caps["use_responses_lite"]))
		} else {
			require.Equal(t, "true", string(caps["use_responses_lite"]))
		}
	}

	// Audio input modality preservation across group manifest and API-key manifest completion.
	oauthAcct := Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	officialAPIKey := Account{ID: 2, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://api.openai.com/v1"}}
	officialChatBridge := Account{ID: 3, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://api.openai.com/v1"}, Extra: map[string]any{"openai_responses_mode": "force_chat_completions"}}
	officialProbedFallback := Account{ID: 6, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://api.openai.com/v1"}, Extra: map[string]any{"openai_responses_supported": false}}
	relayNoAudio := Account{ID: 4, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://relay.example/v1"}}
	relayWithAudio := Account{ID: 5, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://relay.example/v1"}}
	relayWithAudio.SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{
		Models: map[string]UpstreamModelMetadata{
			model: {ID: model, InputModalities: []string{"text", "image", "audio"}},
		},
	})

	for _, tc := range []struct {
		name      string
		accounts  []Account
		wantAudio bool
		wantLite  bool
	}{
		{"OAuth subscription preserves bundled audio", []Account{oauthAcct}, true, true},
		{"official OpenAI API key preserves audio on Responses", []Account{officialAPIKey}, true, false},
		{"official OpenAI API key strips audio on Chat bridge", []Account{officialChatBridge}, false, false},
		{"official OpenAI API key strips audio on probed Chat fallback", []Account{officialProbedFallback}, false, false},
		{"third-party relay without audio metadata excludes audio and Responses Lite", []Account{relayNoAudio}, false, false},
		{"third-party relay declaring audio preserves audio without Responses Lite", []Account{relayWithAudio}, true, false},
		{"mixed official and chat-bridged accounts exclude audio", []Account{officialAPIKey, officialChatBridge}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &GatewayService{accountRepo: codexModelsVisibilityAccountRepo{byGroup: map[int64][]Account{1: tc.accounts}}}
			body, err := svc.BuildCodexModelsManifestForGroup(context.Background(), &Group{ID: 1, Platform: PlatformOpenAI}, "", []string{model})
			require.NoError(t, err)
			models := decodeCodexManifestModels(t, body)
			require.Len(t, models, 1)
			want := []any{"text", "image"}
			if tc.wantAudio {
				want = []any{"text", "image", "audio"}
			}
			require.Equal(t, want, models[0]["input_modalities"])
			requireGPT63Instructions(t, models[0])
			require.Equal(t, tc.wantLite, models[0]["use_responses_lite"])
			tiers, ok := models[0]["service_tiers"].([]any)
			require.True(t, ok)
			require.Len(t, tiers, 1)
			require.Equal(t, "priority", tiers[0].(map[string]any)["id"])
		})
	}

	// Mapped public alias follows target account's audio & Responses Lite capabilities.
	aliasedOfficial := Account{ID: 7, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://api.openai.com/v1", "model_mapping": map[string]any{"public": model}}}
	aliasedRelay := Account{ID: 8, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://relay.example/v1", "model_mapping": map[string]any{"public": model}}}
	for _, tc := range []struct {
		name    string
		account Account
		want    []any
	}{
		{"official alias keeps audio", aliasedOfficial, []any{"text", "image", "audio"}},
		{"relay alias excludes audio", aliasedRelay, []any{"text", "image"}},
	} {
		t.Run("alias/"+tc.name, func(t *testing.T) {
			svc := &GatewayService{accountRepo: codexModelsVisibilityAccountRepo{byGroup: map[int64][]Account{1: {tc.account}}}}
			body, err := svc.BuildCodexModelsManifestForGroup(context.Background(), &Group{ID: 1, Platform: PlatformOpenAI}, "", []string{"public"})
			require.NoError(t, err)
			models := decodeCodexManifestModels(t, body)
			require.Len(t, models, 1)
			require.Equal(t, tc.want, models[0]["input_modalities"])
			requireGPT63Instructions(t, models[0])
			require.Equal(t, false, models[0]["use_responses_lite"])
		})
	}

	// CompleteAPIKeyCodexModelsManifestForClient stays consistent for official API keys,
	// including dated snapshots and explicit upstream input_modalities overrides.
	for _, tc := range []struct {
		name      string
		source    string
		converted bool
		account   *Account
		want      []any
	}{
		{"official Responses keeps audio", `{"data":[{"id":"gpt-6.3-astra"}]}`, true, &officialAPIKey, []any{"text", "image", "audio"}},
		{"official dated snapshot keeps audio without Responses Lite", `{"data":[{"id":"gpt-6.3-astra-2026-12-11"}]}`, true, &officialAPIKey, []any{"text", "image", "audio"}},
		{"official explicit non-audio list is respected", `{"data":[{"id":"gpt-6.3-astra","input_modalities":["text","image"]}]}`, true, &officialAPIKey, []any{"text", "image"}},
		{"official explicit non-audio manifest is respected", `{"models":[{"slug":"gpt-6.3-astra","input_modalities":["text","image"]}]}`, false, &officialAPIKey, []any{"text", "image"}},
		{"official Chat bridge strips audio", `{"data":[{"id":"gpt-6.3-astra"}]}`, true, &officialChatBridge, []any{"text", "image"}},
		{"official probed Chat fallback strips audio", `{"data":[{"id":"gpt-6.3-astra"}]}`, true, &officialProbedFallback, []any{"text", "image"}},
		{"relay without audio strips audio", `{"data":[{"id":"gpt-6.3-astra"}]}`, true, &relayNoAudio, []any{"text", "image"}},
		{"relay with audio keeps audio", `{"data":[{"id":"gpt-6.3-astra"}]}`, true, &relayWithAudio, []any{"text", "image", "audio"}},
	} {
		t.Run("api_key_manifest/"+tc.name, func(t *testing.T) {
			source := []byte(tc.source)
			body := source
			if tc.converted {
				body = convertOpenAIModelListToCodexManifestForAccount(source, tc.account)
			}
			response := &OpenAIModelsResponse{
				Body:                         body,
				upstreamSourceBody:           source,
				convertedFromOpenAIModelList: tc.converted,
			}
			require.NoError(t, (&OpenAIGatewayService{}).CompleteAPIKeyCodexModelsManifestForClient(response, tc.account))
			models := decodeCodexManifestModels(t, response.Body)
			require.Len(t, models, 1)
			requireGPT63Instructions(t, models[0])
			require.Equal(t, tc.want, models[0]["input_modalities"])
			require.Equal(t, false, models[0]["use_responses_lite"])
		})
	}
}
