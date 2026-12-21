package service

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/tidwall/gjson"
)

// wsRawInputSkeleton retains the original input views through the caller's
// owner, while the original object decoder edits only the rest of the body.
// Unknown or ambiguous structures use the existing full decoder.
func wsRawInputSkeleton(body []byte, mem *wsMaterializer) ([]byte, wsMemoryReplay, bool, error) {
	input := mem.get(body, "input")
	if !input.IsArray() || !json.Valid(body) {
		return body, wsMemoryReplay{}, false, mem.err
	}
	scope, release := pkghttputil.WithRequestBodyMemoryScope(mem.ctx)
	_, conflict, err := requestmodel.ConflictingFieldWithMemory("application/json", body, func(n int64) error {
		return pkghttputil.ReserveRequestBodyMemory(scope, n)
	})
	release()
	if err != nil || conflict {
		return body, wsMemoryReplay{}, false, nil
	}
	replay, err := extractWSMemoryReplay(mem.ctx, body, nil)
	if err != nil {
		return nil, wsMemoryReplay{}, false, err
	}
	skeleton := replaceOpenAIRawInput(body, input, nil, mem)
	if mem.err != nil {
		replay.drop()
		return nil, wsMemoryReplay{}, false, mem.err
	}
	return skeleton, replay, true, nil
}

func wsRawItemNeedsNormalization(item []byte) bool {
	return bytes.Contains(item, []byte(`\u`)) || !utf8.Valid(item)
}

// wsEncodeRawInput writes the edited envelope and immediately splices the
// retained or converted input items into one final allocation.
func wsEncodeRawInput(body map[string]any, items []any, mem *wsMaterializer, htmlEscape bool) ([]byte, error) {
	if _, err := mem.reserveText(int64(len(items)) * 16); err != nil {
		return nil, err
	}
	rawItems := make([]string, len(items))
	for i, item := range items {
		if raw, ok := item.(json.RawMessage); ok {
			rawItems[i] = openAIWSPayloadStringView(raw)
			continue
		}
		var encoded []byte
		var err error
		if htmlEscape {
			encoded, err = mem.marshal(item)
		} else {
			encoded, err = mem.encode(item)
		}
		if err != nil {
			return nil, err
		}
		rawItems[i] = openAIWSPayloadStringView(encoded)
	}
	body["input"] = []any{}
	var envelope []byte
	var err error
	if htmlEscape {
		envelope, err = mem.marshal(body)
	} else {
		envelope, err = mem.encode(body)
	}
	if err != nil {
		return nil, err
	}
	input := gjson.Get(openAIWSPayloadStringView(envelope), "input")
	out := replaceOpenAIRawInput(envelope, input, rawItems, mem)
	return out, mem.err
}
