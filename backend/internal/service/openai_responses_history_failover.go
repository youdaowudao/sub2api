package service

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const OpenAIResponsesHistoryFailoverReason GatewayFailureReason = "invalid_encrypted_content"

type openAIResponsesHistoryKey struct{}

type openAIResponsesHistory struct {
	replayable func() bool
	headers    http.Header
}

// Only the customer Responses handler grants permission. Keep the ingress body
// across attempts and inspect it once, on demand, before changing accounts.
func (s *OpenAIGatewayService) WithOpenAIResponsesHistoryFailover(ctx context.Context, original []byte, headers http.Header) context.Context {
	cached, _ := gatewayForwardingCache.Load().(*cachedGatewayForwardingSettings)
	if cached == nil || !cached.openAIResponsesHistoryFailoverEnabled {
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
func isOpenAIResponsesHistoryFailure(payload []byte, message string) bool {
	if openAIStreamFailedEventErrorCode(payload) != string(OpenAIResponsesHistoryFailoverReason) || !gjson.ValidBytes(payload) {
		return false
	}
	if !isOpenAIStreamDeterministicClientError(payload, message) || isOpenAIContextWindowError(message, payload) {
		return false
	}
	if hit, _, _, _, _ := DetectOpenAIUpstreamSafetyRefusal(http.StatusOK, payload); hit {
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
			(code.Type != gjson.String || strings.TrimSpace(code.Str) != string(OpenAIResponsesHistoryFailoverReason)) {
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
		!isOpenAIResponsesHistoryFailure(payload, message) {
		return nil, false
	}
	if len(bareError) != 0 && !isOpenAIResponsesHistoryFailure(bareError, extractOpenAISSEErrorMessage(bareError)) {
		return nil, false
	}
	if StopOpenAICompactSSEKeepaliveCommitted(c) || c.Writer.Written() || IsResponseCommitted(c) {
		return nil, true
	}
	if c.Request.Context().Err() != nil || !history.replayable() {
		return nil, false
	}
	source := codexAccountIdentitySource(c, account)
	redact := func(text string) string {
		return sanitizeOpenAIPassthroughClientErrorText(source, string(redactAgentIdentitySensitiveBodyForAccount(ctx, nil, source, []byte(text))))
	}
	errType, code, param := extractOpenAISSETerminalErrorFields(source, payload)
	if code == "" {
		code = string(OpenAIResponsesHistoryFailoverReason)
	}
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
	if c.Request.Context().Err() != nil {
		return nil, false
	}
	// The streaming readers set headers before the first client write. Undo
	// this attempt's headers, including upstream request and turn identifiers.
	headers := c.Writer.Header()
	clear(headers)
	maps.Copy(headers, history.headers.Clone())
	failure = &UpstreamFailoverError{
		StatusCode:        http.StatusBadRequest,
		ResponseBody:      body,
		Stage:             GatewayFailureStageRequestCompatibility,
		Scope:             GatewayFailureScopeRequest,
		Reason:            OpenAIResponsesHistoryFailoverReason,
		NextAccountAction: NextAccountRetry,
	}
	event := s.buildOpenAIStreamUpstreamError(account, passthrough, resp.Header.Get("x-request-id"), "failover", body, message)
	event.UpstreamStatusCode = failure.StatusCode
	event.Stage, event.Scope, event.Reason = string(failure.Stage), string(failure.Scope), string(failure.Reason)
	setOpsUpstreamError(c, event.UpstreamStatusCode, event.Message, event.Detail)
	failure.historyEvent = appendOpsUpstreamError(c, event, body)
	return failure, false
}

// The selected attempt can differ from the last upstream event. For a rule
// returning 2xx the recovery logger filters individual events, not the request.
func (e *UpstreamFailoverError) ApplyResponsesHistoryRule(c *gin.Context) (int, string, string, bool) {
	if e.historyEvent == nil {
		return 0, "", "", false
	}
	status, typ, message, rule, matched := applyErrorPassthroughRuleWithRule(
		c, e.historyEvent.Platform, e.StatusCode, e.ResponseBody, e.StatusCode, openAIUpstreamClientErrorFallbackType, "",
	)
	e.historyEvent.SkipMonitoring = matched && rule.SkipMonitoring
	return status, typ, message, matched
}
