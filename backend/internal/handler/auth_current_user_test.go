//go:build unit

package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"context"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/service/ticket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAuthHandlerGetCurrentUserReturnsProfileCompatibilityFields(t *testing.T) {
	gin.SetMode(gin.TestMode)

	verifiedAt := time.Date(2026, 4, 20, 8, 30, 0, 0, time.UTC)
	repo := &userHandlerRepoStub{
		user: &service.User{
			ID:           31,
			Email:        "me@example.com",
			Username:     "linuxdo-handle",
			Role:         service.RoleUser,
			Status:       service.StatusActive,
			AvatarURL:    "https://cdn.example.com/linuxdo.png",
			AvatarSource: "remote_url",
		},
		identities: []service.UserAuthIdentityRecord{
			{
				ProviderType:    "linuxdo",
				ProviderKey:     "linuxdo",
				ProviderSubject: "linuxdo-subject-31",
				VerifiedAt:      &verifiedAt,
				Metadata: map[string]any{
					"username":   "linuxdo-handle",
					"avatar_url": "https://cdn.example.com/linuxdo.png",
				},
			},
		},
	}

	handler := &AuthHandler{
		userService: service.NewUserService(repo, nil, nil, nil),
	}

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 31})

	handler.GetCurrentUser(c)

	require.Equal(t, http.StatusOK, recorder.Code)

	var resp struct {
		Code int            `json:"code"`
		Data map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &resp))
	require.Equal(t, 0, resp.Code)
	require.Equal(t, true, resp.Data["email_bound"])
	require.Equal(t, true, resp.Data["linuxdo_bound"])
	require.Equal(t, "https://cdn.example.com/linuxdo.png", resp.Data["avatar_url"])

	authBindings, ok := resp.Data["auth_bindings"].(map[string]any)
	require.True(t, ok)
	linuxdoBinding, ok := authBindings["linuxdo"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, true, linuxdoBinding["bound"])

	avatarSource, ok := resp.Data["avatar_source"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "linuxdo", avatarSource["provider"])
	require.Equal(t, "linuxdo", avatarSource["source"])

	profileSources, ok := resp.Data["profile_sources"].(map[string]any)
	require.True(t, ok)
	usernameSource, ok := profileSources["username"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "linuxdo", usernameSource["provider"])
	require.Equal(t, "linuxdo", usernameSource["source"])
}

type ticketProfileSpy struct {
	ticket.Repository
	actors []ticket.Actor
}

func (s *ticketProfileSpy) Summary(_ context.Context, a ticket.Actor) (ticket.Summary, error) {
	s.actors = append(s.actors, a)
	return ticket.Summary{Open: map[int64]int64{1: 3}, Unread: map[int64]int64{1: 3}}, nil
}

func TestTicketProfileEligibility(t *testing.T) {
	gin.SetMode(gin.TestMode)
	users := &userHandlerRepoStub{user: &service.User{ID: 31, Role: service.RoleUser}}
	spy := &ticketProfileSpy{}
	h := &AuthHandler{userService: service.NewUserService(users, nil, nil, nil), tickets: spy}
	profile := func(ctx context.Context, mode string) {
		t.Helper()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me?tickets="+mode, nil).WithContext(ctx)
		c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 31})
		h.GetCurrentUser(c)
		require.Equal(t, http.StatusOK, rec.Code)
	}
	ctx := context.Background()
	scoped := service.WithPartnerHost(ctx, &service.PartnerHost{ID: 12})
	profile(ctx, "initial")
	profile(scoped, "initial")
	profile(ctx, "")
	require.Empty(t, spy.actors)
	users.user.HasOpenTickets = true
	profile(scoped, "initial")
	require.Equal(t, []ticket.Actor{{ID: 31, SiteID: 12}}, spy.actors)
	users.user.HasOpenTickets = false
	profile(ctx, "initial")
	require.Len(t, spy.actors, 1)
	users.user.Role = service.RoleAdmin
	profile(ctx, "1")
	require.True(t, spy.actors[1].Admin)
	profile(scoped, "1")
	require.False(t, spy.actors[2].Admin)
	require.False(t, spy.actors[2].IncludeOwned)
}
