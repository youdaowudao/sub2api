package service

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"sync"

	"github.com/Wei-Shaw/sub2api/internal/model"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	OpenAIResponsesHistoryFailoverReason  GatewayFailureReason = "invalid_encrypted_content"
	OpenAICompactionHistoryFailoverReason GatewayFailureReason = "invalid_compaction_state"
)

func (reason GatewayFailureReason) IsResponsesHistoryFailure() bool {
	return reason == OpenAIResponsesHistoryFailoverReason || reason == OpenAICompactionHistoryFailoverReason
}

func responsesHistoryFailoverEnabled() bool {
	cached, _ := gatewayForwardingCache.Load().(*cachedGatewayForwardingSettings)
	return cached != nil && cached.openAIResponsesHistoryFailoverEnabled
}

type openAIWSHistoryKey struct{}

// The frame stays under the WS memory owner's control. Only grant permission
// here and inspect the original frame synchronously on a matching rejection.
func (s *OpenAIGatewayService) WithOpenAIWSHistoryFailover(ctx context.Context) context.Context {
	if !responsesHistoryFailoverEnabled() {
		return ctx
	}
	return context.WithValue(ctx, openAIWSHistoryKey{}, true)
}

type openAIResponsesHistoryKey struct{}

type openAIResponsesHistory struct {
	replayable func() bool
	headers    http.Header
}

// Only the customer Responses handler grants permission. Keep the ingress body
// across attempts and inspect it once, on demand, before changing accounts.
func (s *OpenAIGatewayService) WithOpenAIResponsesHistoryFailover(ctx context.Context, original []byte, headers http.Header) context.Context {
	if !responsesHistoryFailoverEnabled() {
		return ctx
	}
	return context.WithValue(ctx, openAIResponsesHistoryKey{}, &openAIResponsesHistory{
		replayable: sync.OnceValue(func() bool { return s.openAIResponsesHistoryReplayable(original) }),
		headers:    headers.Clone(),
	})
}

func (s *OpenAIGatewayService) openAIResponsesHistoryReplayable(original []byte) bool {
	view := parseRawJSONView(original)
	previous := view.Get("previous_response_id")
	if previous.Type != gjson.Null && strings.TrimSpace(previous.String()) != "" {
		return false
	}
	if view.Get("conversation").Type != gjson.Null {
		return false
	}
	// The legacy ingress adapter can turn role=tool into a function_call_output.
	// Inspect the converted history only after checking the original anchors.
	if view.Get("messages").IsArray() {
		normalized, _, err := normalizeOpenAIResponsesLegacyIngressWithConfig(s.cfg, original)
		if err != nil {
			return false
		}
		view = parseRawJSONView(normalized)
	}
	input := view.Get("input")
	if !input.IsArray() && !input.IsObject() {
		return true
	}
	calls := make(map[string]bool)
	results := make(map[string]bool)
	references := make(map[string]bool)
	itemIDs := make(map[string]bool)
	check := func(item gjson.Result) bool {
		typ := strings.ToLower(strings.TrimSpace(item.Get("type").String()))
		role := strings.ToLower(strings.TrimSpace(item.Get("role").String()))
		callID := strings.TrimSpace(item.Get("call_id").String())
		id := strings.TrimSpace(item.Get("id").String())
		if typ != "item_reference" && id != "" {
			itemIDs[id] = true
		}
		switch {
		case typ == "item_reference":
			references[id] = true
		case role == "tool" || role == "function" || typ == "computer_call_output" || isGrokReplayOutputType(typ) || isCodexToolCallOutputItemType(typ):
			if callID == "" && (role == "tool" || role == "function") {
				callID = strings.TrimSpace(item.Get("tool_call_id").String())
			}
			if callID == "" {
				return role != "tool" && role != "function" && isStandaloneNamedFunctionCallOutput(typ, callID, item.Get("name").String())
			}
			results[callID] = true
		case typ == "computer_call" || isCodexToolCallContextItemType(typ):
			if callID != "" {
				calls[callID] = true
			}
		}
		return true
	}
	if input.IsObject() {
		if !check(input) {
			return false
		}
	} else {
		valid := true
		input.ForEach(func(_, item gjson.Result) bool {
			valid = check(item)
			return valid
		})
		if !valid {
			return false
		}
	}
	for id := range references {
		if !itemIDs[id] && !calls[id] {
			return false
		}
	}
	for id := range results {
		if !calls[id] {
			return false
		}
	}
	return true
}

// Both error objects can be present. A client error in one must not hide a
// permission, safety or context rejection in the other.
func isOpenAIResponsesHistoryFailure(status int, payload []byte, message string) bool {
	reason := GatewayFailureReason(openAIStreamFailedEventErrorCode(payload))
	if !reason.IsResponsesHistoryFailure() || !gjson.ValidBytes(payload) {
		return false
	}
	if !isOpenAIStreamDeterministicClientError(payload, message) || isOpenAIContextWindowError(message, payload) {
		return false
	}
	if hit, _, _, _, _ := DetectOpenAIUpstreamSafetyRefusal(status, payload); hit {
		return false
	}
	for _, path := range openAIStreamErrorStatusPaths {
		if status := gjson.GetBytes(payload, path).Int(); status >= 400 && status != http.StatusBadRequest {
			return false
		}
	}
	for _, path := range []string{"response.error", "error"} {
		obj := gjson.GetBytes(payload, path)
		code := obj.Get("code")
		if code.Type != gjson.Null && strings.TrimSpace(code.String()) != "" &&
			(code.Type != gjson.String || strings.TrimSpace(code.Str) != string(reason)) {
			return false
		}
		typ := strings.ToLower(strings.TrimSpace(obj.Get("type").String()))
		text := strings.ToLower(typ + " " + obj.Get("message").String())
		if isOpenAIStreamNonClientProviderCode(typ) || isOpenAIStreamGenericServerCodeOrType(typ) ||
			isOpenAIContextWindowError(typ, nil) ||
			typ == "invalid_prompt" || strings.Contains(text, "content_filter") || strings.Contains(text, "moderation") ||
			hasOpenAIStreamProviderOrAuthErrorMarker(text) || strings.Contains(text, "permission") ||
			hasOpenAIStreamNonRetryableMarker(text) {
			return false
		}
	}
	return true
}

// Called only for response.failed after the existing classifier declined
// failover. A passthrough heartbeat can race the first output check.
func (s *OpenAIGatewayService) historyFailover(ctx context.Context, c *gin.Context, resp *http.Response, account *Account, passthrough bool, payload []byte, message string, bareError []byte) (failure *UpstreamFailoverError, committed bool) {
	history, _ := ctx.Value(openAIResponsesHistoryKey{}).(*openAIResponsesHistory)
	if history == nil || resp == nil || resp.StatusCode != http.StatusOK || account == nil ||
		!isOpenAIResponsesHistoryFailure(resp.StatusCode, payload, message) {
		return nil, false
	}
	if len(bareError) != 0 && (openAIStreamFailedEventErrorCode(bareError) != openAIStreamFailedEventErrorCode(payload) ||
		!isOpenAIResponsesHistoryFailure(resp.StatusCode, bareError, extractOpenAISSEErrorMessage(bareError))) {
		return nil, false
	}
	return s.httpHistoryFailover(ctx, c, resp, account, passthrough, history, payload, message)
}

func isCompactionHistoryRejection(status int, body []byte, message string) bool {
	return openAIStreamFailedEventErrorCode(body) == string(OpenAICompactionHistoryFailoverReason) &&
		isOpenAIResponsesHistoryFailure(status, body, message)
}

func (s *OpenAIGatewayService) httpHistoryFailover(ctx context.Context, c *gin.Context, resp *http.Response, account *Account, passthrough bool, history *openAIResponsesHistory, payload []byte, message string) (*UpstreamFailoverError, bool) {
	if StopOpenAICompactSSEKeepaliveCommitted(c) || c.Writer.Written() || IsResponseCommitted(c) {
		return nil, true
	}
	if c.Request.Context().Err() != nil || !history.replayable() {
		return nil, false
	}
	failure := s.newHistoryFailover(ctx, c, resp, account, passthrough, payload, message)
	if failure == nil {
		return nil, false
	}
	// Discard request and turn identifiers set by the failed attempt.
	headers := c.Writer.Header()
	clear(headers)
	maps.Copy(headers, history.headers.Clone())
	return failure, false
}

func (s *OpenAIGatewayService) newHistoryFailover(ctx context.Context, c *gin.Context, resp *http.Response, account *Account, passthrough bool, payload []byte, message string) *UpstreamFailoverError {
	reason := GatewayFailureReason(openAIStreamFailedEventErrorCode(payload))
	originalMessage := message
	source := codexAccountIdentitySource(c, account)
	redact := func(text string) string {
		return sanitizeOpenAIPassthroughClientErrorText(source, string(redactAgentIdentitySensitiveBodyForAccount(ctx, nil, source, []byte(text))))
	}
	errType, _, param := extractOpenAISSETerminalErrorFields(source, payload)
	code := string(reason)
	errType, param = redact(errType), redact(param)
	if errType == "" {
		errType = openAIUpstreamClientErrorFallbackType
	}
	message = redact(message)
	if message == "" {
		message = openAIUpstreamClientErrorFallbackMessage
	}
	fields := gin.H{"type": errType, "code": code, "message": message}
	if param != "" {
		fields["param"] = param
	}
	body, _ := json.Marshal(gin.H{"error": fields})
	if ctx.Err() != nil || (c.Request != nil && c.Request.Context().Err() != nil) {
		return nil
	}
	failure := &UpstreamFailoverError{
		StatusCode:        http.StatusBadRequest,
		ResponseBody:      body,
		Stage:             GatewayFailureStageRequestCompatibility,
		Scope:             GatewayFailureScopeRequest,
		Reason:            reason,
		NextAccountAction: NextAccountRetry,
	}
	event := s.buildOpenAIStreamUpstreamError(account, passthrough, resp.Header.Get("x-request-id"), "failover", body, message)
	event.UpstreamStatusCode = failure.StatusCode
	event.Stage, event.Scope, event.Reason = string(failure.Stage), string(failure.Scope), string(failure.Reason)
	setOpsUpstreamError(c, event.UpstreamStatusCode, event.Message, event.Detail)
	if reason == OpenAIResponsesHistoryFailoverReason {
		// Encrypted history uses the existing event match and rechecks the rule on exhaustion.
		failure.historyRule = &responsesHistoryRule{event: appendOpsUpstreamError(c, event, body)}
		return failure
	}
	// WS HTTP bridge failures use their own exhaustion frame, without HTTP rules.
	if !(resp.StatusCode == http.StatusBadRequest && passthrough) {
		failure.historyRule = matchCompactionHistoryRule(c, event.Platform, resp.StatusCode, payload, originalMessage, redact)
	}
	event.SkipMonitoring = failure.historyRule != nil && failure.historyRule.rule != nil && failure.historyRule.rule.SkipMonitoring
	recorded := appendOpsUpstreamError(c, event)
	if failure.historyRule != nil {
		failure.historyRule.event = recorded
	}
	return failure
}

// Preserve the semantic rule inputs separately from the generic, sanitized
// 400 response. Only a cold, unresolved match needs a bounded body prefix.
type responsesHistoryRule struct {
	rule     *model.ErrorPassthroughRule
	platform string
	status   int
	message  string
	event    *OpsUpstreamErrorEvent
	pending  []byte
}

func matchCompactionHistoryRule(c *gin.Context, platform string, status int, payload []byte, message string, redact func(string) string) *responsesHistoryRule {
	rules := getBoundErrorPassthroughService(c)
	if rules == nil {
		return nil
	}
	matchBody := payload
	if status == http.StatusBadRequest {
		platform = PlatformOpenAI
	} else {
		status = openAIStreamFailedEventSemanticStatus(payload, message)
		matchBody = openAIStreamFailedEventPassthroughBody(payload, message)
	}

	var selected *model.ErrorPassthroughRule
	var pending []byte
	// Do not warm Redis/DB on a recovered attempt, including buffered SSE.
	snapshot := rules.localRules()
	if snapshot == nil {
		pending = bytes.Clone(matchBody[:min(len(matchBody), maxBodyMatchLen)])
	} else {
		selected = rules.matchRules(snapshot, []string{strings.ToLower(platform)}, status, matchBody, false)
	}
	if selected == nil && pending == nil {
		return nil
	}
	// Never keep an unredacted upstream message for use as a client reply.
	return &responsesHistoryRule{
		rule: selected, platform: platform, status: status,
		message: redact(ExtractUpstreamErrorMessage(matchBody)), pending: pending,
	}
}

func (e *UpstreamFailoverError) ApplyResponsesHistoryRule(c *gin.Context) (int, string, string, bool) {
	decision := e.historyRule
	if decision == nil || decision.event == nil {
		return 0, "", "", false
	}
	if e.Reason == OpenAIResponsesHistoryFailoverReason {
		status, typ, message, rule, matched := applyErrorPassthroughRuleWithRule(
			c, decision.event.Platform, e.StatusCode, e.ResponseBody, e.StatusCode, openAIUpstreamClientErrorFallbackType, "",
		)
		decision.event.SkipMonitoring = matched && rule.SkipMonitoring
		return status, typ, message, matched
	}
	if decision.pending != nil {
		// Only the selected exhausted attempt can use the single cold lookup.
		body := decision.pending
		decision.pending = nil
		if rules := getBoundErrorPassthroughService(c); rules != nil {
			decision.rule = rules.MatchRule(decision.platform, decision.status, body)
			decision.event.SkipMonitoring = decision.rule != nil && decision.rule.SkipMonitoring
		}
	}
	if decision.rule == nil {
		return 0, "", "", false
	}
	status, typ, message, _, matched := applyMatchedErrorPassthroughRule(c, decision.rule, decision.status, decision.message)
	return status, typ, message, matched
}
