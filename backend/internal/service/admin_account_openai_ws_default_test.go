//go:build unit && !red_old

package service

import (
	"errors"
	"net/http"
	"testing"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestCreateAccountOpenAIWSNewAccountDefaultMode(t *testing.T) {
	const (
		apiMode       = "openai_apikey_responses_websockets_v2_mode"
		apiEnabled    = "openai_apikey_responses_websockets_v2_enabled"
		oauthMode     = "openai_oauth_responses_websockets_v2_mode"
		oauthEnabled  = "openai_oauth_responses_websockets_v2_enabled"
		legacyEnabled = "responses_websockets_v2_enabled"
		oldEnabled    = "openai_ws_enabled"
	)
	readFailure := errors.New("private storage failure detail")
	for _, tc := range []struct {
		name, platform, accountType string
		extra, wantWSKeys           map[string]any
		readErr                     error
		wantReads                   int
	}{
		{name: "api key", wantReads: 1, wantWSKeys: map[string]any{apiMode: "http_bridge", apiEnabled: true}},
		{name: "oauth", accountType: AccountTypeOAuth, wantReads: 1, wantWSKeys: map[string]any{oauthMode: "http_bridge", oauthEnabled: true}},
		{name: "setup token", accountType: AccountTypeSetupToken, wantReads: 1, wantWSKeys: map[string]any{oauthMode: "http_bridge", oauthEnabled: true}},
		{name: "missing setting", readErr: ErrSettingNotFound, wantReads: 1, wantWSKeys: map[string]any{apiMode: "off", apiEnabled: false}},
		{name: "type enabled false", extra: map[string]any{apiEnabled: false}, wantWSKeys: map[string]any{apiEnabled: false}},
		{name: "type mode", accountType: AccountTypeOAuth, extra: map[string]any{oauthMode: "passthrough"}, wantWSKeys: map[string]any{oauthMode: "passthrough"}},
		{name: "legacy enabled", extra: map[string]any{legacyEnabled: true}, wantWSKeys: map[string]any{legacyEnabled: true}},
		{name: "older enabled", extra: map[string]any{oldEnabled: false}, wantWSKeys: map[string]any{oldEnabled: false}},
		{name: "present null", extra: map[string]any{apiMode: nil}, wantWSKeys: map[string]any{apiMode: nil}},
		{name: "other account type", accountType: AccountTypeUpstream},
		{name: "other platform", platform: PlatformAnthropic},
		{name: "read failure", readErr: readFailure, wantReads: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			platform, accountType := tc.platform, tc.accountType
			if platform == "" {
				platform = PlatformOpenAI
			}
			if accountType == "" {
				accountType = AccountTypeAPIKey
			}
			settings := newMockSettingRepo()
			settings.data[SettingKeyOpenAIWSNewAccountDefaultMode] = "http_bridge"
			settings.getValueErr = tc.readErr
			accounts := &longContextBillingRepoStub{}
			svc := &adminServiceImpl{accountRepo: accounts, settingService: &SettingService{settingRepo: settings}}
			account, err := svc.CreateAccount(t.Context(), &CreateAccountInput{
				Name:                 "fixture",
				Platform:             platform,
				Type:                 accountType,
				Extra:                tc.extra,
				SkipDefaultGroupBind: true,
			})
			if tc.readErr == readFailure {
				require.Equal(t, http.StatusServiceUnavailable, infraerrors.Code(err))
				require.Equal(t, "读取新建 OpenAI 账号的默认 WS 模式失败，账号未创建，可重新创建", infraerrors.Message(err))
				require.NotContains(t, err.Error(), readFailure.Error())
				require.Nil(t, account)
				require.Nil(t, accounts.createdAccount)
			} else {
				require.NoError(t, err)
				require.NotNil(t, accounts.createdAccount)
				require.Same(t, account, accounts.createdAccount)
				for _, key := range []string{apiMode, apiEnabled, oauthMode, oauthEnabled, legacyEnabled, oldEnabled} {
					if want, ok := tc.wantWSKeys[key]; ok {
						require.Contains(t, account.Extra, key)
						require.Equal(t, want, account.Extra[key], key)
					} else {
						require.NotContains(t, account.Extra, key)
					}
				}
			}
			require.Equal(t, tc.wantReads, settings.getValueCalls)
		})
	}
}
