package handler

import (
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type enterpriseTransferInput struct {
	Email                 bool                               `json:"email"`
	TotpCode              string                             `json:"totp_code"`
	NewPassword           string                             `json:"new_password"`
	TurnstileToken        string                             `json:"turnstile_token"`
	TencentCaptchaTicket  string                             `json:"tencent_captcha_ticket"`
	TencentCaptchaRandstr string                             `json:"tencent_captcha_randstr"`
	Invitation            string                             `json:"invitation" binding:"required"`
	SiteInvitation        string                             `json:"site_invitation"`
	Confirmed             *service.EnterpriseTransferPreview `json:"confirmed"`
	Token                 string                             `json:"temp_token"`
	Code                  string                             `json:"code"`
	Confirm               bool                               `json:"confirm"`
}

// The ordinary route always uses the authenticated account. Only the admin
// route has an explicit target. Neither issues a session for the new member.
func (h *AuthHandler) EnterpriseTransfer(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		response.ErrorFrom(c, service.ErrEnterpriseForbidden)
		return
	}
	id := subject.UserID
	admin := c.Param("id") != ""
	if admin {
		role, _ := middleware.GetUserRoleFromContext(c)
		target, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil || target < 1 || role != service.RoleAdmin {
			response.ErrorFrom(c, service.ErrEnterpriseForbidden)
			return
		}
		id = target
	} else if subject.EnterpriseID != 0 {
		response.ErrorFrom(c, service.ErrEnterpriseForbidden)
		return
	}

	var input enterpriseTransferInput
	if c.ShouldBindJSON(&input) != nil {
		response.ErrorFrom(c, service.ErrEnterpriseInvitation)
		return
	}
	ctx := c.Request.Context()
	account, err := h.authService.EnterpriseTransferAccount(ctx, id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if c.Request.Method == http.MethodPost && input.Confirmed == nil {
		preview, err := h.authService.PreviewEnterpriseTransfer(ctx, id, input.Invitation)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		response.Success(c, preview)
		return
	}
	if input.Confirmed == nil || !input.Confirm {
		response.ErrorFrom(c, service.ErrEnterpriseTransferChanged)
		return
	}
	proof := service.EnterpriseTransferAuthorization{Admin: admin}
	if admin {
		if c.Request.Method != http.MethodPut {
			response.ErrorFrom(c, service.ErrEnterpriseForbidden)
			return
		}
		if !middleware.EnforceStepUp(c, h.totpService, h.userService, h.settingSvc) {
			return
		}
	} else {
		if h.totpService == nil {
			response.ErrorFrom(c, service.ErrServiceUnavailable)
			return
		}
		purpose := service.EnterpriseTransferPurpose(input.Invitation)
		if c.Request.Method == http.MethodPost {
			preview, err := h.authService.PreviewEnterpriseTransfer(ctx, id, input.Invitation)
			if err == nil {
				err = preview.Check(*input.Confirmed)
			}
			if err != nil {
				response.ErrorFrom(c, err)
				return
			}
			requireTotp := account.TotpEnabled && h.settingSvc.IsTotpEnabled(ctx)
			email := !requireTotp || input.Email
			token, err := h.totpService.StartEnterpriseVerification(ctx, account, purpose, email)
			if err != nil {
				response.ErrorFrom(c, err)
				return
			}
			response.Success(c, gin.H{"temp_token": token, "email_code": email, "require_totp": email && requireTotp})
			return
		}
		if len(input.NewPassword) < 6 {
			response.ErrorFrom(c, service.ErrEnterpriseNoPassword)
			return
		}
		if input.Token == "" || len(input.Code) != 6 {
			response.ErrorFrom(c, service.ErrEnterpriseVerificationFailed)
			return
		}
		session, err := h.totpService.GetLoginSession(ctx, input.Token)
		if err == nil {
			// When registration also needs an email proof, keep the original
			// authenticator requirement and consume the email challenge only once.
			if session != nil && session.Enterprise != nil && session.Enterprise.EmailCode != "" && account.TotpEnabled && h.settingSvc.IsTotpEnabled(ctx) {
				if err := h.totpService.VerifyCode(ctx, account.ID, input.TotpCode); err != nil {
					response.ErrorFrom(c, err)
					return
				}
			}
			err = h.totpService.VerifyEnterpriseSession(ctx, session, account, input.Token, input.Code, purpose)
		}
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		proof.NewPassword = input.NewPassword
		proof.EmailVerified = session.Enterprise.EmailCode != ""
		proof.Captcha = service.OAuthRegistrationCaptcha{Proof: captchaProof(input.TurnstileToken, input.TencentCaptchaTicket, input.TencentCaptchaRandstr), RemoteIP: ip.GetClientIP(c)}
	}
	member, err := h.authService.TransferEnterpriseUser(h.registrationContext(c), h.userService, account, input.Invitation, input.SiteInvitation, *input.Confirmed, proof)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	middleware.SetAuditExtra(c, map[string]any{"target_user_id": member})
	response.Success(c, gin.H{"member_id": member})
}
