//go:build !red_old

package service

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/stretchr/testify/require"
)

// sanitizeClaudeOAuthUserAgent 保留合法版本号、去除 -3p 标记；遇到本地构建后缀或哨兵版本时回退默认 UA。
func TestSanitizeClaudeOAuthUserAgent(t *testing.T) {
	require.Equal(t,
		"claude-cli/2.1.330 (external, cli)",
		sanitizeClaudeOAuthUserAgent("claude-cli/2.1.330 (external, claude-desktop-3p, agent-sdk/0.3.330)"),
	)
	require.Equal(t,
		claude.DefaultUserAgent(),
		sanitizeClaudeOAuthUserAgent("claude-cli/2.1.330-local (external, claude-desktop-3p)"),
	)
	require.Equal(t,
		claude.DefaultUserAgent(),
		sanitizeClaudeOAuthUserAgent("claude-cli/999.0.0 (external, claude-desktop-3p)"),
	)
	require.Equal(t,
		claude.DefaultUserAgent(),
		sanitizeClaudeOAuthUserAgent("claude-desktop-3p/2.1.330 (external, cli)"),
	)
	require.Equal(t,
		"claude-cli/2.1.330 (external, claude-vscode)",
		sanitizeClaudeOAuthUserAgent("claude-cli/2.1.330 (external, claude-vscode)"),
	)
}
