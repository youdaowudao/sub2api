package service

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const grokResponsesClientToolMappingContextKey = "grok_responses_client_tool_mapping"

func adaptResponsesClientToolsForFunctionUpstream(body []byte, upstream string) ([]byte, apicompat.ResponsesClientToolMapping, error) {
	return adaptResponsesClientToolsForFunctionUpstreamWithMapping(
		body,
		upstream,
		apicompat.ResponsesClientToolMapping{},
	)
}

func adaptResponsesClientToolsForFunctionUpstreamWithMapping(
	body []byte,
	upstream string,
	inherited apicompat.ResponsesClientToolMapping,
	inheritedLoweredTools ...[]any,
) ([]byte, apicompat.ResponsesClientToolMapping, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var requestBody map[string]any
	if err := decoder.Decode(&requestBody); err != nil {
		return body, apicompat.ResponsesClientToolMapping{}, fmt.Errorf("decode %s Responses client tools: %w", upstream, err)
	}

	mapping, changed, err := apicompat.AdaptResponsesClientToolsWithInheritedMapping(requestBody, inherited, inheritedLoweredTools...)
	if err != nil {
		return body, apicompat.ResponsesClientToolMapping{}, err
	}
	if !changed {
		return body, mapping, nil
	}
	rebuilt, err := marshalOpenAIUpstreamJSON(requestBody)
	if err != nil {
		return body, apicompat.ResponsesClientToolMapping{}, fmt.Errorf("encode %s Responses client tools: %w", upstream, err)
	}
	return rebuilt, mapping, nil
}

// The original HTTP adapter remains unchanged. WS supplies an explicit
// materializer to each existing tool conversion allocation.
func adaptResponsesClientToolsForFunctionUpstreamWithMemory(body []byte, upstream string, inherited apicompat.ResponsesClientToolMapping, mem *wsMaterializer, inheritedLoweredTools ...[]any) ([]byte, apicompat.ResponsesClientToolMapping, error) {
	if mem == nil {
		return adaptResponsesClientToolsForFunctionUpstreamWithMapping(body, upstream, inherited, inheritedLoweredTools...)
	}
	if mem.err != nil {
		return body, apicompat.ResponsesClientToolMapping{}, mem.err
	}
	work := newWSMaterializer(mem.ctx)
	work.segmented = mem.segmented
	out, mapping, err := adaptWSResponsesClientTools(body, upstream, inherited, work, true, inheritedLoweredTools...)
	if errors.Is(err, errWSRawToolOutputChanged) {
		work.close()
		work = newWSMaterializer(mem.ctx)
		work.segmented = mem.segmented
		out, mapping, err = adaptWSResponsesClientTools(body, upstream, inherited, work, false, inheritedLoweredTools...)
	}
	if err != nil {
		work.close()
		return out, mapping, err
	}
	// The mapping can still refer to decoded tool names until the caller
	// stores the owned tool state. Keep that successful scope alive with mem.
	out, err = mem.track(out, work.take(out), nil)
	mem.decoders = append(mem.decoders, work.close)
	return out, mapping, err
}

var errWSRawToolOutputChanged = errors.New("shared tool adapter modified raw output content")

func adaptWSResponsesClientTools(body []byte, upstream string, inherited apicompat.ResponsesClientToolMapping, mem *wsMaterializer, preserveToolOutput bool, inheritedLoweredTools ...[]any) ([]byte, apicompat.ResponsesClientToolMapping, error) {
	var skeleton []byte
	var replay wsMemoryReplay
	var rawInput bool
	var err error
	if mem.segmented != nil {
		skeleton, rawInput = body, true
		replay.items = make([]json.RawMessage, len(mem.segmented.items))
		for i, item := range mem.segmented.items {
			replay.items[i] = item
		}
	} else {
		skeleton, replay, rawInput, err = wsRawInputSkeleton(body, mem)
		if err != nil {
			return body, apicompat.ResponsesClientToolMapping{}, err
		}
	}
	defer replay.drop()
	var requestBody map[string]any
	if err := mem.decode(skeleton, &requestBody); err != nil {
		return body, apicompat.ResponsesClientToolMapping{}, fmt.Errorf("decode %s Responses client tools: %w", upstream, err)
	}
	var outputViews []wsRawToolOutput
	if rawInput {
		if _, err := mem.reserveText(int64(len(replay.items)) * 40); err != nil {
			return body, apicompat.ResponsesClientToolMapping{}, err
		}
		items := make([]any, len(replay.items))
		for i, raw := range replay.items {
			if apicompat.ResponsesRawItemRequiresToolDecode(raw) || wsRawItemNeedsNormalization(raw) {
				if preserveToolOutput {
					item, view, ok, err := wsDecodeRawToolOutput(raw, mem)
					if err != nil {
						return body, apicompat.ResponsesClientToolMapping{}, err
					}
					if ok {
						if _, err := mem.reserveText(256); err != nil {
							return body, apicompat.ResponsesClientToolMapping{}, err
						}
						view.index = i
						outputViews = append(outputViews, view)
						items[i] = item
						continue
					}
				}
				if err := mem.decode(raw, &items[i]); err != nil {
					return body, apicompat.ResponsesClientToolMapping{}, err
				}
			} else {
				items[i] = raw
			}
		}
		requestBody["input"] = items
	}
	toolMemory := &apicompat.ResponsesToolMemory{
		EncodeText: func(value any) (string, error) {
			encoded, owner, err := marshalWSJSON(mem.ctx, value, true)
			if err != nil {
				return "", err
			}
			defer owner.Drop()
			text := mem.string(encoded)
			return text, mem.err
		},
		Validate: func(value any) error { _, owner, err := marshalWSJSON(mem.ctx, value, true); owner.Drop(); return err },
		ReserveText: func(n int64) (func(), error) {
			owner, err := pkghttputil.ReserveWSBodyMemoryOwner(mem.ctx, n)
			if err != nil {
				return nil, err
			}
			var once sync.Once
			done := func() { once.Do(owner.Drop) }
			mem.decoders = append(mem.decoders, done)
			return done, nil
		},
	}
	mapping, changed, err := apicompat.AdaptResponsesClientToolsWithMemory(requestBody, inherited, toolMemory, inheritedLoweredTools...)
	if err != nil {
		return body, apicompat.ResponsesClientToolMapping{}, err
	}
	if toolMemory.Err() != nil {
		return body, apicompat.ResponsesClientToolMapping{}, toolMemory.Err()
	}
	if !changed {
		return body, mapping, nil
	}
	var rebuilt []byte
	if items, ok := requestBody["input"].([]any); rawInput && ok {
		for _, view := range outputViews {
			if view.index >= len(items) || !view.matches(items[view.index]) {
				// If the shared adapter ever transforms a content part, decode
				// the original item instead of guessing how to restore it.
				return body, apicompat.ResponsesClientToolMapping{}, errWSRawToolOutputChanged
			}
		}
		var splices []openAIRawInputSplice
		if len(outputViews) > 0 {
			if _, err := mem.reserveText(int64(len(outputViews)) * 40); err != nil {
				return body, apicompat.ResponsesClientToolMapping{}, err
			}
			splices = make([]openAIRawInputSplice, 0, len(outputViews))
		}
		for _, view := range outputViews {
			item, _ := items[view.index].(map[string]any) // checked by matches above
			encoded, splice, err := view.encode(item, mem)
			if err != nil {
				return body, apicompat.ResponsesClientToolMapping{}, err
			}
			items[view.index] = json.RawMessage(encoded)
			splices = append(splices, splice)
		}
		if mem.segmented != nil {
			var rawItems []string
			rebuilt, rawItems, err = wsEncodeRawInputParts(requestBody, items, mem, false)
			if err == nil {
				err = mem.segmented.replaceItems(mem.ctx, rawItems, mem)
				mem.segmented.splices = splices
			}
		} else {
			rebuilt, err = wsEncodeRawInput(requestBody, items, mem, false, splices...)
		}
	} else {
		if len(outputViews) > 0 || mem.segmented != nil {
			return body, apicompat.ResponsesClientToolMapping{}, errWSRawToolOutputChanged
		}
		rebuilt, err = mem.encode(requestBody)
	}
	if err != nil {
		return body, apicompat.ResponsesClientToolMapping{}, fmt.Errorf("encode %s Responses client tools: %w", upstream, err)
	}
	return rebuilt, mapping, nil
}

func adaptGrokResponsesClientTools(body []byte) ([]byte, apicompat.ResponsesClientToolMapping, error) {
	return adaptResponsesClientToolsForFunctionUpstream(body, "Grok")
}

func hasResponsesClientToolMapping(mapping apicompat.ResponsesClientToolMapping) bool {
	return len(mapping.CustomTools) > 0 || mapping.ToolSearch || len(mapping.NamespaceTools) > 0
}

func hasGrokResponsesClientToolMapping(mapping apicompat.ResponsesClientToolMapping) bool {
	return hasResponsesClientToolMapping(mapping)
}

func setGrokResponsesClientToolMapping(c *gin.Context, mapping apicompat.ResponsesClientToolMapping) {
	if c == nil {
		return
	}
	if !hasGrokResponsesClientToolMapping(mapping) {
		clearGrokResponsesClientToolMapping(c)
		return
	}
	c.Set(grokResponsesClientToolMappingContextKey, mapping)
}

func clearGrokResponsesClientToolMapping(c *gin.Context) {
	if c == nil {
		return
	}
	if _, exists := c.Get(grokResponsesClientToolMappingContextKey); !exists {
		return
	}
	c.Set(grokResponsesClientToolMappingContextKey, apicompat.ResponsesClientToolMapping{})
}

func grokResponsesClientToolMapping(c *gin.Context) (apicompat.ResponsesClientToolMapping, bool) {
	if c == nil {
		return apicompat.ResponsesClientToolMapping{}, false
	}
	value, ok := c.Get(grokResponsesClientToolMappingContextKey)
	if !ok {
		return apicompat.ResponsesClientToolMapping{}, false
	}
	mapping, ok := value.(apicompat.ResponsesClientToolMapping)
	return mapping, ok && hasGrokResponsesClientToolMapping(mapping)
}

func restoreGrokResponsesClientToolPayload(c *gin.Context, payload []byte) ([]byte, error) {
	mapping, ok := grokResponsesClientToolMapping(c)
	if !ok || !bytes.Contains(payload, []byte(`"function_call"`)) || !json.Valid(payload) {
		return payload, nil
	}
	restored, _, err := apicompat.RestoreResponsesClientToolPayload(payload, mapping)
	return restored, err
}

type responsesClientToolStreamBody struct {
	*io.PipeReader
	source io.Closer
}

func (b *responsesClientToolStreamBody) Close() error {
	readerErr := b.PipeReader.Close()
	sourceErr := b.source.Close()
	if readerErr != nil {
		return readerErr
	}
	return sourceErr
}

func newResponsesClientToolStreamBody(
	source io.ReadCloser,
	mapping apicompat.ResponsesClientToolMapping,
	maxLineSize int,
	cfg *config.Config,
) io.ReadCloser {
	reader, writer := io.Pipe()
	body := &responsesClientToolStreamBody{PipeReader: reader, source: source}
	go transformResponsesClientToolStream(source, writer, mapping, maxLineSize, cfg)
	return body
}

func newGrokResponsesClientToolStreamBody(
	source io.ReadCloser,
	mapping apicompat.ResponsesClientToolMapping,
	maxLineSize int,
	cfg *config.Config,
) io.ReadCloser {
	return newResponsesClientToolStreamBody(source, mapping, maxLineSize, cfg)
}

func transformResponsesClientToolStream(
	source io.ReadCloser,
	destination *io.PipeWriter,
	mapping apicompat.ResponsesClientToolMapping,
	maxLineSize int,
	cfg *config.Config,
) {
	defer func() { _ = source.Close() }()
	if maxLineSize <= 0 {
		maxLineSize = defaultMaxLineSize
	}

	scanner := bufio.NewScanner(source)
	scanBuf := getSSEScannerBuf64K()
	defer putSSEScannerBuf64K(scanBuf)
	scanner.Buffer(scanBuf[:0], maxLineSize)
	scanner.Split(newBoundedSSESplit(cfg, maxLineSize, nil))
	documents := newOpenAISSEJSONDocumentScanner(scanner)
	restorer := apicompat.NewResponsesClientToolStreamRestorer(mapping)
	buffered := bufio.NewWriterSize(destination, 4*1024)
	pendingFields := make([]string, 0, 2)
	frameHadEventField := false
	frameEmitted := false

	writeLine := func(line string) error {
		if _, err := buffered.WriteString(line); err != nil {
			return err
		}
		return buffered.WriteByte('\n')
	}
	writePendingFields := func(payload []byte, includeNonEvent bool) error {
		eventType := strings.TrimSpace(gjson.GetBytes(payload, "type").String())
		for _, field := range pendingFields {
			if _, isEvent := extractOpenAISSEEventLine(field); isEvent {
				if eventType != "" {
					if err := writeLine("event: " + eventType); err != nil {
						return err
					}
				} else if err := writeLine(field); err != nil {
					return err
				}
				continue
			}
			if includeNonEvent {
				if err := writeLine(field); err != nil {
					return err
				}
			}
		}
		return nil
	}
	writePayloads := func(payloads [][]byte) error {
		for index, payload := range payloads {
			if index == 0 {
				if err := writePendingFields(payload, true); err != nil {
					return err
				}
			} else if frameHadEventField {
				eventType := strings.TrimSpace(gjson.GetBytes(payload, "type").String())
				if eventType != "" {
					if err := writeLine("event: " + eventType); err != nil {
						return err
					}
				}
			}
			if err := writeLine("data: " + string(payload)); err != nil {
				return err
			}
			if err := writeLine(""); err != nil {
				return err
			}
		}
		return buffered.Flush()
	}

	for documents.Scan() {
		line := documents.Text()
		data, isData := extractOpenAISSEDataLine(line)
		if isData {
			payload := []byte(data)
			payloads := [][]byte{payload}
			if json.Valid(payload) {
				var err error
				payloads, _, err = restorer.RestoreEvent(payload)
				if err != nil {
					_ = buffered.Flush()
					_ = destination.CloseWithError(fmt.Errorf("restore Responses client tool event: %w", err))
					return
				}
			}
			if err := writePayloads(payloads); err != nil {
				_ = destination.CloseWithError(err)
				return
			}
			pendingFields = pendingFields[:0]
			frameHadEventField = false
			frameEmitted = true
			continue
		}

		if line == "" {
			if !frameEmitted {
				for _, field := range pendingFields {
					if err := writeLine(field); err != nil {
						_ = destination.CloseWithError(err)
						return
					}
				}
				if len(pendingFields) > 0 {
					if err := writeLine(""); err != nil {
						_ = destination.CloseWithError(err)
						return
					}
					if err := buffered.Flush(); err != nil {
						_ = destination.CloseWithError(err)
						return
					}
				}
			}
			pendingFields = pendingFields[:0]
			frameHadEventField = false
			frameEmitted = false
			continue
		}

		if _, isEvent := extractOpenAISSEEventLine(line); isEvent {
			frameHadEventField = true
		}
		pendingFields = append(pendingFields, line)
	}

	for _, field := range pendingFields {
		if err := writeLine(field); err != nil {
			_ = destination.CloseWithError(err)
			return
		}
	}
	if err := buffered.Flush(); err != nil {
		_ = destination.CloseWithError(err)
		return
	}
	if err := documents.Err(); err != nil {
		_ = destination.CloseWithError(err)
		return
	}
	_ = destination.Close()
}
