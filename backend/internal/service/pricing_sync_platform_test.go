//go:build !red_old

package service

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/stretchr/testify/require"
)

func TestListModelNamesForPlatform_AntigravityIncludesCatalogedGeminiMappings(t *testing.T) {
	svc := &PricingService{pricingData: map[string]*LiteLLMModelPricing{
		"claude-sonnet-4-6":    {LiteLLMProvider: "anthropic"},
		"gemini-2.5-pro":       {LiteLLMProvider: "vertex_ai-language-models"},
		"gemini-4-carbon":      {LiteLLMProvider: "gemini"},
		"gemini-embedding-001": {LiteLLMProvider: "vertex_ai-embedding-models"},
	}}
	platform, ok := domain.LookupPlatform(domain.PlatformAntigravity)
	require.True(t, ok)
	require.Equal(t, []string{"claude-sonnet-4-6", "gemini-2.5-pro", "gemini-4-carbon"}, svc.ListModelNamesForPlatform(platform))
	platform, ok = domain.LookupPlatform(domain.PlatformAnthropic)
	require.True(t, ok)
	require.Equal(t, []string{"claude-sonnet-4-6"}, svc.ListModelNamesForPlatform(platform))
}
