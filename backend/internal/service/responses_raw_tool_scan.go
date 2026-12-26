package service

import (
	"bytes"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
)

// Called on validated, duplicate-free JSON intervals. A JSON backslash pair
// represents one literal slash. In particular a Windows path like D:\\upload
// does not contain a Unicode escape. Keep the decoder for real escapes,
// including escaped keys, and for invalid UTF-8 (replacement semantics).
func rawInputNeedsNormalization(raw []byte, precise bool) bool {
	if !precise {
		return wsRawItemNeedsNormalization(raw)
	}
	if !utf8.Valid(raw) {
		return true
	}
	for {
		i := bytes.Index(raw, []byte(`\u`))
		if i < 0 {
			return false
		}
		preceding := 0
		for j := i - 1; j >= 0 && raw[j] == '\\'; j-- {
			preceding++
		}
		if preceding%2 == 0 {
			return true
		}
		raw = raw[i+2:]
	}
}

func rawInputHasTool(raw []byte, precise bool) bool {
	if !apicompat.ResponsesRawItemRequiresToolDecode(raw) {
		return false
	}
	if !precise {
		return true
	}
	// The caller has already checked normalization. Walk only object keys
	// and their type fields, skipping image data and arbitrary text as views.
	_, found := rawToolValue(raw, 0)
	return found
}

// The adapter visits nested objects and arrays, including tool outputs.
// Inspect each byte at most a constant number of times, regardless of depth.
// Only validated input items are passed here.
func rawToolValue(raw []byte, i int) (int, bool) {
	switch raw[i] {
	case '"':
		return scanOpenAIWSJSONString(raw, i), false
	case '[', '{':
		object := raw[i] == '{'
		i = skipOpenAIWSJSONSpace(raw, i+1)
		var function, namespace bool
		for i < len(raw) && raw[i] != '}' && raw[i] != ']' {
			inspected := false
			if object {
				end := scanOpenAIWSJSONString(raw, i)
				key := raw[i+1 : end-1]
				i = skipOpenAIWSJSONSpace(raw, skipOpenAIWSJSONSpace(raw, end)+1)
				if bytes.Equal(key, []byte("namespace")) {
					namespace = true
				}
				if bytes.Equal(key, []byte("type")) && raw[i] == '"' {
					end = scanOpenAIWSJSONString(raw, i)
					typ := bytes.TrimSpace(raw[i+1 : end-1])
					// An escaped tab, for example, can be trimmed by the adapter.
					if bytes.IndexByte(typ, '\\') >= 0 {
						return end, true
					}
					switch openAIWSPayloadStringView(typ) {
					case "custom_tool_call", "custom_tool_call_output", "tool_search_call", "tool_search_output":
						return end, true
					case "function_call":
						function = true
					}
					if function && namespace {
						return end, true
					}
					i = end
					inspected = true
				}
				if function && namespace {
					return i, true
				}
			}
			if !inspected {
				end, found := rawToolValue(raw, i)
				if found {
					return end, true
				}
				i = end
			}

			i = skipOpenAIWSJSONSpace(raw, i)
			if i < len(raw) && raw[i] == ',' {
				i = skipOpenAIWSJSONSpace(raw, i+1)
			}
		}
		return i + 1, false
	default:
		for i < len(raw) && raw[i] != ',' && raw[i] != ']' && raw[i] != '}' {
			i++
		}
		return i, false
	}
}
