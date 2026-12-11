package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
)

func invalidGlobalAccessIPBlacklist(message string) error {
	return infraerrors.BadRequest("GLOBAL_ACCESS_IP_BLACKLIST_INVALID", message)
}

// NormalizeGlobalAccessIPBlacklist accepts IP addresses and CIDRs, deduplicated
// in input order. Invalid entries reject the entire list.
func NormalizeGlobalAccessIPBlacklist(entries []string) ([]string, error) {
	normalized := make([]string, 0, len(entries))
	seen := make(map[string]struct{}, len(entries))
	for i, raw := range entries {
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		if !ip.ValidateIPPattern(value) {
			return nil, invalidGlobalAccessIPBlacklist(fmt.Sprintf("Entry %d must be a valid IPv4 or IPv6 address or CIDR", i+1))
		}
		if strings.Contains(value, "/") {
			_, network, _ := net.ParseCIDR(value)
			value = network.String()
		} else {
			value = net.ParseIP(value).String()
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		normalized = append(normalized, value)
	}
	return normalized, nil
}

// ParseGlobalAccessIPBlacklist also rejects null arrays and individual null
// elements, so an invalid persisted value can never become an empty list.
func ParseGlobalAccessIPBlacklist(raw string) ([]string, error) {
	var entries []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &entries); err != nil || entries == nil {
		return nil, invalidGlobalAccessIPBlacklist("ips must be an array of IP address or CIDR strings")
	}
	values := make([]string, 0, len(entries))
	for i, entry := range entries {
		var value *string
		if err := json.Unmarshal(entry, &value); err != nil || value == nil {
			return nil, invalidGlobalAccessIPBlacklist(fmt.Sprintf("Entry %d must be an IP address or CIDR string", i+1))
		}
		values = append(values, *value)
	}
	return NormalizeGlobalAccessIPBlacklist(values)
}

func (s *OpsService) GetGlobalAccessIPBlacklist(ctx context.Context) ([]string, error) {
	if s == nil || s.settingRepo == nil {
		return nil, infraerrors.InternalServer("GLOBAL_ACCESS_IP_BLACKLIST_UNAVAILABLE", "IP blacklist settings are unavailable")
	}
	raw, err := s.settingRepo.GetValue(ctx, SettingKeyGlobalAccessIPBlacklist)
	if errors.Is(err, ErrSettingNotFound) {
		return []string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get global access IP blacklist: %w", err)
	}
	entries, err := ParseGlobalAccessIPBlacklist(raw)
	if err != nil {
		// A null response indicates invalid stored configuration, not an empty list.
		return nil, nil
	}
	return entries, nil
}

// SetGlobalAccessIPBlacklist accepts the raw ips array so that its JSON shape
// and entries are checked once before writing or publishing any new rules.
func (s *OpsService) SetGlobalAccessIPBlacklist(ctx context.Context, raw, clientIP string) ([]string, error) {
	if s == nil || s.settingRepo == nil {
		return nil, infraerrors.InternalServer("GLOBAL_ACCESS_IP_BLACKLIST_UNAVAILABLE", "IP blacklist settings are unavailable")
	}
	entries, err := ParseGlobalAccessIPBlacklist(raw)
	if err != nil {
		return nil, err
	}
	rules := ip.CompileIPRules(entries)
	if rules.PatternCount > 0 {
		if net.ParseIP(clientIP) == nil {
			return nil, infraerrors.BadRequest("GLOBAL_ACCESS_IP_BLACKLIST_IP_UNKNOWN", "Cannot identify your IP. Check your trusted proxy settings before saving a nonempty blacklist")
		}
		if allowed, _ := ip.CheckIPRestrictionWithCompiledRules(clientIP, nil, rules); !allowed {
			return nil, infraerrors.BadRequest("GLOBAL_ACCESS_IP_BLACKLIST_SELF_LOCK", "The blacklist includes your current IP. Remove that address or range before saving")
		}
		for _, address := range []string{"127.0.0.1", "::1"} {
			if allowed, _ := ip.CheckIPRestrictionWithCompiledRules(address, nil, rules); !allowed {
				return nil, infraerrors.BadRequest("GLOBAL_ACCESS_IP_BLACKLIST_HEALTHCHECK", "The blacklist includes a local health-check address. Remove that address or range before saving")
			}
		}
	}
	data, err := json.Marshal(entries)
	if err != nil {
		return nil, fmt.Errorf("encode global access IP blacklist: %w", err)
	}

	// RefreshRuntimeSettings holds this same lock across its read and publish.
	// Serializing writes too ensures the published snapshot follows DB commit order.
	s.runtimeSettingsMu.Lock()
	defer s.runtimeSettingsMu.Unlock()
	dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), opsRuntimeSettingsRefreshTimeout)
	defer cancel()
	if err := s.settingRepo.Set(dbCtx, SettingKeyGlobalAccessIPBlacklist, string(data)); err != nil {
		return nil, fmt.Errorf("save global access IP blacklist: %w", err)
	}
	s.globalAccessIPBlacklist.Store(rules)
	return entries, nil
}

// GlobalAccessIPBlacklistRules returns the immutable in-process snapshot.
// Request paths must not query the settings repository or acquire a lock.
func (s *OpsService) GlobalAccessIPBlacklistRules() *ip.CompiledIPRules {
	if s == nil {
		return nil
	}
	return s.globalAccessIPBlacklist.Load()
}

// refreshGlobalAccessIPBlacklist is called with runtimeSettingsMu held, using
// the existing batch read. Invalid storage leaves the last valid snapshot intact.
func (s *OpsService) refreshGlobalAccessIPBlacklist(raw string, present bool) {
	if !present {
		s.globalAccessIPBlacklist.Store(&ip.CompiledIPRules{})
		return
	}
	entries, err := ParseGlobalAccessIPBlacklist(raw)
	if err != nil {
		slog.Warn("global access IP blacklist configuration is invalid", "setting", SettingKeyGlobalAccessIPBlacklist, "error", err)
		return
	}
	s.globalAccessIPBlacklist.Store(ip.CompileIPRules(entries))
}
