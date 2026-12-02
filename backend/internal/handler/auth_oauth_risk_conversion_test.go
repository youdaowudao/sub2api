//go:build !red_old

package handler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/authidentity"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func riskOAuthHandlerOptions(cache *oauthPendingFlowEmailCacheStub) oauthPendingFlowTestHandlerOptions {
	return oauthPendingFlowTestHandlerOptions{
		emailCache:        cache,
		turnstileVerifier: &registrationCaptchaFixtureVerifier{success: true},
		settingValues: map[string]string{
			service.SettingKeyRegistrationOverseasVerifyEnabled:      "true",
			service.SettingKeyRegistrationOverseasEmailVerifyEnabled: "true",
			service.SettingKeyRegistrationRepeatIPVerifyEnabled:      "false",
			service.SettingKeyCaptchaScenePolicy:                     `{"provider":"turnstile","register":false,"login":false,"forgot_password":false}`,
			service.SettingKeyTurnstileSiteKey:                       "fixture-site",
			service.SettingKeyTurnstileSecretKey:                     "fixture-secret",
			service.SettingKeyDefaultUserRPMLimit:                    "37",
		},
	}
}

func riskOAuthPendingRequest(session *dbent.PendingAuthSession, body string, fn func(*gin.Context)) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/auth/oauth/pending/test", strings.NewReader(body))
	c.Request.RemoteAddr = "198.51.100.5:1234" // No configured country source => risk.
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request.AddCookie(encodedCookie(oauthPendingSessionCookieName, session.SessionToken))
	c.Request.AddCookie(encodedCookie(oauthPendingBrowserCookieName, session.BrowserSessionKey))
	fn(c)
	return rec
}

func riskOAuthValidCode(cache *oauthPendingFlowEmailCacheStub, email string) {
	cache.verificationCodes[email] = &service.VerificationCodeData{
		Code: "123456", CreatedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(time.Minute),
		RegistrationHumanVerified: true,
	}
}

func TestOAuthDirectRegistrationCaptchaOnlyPreservesOriginalCompletion(t *testing.T) {
	for _, provider := range []string{"linuxdo", "oidc", "wechat", "dingtalk"} {
		t.Run(provider, func(t *testing.T) {
			ctx := context.Background()
			cache := &oauthPendingFlowEmailCacheStub{verificationCodes: map[string]*service.VerificationCodeData{}}
			opts := riskOAuthHandlerOptions(cache)
			opts.settingValues[service.SettingKeyRegistrationOverseasEmailVerifyEnabled] = "false"
			adoptionWrites := 0
			opts.queryLog = func(args ...any) {
				query := strings.ToLower(fmt.Sprint(args...))
				if strings.Contains(query, "insert into") && strings.Contains(query, "identity_adoption_decisions") {
					adoptionWrites++
				}
			}
			h, client := newOAuthPendingFlowTestHandlerWithDependencies(t, opts)
			var synthetic string
			var complete func(*gin.Context)
			switch provider {
			case "linuxdo":
				synthetic, complete = "risk-subject"+service.LinuxDoConnectSyntheticEmailDomain, h.CompleteLinuxDoOAuthRegistration
			case "oidc":
				synthetic, complete = "risk-subject"+service.OIDCConnectSyntheticEmailDomain, h.CompleteOIDCOAuthRegistration
			case "wechat":
				synthetic, complete = "risk-subject"+service.WeChatConnectSyntheticEmailDomain, h.CompleteWeChatOAuthRegistration
			case "dingtalk":
				synthetic, complete = "risk-subject"+service.DingTalkConnectSyntheticEmailDomain, h.CompleteDingTalkOAuthRegistration
			}
			session, err := client.PendingAuthSession.Create().
				SetSessionToken("captcha-original-session").
				SetIntent(oauthIntentLogin).
				SetProviderType(provider).
				SetProviderKey("fixture-provider").
				SetProviderSubject("risk-subject").
				SetBrowserSessionKey("risk-browser").
				SetResolvedEmail(synthetic).
				SetRedirectTo("/dashboard").
				SetUpstreamIdentityClaims(map[string]any{"username": "trusted-username", "email": synthetic}).
				SetLocalFlowState(map[string]any{oauthCompletionResponseKey: map[string]any{"error": "invitation_required"}}).
				SetExpiresAt(time.Now().UTC().Add(time.Minute)).
				Save(ctx)
			require.NoError(t, err)
			adoptionWrites = 0
			first := riskOAuthPendingRequest(session, `{"invitation_code":"fixture-invitation","adopt_display_name":true,"adopt_avatar":false}`, complete)
			require.Equal(t, http.StatusBadRequest, first.Code, first.Body.String())
			require.Contains(t, first.Body.String(), "REGISTRATION_CAPTCHA_REQUIRED")
			n, err := client.User.Query().Count(ctx)
			require.NoError(t, err)
			require.Zero(t, n)
			unchanged, err := client.PendingAuthSession.Get(ctx, session.ID)
			require.NoError(t, err)
			require.Equal(t, synthetic, unchanged.ResolvedEmail)
			require.Nil(t, unchanged.ConsumedAt)
			if provider != "wechat" {
				require.Equal(t, 1, adoptionWrites)
				again := riskOAuthPendingRequest(session, `{"invitation_code":"fixture-invitation"}`, complete)
				require.Equal(t, http.StatusBadRequest, again.Code, again.Body.String())
				require.Contains(t, again.Body.String(), "REGISTRATION_CAPTCHA_REQUIRED")
				require.Equal(t, 1, adoptionWrites, "unchanged decision must not be upserted again")
			} else {
				require.Zero(t, adoptionWrites, "WeChat saves the choice only after account creation")
			}
			next := riskOAuthPendingRequest(session, `{"invitation_code":"fixture-invitation","turnstile_token":"fixture","adopt_avatar":true}`, complete)
			require.Equal(t, http.StatusOK, next.Code, next.Body.String())
			require.Contains(t, next.Body.String(), "access_token")
			user, err := client.User.Query().Only(ctx)
			require.NoError(t, err)
			require.Equal(t, synthetic, user.Email)
			require.Empty(t, cache.verificationCodes)
			if provider != "wechat" {
				require.Equal(t, 2, adoptionWrites)
			}
		})
	}
}

func TestOAuthDirectRegistrationRiskConversion(t *testing.T) {
	for _, provider := range []string{"linuxdo", "oidc", "wechat", "dingtalk"} {
		t.Run(provider, func(t *testing.T) {
			ctx := context.Background()
			cache := &oauthPendingFlowEmailCacheStub{verificationCodes: map[string]*service.VerificationCodeData{}}
			h, client := newOAuthPendingFlowTestHandlerWithDependencies(t, riskOAuthHandlerOptions(cache))
			var synthetic string
			var complete func(*gin.Context)
			switch provider {
			case "linuxdo":
				synthetic = "risk-subject" + service.LinuxDoConnectSyntheticEmailDomain
				complete = h.CompleteLinuxDoOAuthRegistration
			case "oidc":
				synthetic = "risk-subject" + service.OIDCConnectSyntheticEmailDomain
				complete = h.CompleteOIDCOAuthRegistration
			case "wechat":
				synthetic = "risk-subject" + service.WeChatConnectSyntheticEmailDomain
				complete = h.CompleteWeChatOAuthRegistration
			case "dingtalk":
				synthetic = "risk-subject" + service.DingTalkConnectSyntheticEmailDomain
				complete = h.CompleteDingTalkOAuthRegistration
			}
			session, err := client.PendingAuthSession.Create().
				SetSessionToken("risk-original-session").
				SetIntent(oauthIntentLogin).
				SetProviderType(provider).
				SetProviderKey("fixture-provider").
				SetProviderSubject("risk-subject").
				SetBrowserSessionKey("risk-browser").
				SetResolvedEmail(synthetic).
				SetRedirectTo("/dashboard").
				SetUpstreamIdentityClaims(map[string]any{"username": "trusted-username", "email": synthetic}).
				SetLocalFlowState(map[string]any{oauthCompletionResponseKey: map[string]any{"error": "invitation_required"}}).
				SetExpiresAt(time.Now().UTC().Add(time.Minute)).
				Save(ctx)
			require.NoError(t, err)

			first := riskOAuthPendingRequest(session, `{"invitation_code":"fixture-invitation","aff_code":"fixture-affiliate"}`, complete)
			require.Equal(t, http.StatusOK, first.Code, first.Body.String())
			status := decodeJSONBody(t, first)
			require.Equal(t, "pending_session", status["auth_result"])
			require.Equal(t, "create_account_required", status["step"])
			require.Equal(t, true, status["registration_verification_required"])
			require.Equal(t, true, status["risk_email_conversion"])
			require.Equal(t, true, status["force_email_on_signup"])
			require.NotContains(t, status, "access_token")
			require.NotContains(t, first.Body.String(), synthetic)
			n, err := client.User.Query().Count(ctx)
			require.NoError(t, err)
			require.Zero(t, n)
			converted, err := client.PendingAuthSession.Get(ctx, session.ID)
			require.NoError(t, err)
			require.Equal(t, "", converted.ResolvedEmail)
			require.Equal(t, "fixture-invitation", pendingSessionStringValue(converted.LocalFlowState, "risk_conversion_invitation_code"))
			require.Equal(t, "fixture-affiliate", pendingSessionStringValue(converted.LocalFlowState, "risk_conversion_aff_code"))
			require.Nil(t, converted.ConsumedAt)
			// A stale copy cannot overwrite the already-converted session.
			_, err = convertPendingRiskEmailRegistration(ctx, client, session, provider, "", "", "stale", "both")
			require.Error(t, err)
			// Retrying the old finalizer returns the same status; the state
			// and browser identity are not replaced by another pending session.
			retry := riskOAuthPendingRequest(converted, `{"invitation_code":"fixture-invitation"}`, complete)
			require.Equal(t, http.StatusOK, retry.Code, retry.Body.String())
			require.Equal(t, true, decodeJSONBody(t, retry)["risk_email_conversion"])
			n, err = client.PendingAuthSession.Query().Count(ctx)
			require.NoError(t, err)
			require.Equal(t, 1, n)

			const email = "real-risk@example.com"
			denied := riskOAuthPendingRequest(converted, `{"email":"real-risk@example.com","password":"password-fixture"}`, h.CreatePendingOAuthAccount)
			require.Equal(t, http.StatusBadRequest, denied.Code, denied.Body.String())
			require.Equal(t, "REGISTRATION_VERIFICATION_REQUIRED", decodeJSONBody(t, denied)["reason"])
			riskOAuthValidCode(cache, email)
			finished := riskOAuthPendingRequest(converted, `{"email":"real-risk@example.com","password":"password-fixture","verify_code":"123456"}`, h.CreatePendingOAuthAccount)
			require.Equal(t, http.StatusOK, finished.Code, finished.Body.String())
			require.Contains(t, finished.Body.String(), "access_token")
			user, err := client.User.Query().Only(ctx)
			require.NoError(t, err)
			require.Equal(t, email, user.Email)
			require.Equal(t, "trusted-username", user.Username)
			require.Equal(t, provider, user.SignupSource)
			require.Equal(t, 37, user.RpmLimit)
			identity, err := client.AuthIdentity.Query().Where(authidentity.ProviderTypeEQ(provider), authidentity.ProviderSubjectEQ("risk-subject")).Only(ctx)
			require.NoError(t, err)
			require.Equal(t, user.ID, identity.UserID)
			stored, err := client.PendingAuthSession.Get(ctx, session.ID)
			require.NoError(t, err)
			require.NotNil(t, stored.ConsumedAt)
		})
	}
}

func TestRiskVerifiedOAuthRegistrationKeepsOriginalFinalizer(t *testing.T) {
	for _, provider := range []string{"oidc", "github", "google"} {
		t.Run(provider, func(t *testing.T) {
			ctx := context.Background()
			cache := &oauthPendingFlowEmailCacheStub{verificationCodes: map[string]*service.VerificationCodeData{}}
			h, client := newOAuthPendingFlowTestHandlerWithDependencies(t, riskOAuthHandlerOptions(cache))
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/auth/oauth/"+provider+"/callback", nil)
			const email = "verified-real@example.com"
			var complete func(*gin.Context)
			if provider == "oidc" {
				c.Request.AddCookie(encodedCookie(oauthPendingBrowserCookieName, "oidc-risk-browser"))
				require.True(t, h.tryOIDCVerifiedEmailFastPath(c, "/auth/oidc/callback", "/dashboard", service.PendingAuthIdentityKey{ProviderType: "oidc", ProviderKey: "https://issuer.example", ProviderSubject: "risk-verified"}, email, "verified-user", map[string]any{"email_verified": true, "username": "verified-user"}))
				complete = h.CompleteOIDCOAuthRegistration
			} else {
				h.emailOAuthCallbackWithProfile(c, provider, config.EmailOAuthProviderConfig{FrontendRedirectURL: "/auth/oauth/callback"}, "/auth/oauth/callback", "/dashboard", &emailOAuthProfile{Subject: "risk-verified", Email: email, EmailVerified: true, Username: "verified-user"})
				if provider == "github" {
					complete = h.CompleteGitHubOAuthRegistration
				} else {
					complete = h.CompleteGoogleOAuthRegistration
				}
			}
			require.Equal(t, http.StatusFound, rec.Code)
			require.NotContains(t, rec.Header().Get("Location"), "access_token=")
			session, err := client.PendingAuthSession.Query().Only(ctx)
			require.NoError(t, err)
			require.Equal(t, email, session.ResolvedEmail)
			if provider == "oidc" {
				require.True(t, isVerifiedOIDCRegistrationContinuation(session))
				preview := riskOAuthPendingRequest(session, `{}`, h.ExchangePendingOAuthCompletion)
				require.Contains(t, preview.Body.String(), email)
				require.Contains(t, preview.Body.String(), "registration_verification_required")
				// Dedicated verified OIDC cannot send a code for another
				// address or select a different generic finalizer.
				send := riskOAuthPendingRequest(session, `{"email":"another@example.com"}`, h.SendPendingOAuthVerifyCode)
				require.Equal(t, http.StatusBadRequest, send.Code, send.Body.String())
			}
			noCode := riskOAuthPendingRequest(session, `{"password":"password-fixture"}`, complete)
			require.Equal(t, http.StatusBadRequest, noCode.Code, noCode.Body.String())
			require.Equal(t, "REGISTRATION_VERIFICATION_REQUIRED", decodeJSONBody(t, noCode)["reason"])
			n, err := client.User.Query().Count(ctx)
			require.NoError(t, err)
			require.Zero(t, n)
			riskOAuthValidCode(cache, email)
			finished := riskOAuthPendingRequest(session, `{"email":"another@example.com","password":"password-fixture","verify_code":"123456"}`, complete)
			require.Equal(t, http.StatusOK, finished.Code, finished.Body.String())
			require.Contains(t, finished.Body.String(), "access_token")
			user, err := client.User.Query().Only(ctx)
			require.NoError(t, err)
			require.Equal(t, email, user.Email)
			require.Equal(t, 37, user.RpmLimit)
			require.Equal(t, provider, user.SignupSource)
			identity, err := client.AuthIdentity.Query().Where(authidentity.ProviderTypeEQ(provider), authidentity.ProviderSubjectEQ("risk-verified")).Only(ctx)
			require.NoError(t, err)
			require.Equal(t, user.ID, identity.UserID)
			stored, err := client.PendingAuthSession.Get(ctx, session.ID)
			require.NoError(t, err)
			require.NotNil(t, stored.ConsumedAt)
		})
	}
}

func TestRiskLinuxDoFastPathUsesRealEmailContinuation(t *testing.T) {
	ctx := context.Background()
	cache := &oauthPendingFlowEmailCacheStub{verificationCodes: map[string]*service.VerificationCodeData{}}
	h, client := newOAuthPendingFlowTestHandlerWithDependencies(t, riskOAuthHandlerOptions(cache))
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/token":
			_, _ = w.Write([]byte(`{"access_token":"fixture","token_type":"Bearer","expires_in":3600}`))
		case "/userinfo":
			_, _ = w.Write([]byte(`{"id":"risk-fast-subject","username":"fast-user","name":"Fixture"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	configureLinuxDoOAuthTestHandler(h, config.LinuxDoConnectConfig{
		Enabled: true, ClientID: "fixture", ClientSecret: "fixture",
		AuthorizeURL: upstream.URL + "/authorize", TokenURL: upstream.URL + "/token", UserInfoURL: upstream.URL + "/userinfo",
		Scopes: "read", RedirectURL: "https://api.example.com/api/v1/auth/oauth/linuxdo/callback",
		FrontendRedirectURL: "/auth/linuxdo/callback", TokenAuthMethod: "client_secret_post", UsePKCE: true,
	})
	first := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(first)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/auth/oauth/linuxdo/callback?code=fixture&state=fixture-state", nil)
	for key, value := range map[string]string{
		linuxDoOAuthStateCookieName: "fixture-state", linuxDoOAuthRedirectCookie: "/dashboard",
		linuxDoOAuthVerifierCookie: "fixture-verifier", linuxDoOAuthIntentCookieName: oauthIntentLogin,
		oauthPendingBrowserCookieName: "risk-fast-browser",
	} {
		c.Request.AddCookie(encodedCookie(key, value))
	}
	h.LinuxDoOAuthCallback(c)
	require.Equal(t, http.StatusFound, first.Code)
	require.NotContains(t, first.Header().Get("Location"), "access_token=")
	n, err := client.User.Query().Count(ctx)
	require.NoError(t, err)
	require.Zero(t, n)
	session, err := client.PendingAuthSession.Query().Only(ctx)
	require.NoError(t, err)
	payload, _ := readCompletionResponse(session.LocalFlowState)
	require.Equal(t, "create_account_required", payload["step"])
	require.Equal(t, true, payload["risk_email_conversion"])
	require.Equal(t, true, payload["registration_verification_required"])
	require.Equal(t, "", session.ResolvedEmail)
	require.NotContains(t, payload, "adopt_display_name") // no earlier decision
	send := riskOAuthPendingRequest(session, `{"email":"actual-fast@example.com"}`, h.SendPendingOAuthVerifyCode)
	require.Equal(t, http.StatusBadRequest, send.Code, send.Body.String())
	require.Equal(t, "REGISTRATION_VERIFICATION_REQUIRED", decodeJSONBody(t, send)["reason"])
	riskOAuthValidCode(cache, "actual-fast@example.com")
	finished := riskOAuthPendingRequest(session, `{"email":"actual-fast@example.com","password":"password-fixture","verify_code":"123456"}`, h.CreatePendingOAuthAccount)
	require.Equal(t, http.StatusOK, finished.Code, finished.Body.String())
	require.Contains(t, finished.Body.String(), "access_token")
	user, err := client.User.Query().Only(ctx)
	require.NoError(t, err)
	require.Equal(t, "actual-fast@example.com", user.Email)
	require.Equal(t, "fast-user", user.Username)
	require.Equal(t, 37, user.RpmLimit)
	identity, err := client.AuthIdentity.Query().Where(authidentity.ProviderTypeEQ("linuxdo"), authidentity.ProviderSubjectEQ("risk-fast-subject")).Only(ctx)
	require.NoError(t, err)
	require.Equal(t, user.ID, identity.UserID)
}

func TestNewLinuxDoCaptchaContinuationLateRepeatConversionOnce(t *testing.T) {
	ctx := context.Background()
	cache := &oauthPendingFlowEmailCacheStub{verificationCodes: map[string]*service.VerificationCodeData{}}
	opts := riskOAuthHandlerOptions(cache)
	opts.settingValues[service.SettingKeyRegistrationOverseasEmailVerifyEnabled] = "false"
	opts.settingValues[service.SettingKeyRegistrationRepeatIPVerifyEnabled] = "true"
	opts.userRepoOptions.rejectRegistrationWithoutDualProof = true
	conversionWrites := 0
	opts.queryLog = func(args ...any) {
		query := strings.ToLower(fmt.Sprint(args...))
		if strings.Contains(query, "update ") && strings.Contains(query, "pending_auth_sessions") && strings.Contains(query, "local_flow_state") {
			conversionWrites++
		}
	}
	h, client := newOAuthPendingFlowTestHandlerWithDependencies(t, opts)
	session, err := client.PendingAuthSession.Create().
		SetSessionToken("linuxdo-new-captcha").SetIntent(oauthIntentLogin).
		SetProviderType("linuxdo").SetProviderKey("linuxdo").SetProviderSubject("new-captcha-subject").
		SetBrowserSessionKey("new-captcha-browser").
		SetResolvedEmail("new-captcha-subject" + service.LinuxDoConnectSyntheticEmailDomain).
		SetUpstreamIdentityClaims(map[string]any{"username": "trusted-new-name"}).
		SetLocalFlowState(map[string]any{oauthCompletionResponseKey: map[string]any{
			"step": oauthRegistrationCaptchaStep, "registration_captcha_kind": "linuxdo", "registration_verification_mode": "captcha",
		}}).
		SetExpiresAt(time.Now().UTC().Add(time.Minute)).Save(ctx)
	require.NoError(t, err)
	conversionWrites = 0
	converted := riskOAuthPendingRequest(session, `{"turnstile_token":"fixture","aff_code":"fixture-affiliate","invitation_code":"fixture-invitation"}`, h.CompleteLinuxDoOAuthRegistration)
	require.Equal(t, http.StatusOK, converted.Code, converted.Body.String())
	require.Equal(t, "both", decodeJSONBody(t, converted)["registration_verification_mode"])
	require.Equal(t, 1, conversionWrites)
	require.NotContains(t, converted.Body.String(), "access_token")
	stored, err := client.PendingAuthSession.Get(ctx, session.ID)
	require.NoError(t, err)
	require.Equal(t, "fixture-affiliate", pendingSessionStringValue(stored.LocalFlowState, "risk_conversion_aff_code"))
	require.Empty(t, stored.ResolvedEmail)
	again := riskOAuthPendingRequest(session, `{"invitation_code":"fixture-invitation"}`, h.CompleteLinuxDoOAuthRegistration)
	require.Equal(t, http.StatusOK, again.Code, again.Body.String())
	require.Equal(t, 1, conversionWrites)
	n, err := client.User.Query().Count(ctx)
	require.NoError(t, err)
	require.Zero(t, n)
}

func TestRiskUpgradeOfOldLinuxDoCaptchaContinuation(t *testing.T) {
	ctx := context.Background()
	cache := &oauthPendingFlowEmailCacheStub{verificationCodes: map[string]*service.VerificationCodeData{}}
	h, client := newOAuthPendingFlowTestHandlerWithDependencies(t, riskOAuthHandlerOptions(cache))
	session, err := client.PendingAuthSession.Create().
		SetSessionToken("linuxdo-old-captcha").
		SetIntent(oauthIntentLogin).
		SetProviderType("linuxdo").
		SetProviderKey("linuxdo").
		SetProviderSubject("old-captcha-subject").
		SetBrowserSessionKey("old-captcha-browser").
		SetResolvedEmail("old-captcha-subject" + service.LinuxDoConnectSyntheticEmailDomain).
		SetUpstreamIdentityClaims(map[string]any{"username": "trusted-old-name"}).
		SetLocalFlowState(map[string]any{
			oauthCompletionResponseKey: map[string]any{"step": oauthRegistrationCaptchaStep, "registration_captcha_kind": "linuxdo"},
		}).
		SetExpiresAt(time.Now().UTC().Add(time.Minute)).
		Save(ctx)
	require.NoError(t, err)
	converted := riskOAuthPendingRequest(session, `{}`, h.CompleteLinuxDoOAuthRegistration)
	require.Equal(t, http.StatusOK, converted.Code, converted.Body.String())
	require.Equal(t, true, decodeJSONBody(t, converted)["risk_email_conversion"])
	require.NotContains(t, converted.Body.String(), "access_token")
	stored, err := client.PendingAuthSession.Get(ctx, session.ID)
	require.NoError(t, err)
	require.False(t, isOAuthRegistrationCaptchaSession(stored))
	require.Equal(t, "", stored.ResolvedEmail)
	require.NoError(t, ensurePendingOAuthCompleteRegistrationSession(stored))
	require.Nil(t, stored.ConsumedAt)
	n, err := client.User.Query().Count(ctx)
	require.NoError(t, err)
	require.Zero(t, n)
}

func TestConvertedOAuthRegistrationDoesNotKeepRiskCaptchaWhenDisabled(t *testing.T) {
	ctx := context.Background()
	cache := &oauthPendingFlowEmailCacheStub{verificationCodes: map[string]*service.VerificationCodeData{}}
	opts := riskOAuthHandlerOptions(cache)
	opts.settingValues[service.SettingKeyRegistrationOverseasVerifyEnabled] = "false"
	opts.settingValues[service.SettingKeyRegistrationOverseasEmailVerifyEnabled] = "false"
	opts.turnstileVerifier = nil // disabled risk must not require this service.
	h, client := newOAuthPendingFlowTestHandlerWithDependencies(t, opts)
	session, err := client.PendingAuthSession.Create().
		SetSessionToken("converted-risk-disabled").
		SetIntent(oauthIntentLogin).
		SetProviderType("linuxdo").
		SetProviderKey("linuxdo").
		SetProviderSubject("converted-risk-disabled").
		SetBrowserSessionKey("risk-disabled-browser").
		SetUpstreamIdentityClaims(map[string]any{"username": "converted-user"}).
		SetLocalFlowState(map[string]any{
			oauthCompletionResponseKey: map[string]any{
				"step": "create_account_required", "risk_email_conversion": true, "registration_verification_required": true,
			},
		}).
		SetExpiresAt(time.Now().UTC().Add(time.Minute)).
		Save(ctx)
	require.NoError(t, err)
	// A real local email code remains necessary for the original email
	// completion mode, but its old code does not need a human-verification bit.
	const email = "converted-risk-disabled@example.com"
	riskOAuthValidCode(cache, email)
	cache.verificationCodes[email].RegistrationHumanVerified = false
	finished := riskOAuthPendingRequest(session, `{"email":"converted-risk-disabled@example.com","password":"password-fixture","verify_code":"123456"}`, h.CreatePendingOAuthAccount)
	require.Equal(t, http.StatusOK, finished.Code, finished.Body.String())
	require.Contains(t, finished.Body.String(), "access_token")
	user, err := client.User.Query().Only(ctx)
	require.NoError(t, err)
	require.Equal(t, email, user.Email)
	require.Equal(t, "converted-user", user.Username)
	require.Equal(t, 37, user.RpmLimit)
}

// Observes the existing cache calls without performing a real email delivery.
type riskOAuthRecordingCache struct {
	*oauthPendingFlowEmailCacheStub
	gets int
	sets int
}

func (s *riskOAuthRecordingCache) GetVerificationCode(ctx context.Context, email string) (*service.VerificationCodeData, error) {
	s.gets++
	return s.oauthPendingFlowEmailCacheStub.GetVerificationCode(ctx, email)
}

func (s *riskOAuthRecordingCache) SetVerificationCode(ctx context.Context, email string, data *service.VerificationCodeData, ttl time.Duration) error {
	s.sets++
	return s.oauthPendingFlowEmailCacheStub.SetVerificationCode(ctx, email, data, ttl)
}

func TestPendingRiskSendExistingEmailPreservesOriginalSessionPermissions(t *testing.T) {
	for _, provider := range []string{"oidc", "github", "google"} {
		t.Run(provider, func(t *testing.T) {
			ctx := context.Background()
			cache := &riskOAuthRecordingCache{oauthPendingFlowEmailCacheStub: &oauthPendingFlowEmailCacheStub{verificationCodes: map[string]*service.VerificationCodeData{}}}
			verifier := &registrationCaptchaFixtureVerifier{success: true}
			opts := riskOAuthHandlerOptions(cache.oauthPendingFlowEmailCacheStub)
			opts.turnstileVerifier = verifier
			opts.emailCache = cache
			h, client := newOAuthPendingFlowTestHandlerWithDependencies(t, opts)
			const email = "registered-during-pending@example.com"
			// The address became occupied between the OAuth callback and
			// the pending verification request.
			account, err := client.User.Create().
				SetEmail(email).
				SetUsername("existing-user").
				SetPasswordHash("fixture-hash").
				SetRole(service.RoleUser).
				SetStatus(service.StatusActive).
				Save(ctx)
			require.NoError(t, err)

			completion := map[string]any{"step": oauthPendingChoiceStep, "registration_verification_required": true}
			providerKey, resolvedEmail := provider, "initial-verified@example.com"
			if provider == "oidc" {
				completion["step"] = oauthRegistrationCaptchaStep
				completion["registration_captcha_kind"] = "oidc_verified"
				providerKey, resolvedEmail = "https://issuer.example", email
			}
			session, err := client.PendingAuthSession.Create().
				SetSessionToken("risk-occupied-email-session").
				SetIntent(oauthIntentLogin).
				SetProviderType(provider).
				SetProviderKey(providerKey).
				SetProviderSubject("risk-occupied-email-subject").
				SetBrowserSessionKey("risk-occupied-email-browser").
				SetResolvedEmail(resolvedEmail).
				SetUpstreamIdentityClaims(map[string]any{"email_verified": true, "username": "verified-user"}).
				SetLocalFlowState(map[string]any{oauthCompletionResponseKey: completion}).
				SetExpiresAt(time.Now().UTC().Add(time.Minute)).
				Save(ctx)
			require.NoError(t, err)

			rec := riskOAuthPendingRequest(session, `{"email":"registered-during-pending@example.com","turnstile_token":"fixture-proof"}`, h.SendPendingOAuthVerifyCode)
			require.NotContains(t, rec.Body.String(), "access_token")
			payload := decodeJSONBody(t, rec)
			stored, err := client.PendingAuthSession.Get(ctx, session.ID)
			require.NoError(t, err)
			require.Nil(t, stored.ConsumedAt)
			if provider == "oidc" {
				require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
				require.Equal(t, "OAUTH_REGISTRATION_CHANGED", payload["reason"])
				require.Equal(t, session.LocalFlowState, stored.LocalFlowState)
				require.Nil(t, stored.TargetUserID)
			} else {
				// Ordinary verified-email choice sessions historically allow
				// selecting a different recipient and binding that account.
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				require.Equal(t, "pending_session", payload["auth_result"])
				require.Equal(t, oauthPendingChoiceStep, payload["step"])
				require.NotNil(t, stored.TargetUserID)
				require.Equal(t, account.ID, *stored.TargetUserID)
				require.Equal(t, email, stored.ResolvedEmail)
			}
			require.Zero(t, verifier.calls)
			require.Zero(t, cache.gets)
			require.Zero(t, cache.sets)
		})
	}
}

func TestPendingVerifyCodeLegacyCaptchaRejectsBeforeSessionReadAndReusesProof(t *testing.T) {
	ctx := context.Background()
	cache := &riskOAuthRecordingCache{oauthPendingFlowEmailCacheStub: &oauthPendingFlowEmailCacheStub{verificationCodes: map[string]*service.VerificationCodeData{}}}
	verifier := &registrationCaptchaFixtureVerifier{success: false}
	opts := riskOAuthHandlerOptions(cache.oauthPendingFlowEmailCacheStub)
	delete(opts.settingValues, service.SettingKeyCaptchaScenePolicy)
	opts.settingValues[service.SettingKeyTurnstileEnabled] = "true"
	opts.turnstileVerifier = verifier
	opts.emailCache = cache
	h, client := newOAuthPendingFlowTestHandlerWithDependencies(t, opts)

	session, err := client.PendingAuthSession.Create().
		SetSessionToken("risk-legacy-captcha-order-session").
		SetIntent(oauthIntentLogin).
		SetProviderType("linuxdo").
		SetProviderKey("linuxdo").
		SetProviderSubject("risk-legacy-captcha-order").
		SetBrowserSessionKey("risk-legacy-captcha-order-browser").
		SetLocalFlowState(map[string]any{oauthCompletionResponseKey: map[string]any{"step": "create_account_required"}}).
		SetExpiresAt(time.Now().UTC().Add(time.Minute)).
		Save(ctx)
	require.NoError(t, err)

	var sessionReads, userReads int
	countQueries := func(count *int) dbent.Interceptor {
		return dbent.InterceptFunc(func(next dbent.Querier) dbent.Querier {
			return dbent.QuerierFunc(func(ctx context.Context, query dbent.Query) (dbent.Value, error) {
				*count = *count + 1
				return next.Query(ctx, query)
			})
		})
	}
	client.PendingAuthSession.Intercept(countQueries(&sessionReads))
	client.User.Intercept(countQueries(&userReads))

	const address = "legacy-captcha-recipient@example.com"
	const body = `{"email":"legacy-captcha-recipient@example.com","turnstile_token":"fixture-proof"}`
	denied := riskOAuthPendingRequest(session, body, h.SendPendingOAuthVerifyCode)
	require.Equal(t, http.StatusBadRequest, denied.Code, denied.Body.String())
	require.Equal(t, "TURNSTILE_VERIFICATION_FAILED", decodeJSONBody(t, denied)["reason"])
	require.Equal(t, 1, verifier.calls)
	require.Zero(t, sessionReads)
	require.Zero(t, userReads)
	require.Zero(t, cache.gets)
	require.Zero(t, cache.sets)

	// A successful legacy verification now reaches the original mail path.
	// Its existing cooldown stops the request before any SMTP call. The
	// overseas risk rule must reuse the same provider success, not repeat it.
	verifier.success = true
	riskOAuthValidCode(cache.oauthPendingFlowEmailCacheStub, address)
	retry := riskOAuthPendingRequest(session, body, h.SendPendingOAuthVerifyCode)
	require.Equal(t, http.StatusTooManyRequests, retry.Code, retry.Body.String())
	require.Equal(t, "VERIFY_CODE_TOO_FREQUENT", decodeJSONBody(t, retry)["reason"])
	require.Equal(t, 2, verifier.calls)
	require.Equal(t, 1, sessionReads)
	require.Positive(t, userReads)
	require.Equal(t, 1, cache.gets)
	require.Zero(t, cache.sets)
}
