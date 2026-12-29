//go:build unit && !red_old

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/service/ticket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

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
