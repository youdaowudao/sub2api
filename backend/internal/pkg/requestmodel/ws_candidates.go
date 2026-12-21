package requestmodel

import (
	"strings"
	"unsafe"

	"github.com/tidwall/gjson"
)

// BlockedWSModelCandidate checks a validated Responses JSON frame without
// decoding unrelated strings or retaining a list of candidate models.
func BlockedWSModelCandidate(body []byte, allowed func(string) bool, reserve func(int64) (func(), error)) (string, error) {
	var blocked string
	var found bool
	var err error
	check := func(key, value []byte) bool {
		if len(key) > 32 || !strings.EqualFold(gjson.Parse(rawString(key)).Str, "model") || len(value) == 0 || value[0] != '"' {
			return true
		}
		var release func()
		if reserve != nil && strings.Contains(rawString(value), "\\") {
			release, err = reserve(4*int64(len(value)) + 8192)
			if err != nil {
				return false
			}
		}
		if release != nil {
			defer release()
		}
		model := strings.TrimSpace(gjson.Parse(rawString(value)).Str)
		if model == "" {
			return true
		}
		found = true
		if !allowed(model) {
			blocked = model
			return false
		}
		return true
	}
	visitWSJSONObject(body, check)
	if found || err != nil {
		return blocked, err
	}
	visitWSJSONObject(body, func(key, value []byte) bool {
		// Seven ASCII characters, each representable by a six-byte escape.
		if len(key) <= 44 && strings.EqualFold(gjson.Parse(rawString(key)).Str, "session") {
			visitWSJSONObject(value, check)
		}
		return blocked == "" && err == nil
	})
	return blocked, err
}

func rawString(b []byte) string {
	return unsafe.String(unsafe.SliceData(b), len(b))
}

// visitWSJSONObject uses the same string boundary scanner as conflict checking.
// It runs only on already validated JSON and skips nested values in one pass.
func visitWSJSONObject(body []byte, visit func(key, value []byte) bool) {
	i := 0
	space := func() {
		for i < len(body) && body[i] <= ' ' {
			i++
		}
	}
	space()
	if i >= len(body) || body[i] != '{' {
		return
	}
	i++
	for {
		space()
		if i >= len(body) || body[i] == '}' || body[i] != '"' {
			return
		}
		keyStart := i
		end, _ := scanJSONString(body, i+1)
		if end == len(body) {
			return
		}
		key := body[keyStart : end+1]
		i = end + 1
		space()
		if i >= len(body) || body[i] != ':' {
			return
		}
		i++
		space()
		start := i
		depth := 0
		for i < len(body) {
			switch body[i] {
			case '"':
				end, _ := scanJSONString(body, i+1)
				i = end
			case '{', '[':
				depth++
			case '}', ']':
				if depth == 0 {
					goto valueEnd
				}
				depth--
			case ',':
				if depth == 0 {
					goto valueEnd
				}
			}
			i++
		}
	valueEnd:
		if !visit(key, body[start:i]) || i >= len(body) || body[i] != ',' {
			return
		}
		i++
	}
}
