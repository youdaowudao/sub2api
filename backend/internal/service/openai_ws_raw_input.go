package service

import (
	"bytes"
	"encoding/json"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/tidwall/gjson"
)

// wsRawBodyCanRewrite checks whether raw interval edits preserve the old
// decoder's object semantics. Duplicate keys, malformed input and invalid
// UTF-8 continue through the original decoder. A failed scratch reservation
// also falls back to the old path so it retains its existing error semantics.
func wsRawBodyCanRewrite(body []byte, mem *wsMaterializer) bool {
	if !json.Valid(body) || !utf8.Valid(body) || !parseRawJSONView(body).IsObject() {
		return false
	}
	scope, release := pkghttputil.WithRequestBodyMemoryScope(mem.ctx)
	_, conflict, err := requestmodel.ConflictingFieldWithMemory("application/json", body, func(n int64) error {
		return pkghttputil.ReserveRequestBodyMemory(scope, n)
	})
	release()
	return err == nil && !conflict
}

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
func wsEncodeRawInput(body map[string]any, items []any, mem *wsMaterializer, htmlEscape bool, splices ...openAIRawInputSplice) ([]byte, error) {
	envelope, rawItems, err := wsEncodeRawInputParts(body, items, mem, htmlEscape)
	if err != nil {
		return nil, err
	}
	input := gjson.Get(openAIWSPayloadStringView(envelope), "input")
	out := replaceOpenAIRawInputWithSplices(envelope, input, rawItems, splices, mem)
	return out, mem.err
}

// wsEncodeRawInputParts encodes the envelope with an empty input and each item
// separately, without joining them.
func wsEncodeRawInputParts(body map[string]any, items []any, mem *wsMaterializer, htmlEscape bool) ([]byte, []string, error) {
	if _, err := mem.reserveText(int64(len(items)) * 16); err != nil {
		return nil, nil, err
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
			return nil, nil, err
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
		return nil, nil, err
	}
	return envelope, rawItems, mem.err
}

// wsRawToolOutput keeps standard, unmodified content parts as views of the
// validated source. Only their actual type fields participate in the existing
// tool adapter; a subtree that might contain a tool rewrite uses the decoder.
type wsRawToolOutput struct {
	index   int
	parts   []string
	types   []string
	content []any
}

func wsDecodeRawToolOutput(raw json.RawMessage, mem *wsMaterializer) (map[string]any, wsRawToolOutput, bool, error) {
	var view wsRawToolOutput
	if strings.TrimSpace(wsRawToolOutputPartType(raw)) != "custom_tool_call_output" || wsRawItemNeedsNormalization(raw) {
		return nil, view, false, nil
	}
	rawOutput, exists := openAIWSRawFieldViewValid(raw, "output", false)
	if !exists || len(rawOutput) == 0 || rawOutput[0] != '[' || apicompat.ResponsesRawItemRequiresToolDecode(rawOutput) {
		return nil, view, false, nil
	}
	// Validate the entire array on borrowed raw intervals before any view
	// reservation. A mixed array must take the existing decoder path without
	// paying for the abandoned type maps (or unescaping a large primitive).
	count := 0
	valid := true
	visitWSRawArray(rawOutput, func(part json.RawMessage) bool {
		if part[0] != '{' || !apicompat.IsResponsesToolOutputContentType(wsRawToolOutputPartType(part)) {
			valid = false
			return false
		}
		count++
		return true
	})
	const partViewBytes = 512
	if !valid || count == 0 || int64(count) > math.MaxInt64/partViewBytes {
		return nil, view, false, nil
	}
	output := mem.get(raw, "output")
	if mem.err != nil || !output.IsArray() {
		return nil, view, false, mem.err
	}
	// With the exact count known, charge and allocate the three pre-sized
	// slices and small maps only for a fully supported output array.
	owner, err := pkghttputil.ReserveWSBodyMemoryOwner(mem.ctx, int64(count)*partViewBytes)
	if err != nil {
		// The view is optional. The old decoder gets its original chance
		// without a failed speculative reservation poisoning the materializer.
		return nil, view, false, nil
	}
	mem.decoders = append(mem.decoders, owner.Drop)
	view.parts = make([]string, 0, count)
	view.types = make([]string, 0, count)
	content := make([]any, 0, count)
	visitWSRawArray(rawOutput, func(part json.RawMessage) bool {
		kind := wsRawToolOutputPartType(part)
		view.parts = append(view.parts, openAIWSPayloadStringView(part))
		view.types = append(view.types, kind)
		content = append(content, map[string]any{"type": kind})
		return true
	})
	skeleton := replaceOpenAIRawInput(raw, output, nil, mem)
	if mem.err != nil {
		return nil, view, false, mem.err
	}
	var item map[string]any
	if err := mem.decode(skeleton, &item); err != nil {
		return nil, view, false, err
	}
	item["output"] = content
	view.content = content
	return item, view, true, nil
}

// The part is already valid JSON, and the surrounding item has no Unicode
// escapes or duplicate keys. Only the three literal ASCII kind names can
// pass the shared predicate; other escapes cannot produce those letters.
func wsRawToolOutputPartType(part []byte) string {
	kind, ok := openAIWSRawFieldViewValid(part, "type", false)
	if !ok || len(kind) < 2 || kind[0] != '"' || kind[len(kind)-1] != '"' {
		return ""
	}
	return openAIWSPayloadStringView(kind[1 : len(kind)-1])
}

func (v wsRawToolOutput) matches(item any) bool {
	object, ok := item.(map[string]any)
	if !ok {
		return false
	}
	content, ok := object["output"].([]any)
	if !ok || len(content) != len(v.types) || len(content) == 0 || &content[0] != &v.content[0] {
		return false
	}
	for i, part := range content {
		fields, ok := part.(map[string]any)
		if !ok || len(fields) != 1 || fields["type"] != v.types[i] {
			return false
		}
	}
	return true
}

// Once the shared adapter has finished changing the outer fields, encode only
// those fields and describe where the original content joins the final body.
func (v wsRawToolOutput) encode(item map[string]any, mem *wsMaterializer) ([]byte, openAIRawInputSplice, error) {
	item["output"] = []any{}
	encoded, err := mem.encode(item)
	if err != nil {
		return nil, openAIRawInputSplice{}, err
	}
	output := gjson.Get(openAIWSPayloadStringView(encoded), "output")
	if output.Raw != "[]" || !output.IsArray() {
		return nil, openAIRawInputSplice{}, errWSRawToolOutputChanged
	}
	return encoded, openAIRawInputSplice{index: v.index, offset: output.Index + 1, parts: v.parts}, nil
}
