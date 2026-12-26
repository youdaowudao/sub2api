package routes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestEnterprisePersonalFeatureAccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	var subject middleware.AuthSubject
	auth := middleware.JWTAuthMiddleware(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), subject)
		c.Next()
	})
	audit := middleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() })
	v1 := router.Group("/api/v1")
	RegisterUserRoutes(v1, &handler.Handlers{Checkin: &handler.CheckinHandler{}}, auth, audit, nil, nil)
	RegisterPaymentRoutes(v1, &handler.PaymentHandler{}, nil, nil, auth, nil, audit, nil, nil, nil)

	for _, role := range []string{service.EnterpriseOwner, service.EnterpriseAdmin, service.EnterpriseMember} {
		subject = middleware.AuthSubject{UserID: 8, EnterpriseID: 7, EnterpriseRole: role}
		if role == service.EnterpriseOwner {
			subject.UserID = 7
		}
		paths := []string{"/user/aff", "/user/aff/rate", "/subscriptions/active", "/payment/plans"}
		if role != service.EnterpriseOwner {
			paths = append(paths, "/user/checkin", "/redeem/history", "/payment/checkout-info", "/payment/orders/my")
		}
		for _, path := range paths {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1"+path, nil))
			require.Equal(t, http.StatusForbidden, w.Code, "%s %s", role, path)
		}
		if role != service.EnterpriseOwner {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/user/notify-email/send-code", strings.NewReader("{}")))
			require.Equal(t, http.StatusForbidden, w.Code, role)
		}
		for _, body := range []string{`{"payment_type":"alipay","order_type":"subscription","plan_id":1}`, `{"payment_type":"alipay","order_type":"balance","amount":10}`} {
			if role == service.EnterpriseOwner && strings.Contains(body, "balance") {
				continue
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/payment/orders", strings.NewReader(body)))
			require.Equal(t, http.StatusForbidden, w.Code, "%s %s", role, body)
			require.Contains(t, w.Body.String(), "ENTERPRISE_FORBIDDEN")
		}
	}
}
