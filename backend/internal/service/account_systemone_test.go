package service

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/typesafe"
	"github.com/stretchr/testify/require"
)

func TestTypeSafeEmptyMappingDefaultsToJevLatest(t *testing.T) {
	account := &Account{Platform: PlatformTypeSafe, Type: AccountTypeAPIKey}
	require.True(t, account.IsModelSupported(typesafe.JevLatestModel))
	require.False(t, account.IsModelSupported("jev-1.16.0"))
	require.False(t, account.IsModelSupported("clef-2"))
}

func TestSystemOneAccountModelMappingKeysArePublicModels(t *testing.T) {
	account := &Account{Platform: PlatformTypeSafe, Type: AccountTypeAPIKey, Credentials: map[string]any{
		"model_mapping": map[string]any{
			"jev-1.16.0": "decision-model-preview",
			"clef-2":     "upstream-clef",
		},
	}}
	require.True(t, account.IsModelSupported("jev-1.16.0"))
	require.True(t, account.IsModelSupported("clef-2"))
	require.False(t, account.IsModelSupported("decision-model-preview"), "mapping 目标值不是公开名")
	require.False(t, account.IsModelSupported("jev-latest"))
	require.Equal(t, "decision-model-preview", account.GetMappedModel("jev-1.16.0"))

	wildcard := &Account{Platform: PlatformTypeSafe, Type: AccountTypeAPIKey, Credentials: map[string]any{
		"model_mapping": map[string]any{"jev-*": "decision-model-preview"},
	}}
	require.True(t, wildcard.IsModelSupported("jev-1.16.0"))
	require.False(t, wildcard.IsModelSupported("clef-2"))

	ollama := &Account{Platform: PlatformOllamaCloud, Type: AccountTypeAPIKey, Credentials: map[string]any{
		"model_mapping": map[string]any{"clef-2": "upstream-clef"},
	}}
	require.True(t, ollama.IsModelSupported("clef-2"))
	require.False(t, ollama.IsModelSupported("upstream-clef"))
}

func TestTypeSafeEmptyMappingUsesConfiguredAllowedModels(t *testing.T) {
	account := &Account{
		Platform: PlatformTypeSafe,
		Type:     AccountTypeAPIKey,
		Extra:    map[string]any{OllamaCloudAllowedModelsExtraKey: []any{"jev-1.16.0", "clef-2"}},
	}
	require.True(t, account.IsModelSupported("jev-1.16.0"))
	require.True(t, account.IsModelSupported("clef-2"))
	require.False(t, account.IsModelSupported("jev-latest"))

	// 程序化构造的 []string 形态同样生效。
	stringList := &Account{
		Platform: PlatformTypeSafe,
		Type:     AccountTypeAPIKey,
		Extra:    map[string]any{OllamaCloudAllowedModelsExtraKey: []string{"clef-2"}},
	}
	require.True(t, stringList.IsModelSupported("clef-2"))
	require.False(t, stringList.IsModelSupported("jev-1.16.0"))

}

// System One 空 mapping + extra.allowed_models 清单：清单精确命中（含 TypeSafe
// 非 jev-* 公开名，如 clef-2）即强声明，清单外无声明。
func TestCompositeAccountClaimStrength_SystemOneAllowedModels(t *testing.T) {
	typeSafe := &Account{
		Platform: PlatformTypeSafe,
		Type:     AccountTypeAPIKey,
		Extra:    map[string]any{OllamaCloudAllowedModelsExtraKey: []any{"clef-2"}},
	}
	require.Equal(t, CompositeClaimExplicit, CompositeAccountClaimStrength(typeSafe, "clef-2"))
	require.Equal(t, CompositeClaimNone, CompositeAccountClaimStrength(typeSafe, "jev-latest"))
	require.Equal(t, CompositeClaimNone, CompositeAccountClaimStrength(typeSafe, "clef-3"))

	ollama := &Account{
		Platform: PlatformOllamaCloud,
		Type:     AccountTypeAPIKey,
		Extra:    map[string]any{OllamaCloudAllowedModelsExtraKey: []any{"qwen3.5:397b"}},
	}
	require.Equal(t, CompositeClaimExplicit, CompositeAccountClaimStrength(ollama, "qwen3.5:397b"))
	require.Equal(t, CompositeClaimNone, CompositeAccountClaimStrength(ollama, "clef-2"))
}
