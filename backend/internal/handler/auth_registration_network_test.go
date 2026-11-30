//go:build !red_old

package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRegistrationNetworkTrust(t *testing.T) {
	proxies := []string{"10.0.0.0/8", "2001:db8:1::/48"}
	h := &AuthHandler{cfg: &config.Config{Server: config.ServerConfig{
		TrustedProxies: proxies, TrustedProxiesConfigured: true, RegistrationCountryHeader: "X-Registration-Country",
	}}}
	tests := []struct {
		name, peer, forwarded string
		countries             []string
		expected              service.RegistrationNetwork
	}{
		{"direct ignores country and forwarding", "203.0.113.7:2345", "198.51.100.2", []string{"CN"}, service.RegistrationNetwork{IP: "203.0.113.7"}},
		{"trusted proxy", "10.0.0.2:2345", "198.51.100.2", []string{"CN"}, service.RegistrationNetwork{IP: "198.51.100.2", Country: "CN"}},
		{"trusted proxy chain", "10.0.0.2:2345", "198.51.100.2, 10.0.0.3", []string{"jp"}, service.RegistrationNetwork{IP: "198.51.100.2", Country: "JP"}},
		{"peer fallback", "10.0.0.2:2345", "", []string{"CN"}, service.RegistrationNetwork{}},
		{"all proxy addresses", "10.0.0.2:2345", "10.0.0.3", []string{"CN"}, service.RegistrationNetwork{}},
		{"duplicate country", "10.0.0.2:2345", "198.51.100.2", []string{"CN", "CN"}, service.RegistrationNetwork{IP: "198.51.100.2"}},
		{"merged country", "10.0.0.2:2345", "198.51.100.2", []string{"CN,JP"}, service.RegistrationNetwork{IP: "198.51.100.2"}},
		{"invalid country", "10.0.0.2:2345", "198.51.100.2", []string{"C1"}, service.RegistrationNetwork{IP: "198.51.100.2"}},
		{"mapped IPv4", "10.0.0.2:2345", "::ffff:198.51.100.2", []string{"CN"}, service.RegistrationNetwork{IP: "198.51.100.2", Country: "CN"}},
		{"IPv6 exact", "[2001:db8:1::2]:2345", "2001:db8:2::1234", []string{"CN"}, service.RegistrationNetwork{IP: "2001:db8:2::1234", Country: "CN"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engine := gin.New()
			require.NoError(t, engine.SetTrustedProxies(proxies))
			engine.GET("/", func(c *gin.Context) {
				ip.SetLegacyForwardedIPTrust(c, true)
				require.Equal(t, tt.expected, h.registrationNetwork(c))
			})
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tt.peer
			req.Header.Set("X-Forwarded-For", tt.forwarded)
			req.Header.Set("CF-Connecting-IP", "192.0.2.99")
			for _, country := range tt.countries {
				req.Header.Add("X-Registration-Country", country)
			}
			engine.ServeHTTP(httptest.NewRecorder(), req)
		})
	}
}

func TestRegistrationNetworkIgnoresImplicitProxyTrust(t *testing.T) {
	h := &AuthHandler{cfg: &config.Config{Server: config.ServerConfig{
		RegistrationCountryHeader: "X-Registration-Country",
	}}}
	engine := gin.New()
	// A Gin engine without explicitly configured proxies defaults to trusting
	// forwarded headers; registration must still use the actual peer only.
	engine.GET("/", func(c *gin.Context) {
		require.Equal(t, service.RegistrationNetwork{IP: "10.0.0.2"}, h.registrationNetwork(c))
	})
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "10.0.0.2:2345"
	req.Header.Set("X-Forwarded-For", "198.51.100.2")
	req.Header.Set("X-Registration-Country", "CN")
	engine.ServeHTTP(httptest.NewRecorder(), req)
}
