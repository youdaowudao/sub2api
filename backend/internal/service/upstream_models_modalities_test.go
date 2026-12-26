package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Scenario: 上游模型目录用 MIME 类型（image/jpeg 等）声明输入模态时，仍应归一成
// Codex 目录识别的 image/audio。OpenCode Go 的 /models 就是这种结构。
func TestNormalizeCodexInputModalitiesMIME(t *testing.T) {
	tests := []struct {
		name     string
		input    []string
		expected []string
	}{
		{
			name:     "OpenCode MIME image types",
			input:    []string{"text", "image/jpeg", "image/png", "image/gif", "image/webp", "video/mp4"},
			expected: []string{"text", "image"},
		},
		{
			name:     "plain names remain supported",
			input:    []string{"text", "image", "audio"},
			expected: []string{"text", "image", "audio"},
		},
		{
			name:     "audio MIME types",
			input:    []string{"audio/mpeg", "audio/wav"},
			expected: []string{"audio"},
		},
		{
			name:     "deduplicates after normalization",
			input:    []string{"image/png", "image", "image/jpeg", "text/plain", "text"},
			expected: []string{"image", "text"},
		},
		{
			name:     "empty and whitespace",
			input:    []string{"", "   "},
			expected: []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, normalizeCodexInputModalities(tt.input))
		})
	}
}

func TestExtractUpstreamModelCatalogNormalizesOpenCodeMIMEModalities(t *testing.T) {
	body := `{"data":[
		{"id":"kimi-k3.2-flash","reasoning":true,"modalities":{"input":["text","image/jpeg","image/png","video/mp4"],"output":["text"]},"context_window":1048576},
		{"id":"text-only","reasoning":false,"input_modalities":["text"],"context_window":128000}
	]}`
	models, metadata, err := extractUpstreamModelCatalog([]byte(body), false)
	require.NoError(t, err)
	require.Equal(t, []string{"kimi-k3.2-flash", "text-only"}, models)
	require.Equal(t, []string{"text", "image"}, metadata["kimi-k3.2-flash"].InputModalities)
	require.Equal(t, []string{"text"}, metadata["text-only"].InputModalities)
}
