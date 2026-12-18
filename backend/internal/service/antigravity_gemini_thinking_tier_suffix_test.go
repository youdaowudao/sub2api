//go:build !red_old

package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTrimGeminiThinkingTierSuffix(t *testing.T) {
	tests := []struct {
		model    string
		wantBase string
		wantOK   bool
	}{
		{"gemini-4-neon-xhigh", "gemini-4-neon", true},
		{"gemini-4-neon-high", "gemini-4-neon", true},
		{"gemini-4-carbon-medium", "gemini-4-carbon", true},
		{"gemini-3.8-flash-tiered", "gemini-3.8-flash", true},
		{"Gemini-4-Neon-HIGH", "Gemini-4-Neon", true},
		{"gemini-4-neon", "gemini-4-neon", false},
		{"gemini-2.5-flash-lite", "gemini-2.5-flash-lite", false},
		{"-high", "-high", false},
	}
	for _, tt := range tests {
		t.Run(tt.model, func(t *testing.T) {
			base, ok := trimGeminiThinkingTierSuffix(tt.model)
			require.Equal(t, tt.wantOK, ok)
			require.Equal(t, tt.wantBase, base)
		})
	}
	require.True(t, geminiModelNameCarriesThinkingTier(" gemini-4-neon-xhigh "))
	require.False(t, geminiModelNameCarriesThinkingTier("gemini-4-carbon"))
}
