//go:build unit && !red_old

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

type partnerBookStore struct {
	service.PartnerRepository
	calls int
	actor service.PartnerScope
	query service.PartnerRecordQuery
}

func (m *partnerBookStore) CustomerRecords(_ context.Context, scope service.PartnerScope, q service.PartnerRecordQuery) (*service.PartnerCustomerRecords, error) {
	m.calls++
	m.actor, m.query = scope, q
	return &service.PartnerCustomerRecords{}, nil
}

func TestPartnerCustomerRecordScope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := &partnerBookStore{}
	h := &UserHandler{partner: service.NewPartnerService(db, nil)}
	get := func(admin bool, role, uri string) int {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/records"+uri, nil)
		book := c.Request.URL.Path[len("/records/"):]
		c.Params = gin.Params{{Key: "customerID", Value: "32"}, {Key: "siteID", Value: "70"}, {Key: "book", Value: book}}
		if role != "" {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 29})
			c.Set(string(middleware.ContextKeyUserRole), role)
		}
		if admin {
			h.AdminPartnerCustomerRecords(c)
		} else {
			h.PartnerCustomerRecords(c)
		}
		if w.Code == http.StatusOK {
			require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
		}
		return w.Code
	}
	require.Equal(t, http.StatusUnauthorized, get(false, "", "/usage"))
	require.Equal(t, http.StatusForbidden, get(true, service.RoleUser, "/orders"))
	require.Equal(t, http.StatusBadRequest, get(false, service.RoleUser, "/orders?record=-1"))
	require.Equal(t, http.StatusBadRequest, get(false, service.RoleUser, "/errors?record=3&order=2"))
	require.Equal(t, http.StatusBadRequest, get(false, service.RoleUser, "/keys?order=4"))
	require.Equal(t, http.StatusBadRequest, get(false, service.RoleUser, "/balance?record=8"))
	require.Zero(t, db.calls)
	require.Equal(t, http.StatusOK, get(false, service.RoleUser, "/orders?site_id=999&admin=true&user_id=707&record=504"))
	require.Equal(t, service.PartnerScope{ActorID: 29}, db.actor)
	require.Equal(t, int64(32), db.query.CustomerID)
	require.Equal(t, int64(504), db.query.RecordID)
	require.Equal(t, "orders", db.query.Book)
	require.Equal(t, http.StatusOK, get(true, service.RoleAdmin, "/balance?site_id=999&order=8&page=2"))
	require.Equal(t, service.PartnerScope{ActorID: 29, Admin: true, SiteID: 70}, db.actor)
	require.Equal(t, db.query.Limit, db.query.Offset)
	require.Equal(t, int64(8), db.query.OrderID)
	require.Equal(t, 2, db.calls)
}
