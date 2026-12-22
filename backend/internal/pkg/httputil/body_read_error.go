package httputil

import (
	"context"
	"errors"
	"fmt"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestobservation"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"go.uber.org/zap"
)

// Stable, payload-free labels for request body read failures.
const (
	RequestBodyReadErrorMaxBytes                   = "max_bytes"
	RequestBodyReadErrorTimeout                    = "read_timeout"
	RequestBodyReadErrorClientDisconnect           = "client_disconnect"
	RequestBodyReadErrorTruncated                  = "truncated_body"
	RequestBodyReadErrorDecodeContentEncoding      = "decode_content_encoding"
	RequestBodyReadErrorUnsupportedContentEncoding = "unsupported_content_encoding"
	RequestBodyReadErrorTransport                  = "transport"
	RequestBodyReadErrorIO                         = "io_read"
)

// StatusClientClosedRequest is the non-standard status recorded when the client
// goes away before the server responds.
const StatusClientClosedRequest = 499

const requestBodyClientClosedMessage = "Client closed the connection before the request body was received"

// RequestBodyReadError annotates a failed request body read with progress
// counters. It never carries request content.
type RequestBodyReadError struct {
	Err       error
	BytesRead int64
	Elapsed   time.Duration

	reachedEOF bool
}

func (e *RequestBodyReadError) Error() string { return e.Err.Error() }

func (e *RequestBodyReadError) Unwrap() error { return e.Err }

// RequestBodyReadFailure is the response and the payload-free diagnostics for a
// failed request body read.
type RequestBodyReadFailure struct {
	Kind    string
	Status  int
	Message string
	// MaxBytesLimit is set when Kind is RequestBodyReadErrorMaxBytes.
	MaxBytesLimit int64

	contentLength   int64
	contentEncoding string
	protocol        string
	chunked         bool
	bytesRead       int64
	elapsed         time.Duration
	reachedEOF      bool
	preread         bool
}

// DescribeRequestBodyReadFailure classifies a request body read error. Timeouts
// and client disconnects get their own status codes so they are not reported
// as malformed requests; other failures keep the generic 400 response.
func DescribeRequestBodyReadFailure(req *http.Request, err error) RequestBodyReadFailure {
	failure := RequestBodyReadFailure{
		Kind:            classifyRequestBodyReadError(req, err),
		contentLength:   -1,
		contentEncoding: "identity",
		bytesRead:       -1,
	}
	if req != nil {
		failure.contentLength = req.ContentLength
		failure.contentEncoding = RequestContentEncodingCategory(req.Header.Get("Content-Encoding"))
		failure.protocol = req.Proto
		failure.chunked = len(req.TransferEncoding) > 0
		_, failure.preread = req.Body.(*PrereadBody)
	}
	var readErr *RequestBodyReadError
	if errors.As(err, &readErr) {
		failure.bytesRead = readErr.BytesRead
		failure.elapsed = readErr.Elapsed
		failure.reachedEOF = readErr.reachedEOF
	}

	switch failure.Kind {
	case RequestBodyReadErrorMaxBytes:
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			failure.MaxBytesLimit = maxErr.Limit
		}
		failure.Status = http.StatusRequestEntityTooLarge
		failure.Message = "Request body is too large"
	case RequestBodyReadErrorTimeout:
		failure.Status = http.StatusRequestTimeout
		failure.Message = "Timed out reading request body"
	case RequestBodyReadErrorClientDisconnect:
		failure.Status = StatusClientClosedRequest
		failure.Message = requestBodyClientClosedMessage + " 上传中断：请求体还没传完，客户端已断开连接。"
	default:
		failure.Status = http.StatusBadRequest
		failure.Message = "Failed to read request body"
	}
	if req != nil {
		requestobservation.From(req.Context()).Update(func(v *requestobservation.Snapshot) {
			if !failure.BodyReceived() {
				v.FailurePhase = "read_body"
				v.FailureKind = failure.Kind
			}
			if failure.contentLength >= 0 {
				n := failure.contentLength
				v.DeclaredBytes = &n
			}
			if v.UploadMS == nil && failure.bytesRead >= 0 {
				n := failure.bytesRead
				v.BytesRead = &n
				ms := failure.elapsed.Milliseconds()
				v.UploadMS = &ms
			}
			if failure.MaxBytesLimit > 0 {
				n := failure.MaxBytesLimit
				v.ReadLimit = &n
			}
		})
	}
	return failure
}

// BodyReceived reports a client disconnect after the upload was complete.
func (f RequestBodyReadFailure) BodyReceived() bool {
	return f.Kind == RequestBodyReadErrorClientDisconnect &&
		(f.preread || (f.bytesRead >= 0 &&
			(f.reachedEOF || (f.contentLength >= 0 && f.bytesRead >= f.contentLength))))
}

// UploadProgress describes a read timeout or disconnect with recorded progress.
func (f RequestBodyReadFailure) UploadProgress() (string, bool) {
	if f.bytesRead < 0 || (f.Kind != RequestBodyReadErrorTimeout && f.Kind != RequestBodyReadErrorClientDisconnect) {
		return "", false
	}
	// A disconnect after the body arrived can still carry read counters.
	if f.BodyReceived() {
		return "", false
	}
	progress := fmt.Sprintf("%d 秒内只收到 %s", f.elapsed/time.Second, formatUploadSize(f.bytesRead))
	if f.contentLength < 0 {
		return progress, true
	}
	return "请求约 " + formatUploadSize(f.contentLength) + "，" + progress, true
}

func formatUploadSize(size int64) string {
	const kb = 1024
	const mb = 1024 * kb
	switch {
	case size < kb:
		return fmt.Sprintf("%d 字节", size)
	case size < mb:
		return fmt.Sprintf("%d KB", size/kb)
	default:
		return fmt.Sprintf("%.1f MB", float64(size)/mb)
	}
}

// ClientMessage returns the wire message. Size-limit errors name the limit;
// disconnects retain the wire text even when a writer still accepts a response.
func (f RequestBodyReadFailure) ClientMessage() string {
	if f.Kind == RequestBodyReadErrorMaxBytes {
		return BodyTooLargeMessage(f.MaxBytesLimit)
	}
	if f.Kind == RequestBodyReadErrorClientDisconnect {
		return requestBodyClientClosedMessage
	}
	return f.Message
}

// BodyTooLargeMessage formats the 413 message for a request body limit.
func BodyTooLargeMessage(limit int64) string {
	const mb = 1024 * 1024
	if limit >= mb {
		return fmt.Sprintf("Request body too large, limit is %dMB", limit/mb)
	}
	return fmt.Sprintf("Request body too large, limit is %dB", limit)
}

// IsResponsesUploadAdvicePath limits the upload advice to the two main routes.
func IsResponsesUploadAdvicePath(path string) bool {
	return path == "/responses" || path == "/v1/responses"
}

// ResponsesUploadFailureMessage appends advice to the established local error
// messages. Accept the older unqualified 413 for historical Ops records.
func ResponsesUploadFailureMessage(status int, message string) string {
	return ResponsesUploadFailureMessageWithProgress(status, message, "")
}

// ResponsesUploadFailureMessageWithProgress includes progress in the current
// upload timeout response. Historical display can use the original formatter.
func ResponsesUploadFailureMessageWithProgress(status int, message, progress string) string {
	switch status {
	case http.StatusRequestTimeout:
		if message == "Timed out reading request body" {
			timeout := message + " 上传超时"
			if progress != "" {
				timeout += "：" + progress
			}
			return timeout + "。若反复发生，请保留原会话和截图，在新会话用文字摘要继续。"
		}
	case http.StatusRequestEntityTooLarge:
		if message == "Request body is too large" || hasBodyLimitMessage(message) {
			return message + " 请求超过大小上限。请保留原会话和截图，在新会话用文字摘要继续。"
		}
	}
	return message
}

func hasBodyLimitMessage(message string) bool {
	limit, ok := strings.CutPrefix(message, "Request body too large, limit is ")
	if !ok {
		return false
	}
	limit, ok = strings.CutSuffix(limit, "B")
	if !ok {
		return false
	}
	value, err := strconv.ParseUint(strings.TrimSuffix(limit, "M"), 10, 63)
	return err == nil && value > 0
}

// LogFields returns diagnostics that never include request content or error
// text, which may embed peer addresses or decoder input.
func (f RequestBodyReadFailure) LogFields() []zap.Field {
	fields := []zap.Field{
		zap.String("error_kind", f.Kind),
		zap.Int("status", f.Status),
		zap.String("protocol", f.protocol),
		zap.String("content_encoding", f.contentEncoding),
		zap.Int64("content_length", f.contentLength),
		zap.Bool("chunked", f.chunked),
	}
	if f.bytesRead >= 0 {
		fields = append(fields,
			zap.Int64("bytes_read", f.bytesRead),
			zap.Int64("read_ms", f.elapsed.Milliseconds()),
		)
	}
	return fields
}

func classifyRequestBodyReadError(req *http.Request, err error) string {
	if err == nil {
		return RequestBodyReadErrorIO
	}
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		return RequestBodyReadErrorMaxBytes
	}
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "decode content-encoding") {
		if strings.Contains(lower, "unsupported content-encoding") {
			return RequestBodyReadErrorUnsupportedContentEncoding
		}
		return RequestBodyReadErrorDecodeContentEncoding
	}
	// Check timeouts first: on HTTP/1 a read deadline also cancels the request
	// context, which would otherwise look like a client disconnect.
	if IsRequestBodyReadTimeout(err) {
		return RequestBodyReadErrorTimeout
	}
	if requestBodyClientGone(req, err, lower) {
		return RequestBodyReadErrorClientDisconnect
	}
	// HTTP/2 reports an END_STREAM that arrives before Content-Length bytes
	// with "request declared a Content-Length of N but only wrote M bytes".
	if errors.Is(err, io.ErrUnexpectedEOF) || strings.Contains(lower, "request declared a content-length") {
		return RequestBodyReadErrorTruncated
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return RequestBodyReadErrorTransport
	}
	return RequestBodyReadErrorIO
}

// IsRequestBodyReadTimeout reports whether a body read failed because a read
// deadline expired (for example WithBodyReadTimeout's per-read deadline).
func IsRequestBodyReadTimeout(err error) bool {
	var netErr net.Error
	return errors.Is(err, os.ErrDeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout())
}

func requestBodyClientGone(req *http.Request, err error, lowerErr string) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) {
		return true
	}
	// HTTP/2 reports a closed client connection with this message.
	if strings.Contains(lowerErr, "client disconnected") {
		return true
	}
	// net/http cancels the request context when the connection fails, so an
	// unexpected EOF with a canceled context is a disconnect, not a short body.
	return req != nil && errors.Is(req.Context().Err(), context.Canceled)
}

// RequestContentEncodingCategory maps Content-Encoding to a bounded label.
func RequestContentEncodingCategory(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "identity":
		return "identity"
	case "gzip", "x-gzip":
		return "gzip"
	case "zstd":
		return "zstd"
	case "deflate":
		return "deflate"
	default:
		return "other"
	}
}
