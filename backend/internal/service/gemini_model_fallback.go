package service

import (
	"container/list"
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
)

var ErrGeminiFallbackBulkConflict = infraerrors.BadRequest("GEMINI_FALLBACK_BULK_CONFLICT", "存在备用映射或账号已变化，此批次未修改；请在单个账号编辑页调整后重试")

const GeminiModelFallbacksKey = "gemini_model_fallbacks"
const geminiFallbackCooldown = 3 * time.Minute
const geminiFallbackPreferenceLimit = sessionMemoryCacheMaxEntries

type geminiFallbackConfig struct {
	enabled  bool
	targets  []string
	revision string
}

func parseGeminiFallbackConfig(raw any) (geminiFallbackConfig, bool) {
	row, ok := raw.(map[string]any)
	if !ok {
		return geminiFallbackConfig{}, false
	}
	enabled, enabledOK := row["enabled"].(bool)
	if row["enabled"] != nil && !enabledOK {
		return geminiFallbackConfig{}, false
	}
	revision, _ := row["revision"].(string)
	var targets []string
	switch arr := row["targets"].(type) {
	case []any:
		for _, v := range arr {
			s, ok := v.(string)
			if !ok {
				return geminiFallbackConfig{}, false
			}
			targets = append(targets, strings.TrimSpace(s))
		}
	case []string:
		for _, s := range arr {
			targets = append(targets, strings.TrimSpace(s))
		}
	case nil:
	default:
		return geminiFallbackConfig{}, false
	}
	return geminiFallbackConfig{enabled: enabled, targets: targets, revision: revision}, true
}

func geminiFallbackMap(credentials map[string]any) map[string]any {
	m, _ := credentials[GeminiModelFallbacksKey].(map[string]any)
	return m
}

func HasGeminiModelFallbacks(credentials map[string]any) bool {
	return len(geminiFallbackMap(credentials)) > 0
}

func rawGeminiPrimary(credentials map[string]any, key string) string {
	switch m := credentials["model_mapping"].(type) {
	case map[string]string:
		return m[key]
	case map[string]any:
		v, _ := m[key].(string)
		return v
	default:
		return ""
	}
}

func validGeminiFallbackTargets(key, primary string, cfg geminiFallbackConfig) bool {
	if key == "" || strings.Contains(key, "*") || strings.TrimSpace(key) != key || primary == "" || isGeminiImageOutputModel(primary) {
		return false
	}
	if _, err := encodeGeminiUpstreamModelPathSegment(primary); err != nil || strings.Contains(primary, "*") {
		return false
	}
	if cfg.enabled && len(cfg.targets) == 0 {
		return false
	}
	seen := map[string]bool{primary: true}
	for _, target := range cfg.targets {
		if target == "" || strings.Contains(target, "*") || isGeminiImageOutputModel(target) || seen[target] {
			return false
		}
		if _, err := encodeGeminiUpstreamModelPathSegment(target); err != nil {
			return false
		}
		seen[target] = true
	}
	return true
}

// ValidateCRSGeminiFallbackMapping preserves locally edited rows when remote mapping keys disappear.
func ValidateCRSGeminiFallbackMapping(current, next map[string]any) error {
	for key := range geminiFallbackMap(current) {
		if rawGeminiPrimary(next, key) == "" {
			return infraerrors.BadRequest("GEMINI_FALLBACK_INVALID", "同步映射与本地备用映射冲突，请先单独调整账号映射")
		}
	}
	return nil
}

// ReconcileGeminiModelFallbacks is used within the existing account row write.
// Only actual editor/CRS input is a mapping modification, never a pre-read snapshot.
func ReconcileGeminiModelFallbacks(platform, typ string, current, next map[string]any, mappingProvided, fallbackProvided, create bool) error {
	if platform != PlatformGemini || typ != AccountTypeAPIKey {
		if (create || fallbackProvided) && HasGeminiModelFallbacks(next) {
			return infraerrors.BadRequest("GEMINI_FALLBACK_UNSUPPORTED", "备用映射仅支持 Gemini API Key 账号")
		}
		delete(next, GeminiModelFallbacksKey)
		return nil
	}
	old := geminiFallbackMap(current)
	if !create && len(old) == 0 && !fallbackProvided {
		delete(next, GeminiModelFallbacksKey)
		return nil
	}
	if !create && !mappingProvided {
		for _, key := range []string{"model_mapping", "model_mapping_order"} {
			if v, ok := current[key]; ok {
				next[key] = v
			} else {
				delete(next, key)
			}
		}
	}
	raw := next[GeminiModelFallbacksKey]
	if !create && !fallbackProvided {
		raw = current[GeminiModelFallbacksKey]
	}
	if raw == nil {
		if fallbackProvided && !create {
			return infraerrors.BadRequest("GEMINI_FALLBACK_INVALID", "删除备用映射请提交空对象")
		}
		delete(next, GeminiModelFallbacksKey)
		return nil
	}
	rows, ok := raw.(map[string]any)
	if !ok {
		return infraerrors.BadRequest("GEMINI_FALLBACK_INVALID", "备用映射格式无效")
	}
	result := make(map[string]any, len(rows))
	for key, value := range rows {
		primary := rawGeminiPrimary(next, key)
		if primary == "" && !fallbackProvided && !create {
			continue
		}
		cfg, ok := parseGeminiFallbackConfig(value)
		if !ok || !validGeminiFallbackTargets(key, primary, cfg) {
			return infraerrors.BadRequest("GEMINI_FALLBACK_INVALID", "备用映射必须对应有效的主映射，且目标名称有效、互不重复")
		}
		prev, ok := parseGeminiFallbackConfig(old[key])
		if !create && ok && prev.revision != "" && prev.enabled == cfg.enabled && slices.Equal(prev.targets, cfg.targets) && rawGeminiPrimary(current, key) == primary {
			cfg.revision = prev.revision
		} else {
			cfg.revision = uuid.NewString()
		}
		targets := make([]any, len(cfg.targets))
		for i, t := range cfg.targets {
			targets[i] = t
		}
		result[key] = map[string]any{"enabled": cfg.enabled, "targets": targets, "revision": cfg.revision}
	}
	if len(result) == 0 {
		delete(next, GeminiModelFallbacksKey)
	} else {
		next[GeminiModelFallbacksKey] = result
	}
	return nil
}

func (a *Account) geminiFallbackConfig(key string) geminiFallbackConfig {
	if a == nil || a.Platform != PlatformGemini || a.Type != AccountTypeAPIKey {
		return geminiFallbackConfig{}
	}
	cfg, ok := parseGeminiFallbackConfig(geminiFallbackMap(a.Credentials)[key])
	if !ok || cfg.revision == "" || !validGeminiFallbackTargets(key, rawGeminiPrimary(a.Credentials, key), cfg) {
		return geminiFallbackConfig{}
	}
	return cfg
}

type geminiFallbackContextKey struct{}

func WithGeminiModelFallback(ctx context.Context, enabled bool) context.Context {
	return context.WithValue(ctx, geminiFallbackContextKey{}, enabled)
}
func geminiFallbackEnabled(ctx context.Context) bool {
	return ctx != nil && ctx.Value(geminiFallbackContextKey{}) == true
}

// GeminiModelFallbackActive describes whether the selected account will enter
// the opt-in path; the handler disables this context after its first legacy forward.
func (a *Account) GeminiModelFallbackActive(ctx context.Context, key string) bool {
	return geminiFallbackEnabled(ctx) && a.geminiFallbackConfig(key).enabled
}

func (a *Account) geminiFallbackAvailable(ctx context.Context, key string) ([]string, bool) {
	if !geminiFallbackEnabled(ctx) {
		return nil, false
	}
	cfg := a.geminiFallbackConfig(key)
	if !cfg.enabled {
		return nil, false
	}
	targets := append([]string{rawGeminiPrimary(a.Credentials, key)}, cfg.targets...)
	out := targets[:0]
	for _, t := range targets {
		if !a.isRateLimitActiveForKey(t) && !isGeminiImageGenerationIntent(nil, t) {
			out = append(out, t)
		}
	}
	return out, true
}

func (a *Account) geminiFallbackRemaining(ctx context.Context, key string) (time.Duration, bool) {
	if !geminiFallbackEnabled(ctx) {
		return 0, false
	}
	cfg := a.geminiFallbackConfig(key)
	if !cfg.enabled {
		return 0, false
	}
	var first time.Duration
	for _, t := range append([]string{rawGeminiPrimary(a.Credentials, key)}, cfg.targets...) {
		if isGeminiImageGenerationIntent(nil, t) {
			continue
		}
		d := a.getRateLimitRemainingForKey(t)
		if d <= 0 {
			return 0, true
		}
		if first == 0 || d < first {
			first = d
		}
	}
	return first, true
}

type geminiFallbackPreferenceKey struct {
	accountID         int64
	mapping, revision string
}

func (a *Account) geminiFallbackKey(mapping string) geminiFallbackPreferenceKey {
	return geminiFallbackPreferenceKey{a.ID, mapping, a.geminiFallbackConfig(mapping).revision}
}

type geminiFallbackPreference struct {
	key    geminiFallbackPreferenceKey
	target string
	epoch  uint64
}
type geminiFallbackPreferences struct {
	mu       sync.Mutex
	entries  map[geminiFallbackPreferenceKey]*list.Element
	lru      list.List
	sequence uint64
}

func (p *geminiFallbackPreferences) entryLocked(key geminiFallbackPreferenceKey) *list.Element {
	if e := p.entries[key]; e != nil {
		p.lru.MoveToFront(e)
		return e
	}
	if p.entries == nil {
		p.entries = make(map[geminiFallbackPreferenceKey]*list.Element)
	}
	if len(p.entries) >= geminiFallbackPreferenceLimit {
		old := p.lru.Back()
		value, _ := old.Value.(geminiFallbackPreference)
		delete(p.entries, value.key)
		p.lru.Remove(old)
	}
	p.sequence++
	e := p.lru.PushFront(geminiFallbackPreference{key: key, epoch: p.sequence})
	p.entries[key] = e
	return e
}
func (p *geminiFallbackPreferences) choose(key geminiFallbackPreferenceKey, available []string) (string, uint64) {
	if len(available) == 0 {
		return "", 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	e := p.entryLocked(key)
	v, _ := e.Value.(geminiFallbackPreference)
	if v.target != "" && !slices.Contains(available, v.target) {
		p.sequence++
		v.epoch = p.sequence
		v.target = ""
		e.Value = v
	}
	if v.target != "" {
		return v.target, v.epoch
	}
	return available[0], v.epoch
}
func (p *geminiFallbackPreferences) success(key geminiFallbackPreferenceKey, target string, epoch uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if e := p.entries[key]; e != nil {
		v, _ := e.Value.(geminiFallbackPreference)
		// Ignore stale completions and never replace a preference found by another request.
		if v.epoch == epoch && (v.target == "" || v.target == target) {
			v.target = target
			e.Value = v
			p.lru.MoveToFront(e)
		}
	}
}
func (p *geminiFallbackPreferences) failure(key geminiFallbackPreferenceKey, target string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if e := p.entries[key]; e != nil {
		v, _ := e.Value.(geminiFallbackPreference)
		if v.target == "" || v.target == target {
			p.sequence++
			v.epoch = p.sequence
			v.target = ""
			e.Value = v
		}
	}
}
func (p *geminiFallbackPreferences) preferred(key geminiFallbackPreferenceKey) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if e := p.entries[key]; e != nil {
		v, _ := e.Value.(geminiFallbackPreference)
		return v.target
	}
	return ""
}
func (s *RateLimitService) GeminiFallbackRuntime(a *Account) map[string]string {
	if s == nil || a == nil || a.Platform != PlatformGemini {
		return nil
	}
	result := map[string]string{}
	for mapping := range geminiFallbackMap(a.Credentials) {
		if cfg := a.geminiFallbackConfig(mapping); cfg.enabled {
			if target := s.geminiFallbackPreferences.preferred(a.geminiFallbackKey(mapping)); target != "" && !a.isRateLimitActiveForKey(target) {
				result[mapping] = target
			}
		}
	}
	return result
}

// Require a structured upstream rejection, not a client cancellation or a bare 503.
func geminiFallbackChannelUnavailable(status int, body []byte) bool {
	if status != 503 {
		return false
	}
	msg := strings.ToLower(strings.TrimSpace(extractUpstreamErrorMessage(body)))
	for _, phrase := range []string{"no available channel", "no channel available", "no healthy channel", "no valid channel", "无可用渠道", "没有可用渠道"} {
		if strings.Contains(msg, phrase) {
			return true
		}
	}
	return false
}

func (s *RateLimitService) geminiFallbackPause(ctx context.Context, account *Account, target string, body []byte) bool {
	if s == nil || account.IsCustomErrorCodesEnabled() {
		return false
	}
	matches := matchTempUnschedulableRules(account, 503, body)
	if len(matches) > 0 {
		m := matches[0]
		modelScope := tempUnschedHitUsesModelScope(account, m.rule, target, 503, body)
		s.triggerTempUnschedulable(ctx, account, m.rule, m.ruleIndex, 503, m.matchedKeyword, body, target)
		return modelScope
	}
	reason := BuildTempUnschedReasonPayload("", "上游明确返回 503 无可用渠道")
	if err := s.accountRepo.SetModelRateLimit(ctx, account.ID, target, time.Now().Add(geminiFallbackCooldown), reason); err != nil {
		// The request-local exclusion still permits one alternate attempt.
		// The repository remains the only persistent cooldown source.
		slog.Warn("gemini_fallback_pause_failed", "account_id", account.ID, "model", target, "error", err)
	}
	return true
}

func (r ChannelMappingResult) GeminiFallbackEligible(group *Group, model string, action string, body []byte, bound bool) bool {
	if group == nil || group.Platform != PlatformGemini || r.BillingModelSource != BillingModelSourceRequested || bound || (action != "generateContent" && action != "streamGenerateContent") || isGeminiImageGenerationIntent(body, model, r.MappedModel) {
		return false
	}
	if pricing := matchGroupModelPricing(group, model); pricing != nil {
		return pricing.BillingMode == BillingModePerRequest
	}
	return r.requestedPricingMode == BillingModePerRequest
}

const geminiFallbackOpsURLKey = "gemini_fallback_upstream_url"

// Observes existing decoded payloads only. It never changes client responses or billing.
type geminiFallbackCompletion struct{ output, finished, bad bool }

func (c *geminiFallbackCompletion) observe(body []byte) {
	if !gjson.ValidBytes(body) {
		c.bad = true
		return
	}
	if sig, ok := detectGeminiResponseSignal(body); ok && sig.Kind != geminiSignalNone {
		c.bad = true
		return
	}
	if gjson.GetBytes(body, "error").Exists() {
		c.bad = true
		return
	}
	body, _ = unwrapGeminiResponse(body)
	candidate := geminiPrimaryCandidate(body)
	for _, part := range candidate.Get("content.parts").Array() {
		if !part.Get("thought").Bool() && strings.TrimSpace(part.Get("text").String()) != "" {
			c.output = true
		}
		if strings.TrimSpace(part.Get("functionCall.name").String()) != "" {
			c.output = true
		}
	}
	switch reason := strings.ToUpper(candidate.Get("finishReason").String()); reason {
	case "STOP", "MAX_TOKENS":
		c.finished = true
	case "":
	default:
		c.bad = true
	}
}
func (c *geminiFallbackCompletion) healthy() bool {
	return c != nil && c.output && c.finished && !c.bad
}
