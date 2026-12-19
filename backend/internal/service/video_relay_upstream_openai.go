package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const videoRelayCollectionPath = "/v1/videos"

type VideoRelayError struct {
	Status         int
	Code           string
	Message        string
	UpstreamStatus int
	ContentRange   string
	BillingDetail  *VideoRelayReservationQuote
}

func (e *VideoRelayError) Error() string { return e.Message }

func invalidVideoRelayRequest(message string) *VideoRelayError {
	return &VideoRelayError{Status: http.StatusBadRequest, Code: "invalid_request_error", Message: message}
}

type VideoRelayRequest struct {
	Model         string
	Prompt        string
	Seconds       int
	Resolution    string
	AspectRatio   string
	Images        []string
	Videos        []string
	Audios        []string
	FirstFrame    string
	LastFrame     string
	PreviousVideo string
	MuteVoice     *bool
	References    VideoRelayReferenceSummary
}

func (r VideoRelayRequest) ModerationBody() []byte {
	body, _ := json.Marshal(struct {
		Prompt string `json:"prompt"`
	}{r.Prompt})
	return body
}

func ParseVideoRelayRequest(contentType string, body []byte) (VideoRelayRequest, *VideoRelayError) {
	var result VideoRelayRequest
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType != "application/json" {
		return result, &VideoRelayError{Status: http.StatusUnsupportedMediaType, Code: "invalid_request_error", Message: "Send the video request as application/json. 请用 JSON 格式提交视频请求。"}
	}
	if len(body) > videoRelayMaxInlineBytes {
		return result, videoRelayReferenceSize(videoRelayMaxInlineBytes)
	}
	in, err := decodeVideoRelayObjectFields(body, validateVideoRelayRequestField)
	if err != nil {
		var failure *VideoRelayError
		if errors.As(err, &failure) {
			return result, failure
		}
		return result, invalidVideoRelayRequest("Send one JSON object containing the video settings. 请求体必须是一个 JSON 对象。")
	}
	result.Model = videoRelayString(in["model"])
	promptErr := json.Unmarshal(in["prompt"], &result.Prompt)
	if promptErr != nil || result.Model == "" || utf8.RuneCountInString(result.Model) > 100 || strings.TrimSpace(result.Prompt) == "" {
		return result, invalidVideoRelayRequest("Provide a prompt and a model name of at most 100 characters. 请填写提示词和模型名，模型名最多 100 个字符。")
	}
	for field, value := range in {
		switch field {
		case "model", "prompt", "images", "input_reference", "videos", "audios", "first_frame", "last_frame":
		case "previous_video":
			fields, err := decodeVideoRelayObjectFields(value, func(key string) error {
				if key != "video_url" {
					return errors.New("unknown previous_video field")
				}
				return nil
			})
			if err != nil || json.Unmarshal(fields["video_url"], &result.PreviousVideo) != nil || strings.TrimSpace(result.PreviousVideo) == "" {
				return result, videoRelayReferenceError("Provide previous_video as an object containing video_url. 续写参数 previous_video 必须包含视频链接 video_url。")
			}
		case "mute_voice":
			raw := string(bytes.TrimSpace(value))
			if raw != "true" && raw != "false" {
				return result, invalidVideoRelayRequest("mute_voice must be a boolean. 人物静音参数必须为 true 或 false。")
			}
			mute := raw == "true"
			result.MuteVoice = &mute
		case "seconds":
			result.Seconds = videoRelayPositiveSeconds(value)
			if result.Seconds == 0 {
				return result, invalidVideoRelayRequest("Provide seconds as a positive whole number. 秒数必须是正整数。")
			}
		case "resolution":
			resolution, ok := NormalizeVideoRelayResolution(videoRelayString(value))
			if !ok {
				return result, invalidVideoRelayRequest("Use a resolution such as 720p or 1080p. 分辨率格式有误，请填写 720p、1080p 这样的档位。")
			}
			result.Resolution = resolution
		case "aspect_ratio":
			ratio := videoRelayString(value)
			width, height, ok := strings.Cut(ratio, ":")
			if !ok || !videoRelayPositiveDigits(width) || !videoRelayPositiveDigits(height) {
				return result, invalidVideoRelayRequest("Provide aspect_ratio as two positive whole numbers separated by a colon. 画面比例请写成 16:9 这样的格式。")
			}
			result.AspectRatio = ratio
		case "n":
			if string(bytes.TrimSpace(value)) != "1" {
				return result, invalidVideoRelayRequest("Only one video can be submitted per request. 每次请求只能生成一条视频。")
			}
		default:
			return result, invalidVideoRelayRequest(unsupportedVideoRelayFieldMessage(field))
		}
	}

	if failure := readVideoRelayReferenceFields(in, &result); failure != nil {
		return VideoRelayRequest{}, failure
	}
	summary, failure := summarizeVideoRelayReferences(&result, true)
	if failure != nil {
		return VideoRelayRequest{}, failure
	}
	result.References = summary
	return result, nil
}

// The public request has a fixed field set. Reject unknown keys before
// retaining their RawMessage or growing the object, independently of the
// original generic decoder used for bounded upstream replies.
func validateVideoRelayRequestField(field string) error {
	switch field {
	case "model", "prompt", "seconds", "resolution", "aspect_ratio", "n", "images", "input_reference", "videos", "audios", "first_frame", "last_frame", "previous_video", "mute_voice":
		return nil
	default:
		return invalidVideoRelayRequest(unsupportedVideoRelayFieldMessage(field))
	}
}

func unsupportedVideoRelayFieldMessage(field string) string {
	if len(field) > 0 && len(field) <= 64 {
		safe := true
		for _, c := range field {
			if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.' {
				continue
			}
			safe = false
			break
		}
		if safe {
			return fmt.Sprintf("The video endpoint does not support the field %q. 视频接口不支持字段「%s」。", field, field)
		}
	}
	return "The request contains a field that the video endpoint does not support. 请求里有视频接口不支持的字段。"
}

func readVideoRelayReferenceFields(in map[string]json.RawMessage, result *VideoRelayRequest) *VideoRelayError {
	_, hasImages := in["images"]
	reference, hasReference := in["input_reference"]
	if hasImages && hasReference {
		return videoRelayReferenceError("Use either images or input_reference, not both. images与input_reference不能同时使用。")
	}

	for _, entry := range []struct {
		key, kind, chinese string
		limit              int
		list               *[]string
	}{
		{"images", "images", "图片", videoRelayMaxImages, &result.Images},
		{"videos", "videos", "视频", videoRelayMaxVideos, &result.Videos},
		{"audios", "audio references", "音频", videoRelayMaxAudios, &result.Audios},
	} {
		raw, present := in[entry.key]
		if !present {
			continue
		}
		values, failed := readVideoRelayReferenceArray(raw, entry.kind, entry.chinese, entry.limit, entry.key == "images")
		if failed != nil {
			return failed
		}
		*entry.list = values
	}
	if hasReference {
		var value string
		if json.Unmarshal(reference, &value) != nil || value == "" {
			return videoRelayImageFormatError()
		}
		result.Images = []string{value}
	}
	for _, entry := range []struct {
		key   string
		value *string
	}{{"first_frame", &result.FirstFrame}, {"last_frame", &result.LastFrame}} {
		if raw, present := in[entry.key]; present {
			if json.Unmarshal(raw, entry.value) != nil || *entry.value == "" {
				return videoRelayImageFormatError()
			}
		}
	}
	return nil
}

// Decode bounded arrays incrementally instead of allowing json.Unmarshal to
// grow a []string for every entry before the global count limit is checked.
// A pathological array of short strings could otherwise outgrow the shared
// parse reservation even though its source JSON fits the wire limit.
func readVideoRelayReferenceArray(raw json.RawMessage, kind, chinese string, limit int, images bool) ([]string, *VideoRelayError) {
	formatError := func() *VideoRelayError {
		if images {
			return videoRelayImageFormatError()
		}
		return videoRelayReferenceError("Reference videos and audio must be HTTP or HTTPS links. 参考视频和音频必须使用HTTP或HTTPS链接。")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('[') {
		return nil, formatError()
	}
	result := make([]string, 0, limit)
	for decoder.More() {
		if len(result) == limit {
			// We intentionally do not allocate or decode the rest. Only
			// the lower bound is known; do not report it as an exact count.
			return nil, videoRelayReferenceError(fmt.Sprintf("At most %d %s are supported for this configuration; received at least %d. 此配置最多允许%d份%s，本次至少提供%d份。", limit, kind, limit+1, limit, chinese, limit+1))
		}
		var value string
		if decoder.Decode(&value) != nil || value == "" {
			return nil, formatError()
		}
		result = append(result, value)
	}
	end, err := decoder.Token()
	if err != nil || end != json.Delim(']') || images && len(result) == 0 {
		return nil, formatError()
	}
	if _, err = decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, formatError()
	}
	return result, nil
}

func videoRelayPositiveDigits(s string) bool {
	hasNonZero := false
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
		hasNonZero = hasNonZero || s[i] != '0'
	}
	return hasNonZero
}

func videoRelayPositiveSeconds(value json.RawMessage) int {
	s := string(bytes.TrimSpace(value))
	if strings.HasPrefix(s, "\"") {
		var text string
		if err := json.Unmarshal(value, &text); err != nil {
			return 0
		}
		s = text
	}
	if !videoRelayPositiveDigits(s) {
		return 0
	}
	n, err := strconv.ParseInt(s, 10, 32)
	if err != nil {
		return 0
	}
	return int(n)
}

func videoRelayString(value json.RawMessage) string {
	var s string
	if err := json.Unmarshal(value, &s); err != nil {
		return ""
	}
	return strings.TrimSpace(s)
}

func decodeVideoRelayObject(body []byte) (map[string]json.RawMessage, error) {
	return decodeVideoRelayObjectFields(body, nil)
}
func decodeVideoRelayObjectFields(body []byte, validate func(string) error) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	first, err := decoder.Token()
	if err != nil || first != json.Delim('{') {
		return nil, errors.New("expected one JSON object")
	}
	object := make(map[string]json.RawMessage)
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		key, ok := token.(string)
		if !ok {
			return nil, errors.New("invalid JSON field")
		}
		if _, duplicate := object[key]; duplicate {
			return nil, errors.New("duplicate JSON field")
		}
		if validate != nil {
			if err := validate(key); err != nil {
				return nil, err
			}
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		object[key] = value
	}
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing data after JSON object")
	}
	return object, nil
}

type videoRelayRoute struct {
	account     *Account
	collection  *url.URL
	logURL      string
	bearer      string
	proxyURL    string
	site        string
	credential  string
	fingerprint string
}

func (s *OpenAIGatewayService) videoRelayRouteConfig(account *Account) (*url.URL, string, error) {
	if account == nil || account.Platform != PlatformOpenAI || account.Type != AccountTypeAPIKey {
		return nil, "", errors.New("video route is unavailable")
	}
	base := strings.TrimSpace(account.GetCredential("base_url"))
	// The public validator checks the host and scheme. Video routing preserves
	// the validated configuration's escaped path for both sending and lookup.
	if _, err := s.validateUpstreamBaseURL(base); err != nil {
		return nil, "", err
	}
	collection, err := canonicalVideoRelayCollectionURL(base)
	if err != nil {
		return nil, "", err
	}
	rawBearer := account.GetOpenAIProtocolAPIKey()
	bearer := strings.TrimSpace(rawBearer)
	if bearer == "" || strings.ContainsAny(rawBearer, "\r\n") {
		return nil, "", errors.New("video route credential is unavailable")
	}
	return collection, bearer, nil
}

func (s *OpenAIGatewayService) videoRelayRoute(account *Account) (*videoRelayRoute, error) {
	collection, bearer, err := s.videoRelayRouteConfig(account)
	if err != nil {
		return nil, err
	}
	site, credential, fingerprint := videoRelayRouteFingerprints(account, collection, bearer)
	route := &videoRelayRoute{
		account: account, collection: collection, bearer: bearer,
		logURL: strings.TrimSuffix(collection.String(), videoRelayCollectionPath) + "/api/log/token",
		site:   site, credential: credential, fingerprint: fingerprint,
	}
	if account.ProxyID != nil && account.Proxy != nil {
		route.proxyURL = account.Proxy.URL()
	}
	return route, nil
}

func videoRelayRouteFingerprints(account *Account, collection *url.URL, bearer string) (string, string, string) {
	headers := make(http.Header)
	// Bind persisted tasks to configuration, never to a particular user's
	// expanded identity. Keep the original wire casing and ordering so fixed
	// header configurations retain their existing fingerprints.
	for name, value := range account.GetHeaderOverrides() {
		headers[resolveWireCasing(name)] = []string{value}
	}
	deleteHeaderAllForms(headers, "idempotency-key")
	deleteHeaderAllForms(headers, "x-idempotency-key")
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	sort.Strings(names)
	site, credential := videoRelayFingerprint(collection.String()), videoRelayFingerprint(bearer)
	routeParts := []string{site, credential}
	for _, name := range names {
		routeParts = append(routeParts, strings.ToLower(name), strconv.Itoa(len(headers[name])))
		routeParts = append(routeParts, headers[name]...)
	}
	return site, credential, videoRelayFingerprint(routeParts...)
}

func canonicalVideoRelayCollectionURL(base string) (*url.URL, error) {
	u, err := url.Parse(base)
	if err != nil || u == nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" ||
		u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("invalid video base URL")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if port == "443" && u.Scheme == "https" || port == "80" && u.Scheme == "http" {
		port = ""
	}
	if port != "" {
		u.Host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	} else {
		u.Host = host
	}
	basePath := strings.TrimRight(canonicalVideoRelayEscapedPath(u.EscapedPath()), "/")
	suffix := videoRelayCollectionPath
	if strings.HasSuffix(basePath, "/v1") {
		suffix = "/videos"
	}
	u.RawPath = basePath + suffix
	u.Path, err = url.PathUnescape(u.RawPath)
	if err != nil {
		return nil, err
	}
	return u, nil
}

func canonicalVideoRelayEscapedPath(path string) string {
	if !strings.Contains(path, "%") {
		return path
	}
	var normalized strings.Builder
	normalized.Grow(len(path))
	for i := 0; i < len(path); i++ {
		if path[i] != '%' {
			_ = normalized.WriteByte(path[i])
			continue
		}
		// EscapedPath supplies valid escapes. Decode unreserved bytes while
		// keeping reserved bytes (such as an encoded slash) in the path segment.
		escaped := path[i+1 : i+3]
		value, _ := strconv.ParseUint(escaped, 16, 8)
		b := byte(value)
		if b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' ||
			b >= '0' && b <= '9' || b == '-' || b == '.' || b == '_' || b == '~' {
			_ = normalized.WriteByte(b)
		} else {
			_ = normalized.WriteByte('%')
			_, _ = normalized.WriteString(strings.ToUpper(escaped))
		}
		i += 2
	}
	return normalized.String()
}

func videoRelayFingerprint(parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		var length [8]byte
		binary.BigEndian.PutUint64(length[:], uint64(len(part)))
		_, _ = h.Write(length[:])
		_, _ = io.WriteString(h, part)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (r *videoRelayRoute) matches(task *VideoRelayTask) bool {
	return task.SiteFingerprint == r.site && task.CredentialFingerprint == r.credential &&
		task.RouteFingerprint == r.fingerprint
}

func (r *videoRelayRoute) request(ctx context.Context, method, target string, body io.Reader) (*http.Request, error) {
	ctx = WithHTTPUpstreamProfile(ctx, HTTPUpstreamProfileOpenAI)
	req, err := http.NewRequestWithContext(WithHTTPUpstreamRedirectsDisabled(ctx), method, target, body)
	if err != nil {
		return nil, err
	}
	r.account.ApplyHeaderOverrides(req.Context(), req.Header)
	deleteHeaderAllForms(req.Header, "idempotency-key")
	deleteHeaderAllForms(req.Header, "x-idempotency-key")
	req.Header.Set("Authorization", "Bearer "+r.bearer)
	req.Header.Set("Accept", "application/json")
	videoRelayForgetReportedHeaders(req.Context(), r.account.ID, "idempotency-key", "x-idempotency-key", "accept")
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
		req.GetBody = nil
	}
	return req, nil
}

// These overrides were removed or replaced by the existing video protocol
// rules. They must not be presented as values actually sent to the upstream.
func videoRelayForgetReportedHeaders(ctx context.Context, accountID int64, names ...string) {
	scope := headerOverrideScopeFromContext(ctx)
	if scope == nil {
		return
	}
	scope.mu.Lock()
	defer scope.mu.Unlock()
	for _, name := range names {
		delete(scope.reported[accountID], name)
	}
}

// BuildVideoRelaySubmitBody accepts an already validated request. Inline
// standard Base64 has no JSON escaping characters; write it directly into
// one pre-sized buffer, leaving no large pooled JSON encoder allocation.
func BuildVideoRelaySubmitBody(input VideoRelayRequest, task *VideoRelayTask, format string) ([]byte, error) {
	if task == nil {
		return nil, errors.New("missing video task")
	}
	if format != VideoRelayReferenceArrays && (input.PreviousVideo != "" || input.MuteVoice != nil) {
		return nil, errors.New("invalid video submission options for reference format")
	}
	if format == VideoRelayReferenceFitH3 {
		return buildFitH3SubmitBody(input, task)
	}
	type previousVideo struct {
		VideoURL string `json:"video_url"`
	}
	var previous *previousVideo
	if input.PreviousVideo != "" {
		url, valid := normalizeVideoRelayReferenceURL(input.PreviousVideo)
		if !valid {
			return nil, errors.New("invalid previous video URL")
		}
		previous = &previousVideo{VideoURL: url}
	}
	head, err := json.Marshal(struct {
		Model         string         `json:"model"`
		Prompt        string         `json:"prompt"`
		Seconds       string         `json:"seconds"`
		Resolution    string         `json:"resolution"`
		AspectRatio   string         `json:"aspect_ratio,omitempty"`
		PreviousVideo *previousVideo `json:"previous_video,omitempty"`
		MuteVoice     *bool          `json:"mute_voice,omitempty"`
	}{task.UpstreamModel, input.Prompt, strconv.Itoa(task.Seconds), task.Resolution, input.AspectRatio, previous, input.MuteVoice})
	if err != nil {
		return nil, err
	}
	type field struct {
		name   string
		values []string
		array  bool
	}
	fields := make([]field, 0, 3)
	switch format {
	case VideoRelayReferenceArrays:
		fields = append(fields, field{"images", input.Images, true}, field{"videos", input.Videos, true}, field{"audios", input.Audios, true})
	case VideoRelayReferenceFrames:
		if len(input.Videos) > 0 || len(input.Audios) > 0 || input.LastFrame != "" && input.FirstFrame == "" || input.FirstFrame != "" && len(input.Images) > 0 {
			return nil, errors.New("invalid video reference format")
		}
		fields = append(fields, field{"reference_images", input.Images, true})
	case VideoRelayReferenceSingleVideoURL:
		if len(input.Videos) != 1 || len(input.Images) != 0 || len(input.Audios) != 0 || input.FirstFrame != "" || input.LastFrame != "" {
			return nil, errors.New("invalid video reference format")
		}
		fields = append(fields, field{"video_url", input.Videos, false})
	default:
		return nil, errors.New("unknown video reference format")
	}
	if input.FirstFrame != "" {
		fields = append(fields, field{"image", []string{input.FirstFrame}, false})
	}
	if input.LastFrame != "" {
		fields = append(fields, field{"last_frame", []string{input.LastFrame}, false})
	}
	// Encode the small URL fields normally (preserving legacy JSON escaping).
	// For validated inline strings only the quotes are added, not a copy of
	// the value. The worker validates the complete contents before building.
	type encodedField struct {
		field
		escaped [][]byte
	}
	encoded := make([]encodedField, 0, len(fields))
	size := len(head)
	for _, f := range fields {
		if len(f.values) == 0 {
			continue
		}
		e := encodedField{field: f, escaped: make([][]byte, len(f.values))}
		size += len(f.name) + 4 // comma, key quotes, colon
		if f.array {
			size += 2 + len(f.values) - 1
		}
		for i, v := range f.values {
			if _, ok := normalizeVideoRelayReferenceURL(v); ok {
				raw, err := json.Marshal(v)
				if err != nil {
					return nil, err
				}
				e.escaped[i] = raw
				size += len(raw)
			} else {
				// Only images may be inline. All image callers validate
				// values previously, but keep arbitrary text safely encoded.
				if f.name == "videos" || f.name == "audios" || f.name == "video_url" {
					return nil, errors.New("invalid media URL")
				}
				// Production passes the validated parser/worker summary.
				// Only direct callers without it need an extra scan.
				if input.References.InlineCount == 0 {
					if _, ok := videoRelayInlineImage(v); !ok {
						return nil, errors.New("invalid inline image")
					}
				}
				size += len(v) + 2
			}
		}
		encoded = append(encoded, e)
	}
	body := make([]byte, 0, size)
	body = append(body, head[:len(head)-1]...)
	for _, e := range encoded {
		body = append(body, ',', '"')
		body = append(body, e.name...)
		body = append(body, '"', ':')
		if e.array {
			body = append(body, '[')
		}
		for i, v := range e.values {
			if i > 0 {
				body = append(body, ',')
			}
			if e.escaped[i] != nil {
				body = append(body, e.escaped[i]...)
			} else {
				body = append(body, '"')
				body = append(body, v...)
				body = append(body, '"')
			}
		}
		if e.array {
			body = append(body, ']')
		}
	}
	body = append(body, '}')
	return body, nil
}

func (r *videoRelayRoute) submitPreparedRequest(ctx context.Context, payload []byte) (*http.Request, error) {
	return r.request(ctx, http.MethodPost, r.collection.String(), bytes.NewReader(payload))
}

func (r *videoRelayRoute) taskRequest(ctx context.Context, upstreamID string, download bool) (*http.Request, error) {
	if !ValidVideoRelayUpstreamTaskID(upstreamID) {
		return nil, errors.New("invalid video task path")
	}
	target := r.collection.String() + "/" + upstreamID
	if download {
		target += "/content"
	}
	req, err := r.request(ctx, http.MethodGet, target, nil)
	if err == nil && download {
		// Download replaces this header with the caller's validated range.
		videoRelayForgetReportedHeaders(req.Context(), r.account.ID, "range")
	}
	return req, err
}

var errVideoRelayBodyTooLarge = errors.New("upstream video response is too large")

func readVideoRelayBody(body io.Reader, maxBytes int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, errVideoRelayBodyTooLarge
	}
	return data, nil
}

type videoRelayReply struct {
	Observation         *videoRelayResponseObservation
	FailureDetail       string
	TaskID              string
	Status              string
	Progress            int
	StatusIDObservation *VideoRelayStatusIDObservation
}

func parseVideoRelayReply(body []byte, expectedID string) (videoRelayReply, error) {
	return parseVideoRelayReplyWithIdentity(body, expectedID, false)
}

// Only used after a successful status GET on the original task's matched
// account and route. A response can never establish the original identifier.
func parseVideoRelayStatusReply(body []byte, expectedID, mode string) (videoRelayReply, error) {
	if !ValidVideoRelayUpstreamTaskID(expectedID) {
		return videoRelayReply{}, errors.New("invalid original video task identity")
	}
	return parseVideoRelayReplyWithIdentity(body, expectedID, mode == VideoRelayStatusIdentityPathBound)
}

func parseVideoRelayReplyWithIdentity(body []byte, expectedID string, pathBound bool) (videoRelayReply, error) {
	var result videoRelayReply
	object, err := decodeVideoRelayObject(body)
	if err != nil {
		return result, err
	}
	if raw, exists := object["success"]; exists {
		var success bool
		if err := json.Unmarshal(raw, &success); err != nil || !success {
			return result, errors.New("provider returned an unsuccessful video response")
		}
	}
	if hasVideoRelayErrorEnvelope(object) {
		return result, errors.New("provider returned a video error envelope")
	}
	var reportedStatus string
	if raw, exists := object["status"]; exists {
		var status *string
		if err := json.Unmarshal(raw, &status); err != nil || status == nil {
			return result, errors.New("invalid upstream video status")
		}
		reportedStatus = strings.ToLower(strings.TrimSpace(*status))
	}
	failed := reportedStatus == "failed" || reportedStatus == "failure" || reportedStatus == "cancelled" || reportedStatus == "canceled"
	if value := object["error"]; value != nil && !bytes.Equal(bytes.TrimSpace(value), []byte("null")) && !failed {
		return result, errors.New("provider returned a video error object")
	}
	result.TaskID = expectedID
	var observation VideoRelayStatusIDObservation
	for _, name := range []string{"id", "task_id"} {
		if value, exists := object[name]; exists {
			var id string
			if json.Unmarshal(value, &id) != nil || !ValidVideoRelayUpstreamTaskID(id) ||
				!pathBound && result.TaskID != "" && result.TaskID != id {
				return videoRelayReply{}, errors.New("upstream task identity does not match")
			}
			if pathBound {
				if id != expectedID {
					if name == "id" {
						observation.ID = id
					} else {
						observation.TaskID = id
					}
				}
			} else {
				result.TaskID = id
			}
		}
	}
	var progress int
	_ = json.Unmarshal(object["progress"], &progress)
	result.Progress = min(100, max(0, progress))
	switch reportedStatus {
	case "completed", "succeeded", "success":
		delivery := videoRelayString(object["delivery_status"])
		if raw := object["delivery_status"]; raw != nil && string(raw) != "null" {
			var v string
			if json.Unmarshal(raw, &v) != nil {
				return videoRelayReply{}, errors.New("invalid video delivery state")
			}
		}
		switch strings.ToLower(delivery) {
		case "", "ready", "local_ready":
			result.Status = VideoRelayStatusCompleted
		default:
			result.Status = VideoRelayStatusInProgress
		}
	case "failed", "failure", "cancelled", "canceled":
		result.Status = VideoRelayStatusFailed
		result.FailureDetail = classifyVideoRelayFailureObject(object)
	case "queued", "pending", "submitted":
		result.Status = VideoRelayStatusQueued
	case "in_progress", "processing", "running":
		result.Status = VideoRelayStatusInProgress
	}
	if result.Status != "" && (observation.ID != "" || observation.TaskID != "") {
		result.StatusIDObservation = &observation
	}
	return result, nil
}

func explicitVideoRelayRejection(status int, savedRequestID string, body []byte) bool {
	if status < 400 || status >= 500 || status == 408 || status == 409 || status == 425 ||
		status == 499 || savedRequestID == "" {
		return false
	}
	object, err := decodeVideoRelayObject(body)
	if err != nil || videoRelayHasTaskField(object) {
		return false
	}
	if raw := bytes.TrimSpace(object["data"]); len(raw) > 0 && raw[0] == '{' {
		data, dataErr := decodeVideoRelayObject(raw)
		if dataErr != nil || videoRelayHasTaskField(data) {
			return false
		}
	}
	if nested, err := decodeVideoRelayObject(object["error"]); err == nil {
		for _, field := range []string{"code", "message", "type"} {
			if videoRelayString(nested[field]) != "" {
				return true
			}
		}
	}
	return hasVideoRelayErrorEnvelope(object)
}

func hasVideoRelayErrorEnvelope(object map[string]json.RawMessage) bool {
	return videoRelayString(object["code"]) != "" && videoRelayString(object["message"]) != "" &&
		bytes.Equal(bytes.TrimSpace(object["data"]), []byte("null"))
}

func videoRelayHasTaskField(object map[string]json.RawMessage) bool {
	return object["id"] != nil || object["task_id"] != nil
}

// Both charge readers use the existing envelope, coverage bound and object
// decoder. The administrator path additionally validates optional coverage
// metadata and all record identities; ordinary lookup keeps its old semantics.
func decodeVideoRelayChargeItems(body []byte, strict bool) ([]json.RawMessage, videoRelayChargeCoverage, error) {
	envelope, err := decodeVideoRelayObject(body)
	var items []json.RawMessage
	var coverage videoRelayChargeCoverage
	if err != nil || !bytes.Equal(bytes.TrimSpace(envelope["success"]), []byte("true")) ||
		json.Unmarshal(envelope["data"], &items) != nil || items == nil {
		return nil, coverage, errors.New("upstream video billing records are unavailable")
	}
	coverage.Count = len(items)
	var hasMore bool
	var total int
	if raw := envelope["has_more"]; raw != nil {
		if json.Unmarshal(raw, &hasMore) != nil || strict && bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return nil, coverage, errors.New("invalid upstream billing record coverage")
		}
		if strict {
			coverage.HasMore = &hasMore
		}
	}
	if raw := envelope["total"]; raw != nil {
		if json.Unmarshal(raw, &total) != nil || strict && (bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || total != len(items)) {
			return nil, coverage, errors.New("invalid upstream billing record coverage")
		}
		if strict {
			coverage.Total = &total
		}
	}
	if len(items) >= 1000 || hasMore || total > len(items) {
		return nil, coverage, errors.New("upstream video billing records are incomplete")
	}
	return items, coverage, nil
}

func decodeVideoRelayChargeItem(item json.RawMessage) (map[string]json.RawMessage, int, error) {
	log, err := decodeVideoRelayObject(item)
	var recordType *int
	if err != nil || json.Unmarshal(log["type"], &recordType) != nil || recordType == nil {
		return nil, 0, errors.New("invalid upstream billing record")
	}
	return log, *recordType, nil
}

func parseVideoRelayChargeIdentity(log map[string]json.RawMessage, strict bool) (VideoRelayChargeRecord, error) {
	var record VideoRelayChargeRecord
	if raw := log["request_id"]; raw != nil && json.Unmarshal(raw, &record.RequestID) != nil {
		return record, errors.New("invalid upstream billing record request ID")
	}
	if raw := log["model_name"]; raw != nil && json.Unmarshal(raw, &record.Model) != nil {
		return record, errors.New("invalid upstream billing record model")
	}
	other := log["other"]
	if quoted := videoRelayString(other); quoted != "" {
		other = json.RawMessage(quoted)
	}
	if details, err := decodeVideoRelayObject(other); err == nil {
		taskErr := json.Unmarshal(details["task_id"], &record.TaskID)
		pathErr := json.Unmarshal(details["request_path"], &record.Path)
		if strict && (details["task_id"] != nil && taskErr != nil || details["request_path"] != nil && pathErr != nil) {
			return record, errors.New("invalid upstream billing record identity")
		}
	} else if strict {
		raw := bytes.TrimSpace(other)
		if len(raw) != 0 && !bytes.Equal(raw, []byte("null")) && !bytes.Equal(raw, []byte(`""`)) {
			return record, errors.New("invalid upstream billing record details")
		}
	}
	if strict && (record.RequestID != "" && !validVideoRelayChargeRequestID(record.RequestID) ||
		record.TaskID != "" && !ValidVideoRelayUpstreamTaskID(record.TaskID)) {
		return record, errors.New("invalid upstream billing record identifier")
	}
	return record, nil
}

func parseVideoRelayChargeLogs(body []byte) ([]VideoRelayChargeRecord, error) {
	items, _, err := decodeVideoRelayChargeItems(body, false)
	if err != nil {
		return nil, err
	}
	records := make([]VideoRelayChargeRecord, 0, len(items))
	for _, item := range items {
		log, recordType, err := decodeVideoRelayChargeItem(item)
		if err != nil {
			return nil, err
		}
		if recordType != 2 {
			continue
		}
		// Preserve an unparseable consumption entry so the repository can reject
		// an unnumbered match while still checking an unrelated exact request ID.
		record, err := parseVideoRelayChargeIdentity(log, false)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, nil
}

func parseVideoRelayChargeObservations(body []byte) ([]videoRelayChargeObservation, videoRelayChargeCoverage, error) {
	var empty videoRelayChargeCoverage
	if !utf8.Valid(body) {
		return nil, empty, errors.New("invalid upstream billing record encoding")
	}
	items, coverage, err := decodeVideoRelayChargeItems(body, true)
	if err != nil {
		return nil, coverage, err
	}
	rows := make([]videoRelayChargeObservation, 0, len(items))
	for _, item := range items {
		log, kind, err := decodeVideoRelayChargeItem(item)
		if err != nil {
			return nil, coverage, err
		}
		record, err := parseVideoRelayChargeIdentity(log, true)
		if err != nil {
			return nil, coverage, err
		}
		row := videoRelayChargeObservation{VideoRelayChargeRecord: record, kind: kind}
		if kind == 2 {
			quota, err := strconv.ParseInt(string(bytes.TrimSpace(log["quota"])), 10, 64)
			row.quota, row.validQuota = quota, err == nil && quota >= 0
			if ts, err := strconv.ParseInt(string(bytes.TrimSpace(log["created_at"])), 10, 64); err == nil && ts > 0 {
				row.recordTime = ts
			}
		}
		rows = append(rows, row)
	}
	return rows, coverage, nil
}

func (r *videoRelayRoute) queryChargeLogBody(ctx context.Context, upstream HTTPUpstream) ([]byte, error) {
	body, _, err := r.queryChargeLogWithVersion(ctx, upstream)
	return body, err
}
func (r *videoRelayRoute) queryChargeLogWithVersion(ctx context.Context, upstream HTTPUpstream) ([]byte, string, error) {
	req, err := r.request(ctx, http.MethodGet, r.logURL, nil)
	if err != nil {
		return nil, "", err
	}
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	}
	resp, err := upstream.Do(req, r.proxyURL, r.account.ID, r.account.Concurrency)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("upstream video billing log returned HTTP %d", resp.StatusCode)
	}
	version := ""
	if values := resp.Header.Values("X-New-Api-Version"); len(values) == 1 {
		version = values[0]
	}
	body, err := readVideoRelayBody(resp.Body, 8*1024*1024)
	return body, version, err
}

func (r *videoRelayRoute) queryCharges(ctx context.Context, upstream HTTPUpstream) ([]VideoRelayChargeRecord, error) {
	body, err := r.queryChargeLogBody(ctx, upstream)
	if err != nil {
		return nil, err
	}
	return parseVideoRelayChargeLogs(body)
}

func (r *videoRelayRoute) queryChargeObservations(ctx context.Context, upstream HTTPUpstream) ([]videoRelayChargeObservation, videoRelayChargeCoverage, string) {
	body, err := r.queryChargeLogBody(ctx, upstream)
	if err != nil {
		reason := "read_failed"
		if errors.Is(err, errVideoRelayBodyTooLarge) {
			reason = "incomplete"
		}
		return nil, videoRelayChargeCoverage{}, reason
	}
	rows, coverage, err := parseVideoRelayChargeObservations(body)
	if err != nil {
		return nil, coverage, "incomplete"
	}
	return rows, coverage, ""
}

// The status endpoint is public configuration, not a user-scoped request.
// Do not apply route overrides or attach the provider key.
func (r *videoRelayRoute) queryChargeRatio(ctx context.Context, upstream HTTPUpstream) (string, string) {
	value, display, _ := r.queryChargeRatioWithSubmission(ctx, upstream, false)
	return value, display
}
func (r *videoRelayRoute) queryChargeRatioWithSubmission(ctx context.Context, upstream HTTPUpstream, strictDeadline bool) (string, string, bool) {
	target := strings.TrimSuffix(r.collection.String(), videoRelayCollectionPath) + "/api/status"
	ctx = WithHTTPUpstreamProfile(ctx, HTTPUpstreamProfileOpenAI)
	req, err := http.NewRequestWithContext(WithHTTPUpstreamRedirectsDisabled(ctx), http.MethodGet, target, nil)
	if err != nil || strictDeadline && ctx.Err() != nil {
		return "", "", false
	}
	req.Header.Set("Accept", "application/json")
	resp, err := upstream.Do(req, r.proxyURL, r.account.ID, r.account.Concurrency)
	if err != nil {
		return "", "", true
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", true
	}
	body, err := readVideoRelayBody(resp.Body, videoRelayResponseLimit)
	if err != nil {
		return "", "", true
	}
	if strictDeadline && ctx.Err() != nil {
		return "", "", true
	}
	ratio, display := parseVideoRelayChargeRatio(body)
	if strictDeadline && ctx.Err() != nil {
		return "", "", true
	}
	return ratio, display, true
}

func parseVideoRelayChargeRatio(body []byte) (string, string) {
	object, err := decodeVideoRelayObject(body)
	if err != nil || !bytes.Equal(bytes.TrimSpace(object["success"]), []byte("true")) {
		return "", ""
	}
	data, err := decodeVideoRelayObject(object["data"])
	if err != nil {
		return "", ""
	}
	ratio, err := strconv.ParseInt(string(bytes.TrimSpace(data["quota_per_unit"])), 10, 64)
	if err != nil || ratio <= 0 {
		return "", ""
	}
	var displayType string
	if json.Unmarshal(data["quota_display_type"], &displayType) != nil || len(displayType) > 32 {
		displayType = ""
	}
	for _, c := range displayType {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' {
			continue
		}
		displayType = ""
		break
	}
	return strconv.FormatInt(ratio, 10), displayType
}
