package routes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestReferenceMediaCORSExactGatewayRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.CORS(config.CORSConfig{AllowedOrigins: []string{"https://trusted.example"}, AllowCredentials: true}))
	authCalls := 0
	auth := middleware.APIKeyAuthMiddleware(func(c *gin.Context) { authCalls++; c.AbortWithStatus(http.StatusUnauthorized) })
	RegisterGatewayRoutes(r, &handler.Handlers{Gateway: &handler.GatewayHandler{}, OpenAIGateway: &handler.OpenAIGatewayHandler{}, AsyncImage: handler.NewAsyncImageHandler(nil, nil)}, auth, nil, nil, nil, nil, nil, &config.Config{Gateway: config.GatewayConfig{MaxBodySize: 1024 * 1024, TextMaxBodySize: 1024 * 1024}})
	r.GET("/api/v1/admin/reference-media", func(c *gin.Context) { c.Status(200) })
	req := func(method, path, origin, wantMethod, wantHeaders string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		q := httptest.NewRequest(method, path, nil)
		q.Header.Set("Origin", origin)
		if wantMethod != "" {
			q.Header.Set("Access-Control-Request-Method", wantMethod)
		}
		if wantHeaders != "" {
			q.Header.Set("Access-Control-Request-Headers", wantHeaders)
		}
		r.ServeHTTP(w, q)
		return w
	}
	// Cross-check the declaration against actual GET/POST registrations.
	registered := make(map[string]bool)
	for _, route := range r.Routes() {
		registered[route.Method+" "+route.Path] = true
	}
	actualCalls := 0
	// Every preflight and actual request uses the real router and method.
	for template, methods := range middleware.ReferenceMediaCORSRoutes() {
		path := strings.ReplaceAll(template, ":request_id", "fixture")
		path = strings.ReplaceAll(path, ":batch_id", "fixture")
		path = strings.ReplaceAll(path, "*model", "fixture")
		for _, value := range strings.Split(methods, ",") {
			m := strings.TrimSpace(value)
			actual := template
			// Existing GET of a static submit alias is the original dynamic ID
			// route, not a newly introduced static GET.
			if m == "GET" && !registered[m+" "+actual] {
				base, action, found := strings.Cut(actual, "/videos/")
				require.True(t, found)
				require.Contains(t, []string{"generations", "edits", "extensions"}, action)
				actual = base + "/videos/:request_id"
			}
			require.True(t, registered[m+" "+actual], "CORS opens unregistered method %s %s", m, actual)
			before := authCalls
			w := req("OPTIONS", path, "https://browser.example", m, "authorization,content-type")
			require.Equal(t, 204, w.Code, path)
			require.Equal(t, "*", w.Header().Get("Access-Control-Allow-Origin"))
			require.Empty(t, w.Header().Get("Access-Control-Allow-Credentials"))
			require.Contains(t, strings.Join(w.Header().Values("Vary"), ","), "Origin")
			require.Equal(t, before, authCalls, "OPTIONS invoked business auth")
			w = req(m, path, "https://browser.example", "", "")
			require.Equal(t, 401, w.Code, path)
			require.Equal(t, "*", w.Header().Get("Access-Control-Allow-Origin"))
			require.Empty(t, w.Header().Get("Access-Control-Allow-Credentials"))
			require.Equal(t, before+1, authCalls, "actual request did not enter real gateway Key chain")
			actualCalls++
		}
	}
	require.Equal(t, actualCalls, authCalls)
	w := req("OPTIONS", "/v1/media/uploads", "null", "GET", "authorization")
	require.Equal(t, 403, w.Code)
	require.Empty(t, w.Header().Get("Access-Control-Allow-Origin"))
	w = req("OPTIONS", "/v1/media/uploads", "https://browser.example", "POST", "X-Admin-UI-Request")
	require.Equal(t, 403, w.Code)
	w = req("POST", "/v1/media/uploads", "https://trusted.example", "", "")
	require.Equal(t, 401, w.Code)
	require.Equal(t, "*", w.Header().Get("Access-Control-Allow-Origin"))
	require.Empty(t, w.Header().Get("Access-Control-Allow-Credentials"))
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	w = req("GET", "/v1/videos/fixture", "https://trusted.example", "", "")
	require.Equal(t, 401, w.Code)
	require.Equal(t, "https://trusted.example", w.Header().Get("Access-Control-Allow-Origin"))
	require.Equal(t, "true", w.Header().Get("Access-Control-Allow-Credentials"))
	w = req("GET", "/api/v1/admin/reference-media", "https://browser.example", "", "")
	require.Empty(t, w.Header().Get("Access-Control-Allow-Origin"))
	w = req("OPTIONS", "/v1/contents/generations/tasks", "https://browser.example", "POST", "authorization")
	require.Equal(t, 403, w.Code)
	require.Empty(t, w.Header().Get("Access-Control-Allow-Origin"))
	require.Equal(t, actualCalls+2, authCalls)
}
