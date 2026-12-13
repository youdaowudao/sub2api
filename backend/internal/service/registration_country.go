package service

import (
	"context"
	"log/slog"
	"net/netip"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ipcountry"
)

func loadRegistrationCountryDB(cfg *config.Config) *ipcountry.Database {
	if cfg == nil {
		return nil
	}
	path := strings.TrimSpace(cfg.Server.RegistrationCountryDB)
	if path == "" {
		return nil
	}
	db, err := ipcountry.Open(path)
	if err != nil {
		slog.Warn("registration country database unavailable; registrations without a trusted country header use unknown country", "error", err)
		return nil
	}
	return db
}

// RegistrationCountryDBStatus reports the configured path and the snapshot used by this process.
func (s *AuthService) RegistrationCountryDBStatus() (path string, loaded bool) {
	if s.cfg == nil {
		return "", false
	}
	return strings.TrimSpace(s.cfg.Server.RegistrationCountryDB), s.registrationCountryDB != nil
}

func (s *AuthService) registrationNetworkForPolicy(ctx context.Context, policy *registrationPolicy) RegistrationNetwork {
	network := registrationNetworkFromContext(ctx)
	if network.Country != "" || !network.TrustedClientIP || s.registrationCountryDB == nil ||
		(!policy.overseasEnabled && !policy.overseasEmailEnabled) {
		return network
	}
	if addr, err := netip.ParseAddr(network.IP); err == nil {
		network.Country = s.registrationCountryDB.Lookup(addr.Unmap())
	}
	return network
}
