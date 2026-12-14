package service

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

type originalEffortRequest struct {
	body   []byte
	policy openAIReasoningEffortPolicy
}

// RememberOpenAIEffortRequest retains only the immutable ingress reference.
// Every selected account starts from this reference, never another attempt.
func RememberOpenAIEffortRequest(c *gin.Context, body []byte, g *Group) {
	if c == nil {
		return
	}
	r := originalEffortRequest{body: body}
	if g != nil && (g.Platform == PlatformOpenAI || g.Platform == PlatformComposite || g.Platform == PlatformAnthropic) {
		r.policy = openAIReasoningEffortPolicy{maxEffort: g.MaxReasoningEffort, overLimit: g.MaxReasoningEffortOverLimit, mappings: g.ReasoningEffortMappings}
	}
	c.Set("openai.originalEffort", r)
}

func originalEffort(c *gin.Context) originalEffortRequest {
	if c == nil {
		return originalEffortRequest{}
	}
	raw, _ := c.Get("openai.originalEffort")
	r, _ := raw.(originalEffortRequest)
	return r
}

// SwitchOpenAIEffortGroup follows Claude Code fallback without replacing
// the original client input with a previous attempt's mapped body.
func SwitchOpenAIEffortGroup(c *gin.Context, g *Group) {
	if r := originalEffort(c); len(r.body) > 0 {
		RememberOpenAIEffortRequest(c, r.body, g)
	}
}

type selectedEffortKey struct{}

// A rejection before dispatch is not an upstream health sample.
type localEffortError struct{ error }

func (e *localEffortError) Unwrap() error { return e.error }
func localEffortFailure(err error) error {
	if err == nil {
		return nil
	}
	return &localEffortError{err}
}

func (r originalEffortRequest) apply(a *Account, base []byte, target string) ([]byte, effortHit, error) {
	if !r.policy.selectedRules(a) {
		return base, effortHit{}, nil
	}
	if len(r.body) == 0 {
		r.body = base
	}
	out, hit, err := mapSelectedEffort(r.body, base, gjson.GetBytes(r.body, "model").Str, target, a, r.policy, nil)
	return out, hit, localEffortFailure(err)
}

// The legacy group policy operates on the converted model. Only new rules
// use the explicit public input and never a value inferred from thinking.
func applyMessagesEffort(ctx context.Context, c *gin.Context, a *Account, raw, body []byte, target, path string) ([]byte, bool, effortHit, error) {
	base, changed, err := ApplyOpenAIReasoningEffortPolicyFromContext(ctx, body)
	var hit effortHit
	if err != nil {
		return body, false, hit, err
	}
	r := originalEffort(c)
	if len(r.body) == 0 {
		r.body = raw
		if ctx != nil {
			r.policy, _ = ctx.Value(openAIReasoningEffortPolicyContextKey{}).(openAIReasoningEffortPolicy)
		}
	}
	if !r.policy.selectedRules(a) || gjson.GetBytes(r.body, "thinking.type").Str == "disabled" {
		return base, changed, hit, nil
	}
	from := ruleEffortSource(gjson.GetBytes(r.body, "output_config.effort").Str)
	if from == "" {
		return base, changed, hit, nil
	}
	var rules []ReasoningEffortMapping
	if v := a.Extra[OpenAIEffortKey]; v != nil {
		rules, _ = decodeAccountEffort(a.Platform, v)
	}
	to, err := r.policy.resolveSelectedEffort(rules, from, gjson.GetBytes(r.body, "model").Str, target)
	if err != nil || to == "" {
		return base, changed, hit, localEffortFailure(err)
	}
	var mem *wsMaterializer
	out, err := mem.set(base, path, to)
	if err != nil {
		return body, false, hit, localEffortFailure(errEffortRewrite)
	}
	return out, true, effortHit{from: from, to: to}, nil
}

func wsSelectedPolicy(hooks *OpenAIWSIngressHooks) openAIReasoningEffortPolicy {
	if hooks == nil {
		return openAIReasoningEffortPolicy{}
	}
	return openAIReasoningEffortPolicy{maxEffort: hooks.MaxReasoningEffort, overLimit: hooks.MaxReasoningEffortOverLimit, mappings: hooks.ReasoningEffortMappings}
}

func applyWSSelectedEffort(original, base []byte, model, target string, a *Account, hooks *OpenAIWSIngressHooks, mem *wsMaterializer, first bool) ([]byte, effortHit, error) {
	p := wsSelectedPolicy(hooks)
	if first && hooks != nil {
		p.retry = hooks.InitialRetryEffort
	}
	out, hit, err := mapSelectedEffort(original, base, strings.TrimSpace(model), target, a, p, mem)
	if err != nil {
		return base, effortHit{}, localEffortFailure(err)
	}
	out, err = enforceOpenAIWSGPT63PersistentCeiling(out, target, hooks, mem)
	return out, hit, err
}

func (m *openAIWSPassthroughUsageMeta) applySelectedEffort(hit effortHit) {
	if hit.to != "" {
		m.requestedReasoningEffort.Store(&hit.from)
		m.reasoningEffort.Store(&hit.to)
	}
}

// CheckOpenAIPersistentDenial rejects an active group deny before selection.
// Fixed values wait for the selected account. Historical items cannot deny.
func CheckOpenAIPersistentDenial(body []byte, rules []ReasoningEffortMapping) error {
	for _, rule := range rules {
		if rule.From != "disabled" || rule.To != "deny" {
			continue
		}
		model := gjson.GetBytes(body, "model").Str
		if openai.GPT63ModelID(model) == "" {
			return nil
		}
		selected, ok := selectReasoningEffortMapping(rules, "disabled", model)
		if !ok || selected.To != "deny" {
			return nil
		}
		denied := &ReasoningEffortMappingDeniedError{Requested: "disabled"}
		for _, path := range []string{"reasoning.effort", "reasoning_effort", "output_config.effort"} {
			if isGPT63PersistentEffort(model, gjson.GetBytes(body, path).Str) && !(path == "reasoning.effort" && gjson.GetBytes(body, "reasoning.experimental.persistent").IsObject()) {
				return denied
			}
		}
		var active bool
		if input := parseRawJSONView(body).Get("input"); input.IsArray() {
			input.ForEach(func(_, item gjson.Result) bool {
				if item.Get("type").Str == responsesConfigurationUpdate {
					if source := ruleEffortSource(item.Get("reasoning.effort").Str); source != "" {
						active = source == "disabled" && !item.Get("reasoning.experimental.persistent").IsObject()
					}
				}
				return true
			})
		}
		if active {
			return denied
		}
		break
	}
	return nil
}

// The replay may prepend tool history. Match this turn's configuration items
// from the end, leaving the already completed turns and tool pairs untouched.
func restoreWSRetryUpdates(ctx context.Context, replay, original []json.RawMessage) error {
	previous := func(items []json.RawMessage, end int) (int, error) {
		for i := end - 1; i >= 0; i-- {
			typ, owner, err := wsReplayString(ctx, items[i], "type")
			match := typ == responsesConfigurationUpdate
			owner.Drop()
			if err != nil {
				return -1, err
			}
			if match {
				return i, nil
			}
		}
		return -1, nil
	}
	for i, j := len(original), len(replay); i > 0; {
		var err error
		i, err = previous(original, i)
		if err != nil || i < 0 {
			return err
		}
		j, err = previous(replay, j)
		if err != nil {
			return err
		}
		if j < 0 {
			return errEffortRewrite
		}
		replay[j] = original[i]
	}
	return nil
}

// Only a failed later bridge turn can be replayed as the first frame of a
// replacement connection. The group can already have capped that frame even
// when the first account did not change a single byte.
func wsRetrySource(ctx context.Context, raw []byte, hooks *OpenAIWSIngressHooks) (*OpenAIWSRetryEffort, error) {
	if hooks == nil || hooks.MaxReasoningEffort == "" && len(hooks.ReasoningEffortMappings) == 0 {
		return nil, nil
	}
	source := &OpenAIWSRetryEffort{}
	mem := newWSMaterializer(ctx)
	defer mem.close()
	for i, path := range effortTopPaths {
		source.top[i] = explicitTopEffort(raw, path, mem)
	}
	if in := mem.get(raw, "input"); in.IsArray() {
		mem.forEachArray(in, func(_, item gjson.Result) bool {
			if mem.resultGet(item, "type").Str == responsesConfigurationUpdate && !mem.resultGet(item, "reasoning.experimental.persistent").IsObject() {
				if from := ruleEffortSource(mem.resultGet(item, "reasoning.effort").Str); from != "" {
					source.update = from
				}
			}
			return true
		})
	}
	if mem != nil && mem.err != nil {
		return nil, mem.err
	}
	return source, nil
}
