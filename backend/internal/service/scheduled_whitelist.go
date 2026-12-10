package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/tidwall/gjson"
)

const ScheduledWhitelistExtraKey = "scheduled_whitelist_test"

var ErrWhitelistTestStale = infraerrors.Conflict("WHITELIST_TEST_STALE", "测试结果已过期或账号配置已变化，请重新测试后应用筛选")

const (
	ScheduledTestSingle            = "single"
	ScheduledTestWhitelistPeriodic = "whitelist_periodic"
	ScheduledTestWhitelistManual   = "whitelist_manual"
)

type WhitelistTestPause struct {
	PlanID int64     `json:"plan_id"`
	RunID  string    `json:"run_id"`
	At     time.Time `json:"at"`
	Reason string    `json:"reason"`
}

type ScheduledWhitelistState struct {
	ScopeRevision string                        `json:"scope_revision"`
	Paused        map[string]WhitelistTestPause `json:"paused,omitempty"`
}

func NewWhitelistTestToken() string {
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}

func DecodeScheduledWhitelistState(value any) ScheduledWhitelistState {
	var state ScheduledWhitelistState
	if value != nil {
		if raw, err := json.Marshal(value); err == nil {
			_ = json.Unmarshal(raw, &state)
		}
	}
	if state.Paused == nil {
		state.Paused = map[string]WhitelistTestPause{}
	}
	return state
}

func (a *Account) ScheduledWhitelistState() ScheduledWhitelistState {
	if a == nil {
		return DecodeScheduledWhitelistState(nil)
	}
	return DecodeScheduledWhitelistState(a.Extra[ScheduledWhitelistExtraKey])
}

func IsConcreteSavedWhitelistModel(credentials map[string]any, model string) bool {
	return model != "" && strings.TrimSpace(model) == model && !strings.Contains(model, "*") && !strings.Contains(model, "://") && rawGeminiPrimary(credentials, model) == model
}

func (a *Account) IsScheduledWhitelistPaused(model string) bool {
	if a == nil {
		return false
	}
	raw := a.Extra[ScheduledWhitelistExtraKey]
	if raw == nil {
		return false
	}
	// Full and projected snapshots carry the same keys; no JSON conversion
	// or allocation on normal scheduling paths.
	var exists bool
	if state, ok := raw.(map[string]any); ok {
		switch paused := state["paused"].(type) {
		case map[string]any:
			_, exists = paused[model]
		case map[string]WhitelistTestPause:
			_, exists = paused[model]
		}

	} else {
		_, exists = a.ScheduledWhitelistState().Paused[model]
	}
	if !exists {
		return false
	}
	return WhitelistCanPauseModel(a, model) && (!a.IsOpenAI() || !a.IsOpenAIPassthroughEnabled() || a.IsOpenAIPassthroughModelFilterEnabled())
}

func savedWhitelistModels(a *Account) []string {
	if a == nil {
		return nil
	}
	raw := a.Credentials["model_mapping"]
	var candidates []string
	switch mapping := raw.(type) {
	case map[string]any:
		for model := range mapping {
			candidates = append(candidates, model)
		}
	case map[string]string:
		for model := range mapping {
			candidates = append(candidates, model)
		}
	}
	sort.Strings(candidates)
	var order []string
	switch value := a.Credentials["model_mapping_order"].(type) {
	case []string:
		order = append(order, value...)
	case []any:
		for _, item := range value {
			if model, ok := item.(string); ok {
				order = append(order, model)
			}
		}
	}
	seen := map[string]bool{}
	models := make([]string, 0)
	for _, model := range append(order, candidates...) {
		if seen[model] || rawGeminiPrimary(a.Credentials, model) != model || model == "" {
			continue
		}
		seen[model] = true
		models = append(models, model)
	}
	return models
}

func whitelistTextDefinitionAllowed(a *Account, model string) bool {
	return whitelistTextTestAccountAllowed(a, model) && IsConcreteSavedWhitelistModel(a.Credentials, model)
}

func whitelistTextTestAccountAllowed(a *Account, model string) bool {
	if a == nil || a.IsCredentialShadow() || a.IsSyntheticUITest() || a.IsTypeSafe() || a.IsOpenAIVideoRelayDedicated() || a.IsOpenAIAgentIdentity() {
		return false
	}
	if a.IsOpenAI() && a.IsOpenAIPassthroughEnabled() && !a.IsOpenAIPassthroughModelFilterEnabled() {
		return false
	}
	// A strict test must prove both the actual stored model and the
	// credential used at dispatch. Generated cloud credentials cannot be
	// directly compared with the saved credential in this mode.
	if a.Type != AccountTypeAPIKey && !a.IsOAuth() && !a.IsBedrockAPIKey() {
		return false
	}
	if a.Platform == PlatformAntigravity && a.Type != AccountTypeAPIKey {
		return false
	}
	if a.IsOpenCodeGo() && IsOpenCodeUnsupportedModel(model) {
		return false
	}
	if GroupProbeModelReason(a.Platform, model) != "" || isOpenAIQuickSpeechTarget(model) {
		return false
	}

	return true
}

// The actual probe must already have its configured proxy loaded. Saving
// unchanged account configuration may intentionally omit the loaded relation;
// the persisted model eligibility must not depend on that temporary object.
func whitelistTextModelAllowed(a *Account, model string) bool {
	return whitelistTextDefinitionAllowed(a, model) && (a.ProxyID == nil || a.Proxy != nil)
}

func WhitelistTextTestModels(a *Account) []string {
	var models []string
	for _, model := range savedWhitelistModels(a) {
		if whitelistTextModelAllowed(a, model) {
			models = append(models, model)
		}
	}
	return models
}

func WhitelistBatchModels(a *Account) []WhitelistModelResult {
	saved := savedWhitelistModels(a)
	rows := make([]WhitelistModelResult, 0, len(saved))
	for _, model := range saved {
		status := "skipped"
		if whitelistTextModelAllowed(a, model) {
			status = "pending"
		}
		reason := ""
		if status == "skipped" {
			reason = "不是当前已保存且可验证的具体文本测试目标，保留不变"
		}
		rows = append(rows, WhitelistModelResult{Model: model, Status: status, Reason: reason})
	}
	return rows
}

func WhitelistCanPauseModel(a *Account, model string) bool {
	if a == nil || !IsConcreteSavedWhitelistModel(a.Credentials, model) {
		return false
	}
	if a.Platform == PlatformGemini {
		cfg := a.geminiFallbackConfig(model)
		if cfg.enabled && len(cfg.targets) > 0 {
			return false
		}
	}
	return true
}

// WhitelistConnectionProof never leaves the server in a public DTO. It is
// compared on a strictly loaded account; a changed connection invalidates
// results rather than assuming credentials are equivalent.
var whitelistConnectionExtraKeys = []string{
	"enable_tls_fingerprint", "tls_fingerprint_profile_id",
	"openai_passthrough", "openai_oauth_passthrough", "openai_passthrough_model_filter",
	"openai_responses_mode", "anthropic_apikey_auth_scheme",
}

func WhitelistConnectionExtraKeys() []string { return slices.Clone(whitelistConnectionExtraKeys) }

// WhitelistConnectionIdentity excludes model definitions, since manual filtering
// changes them by design. Proxy ID still participates in the saved identity.
func WhitelistConnectionIdentity(a *Account) string {
	return whitelistConnectionDigest(a, false, false)
}

func WhitelistConnectionProof(a *Account) string {
	return whitelistConnectionDigest(a, true, true)
}
func whitelistConnectionDigest(a *Account, mappings, proxyDetails bool) string {
	if a == nil {
		return ""
	}
	credentials := make(map[string]any, len(a.Credentials))
	for key, value := range a.Credentials {
		// Compact is a separate original test mode. Its optional empty maps
		// (and changes to those maps) cannot alter regular text dispatch.
		if key == "compact_model_mapping" || key == "compact_model_mapping_order" {
			continue
		}
		if !mappings && slices.Contains(whitelistDefinitionKeys, key) {
			continue
		}
		credentials[key] = value
	}
	extra := map[string]any{}
	for _, key := range whitelistConnectionExtraKeys {
		if v, ok := a.Extra[key]; ok {
			extra[key] = v
		}
	}
	// Observed capability can alter the actual protocol, so bind it to
	// a probe, but don't treat ordinary saves of a stale observation as a
	// user connection configuration change that releases paused models.
	if proxyDetails {
		if v, ok := a.Extra["openai_responses_supported"]; ok {
			extra["openai_responses_supported"] = v
		}
	}
	var proxy any
	if proxyDetails && a.Proxy != nil {
		p := a.Proxy
		proxy = []any{p.ID, p.Protocol, p.Host, p.Port, p.Username, p.Password, p.Status}
	}
	raw, err := json.Marshal(struct {
		Platform    string
		Type        string
		Credentials map[string]any
		Extra       map[string]any
		ProxyID     *int64
		Proxy       any
	}{a.Platform, a.Type, credentials, extra, a.ProxyID, proxy})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

var whitelistDefinitionKeys = []string{"model_mapping", "model_mapping_order", GeminiModelFallbacksKey}

func ReconcileScheduledWhitelistState(old, next *Account) ScheduledWhitelistState {
	state := old.ScheduledWhitelistState()
	if state.ScopeRevision == "" {
		state.ScopeRevision = NewWhitelistTestToken()
	}
	if WhitelistConnectionIdentity(old) != WhitelistConnectionIdentity(next) {
		state.ScopeRevision = NewWhitelistTestToken()
		clear(state.Paused)
		return state
	}
	for _, key := range whitelistDefinitionKeys {
		x, _ := json.Marshal(old.Credentials[key])
		y, _ := json.Marshal(next.Credentials[key])
		if string(x) != string(y) {
			state.ScopeRevision = NewWhitelistTestToken()
			break
		}
	}
	for model := range state.Paused {
		if !WhitelistCanPauseModel(next, model) || !whitelistTextDefinitionAllowed(next, model) {
			delete(state.Paused, model)
		}
	}
	return state
}

type WhitelistAttempt struct {
	Status     string    `json:"status"`
	Model      string    `json:"actual_model,omitempty"`
	Error      string    `json:"error,omitempty"`
	ElapsedMS  int64     `json:"elapsed_ms"`
	FinishedAt time.Time `json:"finished_at"`
	WireProof  string    `json:"wire_proof,omitempty"` // internal actual protocol proof, never projected to UI
	StopReason string    `json:"-"`                    // observed while loading the saved account; not model evidence
}
type WhitelistModelResult struct {
	Model           string             `json:"model"`
	Attempts        []WhitelistAttempt `json:"attempts,omitempty"`
	Status          string             `json:"status"`
	RetryAt         *time.Time         `json:"retry_at,omitempty"`
	Action          string             `json:"action,omitempty"`
	Reason          string             `json:"reason,omitempty"`
	ReasonCode      string             `json:"reason_code,omitempty"`      // Set on the view for built-in draft reasons.
	PreviewProtocol *string            `json:"preview_protocol,omitempty"` // An empty string still identifies a draft preview.
}
type WhitelistBatchState struct {
	RunID           string                 `json:"run_id"`
	ScopeRevision   string                 `json:"scope_revision"`
	ConnectionProof string                 `json:"connection_proof"`
	StartedAt       time.Time              `json:"started_at"`
	Models          []WhitelistModelResult `json:"models"`
	PausePolicy     map[string]string      `json:"pause_policy,omitempty"`
	LeaseToken      string                 `json:"lease_token,omitempty"`
	LeaseUntil      *time.Time             `json:"lease_until,omitempty"`
	InFlight        string                 `json:"in_flight,omitempty"`
	Cancelled       bool                   `json:"cancelled,omitempty"`
	Remove          bool                   `json:"remove,omitempty"`
	Concurrency     int                    `json:"concurrency,omitempty"`
	InFlightModels  []string               `json:"in_flight_models,omitempty"`
	StopReason      string                 `json:"stop_reason,omitempty"`
}

const (
	WhitelistStopUserRequested        = "user_requested"
	WhitelistStopConfigurationChanged = "configuration_changed"
	WhitelistStopConnectionChanged    = "connection_changed"
)

// ActiveWhitelistModels accepts both stored formats during an upgrade. A new
// manual round writes only the collection; old/periodic rounds keep the scalar.
func ActiveWhitelistModels(b *WhitelistBatchState) []string {
	if b == nil {
		return nil
	}
	models := make([]string, 0, len(b.InFlightModels)+1)
	seen := make(map[string]bool, cap(models))
	for _, model := range append([]string{b.InFlight}, b.InFlightModels...) {
		if model != "" && !seen[model] {
			seen[model] = true
			models = append(models, model)
		}
	}
	return models
}

func HasWhitelistInFlight(b *WhitelistBatchState) bool { return len(ActiveWhitelistModels(b)) != 0 }

func HasLiveWhitelistLease(b *WhitelistBatchState, now time.Time) bool {
	return b != nil && b.LeaseUntil != nil && b.LeaseUntil.After(now)
}

func (b *WhitelistBatchState) RequestStop(reason string) {
	if b == nil || b.Cancelled {
		return // the first committed reason wins; do not invent a reason for old data
	}
	b.Cancelled = true
	b.StopReason = reason
}

func WhitelistConfigurationStopReason(a *Account, b *WhitelistBatchState) string {
	if a == nil || b == nil || a.ScheduledWhitelistState().ScopeRevision != strings.TrimPrefix(b.ScopeRevision, draftWhitelistScopePrefix) {
		return WhitelistStopConfigurationChanged
	}
	if WhitelistConnectionProof(a) != b.ConnectionProof {
		return WhitelistStopConnectionChanged
	}
	return ""
}

// NextAvailable never selects an already claimed item. Unknown is terminal,
// and first failures remain due no earlier than their persisted retry_at.
func (b *WhitelistBatchState) NextAvailable(now time.Time) (int, *time.Time) {
	if b == nil || b.Cancelled {
		return -1, nil
	}
	active := make(map[string]bool)
	for _, model := range ActiveWhitelistModels(b) {
		active[model] = true
	}
	for i := range b.Models {
		if b.Models[i].Status == "pending" && !active[b.Models[i].Model] {
			return i, nil
		}
	}
	var earliest *time.Time
	for i := range b.Models {
		row := &b.Models[i]
		if row.Status != "waiting_retry" || row.RetryAt == nil || active[row.Model] {
			continue
		}
		if !row.RetryAt.After(now) {
			return i, nil
		}
		if earliest == nil || row.RetryAt.Before(*earliest) {
			at := *row.RetryAt
			earliest = &at
		}
	}
	return -1, earliest
}

// ClaimAvailable is shared by first creation and subsequent leased fragments.
func (b *WhitelistBatchState) ClaimAvailable(now time.Time, limit int) []int {
	var indexes []int
	for !b.Cancelled && len(indexes) < limit {
		i, _ := b.NextAvailable(now)
		if i < 0 {
			break
		}
		b.InFlightModels = append(b.InFlightModels, b.Models[i].Model)
		indexes = append(indexes, i)
	}
	return indexes
}

// FreezePausePolicy captures the likely actions at the start of a periodic
// round, using the account already loaded under the claim lock. It is only a
// read-avoidance hint; a real action still revalidates the current account and
// lease in its transaction. This internal map is never projected into View.
func (b *WhitelistBatchState) FreezePausePolicy(a *Account, planID int64) {
	state := a.ScheduledWhitelistState()
	b.PausePolicy = make(map[string]string, len(b.Models))
	for _, row := range b.Models {
		if row.Status == "skipped" {
			continue
		}
		paused, exists := state.Paused[row.Model]
		switch {
		case exists && paused.PlanID == planID:
			b.PausePolicy[row.Model] = "restore"
		case !WhitelistCanPauseModel(a, row.Model):
			b.PausePolicy[row.Model] = "fallback_preserved"
		case exists:
			b.PausePolicy[row.Model] = "preserve"
		default:
			b.PausePolicy[row.Model] = "pause"
		}
	}
}

// PauseIntent avoids account/plan/proxy reads for a success that needs no
// restore, an already paused model, or a known valid backup configuration.
func (b *WhitelistBatchState) PauseIntent(index int) string {
	if index < 0 || index >= len(b.Models) {
		return ""
	}
	row := b.Models[index]
	policy := b.PausePolicy[row.Model]
	if row.Status == "success" && policy == "restore" {
		return "restored"
	}
	if row.Status == "failure" {
		if policy == "pause" {
			return "paused"
		}
		if policy == "fallback_preserved" {
			return "fallback_preserved"
		}
	}
	return ""
}

func (b *WhitelistBatchState) Next(now time.Time) (int, *time.Time) {
	for i := range b.Models {
		if b.Models[i].Status == "pending" {
			return i, nil
		}
	}
	var earliest *time.Time
	for i := range b.Models {
		row := &b.Models[i]
		if row.Status != "waiting_retry" || row.RetryAt == nil {
			continue
		}
		if !row.RetryAt.After(now) {
			return i, nil
		}
		if earliest == nil || row.RetryAt.Before(*earliest) {
			v := *row.RetryAt
			earliest = &v
		}
	}
	return -1, earliest
}
func (b *WhitelistBatchState) Record(index int, attempt WhitelistAttempt) {
	row := &b.Models[index]
	if attempt.Status == "success" || attempt.Status == "failure" {
		if attempt.Model != row.Model || attempt.FinishedAt.IsZero() || attempt.WireProof == "" || (row.RetryAt != nil && attempt.FinishedAt.Before(*row.RetryAt)) {
			attempt.Status = "unknown"
			attempt.Error = "未确认该模型的完整探测结果"
		} else if len(row.Attempts) > 0 && (len(row.Attempts) != 1 || row.Attempts[0].Status != "failure" || row.Attempts[0].WireProof != attempt.WireProof) {
			// An adaptive protocol or route can change without a saved account
			// change. Two different actual outbound paths are not confirmation.
			attempt.Status = "unknown"
			attempt.Error = "复测实际请求方式与首次不一致，未确认模型结果"
		}
	}
	row.Attempts = append(row.Attempts, attempt)
	row.RetryAt = nil
	switch attempt.Status {
	case "success":
		row.Status = "success"
	case "failure":
		if len(row.Attempts) == 1 {
			row.Status = "waiting_retry"
			retry := attempt.FinishedAt.Add(2 * time.Minute)
			row.RetryAt = &retry
		} else {
			row.Status = "failure"
		}
	default:
		row.Status = "unknown"
	}
}

type whitelistProbeGuardKey struct{}
type whitelistProbeGuard struct {
	revision            string
	proof               string
	actual              *Account
	httpObserved        bool
	httpStatus          int
	errorBody           []byte
	streamFailure       bool
	target              string
	wireModel           string
	proofInvalid        bool
	errorComplete       bool
	errorTruncated      bool
	dispatched          int
	observed            int
	priorUnknown        bool
	wireTrace           []string
	manualCompatibility bool
	stopReason          string
}

var errWhitelistProofUnavailable = errors.New("未确认实际发送的模型、凭据或代理，未发起此生成请求")

// knownWhitelistWireModel reads an independent copy, not the actual sent body.
func knownWhitelistWireModel(req *http.Request) (string, bool) {
	if req == nil || req.Method != "POST" || req.URL == nil {
		return "", false
	}
	path := req.URL.Path
	switch {
	case strings.HasSuffix(path, "/responses"), strings.HasSuffix(path, "/chat/completions"), strings.HasSuffix(path, "/messages"), strings.HasSuffix(path, ":generateContent"), strings.HasSuffix(path, ":streamGenerateContent"), strings.HasSuffix(path, "/invoke"), strings.HasSuffix(path, "/invoke-with-response-stream"), strings.HasSuffix(path, ":rawPredict"), strings.HasSuffix(path, ":streamRawPredict"):
	default:
		return "", false
	}
	if req.GetBody != nil {
		body, err := req.GetBody()
		if err == nil {
			raw, readErr := io.ReadAll(io.LimitReader(body, 64*1024))
			_ = body.Close()
			if readErr == nil {
				if model := gjson.GetBytes(raw, "model"); model.Type == gjson.String && model.String() != "" {
					return model.String(), true
				}
			}
		}
	}
	if i := strings.LastIndex(path, "/models/"); i >= 0 {
		return strings.SplitN(path[i+len("/models/"):], ":", 2)[0], true
	}
	if i := strings.LastIndex(path, "/model/"); i >= 0 {
		return strings.SplitN(path[i+len("/model/"):], "/", 2)[0], true
	}
	return "", true
}

func whitelistCredentialMatches(a *Account, req *http.Request) bool {
	key := "api_key"
	if a.IsOAuth() {
		key = "access_token"
	}
	expected := a.GetCredential(key)
	if expected == "" {
		return false
	}
	auth := req.Header.Get("Authorization")
	if strings.EqualFold(strings.SplitN(auth, " ", 2)[0], "Bearer") && strings.TrimSpace(auth[len("Bearer"):]) == expected {
		return true
	}
	for _, name := range []string{"x-api-key", "api-key", "x-goog-api-key", "x-auth-token"} {
		if req.Header.Get(name) == expected {
			return true
		}
	}
	return req.URL.Query().Get("key") == expected
}
func (g *whitelistProbeGuard) validate(req *http.Request, model string, accountID int64, proxyURL string) bool {
	if g.actual == nil || g.proof == "" || WhitelistConnectionProof(g.actual) != g.proof || model != g.target || accountID != g.actual.ID || !whitelistCredentialMatches(g.actual, req) {
		return false
	}
	expectedProxy := ""
	if g.actual.ProxyID != nil {
		if g.actual.Proxy == nil {
			return false
		}
		expectedProxy = g.actual.Proxy.URL()
	}
	return proxyURL == expectedProxy
}

// ValidateWhitelistTestRequest changes only the new strict background test:
// fail closed before the actual generation when a refreshed/cached credential,
// transformed model or missing proxy no longer matches the frozen configuration.
func ValidateWhitelistTestRequest(req *http.Request, accountID int64, proxyURL string) error {
	if req == nil {
		return nil
	}
	g, ok := req.Context().Value(whitelistProbeGuardKey{}).(*whitelistProbeGuard)
	if !ok {
		return nil
	}
	model, generation := knownWhitelistWireModel(req)
	if !generation {
		return nil
	}
	if model != "" {
		g.wireModel = model
	}
	if !g.validate(req, model, accountID, proxyURL) {
		g.proofInvalid = true
		return errWhitelistProofUnavailable
	}
	g.dispatched++
	return nil
}

// ObserveWhitelistTestResponse observes a real response, not a request that
// was merely constructed. A bounded copy of already-consumed error bytes is
// used only to classify an actual provider response, never stored or returned.
func ObserveWhitelistTestResponse(req *http.Request, resp *http.Response, accountID int64, proxyURL string) {
	if req == nil || resp == nil {
		return
	}
	g, ok := req.Context().Value(whitelistProbeGuardKey{}).(*whitelistProbeGuard)
	if !ok {
		return
	}
	_, generation := knownWhitelistWireModel(req)
	if !generation {
		return
	}
	sent := req
	if resp.Request != nil {
		sent = resp.Request
	}
	model, validPath := knownWhitelistWireModel(sent)
	if model != "" {
		g.wireModel = model
	}
	if !validPath || !g.validate(sent, model, accountID, proxyURL) {
		g.proofInvalid = true
	}
	if g.httpObserved && !g.currentConfirmedFailure() {
		g.priorUnknown = true
	}
	// Store only a digest of the actual protocol endpoint. Including the
	// ordered sequence means a subsequent retry using a different adaptive
	// protocol cannot be treated as the same tested connection.
	if validPath && sent.URL != nil {
		route := strings.Join([]string{sent.Method, sent.URL.Scheme, sent.URL.Host, sent.URL.EscapedPath(), sent.URL.RawQuery, sent.Header.Get("Content-Type")}, "\x00")
		sum := sha256.Sum256([]byte(route))
		g.wireTrace = append(g.wireTrace, hex.EncodeToString(sum[:]))
	}
	g.observed++
	g.httpObserved = true
	g.httpStatus = resp.StatusCode
	g.streamFailure = false
	g.errorBody = nil
	g.errorComplete = false
	g.errorTruncated = false
	if resp.StatusCode >= 400 && resp.Body != nil {
		resp.Body = &whitelistErrorCapture{ReadCloser: resp.Body, guard: g}
	}
}

// IsWhitelistProofRequest preserves the existing strict proof's post-response
// body inspection. Optional wire compression must leave that request unchanged.
func IsWhitelistProofRequest(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	_, ok := ctx.Value(whitelistProbeGuardKey{}).(*whitelistProbeGuard)
	return ok
}

type whitelistErrorCapture struct {
	io.ReadCloser
	guard *whitelistProbeGuard
}

func (r *whitelistErrorCapture) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	remaining := 16384 - len(r.guard.errorBody)
	if n > remaining {
		r.guard.errorTruncated = true
	}
	if remaining > 0 && n > 0 {
		r.guard.errorBody = append(r.guard.errorBody, p[:min(n, remaining)]...)
	}
	if err == io.EOF && !r.guard.errorTruncated {
		r.guard.errorComplete = true
	}
	return n, err
}

// Only structured upstream model/capacity errors count. Authentication,
// permission, wrong protocol, malformed request and unknown errors are not a
// model failure, even if the provider emitted an HTTP failure.
func classifyWhitelistProviderError(raw []byte) (failure, known bool) {
	if !gjson.ValidBytes(raw) {
		return false, false
	}
	codes := []string{}
	for _, path := range []string{"error.code", "error.type", "error.status", "response.error.code", "response.error.type", "response.error.status", "code", "status", "type"} {
		code := strings.ToLower(strings.TrimSpace(gjson.GetBytes(raw, path).String()))
		if code != "" {
			codes = append(codes, strings.ReplaceAll(code, "-", "_"))
		}
	}
	for _, code := range codes {
		switch code {
		case "401", "403", "407", "unauthenticated", "unauthorized", "authentication_error", "invalid_api_key", "permission_denied", "permission_error", "access_denied", "invalid_credentials", "invalid_authentication", "account_deactivated", "unsupported_protocol", "invalid_argument":
			return false, true
		}
	}
	for _, code := range codes {
		switch code {
		case "model_not_found", "model_not_supported", "model_not_exist", "model_unavailable", "invalid_model", "unsupported_model", "model_overloaded":
			return true, true
		}
	}
	for _, code := range codes {
		switch code {
		case "invalid_request_error", "bad_request", "invalid_request", "invalid_endpoint", "unsupported_endpoint", "invalid_configuration", "insufficient_quota":
			return false, true
		}
	}
	for _, code := range codes {
		switch code {
		case "overloaded_error", "server_error", "internal_server_error", "internal_error", "internal", "unavailable", "service_unavailable", "resource_exhausted", "rate_limit_error", "rate_limit_exceeded", "too_many_requests", "429", "500", "502", "503", "504":
			return true, true
		}
	}

	return false, false
}
func (g *whitelistProbeGuard) currentConfirmedFailure() bool {
	if !g.httpObserved || g.proofInvalid {
		return false
	}
	if g.httpStatus == 401 || g.httpStatus == 403 || g.httpStatus == 407 {
		return false
	}
	if g.httpStatus < 400 {
		return g.streamFailure
	}
	if !g.errorComplete || g.errorTruncated {
		return false
	}
	failure, known := classifyWhitelistProviderError(g.errorBody)
	if !known && g.manualCompatibility && g.httpStatus == http.StatusNotFound && g.target != "" && g.wireModel == g.target && gjson.ValidBytes(g.errorBody) {
		code := gjson.GetBytes(g.errorBody, "error.code")
		message := gjson.GetBytes(g.errorBody, "error.message")
		return code.Type == gjson.Number && code.Raw == "404" &&
			gjson.GetBytes(g.errorBody, "error.type").String() == "upstream_error" &&
			message.Type == gjson.String && message.String() == fmt.Sprintf("Model %q is not supported by any configured account in this group", g.target)
	}
	return known && failure
}
func (g *whitelistProbeGuard) confirmedFailure() bool {
	return !g.priorUnknown && g.dispatched == g.observed && g.currentConfirmedFailure()
}
func (g *whitelistProbeGuard) actualWireProof() string {
	if g.proofInvalid || g.dispatched == 0 || g.dispatched != g.observed || len(g.wireTrace) != g.observed {
		return ""
	}
	sum := sha256.Sum256([]byte(g.proof + "\n" + strings.Join(g.wireTrace, "\n")))
	return hex.EncodeToString(sum[:])
}

func markWhitelistUpstreamError(ctx context.Context, detail any) {
	if g, ok := ctx.Value(whitelistProbeGuardKey{}).(*whitelistProbeGuard); ok && g.httpObserved && !g.proofInvalid {
		raw, err := json.Marshal(detail)
		if err == nil {
			failure, _ := classifyWhitelistProviderError(raw)
			g.streamFailure = failure
		}
	}
}

// WhitelistBatchView contains no lease or connection proof.
type WhitelistBatchView struct {
	RunID       string                 `json:"run_id"`
	StartedAt   time.Time              `json:"started_at"`
	Models      []WhitelistModelResult `json:"models"`
	Cancelled   bool                   `json:"cancelled"`
	Concurrency int                    `json:"concurrency,omitempty"`
	StopReason  string                 `json:"stop_reason,omitempty"`
	Draft       bool                   `json:"draft,omitempty"`
}

func (b *WhitelistBatchState) View() *WhitelistBatchView {
	if b == nil {
		return nil
	}
	draft := b.IsDraft()
	rows := slices.Clone(b.Models)
	if rows == nil {
		rows = []WhitelistModelResult{}
	}
	active := make(map[string]bool)
	for _, model := range ActiveWhitelistModels(b) {
		active[model] = true
	}
	for i := range rows {
		rows[i].PreviewProtocol = nil
		if draft {
			switch rows[i].Reason {
			case draftWhitelistProtocolUnknown:
				rows[i].ReasonCode = draftWhitelistProtocolUnknownCode
			case draftWhitelistUnsupported:
				rows[i].ReasonCode = "draft_model_unsupported"
			}
		}
		rows[i].Attempts = slices.Clone(rows[i].Attempts)
		if rows[i].RetryAt != nil {
			at := *rows[i].RetryAt
			rows[i].RetryAt = &at
		}
		for j := range rows[i].Attempts {
			rows[i].Attempts[j].WireProof = ""
		}
		if active[rows[i].Model] {
			rows[i].Status = "running"
		}
	}
	return &WhitelistBatchView{RunID: b.RunID, StartedAt: b.StartedAt, Models: rows, Cancelled: b.Cancelled, Concurrency: b.Concurrency, StopReason: b.StopReason, Draft: draft}
}

func (p *ScheduledTestPlan) IsWhitelistBatch() bool {
	return p != nil && (p.Kind == ScheduledTestWhitelistManual || p.Kind == ScheduledTestWhitelistPeriodic)
}

type ScheduledWhitelistRepo interface {
	CreateWhitelistPlan(context.Context, *ScheduledTestPlan) (*ScheduledTestPlan, error)
	GetManualWhitelistPlan(context.Context, int64) (*ScheduledTestPlan, error)
	ControlWhitelistPlan(context.Context, *ScheduledTestPlan, bool) (*ScheduledTestPlan, bool, error)
	ClaimWhitelistStep(context.Context, *ScheduledTestPlan, time.Time, time.Time) (*ScheduledTestPlan, int, error)
	FinishWhitelistStep(context.Context, *ScheduledTestPlan, int, WhitelistAttempt, bool) (*ScheduledTestPlan, int, bool, error)
	FinishWhitelistRound(context.Context, *ScheduledTestPlan, time.Time) error
	EnabledScheduleAccountIDs(context.Context, []int64, bool) (map[int64]bool, error)
}

// Concurrent manual work has one lease owner; probes never persist on their
// own. Keeping this port separate preserves the periodic/legacy contract.
type ScheduledManualWhitelistRepo interface {
	ScheduledWhitelistRepo
	CreateAndClaimManualWhitelistRun(context.Context, *ScheduledTestPlan, ManualWhitelistStartOptions, time.Time) (*ScheduledTestPlan, bool, error)
	ClaimManualWhitelistWork(context.Context, *ScheduledTestPlan, time.Time, time.Time) (*ScheduledTestPlan, error)
	FinishManualWhitelistProbe(context.Context, *ScheduledTestPlan, int, WhitelistAttempt, bool) (*ScheduledTestPlan, int, error)
}
