package imagecontent

import (
	"bufio"
	"bytes"
	"io"
)

// DetectSVGRoot scans XML prologs and comments without allocating their
// contents. It identifies a candidate image root; complete XML validation
// and safe delivery policy belong to the original-delivery caller.
func DetectSVGRoot(source io.Reader) bool {
	reader := bufio.NewReader(source)
	if bom, err := reader.Peek(3); err == nil && bytes.Equal(bom, []byte{0xef, 0xbb, 0xbf}) {
		_, _ = reader.Discard(3)
	}
	for {
		b, err := reader.ReadByte()
		if err != nil {
			return false
		}
		if xmlSpace(b) {
			continue
		}
		if b != '<' {
			return false
		}
		next, err := reader.Peek(1)
		if err != nil {
			return false
		}
		switch next[0] {
		case '?':
			_, _ = reader.Discard(1)
			if !skipSVGProlog(reader, "?>") {
				return false
			}
		case '!':
			marker, err := reader.Peek(3)
			if err != nil || string(marker) != "!--" {
				return false
			}
			_, _ = reader.Discard(3)
			if !skipSVGProlog(reader, "-->") {
				return false
			}
		default:
			// The normal root is small enough to use the existing XML tokenizer,
			// including its namespace check. A large root's actual QName is still
			// useful image evidence without allocating every attribute value.
			// The leading '<' was consumed above.
			prefix, _ := reader.Peek(PrefixBytes - 1)
			var root [PrefixBytes]byte
			root[0] = '<'
			n := copy(root[1:], prefix) + 1
			if svgPrefix(root[:n]) {
				return true
			}
			if n < PrefixBytes || completeSVGStartTag(root[:n]) {
				return false
			}
			return svgQName(reader)
		}
	}
}

func xmlSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

// The two prolog terminators consist of a repeated prefix and final '>'.
func skipSVGProlog(reader *bufio.Reader, end string) bool {
	matched := 0
	for {
		b, err := reader.ReadByte()
		if err != nil {
			return false
		}
		if b == end[matched] {
			matched++
			if matched == len(end) {
				return true
			}
		} else if b == end[0] {
			// A run of '-' in a comment still ends on the next '>'.
			matched = 1
			if len(end) == 3 && b == end[1] {
				matched = 2
			}
		} else {
			matched = 0
		}
	}
}

func completeSVGStartTag(prefix []byte) bool {
	var quote byte
	for _, b := range prefix[1:] {
		if quote != 0 {
			if b == quote {
				quote = 0
			}
			continue
		}
		switch b {
		case '\'', '"':
			quote = b
		case '>':
			return true
		}
	}
	return false
}

func svgQName(reader *bufio.Reader) bool {
	const local = "svg"
	matched := 0
	nameBytes := 0
	colon := false
	for {
		b, err := reader.ReadByte()
		if err != nil {
			return false
		}
		if xmlSpace(b) || b == '/' || b == '>' {
			return nameBytes == len(local) && matched == len(local)
		}
		if b == ':' {
			if colon || nameBytes == 0 {
				return false
			}
			colon = true
			matched, nameBytes = 0, 0
			continue
		}
		if b < ' ' || b == '<' || b == '=' || b == '"' || b == '\'' || b == '&' {
			return false
		}
		if matched == nameBytes && matched < len(local) && b == local[matched] {
			matched++
		}
		nameBytes++
	}
}
