package handler

import (
	"errors"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *AuthHandler) enterpriseLoginChallenge(c *gin.Context, user *service.User, useTotp, registration bool) bool {
	ctx := c.Request.Context()
	err := h.authService.CheckEnterpriseLogin(ctx, user)
	if err == nil && !useTotp {
		c.Request = c.Request.WithContext(service.WithEnterpriseLoginProof(ctx, user))
		return false
	}
	if err != nil && !errors.Is(err, service.ErrEnterpriseLoginRequired) {
		response.ErrorFrom(c, err)
		return true
	}
	user.EnterpriseLoginRequired = errors.Is(err, service.ErrEnterpriseLoginRequired)
	token, err := h.totpService.StartEnterpriseVerification(ctx, user, service.EnterpriseLogin, !useTotp)
	if err != nil {
		if registration {
			respondWithUserCreationSuccess(c, user.ID, gin.H{"requires_2fa": true, "login_required": true})
		} else {
			response.ErrorFrom(c, err)
		}
		return true
	}
	result := TotpLoginResponse{Requires2FA: true, TempToken: token, UserEmailMasked: service.MaskEmail(user.Email), EmailCode: !useTotp}
	if registration {
		respondWithUserCreationSuccess(c, user.ID, result)
	} else {
		response.Success(c, result)
	}
	return true
}

func (h *AuthHandler) BindEmailIdentityWithVerification(users *UserHandler) gin.HandlerFunc {
	return func(c *gin.Context) {
		users.bindEmailIdentity(c, h.totpService)
	}
}

func (h *AuthHandler) EnterpriseVerification(c *gin.Context) {
	actor := enterpriseActor(c)
	version, ok := middleware.GetAccessTokenVersionFromContext(c)
	if !ok || actor.CompanyID == 0 || h.totpService == nil {
		response.ErrorFrom(c, service.ErrEnterpriseForbidden)
		return
	}
	var input struct {
		Purpose  string `json:"purpose"`
		Password string `json:"password"`
		Token    string `json:"temp_token"`
		Code     string `json:"code"`
	}
	if c.ShouldBindJSON(&input) != nil {
		response.ErrorFrom(c, service.ErrEnterpriseConfig)
		return
	}
	changeEmail := input.Purpose == service.EnterpriseChangeEmail
	if !changeEmail && (actor.Role != service.EnterpriseOwner || actor.UserID != actor.CompanyID ||
		(input.Purpose != service.EnterpriseEnableLogin && input.Purpose != service.EnterpriseDisableLogin)) {
		response.ErrorFrom(c, service.ErrEnterpriseForbidden)
		return
	}
	ctx := c.Request.Context()
	user, err := h.userService.GetByID(ctx, actor.UserID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if user.TokenVersion != version || user.EnterpriseID != actor.CompanyID || !user.IsActive() {
		response.ErrorFrom(c, service.ErrEnterpriseVerificationExpired)
		return
	}
	if c.Request.Method == http.MethodPost {
		if !user.CheckPassword(input.Password) {
			response.ErrorFrom(c, service.ErrPasswordIncorrect)
			return
		}
		useTotp := changeEmail && user.TotpEnabled && h.settingSvc.IsTotpEnabled(ctx)
		token, err := h.totpService.StartEnterpriseVerification(ctx, user, input.Purpose, !useTotp)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		response.Success(c, gin.H{"temp_token": token, "user_email_masked": service.MaskEmail(user.Email), "email_code": !useTotp})
		return
	}
	if changeEmail || input.Token == "" || len(input.Code) != 6 {
		response.ErrorFrom(c, service.ErrEnterpriseVerificationFailed)
		return
	}
	session, err := h.totpService.GetLoginSession(ctx, input.Token)
	if err != nil {
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return
	}
	if err := h.totpService.VerifyEnterpriseSession(ctx, session, user, input.Token, input.Code, input.Purpose); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	repo, err := h.userService.Enterprise()
	if err == nil {
		err = repo.SetEnterpriseLoginRequired(ctx, actor.CompanyID, input.Purpose == service.EnterpriseEnableLogin)
	}
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, nil)
}
