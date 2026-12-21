package repository

import (
	"compress/gzip"
	"errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestobservation"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"sync"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/klauspost/compress/zstd"
)

const (
	upstreamGzipMinBodyBytes = 16 << 10
	upstreamGzipMaxBodyBytes = 64 << 20
	upstreamGzipConcurrency  = 4
)

var upstreamGzipSlots = make(chan struct{}, upstreamGzipConcurrency)
var codexRequestZstdEncoder = sync.OnceValues(func() (*zstd.Encoder, error) {
	return zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault))
})

type upstreamRequestCompressionTransport struct {
	base     http.RoundTripper
	upstream *httpUpstreamService
}

func (s *httpUpstreamService) httpClientWithCompression(client *http.Client, req *http.Request) *http.Client {
	if client == nil {
		return nil
	}
	if (req == nil || !service.CodexRequestCompressionEnabled(req.Context())) && (s.cfg == nil || len(s.cfg.Gateway.UpstreamGzipRequestHosts) == 0) {
		return client
	}
	if _, ok := client.Transport.(*upstreamRequestCompressionTransport); ok {
		return client
	}
	clone := *client
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	clone.Transport = &upstreamRequestCompressionTransport{base: base, upstream: s}
	return &clone
}

func (t *upstreamRequestCompressionTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	out, finish := t.upstream.compressUpstreamRequest(req)
	defer finish()
	return t.base.RoundTrip(out)
}

func isCodexCompressionRequest(req *http.Request) bool {
	return req != nil && req.URL != nil && req.Method == http.MethodPost &&
		strings.EqualFold(req.URL.Scheme, "https") && strings.EqualFold(req.URL.Host, "chatgpt.com") &&
		strings.TrimSuffix(req.URL.Path, "/") == "/backend-api/codex/responses" &&
		service.CodexRequestCompressionEnabled(req.Context())
}

func (s *httpUpstreamService) compressUpstreamRequest(req *http.Request) (*http.Request, func()) {
	noop := func() {}
	if req == nil || req.URL == nil || req.Body == nil || req.GetBody == nil || req.Context().Err() != nil || service.IsWhitelistProofRequest(req.Context()) {
		return req, noop
	}
	encoding := ""
	if isCodexCompressionRequest(req) && !hasRequestContentEncoding(req.Header) && !hasRequestIntegrityHeader(req.Header) {
		encoding = "zstd"
	} else if s.cfg != nil && req.ContentLength >= upstreamGzipMinBodyBytes && req.ContentLength <= upstreamGzipMaxBodyBytes &&
		upstreamGzipHostAllowed(req.URL.Hostname(), s.cfg.Gateway.UpstreamGzipRequestHosts) && compressibleUpstreamJSON(req.Header) {
		encoding = "gzip"
	}
	if encoding == "" || (req.ContentLength < 0 && pkghttputil.HasRequestBodyMemoryBudget(req.Context())) {
		return req, noop
	}
	if encoding == "gzip" {
		select {
		case upstreamGzipSlots <- struct{}{}:
		default:
			return req, noop
		}
		defer func() { <-upstreamGzipSlots }()
	}
	rawCtx, releaseRaw := pkghttputil.WithRequestBodyMemoryScope(req.Context())
	defer releaseRaw()
	reader, err := req.GetBody()
	if err != nil {
		return req, noop
	}
	var raw []byte
	if borrowed, ok := reader.(interface{ Bytes() []byte }); ok {
		raw = borrowed.Bytes()
	} else if req.ContentLength > 0 {
		raw, err = pkghttputil.ReadBoundedBodyWithMemoryBudget(rawCtx, reader, req.ContentLength, req.ContentLength)
	} else if req.ContentLength < 0 {
		// The unbudgeted mode retains the official zstd unknown-length behavior.
		raw, err = io.ReadAll(reader)
	}
	closeErr := reader.Close()
	if err != nil || closeErr != nil || len(raw) == 0 || (req.ContentLength >= 0 && int64(len(raw)) != req.ContentLength) {
		return req, noop
	}
	outputCtx, releaseOutput := pkghttputil.WithRequestBodyMemoryScope(req.Context())
	var compressed []byte
	if encoding == "zstd" {
		encoder, encoderErr := codexRequestZstdEncoder()
		if encoderErr != nil {
			releaseOutput()
			return req, noop
		}
		bound := encoder.MaxEncodedSize(len(raw))
		if bound <= 0 || pkghttputil.ReserveRequestBodyMemory(outputCtx, int64(bound)) != nil {
			releaseOutput()
			return req, noop
		}
		compressed = encoder.EncodeAll(raw, make([]byte, 0, bound))
	} else {
		// Allocate at most the official 10% saving threshold. An incompressible
		// body cannot grow a bytes.Buffer beyond its charged capacity.
		limit := len(raw) * 9 / 10
		if pkghttputil.ReserveRequestBodyMemory(outputCtx, int64(limit)) != nil {
			releaseOutput()
			return req, noop
		}
		writer := &boundedCompressionWriter{data: make([]byte, 0, limit)}
		zw, gzipErr := gzip.NewWriterLevel(writer, gzip.BestSpeed)
		if gzipErr != nil {
			releaseOutput()
			return req, noop
		}
		_, writeErr := zw.Write(raw)
		finishErr := zw.Close()
		if writeErr != nil || finishErr != nil || len(writer.data) >= limit {
			releaseOutput()
			return req, noop
		}
		compressed = writer.data
	}
	// The original temporary read is dead before transport starts; compressed
	// bytes remain charged until the final underlying reader is closed.
	releaseRaw()
	owner := pkghttputil.NewUpstreamBody(compressed, releaseOutput)
	out := req.Clone(req.Context())
	out.Body, err = owner.Open()
	if err != nil {
		owner.Finish()
		return req, noop
	}
	out.GetBody = owner.Open
	out.ContentLength = int64(len(compressed))
	if out.Header == nil {
		out.Header = make(http.Header)
	}
	for key := range out.Header {
		if strings.EqualFold(key, "Content-Length") || strings.EqualFold(key, "Content-Encoding") {
			delete(out.Header, key)
		}
	}
	out.Header.Set("Content-Encoding", encoding)
	requestobservation.From(out.Context()).Update(func(v *requestobservation.Snapshot) {
		v.UpstreamEncoding = encoding
		v.UpstreamEncodedBytes = int64(len(compressed))
		v.UpstreamDecodedBytes = int64(len(raw))
	})
	_ = req.Body.Close()
	if encoding == "gzip" {
		slog.Info("upstream_request_gzip_compressed", "host", req.URL.Host, "raw_bytes", req.ContentLength, "wire_bytes", len(compressed))
	}
	return out, owner.Finish
}

type boundedCompressionWriter struct{ data []byte }

func (w *boundedCompressionWriter) Write(p []byte) (int, error) {
	if len(p) > cap(w.data)-len(w.data) {
		return 0, errors.New("compressed body exceeds saving threshold")
	}
	w.data = append(w.data, p...)
	return len(p), nil
}

func hasRequestContentEncoding(headers http.Header) bool {
	for key, values := range headers {
		if strings.EqualFold(key, "Content-Encoding") {
			for _, value := range values {
				if strings.TrimSpace(value) != "" {
					return true
				}
			}
		}
	}
	return false
}
func hasRequestIntegrityHeader(headers http.Header) bool {
	for key, values := range headers {
		switch strings.ToLower(key) {
		case "content-md5", "digest", "content-digest", "signature", "signature-input", "x-amz-content-sha256":
			return true
		case "authorization":
			for _, value := range values {
				if strings.HasPrefix(value, "AWS4-") {
					return true
				}
			}
		}
	}
	return false
}

// upstreamGzipHostAllowed matches exact hostnames and "*.example.com" wildcards.
func upstreamGzipHostAllowed(host string, patterns []string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return false
	}
	for _, pattern := range patterns {
		pattern = strings.ToLower(strings.TrimSpace(pattern))
		if pattern == "" {
			continue
		}
		if strings.HasPrefix(pattern, "*.") {
			if strings.HasSuffix(host, pattern[1:]) {
				return true
			}
			continue
		}
		if host == pattern {
			return true
		}
	}
	return false
}

// compressibleUpstreamJSON rejects bodies whose bytes are already encoded,
// signed, or not JSON.
func compressibleUpstreamJSON(headers http.Header) bool {
	var isJSON bool
	for name, values := range headers {
		switch strings.ToLower(name) {
		case "content-type":
			if len(values) != 1 || isJSON {
				return false
			}
			mediaType, _, err := mime.ParseMediaType(values[0])
			isJSON = err == nil && (mediaType == "application/json" || strings.HasSuffix(mediaType, "+json"))
			if !isJSON {
				return false
			}
		case "content-encoding":
			for _, value := range values {
				if value != "" && !strings.EqualFold(strings.TrimSpace(value), "identity") {
					return false
				}
			}
		case "content-md5", "digest", "content-digest", "signature", "signature-input", "x-amz-content-sha256":
			return false // preserve the bytes used for an integrity check or signature
		case "authorization":
			for _, value := range values {
				if strings.HasPrefix(value, "AWS4-") {
					return false
				}
			}
		}
	}
	return isJSON
}
