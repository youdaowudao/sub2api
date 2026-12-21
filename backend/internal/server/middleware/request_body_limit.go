package middleware

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestobservation"
	"net/http"

	"github.com/gin-gonic/gin"
)

// RequestBodyLimit 使用 MaxBytesReader 限制请求体大小。
func RequestBodyLimit(maxBytes int64, budgets ...*pkghttputil.BodyMemoryBudget) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Method == http.MethodPost && requestobservation.IsHTTPResponses(c.Request.URL.Path) {
			if requestobservation.From(c.Request.Context()) == nil {
				observation := requestobservation.New("http")
				id, _ := c.Request.Context().Value(ctxkey.RequestID).(string)
				observation.Update(func(v *requestobservation.Snapshot) { v.GatewayRequestID = id })
				c.Request = c.Request.WithContext(requestobservation.With(c.Request.Context(), observation))
			}
		}
		if len(budgets) > 0 {
			ctx, release := pkghttputil.WithRequestBodyMemoryBudget(c.Request.Context(), budgets[0])
			defer release()
			c.Request = c.Request.WithContext(ctx)
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
		c.Next()
	}
}
