package service

import (
	"encoding/json"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

// UpstreamFailureRules is an admin-only projection of the settings already
// fetched in bulk. Do not query a runtime service or initialize the circuits.
type UpstreamFailureRules struct {
	OpenAI403 *Key403View           `json:"openai_403"`
	Model     modelFailureView      `json:"model"`
	Proxy     *proxyFailureView     `json:"proxy"`
	Transport *transportFailureView `json:"transport"`
	Health    *poolHealthView       `json:"health"`
}

type Key403View struct {
	Key403Policy
	Threshold     int `json:"threshold"`
	WindowMinutes int `json:"window_minutes"`
	PauseMinutes  int `json:"pause_minutes"`
}

func (p Key403Policy) View() Key403View {
	return Key403View{p, openAI403DisableThreshold, openAI403CounterWindowMinutes, openAI403CooldownMinutesDefault}
}

type modelFailureView struct {
	Second  int `json:"second_seconds"`
	Later   int `json:"later_seconds"`
	Observe int `json:"observe_minutes"`
}

type proxyFailureView struct {
	Enabled   bool `json:"enabled"`
	Threshold int  `json:"threshold"`
	Window    int  `json:"window_seconds"`
	Pause     int  `json:"pause_seconds"`
	Collapse  int  `json:"collapse_seconds"`
}

type transportFailureView struct {
	Enabled      bool `json:"enabled"`
	Reachability int  `json:"reachability_seconds"`
	ProxyAuth    int  `json:"proxy_auth_seconds"`
}

type poolHealthView struct {
	OpenAIAPIKeyHealthBreakerSettings
	IsDefault bool `json:"is_default"`
}

func newUpstreamFailureRules(values map[string]string, cfg *config.Config) UpstreamFailureRules {
	var rules UpstreamFailureRules
	if p := readKey403Policy(values); p != nil {
		view := p.View()
		rules.OpenAI403 = &view
	}
	rules.Model = modelFailureView{
		Second:  int(openAIModelTransientShortCooldown / time.Second),
		Later:   int(openAIModelTransientLongCooldown / time.Second),
		Observe: int(openAIModelTransientStreakTTL / time.Minute),
	}
	if cfg != nil {
		c := resolveOpenAIProxyStreamCircuitSettings(cfg)
		rules.Proxy = &proxyFailureView{
			Enabled: !c.disabled, Threshold: c.failureThreshold,
			Window: int(c.failureWindow / time.Second), Pause: int(c.quarantineTTL / time.Second),
			Collapse: int(c.collapseInterval / time.Second),
		}
		rules.Transport = &transportFailureView{
			Enabled:      !cfg.Gateway.DisableOpenAITransportErrorCooldown,
			Reachability: int(upstreamTransportReachability.cooldown() / time.Second),
			ProxyAuth:    int(upstreamTransportProxyAuth.cooldown() / time.Second),
		}
	}
	raw, exists := values[SettingKeyOpenAIAPIKeyHealthBreakerSettings]
	var stored *OpenAIAPIKeyHealthBreakerSettings
	if !exists || (json.Unmarshal([]byte(raw), &stored) == nil && stored != nil) {
		rules.Health = &poolHealthView{*normalizeOpenAIAPIKeyHealthBreakerSettings(stored), !exists}
	}
	return rules
}
