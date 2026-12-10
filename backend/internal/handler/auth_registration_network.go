package handler

import (
	"context"
	"net"
	"net/netip"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// registrationContext is intentionally confined to public registration and code
// delivery. Session binding, logging and existing IP consumers remain unchanged.
func (h *AuthHandler) registrationContext(c *gin.Context) context.Context {
	return service.WithRegistrationNetwork(c.Request.Context(), h.registrationNetwork(c))
}

func (h *AuthHandler) registrationNetwork(c *gin.Context) service.RegistrationNetwork {
	peerHost, _, err := net.SplitHostPort(c.Request.RemoteAddr)
	if err != nil {
		peerHost = c.Request.RemoteAddr
	}
	peer, err := netip.ParseAddr(peerHost)
	if err != nil {
		return service.RegistrationNetwork{}
	}
	peer = peer.Unmap()
	localCountryConfigured := h != nil && h.cfg != nil && strings.TrimSpace(h.cfg.Server.RegistrationCountryDB) != ""

	// Do not trust Gin's default proxy list or the compatibility raw-header
	// switch. Only explicitly configured trusted proxies attest to country.
	var proxies []netip.Prefix
	if h != nil && h.cfg != nil && h.cfg.Server.TrustedProxiesConfigured {
		for _, value := range h.cfg.Server.TrustedProxies {
			if prefix, err := netip.ParsePrefix(value); err == nil {
				if prefix.Addr().Is4In6() && prefix.Bits() >= 96 {
					prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
				}
				proxies = append(proxies, prefix)
			} else if addr, err := netip.ParseAddr(value); err == nil {
				addr = addr.Unmap()
				proxies = append(proxies, netip.PrefixFrom(addr, addr.BitLen()))
			} else {
				// Gin also disables the configured chain when parsing fails.
				proxies = nil
				break
			}
		}
	}
	trusted := func(addr netip.Addr) bool {
		for _, proxy := range proxies {
			if proxy.Contains(addr) {
				return true
			}
		}
		return false
	}
	if !trusted(peer) {
		if localCountryConfigured {
			return service.RegistrationNetwork{}
		}
		return service.RegistrationNetwork{IP: peer.String()}
	}
	client, err := netip.ParseAddr(ip.GetTrustedClientIP(c))
	if err != nil {
		return service.RegistrationNetwork{}
	}
	client = client.Unmap()
	if client == peer || trusted(client) {
		// A proxy fallback is not a real client address; never share a single
		// activity bucket among callers behind that proxy.
		return service.RegistrationNetwork{}
	}
	network := service.RegistrationNetwork{IP: client.String()}
	if localCountryConfigured {
		addresses := c.Request.Header.Values("X-Forwarded-For")
		if len(addresses) != 1 {
			return service.RegistrationNetwork{}
		}
		forwarded, err := netip.ParseAddr(strings.TrimSpace(addresses[0]))
		if err != nil || forwarded.Unmap() != client || !client.IsGlobalUnicast() || client.IsPrivate() || sharedCarrierAddress.Contains(client) {
			return service.RegistrationNetwork{}
		}
		network.TrustedClientIP = true
	}
	header := strings.TrimSpace(h.cfg.Server.RegistrationCountryHeader)
	if header != "" {
		values := c.Request.Header.Values(header)
		if len(values) == 1 {
			country := strings.ToUpper(strings.TrimSpace(values[0]))
			if len(country) == 2 && country[0] >= 'A' && country[0] <= 'Z' && country[1] >= 'A' && country[1] <= 'Z' {
				network.Country = country
			}
		}
	}
	return network
}

var sharedCarrierAddress = netip.MustParsePrefix("100.64.0.0/10")
