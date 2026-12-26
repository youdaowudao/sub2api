package apicompat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/tidwall/gjson"
)

type InputAudioValidationError struct {
	cause error
}

func (validationErr *InputAudioValidationError) Error() string {
	return validationErr.cause.Error()
}

func (validationErr *InputAudioValidationError) Unwrap() error {
	return validationErr.cause
}

func newInputAudioValidationError(format string, args ...any) error {
	return &InputAudioValidationError{cause: fmt.Errorf(format, args...)}
}

// Match the same case-insensitive JSON keys as encoding/json. Only unescape
// bounded key names and the part type; image, text and tool payloads stay views.
func visitChatFields(raw []byte, visit func(string, []byte), names ...string) bool {
	var seen uint32
	duplicate := false
	requestmodel.VisitJSONChildren(raw, func(key, value []byte) bool {
		if key == nil || len(key) > 6*len("prompt_cache_breakpoint")+2 {
			return true
		}
		field := gjson.Parse(string(key)).Str
		for i, name := range names {
			if !strings.EqualFold(field, name) {
				continue
			}
			bit := uint32(1) << i
			duplicate = duplicate || seen&bit != 0
			seen |= bit
			if visit != nil {
				visit(name, value)
			}
			break
		}
		return true
	})
	return duplicate
}

func chatContentAudioStatus(raw json.RawMessage) (bool, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '[' {
		return false, false
	}
	hasAudio, duplicate := false, false
	requestmodel.VisitJSONChildren(raw, func(_, part []byte) bool {
		repeated := visitChatFields(part, func(name string, value []byte) {
			switch name {
			case "type":
				if len(value) <= 6*len("input_audio")+2 && len(value) > 0 && value[0] == '"' && gjson.Parse(string(value)).Str == "input_audio" {
					hasAudio = true
				}
			case "input_audio":
				duplicate = duplicate || visitChatFields(value, nil, "data", "format")
			case "image_url":
				duplicate = duplicate || visitChatFields(value, nil, "url", "detail")
			case "file":
				duplicate = duplicate || visitChatFields(value, nil, "file_data", "file_id", "filename")
			}
		}, "type", "text", "image_url", "file", "input_audio", "prompt_cache_breakpoint")
		duplicate = duplicate || repeated
		return !(hasAudio && duplicate)
	})
	return hasAudio, hasAudio && duplicate
}

// Detect shadowed audio before model-specific history conversion can remove a
// part. No view of the request survives UnmarshalJSON. Escaped type values
// must take the structural path even without a literal input_audio in the frame.
func chatRequestHasAmbiguousAudio(raw []byte) bool {
	if !bytes.Contains(raw, []byte("input_audio")) && bytes.IndexByte(raw, '\\') == -1 {
		return false
	}
	hasAudio, ambiguous := false, false
	duplicateMessages := visitChatFields(raw, func(_ string, messages []byte) {
		requestmodel.VisitJSONChildren(messages, func(_, message []byte) bool {
			messageAudio := false
			duplicate := visitChatFields(message, func(name string, content []byte) {
				if name == "content" {
					audio, repeated := chatContentAudioStatus(content)
					messageAudio = messageAudio || audio
					ambiguous = ambiguous || repeated
				}
			}, "content", "role")
			hasAudio = hasAudio || messageAudio
			ambiguous = ambiguous || (messageAudio && duplicate)
			return !ambiguous
		})
	}, "messages")
	return ambiguous || (hasAudio && duplicateMessages)
}

func (request *ChatCompletionsRequest) UnmarshalJSON(data []byte) error {
	type plainChatRequest ChatCompletionsRequest
	if err := json.Unmarshal(data, (*plainChatRequest)(request)); err != nil {
		return err
	}
	request.ambiguousInputAudio = chatRequestHasAmbiguousAudio(data)
	return nil
}
