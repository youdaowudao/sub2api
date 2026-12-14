package service

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/tidwall/gjson"
)

const OpenAIEffortKey = "openai_reasoning_effort_mappings"

func WithoutAccountEffort(extra map[string]any) map[string]any {
	if _, ok := extra[OpenAIEffortKey]; !ok {
		return extra
	}
	out := maps.Clone(extra)
	delete(out, OpenAIEffortKey)
	return out
}

func decodeAccountEffort(platform string, v any) ([]ReasoningEffortMapping, error) {
	if platform != PlatformOpenAI {
		return nil, errors.New("账号推理映射只适用于 OpenAI 账号")
	}
	var rows []ReasoningEffortMapping
	switch raw := v.(type) {
	case []ReasoningEffortMapping:
		rows = raw
	case []any:
		if raw == nil || len(raw) > maxReasoningEffortMappings {
			return nil, fmt.Errorf("账号推理映射请提交有效列表，最多 %d 条", maxReasoningEffortMappings)
		}
		rows = make([]ReasoningEffortMapping, len(raw))
		for i, entry := range raw {
			item, ok := entry.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("账号推理映射第 %d 条格式错误，请检查后重试", i+1)
			}
			for key, field := range map[string]*string{"from": &rows[i].From, "to": &rows[i].To, "model": &rows[i].Model, "match_type": &rows[i].MatchType} {
				if value, exists := item[key]; exists {
					text, valid := value.(string)
					if !valid {
						return nil, fmt.Errorf("账号推理映射第 %d 条的 %s 无效，请检查后重试", i+1, key)
					}
					*field = text
				}
			}
		}
	}
	if rows == nil {
		return nil, errors.New("账号推理映射需要完整的规则列表，清空请提交空列表")
	}
	for i, row := range rows {
		if len(row.From) > maxReasoningEffortValueLen || len(row.To) > maxReasoningEffortValueLen || len(row.Model) > maxReasoningEffortModelLen || row.Model == "" && row.MatchType != "" {
			return nil, fmt.Errorf("账号推理映射第 %d 条范围或档位无效，请核对后重试", i+1)
		}
	}
	rules, err := NormalizeReasoningEffortMappings(platform, rows)
	if err != nil {
		return nil, fmt.Errorf("账号推理映射未保存，请检查规则后重试：%w", err)
	}
	for i, row := range rules {
		if row.MatchType == domain.ReasoningEffortMatchExact && openai.ValidateGPT61ReasoningEffort(row.Model, row.To) != nil {
			return nil, fmt.Errorf("账号推理映射第 %d 条目标档位不适用于该型号，请更换后重试", i+1)
		}
	}
	return rules, nil
}

func ruleEffortSource(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), "disabled") {
		return "disabled"
	}
	return normalizeReasoningEffortMappingSource(raw)
}

// Keep disabled out of legacy normalization and of non-OpenAI routes.
func ordinaryEffortRules(rows []ReasoningEffortMapping) []ReasoningEffortMapping {
	for i, row := range rows {
		if row.From == "disabled" {
			out := slices.Clone(rows[:i])
			for _, other := range rows[i+1:] {
				if other.From != "disabled" {
					out = append(out, other)
				}
			}
			return out
		}
	}
	return rows
}

type effortHit struct {
	from, to       string
	update         bool
	rewroteUpdates bool
}

func (h effortHit) stamp(r *OpenAIForwardResult) {
	if r != nil && h.to != "" {
		r.RequestedReasoningEffort = &h.from
		if h.update || r.ReasoningEffort == nil {
			r.ReasoningEffort = &h.to
		}
	}
}

func (p openAIReasoningEffortPolicy) selectedRules(a *Account) bool {
	if a == nil || a.Platform != PlatformOpenAI {
		return false
	}
	if a.Extra[OpenAIEffortKey] != nil {
		return true
	}
	for _, r := range p.mappings {
		if r.From == "disabled" {
			return true
		}
	}
	return false
}

func (p openAIReasoningEffortPolicy) resolveSelectedEffort(rules []ReasoningEffortMapping, from, model, target string) (string, error) {
	if from == "" || from == "disabled" && openai.GPT63ModelID(model) == "" {
		return "", nil
	}
	var group ReasoningEffortMapping
	maxRank, capped := reasoningEffortRank(p.maxEffort)
	deny := capped && NormalizeMaxReasoningEffortOverLimit(p.overLimit) == ReasoningEffortOverLimitDeny
	if from == "disabled" {
		group, _ = selectReasoningEffortMapping(p.mappings, from, model)
		if group.To == "deny" {
			return "", &ReasoningEffortMappingDeniedError{Requested: from}
		}
	}
	rule, ok := selectReasoningEffortMapping(rules, from, model)
	if !ok {
		rule = group
	}
	if rule.To == "" {
		return "", nil
	}
	if rule.To == "deny" {
		return "", &ReasoningEffortMappingDeniedError{Requested: from, AccountRule: true}
	}
	to := rule.To
	rank, _ := reasoningEffortRank(to)
	if deny && (rank > maxRank || from == "disabled") {
		return "", &ReasoningEffortOverLimitError{Requested: from, Max: p.maxEffort}
	}
	if capped && rank > maxRank {
		to = NormalizeMaxReasoningEffort(p.maxEffort)
	}
	if err := openai.ValidateGPT61ReasoningEffort(target, to); err != nil {
		return "", err
	}
	return normalizeOpenAIReasoningEffortForModel(to, target), nil
}

type effortEdit struct {
	start, end int
	to         string
}

var errEffortRewrite = errors.New("未能应用账号推理规则，未向上游发送，请核对请求档位后重试")

var effortTopPaths = [...]string{"reasoning.effort", "reasoning_effort", "output_config.effort"}

// A native persistent node is governed solely by the legacy ceiling, even if
// the same node also contains an effort string.
func explicitTopEffort(raw []byte, path string, mem *wsMaterializer) string {
	if path == "reasoning.effort" && mem.get(raw, "reasoning.experimental.persistent").IsObject() {
		return ""
	}
	return ruleEffortSource(mem.get(raw, path).Str)
}

// Only retain offsets into the attempt's immutable base. A channel transform
// can remove other input items, so align updates by occurrence, not input index.
func mapSelectedEffort(original, base []byte, model, target string, a *Account, p openAIReasoningEffortPolicy, mem *wsMaterializer) ([]byte, effortHit, error) {
	var hit effortHit
	if !p.selectedRules(a) {
		return base, hit, nil
	}
	var rules []ReasoningEffortMapping
	if v := a.Extra[OpenAIEffortKey]; v != nil {
		rules, _ = decodeAccountEffort(a.Platform, v)
	}
	if len(rules) == 0 && openai.GPT63ModelID(model) == "" {
		return base, hit, nil
	}
	var edits []effortEdit
	add := func(field gjson.Result, to string) error {
		if field.Type != gjson.String || field.Index <= 0 || field.Index+len(field.Raw) > len(base) || string(base[field.Index:field.Index+len(field.Raw)]) != field.Raw {
			return errEffortRewrite
		}
		if field.Str != to {
			if mem != nil && len(edits) == cap(edits) {
				if _, err := mem.reserveText(int64(len(edits)+1) * 128); err != nil {
					return err
				}
			}
			edits = append(edits, effortEdit{field.Index, field.Index + len(field.Raw), to})
		}
		return nil
	}
	// Resolve each distinct source once even for long Codex histories.
	type decision struct {
		to  string
		err error
	}
	decisions := map[string]decision{}
	decide := func(from string) decision {
		if d, ok := decisions[from]; ok {
			return d
		}
		to, err := p.resolveSelectedEffort(rules, from, model, target)
		d := decision{to, err}
		decisions[from] = d
		return d
	}
	top := false
	for i, path := range effortTopPaths {
		var from string
		if p.retry != nil {
			// An empty source is authoritative. A group-generated fallback is not
			// an explicit client selection.
			from = p.retry.top[i]
		} else {
			from = explicitTopEffort(original, path, mem)
		}
		if from == "" {
			continue
		}
		d := decide(from)
		if d.err != nil {
			return base, hit, d.err
		}
		if d.to != "" {
			if err := add(mem.get(base, path), d.to); err != nil {
				return base, hit, err
			}
			if !top {
				hit = effortHit{from: from, to: d.to}
			}
		}
		top = true
	}
	if bytes.Contains(original, []byte(responsesConfigurationUpdate)) || JSONMayEscapePlainASCII(original) {
		input := func(body []byte) gjson.Result {
			if mem == nil {
				return parseRawJSONView(body).Get("input")
			}
			return mem.get(body, "input")
		}
		var sources []string
		last := -1
		relevant := false
		if in := input(original); in.IsArray() {
			mem.forEachArray(in, func(_, item gjson.Result) bool {
				if mem.resultGet(item, "type").Str != responsesConfigurationUpdate {
					return true
				}
				from := ruleEffortSource(mem.resultGet(item, "reasoning.effort").Str)
				if mem.resultGet(item, "reasoning.experimental.persistent").IsObject() || from == "disabled" && openai.GPT63ModelID(model) == "" {
					from = ""
				}
				if from != "" {
					last = len(sources)
				}
				if mem != nil && len(sources) == cap(sources) {
					if _, err := mem.reserveText(int64(len(sources)+1) * 64); err != nil {
						return false
					}
				}
				sources = append(sources, from)
				return true
			})
		}
		if mem != nil && mem.err != nil {
			return base, hit, mem.err
		}
		if last >= 0 {
			hit = effortHit{}
			if p.retry != nil && p.retry.update != "" {
				sources[last] = p.retry.update
			}
			from := sources[last]
			d := decide(from)
			if d.err != nil {
				return base, hit, d.err
			}
			if d.to != "" {
				hit = effortHit{from: from, to: d.to, update: true}
				relevant = true
			}
			if !relevant && decide("disabled").to != "" {
				relevant = slices.Contains(sources, "disabled")
			}
		}
		if relevant {
			beforeUpdates := len(edits)
			idx := 0
			var failure error
			if in := input(base); in.IsArray() {
				mem.forEachArray(in, func(_, item gjson.Result) bool {
					if mem.resultGet(item, "type").Str != responsesConfigurationUpdate {
						return true
					}
					if idx >= len(sources) {
						failure = errEffortRewrite
						return false
					}
					i := idx
					idx++
					from := sources[i]
					if i != last && from != "disabled" {
						return true
					}
					d := decide(from)
					if d.err != nil || d.to == "" {
						return true
					}
					field := mem.resultGet(item, "reasoning.effort")
					if ruleEffortSource(field.Str) != from {
						expected, _ := mapReasoningEffort(from, p.mappings, mem.get(original, "model").String())
						if expected != ruleEffortSource(field.Str) {
							expected, _ = mapReasoningEffort(from, p.mappings, mem.get(base, "model").String())
						}
						if ruleEffortSource(field.Str) != expected && (p.maxEffort == "" || ruleEffortSource(field.Str) != p.maxEffort) {
							failure = errEffortRewrite
							return false
						}
					}
					failure = add(field, d.to)
					return failure == nil
				})
			}
			if failure != nil {
				return base, hit, failure
			}
			hit.rewroteUpdates = len(edits) > beforeUpdates
			if idx != len(sources) {
				return base, hit, errEffortRewrite
			}
		}
	}
	if mem != nil && mem.err != nil {
		return base, hit, mem.err
	}
	if len(edits) == 0 {
		return base, hit, nil
	}
	slices.SortFunc(edits, func(x, y effortEdit) int { return x.start - y.start })
	size := len(base)
	for _, edit := range edits {
		size += len(edit.to) + 2 - (edit.end - edit.start)
	}
	var owner *pkghttputil.WSBodyMemoryOwner
	if mem != nil {
		var err error
		owner, err = pkghttputil.ReserveWSBodyMemoryOwner(mem.ctx, int64(size))
		if err != nil {
			return base, hit, err
		}
	}
	out := make([]byte, 0, size)
	off := 0
	for _, e := range edits {
		out = append(out, base[off:e.start]...)
		out = append(out, '"')
		out = append(out, e.to...)
		out = append(out, '"')
		off = e.end
	}
	out = append(out, base[off:]...)
	out, err := mem.track(out, owner, nil)
	return out, hit, err
}
