package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type inviterCreationAdmin struct {
	service.AdminService
	input *service.CreateUserInput
	err   error
}

func (s *inviterCreationAdmin) CreateUser(ctx context.Context, input *service.CreateUserInput) (*service.User, error) {
	s.input = input
	service.TrackUserCreation(ctx, 71)
	if s.err != nil {
		return nil, s.err
	}
	return &service.User{ID: 71, Email: input.Email, Role: service.RoleUser}, nil
}

func TestAdminCreateUserPassesInviterSelection(t *testing.T) {
	admin := &inviterCreationAdmin{}
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/users",
		strings.NewReader(`{"email":"new@example.invalid","password":"test-password","inviter_id":42}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set("auth_method", service.AuditAuthMethodJWT)
	ctx.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 1})
	ctx.Set(string(middleware.ContextKeyUserRole), service.RoleAdmin)

	(&UserHandler{adminService: admin}).Create(ctx)

	require.Equal(t, http.StatusOK, recorder.Code)
	require.NotNil(t, admin.input)
	// Check the handler contract without referencing a field absent on the old baseline.
	input, err := json.Marshal(admin.input)
	require.NoError(t, err)
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(input, &fields))
	require.Equal(t, "42", string(fields["InviterID"]))
}

func TestCreateAdminWithInviterRejectsBeforeStepUp(t *testing.T) {
	admin := &inviterCreationAdmin{}
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/users",
		strings.NewReader(`{"email":"new@example.invalid","password":"test-password","role":"admin","inviter_id":42}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set("auth_method", service.AuditAuthMethodJWT)
	ctx.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 1})
	ctx.Set(string(middleware.ContextKeyUserRole), service.RoleAdmin)

	(&UserHandler{adminService: admin}).Create(ctx)

	require.Equal(t, http.StatusBadRequest, recorder.Code)
	require.Contains(t, recorder.Body.String(), "INVITER_REQUIRES_USER_ROLE")
	require.Nil(t, admin.input)
}

type inviterLookupAdmin struct {
	service.AdminService
	keyword string
}

func (s *inviterLookupAdmin) ListUsers(_ context.Context, _, _ int, filters service.UserListFilters, _, _ string) ([]service.User, int64, error) {
	s.keyword = filters.Search
	return []service.User{{ID: 42, Email: "old@example.invalid", Username: "old"}}, 1, nil
}

func TestAffiliateLookupUsersWithoutMatchUsesExistingSearch(t *testing.T) {
	admin := &inviterLookupAdmin{}
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/affiliates/users/lookup?q=old", nil)

	(&AffiliateHandler{adminService: admin}).LookupUsers(ctx)

	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, "old", admin.keyword)
	require.Contains(t, recorder.Body.String(), "old@example.invalid")
}
