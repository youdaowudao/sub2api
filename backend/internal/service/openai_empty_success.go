package service

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	OpenAIResponsesEmptySuccessReason        GatewayFailureReason = "openai_responses_empty_success"
	OpenAIResponsesEmptySuccessCode                               = openAISilentRefusalErrorCode
	OpenAIResponsesEmptySuccessClientMessage                      = "上游未返回有效内容或用量，本次请求未完成。"
)

// openAIEmptySuccessCandidate is local to the existing raw SSE scanner. It is
// deliberately conservative: once a physical frame is not understood, it cannot
// supply a new empty-success failure in this attempt.
type openAIEmptySuccessCandidate struct {
	account       *Account
	eligible      bool
	blankBuffered bool
	event         string
	eventSeen     bool
	dataSeen      bool
}

func newOpenAIHTTPResponseDocumentScanner(scanner *bufio.Scanner, split bufio.SplitFunc, c *gin.Context, account *Account, resp *http.Response) *openAISSEJSONDocumentScanner {
	documents := newOpenAISSEJSONDocumentScanner(scanner)
	if c != nil && c.Request != nil && c.Request.URL != nil &&
		account != nil && account.IsOpenAIApiKey() && resp != nil && resp.StatusCode == http.StatusOK {
		path := c.Request.URL.Path
		_, transformed := resp.Body.(*responsesClientToolStreamBody)
		if !transformed && !isExplicitOpenAICompactContext(c) && GetOpenAIClientTransport(c) != OpenAIClientTransportWS && (path == "/v1/responses" || path == "/responses") {
			candidate := &openAIEmptySuccessCandidate{account: account, eligible: true}
			documents.emptySuccess = candidate
			split = candidate.observeSplit(split)
		}
	}
	scanner.Split(split)
	return documents
}

// Peek only at bytes the original split already received. Never perform a
// second Scan or read ahead: the original reader/consumer timing and dynamic
// first-output limit must remain authoritative.
func (s *openAIEmptySuccessCandidate) observeSplit(next bufio.SplitFunc) bufio.SplitFunc {
	return func(data []byte, atEOF bool) (advance int, token []byte, err error) {
		s.blankBuffered = false
		advance, token, err = next(data, atEOF)
		if s.eligible && err == nil && token != nil && !atEOF && advance > 0 && advance <= len(data) {
			remaining := data[advance:]
			s.blankBuffered = bytes.HasPrefix(remaining, []byte("\n")) || bytes.HasPrefix(remaining, []byte("\r\n"))
		}
		return advance, token, err
	}
}

func (s *openAIEmptySuccessCandidate) reject() bool {
	s.eligible = false
	return false
}

func (s *openAIEmptySuccessCandidate) observeRawLine(line string) bool {
	if !s.eligible {
		return false
	}
	if line == "" {
		if s.eventSeen && !s.dataSeen {
			return s.reject()
		}
		s.event, s.eventSeen, s.dataSeen = "", false, false
		return false
	}
	if strings.HasPrefix(line, ":") {
		return false
	}
	if event, ok := extractOpenAISSEEventLine(line); ok {
		if s.eventSeen || s.dataSeen || !openAIEmptySuccessKnownEvent(event) {
			return s.reject()
		}
		s.event, s.eventSeen = event, true
		return false
	}
	data, ok := extractOpenAISSEDataLine(line)
	if !ok || s.dataSeen {
		return s.reject()
	}
	s.dataSeen = true
	if strings.TrimSpace(data) == "[DONE]" {
		confirmed := !s.eventSeen && s.blankBuffered
		s.eligible = false
		return confirmed
	}
	// Inspect event identity first, so ordinary output deltas exit without
	// validating or scanning the rest of their JSON again.
	rawType := gjson.Get(data, "type").String()
	if rawType != "" && s.eventSeen && rawType != s.event {
		return s.reject()
	}
	event := rawType
	if event == "" {
		event = s.event
	}
	if !openAIEmptySuccessKnownEvent(event) {
		return s.reject()
	}
	if event == "response.relay_ready" {
		if !isOpenAIHTTPRelayReadyMetadata(s.account, data, event, s.event) {
			return s.reject()
		}
		return false
	}
	terminal := event == "response.completed" || event == "response.done"
	if !gjson.Valid(data) || !openAIEmptySuccessObject(gjson.Parse(data), event, terminal) {
		return s.reject()
	}
	if !terminal {
		return false
	}
	confirmed := s.blankBuffered
	s.eligible = false
	return confirmed
}

func openAIEmptySuccessKnownEvent(event string) bool {
	switch event {
	case "response.created", "response.queued", "response.in_progress", "response.metadata",
		"response.completed", "response.done", "response.relay_ready":
		return true
	default:
		return false
	}
}

// Reject unknown or duplicate fields rather than inferring absent output or
// metering from an unfamiliar shape. Called only on the candidate prefix.
func openAIEmptySuccessFields(obj gjson.Result, validate func(string, gjson.Result) bool) bool {
	if !obj.IsObject() {
		return false
	}
	seen := make(map[string]struct{})
	valid := true
	obj.ForEach(func(key, value gjson.Result) bool {
		name := key.String()
		if _, duplicate := seen[name]; duplicate {
			valid = false
			return false
		}
		seen[name] = struct{}{}
		valid = validate(name, value)
		return valid
	})
	return valid
}

func openAIEmptySuccessObject(obj gjson.Result, event string, terminal bool) bool {
	hasUsage := false
	checkUsage := func(v gjson.Result) bool {
		if v.Type == gjson.Null {
			return true
		}
		if !openAIEmptySuccessZeroUsage(v) {
			return false
		}
		hasUsage = true
		return true
	}
	valid := openAIEmptySuccessFields(obj, func(name string, v gjson.Result) bool {
		switch name {
		case "type":
			return v.Type == gjson.String && v.String() == event
		case "sequence_number":
			return openAIEmptySuccessUnsigned(v)
		case "response":
			return openAIEmptySuccessFields(v, func(name string, field gjson.Result) bool {
				switch name {
				case "id", "object", "model", "service_tier":
					return field.Type == gjson.String
				case "created_at":
					return openAIEmptySuccessUnsigned(field)
				case "status":
					if field.Type != gjson.String {
						return false
					}
					if terminal {
						return field.String() == "completed"
					}
					switch field.String() {
					case "created", "queued", "in_progress":
						return true
					default:
						return false
					}
				case "output":
					return field.Type == gjson.Null || (field.IsArray() && len(field.Array()) == 0)
				case "usage":
					return checkUsage(field)
				case "error":
					return field.Type == gjson.Null
				default:
					return false
				}
			})
		case "usage":
			return terminal && checkUsage(v)
		case "error":
			return terminal && v.Type == gjson.Null
		default:
			return false
		}
	})
	// The old missing-object completion guard retains its original behavior.
	return valid && (!terminal || hasUsage)
}

func openAIEmptySuccessUnsigned(v gjson.Result) bool {
	if v.Type != gjson.Number {
		return false
	}
	_, err := strconv.ParseUint(v.Raw, 10, 64)
	return err == nil
}

func openAIEmptySuccessZeroUsage(obj gjson.Result) bool {
	count := 0
	hasInput, hasOutput := false, false
	valid := openAIEmptySuccessFields(obj, func(name string, v gjson.Result) bool {
		count++
		switch name {
		case "input_tokens":
			hasInput = true
		case "output_tokens":
			hasOutput = true
		case "total_tokens":
		case "input_tokens_details", "output_tokens_details":
			return openAIEmptySuccessFields(v, func(name string, value gjson.Result) bool {
				switch name {
				case "cached_tokens", "cache_write_tokens", "cache_creation_tokens", "image_tokens", "audio_tokens",
					"reasoning_tokens", "accepted_prediction_tokens", "rejected_prediction_tokens":
					return value.Type == gjson.Number && value.Raw == "0"
				default:
					return false
				}
			})
		default:
			return false
		}
		return v.Type == gjson.Number && v.Raw == "0"
	})
	return valid && (count == 0 || (hasInput && hasOutput))
}

func openAIEmptySuccessTerminalEvent(line, eventType string) string {
	data, _ := extractOpenAISSEDataLine(line)
	if strings.TrimSpace(data) == "[DONE]" {
		return "[DONE]"
	}
	return effectiveOpenAISSEEventType([]byte(data), eventType)
}

func newOpenAIResponsesEmptySuccessError(c *gin.Context, account *Account, upstreamRequestID, terminal string, passthrough bool) *UpstreamFailoverError {
	message := "上游 HTTP 200；网关判定空成功终止 " + terminal + "（无有效内容或用量）"
	setOpsUpstreamError(c, http.StatusBadGateway, message, "")
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
		Passthrough:        passthrough,
		ProxyID:            opsUpstreamProxyID(account),
		ProxyName:          opsUpstreamProxyName(account),
		Platform:           account.Platform,
		AccountID:          account.ID,
		AccountName:        account.Name,
		UpstreamStatusCode: http.StatusOK,
		UpstreamRequestID:  strings.TrimSpace(upstreamRequestID),
		Kind:               "stream_failed",
		Reason:             string(OpenAIResponsesEmptySuccessReason),
		Message:            message,
	})
	body, _ := json.Marshal(gin.H{"error": gin.H{"type": "upstream_error", "code": OpenAIResponsesEmptySuccessCode, "message": message}})
	return &UpstreamFailoverError{
		StatusCode:        http.StatusBadGateway,
		ResponseBody:      body,
		Reason:            OpenAIResponsesEmptySuccessReason,
		NextAccountAction: NextAccountStop,
	}
}
