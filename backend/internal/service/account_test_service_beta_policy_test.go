//go:build unit

package service

import (
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/stretchr/testify/require"
)

func TestClaudeConnectionTestUsesBetaPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, accountType, scope, action, model string
		override, wantBeta, wantError           string
		passthrough, mapped                     bool
	}{
		{name: "oauth filter", accountType: AccountTypeOAuth, scope: BetaPolicyScopeOAuth, action: BetaPolicyActionFilter,
			wantBeta: claude.BetaClaudeCode + "," + claude.BetaOAuth + "," + claude.BetaFineGrainedToolStreaming},
		{name: "relay block", accountType: AccountTypeAPIKey, scope: BetaPolicyScopeAPIKey, action: BetaPolicyActionBlock, wantError: "disabled for this model"},
		{name: "match before model mapping", accountType: AccountTypeAPIKey, scope: BetaPolicyScopeAPIKey, action: BetaPolicyActionBlock, mapped: true, wantError: "disabled for this model"},
		{name: "relay passthrough", accountType: AccountTypeAPIKey, scope: BetaPolicyScopeAll, action: BetaPolicyActionBlock, passthrough: true, wantBeta: claude.APIKeyBetaHeader},
		{name: "other scope", accountType: AccountTypeAPIKey, scope: BetaPolicyScopeOAuth, action: BetaPolicyActionBlock, wantBeta: claude.APIKeyBetaHeader},
		{name: "model fallback", accountType: AccountTypeAPIKey, scope: BetaPolicyScopeAll, action: BetaPolicyActionBlock, model: "claude-haiku-4-5", wantBeta: claude.APIKeyBetaHeader},
		{name: "account override wins over filter", accountType: AccountTypeAPIKey, scope: BetaPolicyScopeAll, action: BetaPolicyActionFilter,
			override: claude.BetaInterleavedThinking, wantBeta: claude.BetaInterleavedThinking},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(BetaPolicySettings{Rules: []BetaPolicyRule{{
				BetaToken: claude.BetaInterleavedThinking, Scope: tc.scope, Action: tc.action,
				ModelWhitelist: []string{"claude-sonnet-*"}, FallbackAction: BetaPolicyActionPass,
				ErrorMessage: "disabled for this model",
			}}})
			require.NoError(t, err)
			account := &Account{ID: 104, Platform: PlatformAnthropic, Type: tc.accountType,
				Credentials: map[string]any{"api_key": "test", "access_token": "test", "base_url": "https://relay.example.com"},
			}
			if tc.mapped {
				account.Credentials["model_mapping"] = map[string]any{"claude-sonnet-4-6": "relay-model"}
				require.Equal(t, "relay-model", account.GetMappedModel("claude-sonnet-4-6"))
			}
			if tc.passthrough {
				account.Extra = map[string]any{"anthropic_passthrough": true}
			}
			if tc.override != "" {
				account.Credentials["header_override_enabled"] = true
				account.Credentials["header_overrides"] = map[string]any{"anthropic-beta": tc.override}
			}
			upstream := &anthropicHTTPUpstreamRecorder{resp: adaptiveCNAnthropicTestResponse()}
			svc := &AccountTestService{cfg: &config.Config{}, httpUpstream: upstream}
			svc.SetSettingService(NewSettingService(&betaPolicySettingRepoStub{values: map[string]string{
				SettingKeyBetaPolicySettings: string(raw),
			}}, svc.cfg))
			model := tc.model
			if model == "" {
				model = "claude-sonnet-4-6"
			}
			c, rec := newTestContext()
			err = svc.testClaudeAccountConnection(c, account, model)
			if tc.wantError != "" {
				require.ErrorContains(t, err, tc.wantError)
				require.Contains(t, rec.Body.String(), tc.wantError)
				require.Nil(t, upstream.lastReq)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, upstream.lastReq)
			require.Equal(t, tc.wantBeta, getHeaderRaw(upstream.lastReq.Header, "anthropic-beta"))
		})
	}
}
