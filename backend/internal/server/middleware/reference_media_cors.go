package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// ReferenceMediaCORSRoutes is the exact set of existing API-Key video/model
// templates and the new reference-media control endpoints. No generic prefix
// matcher or change to the global configured CORS policy.
func ReferenceMediaCORSRoutes() map[string]string {
	routes := map[string]string{
		"/v1/media/uploads":                    http.MethodPost,
		"/v1/media/uploads/:batch_id/complete": http.MethodPost,
	}
	for _, prefix := range []string{"/v1", ""} {
		routes[prefix+"/models"] = http.MethodGet
		routes[prefix+"/models/*model"] = http.MethodGet
		base := prefix + "/videos"
		routes[base] = "POST, GET"
		routes[base+"/:request_id"] = http.MethodGet
		routes[base+"/:request_id/content"] = http.MethodGet
		for _, action := range []string{"/generations", "/edits", "/extensions"} {
			routes[base+action] = "POST, GET" // GET uses the existing dynamic ID path.
			routes[base+action+"/:request_id"] = http.MethodGet
			routes[base+action+"/:request_id/content"] = http.MethodGet
		}
	}
	return routes
}
func referenceMediaMethodAllowed(methods, method string) bool {
	for _, m := range strings.Split(methods, ",") {
		if strings.TrimSpace(m) == method {
			return true
		}
	}
	return false
}
func referenceMediaCORS(c *gin.Context, routes map[string]string, originAllowed, allowAll, allowCredentials bool, legacyHeaders, stainless []string) bool {
	methods, ok := routes[c.FullPath()]
	if !ok {
		return false
	}
	method := c.Request.Method
	isOptions := method == http.MethodOptions
	if !isOptions && !referenceMediaMethodAllowed(methods, method) {
		return false
	}
	h := c.Writer.Header()
	h.Add("Vary", "Origin")
	origin := strings.TrimSpace(c.GetHeader("Origin"))
	isNew := c.FullPath() == "/v1/media/uploads" || c.FullPath() == "/v1/media/uploads/:batch_id/complete"
	trusted := originAllowed && !isNew
	headers := []string{"Authorization", "X-API-Key", "X-Goog-API-Key", "Content-Type", "Accept", "Cache-Control", "Range", "X-Client-Request-ID"}
	for _, p := range stainless {
		headers = append(headers, "x-stainless-"+p)
	}
	if trusted {
		headers = append(headers, legacyHeaders...)
	}
	if isOptions {
		h.Add("Vary", "Access-Control-Request-Method")
		h.Add("Vary", "Access-Control-Request-Headers")
		requested := c.GetHeader("Access-Control-Request-Method")
		if !referenceMediaMethodAllowed(methods, requested) {
			c.AbortWithStatus(http.StatusForbidden)
			return true
		}
		for _, requestedHeader := range strings.Split(c.GetHeader("Access-Control-Request-Headers"), ",") {
			requestedHeader = strings.TrimSpace(requestedHeader)
			if requestedHeader == "" {
				continue
			}
			allowed := false
			for _, v := range headers {
				if strings.EqualFold(v, requestedHeader) {
					allowed = true
					break
				}
			}
			if !allowed {
				c.AbortWithStatus(http.StatusForbidden)
				return true
			}
		}
	}
	if origin != "" || allowAll {
		h.Del("Access-Control-Allow-Credentials")
		if trusted && !allowAll && origin != "" {
			h.Set("Access-Control-Allow-Origin", origin)
			if allowCredentials {
				h.Set("Access-Control-Allow-Credentials", "true")
			}
		} else {
			h.Set("Access-Control-Allow-Origin", "*")
		}
		h.Set("Access-Control-Allow-Headers", strings.Join(headers, ", "))
		h.Set("Access-Control-Allow-Methods", methods+", OPTIONS")
		h.Set("Access-Control-Expose-Headers", "ETag, Server-Timing, WWW-Authenticate, Retry-After, Accept-Ranges, Content-Range, Content-Disposition, X-Request-ID, X-Client-Request-ID")
		h.Set("Access-Control-Max-Age", "86400")
	}
	if isOptions {
		c.AbortWithStatus(http.StatusNoContent)
		return true
	}
	c.Next()
	return true
}
