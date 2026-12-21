//go:build unit

package service

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestSupportsOpenAIEndpointCapabilityCodexVideoRead(t *testing.T) {
	validBase := func() *Account {
		return &Account{
			ID:       1,
			Platform: PlatformOpenAI,
			Type:     AccountTypeOAuth,
			Credentials: map[string]any{
				"access_token":       "oauth-access-token",
				"chatgpt_account_id": "acct_123",
			},
		}
	}

	tests := []struct {
		name   string
		mutate func(*Account) *Account
		want   bool
	}{
		{
			name:   "direct openai oauth with chatgpt_account_id is supported",
			mutate: func(a *Account) *Account { return a },
			want:   true,
		},
		{
			name:   "nil account is unsupported",
			mutate: func(*Account) *Account { return nil },
			want:   false,
		},
		{
			name: "non-openai platform is unsupported",
			mutate: func(a *Account) *Account {
				a.Platform = PlatformAnthropic
				return a
			},
			want: false,
		},
		{
			name: "apikey account without explicit opt-in is unsupported",
			mutate: func(a *Account) *Account {
				a.Type = AccountTypeAPIKey
				a.Credentials = map[string]any{"api_key": "sk-test"}
				return a
			},
			want: false,
		},
		{
			name: "apikey account with explicit opt-in is supported",
			mutate: func(a *Account) *Account {
				a.Type = AccountTypeAPIKey
				a.Credentials = map[string]any{"api_key": "sk-test", "base_url": "https://relay.example.com"}
				a.Extra = map[string]any{"codex_video_read_bridge": true}
				return a
			},
			want: true,
		},
		{
			name: "apikey account with explicit opt-in and passthrough is supported",
			mutate: func(a *Account) *Account {
				a.Type = AccountTypeAPIKey
				a.Credentials = map[string]any{"api_key": "sk-test", "base_url": "https://relay.example.com"}
				a.Extra = map[string]any{"codex_video_read_bridge": true, "openai_passthrough": true}
				return a
			},
			want: true,
		},
		{
			name: "apikey account with explicit false is unsupported",
			mutate: func(a *Account) *Account {
				a.Type = AccountTypeAPIKey
				a.Credentials = map[string]any{"api_key": "sk-test"}
				a.Extra = map[string]any{"codex_video_read_bridge": false}
				return a
			},
			want: false,
		},
		{
			name: "apikey account with opt-in but responses disabled is unsupported",
			mutate: func(a *Account) *Account {
				a.Type = AccountTypeAPIKey
				a.Credentials = map[string]any{"api_key": "sk-test"}
				a.Extra = map[string]any{
					"codex_video_read_bridge": true,
					"openai_responses_mode":   "force_chat_completions",
				}
				return a
			},
			want: false,
		},
		{
			name: "apikey account with opt-in but embeddings-only capabilities is unsupported",
			mutate: func(a *Account) *Account {
				a.Type = AccountTypeAPIKey
				a.Credentials = map[string]any{
					"api_key":             "sk-test",
					"openai_capabilities": []string{"embeddings"},
				}
				a.Extra = map[string]any{"codex_video_read_bridge": true}
				return a
			},
			want: false,
		},
		{
			name: "non-openai apikey account with opt-in is unsupported",
			mutate: func(a *Account) *Account {
				a.Platform = PlatformAnthropic
				a.Type = AccountTypeAPIKey
				a.Credentials = map[string]any{"api_key": "sk-ant"}
				a.Extra = map[string]any{"codex_video_read_bridge": true}
				return a
			},
			want: false,
		},
		{
			name: "setup_token account is unsupported",
			mutate: func(a *Account) *Account {
				a.Type = AccountTypeSetupToken
				return a
			},
			want: false,
		},
		{
			name: "missing chatgpt_account_id is unsupported",
			mutate: func(a *Account) *Account {
				delete(a.Credentials, "chatgpt_account_id")
				return a
			},
			want: false,
		},
		{
			name: "openai pat credential is unsupported",
			mutate: func(a *Account) *Account {
				a.Credentials["auth_mode"] = OpenAIAuthModePersonalAccessToken
				return a
			},
			want: false,
		},
		{
			name: "agent identity account is unsupported",
			mutate: func(a *Account) *Account {
				a.Credentials["auth_mode"] = OpenAIAuthModeAgentIdentity
				return a
			},
			want: false,
		},
		{
			name: "passthrough account is unsupported",
			mutate: func(a *Account) *Account {
				a.Extra = map[string]any{"openai_passthrough": true}
				return a
			},
			want: false,
		},
		{
			name: "shadow account is unsupported",
			mutate: func(a *Account) *Account {
				parentID := int64(99)
				a.ParentAccountID = &parentID
				return a
			},
			want: false,
		},
		{
			name: "account extra override false disables capability",
			mutate: func(a *Account) *Account {
				a.Extra = map[string]any{"codex_video_read_bridge": false}
				return a
			},
			want: false,
		},
		{
			name: "nested openai override false disables capability",
			mutate: func(a *Account) *Account {
				a.Extra = map[string]any{
					"openai": map[string]any{"codex_video_read_bridge_enabled": false},
				}
				return a
			},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			acc := tt.mutate(validBase())
			require.Equal(t, tt.want, acc.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityCodexVideoRead))
		})
	}
}
