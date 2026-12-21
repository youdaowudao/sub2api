package requestmodel

import (
	"bytes"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/requestobservation"
)

// responsesScan is optional scratch for the existing conflict scan. Only the
// recognized Responses input locations are tracked, irrespective of history size.
type responsesScan struct {
	result     requestobservation.Input
	complete   bool
	arrayStart int
	totals     imageTotals
	item, part imageCandidate
}
type imageValue struct {
	bytes   int64
	inline  bool
	present bool
	unknown bool
}
type imageCandidate struct {
	typ             observedItemKind
	values          [9]imageValue
	content, output imageTotals
}

// Keep only a fixed type code in scanner scratch. A string view could
// otherwise retain the complete source frame through a returned summary.
type observedItemKind uint8

const (
	itemUnspecified observedItemKind = iota
	itemOther
	itemMessage
	itemImage
	itemToolOutput
	itemCompaction
)

func observationItemKind(raw []byte, escaped bool) observedItemKind {
	switch smallObservationString(raw, escaped) {
	case "":
		if len(raw) <= 192 {
			return itemUnspecified
		}
	case "message":
		return itemMessage
	case "input_image", "image_url", "image":
		return itemImage
	case "function_call_output", "custom_tool_call_output":
		return itemToolOutput
	case "compaction":
		return itemCompaction
	}
	return itemOther
}

type imageTotals struct {
	images, inline, size, largest int64
	unknown                       bool
}

func (o *responsesScan) finish() *requestobservation.Input {
	result := o.result
	totals := o.totals
	result.InputImages = totals.images
	if !totals.unknown {
		result.InlineImages = &totals.inline
		result.InlineImageBytes = &totals.size
		result.MaxInlineImageBytes = &totals.largest
	}
	return &result
}

func smallObservationString(raw []byte, escaped bool) string {
	if len(raw) > 192 {
		return ""
	}
	if !escaped {
		return strings.TrimSpace(rawString(raw))
	}
	var buf [192]byte
	return strings.TrimSpace(string(appendMemberName(buf[:0], raw, true, false)))
}
func observationKey(s *duplicateScanner, depth int) string {
	f := &s.stack[depth-1]
	return smallObservationString(s.body[f.keyStart:f.keyEnd], f.keyEscaped)
}
func classifyImageValue(raw []byte, escaped, base64 bool) imageValue {
	// Only the prefix is decoded; length comes from the original scanner.
	i, n := 0, 0
	var prefix [5]byte
	for n < len(prefix) && i < len(raw) && i < 64 {
		var r rune
		if escaped && raw[i] == '\\' {
			r, i = decodeJSONEscape(raw, i)
		} else {
			var width int
			r, width = utf8.DecodeRune(raw[i:])
			i += width
		}
		if n == 0 && unicode.IsSpace(r) {
			continue
		}
		if r > 127 {
			return imageValue{bytes: int64(len(raw)), inline: base64, present: true}
		}
		prefix[n] = byte(r)
		n++
	}
	unknown := n < len(prefix) && i < len(raw) && i >= 64
	return imageValue{bytes: int64(len(raw)), inline: base64 || bytes.EqualFold(prefix[:], []byte("data:")), present: n > 0 || unknown, unknown: unknown && !base64}
}

// Content/output items occupy a fixed depth; source.url may be an object.
func isObservationPart(s *duplicateScanner) bool {
	return len(s.stack) >= 5 && !s.stack[3].object && s.stack[4].object &&
		(observationKey(s, 3) == "content" || observationKey(s, 3) == "output")
}

func (o *responsesScan) push(s *duplicateScanner, at int) {
	n := len(s.stack)
	if n == 2 && !s.stack[1].object && observationKey(s, 1) == "input" {
		o.arrayStart = at + 1
	}
	if !s.stack[n-1].object {
		return
	}
	if o.arrayStart > 0 && n == 3 {
		o.item = imageCandidate{}
	}
	if o.arrayStart > 0 && n == 5 && isObservationPart(s) {
		o.part = imageCandidate{}
	}
}
func (o *responsesScan) value(s *duplicateScanner, raw []byte, escaped bool) {
	n := len(s.stack)
	if n == 1 {
		switch observationKey(s, 1) {
		case "input":
			o.result.InputItems = 1
		case "previous_response_id":
			o.result.HasPreviousResponse = len(bytes.TrimSpace(raw)) > 0
		}
		return
	}
	if o.arrayStart == 0 {
		return
	}
	candidate, depth := &o.item, 3
	if isObservationPart(s) {
		candidate, depth = &o.part, 5
	}
	if !s.stack[n-1].object {
		return
	}
	key := observationKey(s, n)
	if n == depth {
		switch key {
		case "type":
			candidate.typ = observationItemKind(raw, escaped)
		case "image_url":
			candidate.values[0] = classifyImageValue(raw, escaped, false)
		case "url":
			candidate.values[2] = classifyImageValue(raw, escaped, false)
		case "image":
			candidate.values[4] = classifyImageValue(raw, escaped, false)
		}
	} else if n == depth+1 {
		parent := observationKey(s, depth)
		if parent == "source" {
			if key == "data" {
				candidate.values[8] = classifyImageValue(raw, escaped, true)
			}
			if key == "url" {
				candidate.values[6] = classifyImageValue(raw, escaped, false)
			}
			return
		}
		switch parent {
		case "image_url":
			setObservationURL(&candidate.values[0], &candidate.values[1], key, raw, escaped)
		case "url":
			setObservationURL(&candidate.values[2], &candidate.values[3], key, raw, escaped)
		case "image":
			setObservationURL(&candidate.values[4], &candidate.values[5], key, raw, escaped)
		}
	} else if n == depth+2 && observationKey(s, depth) == "source" && observationKey(s, depth+1) == "url" {
		setObservationURL(&candidate.values[6], &candidate.values[7], key, raw, escaped)
	}
}
func setObservationURL(url, alternate *imageValue, key string, raw []byte, escaped bool) {
	switch key {
	case "url":
		*url = classifyImageValue(raw, escaped, false)
	case "image_url":
		*alternate = classifyImageValue(raw, escaped, false)
	}
}
func addImages(dst *imageTotals, src imageTotals) {
	dst.images += src.images
	dst.inline += src.inline
	dst.size += src.size
	dst.largest = max(dst.largest, src.largest)
	dst.unknown = dst.unknown || src.unknown
}
func (c imageCandidate) images() imageTotals {
	var result imageTotals
	switch c.typ {
	case itemImage:
		result.images = 1
		for _, value := range c.values {
			if value.present {
				result.unknown = value.unknown
				if value.inline {
					result.inline = 1
					result.size = value.bytes
					result.largest = value.bytes
				}
				break
			}
		}
	}
	return result
}

func (o *responsesScan) pop(s *duplicateScanner, at int) {
	n := len(s.stack)
	if o.arrayStart > 0 && n == 2 {
		if len(bytes.TrimSpace(s.body[o.arrayStart:at])) > 0 {
			o.result.InputItems = int64(s.stack[1].index) + 1
		}
		o.arrayStart = 0
	}
	if o.arrayStart == 0 || !s.stack[n-1].object {
		return
	}
	if n == 5 && isObservationPart(s) {
		switch observationKey(s, 3) {
		case "content":
			addImages(&o.item.content, o.part.images())
		case "output":
			addImages(&o.item.output, o.part.images())
		}
	}
	if n == 3 {
		addImages(&o.totals, o.item.images())
		switch o.item.typ {
		case itemUnspecified, itemMessage:
			addImages(&o.totals, o.item.content)
		case itemToolOutput:
			addImages(&o.totals, o.item.output)
		case itemCompaction:
			o.result.HasCompactionItem = true
		}
	}
}
