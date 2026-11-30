package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"golang.org/x/net/http/httpguts"
)

const (
	openAISpeechEndpoint               = "/v1/audio/speech"
	openAISpeechMaxResponseBytes       = 16 << 20
	openAISpeechBillingRequestIDPrefix = "openai_speech:"
)

type OpenAISpeechRequest struct {
	Model, Input, Voice, Format string
}

// ParseOpenAISpeechRequest validates only the speech envelope. Unknown
// upstream options stay in the original body; input and voice are never
// rewritten or trimmed before forwarding or the original prompt audit.
func ParseOpenAISpeechRequest(body []byte) (OpenAISpeechRequest, error) {
	var request OpenAISpeechRequest
	if !utf8.Valid(body) || !gjson.ValidBytes(body) || !parseRawJSONView(body).IsObject() {
		return request, errors.New("speech request must be one JSON object")
	}
	root := parseRawJSONView(body)
	// The routed request already passed the original full-depth duplicate
	// middleware. Keep this standalone parser's critical top-level fields
	// unambiguous without rescanning/allocating a map for all upstream options.
	var seen uint8
	ambiguous := false
	root.ForEach(func(key, _ gjson.Result) bool {
		var bit uint8
		name := key.String()
		lower := strings.ToLower(name)
		switch lower {
		case "model":
			bit = 1
		case "input":
			bit = 2
		case "voice":
			bit = 4
		case "response_format":
			bit = 8
		case "stream":
			bit = 16
		}
		// An alternate-case stream or response_format can be honored by a
		// compatible upstream even though gjson ignores it. Do not submit a
		// request under a different interpretation from the audited envelope.
		ambiguous = bit != 0 && (name != lower || seen&bit != 0)
		seen |= bit
		return !ambiguous
	})
	if ambiguous {
		return request, errors.New("speech fields must use exact lowercase names once each")
	}
	model, input, voice := root.Get("model"), root.Get("input"), root.Get("voice")
	request.Model = strings.TrimSpace(model.String())
	request.Input, request.Voice = input.String(), voice.String()
	if model.Type != gjson.String || request.Model == "" || utf8.RuneCountInString(request.Model) > 100 {
		return OpenAISpeechRequest{}, errors.New("speech requires a model name of at most 100 characters")
	}
	if input.Type != gjson.String || strings.TrimSpace(request.Input) == "" {
		return OpenAISpeechRequest{}, errors.New("speech requires non-empty input text")
	}
	if voice.Type != gjson.String || strings.TrimSpace(request.Voice) == "" {
		return OpenAISpeechRequest{}, errors.New("speech requires a non-empty voice name")
	}
	request.Format = "mp3"
	if value := root.Get("response_format"); value.Exists() {
		if value.Type != gjson.String || openAISpeechContentType(value.String()) == "" {
			return OpenAISpeechRequest{}, errors.New("speech response_format must be mp3, wav, opus, aac, flac, or pcm")
		}
		request.Format = value.String()
	}
	if stream := root.Get("stream"); stream.Exists() && stream.Type != gjson.False {
		return OpenAISpeechRequest{}, errors.New("streaming speech is not supported; omit stream or set it to false")
	}
	return request, nil
}

type OpenAISpeechResponse struct {
	Audio       []byte
	ContentType string
	Result      *OpenAIForwardResult
	// Release owns the audio reservation. The handler calls it after writing
	// the complete response, not while the client is still receiving bytes.
	Release func()
}

// OpenAISpeechForwardError carries only safe failure information. Retryable
// means another account may be tried for this request, never replay the same
// account automatically. A failed/unknown generation is not a success bill.
type OpenAISpeechForwardError struct {
	StatusCode int
	RetryAfter string
	Retryable  bool
	message    string
}

func (e *OpenAISpeechForwardError) Error() string {
	if e != nil && e.message != "" {
		return e.message
	}
	return openAISpeechUnknownMessage
}

const (
	openAISpeechUnavailableMessage = "Speech synthesis is temporarily unavailable. Please try again later. 语音合成暂时不可用，请稍后重试。"
	openAISpeechAccountMessage     = "The selected account cannot send this speech request. No audio was submitted. 当前账号无法提交语音合成，本次未发送。"
	openAISpeechUnknownMessage     = "The speech request failed or its upstream result is unknown. No successful speech charge was recorded; retry manually later if needed. 语音请求失败或上游结果未能确认，本次未按成功语音计费；如需重试请稍后手动提交。"
	openAISpeechRejectedMessage    = "The upstream rejected the speech request; no audio was received. Please try again later. 上游拒绝了语音请求，本次未收到音频，请稍后重试。"
	openAISpeechFormatMessage      = "The upstream response is not complete audio in the requested format. No successful speech charge was recorded. 上游未返回完整且格式匹配的音频，本次未按成功语音计费。"
	openAISpeechSizeMessage        = "The upstream speech response exceeds the allowed size. No successful speech charge was recorded. 上游音频超过大小限制，本次未按成功语音计费。"
	openAISpeechBusyMessage        = "Speech buffering capacity is temporarily busy. No successful speech charge was recorded; please try again later. 语音缓冲容量暂时繁忙，本次未按成功语音计费，请稍后重试。"
)

// resolveOpenAISpeechUpstreamModel is intentionally not the text/Responses
// normalization chain. Speech follows the channel-mapped name through the
// original explicit account model mapping without inferring a model family.
func resolveOpenAISpeechUpstreamModel(account *Account, model string) string {
	if account == nil {
		return ""
	}
	return strings.TrimSpace(account.GetMappedModel(strings.TrimSpace(model)))
}

// ForwardOpenAISpeech sends one synchronous POST to an already selected
// account. It neither writes to the client nor owns retry/settlement decisions.
// A complete validated audio buffer is handed back with its memory reservation.
func (s *OpenAIGatewayService) ForwardOpenAISpeech(ctx context.Context, c *gin.Context, account *Account, body []byte, format string) (*OpenAISpeechResponse, error) {
	if s == nil || s.cfg == nil || s.cfg.RunMode != config.RunModeStandard || s.httpUpstream == nil {
		return nil, &OpenAISpeechForwardError{StatusCode: http.StatusServiceUnavailable, message: openAISpeechUnavailableMessage}
	}
	if err := ctx.Err(); err != nil {
		return nil, speechContextFailure(ctx)
	}
	if account == nil || account.Platform != PlatformOpenAI || account.Type != AccountTypeAPIKey ||
		account.IsShadow() || !account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityAudioSpeech) {
		return nil, &OpenAISpeechForwardError{StatusCode: http.StatusServiceUnavailable, Retryable: true, message: openAISpeechAccountMessage}
	}
	requested := gjson.GetBytes(body, "model")
	if requested.Type != gjson.String || strings.TrimSpace(requested.String()) == "" || openAISpeechContentType(format) == "" {
		return nil, &OpenAISpeechForwardError{StatusCode: http.StatusBadRequest, message: "Invalid speech request. 语音合成请求无效。"}
	}
	upstreamModel := resolveOpenAISpeechUpstreamModel(account, requested.String())
	if upstreamModel == "" || !utf8.ValidString(upstreamModel) || utf8.RuneCountInString(upstreamModel) > 100 {
		return nil, &OpenAISpeechForwardError{StatusCode: http.StatusBadGateway, Retryable: true, message: openAISpeechAccountMessage}
	}
	baseURL := strings.TrimSpace(account.GetCredential("base_url"))
	base, err := s.validateUpstreamBaseURL(baseURL)
	if err != nil {
		return nil, &OpenAISpeechForwardError{StatusCode: http.StatusBadGateway, Retryable: true, message: openAISpeechAccountMessage}
	}
	token, _, err := s.getRequestCredential(ctx, c, account)
	if err != nil || strings.TrimSpace(token) == "" {
		if ctx.Err() != nil {
			return nil, speechContextFailure(ctx)
		}
		return nil, &OpenAISpeechForwardError{StatusCode: http.StatusBadGateway, Retryable: true, message: openAISpeechAccountMessage}
	}

	attemptCtx, releaseAttempt := httputil.WithRequestBodyMemoryScope(ctx)
	defer releaseAttempt()
	if requested.String() != upstreamModel {
		// Preserve the unmodified original request and every upstream option.
		// Reserve the rewrite (including worst-case JSON escaping of the new
		// short model name) before materializing it.
		reserved := int64(len(body)) + 7*int64(len(upstreamModel)) + 64
		if err := httputil.ReserveRequestBodyMemory(attemptCtx, reserved); err != nil {
			return nil, &OpenAISpeechForwardError{StatusCode: http.StatusServiceUnavailable, message: openAISpeechBusyMessage}
		}
		body = ReplaceModelInBody(body, upstreamModel)
		if gjson.GetBytes(body, "model").String() != upstreamModel || int64(len(body)) > reserved {
			return nil, &OpenAISpeechForwardError{StatusCode: http.StatusBadGateway, Retryable: true, message: openAISpeechAccountMessage}
		}
		httputil.ReleaseRequestBodyMemory(attemptCtx, reserved-int64(len(body)))
	}

	target := buildOpenAIEndpointURL(base, openAISpeechEndpoint)
	attemptCtx = WithHTTPUpstreamProfile(WithHTTPUpstreamRedirectsDisabled(WithHTTPUpstreamRawResponse(attemptCtx)), HTTPUpstreamProfileOpenAI)
	req, err := http.NewRequestWithContext(attemptCtx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return nil, &OpenAISpeechForwardError{StatusCode: http.StatusBadGateway, Retryable: true, message: openAISpeechAccountMessage}
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "audio/*, application/octet-stream, application/json")
	account.ApplyHeaderOverrides(req.Context(), req.Header)
	// Fixed request framing; do not allow a transport-level replay or
	// an automatic decoder allocation outside this endpoint's audio budget.
	deleteHeaderAllForms(req.Header, "idempotency-key")
	deleteHeaderAllForms(req.Header, "x-idempotency-key")
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept-Encoding", "identity")

	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}
	SetOpsUpstreamModel(c, upstreamModel)
	SetActualOpenAIUpstreamEndpoint(c, openAISpeechEndpoint)
	started := time.Now()
	resp, err := s.httpUpstream.Do(req, proxyURL, account.ID, account.Concurrency)
	SetOpsLatencyMs(c, OpsUpstreamLatencyMsKey, time.Since(started).Milliseconds())
	if err != nil || resp == nil || resp.Body == nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		failure := speechContextFailure(ctx)
		recordOpenAISpeechFailure(c, account, 0, failure, "request_error")
		return nil, failure
	}
	defer func() { _ = resp.Body.Close() }()

	retryAfter := strings.TrimSpace(resp.Header.Get("Retry-After"))
	if !validOpenAIPassthroughRetryAfter(retryAfter, time.Now()) {
		retryAfter = ""
	}
	status := resp.StatusCode
	success := status >= http.StatusOK && status < http.StatusMultipleChoices
	// A partial response is not evidence of completed audio, and non-identity
	// encoding cannot be decoded safely within the raw speech buffer budget.
	encoding := strings.TrimSpace(resp.Header.Get("Content-Encoding"))
	if status == http.StatusPartialContent || resp.Header.Get("Content-Range") != "" ||
		resp.Uncompressed || (encoding != "" && !strings.EqualFold(encoding, "identity")) {
		failure := &OpenAISpeechForwardError{StatusCode: http.StatusBadGateway, RetryAfter: retryAfter, message: openAISpeechFormatMessage}
		recordOpenAISpeechFailure(c, account, status, failure, "http_error")
		return nil, failure
	}
	if !success && !speechExplicitRejectionStatus(status) {
		failure := &OpenAISpeechForwardError{StatusCode: speechDownstreamFailureStatus(status), RetryAfter: retryAfter, message: openAISpeechUnknownMessage}
		recordOpenAISpeechFailure(c, account, status, failure, "http_error")
		return nil, failure
	}

	// Retain the original request's memory scope alongside a response-specific
	// scope. The latter is handed to the handler only for a valid full response.
	responseCtx, releaseResponse := httputil.WithRequestBodyMemoryScope(ctx)
	responseOwned := true
	defer func() {
		if responseOwned {
			releaseResponse()
		}
	}()
	responseLimit := min(resolveUpstreamResponseReadLimit(s.cfg), int64(openAISpeechMaxResponseBytes))
	if !success {
		// Use the original bounded diagnostic read size, not the audio size,
		// when proving an ordinary rejection. Speech never logs raw errors.
		responseLimit = min(responseLimit, openAIUpstreamErrorBodyReadLimit)
	}
	data, err := httputil.ReadBoundedBodyWithMemoryBudget(responseCtx, resp.Body, resp.ContentLength, responseLimit)
	if err != nil {
		failure := speechContextFailure(ctx)
		var tooLarge *http.MaxBytesError
		if errors.Is(err, httputil.ErrRequestBodyMemoryBudget) {
			failure = &OpenAISpeechForwardError{StatusCode: http.StatusServiceUnavailable, message: openAISpeechBusyMessage}
		} else if errors.As(err, &tooLarge) {
			failure = &OpenAISpeechForwardError{StatusCode: http.StatusBadGateway, message: openAISpeechSizeMessage}
		}
		failure.RetryAfter = retryAfter
		recordOpenAISpeechFailure(c, account, status, failure, "http_error")
		return nil, failure
	}
	if resp.ContentLength >= 0 && resp.ContentLength != int64(len(data)) {
		failure := &OpenAISpeechForwardError{StatusCode: http.StatusBadGateway, RetryAfter: retryAfter, message: openAISpeechUnknownMessage}
		recordOpenAISpeechFailure(c, account, status, failure, "http_error")
		return nil, failure
	}
	if !success {
		// Account for the decoded rejection text while the raw body remains
		// in the shared buffer. Oversized/unknown failures cannot be replayed.
		if err := httputil.ReserveRequestBodyMemory(responseCtx, int64(len(data))); err != nil {
			failure := &OpenAISpeechForwardError{StatusCode: http.StatusServiceUnavailable, message: openAISpeechBusyMessage}
			recordOpenAISpeechFailure(c, account, status, failure, "http_error")
			return nil, failure
		}
		// Only a fully read, normal rejection envelope AND the existing
		// OpenAI failover predicate allow rotation. Never call the global
		// account error policy or health circuit breaker for this endpoint.
		explicit := speechExplicitRejectionEnvelope(resp.Header.Get("Content-Type"), data, status)
		retryable := explicit && ctx.Err() == nil &&
			s.shouldFailoverOpenAIUpstreamResponse(account, status, extractUpstreamErrorMessage(data), data)
		message := openAISpeechUnknownMessage
		if explicit {
			message = openAISpeechRejectedMessage
		}
		failure := &OpenAISpeechForwardError{StatusCode: speechDownstreamFailureStatus(status), RetryAfter: retryAfter, Retryable: retryable, message: message}
		recordOpenAISpeechFailure(c, account, status, failure, "http_error")
		return nil, failure
	}

	if !validOpenAISpeechAudio(format, resp.Header.Get("Content-Type"), data) {
		failure := &OpenAISpeechForwardError{StatusCode: http.StatusBadGateway, message: openAISpeechFormatMessage}
		recordOpenAISpeechFailure(c, account, status, failure, "http_error")
		return nil, failure
	}
	responseOwned = false
	return &OpenAISpeechResponse{
		Audio:       data,
		ContentType: openAISpeechContentType(format),
		Result: &OpenAIForwardResult{
			RequestID:       openAISpeechBillingRequestIDPrefix + generateRequestID(),
			UpstreamHeaders: speechUsageResponseHeaders(account, resp.Header),
			Model:           strings.TrimSpace(requested.String()),
			UpstreamModel:   upstreamModel,
			Duration:        time.Since(started),
		},
		Release: releaseResponse,
	}, nil
}

func speechContextFailure(ctx context.Context) *OpenAISpeechForwardError {
	status := http.StatusBadGateway
	if ctx != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		status = http.StatusGatewayTimeout
	}
	return &OpenAISpeechForwardError{StatusCode: status, message: openAISpeechUnknownMessage}
}

func speechDownstreamFailureStatus(status int) int {
	// Preserve the existing safe passthrough contract: an upstream
	// authorization failure is not a failure of the caller's gateway key.
	if status == http.StatusUnauthorized || status == http.StatusForbidden || status < 400 || status > 599 {
		return http.StatusBadGateway
	}
	return status
}

func recordOpenAISpeechFailure(c *gin.Context, account *Account, upstreamStatus int, failure *OpenAISpeechForwardError, kind string) {
	setOpsUpstreamError(c, upstreamStatus, failure.Error(), "")
	if account == nil {
		return
	}
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
		Platform:           account.Platform,
		AccountID:          account.ID,
		ProxyID:            opsUpstreamProxyID(account),
		ProxyName:          opsUpstreamProxyName(account),
		UpstreamStatusCode: upstreamStatus,
		Kind:               kind,
		Message:            failure.Error(),
	})
}

func speechExplicitRejectionStatus(status int) bool {
	switch status {
	case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusMethodNotAllowed, http.StatusTooManyRequests:
		return true
	default:
		return false
	}
}

// speechExplicitRejectionEnvelope intentionally accepts only ordinary
// provider error shells. Unexpected media/data/result fields or inconsistent
// status declarations cannot prove that nothing was generated.
func speechExplicitRejectionEnvelope(contentType string, body []byte, status int) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil || (mediaType != "application/json" && !strings.HasSuffix(mediaType, "+json")) ||
		!utf8.Valid(body) || !gjson.ValidBytes(body) {
		return false
	}
	root := parseRawJSONView(body)
	if !root.IsObject() {
		return false
	}
	described := false
	valid := true
	seen := make(map[string]bool, 8)
	root.ForEach(func(key, value gjson.Result) bool {
		name := key.String()
		if seen[name] {
			valid = false
			return false
		}
		seen[name] = true
		switch name {
		case "error":
			if value.IsObject() {
				var description bool
				innerValid := true
				innerSeen := make(map[string]bool, 4)
				value.ForEach(func(k, v gjson.Result) bool {
					innerName := k.String()
					if innerSeen[innerName] {
						innerValid = false
						return false
					}
					innerSeen[innerName] = true
					switch innerName {
					case "message":
						description = description || speechNonemptyJSONString(v)
						innerValid = v.Type == gjson.String
					case "type", "code":
						innerValid = speechErrorClassificationScalar(v)
					case "param":
						innerValid = speechErrorScalar(v)
					default:
						innerValid = false
					}
					return innerValid
				})
				valid = innerValid && description
				described = described || description
			} else {
				valid = speechNonemptyJSONString(value)
				described = described || valid
			}
		case "message", "detail":
			valid = speechNonemptyJSONString(value)
			described = described || valid
		case "type", "code":
			valid = speechErrorClassificationScalar(value)
		case "param", "request_id":
			valid = speechErrorScalar(value)
		case "status", "status_code", "statusCode":
			valid = value.Type == gjson.Number && value.Int() == int64(status)
			if value.Type == gjson.String {
				switch strings.ToLower(strings.TrimSpace(value.String())) {
				case "error", "failed", "denied":
					valid = true
				}
			}
		default:
			valid = false
		}
		return valid
	})
	return valid && described
}

func speechNonemptyJSONString(value gjson.Result) bool {
	return value.Type == gjson.String && strings.TrimSpace(value.String()) != ""
}

func speechErrorScalar(value gjson.Result) bool {
	return value.Type == gjson.String || value.Type == gjson.Null || value.Type == gjson.Number
}

func speechErrorClassificationScalar(value gjson.Result) bool {
	if value.Type == gjson.String {
		switch strings.ToLower(strings.TrimSpace(value.String())) {
		case "success", "ok", "completed", "response.completed", "accepted", "queued", "processing", "0", "200":
			return false
		}
	}
	if value.Type == gjson.Number && (value.Num == 0 || (value.Num >= 200 && value.Num < 300)) {
		return false
	}
	return speechErrorScalar(value)
}

// Only request identifiers are retained for existing usage attribution; no
// raw provider headers (Set-Cookie, authentication, audio URL, etc.) survive.
func speechUsageResponseHeaders(account *Account, headers http.Header) http.Header {
	result := make(http.Header, 2)
	for _, name := range []string{"x-request-id", UpstreamRequestIDHeaderName(account)} {
		lower := strings.ToLower(strings.TrimSpace(name))
		if lower == "" || lower == "set-cookie" || lower == "www-authenticate" || lower == "location" ||
			isHeaderOverrideBlockedName(lower) || strings.Contains(lower, "token") ||
			strings.Contains(lower, "secret") || strings.Contains(lower, "password") {
			continue
		}
		value := strings.TrimSpace(headers.Get(name))
		if len(value) > maxUsageUpstreamRequestIDLen {
			value = value[:maxUsageUpstreamRequestIDLen]
			for len(value) > 0 && !utf8.ValidString(value) {
				value = value[:len(value)-1]
			}
		}
		if value != "" && utf8.ValidString(value) && httpguts.ValidHeaderFieldValue(value) {
			result.Set(name, value)
		}
	}
	return result
}

func openAISpeechContentType(format string) string {
	switch format {
	case "mp3":
		return "audio/mpeg"
	case "wav":
		return "audio/wav"
	case "opus":
		return "audio/ogg"
	case "aac":
		return "audio/aac"
	case "flac":
		return "audio/flac"
	case "pcm":
		return "audio/pcm"
	default:
		return ""
	}
}

func validOpenAISpeechAudio(format, contentType string, data []byte) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil || len(data) == 0 {
		return false
	}
	switch format {
	case "mp3":
		if mediaType != "audio/mpeg" && mediaType != "audio/mp3" && mediaType != "audio/x-mp3" {
			return false
		}
		return bytes.HasPrefix(data, []byte("ID3")) ||
			(len(data) >= 2 && data[0] == 0xff && data[1]&0xe0 == 0xe0 && data[1]&0x06 == 0x02 && data[1]&0x18 != 0x08)
	case "wav":
		if mediaType != "audio/wav" && mediaType != "audio/x-wav" && mediaType != "audio/wave" && mediaType != "audio/vnd.wave" {
			return false
		}
		return len(data) >= 12 && bytes.HasPrefix(data, []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WAVE"))
	case "opus":
		if mediaType != "audio/ogg" && mediaType != "audio/opus" && mediaType != "application/ogg" {
			return false
		}
		// Ogg's first page must actually carry an Opus identification packet;
		// an Ogg Vorbis or other container is not an Opus response.
		if len(data) < 28 || !bytes.HasPrefix(data, []byte("OggS")) || data[4] != 0 || data[26] == 0 {
			return false
		}
		offset := 27 + int(data[26])
		return len(data) >= offset+8 && bytes.Equal(data[offset:offset+8], []byte("OpusHead"))
	case "aac":
		return (mediaType == "audio/aac" || mediaType == "audio/aacp") &&
			len(data) >= 7 && data[0] == 0xff && data[1]&0xf6 == 0xf0
	case "flac":
		return (mediaType == "audio/flac" || mediaType == "audio/x-flac") && bytes.HasPrefix(data, []byte("fLaC"))
	case "pcm":
		switch mediaType {
		case "audio/pcm", "audio/x-pcm", "audio/raw", "audio/l16", "application/octet-stream":
			// Raw signed 16-bit samples have no framing. Reject obvious
			// error JSON/HTML even when a provider mislabels it as binary.
			return len(data)%2 == 0 && !json.Valid(data) &&
				!strings.HasPrefix(http.DetectContentType(data), "text/html")
		}
	}
	return false
}
