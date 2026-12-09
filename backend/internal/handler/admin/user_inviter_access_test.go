//go:build !red_old

package admin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type inviterChangeAdminStub struct {
	service.AdminService
	result *service.InviterChange
	err    error
}

func (s *inviterChangeAdminStub) SetUserInviter(context.Context, int64, int64, int64) (*service.InviterChange, error) {
	return s.result, s.err
}

func TestAdminInviterEndpointsDenyOtherCredentials(t *testing.T) {
	users := &UserHandler{}
	affiliates := &AffiliateHandler{}
	for _, credential := range []struct{ method, role string }{
		{service.AuditAuthMethodJWT, service.RoleUser},
		{service.AuditAuthMethodAdminAPIKey, service.RoleAdmin},
	} {
		for _, request := range []struct {
			method, url, body string
			handler           gin.HandlerFunc
		}{
			{http.MethodGet, "/admin/users/18/inviter", "", users.GetInviter},
			{http.MethodPut, "/admin/users/18/inviter", `{"expected_inviter_id":0,"inviter_id":42}`, users.SetInviter},
			{http.MethodGet, "/admin/affiliates/users/lookup?q=42&match=inviter_account", "", affiliates.LookupUsers},
			{http.MethodPost, "/admin/users", `{"email":"new@example.invalid","password":"test-password","inviter_id":42}`, users.Create},
		} {
			recorder, c := inviterRequest(request.method, request.url, request.body, credential.method, credential.role)
			request.handler(c)
			require.Equal(t, http.StatusForbidden, recorder.Code, "%s %s (%s, %s)",
				request.method, request.url, credential.method, credential.role)
		}
	}
}

func TestAdminInviterAuditUsesMutationOutcome(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change *service.InviterChange
		err    error
		status int
	}{
		{"committed", &service.InviterChange{PreviousID: 2, Inviter: &service.InviterAccount{ID: 42}, Changed: true}, nil, http.StatusOK},
		{"unchanged", &service.InviterChange{PreviousID: 42, Inviter: &service.InviterAccount{ID: 42}}, nil, http.StatusOK},
		{"unknown", nil, service.ErrInviterNotConfirmed, http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder, c := inviterRequest(http.MethodPut, "/admin/users/18/inviter", `{"expected_inviter_id":2,"inviter_id":42}`,
				service.AuditAuthMethodJWT, service.RoleAdmin)
			handler := &UserHandler{adminService: &inviterChangeAdminStub{result: tc.change, err: tc.err}}
			handler.SetInviter(c)
			require.Equal(t, tc.status, recorder.Code)
			extra := inviterAuditExtra(t, c)
			require.Equal(t, tc.name, extra["result"])
			if tc.change != nil {
				require.Equal(t, int64(18), extra["target_user_id"])
				require.Equal(t, tc.change.PreviousID, extra["previous_inviter_id"])
				require.Equal(t, int64(42), extra["inviter_id"])
			} else {
				require.NotContains(t, extra, "inviter_id")
			}
		})
	}
}

func TestCreateUserWithInviterDistinguishesValidationFromCompletionFailure(t *testing.T) {
	creator := &inviterCreationAdmin{}
	handler := &UserHandler{adminService: creator}
	recorder, c := inviterRequest(http.MethodPost, "/admin/users", `{"email":"new@example.invalid","password":"short","inviter_id":42}`,
		service.AuditAuthMethodJWT, service.RoleAdmin)
	handler.Create(c)
	require.Equal(t, http.StatusBadRequest, recorder.Code)
	require.Contains(t, recorder.Body.String(), "INVALID_CREATE_USER_WITH_INVITER")
	require.Nil(t, creator.input)

	recorder, c = inviterRequest(http.MethodPost, "/admin/users", `{"email":"new@example.invalid","password":"test-password","inviter_id":42}`,
		service.AuditAuthMethodJWT, service.RoleAdmin)
	store := &adminUserCreationStore{err: errors.New("completion write unavailable")}
	store.before = func() {
		extra := inviterAuditExtra(t, c)
		require.Equal(t, "committed", extra["result"])
		require.Equal(t, int64(42), extra["inviter_id"])
	}
	c.Request = c.Request.WithContext(service.WithUserCreationCapture(c.Request.Context(), store))
	handler.Create(c)
	require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
	require.Contains(t, recorder.Body.String(), "USER_CREATION_NOT_CONFIRMED")
	require.Equal(t, []int64{71}, store.ids)

	creator.err = service.ErrInviterNotConfirmed
	recorder, c = inviterRequest(http.MethodPost, "/admin/users", `{"email":"new@example.invalid","password":"test-password","inviter_id":42}`,
		service.AuditAuthMethodJWT, service.RoleAdmin)
	store = &adminUserCreationStore{}
	c.Request = c.Request.WithContext(service.WithUserCreationCapture(c.Request.Context(), store))
	handler.Create(c)
	require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
	require.Contains(t, recorder.Body.String(), "INVITER_CHANGE_NOT_CONFIRMED")
	require.Empty(t, store.ids, "an unknown commit must not create a completion record")
	require.Equal(t, "unknown", inviterAuditExtra(t, c)["result"])
}

func inviterAuditExtra(t *testing.T, c *gin.Context) map[string]any {
	t.Helper()
	value, present := c.Get("audit_extra")
	require.True(t, present, "the handler should attach audit fields")
	extra, ok := value.(map[string]any)
	require.True(t, ok, "audit fields should form a map")
	return extra
}

func inviterRequest(method, url, body, authMethod, role string) (*httptest.ResponseRecorder, *gin.Context) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(method, url, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "id", Value: "18"}}
	c.Set("auth_method", authMethod)
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 1})
	c.Set(string(middleware.ContextKeyUserRole), role)
	return recorder, c
}
