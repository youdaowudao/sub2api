//go:build !red_old

package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func TestToolSiteOnlyAnswersOnRegisteredMainPages(t *testing.T) {
	h := &UserHandler{partner: &service.PartnerService{}}
	p := &service.ToolSite{Version: 1, SiteID: "main", SiteName: "Fixture", WebOrigin: "https://www.main.example",
		APIOrigin: "https://api.main.example", WebOrigins: []string{"https://www.main.example"}, APIOrigins: []string{"https://api.main.example"}}
	d := &service.SiteDirectory{Strict: true, ByHost: map[string]*service.ToolSite{"www.main.example": p, "api.main.example": p}, ByID: map[string]*service.ToolSite{"main": p}}
	h.partner.InstallDirectory(d, nil)
	for _, tc := range []struct {
		host, query string
		status      int
	}{
		{"www.main.example", "host=api.main.example", 200},
		{"www.main.example", "site_id=main", 200},
		{"www.main.example", "host=a.example", 404},
		{"www.main.example", "host=www.main.example&site_id=main", 400},
		{"www.main.example", "host=www.main.example&host=other.example", 400},
		{"www.main.example", "site_id=main&extra=1", 400},
		{"api.main.example", "site_id=main", 404},
		{"unregistered.example", "site_id=main", 404},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "https://"+tc.host+"/api/v1/tools/site?"+tc.query, nil)
		h.ToolSite(c)
		if w.Code != tc.status {
			t.Errorf("%s %s: got %d, want %d", tc.host, tc.query, w.Code, tc.status)
			continue
		}
		if tc.status != http.StatusOK {
			continue
		}
		var body service.ToolSite
		if json.Unmarshal(w.Body.Bytes(), &body) != nil || body.SiteID != "main" || body.WebOrigin != p.WebOrigin || body.APIOrigin != p.APIOrigin || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("invalid or cacheable tool directory result")
		}
	}
}

func TestRegisteredHostKeepsLocalHealthAndRejectsUnlistedBusinessHosts(t *testing.T) {
	h := &UserHandler{partner: &service.PartnerService{}}
	d := &service.SiteDirectory{Strict: true}
	h.partner.InstallDirectory(d, nil)
	r := gin.New()
	r.Use(h.ResolvePartner)
	hit := func(c *gin.Context) { c.Status(http.StatusOK) }
	r.GET("/health", hit)
	r.HEAD("/health", hit)
	r.GET("/login", hit)
	for _, tc := range []struct {
		host, path, method string
		status             int
	}{
		{"localhost:8080", "/health", "GET", 200},
		{"127.0.0.1:8080", "/health", "HEAD", 200},
		{"[::1]:8080", "/health", "GET", 200},
		{"localhost:8080", "/login", "GET", 404},
		{"unlisted.example", "/health", "GET", 404},
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(tc.method, "http://"+tc.host+tc.path, nil))
		if w.Code != tc.status {
			t.Errorf("%s %s: got %d, want %d", tc.host, tc.path, w.Code, tc.status)
		}
	}
}
