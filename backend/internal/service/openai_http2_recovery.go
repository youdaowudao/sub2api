package service

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	openAIHTTP2ErrorBeforeOutputReason = OpenAIUpstreamHTTP2StreamErrorCode + "_before_output"
	openAIHTTP2ErrorAfterOutputReason  = OpenAIUpstreamHTTP2StreamErrorCode + "_after_output"
)

// isOpenAINativeHTTP2StreamErrorFrame recognizes only a flat error from a native
// HTTP Responses API Key stream. The caller checks the account and effective
// event type; the structure and existing failed-event veto keep other errors
// on their original classification paths.
func isOpenAINativeHTTP2StreamErrorFrame(payload []byte, sseEventType, message string) bool {
	if sseEventType != "" && sseEventType != "error" {
		return false
	}
	if !gjson.ValidBytes(payload) {
		return false
	}
	object := gjson.ParseBytes(payload)
	if !object.IsObject() {
		return false
	}
	var hasType, hasCode bool
	valid := true
	object.ForEach(func(key, value gjson.Result) bool {
		switch key.String() {
		case "type":
			valid = !hasType && value.Type == gjson.String && value.String() == "error"
			hasType = true
		case "code":
			valid = !hasCode && value.Type == gjson.String && value.String() == OpenAIUpstreamHTTP2StreamErrorCode
			hasCode = true
		case "error":
			valid = false
		case "response":
			valid = !value.Get("error").Exists()
		}
		return valid
	})
	return valid && hasType && hasCode &&
		openAIStreamFailedEventSemanticStatus(payload, message) == http.StatusBadGateway &&
		openAIStreamFailedEventShouldFailover(payload, message)
}

func lastOpenAINativeHTTP2StreamErrorEvent(c *gin.Context, kind, reason string) *OpsUpstreamErrorEvent {
	if c == nil {
		return nil
	}
	rawEvents, _ := c.Get(OpsUpstreamErrorsKey)
	events, ok := rawEvents.([]*OpsUpstreamErrorEvent)
	if !ok || len(events) == 0 {
		return nil
	}
	event := events[len(events)-1]
	if event == nil || event.Platform != PlatformOpenAI || event.Passthrough ||
		event.UpstreamStatusCode != http.StatusBadGateway || event.Kind != kind || event.Reason != reason {
		return nil
	}
	return event
}

// Called immediately after the existing recorder/builder appended this attempt.
func markOpenAINativeHTTP2StreamError(c *gin.Context, accountID int64, kind, reason string) {
	if event := lastOpenAINativeHTTP2StreamErrorEvent(c, kind, ""); event != nil && event.AccountID == accountID {
		event.Reason = reason
	}
}

// MarkOpenAINativeHTTP2StreamErrorRecoveryStopped annotates the last attempt at
// the existing selection/budget exhaustion points, before the terminal response
// snapshots Ops context. A frame without our native reason is not a match.
func MarkOpenAINativeHTTP2StreamErrorRecoveryStopped(c *gin.Context, failoverErr *UpstreamFailoverError, stop string) {
	if stop != "selection_failed" && stop != "limit" {
		return
	}
	if failoverErr == nil || failoverErr.StatusCode != http.StatusBadGateway || failoverErr.StreamFailedFrame == nil {
		return
	}
	event := lastOpenAINativeHTTP2StreamErrorEvent(c, "failover", openAIHTTP2ErrorBeforeOutputReason)
	if event == nil {
		return
	}
	frame := failoverErr.StreamFailedFrame
	if frame.Platform == PlatformOpenAI && isOpenAINativeHTTP2StreamErrorFrame(frame.Payload, "", extractOpenAISSEErrorMessage(frame.Payload)) {
		event.Reason = openAIHTTP2ErrorBeforeOutputReason + "_" + stop
	}
}
