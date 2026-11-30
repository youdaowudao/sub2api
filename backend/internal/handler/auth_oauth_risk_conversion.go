package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/pendingauthsession"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func isVerifiedOIDCRegistrationContinuation(session *dbent.PendingAuthSession) bool {
	if !isOAuthRegistrationCaptchaSession(session) || session.ProviderType != "oidc" || session.Intent != oauthIntentLogin ||
		session.TargetUserID != nil || strings.TrimSpace(session.ProviderSubject) == "" ||
		strings.TrimSpace(session.ProviderKey) == "" || strings.TrimSpace(session.ResolvedEmail) == "" {
		return false
	}
	payload, _ := readCompletionResponse(session.LocalFlowState)
	verified, _ := session.UpstreamIdentityClaims["email_verified"].(bool)
	return verified && pendingSessionStringValue(payload, "registration_captcha_kind") == "oidc_verified"
}

func isSyntheticOAuthRegistrationEmail(email string) bool {
	normalized := strings.ToLower(strings.TrimSpace(email))
	return strings.HasSuffix(normalized, service.LinuxDoConnectSyntheticEmailDomain) ||
		strings.HasSuffix(normalized, service.OIDCConnectSyntheticEmailDomain) ||
		strings.HasSuffix(normalized, service.WeChatConnectSyntheticEmailDomain) ||
		strings.HasSuffix(normalized, service.DingTalkConnectSyntheticEmailDomain)
}

// convertPendingRiskEmailRegistration is only called when the original direct
// account-creation service requires risk verification and has not created a
// user. It changes the trusted pending session into the original real-email
// completion mode without another session lookup or issuing credentials.
func convertPendingRiskEmailRegistration(ctx context.Context, client *dbent.Client, session *dbent.PendingAuthSession, provider, invitation, affiliate, username string, decisions ...*dbent.IdentityAdoptionDecision) (*dbent.PendingAuthSession, error) {
	if client == nil || session == nil || session.Intent != oauthIntentLogin || session.TargetUserID != nil ||
		session.ProviderType != provider || strings.TrimSpace(session.ProviderKey) == "" ||
		strings.TrimSpace(session.ProviderSubject) == "" || strings.TrimSpace(session.BrowserSessionKey) == "" {
		return nil, invalidOAuthRegistrationCaptchaSession()
	}
	switch provider {
	case "linuxdo", "oidc", "wechat", "dingtalk":
	default:
		return nil, invalidOAuthRegistrationCaptchaSession()
	}
	if isOAuthRegistrationCaptchaSession(session) {
		payload, _ := readCompletionResponse(session.LocalFlowState)
		if provider != "linuxdo" || pendingSessionStringValue(payload, "registration_captcha_kind") != "linuxdo" {
			return nil, invalidOAuthRegistrationCaptchaSession()
		}
	}
	payload, _ := readCompletionResponse(session.LocalFlowState)
	if converted, _ := payload["risk_email_conversion"].(bool); converted {
		return session, nil
	}

	email := strings.TrimSpace(session.ResolvedEmail)
	if email == "" || isSyntheticOAuthRegistrationEmail(email) {
		email = pendingSessionStringValue(payload, "compat_email")
	}
	if email == "" || isSyntheticOAuthRegistrationEmail(email) {
		email = pendingSessionStringValue(session.UpstreamIdentityClaims, "email")
	}
	if isSyntheticOAuthRegistrationEmail(email) {
		email = ""
	}
	completion := mergePendingCompletionResponse(session, map[string]any{
		"step":                               "create_account_required",
		"error":                              nil,
		"registration_captcha_kind":          nil,
		"registration_verification_required": true,
		"risk_email_conversion":              true,
		"adoption_required":                  true,
		"create_account_allowed":             true,
		"force_email_on_signup":              true,
		"email_binding_required":             true,
		"existing_account_bindable":          false,
		"choice_reason":                      "force_email_on_signup",
		"email":                              nil,
		"resolved_email":                     nil,
	})
	if email != "" {
		completion["email"] = email
		completion["resolved_email"] = email
	}
	if len(decisions) != 0 && decisions[0] != nil {
		completion["adopt_display_name"] = decisions[0].AdoptDisplayName
		completion["adopt_avatar"] = decisions[0].AdoptAvatar
	}
	state := clonePendingMap(session.LocalFlowState)
	state[oauthCompletionResponseKey] = completion
	if username = strings.TrimSpace(username); username != "" {
		state["risk_conversion_username"] = username
	}
	if invitation = strings.TrimSpace(invitation); invitation != "" {
		state["risk_conversion_invitation_code"] = invitation
	}
	if affiliate = strings.TrimSpace(affiliate); affiliate != "" {
		state["risk_conversion_aff_code"] = affiliate
	}

	oldState, err := json.Marshal(session.LocalFlowState)
	if err != nil {
		return nil, infraerrors.InternalServer("PENDING_AUTH_SESSION_UPDATE_FAILED", "failed to update pending oauth session").WithCause(err)
	}
	now := time.Now().UTC()
	n, err := client.PendingAuthSession.Update().Where(
		pendingauthsession.IDEQ(session.ID),
		pendingauthsession.BrowserSessionKeyEQ(session.BrowserSessionKey),
		pendingauthsession.IntentEQ(session.Intent),
		pendingauthsession.ProviderTypeEQ(session.ProviderType),
		pendingauthsession.ProviderKeyEQ(session.ProviderKey),
		pendingauthsession.ProviderSubjectEQ(session.ProviderSubject),
		pendingauthsession.ResolvedEmailEQ(session.ResolvedEmail),
		pendingauthsession.TargetUserIDIsNil(),
		pendingauthsession.ConsumedAtIsNil(),
		pendingauthsession.ExpiresAtGTE(now),
		pendingauthsession.Or(pendingauthsession.CompletionCodeExpiresAtIsNil(), pendingauthsession.CompletionCodeExpiresAtGTE(now)),
		func(s *entsql.Selector) {
			column := s.C(pendingauthsession.FieldLocalFlowState)
			s.Where(entsql.P(func(b *entsql.Builder) {
				// PostgreSQL compares JSONB values rather than serialized key
				// order. SQLite test fixtures store canonical JSON as bytes.
				if s.Dialect() == dialect.SQLite {
					b.WriteString("CAST(").Ident(column).WriteString(" AS TEXT)").WriteOp(entsql.OpEQ).Arg(string(oldState))
					return
				}
				b.Ident(column).WriteOp(entsql.OpEQ).WriteString("CAST(").Arg(string(oldState)).WriteString(" AS JSONB)")
			}))
		},
	).SetLocalFlowState(state).SetResolvedEmail(email).Save(ctx)
	if err != nil {
		return nil, infraerrors.InternalServer("PENDING_AUTH_SESSION_UPDATE_FAILED", "failed to update pending oauth session").WithCause(err)
	}
	if n != 1 {
		return nil, infraerrors.Conflict("PENDING_AUTH_SESSION_INVALID", "注册会话已经变更，请重新通过原第三方登录继续。")
	}
	next := *session
	next.LocalFlowState = state
	next.ResolvedEmail = email
	return &next, nil
}

func (h *AuthHandler) respondRiskEmailConversion(c *gin.Context, session *dbent.PendingAuthSession, provider, invitation, affiliate, username string, decisions ...*dbent.IdentityAdoptionDecision) {
	next, err := convertPendingRiskEmailRegistration(c.Request.Context(), h.entClient(), session, provider, invitation, affiliate, username, decisions...)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.JSON(http.StatusOK, buildPendingOAuthSessionStatusPayload(next))
}
