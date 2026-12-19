package service

import (
	"encoding/json"
	"fmt"
	"time"
)

// UpstreamChargedFailureSettings controls retries for a conversation after
// a charged upstream stream failure.
type UpstreamChargedFailureSettings struct {
	Enabled                           bool `json:"enabled"`
	RateLimitFirstWaitSeconds         int  `json:"rate_limit_first_wait_seconds"`
	RateLimitNextWaitSeconds          int  `json:"rate_limit_next_wait_seconds"`
	RateLimitNoAlternativeWaitSeconds int  `json:"rate_limit_no_alternative_wait_seconds"`
	RateLimitSwitchAfter              int  `json:"rate_limit_switch_after"`
	RateLimitAvoidMinutes             int  `json:"rate_limit_avoid_minutes"`
	UnclearSwitchAfter                int  `json:"unclear_switch_after"`
	AvoidMinutes                      int  `json:"avoid_minutes"`
}

func DefaultUpstreamChargedFailureSettings() UpstreamChargedFailureSettings {
	return UpstreamChargedFailureSettings{
		Enabled:                           true,
		RateLimitFirstWaitSeconds:         15,
		RateLimitNextWaitSeconds:          30,
		RateLimitNoAlternativeWaitSeconds: 45,
		RateLimitSwitchAfter:              3,
		RateLimitAvoidMinutes:             10,
		UnclearSwitchAfter:                2,
		AvoidMinutes:                      60,
	}
}

func (s UpstreamChargedFailureSettings) Validate() error {
	for _, field := range []struct {
		name            string
		value, min, max int
	}{
		{"rate_limit_first_wait_seconds", s.RateLimitFirstWaitSeconds, 0, 120},
		{"rate_limit_next_wait_seconds", s.RateLimitNextWaitSeconds, 0, 120},
		{"rate_limit_no_alternative_wait_seconds", s.RateLimitNoAlternativeWaitSeconds, 0, 120},
		{"rate_limit_switch_after", s.RateLimitSwitchAfter, 1, 10},
		{"rate_limit_avoid_minutes", s.RateLimitAvoidMinutes, 1, 1440},
		{"unclear_switch_after", s.UnclearSwitchAfter, 1, 10},
		{"avoid_minutes", s.AvoidMinutes, 1, 1440},
	} {
		if field.value < field.min || field.value > field.max {
			return fmt.Errorf("%s must be an integer between %d and %d", field.name, field.min, field.max)
		}
	}
	return nil
}

func ParseUpstreamChargedFailureSettings(raw []byte) (UpstreamChargedFailureSettings, error) {
	var settings UpstreamChargedFailureSettings
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return settings, fmt.Errorf("upstream_charged_failure must be an object")
	}
	// JSON null silently becomes zero when unmarshalling into an int or bool.
	for _, key := range []string{"enabled", "rate_limit_first_wait_seconds", "rate_limit_next_wait_seconds", "rate_limit_no_alternative_wait_seconds", "rate_limit_switch_after", "rate_limit_avoid_minutes", "unclear_switch_after", "avoid_minutes"} {
		if value, present := fields[key]; !present || string(value) == "null" {
			return settings, fmt.Errorf("%s is required", key)
		}
	}
	if err := json.Unmarshal(raw, &settings); err != nil {
		return settings, err
	}
	return settings, settings.Validate()
}

func parseUpstreamChargedFailureSettings(values map[string]string) UpstreamChargedFailureSettings {
	defaults := DefaultUpstreamChargedFailureSettings()
	raw, exists := values[SettingKeyUpstreamChargedFailure]
	if !exists {
		return defaults
	}
	settings, err := ParseUpstreamChargedFailureSettings([]byte(raw))
	if err != nil {
		defaults.Enabled = false
		return defaults
	}
	return settings
}

// cachedUpstreamChargedFailureSettings never refreshes settings from storage.
// The existing gateway forwarding path performs those reads.
func (s *SettingService) cachedUpstreamChargedFailureSettings() UpstreamChargedFailureSettings {
	if s == nil || s.settingRepo == nil {
		return UpstreamChargedFailureSettings{}
	}
	cached, _ := gatewayForwardingCache.Load().(*cachedGatewayForwardingSettings)
	if cached == nil || time.Now().UnixNano() >= cached.expiresAt {
		return UpstreamChargedFailureSettings{}
	}
	return cached.upstreamChargedFailure
}
