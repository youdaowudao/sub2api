//go:build !red_old

package handler

// The registration-scene feature is not a historical video RED target.
// Keep these new-feature tests in the regular suite, not the old-code overlay.
import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	dbuser "github.com/Wei-Shaw/sub2api/ent/user"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRegistrationCaptchaPendingOnlyDedicatedCompletion(t *testing.T) {
	session := &dbent.PendingAuthSession{Intent: oauthIntentLogin, ProviderType: "linuxdo", LocalFlowState: map[string]any{oauthCompletionResponseKey: map[string]any{"step": oauthRegistrationCaptchaStep, "registration_captcha_kind": "linuxdo"}}}
	require.True(t, isOAuthRegistrationCaptchaSession(session))
	require.Error(t, ensurePendingOAuthCompleteRegistrationSession(session))
	payload, _ := readCompletionResponse(session.LocalFlowState)
	require.False(t, pendingOAuthCompletionCanIssueTokenPair(session, payload))
}

// The original fast paths are exercised against local provider/identity fixtures.
// The verification service is a deterministic fake; no external provider runs.
type registrationCaptchaFixtureVerifier struct {
	calls   int
	success bool
}

func (v *registrationCaptchaFixtureVerifier) VerifyToken(context.Context, string, string, string) (*service.TurnstileVerifyResponse, error) {
	v.calls++
	return &service.TurnstileVerifyResponse{Success: v.success}, nil
}

func TestOAuthRegistrationCaptchaCompletion(t *testing.T) {
	for _, entry := range []struct {
		provider string
		riskOnly bool
	}{
		{"linuxdo", false}, {"oidc", false}, {"linuxdo", true}, {"oidc", true},
	} {
		provider := entry.provider
		name := provider
		if entry.riskOnly {
			name += "_overseas"
		}
		t.Run(name, func(t *testing.T) {
			verifier := &registrationCaptchaFixtureVerifier{}
			settings := map[string]string{
				service.SettingKeyCaptchaScenePolicy: `{"provider":"turnstile","register":true,"login":false,"forgot_password":false}`,
				service.SettingKeyTurnstileSiteKey:   "fixture-site", service.SettingKeyTurnstileSecretKey: "fixture-secret",
			}
			if entry.riskOnly {
				settings[service.SettingKeyCaptchaScenePolicy] = `{"provider":"turnstile","register":false,"login":false,"forgot_password":false}`
				settings[service.SettingKeyRegistrationOverseasVerifyEnabled] = "true"
				settings[service.SettingKeyRegistrationOverseasEmailVerifyEnabled] = "false"
				settings[service.SettingKeyRegistrationRepeatIPVerifyEnabled] = "false"
			}
			opts := oauthPendingFlowTestHandlerOptions{turnstileVerifier: verifier, settingValues: settings}
			var affiliateRepo *oauthEmailAffiliateRepoStub
			if entry.riskOnly && provider == "linuxdo" {
				settings[service.SettingKeyAffiliateEnabled] = "true"
				affiliateRepo = newOAuthEmailAffiliateRepoStub(map[string]int64{"AFF123": 1001})
				opts.affiliateFactory = func(_ *dbent.Client, settingSvc *service.SettingService) *service.AffiliateService {
					return service.NewAffiliateService(affiliateRepo, settingSvc, nil, nil)
				}
			}
			h, client := newOAuthPendingFlowTestHandlerWithDependencies(t, opts)
			ctx := context.Background()
			const browser = "fixture-registration-browser"
			first := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(first)
			req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/oauth/"+provider+"/callback", nil)
			req.AddCookie(encodedCookie(oauthPendingBrowserCookieName, browser))
			var email string
			if provider == "linuxdo" {
				upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					if r.URL.Path == "/token" {
						_, _ = w.Write([]byte(`{"access_token":"fixture","token_type":"Bearer","expires_in":3600}`))
						return
					}
					if r.URL.Path == "/userinfo" {
						_, _ = w.Write([]byte(`{"id":"registration-fixture","username":"fixture_user","name":"Fixture"}`))
						return
					}
					http.NotFound(w, r)
				}))
				defer upstream.Close()
				configureLinuxDoOAuthTestHandler(h, config.LinuxDoConnectConfig{Enabled: true, ClientID: "fixture", ClientSecret: "fixture", AuthorizeURL: upstream.URL + "/authorize", TokenURL: upstream.URL + "/token", UserInfoURL: upstream.URL + "/userinfo", Scopes: "read", RedirectURL: "https://api.example.com/api/v1/auth/oauth/linuxdo/callback", FrontendRedirectURL: "/auth/linuxdo/callback", TokenAuthMethod: "client_secret_post", UsePKCE: true})
				req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/oauth/linuxdo/callback?code=fixture&state=state-fixture", nil)
				for key, value := range map[string]string{linuxDoOAuthStateCookieName: "state-fixture", linuxDoOAuthRedirectCookie: "/dashboard", linuxDoOAuthVerifierCookie: "fixture-verifier", linuxDoOAuthIntentCookieName: oauthIntentLogin, oauthPendingBrowserCookieName: browser} {
					req.AddCookie(encodedCookie(key, value))
				}
				c.Request = req
				h.LinuxDoOAuthCallback(c)
				email = "linuxdo-registration-fixture@linuxdo-connect.invalid"
			} else {
				c.Request = req
				email = "registration-fixture@example.com"
				require.True(t, h.tryOIDCVerifiedEmailFastPath(c, "/auth/oidc/callback", "/dashboard", service.PendingAuthIdentityKey{ProviderType: "oidc", ProviderKey: "https://issuer.example.com", ProviderSubject: "registration-fixture"}, email, "fixture_user", map[string]any{"email_verified": true, "username": "fixture_user"}))
			}
			require.Equal(t, http.StatusFound, first.Code)
			require.NotContains(t, first.Header().Get("Location"), "access_token=")
			require.Zero(t, verifier.calls)
			n, err := client.User.Query().Count(ctx)
			require.NoError(t, err)
			require.Zero(t, n)
			session, err := client.PendingAuthSession.Query().Only(ctx)
			require.NoError(t, err)
			require.True(t, isOAuthRegistrationCaptchaSession(session))
			request := func(body string, handler func(*gin.Context)) *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				ginCtx, _ := gin.CreateTestContext(rec)
				req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/oauth/"+provider+"/complete-registration", strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				req.AddCookie(encodedCookie(oauthPendingSessionCookieName, session.SessionToken))
				req.AddCookie(encodedCookie(oauthPendingBrowserCookieName, browser))
				ginCtx.Request = req
				handler(ginCtx)
				return rec
			}
			preview := request(`{}`, h.ExchangePendingOAuthCompletion)
			require.Equal(t, http.StatusOK, preview.Code)
			require.Contains(t, preview.Body.String(), oauthRegistrationCaptchaStep)
			if entry.riskOnly {
				require.Contains(t, preview.Body.String(), `"registration_verification_mode":"captcha"`)
				require.NotContains(t, preview.Body.String(), `"registration_verification_required":true`)
			}
			require.NotContains(t, preview.Body.String(), `"access_token"`)
			require.Zero(t, verifier.calls)
			complete := h.CompleteOIDCOAuthRegistration
			if provider == "linuxdo" {
				complete = h.CompleteLinuxDoOAuthRegistration
			}
			verifier.success = true
			body := `{"turnstile_token":"fixture-proof"}`
			if affiliateRepo != nil {
				body = `{"turnstile_token":"fixture-proof","aff_code":"AFF123"}`
			}
			finished := request(body, complete)
			require.Equal(t, http.StatusOK, finished.Code)
			require.Contains(t, finished.Body.String(), `"access_token"`)
			require.Equal(t, 1, verifier.calls)
			user, err := client.User.Query().Where(dbuser.EmailEQ(email)).Only(ctx)
			require.NoError(t, err)
			require.Equal(t, provider, user.SignupSource)
			if affiliateRepo != nil {
				require.Equal(t, []oauthEmailAffiliateBindCall{{userID: user.ID, inviterID: 1001}}, affiliateRepo.bindCalls)
			}
			stored, err := client.PendingAuthSession.Get(ctx, session.ID)
			require.NoError(t, err)
			require.NotNil(t, stored.ConsumedAt)
			// The same account can log in normally with registration-only policy.
			if provider == "linuxdo" {
				_, _, err = h.authService.LoginOrRegisterOAuthWithTokenPairAndPromoCode(ctx, email, "fixture_user", "", "", "", provider)
			} else {
				_, _, err = h.authService.LoginOrRegisterVerifiedEmailOAuthWithSignupCodes(ctx, service.EmailOAuthIdentityInput{ProviderType: "oidc", ProviderKey: "https://issuer.example.com", ProviderSubject: "registration-fixture", Email: email, EmailVerified: true}, "", "", "")
			}
			require.NoError(t, err)
			require.Equal(t, 1, verifier.calls)
		})
	}
}
