//go:build unit && !red_old

package service

import (
	"context"
	"testing"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestCaptchaScenePolicyIndependent(t *testing.T) {
	values := map[string]string{SettingKeyTurnstileEnabled: "false", SettingKeyTurnstileSiteKey: "site", SettingKeyTurnstileSecretKey: "fixture", SettingKeyCaptchaScenePolicy: `{"provider":"turnstile","register":true,"login":false,"forgot_password":false}`}
	cfg := parseCaptchaProviderConfig(values)
	require.False(t, cfg.PolicyInvalid)
	require.Equal(t, "turnstile", cfg.Policy.Provider)
	require.True(t, cfg.Policy.Requires(CaptchaRegister))
	require.False(t, cfg.Policy.Requires(CaptchaLogin))
	require.False(t, cfg.Policy.Requires(CaptchaForgotPassword))
	require.Equal(t, "turnstile", selectCheckinCaptcha(values).Provider)
	for _, raw := range []string{`null`, `{"provider":"turnstile","register":true,"login":false}`, `{"provider":"unknown","register":true,"login":false,"forgot_password":false}`, `{"provider":"turnstile","register":null,"login":false,"forgot_password":false}`} {
		values[SettingKeyCaptchaScenePolicy] = raw
		require.True(t, parseCaptchaProviderConfig(values).PolicyInvalid)
		require.Empty(t, selectCheckinCaptcha(values).Provider)
	}
}

func TestCaptchaSceneValidationAndOAuthRegistrationGate(t *testing.T) {
	ctx := context.Background()
	verifier := &turnstileVerifierSpy{}
	values := map[string]string{SettingKeyRegistrationEnabled: "true", SettingKeyTurnstileSecretKey: "fixture", SettingKeyCaptchaScenePolicy: `{"provider":"turnstile","register":true,"login":false,"forgot_password":false}`}
	disableRegistrationRiskForLegacyTests(values)
	svc := newAuthServiceForCaptchaTest(values, false, verifier, nil)
	require.NoError(t, svc.VerifyCaptchaForScene(ctx, CaptchaLogin, CaptchaProof{}, ""))
	require.NoError(t, svc.VerifyCaptchaForScene(ctx, CaptchaForgotPassword, CaptchaProof{}, ""))
	require.Zero(t, verifier.called)
	check := func(input OAuthRegistrationCaptcha) error {
		policy, err := svc.registrationPolicyForAttempt(ctx, input, "linuxdo", true)
		if err != nil {
			return err
		}
		_, err = svc.prepareRegistration(ctx, policy, registrationNetworkFromContext(ctx), "new@example.com", "", input, registrationOAuthAuto)
		return err
	}
	err := check(OAuthRegistrationCaptcha{})
	require.Equal(t, infraerrors.Reason(ErrOAuthRegistrationCaptchaRequired), infraerrors.Reason(err))
	require.Zero(t, verifier.called)
	require.NoError(t, check(OAuthRegistrationCaptcha{Proof: CaptchaProof{TurnstileToken: "fixture"}, Continuation: true}))
	require.Equal(t, 1, verifier.called)
	values[SettingKeyBackendModeEnabled] = "true"
	require.Error(t, check(OAuthRegistrationCaptcha{Proof: CaptchaProof{TurnstileToken: "fixture"}, Continuation: true}))
	require.Equal(t, 1, verifier.called)
}

func TestCaptchaSceneVerificationUsesOneSettingsRead(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		scene   CaptchaScene
		enabled bool
		policy  string
	}{
		{CaptchaRegister, true, `{"provider":"turnstile","register":true,"login":false,"forgot_password":false}`},
		{CaptchaLogin, true, `{"provider":"turnstile","register":false,"login":true,"forgot_password":false}`},
		{CaptchaForgotPassword, true, `{"provider":"turnstile","register":false,"login":false,"forgot_password":true}`},
		{CaptchaLogin, false, `{"provider":"turnstile","register":true,"login":false,"forgot_password":false}`},
		{CaptchaRegister, true, ""},
	} {
		repo := &settingRepoStub{values: map[string]string{SettingKeyTurnstileEnabled: "true", SettingKeyTurnstileSecretKey: "fixture"}}
		if tc.policy != "" {
			repo.values[SettingKeyCaptchaScenePolicy] = tc.policy
		}
		verifier := &turnstileVerifierSpy{}
		svc := newAuthServiceForCaptchaRepoTest(repo, false, verifier, nil)
		require.NoError(t, svc.VerifyCaptchaForScene(ctx, tc.scene, CaptchaProof{TurnstileToken: "fixture"}, ""))
		require.Equal(t, 1, repo.getMultipleCalls)
		require.Zero(t, repo.getValueCalls)
		if tc.enabled {
			require.Equal(t, 1, verifier.called)
		} else {
			require.Zero(t, verifier.called)
		}
	}
}
