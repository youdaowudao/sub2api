package service

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
)

func NormalizeCodexDelegationBootstrap(body []byte, memories ...*wsMaterializer) ([]byte, bool) {
	mem := firstWSMaterializer(memories)
	if !MayContainCodexCallOutputCandidate(body, "create_thread", "send_message_to_thread") {
		return body, false
	}
	// 已有任务通过 send_message_to_thread 唤醒时会携带 previous_response_id；
	// 完整历史回放还会带有已配对的调用项。delegation 仍是客户端注入的用户输入，
	// 不属于这些历史调用的结果，因此允许它与可明确配对的历史上下文共存。
	return NormalizeCodexCallOutputBootstrap(body, func(item map[string]any) bool { return isCodexDelegationCandidate(item, mem) }, true, mem)
}

func NormalizeCodexAutomationBootstrap(body []byte, memories ...*wsMaterializer) ([]byte, bool) {
	mem := firstWSMaterializer(memories)
	if !MayContainCodexCallOutputCandidate(body, "automation_update") {
		return body, false
	}
	// 定时任务复用已有长对话时，会在历史调用上下文之后追加 automation_update heartbeat，
	// 也可能携带 previous_response_id；它仍是客户端注入的触发消息而非历史工具调用的结果，
	// 因此允许它与可明确配对的历史上下文共存。
	return NormalizeCodexCallOutputBootstrap(body, func(item map[string]any) bool { return isCodexAutomationCandidate(item, mem) }, true, mem)
}

// MayContainCodexCallOutputCandidate is a necessary condition for a bootstrap
// candidate, checked before the full uniqueness scan and decode. Its type and
// tool name are JSON strings, which appear literally unless a \u escape spells
// their letters; without either, normalization cannot change the body. Escapes
// that real clients emit (control characters, HTML-safe and non-ASCII runes)
// cannot spell those letters and must not force the full decode.
//
// Tool declarations carry the same names, so a literal hit is confirmed by a
// zero-copy scan for an input item of type function_call_output whose name
// starts with one of toolNames. The full path rejects bodies with duplicate
// members, and without duplicates the scan reads the same values as the
// decoder.
func MayContainCodexCallOutputCandidate(body []byte, toolNames ...string) bool {
	if !JSONMayEscapePlainASCII(body) && !containsCodexCallOutputLiterals(body, toolNames) {
		return false
	}
	return ResponsesInputHasFunctionCallOutputNamed(body, toolNames...)
}

func containsCodexCallOutputLiterals(body []byte, toolNames []string) bool {
	if !bytes.Contains(body, []byte("function_call_output")) {
		return false
	}
	for _, name := range toolNames {
		if bytes.Contains(body, []byte(name)) {
			return true
		}
	}
	return false
}

func NormalizeCodexCallOutputBootstrap(body []byte, isCandidate func(map[string]any) bool, allowHistoricalContext bool, memories ...*wsMaterializer) ([]byte, bool) {
	mem := firstWSMaterializer(memories)
	if !hasUniqueJSONMembers(body, mem) {
		return body, false
	}
	var request map[string]any
	if err := mem.decode(body, &request); err != nil {
		return body, false
	}
	if previousResponseID, exists := request["previous_response_id"]; exists {
		value, ok := previousResponseID.(string)
		if !ok || (!allowHistoricalContext && strings.TrimSpace(value) != "") {
			return body, false
		}
	}
	input, ok := request["input"].([]any)
	if !ok {
		return body, false
	}

	// Responses built-ins follow the *_call / *_call_output naming convention,
	// so classify by the wire type shape instead of maintaining an incomplete
	// allowlist. Delegation and automation may coexist with historical anchors
	// only when their IDs make them unambiguous.
	for _, raw := range input {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		typ := stringField(item, "type")
		if isCandidate(item) {
			if !hasMissingOrBlankCallID(item) {
				return body, false
			}
			continue
		}
		if allowHistoricalContext && isCodexCoexistingStandaloneOutput(item, mem) {
			continue
		}
		if typ == "item_reference" {
			if allowHistoricalContext && strings.TrimSpace(stringField(item, "id")) != "" {
				continue
			}
			return body, false
		}
		if isResponsesServerSideCallType(typ) {
			if allowHistoricalContext {
				continue
			}
			return body, false
		}
		if typ == "tool_search_call" {
			if allowHistoricalContext && (strings.TrimSpace(stringField(item, "call_id")) != "" || strings.TrimSpace(stringField(item, "id")) != "") {
				continue
			}
			return body, false
		}
		if strings.HasSuffix(typ, "_call") || isResponsesCallOutputType(typ) {
			if allowHistoricalContext && strings.TrimSpace(stringField(item, "call_id")) != "" {
				continue
			}
			return body, false
		}
	}

	changed := false
	for i, raw := range input {
		item, ok := raw.(map[string]any)
		if !ok || !isCandidate(item) {
			continue
		}
		output, ok := item["output"].(string)
		if !ok {
			continue
		}
		input[i] = map[string]any{
			"type": "message",
			"role": "user",
			"content": []any{map[string]any{
				"type": "input_text",
				"text": output,
			}},
		}
		changed = true
	}
	if !changed {
		return body, false
	}
	normalized, err := mem.marshal(request)
	if err != nil {
		return body, false
	}
	return normalized, true
}

func hasUniqueJSONMembers(body []byte, mem *wsMaterializer) bool {
	if mem != nil {
		release, err := wsJSONDecodeScope(mem.ctx, body)
		if err != nil {
			if errors.Is(err, pkghttputil.ErrRequestBodyMemoryBudget) {
				mem.err = err
			}
			return false
		}
		defer release()
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	if !consumeUniqueJSONValue(decoder) {
		return false
	}
	_, err := decoder.Token()
	return err == io.EOF
}

func consumeUniqueJSONValue(decoder *json.Decoder) bool {
	token, err := decoder.Token()
	if err != nil {
		return false
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return true
	}

	switch delim {
	case '{':
		members := make(map[string]struct{})
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return false
			}
			key, ok := keyToken.(string)
			if !ok {
				return false
			}
			if _, duplicate := members[key]; duplicate {
				return false
			}
			members[key] = struct{}{}
			if !consumeUniqueJSONValue(decoder) {
				return false
			}
		}
		end, err := decoder.Token()
		return err == nil && end == json.Delim('}')
	case '[':
		for decoder.More() {
			if !consumeUniqueJSONValue(decoder) {
				return false
			}
		}
		end, err := decoder.Token()
		return err == nil && end == json.Delim(']')
	default:
		return false
	}
}

func isResponsesCallOutputType(typ string) bool {
	return strings.HasSuffix(typ, "_call_output") || typ == "tool_search_output"
}

// isResponsesServerSideCallType 识别服务端托管的 Responses *_call 历史项。
// 这类项不与客户端 *_call_output 配对，协议上不带 call_id（且 store=false 回放可能无 id）。
func isResponsesServerSideCallType(typ string) bool {
	switch typ {
	case "web_search_call", "x_search_call", "file_search_call", "code_interpreter_call", "image_generation_call", "mcp_call":
		return true
	default:
		return false
	}
}

func hasMissingOrBlankCallID(item map[string]any) bool {
	callIDValue, exists := item["call_id"]
	if !exists {
		return true
	}
	callID, isString := callIDValue.(string)
	return isString && strings.TrimSpace(callID) == ""
}

// isCodexCoexistingStandaloneOutput 允许同一请求中的合法兄弟 Codex ExternalMessage 共存：
//  1. automation_update 与 delegation（create_thread/send_message_to_thread）可共存，避免两步归一化互相死锁；
//  2. namespace=="agent" 的 standalone 环境上下文（如 browser_tabs/terminal_info）与 codex_app 任务触发独立，
//     不应阻断 automation/delegation 归一化。
//
// 注意：不放行 codex_app/codex_tui 下畸形的非候选输出，保留原有拒绝语义。
func isCodexCoexistingStandaloneOutput(item map[string]any, mem *wsMaterializer) bool {
	if !hasMissingOrBlankCallID(item) {
		return false
	}
	if isCodexAutomationCandidate(item, mem) || isCodexDelegationCandidate(item, mem) {
		return true
	}
	if stringField(item, "type") != "function_call_output" ||
		stringField(item, "namespace") != "agent" ||
		strings.TrimSpace(stringField(item, "name")) == "" {
		return false
	}
	_, ok := item["output"].(string)
	return ok
}

func isCodexDelegationCandidate(item map[string]any, mem *wsMaterializer) bool {
	if stringField(item, "type") != "function_call_output" ||
		!isCodexDelegationTool(stringField(item, "namespace"), stringField(item, "name")) {
		return false
	}
	output, ok := item["output"].(string)
	return ok && validCodexDelegationEnvelope(output, mem)
}

func IsCodexAutomationCandidate(item map[string]any) bool {
	return isCodexAutomationCandidate(item, nil)
}

func isCodexAutomationCandidate(item map[string]any, mem *wsMaterializer) bool {
	if stringField(item, "type") != "function_call_output" ||
		stringField(item, "namespace") != "codex_app" ||
		stringField(item, "name") != "automation_update" {
		return false
	}
	output, ok := item["output"].(string)
	return ok && (validCodexAutomationBootstrap(output, mem) || ValidCodexAutomationHeartbeat(output))
}

func stringField(item map[string]any, key string) string {
	value, _ := item[key].(string)
	return value
}

func isCodexDelegationTool(namespace, name string) bool {
	return (namespace == "codex_app" || namespace == "codex_tui") &&
		(name == "create_thread" || name == "send_message_to_thread")
}

func validCodexAutomationBootstrap(value string, mem *wsMaterializer) bool {
	if mem != nil && strings.Contains(value, "\r\n") {
		release, err := mem.reserveText(int64(len(value)))
		if err != nil {
			return false
		}
		defer release()
	}
	normalized := strings.ReplaceAll(value, "\r\n", "\n")
	if strings.ContainsRune(normalized, '\r') {
		return false
	}
	var lines [5]string
	var ok bool
	for i := range lines {
		lines[i], normalized, ok = strings.Cut(normalized, "\n")
		if !ok {
			return false
		}
	}
	if _, ok := codexAutomationHeaderValue(lines[0], "Automation: "); !ok {
		return false
	}
	automationID, ok := codexAutomationHeaderValue(lines[1], "Automation ID: ")
	if !ok || !validCodexAutomationID(automationID) {
		return false
	}
	expectedMemory := "Automation memory: $CODEX_HOME/automations/" + automationID + "/memory.md"
	if lines[2] != expectedMemory {
		return false
	}
	lastRun, ok := codexAutomationHeaderValue(lines[3], "Last run: ")
	if !ok || !validCodexAutomationLastRun(lastRun) || lines[4] != "" {
		return false
	}
	return strings.TrimSpace(normalized) != ""
}

func codexAutomationHeaderValue(line, prefix string) (string, bool) {
	if !strings.HasPrefix(line, prefix) {
		return "", false
	}
	value := strings.TrimPrefix(line, prefix)
	return value, value != "" && strings.TrimSpace(value) == value
}

func validCodexAutomationID(value string) bool {
	if len(value) == 0 || len(value) > 128 || value == "." || value == ".." {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' {
			continue
		}
		return false
	}
	return true
}

func validCodexAutomationLastRun(value string) bool {
	if value == "never" {
		return true
	}
	separator := strings.LastIndex(value, " (")
	if separator <= 0 || !strings.HasSuffix(value, ")") {
		return false
	}
	runAt, err := time.Parse(time.RFC3339Nano, value[:separator])
	if err != nil {
		return false
	}
	epochMillis, err := strconv.ParseInt(value[separator+2:len(value)-1], 10, 64)
	return err == nil && runAt.UnixMilli() == epochMillis
}

// validCodexAutomationHeartbeat 校验 Codex Desktop 生成的 <heartbeat> 触发信封。
// Codex Desktop 通过字符串拼接写入 <instructions> 正文，不会对用户 prompt 中的
// `&`、`<OrderNo>` 等字符做 XML 转义，因此外层标签仍按精确字面量严格校验，
// 而 <instructions>...</instructions> 内部作为原始文本提取。
func ValidCodexAutomationHeartbeat(value string) bool {
	rest := strings.TrimSpace(value)
	if !strings.HasPrefix(rest, "<heartbeat>") || !strings.HasSuffix(rest, "</heartbeat>") {
		return false
	}
	inner := rest[len("<heartbeat>") : len(rest)-len("</heartbeat>")]

	fields := make(map[string]string, 3)
	for {
		inner = strings.TrimSpace(inner)
		if inner == "" {
			break
		}
		var tagName, closeTag string
		switch {
		case strings.HasPrefix(inner, "<automation_id>"):
			tagName, closeTag = "automation_id", "</automation_id>"
		case strings.HasPrefix(inner, "<current_time_iso>"):
			tagName, closeTag = "current_time_iso", "</current_time_iso>"
		case strings.HasPrefix(inner, "<instructions>"):
			tagName, closeTag = "instructions", "</instructions>"
		default:
			return false
		}
		if _, duplicate := fields[tagName]; duplicate {
			return false
		}
		inner = inner[len("<")+len(tagName)+len(">"):]
		var end int
		if tagName == "instructions" {
			end = findHeartbeatInstructionsEnd(inner, fields)
		} else {
			end = strings.Index(inner, closeTag)
		}
		if end < 0 {
			return false
		}
		fields[tagName] = inner[:end]
		inner = inner[end+len(closeTag):]
	}

	id, hasID := fields["automation_id"]
	if !hasID || strings.TrimSpace(id) != id || !validCodexAutomationID(id) {
		return false
	}
	timestamp, hasTime := fields["current_time_iso"]
	instructions, hasInstructions := fields["instructions"]
	if hasTime != hasInstructions {
		return false
	}
	if hasTime {
		if strings.TrimSpace(timestamp) != timestamp {
			return false
		}
		if _, err := time.Parse(time.RFC3339Nano, timestamp); err != nil {
			return false
		}
		if strings.TrimSpace(instructions) == "" || strings.Contains(instructions, "</heartbeat>") {
			return false
		}
	}
	return true
}

// findHeartbeatInstructionsEnd 寻找与当前 <instructions> 配对的结束标签偏移。
// 允许正文内包含字面量 `</instructions>`，仅当其后（跳过空白）紧跟信封结尾或尚未出现的
// 合法兄弟标签（`<automation_id>` / `<current_time_iso>`）时才视为结束边界；
// 若其后紧跟重复标签，直接返回 -1 拒绝。
func findHeartbeatInstructionsEnd(inner string, fields map[string]string) int {
	const closeTag = "</instructions>"
	offset := 0
	for {
		rel := strings.Index(inner[offset:], closeTag)
		if rel < 0 {
			return -1
		}
		end := offset + rel
		after := strings.TrimSpace(inner[end+len(closeTag):])
		if after == "" {
			return end
		}
		if strings.HasPrefix(after, "<instructions>") {
			return -1
		}
		if strings.HasPrefix(after, "<automation_id>") {
			if _, seen := fields["automation_id"]; !seen {
				return end
			}
			return -1
		}
		if strings.HasPrefix(after, "<current_time_iso>") {
			if _, seen := fields["current_time_iso"]; !seen {
				return end
			}
			return -1
		}
		offset = end + len(closeTag)
	}
}

func validCodexDelegationEnvelope(value string, mem *wsMaterializer) bool {
	if mem != nil {
		// The XML decoder token buffers and childText may grow while
		// validating the decoded envelope. Reserve their temporary storage.
		size := int64(len(value))
		bound, err := wsMemoryAdd(size, size)
		if err == nil {
			bound, err = wsMemoryAdd(bound, bound)
		}
		if err != nil {
			mem.err = err
			return false
		}
		release, err := mem.reserveText(bound)
		if err != nil {
			return false
		}
		defer release()
	}
	decoder := xml.NewDecoder(strings.NewReader(value))
	var rootSeen, sourceSeen, inputSeen bool
	var childName string
	var childText bytes.Buffer
	depth := 0
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return rootSeen && depth == 0 && sourceSeen && inputSeen
		}
		if err != nil {
			return false
		}
		switch current := token.(type) {
		case xml.StartElement:
			depth++
			if current.Name.Space != "" || len(current.Attr) != 0 || (depth == 1 && current.Name.Local != "codex_delegation") || depth > 2 {
				return false
			}
			if depth == 1 {
				if rootSeen {
					return false
				}
				rootSeen = true
				continue
			}
			if current.Name.Local != "source_thread_id" && current.Name.Local != "input" {
				return false
			}
			childName = current.Name.Local
			childText.Reset()
		case xml.EndElement:
			if current.Name.Space != "" {
				return false
			}
			if depth == 2 {
				if current.Name.Local != childName || strings.TrimSpace(childText.String()) == "" {
					return false
				}
				if childName == "source_thread_id" {
					if sourceSeen {
						return false
					}
					sourceSeen = true
				} else {
					if inputSeen {
						return false
					}
					inputSeen = true
				}
				childName = ""
			}
			depth--
			if depth < 0 {
				return false
			}
		case xml.CharData:
			if depth == 2 {
				_, _ = childText.Write(current)
			} else if len(bytes.TrimSpace(current)) != 0 {
				return false
			}
		case xml.Comment:
			return false
		case xml.ProcInst, xml.Directive:
			return false
		}
	}
}
