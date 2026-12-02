package handler

import (
	"errors"
	"log/slog"
	"strings"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const oauthRegistrationCaptchaStep = "registration_captcha_required"

type OAuthRegistrationCaptchaProof struct {
	TurnstileToken        string `json:"turnstile_token"`
	TencentCaptchaTicket  string `json:"tencent_captcha_ticket"`
	TencentCaptchaRandstr string `json:"tencent_captcha_randstr"`
	VerifyCode            string `json:"verify_code,omitempty"`
}

func (p OAuthRegistrationCaptchaProof) registrationCaptcha(c *gin.Context) service.OAuthRegistrationCaptcha {
	return service.OAuthRegistrationCaptcha{Proof: captchaProof(p.TurnstileToken, p.TencentCaptchaTicket, p.TencentCaptchaRandstr), RemoteIP: ip.GetClientIP(c), EmailCode: strings.TrimSpace(p.VerifyCode)}
}
func isOAuthRegistrationCaptchaSession(session *dbent.PendingAuthSession) bool {
	if session == nil {
		return false
	}
	payload, _ := readCompletionResponse(session.LocalFlowState)
	return pendingSessionStringValue(payload, "step") == oauthRegistrationCaptchaStep
}
func invalidOAuthRegistrationCaptchaSession() error {
	return infraerrors.BadRequest("PENDING_AUTH_SESSION_INVALID", "请从原第三方注册验证流程继续")
}

// setRegistrationVerificationMode updates display hints only. Older dual-mode
// sessions and clients retain the original boolean.
func setRegistrationVerificationMode(payload map[string]any, mode string) {
	if mode == "" {
		return
	}
	payload["registration_verification_mode"] = mode
	if mode == "both" {
		payload["registration_verification_required"] = true
	} else {
		delete(payload, "registration_verification_required")
	}
}

func (h *AuthHandler) createOAuthRegistrationCaptchaPending(c *gin.Context, identity service.PendingAuthIdentityKey, email, redirect, browserKey, kind string, claims map[string]any, riskMode ...string) error {
	payload := map[string]any{"step": oauthRegistrationCaptchaStep, "registration_captcha_kind": kind, "redirect": redirect}
	if len(riskMode) != 0 {
		setRegistrationVerificationMode(payload, riskMode[0])
	}
	return h.createOAuthPendingSession(c, oauthPendingSessionPayload{Intent: oauthIntentLogin, Identity: identity, ResolvedEmail: email, RedirectTo: redirect, BrowserSessionKey: browserKey, UpstreamIdentityClaims: claims, CompletionResponse: payload})
}
func (h *AuthHandler) completeOAuthRegistrationCaptchaPending(c *gin.Context, pendingSvc *service.AuthPendingIdentityService, session *dbent.PendingAuthSession, browserKey, provider, invitation, affiliate string, proof OAuthRegistrationCaptchaProof) {
	payload, _ := readCompletionResponse(session.LocalFlowState)
	kind := pendingSessionStringValue(payload, "registration_captcha_kind")
	if !isOAuthRegistrationCaptchaSession(session) || session.Intent != oauthIntentLogin || session.TargetUserID != nil || session.ProviderType != provider || strings.TrimSpace(session.ResolvedEmail) == "" || strings.TrimSpace(session.ProviderSubject) == "" || pendingSvc == nil || ((provider != "linuxdo" || kind != "linuxdo") && (provider != "oidc" || kind != "oidc_verified")) {
		response.ErrorFrom(c, invalidOAuthRegistrationCaptchaSession())
		return
	}
	ctx := h.registrationContext(c)
	input := proof.registrationCaptcha(c)
	input.Continuation = true
	client := h.entClient()
	if client == nil {
		response.ErrorFrom(c, infraerrors.ServiceUnavailable("PENDING_AUTH_NOT_READY", "pending auth service is not ready"))
		return
	}
	var pair *service.TokenPair
	var user *service.User
	var err error
	if kind == "linuxdo" {
		// Only the newly introduced overseas captcha continuation uses the existing
		// registration affiliate input; retain the old dedicated-flow behavior otherwise.
		if pendingSessionStringValue(payload, "registration_verification_mode") != "captcha" {
			affiliate = ""
		}
		if err = ensurePendingOAuthRegistrationIdentityAvailable(ctx, client, session); err != nil {
			respondPendingOAuthBindingApplyError(c, err)
			return
		}
		username := pendingSessionStringValue(session.UpstreamIdentityClaims, "username")
		if username == "" {
			response.ErrorFrom(c, invalidOAuthRegistrationCaptchaSession())
			return
		}
		pair, user, err = h.authService.LoginOrRegisterOAuthWithTokenPairAndPromoCode(ctx, session.ResolvedEmail, username, invitation, affiliate, pendingOAuthPromoCode(session), "linuxdo", input)
		if err == nil && user != nil {
			err = applyPendingOAuthBinding(ctx, client, h.authService, h.userService, session, nil, &user.ID, true, false)
			if err != nil {
				respondOAuthRegistrationResumeRequired(c, err, "identity_binding")
				return
			}
			h.authService.RecordSuccessfulLogin(ctx, user.ID)
		}
	} else {
		// This is the previously verified upstream email, not browser-supplied data.
		verified, _ := session.UpstreamIdentityClaims["email_verified"].(bool)
		if !verified {
			response.ErrorFrom(c, invalidOAuthRegistrationCaptchaSession())
			return
		}
		pair, user, err = h.authService.LoginOrRegisterVerifiedEmailOAuthWithSignupCodes(ctx, service.EmailOAuthIdentityInput{ProviderType: session.ProviderType, ProviderKey: session.ProviderKey, ProviderSubject: session.ProviderSubject, Email: session.ResolvedEmail, EmailVerified: true, Username: pendingSessionStringValue(session.UpstreamIdentityClaims, "username"), DisplayName: pendingSessionStringValue(session.UpstreamIdentityClaims, "suggested_display_name"), AvatarURL: pendingSessionStringValue(session.UpstreamIdentityClaims, "suggested_avatar_url"), UpstreamMetadata: session.UpstreamIdentityClaims}, invitation, "", pendingOAuthPromoCode(session), input)
	}
	if err != nil {
		if mode := service.RegistrationVerificationMode(err); kind == "linuxdo" && user == nil && (mode == "both" || mode == "email") {
			h.respondRiskEmailConversion(c, session, provider, invitation, affiliate, pendingSessionStringValue(session.UpstreamIdentityClaims, "username"), mode)
			return
		}
		if user != nil {
			respondOAuthRegistrationResumeRequired(c, err, "account_completion")
			return
		}
		response.ErrorFrom(c, err)
		return
	}
	if user == nil || pair == nil {
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return
	}
	if err = pendingSvc.ConsumeLoadedRegistrationSession(ctx, session, browserKey); err != nil {
		respondOAuthRegistrationResumeRequired(c, err, "session_completion")
		return
	}
	secure := isRequestHTTPS(c)
	clearOAuthPendingSessionCookie(c, secure)
	clearOAuthPendingBrowserCookie(c, secure)
	writeOAuthTokenPairResponse(c, pair, user.ID)
}

func respondOAuthRegistrationResumeRequired(c *gin.Context, err error, stage string) {
	slog.Warn("OAuth registration created account but did not finish login", "stage", stage, "reason", infraerrors.Reason(err))
	response.ErrorFrom(c, infraerrors.Conflict("OAUTH_REGISTRATION_RESUME_REQUIRED", "账号已创建，但登录尚未完成，请重新通过原第三方登录确认。"))
}
