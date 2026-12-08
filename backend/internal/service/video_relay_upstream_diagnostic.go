package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
)

// Stored separately from both the common task projection and customer errors.
type VideoRelayUpstreamDiagnostic struct {
	Version          int                 `json:"version"`
	Phase            string              `json:"phase"`
	ObservedAt       string              `json:"observed_at"`
	HTTPStatus       int                 `json:"http_status"`
	Headers          map[string][]string `json:"headers"`
	HeadersTruncated bool                `json:"headers_truncated"`
	Redacted         bool                `json:"redacted"`
	Body             string              `json:"body"`
	BodyRead         string              `json:"body_read"`
}

func DecodeVideoRelayUpstreamDiagnostic(raw string) *VideoRelayUpstreamDiagnostic {
	// Required fields and their types are checked; never return the raw record.
	fields, err := decodeVideoRelayObject([]byte(raw))
	if err != nil || len(fields) != 9 {
		return nil
	}
	for _, key := range []string{"version", "phase", "observed_at", "http_status", "headers", "headers_truncated", "redacted", "body", "body_read"} {
		if len(fields[key]) == 0 || bytes.Equal(fields[key], []byte("null")) {
			return nil
		}
	}
	var d VideoRelayUpstreamDiagnostic
	if json.Unmarshal([]byte(raw), &d) != nil || d.Version != 1 || d.Phase != "submit" && d.Phase != "status" || d.HTTPStatus < 100 || d.HTTPStatus > 999 {
		return nil
	}
	if _, err := time.Parse(time.RFC3339Nano, d.ObservedAt); err != nil {
		return nil
	}
	if d.BodyRead != "complete" && d.BodyRead != "too_large" && d.BodyRead != "read_error" {
		return nil
	}
	headers, err := decodeVideoRelayObject(fields["headers"])
	if err != nil {
		return nil
	}
	for _, rawValues := range headers {
		var values []*string
		if json.Unmarshal(rawValues, &values) != nil || values == nil {
			return nil
		}
		for _, value := range values {
			if value == nil {
				return nil
			}
		}
	}
	return &d
}

type videoRelayResponseObservation struct {
	phase    string
	at       time.Time
	response *http.Response
	request  *http.Request
	route    *videoRelayRoute
	body     []byte
	read     string
}

func newVideoRelayObservation(phase string, response *http.Response, request *http.Request, route *videoRelayRoute) *videoRelayResponseObservation {
	return &videoRelayResponseObservation{phase: phase, at: time.Now().UTC(), response: response, request: request, route: route}
}
func (o *videoRelayResponseObservation) readBody() ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(o.response.Body, videoRelayResponseLimit+1))
	o.read = "complete"
	o.body = body
	if int64(len(body)) > videoRelayResponseLimit {
		o.body = body[:videoRelayResponseLimit]
		o.read = "too_large"
		if err == nil {
			err = errVideoRelayBodyTooLarge
		}
	}
	if err != nil {
		if o.read != "too_large" {
			o.read = "read_error"
		}
		return nil, err
	}
	return body, nil
}

var (
	videoDiagnosticCookie      = regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])(?i:set[-_]cookie|cookie)["']?\s*[:=]\s*`)
	videoDiagnosticPEM         = regexp.MustCompile(`(?is)-----BEGIN [^\r\n]*PRIVATE KEY-----.*?(?:-----END [^\r\n]*PRIVATE KEY-----|$)`)
	videoDiagnosticURL         = regexp.MustCompile(`(?i)https?://[^\s<>"{}]+`)
	videoDiagnosticData        = regexp.MustCompile(`(?i)data:[^\s<>"{}]+`)
	videoDiagnosticEncoded     = regexp.MustCompile(`[A-Za-z0-9_+/\-]{64,}={0,2}`)
	videoDiagnosticEncodedLine = regexp.MustCompile(`^[A-Za-z0-9_+/\-]+={0,2}$`)
)

const videoDiagnosticHidden = "REDACTED"

type videoDiagnosticCleaner struct {
	ctx      context.Context
	known    []string
	exact    map[string]bool
	long     *strings.Replacer
	redacted bool
}

func videoDiagnosticJSON(raw string) (any, bool) {
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var v any
	if decoder.Decode(&v) != nil {
		return nil, false
	}
	var end any
	if decoder.Decode(&end) != io.EOF {
		return nil, false
	}
	return v, true
}
func normalizeVideoDiagnosticText(ctx context.Context, s string) string {
	if ctx.Err() != nil {
		return ""
	}
	s = strings.ToValidUTF8(s, "")
	var out strings.Builder
	for i := 0; i < len(s); {
		if ctx.Err() != nil {
			return ""
		}
		if s[i] != '\\' || i+1 >= len(s) {
			_ = out.WriteByte(s[i])
			i++
			continue
		}
		if s[i+1] == '/' {
			_ = out.WriteByte('/')
			i += 2
			continue
		}
		if s[i+1] == 'u' && i+6 <= len(s) {
			n, err := strconv.ParseUint(s[i+2:i+6], 16, 16)
			r := rune(n)
			size := 6
			if err == nil && utf16.IsSurrogate(r) && i+12 <= len(s) && s[i+6:i+8] == `\u` {
				low, e := strconv.ParseUint(s[i+8:i+12], 16, 16)
				if e == nil {
					decoded := utf16.DecodeRune(r, rune(low))
					if decoded != unicode.ReplacementChar {
						r = decoded
						size = 12
					}
				}
			}
			if err == nil && !utf16.IsSurrogate(r) && !unicode.IsControl(r) && r != '\u2028' && r != '\u2029' && r != '\'' && r != '"' && r != '\\' {
				_, _ = out.WriteRune(r)
				i += size
				continue
			}
		}
		_, _ = out.WriteString(s[i : i+2])
		i += 2
	}
	return out.String()
}
func newVideoDiagnosticCleaner(ctx context.Context, o *videoRelayResponseObservation) *videoDiagnosticCleaner {
	c := &videoDiagnosticCleaner{ctx: ctx}
	seen := map[string]bool{}
	c.exact = seen
	add := func(v string) {
		v = normalizeVideoDiagnosticText(ctx, v)
		if v != "" && !seen[v] {
			seen[v] = true
			c.known = append(c.known, v)
		}
	}
	var leaves func(any)
	leaves = func(v any) {
		if ctx.Err() != nil {
			return
		}
		switch x := v.(type) {
		case string:
			add(x)
		case json.Number:
			add(string(x))
		case []any:
			for _, v := range x {
				leaves(v)
			}
		case map[string]any:
			for _, v := range x {
				leaves(v)
			}
		}
	}
	if o.route != nil {
		add(o.route.bearer)
		add(o.route.proxyURL)
		if u, err := url.Parse(o.route.proxyURL); err == nil && u.User != nil {
			add(u.User.Username())
			p, _ := u.User.Password()
			add(p)
		}
		for name := range o.route.account.GetHeaderOverrides() {
			if ctx.Err() != nil {
				return c
			}
			switch strings.ToLower(name) {
			case "authorization", "accept", "content-type", "idempotency-key", "x-idempotency-key":
				continue
			}
			for sentName, values := range o.request.Header {
				if ctx.Err() != nil {
					return c
				}
				if !strings.EqualFold(sentName, name) {
					continue
				}
				for _, v := range values {
					if ctx.Err() != nil {
						return c
					}
					add(v)
					if parsed, ok := videoDiagnosticJSON(v); ok {
						switch parsed.(type) {
						case map[string]any, []any:
							leaves(parsed)
						}
					}
				}
			}
		}
	}
	if ctx.Err() != nil {
		return c
	}
	sort.Slice(c.known, func(i, j int) bool { return len(c.known[i]) > len(c.known[j]) })
	pairs := []string{}
	for _, v := range c.known {
		if ctx.Err() != nil {
			return c
		}
		if len(v) >= 8 {
			pairs = append(pairs, v, videoDiagnosticHidden+strings.Repeat("\n", strings.Count(v, "\n")))
		}
	}
	c.long = strings.NewReplacer(pairs...)
	return c
}
func (c *videoDiagnosticCleaner) scalar(s string) string {
	if c.ctx.Err() != nil {
		return ""
	}
	normalized := normalizeVideoDiagnosticText(c.ctx, s)
	if normalized != s {
		c.redacted = true
	}
	if c.exact[normalized] {
		c.redacted = true
		return videoDiagnosticHidden
	}
	return c.cleanText(normalized)
}
func (c *videoDiagnosticCleaner) text(s string) string {
	if c.ctx.Err() != nil {
		return ""
	}
	normalized := normalizeVideoDiagnosticText(c.ctx, s)
	if normalized != s {
		c.redacted = true
	}
	return c.cleanText(normalized)
}
func (c *videoDiagnosticCleaner) cleanText(s string) string {
	if c.ctx.Err() != nil {
		return ""
	}
	raw := s
	// Remember encoded continuation boundaries before structure and known-value
	// replacements remove their leading marker. Replacements preserve newlines,
	// so the final encoding pass can apply these decisions to the same lines.
	s = videoDiagnosticPEM.ReplaceAllStringFunc(s, func(block string) string {
		if c.ctx.Err() != nil {
			return ""
		}
		return videoDiagnosticHidden + strings.Repeat("\n", strings.Count(block, "\n"))
	})
	continuations := videoDiagnosticContinuationLines(c.ctx, s)
	if c.ctx.Err() != nil {
		return ""
	}
	s = videoDiagnosticURL.ReplaceAllStringFunc(s, func(link string) string {
		if c.ctx.Err() != nil {
			return ""
		}
		if strings.Contains(strings.ToLower(link[strings.Index(link, "://")+3:]), "://") {
			return videoDiagnosticHidden
		}
		for _, v := range c.known {
			if c.ctx.Err() != nil {
				return ""
			}
			if len(v) >= 8 && strings.Contains(link, v) {
				return videoDiagnosticHidden
			}
		}
		u, err := url.Parse(link)
		if err != nil || u.Host == "" {
			return videoDiagnosticHidden
		}
		u.User = nil
		u.RawQuery = ""
		u.ForceQuery = false
		u.Fragment = ""
		u.RawFragment = ""
		// Work on individual path segments, never on the complete path as Base64.
		segments := strings.Split(u.EscapedPath(), "/")
		for i, segment := range segments {
			if c.ctx.Err() != nil {
				return ""
			}
			segments[i] = videoDiagnosticEncoded.ReplaceAllString(segment, videoDiagnosticHidden)
		}
		path := strings.Join(segments, "/")
		decoded, err := url.PathUnescape(path)
		if err != nil {
			return videoDiagnosticHidden
		}
		u.Path = decoded
		u.RawPath = path
		return u.String()
	})
	if c.ctx.Err() != nil {
		return ""
	}
	s = videoDiagnosticData.ReplaceAllStringFunc(s, func(string) string {
		if c.ctx.Err() != nil {
			return ""
		}
		return videoDiagnosticHidden
	})
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if c.ctx.Err() != nil {
			return ""
		}
		if loc := videoDiagnosticCookie.FindStringIndex(line); loc != nil {
			line = line[:loc[1]] + videoDiagnosticHidden
		}
		lines[i] = sanitizeOpsErrorRecordText(line)
	}
	// Whole-text replacement covers known JSON leaves containing real newlines.
	if c.ctx.Err() != nil {
		return ""
	}
	s = c.long.Replace(strings.Join(lines, "\n"))
	lines = strings.Split(s, "\n")
	for i, line := range lines {
		if c.ctx.Err() != nil {
			return ""
		}
		if i < len(continuations) && continuations[i] {
			lines[i] = videoDiagnosticHidden
		} else {
			lines[i] = redactVideoDiagnosticEncoding(c.ctx, line)
		}
	}
	result := strings.Join(lines, "\n")
	if result != raw {
		c.redacted = true
	}
	return result
}
func redactVideoDiagnosticEncoding(ctx context.Context, line string) string {
	if ctx.Err() != nil {
		return ""
	}
	var out strings.Builder
	last := 0
	for _, span := range videoDiagnosticURL.FindAllStringIndex(line, -1) {
		if ctx.Err() != nil {
			return ""
		}
		_, _ = out.WriteString(videoDiagnosticEncoded.ReplaceAllString(line[last:span[0]], videoDiagnosticHidden))
		_, _ = out.WriteString(line[span[0]:span[1]])
		last = span[1]
	}
	if ctx.Err() != nil {
		return ""
	}
	_, _ = out.WriteString(videoDiagnosticEncoded.ReplaceAllString(line[last:], videoDiagnosticHidden))
	return out.String()
}

func videoDiagnosticContinuationLines(ctx context.Context, s string) []bool {
	lines := strings.Split(s, "\n")
	mask := make([]bool, len(lines))
	continuing := false
	for i, line := range lines {
		if ctx.Err() != nil {
			return mask
		}
		line = strings.TrimSpace(line)
		if continuing && videoDiagnosticEncodedLine.MatchString(line) {
			mask[i] = true
			continue
		}
		matches := videoDiagnosticEncoded.FindAllStringIndex(line, -1)
		continuing = len(matches) > 0 && matches[len(matches)-1][1] == len(line)
		if continuing {
			start := matches[len(matches)-1][0]
			for _, span := range videoDiagnosticURL.FindAllStringIndex(line, -1) {
				if ctx.Err() != nil {
					return mask
				}
				if span[0] <= start && span[1] > start {
					continuing = false
					break
				}
			}
		}
	}
	return mask
}

func (c *videoDiagnosticCleaner) visit(v any, embedded bool) any {
	if c.ctx.Err() != nil {
		return nil
	}
	switch x := v.(type) {
	case map[string]any:
		for key, item := range x {
			if c.ctx.Err() != nil {
				return nil
			}
			if c.text(key) != key {
				delete(x, key)
				c.redacted = true
				continue
			}
			if opsErrorRecordSensitiveKey(key) {
				x[key] = videoDiagnosticHidden
				c.redacted = true
			} else {
				x[key] = c.visit(item, embedded)
			}
		}
	case []any:
		for i, item := range x {
			if c.ctx.Err() != nil {
				return nil
			}
			x[i] = c.visit(item, embedded)
		}
	case string:
		normalized := normalizeVideoDiagnosticText(c.ctx, x)
		if normalized != x {
			c.redacted = true
		}
		if c.exact[normalized] {
			c.redacted = true
			return videoDiagnosticHidden
		}
		if !embedded {
			if inner, ok := videoDiagnosticJSON(x); ok {
				switch inner.(type) {
				case map[string]any, []any:
					out, err := json.Marshal(c.visit(inner, true))
					if err == nil {
						return string(out)
					}
				}
			}
		}
		return c.cleanText(normalized)
	case json.Number:
		if c.exact[string(x)] {
			c.redacted = true
			return videoDiagnosticHidden
		}
	}
	return v
}
func (o *videoRelayResponseObservation) diagnostic(ctx context.Context) string {
	if o == nil || ctx.Err() != nil {
		return ""
	}
	c := newVideoDiagnosticCleaner(ctx, o)
	if ctx.Err() != nil {
		return ""
	}
	d := VideoRelayUpstreamDiagnostic{Version: 1, Phase: o.phase, ObservedAt: o.at.Format(time.RFC3339Nano), HTTPStatus: o.response.StatusCode, Headers: map[string][]string{}, BodyRead: o.read}
	names := make([]string, 0, len(o.response.Header))
	for key := range o.response.Header {
		if ctx.Err() != nil {
			return ""
		}
		names = append(names, key)
	}
	if ctx.Err() != nil {
		return ""
	}
	sort.Strings(names)
	size := 0
	for _, key := range names {
		if ctx.Err() != nil {
			return ""
		}
		credentialInName := false
		for _, known := range c.known {
			if ctx.Err() != nil {
				return ""
			}
			if len(known) >= 8 && strings.Contains(strings.ToLower(key), strings.ToLower(known)) {
				credentialInName = true
				break
			}
		}
		if credentialInName || c.text(key) != key {
			c.redacted = true
			continue
		}
		values := o.response.Header[key]
		clean := make([]string, 0, len(values))
		itemSize := len(key)
		for _, v := range values {
			if ctx.Err() != nil {
				return ""
			}
			if opsErrorRecordSensitiveKey(key) {
				v = videoDiagnosticHidden
				c.redacted = true
			} else {
				v = c.scalar(v)
			}
			clean = append(clean, v)
			itemSize += len(v)
		}
		if size+itemSize > 32*1024 {
			d.HeadersTruncated = true
			continue
		}
		size += itemSize
		d.Headers[key] = clean
	}
	body := strings.ToValidUTF8(string(o.body), "")
	if o.read != "complete" {
		if body == strings.TrimRightFunc(body, unicode.IsSpace) {
			if i := strings.LastIndexFunc(body, unicode.IsSpace); i >= 0 {
				body = body[:i]
			} else {
				body = ""
			}
		}
	}
	if parsed, ok := videoDiagnosticJSON(body); ok {
		encoded, err := json.Marshal(c.visit(parsed, false))
		if err != nil {
			return ""
		}
		d.Body = string(encoded)
	} else {
		d.Body = c.text(body)
	}
	d.Redacted = c.redacted
	if ctx.Err() != nil {
		return ""
	}
	encoded, err := json.Marshal(d)
	if err != nil || ctx.Err() != nil {
		return ""
	}
	return string(encoded)
}
