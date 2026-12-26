//go:build !red_old

package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAIPlaceholderToolsPreserveOtherDeclarations(t *testing.T) {
	const preserved = `{"type":"future_tool","id":9007199254740993,"parameters":{"type":"None"}},{"name":"legacy"}`
	original := []byte(`{"tools":[` + preserved + `],"input":[{"tools":[{"type":"None"}]}]}`)
	out, changed, err := dropOpenAIPlaceholderTools(original)
	require.NoError(t, err)
	require.False(t, changed)
	require.Equal(t, original, out)
	dirty := []byte(`{"tools":[null,{"type":"\u004eone"},` + preserved + `],"input":[{"tools":[{"type":"None"}]}]}`)
	out, changed, err = dropOpenAIPlaceholderTools(dirty)
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, original, out)
	req := map[string]any{"tools": []any{nil, map[string]any{"type": "None"}, map[string]any{"type": nil}, map[string]any{"name": "legacy"}, map[string]any{"type": "future_tool"}}}
	require.True(t, normalizeCodexTools(req))
	require.Equal(t, []any{map[string]any{"name": "legacy"}, map[string]any{"type": "future_tool"}}, req["tools"])
	require.False(t, normalizeCodexTools(req))
}
