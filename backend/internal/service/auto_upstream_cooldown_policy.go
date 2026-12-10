package service

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

const SettingKeyAutoUpstreamCooldown = "auto_upstream_cooldown_settings"

var (
	ErrInvalidAutoCooldownPolicy = errors.New("invalid automatic cooldown settings")
	ErrAutoCooldownConflict      = errors.New("automatic cooldown settings revision changed")
)

type AutoCooldownParams struct {
	Enabled          bool `json:"enabled"`
	FailureThreshold int  `json:"failure_threshold"`
	WindowSeconds    int  `json:"window_seconds"`
	CooldownSeconds  int  `json:"cooldown_seconds"`
}

type AutoCooldownPolicy struct {
	AutoCooldownParams
	Revision    int64     `json:"revision"`
	EffectiveAt time.Time `json:"effective_at"`
}

type AutoCooldownRange struct {
	Min int `json:"min"`
	Max int `json:"max"`
}

type AutoCooldownSettingsView struct {
	Current AutoCooldownPolicy           `json:"current"`
	Preset  AutoCooldownParams           `json:"preset"`
	Ranges  map[string]AutoCooldownRange `json:"ranges"`
}

var autoCooldownPreset = AutoCooldownParams{FailureThreshold: 5, WindowSeconds: 120, CooldownSeconds: 60}

const (
	autoCooldownMinFailures = 2
	autoCooldownMaxFailures = 20
	autoCooldownMinWindow   = 30
	autoCooldownMaxWindow   = 300
	autoCooldownMinPause    = 15
	autoCooldownMaxPause    = 120
)

func (p AutoCooldownParams) Valid() bool {
	return p.FailureThreshold >= autoCooldownMinFailures && p.FailureThreshold <= autoCooldownMaxFailures &&
		p.WindowSeconds >= autoCooldownMinWindow && p.WindowSeconds <= autoCooldownMaxWindow &&
		p.CooldownSeconds >= autoCooldownMinPause && p.CooldownSeconds <= autoCooldownMaxPause
}

func NewAutoCooldownSettingsView(current AutoCooldownPolicy) AutoCooldownSettingsView {
	return AutoCooldownSettingsView{
		Current: current,
		Preset:  autoCooldownPreset,
		Ranges: map[string]AutoCooldownRange{
			"failure_threshold": {Min: autoCooldownMinFailures, Max: autoCooldownMaxFailures},
			"window_seconds":    {Min: autoCooldownMinWindow, Max: autoCooldownMaxWindow},
			"cooldown_seconds":  {Min: autoCooldownMinPause, Max: autoCooldownMaxPause},
		},
	}
}

func decodeAutoCooldownPolicy(raw string) (AutoCooldownPolicy, error) {
	if raw == "" {
		return AutoCooldownPolicy{AutoCooldownParams: autoCooldownPreset}, nil
	}
	var policy AutoCooldownPolicy
	if err := json.Unmarshal([]byte(raw), &policy); err != nil || !policy.Valid() ||
		policy.Revision <= 0 || policy.EffectiveAt.IsZero() {
		return AutoCooldownPolicy{AutoCooldownParams: autoCooldownPreset}, ErrInvalidAutoCooldownPolicy
	}
	return policy, nil
}

type autoCooldownSettingsWriter interface {
	CompareAndSetAutoCooldown(context.Context, int64, AutoCooldownParams) (string, error)
}

func (s *SettingService) UpdateAutoCooldown(ctx context.Context, base int64, p AutoCooldownParams) (AutoCooldownPolicy, error) {
	if base < 0 || !p.Valid() {
		return AutoCooldownPolicy{}, ErrInvalidAutoCooldownPolicy
	}
	writer, ok := s.settingRepo.(autoCooldownSettingsWriter)
	if !ok {
		return AutoCooldownPolicy{}, errors.New("automatic cooldown settings store unavailable")
	}
	raw, err := writer.CompareAndSetAutoCooldown(ctx, base, p)
	if err != nil {
		return AutoCooldownPolicy{}, err
	}
	return decodeAutoCooldownPolicy(raw)
}
