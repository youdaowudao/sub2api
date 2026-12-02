package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
)

const SettingKeyWSIngressSettings = "gateway_ws_ingress_settings"

const wsMiB = int64(1 << 20)
const wsGiB = int64(1 << 30)

// WSIngressOverrides is the single persisted, independently saved settings row.
// Nil fields inherit the already validated deployment defaults.
type WSIngressOverrides struct {
	Enabled                        *bool  `json:"enabled"`
	BudgetMode                     string `json:"budget_mode"`
	BudgetBytes                    *int64 `json:"budget_bytes"`
	FirstMessageTimeoutSeconds     *int   `json:"first_message_timeout_seconds"`
	ClientReadLimitBytes           *int64 `json:"client_read_limit_bytes"`
	MaxIngressConnectionsPerAPIKey *int   `json:"max_ingress_connections_per_api_key"`
}

type WSIngressConfig struct {
	Enabled                        bool   `json:"enabled"`
	BudgetMode                     string `json:"budget_mode"`
	BudgetBytes                    int64  `json:"budget_bytes"`
	FirstMessageTimeoutSeconds     int    `json:"first_message_timeout_seconds"`
	ClientReadLimitBytes           int64  `json:"client_read_limit_bytes"`
	MaxIngressConnectionsPerAPIKey int    `json:"max_ingress_connections_per_api_key"`
}

type WSIngressConfigView struct {
	Overrides            WSIngressOverrides `json:"overrides"`
	Deployment           WSIngressConfig    `json:"deployment"`
	Effective            WSIngressConfig    `json:"effective"`
	AutomaticBudgetBytes int64              `json:"automatic_budget_bytes"`
	ManualBudgetMaxBytes int64              `json:"manual_budget_max_bytes"`
	ConfigState          string             `json:"config_state"`
	ConfigError          string             `json:"config_error,omitempty"`
}

type WSIngressRuntimeStatus struct {
	SampledAt           time.Time `json:"sampled_at"`
	Enabled             bool      `json:"enabled"`
	ConfigState         string    `json:"config_state"`
	BudgetTotalBytes    int64     `json:"budget_total_bytes"`
	BudgetUsedBytes     int64     `json:"budget_used_bytes"`
	WSBudgetLimitBytes  int64     `json:"ws_budget_limit_bytes"`
	WSBudgetUsedBytes   int64     `json:"ws_budget_used_bytes"`
	OpenConnections     int64     `json:"open_connections"`
	WaitingFirstMessage int64     `json:"waiting_first_message"`
	WSBudgetDeniedTotal uint64    `json:"ws_budget_denied_total"`
}

func wsIngressDeploymentConfig(cfg *config.Config) WSIngressConfigView {
	base := WSIngressConfig{
		Enabled: true, BudgetMode: "manual",
		FirstMessageTimeoutSeconds: int(ResolveOpenAIWSClientFirstMessageTimeout(cfg) / time.Second),
		ClientReadLimitBytes:       ResolveOpenAIWSClientReadLimitBytes(cfg),
	}
	view := WSIngressConfigView{Overrides: WSIngressOverrides{BudgetMode: "inherit"}, AutomaticBudgetBytes: wsGiB, ConfigState: "ready"}
	if cfg != nil {
		base.BudgetBytes = cfg.Gateway.RequestBodyMemoryBudgetBytes
		base.MaxIngressConnectionsPerAPIKey = cfg.Gateway.OpenAIWS.MaxIngressConnectionsPerAPIKey
		if cfg.Gateway.RequestBodyMemoryBudgetAuto {
			base.BudgetMode = "auto"
		}
		if cfg.Gateway.RequestBodyMemoryAutoBudgetBytes > 0 {
			view.AutomaticBudgetBytes = cfg.Gateway.RequestBodyMemoryAutoBudgetBytes
		}
		if m := cfg.Gateway.RequestBodyMemoryDetectedLimitBytes; m > 0 {
			view.ManualBudgetMaxBytes = max(view.AutomaticBudgetBytes, int64(min(m/3, uint64(math.MaxInt64))))
		}
	}
	view.Deployment = base
	view.Effective = base
	return view
}

func cloneWSIngressPtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneWSIngressView(view WSIngressConfigView) WSIngressConfigView {
	o := &view.Overrides
	o.Enabled = cloneWSIngressPtr(o.Enabled)
	o.BudgetBytes = cloneWSIngressPtr(o.BudgetBytes)
	o.FirstMessageTimeoutSeconds = cloneWSIngressPtr(o.FirstMessageTimeoutSeconds)
	o.ClientReadLimitBytes = cloneWSIngressPtr(o.ClientReadLimitBytes)
	o.MaxIngressConnectionsPerAPIKey = cloneWSIngressPtr(o.MaxIngressConnectionsPerAPIKey)
	return view
}

// DecodeWSIngressOverrides checks the independent object. Stored old partial
// rows inherit missing fields; a save must explicitly supply all six fields.
func DecodeWSIngressOverrides(raw []byte, complete bool) (WSIngressOverrides, error) {
	var fields map[string]json.RawMessage
	var out WSIngressOverrides
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return out, errors.New("invalid WebSocket ingress settings object")
	}
	for k := range fields {
		switch k {
		case "enabled", "budget_mode", "budget_bytes", "first_message_timeout_seconds", "client_read_limit_bytes", "max_ingress_connections_per_api_key":
		default:
			return out, errors.New("invalid WebSocket ingress settings fields")
		}
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&out); err != nil {
		return out, errors.New("invalid WebSocket ingress settings fields")
	}
	if complete {
		for _, k := range []string{"enabled", "budget_mode", "budget_bytes", "first_message_timeout_seconds", "client_read_limit_bytes", "max_ingress_connections_per_api_key"} {
			if _, ok := fields[k]; !ok {
				return out, fmt.Errorf("missing WebSocket setting: %s", k)
			}
		}
	}
	if out.BudgetMode == "" {
		if complete {
			return out, errors.New("budget_mode must be inherit, auto or manual")
		}
		if _, exists := fields["budget_mode"]; exists {
			return out, errors.New("invalid budget_mode")
		}
		out.BudgetMode = "inherit"
	}
	return out, nil
}

func resolveWSIngressConfig(cfg *config.Config, o WSIngressOverrides) (WSIngressConfigView, error) {
	view := wsIngressDeploymentConfig(cfg)
	e := view.Deployment
	if o.BudgetMode == "" {
		o.BudgetMode = "inherit"
	}
	switch o.BudgetMode {
	case "inherit":
		if o.BudgetBytes != nil {
			return view, errors.New("budget_bytes must be null when inheriting")
		}
	case "auto":
		if o.BudgetBytes != nil {
			return view, errors.New("budget_bytes must be null in automatic mode")
		}
		e.BudgetBytes = view.AutomaticBudgetBytes
		e.BudgetMode = "auto"
	case "manual":
		if o.BudgetBytes == nil || *o.BudgetBytes < wsGiB || *o.BudgetBytes > view.ManualBudgetMaxBytes || *o.BudgetBytes%wsMiB != 0 {
			return view, fmt.Errorf("budget_bytes must be whole MiB between %d and %d bytes (manual mode requires a known memory limit)", wsGiB, view.ManualBudgetMaxBytes)
		}
		e.BudgetBytes = *o.BudgetBytes
		e.BudgetMode = "manual"
	default:
		return view, errors.New("budget_mode must be inherit, auto or manual")
	}
	if (e.BudgetBytes > 0) != (view.Deployment.BudgetBytes > 0) {
		return view, errors.New("正文预算保护的启禁必须修改部署配置并重启，不能热切换")
	}
	if o.Enabled != nil {
		e.Enabled = *o.Enabled
	}
	if o.FirstMessageTimeoutSeconds != nil {
		if *o.FirstMessageTimeoutSeconds < 1 || *o.FirstMessageTimeoutSeconds > 120 {
			return view, errors.New("first_message_timeout_seconds must be 1–120")
		}
		e.FirstMessageTimeoutSeconds = *o.FirstMessageTimeoutSeconds
	}
	if o.ClientReadLimitBytes != nil {
		v := *o.ClientReadLimitBytes
		if v < wsMiB || v > 64*wsMiB || v%wsMiB != 0 {
			return view, errors.New("client_read_limit_bytes must be 1–64 whole MiB")
		}
		e.ClientReadLimitBytes = v
	}
	if o.MaxIngressConnectionsPerAPIKey != nil {
		v := *o.MaxIngressConnectionsPerAPIKey
		if v < 1 || v > 64 {
			return view, errors.New("max_ingress_connections_per_api_key must be 1–64")
		}
		if view.Deployment.MaxIngressConnectionsPerAPIKey == 0 {
			return view, errors.New("连接保护的启禁必须修改部署配置并重启，不能热切换")
		}
		e.MaxIngressConnectionsPerAPIKey = v
	}
	if e.BudgetBytes > 0 && (o.BudgetMode != "inherit" || o.ClientReadLimitBytes != nil) {
		p, err := httputil.WSBodyReadCapacity(e.ClientReadLimitBytes)
		if err != nil || p > e.BudgetBytes/2 {
			return view, errors.New("正文预算的一半不足以读取一条配置上限消息")
		}
	}
	view.Overrides = o
	view.Effective = e
	return view, nil
}

// WSIngressAdmissionConfig returns one value snapshot for the new connection.
// Directly assembled legacy callers without Ops wiring use their original cfg.
func (s *OpenAIGatewayService) WSIngressAdmissionConfig(cfg *config.Config) WSIngressConfig {
	if s != nil {
		s.wsIngressMu.RLock()
		if s.wsIngressView != nil {
			e := s.wsIngressView.Effective
			s.wsIngressMu.RUnlock()
			return e
		}
		s.wsIngressMu.RUnlock()
	}
	return wsIngressDeploymentConfig(cfg).Effective
}

type wsIngressConfigContextKey struct{}

func WithWSIngressConfig(ctx context.Context, cfg WSIngressConfig) context.Context {
	return context.WithValue(ctx, wsIngressConfigContextKey{}, cfg)
}
func WSIngressReadLimit(ctx context.Context, cfg *config.Config) int64 {
	if ctx != nil {
		if v, ok := ctx.Value(wsIngressConfigContextKey{}).(WSIngressConfig); ok {
			return v.ClientReadLimitBytes
		}
	}
	return ResolveOpenAIWSClientReadLimitBytes(cfg)
}

func (s *OpenAIGatewayService) WSIngressConfigView() WSIngressConfigView {
	if s == nil {
		return wsIngressDeploymentConfig(nil)
	}
	s.wsIngressMu.RLock()
	defer s.wsIngressMu.RUnlock()
	if s.wsIngressView != nil {
		return cloneWSIngressView(*s.wsIngressView)
	}
	return wsIngressDeploymentConfig(s.cfg)
}

// Called only behind the cold Ops serialization lock, after persistence.
func (s *OpenAIGatewayService) publishWSIngressConfig(view WSIngressConfigView) {
	s.wsIngressMu.Lock()
	defer s.wsIngressMu.Unlock()
	// resolve rejects zero transitions, and the budget is always constructed
	// once from the same deployment defaults before its limit is changed.
	s.RequestBodyMemoryBudget().SetLimit(view.Effective.BudgetBytes)
	v := cloneWSIngressView(view)
	s.wsIngressView = &v
}

func (s *OpenAIGatewayService) markWSIngressConfigFailure() {
	s.wsIngressMu.Lock()
	defer s.wsIngressMu.Unlock()
	v := wsIngressDeploymentConfig(s.cfg)
	if s.wsIngressView != nil {
		v = *s.wsIngressView
	} else {
		v.Effective.Enabled = false
	}
	v.ConfigState = "degraded"
	v.ConfigError = "WebSocket ingress settings could not be loaded"
	s.wsIngressView = &v
}

// TrackWSIngressConnection tracks upgraded sockets, not usage records or turns.
// The callbacks are called by one handler goroutine; finish is idempotent.
func (s *OpenAIGatewayService) TrackWSIngressConnection() (firstDone func(), closed func()) {
	if s == nil {
		return func() {}, func() {}
	}
	s.wsIngressMu.Lock()
	s.wsIngressConnections++
	s.wsIngressWaiting++
	s.wsIngressMu.Unlock()
	waiting, open := true, true
	firstDone = func() {
		s.wsIngressMu.Lock()
		defer s.wsIngressMu.Unlock()
		if waiting {
			waiting = false
			s.wsIngressWaiting--
		}
	}
	closed = func() {
		s.wsIngressMu.Lock()
		defer s.wsIngressMu.Unlock()
		if waiting {
			waiting = false
			s.wsIngressWaiting--
		}
		if open {
			open = false
			s.wsIngressConnections--
		}
	}
	return firstDone, closed
}

func (s *OpenAIGatewayService) WSIngressRuntimeStatus() (WSIngressRuntimeStatus, error) {
	if s == nil || s.cfg == nil {
		return WSIngressRuntimeStatus{}, errors.New("WebSocket ingress runtime unavailable")
	}
	s.wsIngressMu.RLock()
	defer s.wsIngressMu.RUnlock()
	view := wsIngressDeploymentConfig(s.cfg)
	if s.wsIngressView != nil {
		view = *s.wsIngressView
	}
	b := s.RequestBodyMemoryBudget().Snapshot()
	return WSIngressRuntimeStatus{
		SampledAt: time.Now().UTC(), Enabled: view.Effective.Enabled, ConfigState: view.ConfigState,
		BudgetTotalBytes: b.Limit, BudgetUsedBytes: b.Used, WSBudgetLimitBytes: b.Limit / 2,
		WSBudgetUsedBytes: b.WSUsed, OpenConnections: s.wsIngressConnections, WaitingFirstMessage: s.wsIngressWaiting,
		WSBudgetDeniedTotal: b.WSDenied,
	}, nil
}

func (s *OpsService) WSIngressSettings() (WSIngressConfigView, error) {
	if s == nil || s.openAIGatewayService == nil || s.openAIGatewayService.cfg == nil {
		return WSIngressConfigView{}, errors.New("WebSocket ingress settings unavailable")
	}
	return s.openAIGatewayService.WSIngressConfigView(), nil
}

func (s *OpsService) WSIngressRuntimeStatus() (WSIngressRuntimeStatus, error) {
	if s == nil || s.openAIGatewayService == nil {
		return WSIngressRuntimeStatus{}, errors.New("WebSocket ingress runtime unavailable")
	}
	return s.openAIGatewayService.WSIngressRuntimeStatus()
}

// Validate and persist one row under the same lock as the existing settings
// refresh. No settings lookup runs on a business request.
func (s *OpsService) SaveWSIngressSettings(ctx context.Context, overrides WSIngressOverrides) (WSIngressConfigView, error) {
	if s == nil || s.settingRepo == nil || s.openAIGatewayService == nil || s.openAIGatewayService.cfg == nil {
		return WSIngressConfigView{}, ErrWSIngressSettingsUnavailable
	}
	s.runtimeSettingsMu.Lock()
	defer s.runtimeSettingsMu.Unlock()
	gateway := s.openAIGatewayService
	view, err := resolveWSIngressConfig(gateway.cfg, overrides)
	if err != nil {
		return WSIngressConfigView{}, fmt.Errorf("%w: %v", ErrWSIngressSettingsInvalid, err)
	}
	current := gateway.WSIngressConfigView()
	if current.ConfigState == "ready" && reflect.DeepEqual(current.Overrides, view.Overrides) {
		return current, nil
	}
	raw, err := json.Marshal(view.Overrides)
	if err != nil {
		return WSIngressConfigView{}, err
	}
	if err = s.settingRepo.Set(ctx, SettingKeyWSIngressSettings, string(raw)); err != nil {
		return WSIngressConfigView{}, err
	}
	gateway.publishWSIngressConfig(view)
	return view, nil
}

var ErrWSIngressSettingsInvalid = errors.New("invalid WebSocket ingress settings")
var ErrWSIngressSettingsUnavailable = errors.New("WebSocket ingress settings unavailable")
