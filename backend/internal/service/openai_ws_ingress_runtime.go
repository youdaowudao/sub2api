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
	Enabled                            *bool  `json:"enabled"`
	BudgetMode                         string `json:"budget_mode"`
	BudgetBytes                        *int64 `json:"budget_bytes"`
	WSBudgetBytes                      *int64 `json:"ws_budget_bytes,omitempty"`
	WSConnectionBudgetBytes            *int64 `json:"ws_connection_budget_bytes,omitempty"`
	WSUserBudgetBytes                  *int64 `json:"ws_user_budget_bytes,omitempty"`
	FirstMessageTimeoutSeconds         *int   `json:"first_message_timeout_seconds"`
	ClientReadLimitBytes               *int64 `json:"client_read_limit_bytes"`
	MaxIngressConnectionsPerAPIKey     *int   `json:"max_ingress_connections_per_api_key"`
	KeyConnectionFollowUserConcurrency *bool  `json:"key_connection_follow_user_concurrency,omitempty"`
	// Presence is needed only when saving a legacy client's complete object.
	decodedComplete, hasWSBudget, hasConnectionBudget, hasUserBudget, hasKeyMode bool
}

type WSIngressConfig struct {
	Enabled                            bool   `json:"enabled"`
	BudgetMode                         string `json:"budget_mode"`
	BudgetBytes                        int64  `json:"budget_bytes"`
	WSBudgetBytes                      int64  `json:"ws_budget_bytes"`
	WSConnectionBudgetBytes            int64  `json:"ws_connection_budget_bytes"`
	WSUserBudgetBytes                  int64  `json:"ws_user_budget_bytes"`
	FirstMessageTimeoutSeconds         int    `json:"first_message_timeout_seconds"`
	ClientReadLimitBytes               int64  `json:"client_read_limit_bytes"`
	MaxIngressConnectionsPerAPIKey     int    `json:"max_ingress_connections_per_api_key"`
	KeyConnectionFollowUserConcurrency bool   `json:"key_connection_follow_user_concurrency"`
}

type WSIngressConfigView struct {
	Overrides                      WSIngressOverrides `json:"overrides"`
	Deployment                     WSIngressConfig    `json:"deployment"`
	Effective                      WSIngressConfig    `json:"effective"`
	AutomaticBudgetBytes           int64              `json:"automatic_budget_bytes"`
	ManualBudgetMaxBytes           int64              `json:"manual_budget_max_bytes"`
	DefaultWSBudgetBytes           int64              `json:"default_ws_budget_bytes"`
	DefaultWSConnectionBudgetBytes int64              `json:"default_ws_connection_budget_bytes"`
	DefaultWSUserBudgetBytes       int64              `json:"default_ws_user_budget_bytes"`
	DetectedMemoryLimitBytes       uint64             `json:"detected_memory_limit_bytes"`
	HTTPBodyLimitBytes             int64              `json:"http_body_limit_bytes"`
	MessageLimitMaxBytes           int64              `json:"message_limit_max_bytes"`
	ConfigState                    string             `json:"config_state"`
	ConfigError                    string             `json:"config_error,omitempty"`
}

type WSIngressRuntimeStatus struct {
	AcceptedConnectionsTotal     uint64                       `json:"accepted_connections_total"`
	MessageSizeClosesTotal       uint64                       `json:"message_size_closes_total"`
	HTTPBridgeRoundsTotal        uint64                       `json:"http_bridge_rounds_total"`
	RetryMetrics                 OpenAIWSRetryMetricsSnapshot `json:"retry_metrics"`
	SampledAt                    time.Time                    `json:"sampled_at"`
	Enabled                      bool                         `json:"enabled"`
	ConfigState                  string                       `json:"config_state"`
	BudgetTotalBytes             int64                        `json:"budget_total_bytes"`
	BudgetUsedBytes              int64                        `json:"budget_used_bytes"`
	WSBudgetLimitBytes           int64                        `json:"ws_budget_limit_bytes"`
	WSBudgetUsedBytes            int64                        `json:"ws_budget_used_bytes"`
	WSConnectionBudgetLimitBytes int64                        `json:"ws_connection_budget_limit_bytes"`
	WSUserBudgetLimitBytes       int64                        `json:"ws_user_budget_limit_bytes"`
	OpenConnections              int64                        `json:"open_connections"`
	WaitingFirstMessage          int64                        `json:"waiting_first_message"`
	WSBudgetDeniedTotal          uint64                       `json:"ws_budget_denied_total"`
}

const (
	wsDefaultTotal            = 3 * wsGiB
	wsDefaultBudget           = 2 * wsGiB
	wsDefaultConnectionBudget = 768 * wsMiB
	wsDefaultUserBudget       = wsGiB
	maxWSKeyConnections       = int64(9007199254740991)
)

// Missing inner limits in a legacy row retain its ability to read a message
// at the configured limit. Explicit new settings use the joint isolation rule.
func wsIngressInheritedLimits(ws, readLimit int64) (connection, user int64) {
	if ws <= 0 {
		return 0, 0
	}
	p, err := httputil.WSBodyReadCapacity(readLimit)
	if err != nil {
		return ws, ws
	}
	if p > ws/2 {
		connection = min(ws, p)
		return connection, connection
	}
	connection = max(p, min(wsDefaultConnectionBudget, ws/2))
	user = max(connection, min(wsDefaultUserBudget, ws-connection))
	return
}

func wsIngressMessageMax(e WSIngressConfig, deployment WSIngressConfig, httpLimit int64) int64 {
	if e.BudgetBytes <= 0 {
		return max(httpLimit, 64*wsMiB, deployment.ClientReadLimitBytes) / wsMiB * wsMiB
	}
	limit := min(e.WSBudgetBytes, e.WSConnectionBudgetBytes, e.WSUserBudgetBytes)
	var lo int64
	hi := limit / (2 * wsMiB)
	for lo < hi {
		mid := lo + (hi-lo+1)/2
		p, err := httputil.WSBodyReadCapacity(mid * wsMiB)
		if err != nil || p > limit {
			hi = mid - 1
		} else {
			lo = mid
		}
	}
	return lo * wsMiB
}

func wsIngressDeploymentConfig(cfg *config.Config) WSIngressConfigView {
	base := WSIngressConfig{
		Enabled: true, BudgetMode: "manual",
		FirstMessageTimeoutSeconds: int(ResolveOpenAIWSClientFirstMessageTimeout(cfg) / time.Second),
		ClientReadLimitBytes:       ResolveOpenAIWSClientReadLimitBytes(cfg),
	}
	view := WSIngressConfigView{
		Overrides:            WSIngressOverrides{BudgetMode: "inherit"},
		AutomaticBudgetBytes: wsDefaultTotal, DefaultWSBudgetBytes: wsDefaultBudget,
		DefaultWSConnectionBudgetBytes: wsDefaultConnectionBudget, DefaultWSUserBudgetBytes: wsDefaultUserBudget,
		HTTPBodyLimitBytes: 256 * wsMiB, ConfigState: "ready",
	}
	if cfg != nil {
		base.BudgetBytes = cfg.Gateway.RequestBodyMemoryBudgetBytes
		base.MaxIngressConnectionsPerAPIKey = cfg.Gateway.OpenAIWS.MaxIngressConnectionsPerAPIKey
		base.KeyConnectionFollowUserConcurrency = cfg.Gateway.OpenAIWS.KeyConnectionFollowUserConcurrency && base.MaxIngressConnectionsPerAPIKey > 0
		base.WSBudgetBytes = base.BudgetBytes / 2
		if cfg.Gateway.RequestBodyMemoryBudgetAuto {
			base.BudgetMode = "auto"
			if base.BudgetBytes > 0 {
				base.WSBudgetBytes = min(wsDefaultBudget, base.BudgetBytes)
			}
		}
		if m := cfg.Gateway.RequestBodyMemoryDetectedLimitBytes; m > 0 {
			view.DetectedMemoryLimitBytes = m
			// Retain the old 1GiB minimum manual ceiling on tiny hosts. Compute
			// floor(2*m/3) without overflowing the detected uint64.
			view.ManualBudgetMaxBytes = max(wsGiB, int64(min(2*(m/3)+2*(m%3)/3, uint64(math.MaxInt64))))
		}
		if cfg.Gateway.MaxBodySize > 0 {
			view.HTTPBodyLimitBytes = cfg.Gateway.MaxBodySize
		}
		if cfg.Server.MaxRequestBodySize > 0 {
			view.HTTPBodyLimitBytes = min(view.HTTPBodyLimitBytes, cfg.Server.MaxRequestBodySize)
		}
	}
	base.WSConnectionBudgetBytes, base.WSUserBudgetBytes = wsIngressInheritedLimits(base.WSBudgetBytes, base.ClientReadLimitBytes)
	view.Deployment = base
	view.Effective = base
	view.MessageLimitMaxBytes = wsIngressMessageMax(base, base, view.HTTPBodyLimitBytes)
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
	o.WSBudgetBytes = cloneWSIngressPtr(o.WSBudgetBytes)
	o.WSConnectionBudgetBytes = cloneWSIngressPtr(o.WSConnectionBudgetBytes)
	o.WSUserBudgetBytes = cloneWSIngressPtr(o.WSUserBudgetBytes)
	o.KeyConnectionFollowUserConcurrency = cloneWSIngressPtr(o.KeyConnectionFollowUserConcurrency)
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
		case "enabled", "budget_mode", "budget_bytes", "first_message_timeout_seconds", "client_read_limit_bytes", "max_ingress_connections_per_api_key", "ws_budget_bytes", "ws_connection_budget_bytes", "ws_user_budget_bytes", "key_connection_follow_user_concurrency":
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
		out.decodedComplete = true
		_, out.hasWSBudget = fields["ws_budget_bytes"]
		_, out.hasConnectionBudget = fields["ws_connection_budget_bytes"]
		_, out.hasUserBudget = fields["ws_user_budget_bytes"]
		_, out.hasKeyMode = fields["key_connection_follow_user_concurrency"]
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
		e.WSBudgetBytes = view.DefaultWSBudgetBytes
		e.BudgetMode = "auto"
	case "manual":
		if o.BudgetBytes == nil || *o.BudgetBytes < wsMiB || *o.BudgetBytes > view.ManualBudgetMaxBytes || *o.BudgetBytes%wsMiB != 0 {
			return view, fmt.Errorf("budget_bytes must be whole MiB between %d and %d bytes (manual mode requires a known memory limit)", wsMiB, view.ManualBudgetMaxBytes)
		}
		e.BudgetBytes = *o.BudgetBytes
		e.WSBudgetBytes = e.BudgetBytes / 2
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
		if v < wsMiB || v%wsMiB != 0 {
			return view, errors.New("client_read_limit_bytes must be positive whole MiB")
		}
		e.ClientReadLimitBytes = v
	}
	if o.KeyConnectionFollowUserConcurrency != nil {
		e.KeyConnectionFollowUserConcurrency = *o.KeyConnectionFollowUserConcurrency
		if e.KeyConnectionFollowUserConcurrency {
			if o.MaxIngressConnectionsPerAPIKey != nil {
				return view, errors.New("fixed connection count must be null in automatic mode")
			}
			e.MaxIngressConnectionsPerAPIKey = 64
		} else if o.MaxIngressConnectionsPerAPIKey == nil {
			return view, errors.New("fixed connection count is required")
		}
	}
	if o.MaxIngressConnectionsPerAPIKey != nil {
		v := *o.MaxIngressConnectionsPerAPIKey
		if v < 1 || int64(v) > maxWSKeyConnections {
			return view, errors.New("max_ingress_connections_per_api_key must be a positive safe integer")
		}
		e.KeyConnectionFollowUserConcurrency = false
		e.MaxIngressConnectionsPerAPIKey = v
	}
	if view.Deployment.MaxIngressConnectionsPerAPIKey == 0 && (o.MaxIngressConnectionsPerAPIKey != nil || o.KeyConnectionFollowUserConcurrency != nil) {
		return view, errors.New("连接保护的启禁必须修改部署配置并重启，不能热切换")
	}
	if o.WSBudgetBytes != nil {
		e.WSBudgetBytes = *o.WSBudgetBytes
		if e.WSBudgetBytes <= 0 || e.WSBudgetBytes > e.BudgetBytes || e.WSBudgetBytes%wsMiB != 0 {
			return view, errors.New("ws_budget_bytes must be positive whole MiB within total budget")
		}
	}
	e.WSConnectionBudgetBytes, e.WSUserBudgetBytes = wsIngressInheritedLimits(e.WSBudgetBytes, e.ClientReadLimitBytes)
	if o.WSConnectionBudgetBytes != nil {
		e.WSConnectionBudgetBytes = *o.WSConnectionBudgetBytes
		if e.WSConnectionBudgetBytes <= 0 || e.WSConnectionBudgetBytes%wsMiB != 0 {
			return view, errors.New("ws_connection_budget_bytes must be positive whole MiB")
		}
	}
	if o.WSUserBudgetBytes != nil {
		e.WSUserBudgetBytes = *o.WSUserBudgetBytes
		if e.WSUserBudgetBytes <= 0 || e.WSUserBudgetBytes%wsMiB != 0 {
			return view, errors.New("ws_user_budget_bytes must be positive whole MiB")
		}
	}
	if e.WSConnectionBudgetBytes > e.WSUserBudgetBytes || e.WSUserBudgetBytes > e.WSBudgetBytes {
		return view, errors.New("connection and user budgets must fit within the WS budget")
	}
	if (o.WSConnectionBudgetBytes != nil || o.WSUserBudgetBytes != nil || o.WSBudgetBytes != nil) && e.WSUserBudgetBytes > e.WSBudgetBytes-e.WSConnectionBudgetBytes {
		return view, errors.New("WS budget must leave capacity for another connection after a user reaches their limit")
	}
	if e.BudgetBytes > 0 && (o.BudgetMode != "inherit" || o.ClientReadLimitBytes != nil || o.WSBudgetBytes != nil || o.WSConnectionBudgetBytes != nil || o.WSUserBudgetBytes != nil) {
		p, err := httputil.WSBodyReadCapacity(e.ClientReadLimitBytes)
		if err != nil || p > min(e.WSBudgetBytes, e.WSConnectionBudgetBytes, e.WSUserBudgetBytes) {
			return view, fmt.Errorf("message read capacity %d exceeds WS(%d), connection(%d) or user(%d) budget", p, e.WSBudgetBytes, e.WSConnectionBudgetBytes, e.WSUserBudgetBytes)
		}
	}
	view.MessageLimitMaxBytes = wsIngressMessageMax(e, view.Deployment, view.HTTPBodyLimitBytes)
	if e.BudgetBytes == 0 && o.ClientReadLimitBytes != nil && e.ClientReadLimitBytes > view.MessageLimitMaxBytes {
		return view, errors.New("message limit exceeds the configured unbudgeted read limit")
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
func (s *OpenAIGatewayService) publishWSIngressConfig(view WSIngressConfigView) bool {
	s.wsIngressMu.Lock()
	defer s.wsIngressMu.Unlock()
	// resolve rejects zero transitions, and the budget is always constructed
	// once from the same deployment defaults before its limit is changed.
	e := view.Effective
	if !s.RequestBodyMemoryBudget().SetLimits(e.BudgetBytes, e.WSBudgetBytes, e.WSConnectionBudgetBytes, e.WSUserBudgetBytes) {
		return false
	}
	v := cloneWSIngressView(view)
	s.wsIngressView = &v
	return true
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
	s.wsIngressAccepted++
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
		AcceptedConnectionsTotal: s.wsIngressAccepted, MessageSizeClosesTotal: s.wsIngressSizeClosed, HTTPBridgeRoundsTotal: s.wsIngressBridgeRounds, RetryMetrics: s.SnapshotOpenAIWSRetryMetrics(),
		SampledAt: time.Now().UTC(), Enabled: view.Effective.Enabled, ConfigState: view.ConfigState,
		BudgetTotalBytes: b.Limit, BudgetUsedBytes: b.Used, WSBudgetLimitBytes: b.WSLimit,
		WSConnectionBudgetLimitBytes: b.ConnectionLimit, WSUserBudgetLimitBytes: b.UserWSLimit,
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
	current := gateway.WSIngressConfigView()
	// Old clients only send the six original fields. Retain explicit independent
	// quotas and the connection mode rather than silently clearing them.
	if overrides.decodedComplete {
		if !overrides.hasWSBudget {
			overrides.WSBudgetBytes = current.Overrides.WSBudgetBytes
		}
		if !overrides.hasConnectionBudget {
			overrides.WSConnectionBudgetBytes = current.Overrides.WSConnectionBudgetBytes
		}
		if !overrides.hasUserBudget {
			overrides.WSUserBudgetBytes = current.Overrides.WSUserBudgetBytes
		}
		if !overrides.hasKeyMode && reflect.DeepEqual(overrides.MaxIngressConnectionsPerAPIKey, current.Overrides.MaxIngressConnectionsPerAPIKey) {
			overrides.KeyConnectionFollowUserConcurrency = current.Overrides.KeyConnectionFollowUserConcurrency
		}
		if overrides.hasWSBudget && overrides.WSBudgetBytes == nil && overrides.BudgetMode == "manual" {
			return WSIngressConfigView{}, fmt.Errorf("%w: manual WS budget requires an explicit ws_budget_bytes", ErrWSIngressSettingsInvalid)
		}
	}
	overrides.decodedComplete, overrides.hasWSBudget, overrides.hasConnectionBudget, overrides.hasUserBudget, overrides.hasKeyMode = false, false, false, false, false
	view, err := resolveWSIngressConfig(gateway.cfg, overrides)
	if err != nil {
		return WSIngressConfigView{}, fmt.Errorf("%w: %v", ErrWSIngressSettingsInvalid, err)
	}
	e := view.Effective
	if e.WSUserBudgetBytes > e.WSBudgetBytes-e.WSConnectionBudgetBytes && (e.BudgetBytes != current.Effective.BudgetBytes || e.WSBudgetBytes != current.Effective.WSBudgetBytes || e.ClientReadLimitBytes != current.Effective.ClientReadLimitBytes) {
		return WSIngressConfigView{}, fmt.Errorf("%w: WS budget must leave capacity for another connection after a user reaches their limit", ErrWSIngressSettingsInvalid)
	}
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
	if !gateway.publishWSIngressConfig(view) {
		gateway.markWSIngressConfigFailure()
		return WSIngressConfigView{}, ErrWSIngressSettingsNotApplied
	}
	return view, nil
}

var ErrWSIngressSettingsInvalid = errors.New("invalid WebSocket ingress settings")
var ErrWSIngressSettingsUnavailable = errors.New("WebSocket ingress settings unavailable")
var ErrWSIngressSettingsNotApplied = errors.New("WebSocket ingress settings saved but not applied")

func (s *OpenAIGatewayService) RecordWSIngressSizeClose() {
	s.wsIngressMu.Lock()
	s.wsIngressSizeClosed++
	s.wsIngressMu.Unlock()
}
func (s *OpenAIGatewayService) recordWSIngressBridgeRound() {
	s.wsIngressMu.Lock()
	s.wsIngressBridgeRounds++
	s.wsIngressMu.Unlock()
}
