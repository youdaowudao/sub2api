package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

const (
	VideoRelayReferenceArrays         = "arrays"
	VideoRelayReferenceFrames         = "frame_and_references"
	VideoRelayReferenceSingleVideoURL = "single_video_url"
	VideoRelayReferenceFitH3          = "fit_h3"
	videoRelayMaxImages               = 30
	videoRelayMaxVideos               = 10
	videoRelayMaxAudios               = 10
	videoRelayMaxMaterials            = 50
	// A single image must be strictly smaller than 30 decimal MB.
	videoRelayMaxImageBytes      = 29_999_999
	videoRelayMaxTotalImageBytes = 48 * 1024 * 1024
	videoRelayMaxInlineBytes     = 64 * 1024 * 1024
)

// VideoRelayReferenceSummary contains only bounded counts and byte lengths.
// Candidate checks need not inspect or retain actual reference material.
type VideoRelayReferenceSummary struct {
	Images, Videos, Audios         int
	FirstFrame, LastFrame          bool
	InlineCount, InlineBytes       int
	MaxImageBytes, TotalImageBytes int
	PreviousVideo                  bool `json:",omitempty"`
	MuteVoiceSet                   bool `json:",omitempty"`
}

func (s VideoRelayReferenceSummary) ImageCount() int {
	count := s.Images
	if s.FirstFrame {
		count++
	}
	if s.LastFrame {
		count++
	}
	return count
}
func (s VideoRelayReferenceSummary) TotalCount() int {
	count := s.ImageCount() + s.Videos + s.Audios
	if s.PreviousVideo {
		count++
	}
	return count
}
func (s VideoRelayReferenceSummary) HasReferenceVideo() bool { return s.Videos > 0 }
func (s VideoRelayReferenceSummary) HasMaterials() bool      { return s.TotalCount() > 0 }

func (r VideoRelayRequest) referencesSummary() (VideoRelayReferenceSummary, *VideoRelayError) {
	if r.References.HasMaterials() || r.References.MuteVoiceSet {
		return r.References, nil
	}
	return SummarizeVideoRelayReferences(r)
}

type VideoRelayReferenceLimits struct {
	MaxImages                  int      `json:"max_images"`
	MaxVideos                  int      `json:"max_videos"`
	MaxAudios                  int      `json:"max_audios"`
	MaxTotal                   int      `json:"max_total"`
	AllowFirstFrame            bool     `json:"allow_first_frame"`
	AllowLastFrame             bool     `json:"allow_last_frame"`
	AllowImageBase64           bool     `json:"allow_image_base64"`
	ImageBase64MaxBytes        int      `json:"image_base64_max_bytes"`
	Base64TotalMaxBytes        int      `json:"base64_total_max_bytes"`
	AllowAudioOnly             bool     `json:"allow_audio_only"`
	RequireImageOrVideo        bool     `json:"require_image_or_video"`
	ReferenceResolutions       []string `json:"reference_resolutions"`
	AllowFramesWithReferences  bool     `json:"allow_frames_with_references,omitempty"`
	AllowLastFrameWithoutFirst bool     `json:"allow_last_frame_without_first,omitempty"`
	CountFramesAsImages        bool     `json:"count_frames_as_images,omitempty"`
	AllowPreviousVideo         bool     `json:"allow_previous_video,omitempty"`
	AllowMuteVoice             bool     `json:"allow_mute_voice,omitempty"`
}

type videoRelayReferenceUpstreamLimits struct {
	VideoMinSeconds      *float64 `json:"video_min_seconds"`
	VideoMaxSeconds      *float64 `json:"video_max_seconds"`
	VideoTotalMaxSeconds *float64 `json:"video_total_max_seconds"`
	VideoTotalLEOutput   *bool    `json:"video_total_le_output"`
	AudioTotalMaxSeconds *float64 `json:"audio_total_max_seconds"`
}

// Account defaults and model-only formats have separate allowlists.
func validVideoRelayReferenceFormat(value any, root bool) bool {
	format, ok := value.(string)
	if !ok {
		return false
	}
	if root {
		return format == VideoRelayReferenceArrays || format == VideoRelayReferenceFrames
	}
	return format == VideoRelayReferenceArrays || format == VideoRelayReferenceFrames || format == VideoRelayReferenceSingleVideoURL || format == VideoRelayReferenceFitH3
}

func validVideoRelayEffectiveFormat(format string) bool {
	return validVideoRelayReferenceFormat(format, true) || validVideoRelayReferenceFormat(format, false)
}

var errVideoRelaySingleSourceLimits = errors.New("a single-source video model must allow exactly one video and no other materials. 单段源视频必须恰好允许一段视频且不能混用其他素材。")

func (s OpenAIVideoRelaySettings) referenceFormat() string {
	if s.ReferenceFormat == "" {
		return VideoRelayReferenceArrays
	}
	return s.ReferenceFormat
}

func (s OpenAIVideoRelaySettings) referenceLimits() VideoRelayReferenceLimits {
	if s.ReferenceLimits != nil {
		return *s.ReferenceLimits
	}
	return VideoRelayReferenceLimits{MaxImages: 1, MaxTotal: 1, ReferenceResolutions: s.Resolutions}
}

func videoRelayDecodeReferenceObject(value any, target any, nullableFields bool) error {
	payload, err := json.Marshal(value)
	if err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(payload, &fields); err != nil || fields == nil {
		return fmt.Errorf("reference settings must be an object")
	}
	var allowed []string
	if nullableFields {
		allowed = []string{"video_min_seconds", "video_max_seconds", "video_total_max_seconds", "video_total_le_output", "audio_total_max_seconds"}
	} else {
		allowed = []string{"max_images", "max_videos", "max_audios", "max_total", "allow_first_frame", "allow_last_frame", "allow_image_base64", "image_base64_max_bytes", "base64_total_max_bytes", "allow_audio_only", "require_image_or_video", "reference_resolutions", "allow_frames_with_references", "allow_last_frame_without_first", "count_frames_as_images", "allow_previous_video", "allow_mute_voice"}
	}
	for key, raw := range fields {
		if !slices.Contains(allowed, key) {
			return fmt.Errorf("unknown reference setting %q", key)
		}
		if !nullableFields && bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return fmt.Errorf("reference limit fields cannot be null")
		}
	}
	d := json.NewDecoder(bytes.NewReader(payload))
	d.DisallowUnknownFields()
	if err := d.Decode(target); err != nil {
		return fmt.Errorf("invalid reference settings: %w", err)
	}
	return nil
}

func normalizeVideoRelayReferenceLimits(value any, settings OpenAIVideoRelaySettings) (*VideoRelayReferenceLimits, error) {
	var l VideoRelayReferenceLimits
	if err := videoRelayDecodeReferenceObject(value, &l, false); err != nil {
		return nil, err
	}
	if settings.referenceFormat() == VideoRelayReferenceSingleVideoURL &&
		(l.MaxVideos != 1 || l.MaxTotal != 1 || !l.RequireImageOrVideo ||
			l.MaxImages != 0 || l.MaxAudios != 0 || l.AllowFirstFrame || l.AllowLastFrame ||
			l.AllowImageBase64 || l.AllowAudioOnly || l.ImageBase64MaxBytes != 0 || l.Base64TotalMaxBytes != 0) {
		return nil, errVideoRelaySingleSourceLimits
	}
	if settings.referenceFormat() == VideoRelayReferenceFitH3 &&
		(l.MaxImages > fitH3MaxImages || l.MaxTotal > fitH3MaxImages || l.MaxVideos != 0 || l.MaxAudios != 0 ||
			l.AllowFirstFrame || l.AllowLastFrame || l.AllowAudioOnly || l.RequireImageOrVideo ||
			l.AllowImageBase64 || l.ImageBase64MaxBytes != 0 || l.Base64TotalMaxBytes != 0) {
		return nil, errFitH3Limits
	}
	if l.MaxImages < 0 || l.MaxImages > videoRelayMaxImages ||
		l.MaxVideos < 0 || l.MaxVideos > videoRelayMaxVideos ||
		l.MaxAudios < 0 || l.MaxAudios > videoRelayMaxAudios ||
		l.MaxTotal < 0 || l.MaxTotal > videoRelayMaxMaterials {
		return nil, fmt.Errorf("reference limits exceed the supported material counts")
	}
	if settings.referenceFormat() != VideoRelayReferenceArrays &&
		(l.AllowFramesWithReferences || l.AllowLastFrameWithoutFirst || l.CountFramesAsImages || l.AllowPreviousVideo || l.AllowMuteVoice) {
		return nil, fmt.Errorf("extended material options require the arrays reference format")
	}
	if (l.AllowFramesWithReferences || l.CountFramesAsImages) && !l.AllowFirstFrame && !l.AllowLastFrame ||
		l.AllowLastFrameWithoutFirst && !l.AllowLastFrame {
		return nil, fmt.Errorf("frame options require the corresponding frame capability")
	}
	if l.AllowLastFrame && !l.AllowLastFrameWithoutFirst &&
		(!l.AllowFirstFrame || l.MaxTotal < 2 || l.CountFramesAsImages && l.MaxImages < 2) ||
		(l.AllowFirstFrame || l.AllowLastFrame) && (l.MaxTotal < 1 || l.CountFramesAsImages && l.MaxImages < 1) {
		return nil, fmt.Errorf("first and last frame capabilities require enough material slots")
	}
	if settings.referenceFormat() == VideoRelayReferenceFrames && (l.MaxVideos > 0 || l.MaxAudios > 0) {
		return nil, fmt.Errorf("reference material limits conflict with the account reference format")
	}
	visual := l.MaxImages > 0 || l.MaxVideos > 0 || l.AllowFirstFrame || l.AllowLastFrame || l.AllowPreviousVideo
	if l.RequireImageOrVideo && (!visual || l.AllowAudioOnly) {
		return nil, fmt.Errorf("a required visual reference cannot be combined with audio-only requests")
	}
	if l.AllowImageBase64 {
		if l.MaxImages == 0 && !l.AllowFirstFrame && !l.AllowLastFrame ||
			l.ImageBase64MaxBytes < 1 || l.ImageBase64MaxBytes > videoRelayMaxImageBytes ||
			l.Base64TotalMaxBytes < 1 || l.Base64TotalMaxBytes > videoRelayMaxTotalImageBytes {
			return nil, fmt.Errorf("base64 image support requires valid image byte limits")
		}
	} else if l.ImageBase64MaxBytes != 0 || l.Base64TotalMaxBytes != 0 {
		return nil, fmt.Errorf("base64 byte limits must be zero when Base64 images are disabled")
	}
	hasMaterials := visual || l.MaxAudios > 0
	if hasMaterials && (l.MaxTotal == 0 || len(l.ReferenceResolutions) == 0) {
		return nil, fmt.Errorf("reference support requires a positive total count and reference resolutions")
	}
	if len(l.ReferenceResolutions) > 0 {
		resolutions, err := NormalizeVideoRelayResolutions(l.ReferenceResolutions)
		if err != nil {
			return nil, err
		}
		for _, r := range resolutions {
			if !slices.Contains(settings.Resolutions, r) {
				return nil, fmt.Errorf("reference resolutions must be allowed output resolutions")
			}
		}
		l.ReferenceResolutions = resolutions
	} else {
		l.ReferenceResolutions = []string{}
	}
	return &l, nil
}

func normalizeVideoRelayReferenceUpstreamLimits(value any) (*videoRelayReferenceUpstreamLimits, error) {
	var l videoRelayReferenceUpstreamLimits
	if err := videoRelayDecodeReferenceObject(value, &l, true); err != nil {
		return nil, err
	}
	for _, n := range []*float64{l.VideoMinSeconds, l.VideoMaxSeconds, l.VideoTotalMaxSeconds, l.AudioTotalMaxSeconds} {
		if n != nil && *n <= 0 {
			return nil, fmt.Errorf("upstream reference durations must be positive or unknown")
		}
	}
	if l.VideoMinSeconds != nil && (l.VideoMaxSeconds != nil && *l.VideoMaxSeconds < *l.VideoMinSeconds ||
		l.VideoTotalMaxSeconds != nil && *l.VideoTotalMaxSeconds < *l.VideoMinSeconds) {
		return nil, fmt.Errorf("upstream reference duration limits are not in order")
	}
	return &l, nil
}

func videoRelayReferenceError(message string) *VideoRelayError {
	return invalidVideoRelayRequest(message + " This request was not submitted or charged. 本次未提交、未扣费。")
}
func videoRelayReferenceQuantity(kind, chinese string, actual, limit int) *VideoRelayError {
	return videoRelayReferenceError(fmt.Sprintf("At most %d %s are supported for this configuration; received %d. 此配置最多允许%d份%s，本次提供%d份。", limit, kind, actual, limit, chinese, actual))
}
func videoRelayReferenceSize(limit int) *VideoRelayError {
	return &VideoRelayError{Status: http.StatusRequestEntityTooLarge, Code: "invalid_request_error",
		Message: fmt.Sprintf("The reference images or request exceed the size limit (%d bytes); use image links. 参考图或请求体超过大小限制（%d字节），请改用图片链接。本次未提交、未扣费。", limit, limit)}
}
func videoRelayReferenceUnavailable() *VideoRelayError {
	return videoRelayReferenceError("No available specification supports these reference materials. 当前没有适用的参考素材规格，请按允许数量、格式及档位调整。")
}
func videoRelayImageFormatError() *VideoRelayError {
	return videoRelayReferenceError("Use valid HTTP or HTTPS image links, or supported Base64 images. 请提供有效图片链接，或该模型允许的Base64图片。")
}

func normalizeVideoRelayReferenceURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	// Only URL-looking strings reach the URL parser; Base64 strings may be large.
	if len(raw) < 8 || !strings.EqualFold(raw[:7], "http://") && !strings.EqualFold(raw[:8], "https://") {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return "", false
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", false
	}
	if port := u.Port(); port != "" {
		number, err := strconv.ParseUint(port, 10, 16)
		if err != nil || number == 0 {
			return "", false
		}
	}
	return u.String(), true
}

// videoRelayInlineImage validates standard padded RFC 4648 Base64 using a
// constant-space scan, including canonical trailing bits. No decoded image
// buffer, MIME guessing or network access is needed.
func videoRelayInlineImage(value string) (int, bool) {
	if len(value) >= len("data:") && strings.EqualFold(value[:len("data:")], "data:") {
		header, payload, ok := strings.Cut(value[len("data:"):], ",")
		if !ok {
			return 0, false
		}
		contentType, encoding, ok := strings.Cut(header, ";")
		if !ok || !strings.EqualFold(encoding, "base64") || len(contentType) <= len("image/") || !strings.EqualFold(contentType[:len("image/")], "image/") {
			return 0, false
		}
		// The existing wire builder writes validated inline strings directly.
		// A MIME subtype is an ASCII token, so it cannot introduce JSON quotes,
		// escaping, or queue delimiter characters.
		for _, c := range contentType[len("image/"):] {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("!#$%&'*+-.^_|~", c)) {
				return 0, false
			}
		}
		value = payload
	}

	if len(value) < 4 || len(value)%4 != 0 {
		return 0, false
	}
	base64Digit := func(c byte) int {
		switch {
		case c >= 'A' && c <= 'Z':
			return int(c - 'A')
		case c >= 'a' && c <= 'z':
			return int(c-'a') + 26
		case c >= '0' && c <= '9':
			return int(c-'0') + 52
		case c == '+':
			return 62
		case c == '/':
			return 63
		default:
			return -1
		}
	}
	padding := 0
	if value[len(value)-1] == '=' {
		padding++
		if value[len(value)-2] == '=' {
			padding++
		}
	}
	end := len(value) - padding
	for i := 0; i < end; i++ {
		if base64Digit(value[i]) < 0 {
			return 0, false
		}
	}
	last := base64Digit(value[end-1])
	if padding == 1 && last&3 != 0 || padding == 2 && last&15 != 0 {
		return 0, false
	}
	return len(value)/4*3 - padding, true
}

func checkVideoRelayImageReferences(prompt string, count int) *VideoRelayError {
	for {
		_, tail, ok := strings.Cut(prompt, "@图片")
		if !ok {
			return nil
		}
		prompt = tail
		n, digits := 0, 0
		for digits < len(prompt) && prompt[digits] >= '0' && prompt[digits] <= '9' {
			// Saturate after the actual count; arbitrarily long numbers
			// never overflow and no customer text is included in errors.
			if n <= count {
				n = n*10 + int(prompt[digits]-'0')
			}
			digits++
		}
		if digits > 0 && (n < 1 || n > count) {
			return videoRelayReferenceError(fmt.Sprintf("The prompt references an image outside the supplied image count (%d). 提示词引用的图片编号超出本次实际图片数（%d）。", count, count))
		}
		prompt = prompt[digits:]
	}
}

// SummarizeVideoRelayReferences validates the actual content again in the
// worker, outside its short grant transaction. A request summary is never
// accepted from a client.
func SummarizeVideoRelayReferences(input VideoRelayRequest) (VideoRelayReferenceSummary, *VideoRelayError) {
	return summarizeVideoRelayReferences(&input, false)
}

func summarizeVideoRelayReferences(input *VideoRelayRequest, normalize bool) (VideoRelayReferenceSummary, *VideoRelayError) {
	s := VideoRelayReferenceSummary{
		Images: len(input.Images), Videos: len(input.Videos), Audios: len(input.Audios),
		FirstFrame: input.FirstFrame != "", LastFrame: input.LastFrame != "",
		PreviousVideo: input.PreviousVideo != "", MuteVoiceSet: input.MuteVoice != nil,
	}
	if s.ImageCount() > videoRelayMaxImages {
		return s, videoRelayReferenceQuantity("images", "图片", s.ImageCount(), videoRelayMaxImages)
	}
	if s.Videos > videoRelayMaxVideos {
		return s, videoRelayReferenceQuantity("videos", "视频", s.Videos, videoRelayMaxVideos)
	}
	if s.Audios > videoRelayMaxAudios {
		return s, videoRelayReferenceQuantity("audio references", "音频", s.Audios, videoRelayMaxAudios)
	}
	if s.TotalCount() > videoRelayMaxMaterials {
		return s, videoRelayReferenceQuantity("reference materials", "参考素材", s.TotalCount(), videoRelayMaxMaterials)
	}
	checkImage := func(value *string) *VideoRelayError {
		if normalized, ok := normalizeVideoRelayReferenceURL(*value); ok {
			if normalize {
				*value = normalized
			}
			return nil
		}
		decoded, valid := videoRelayInlineImage(*value)
		if !valid {
			return videoRelayImageFormatError()
		}
		if decoded > videoRelayMaxImageBytes {
			return videoRelayReferenceSize(videoRelayMaxImageBytes)
		}
		if s.TotalImageBytes+decoded > videoRelayMaxTotalImageBytes {
			return videoRelayReferenceSize(videoRelayMaxTotalImageBytes)
		}
		if s.InlineCount > 0 {
			s.InlineBytes++
		} // one LF between adjacent inline items
		if len(*value) > videoRelayMaxInlineBytes-s.InlineBytes {
			return videoRelayReferenceSize(videoRelayMaxInlineBytes)
		}
		s.InlineCount++
		s.InlineBytes += len(*value)
		s.TotalImageBytes += decoded
		s.MaxImageBytes = max(s.MaxImageBytes, decoded)
		return nil
	}
	for i := range input.Images {
		if e := checkImage(&input.Images[i]); e != nil {
			return s, e
		}
	}
	for _, frame := range []*string{&input.FirstFrame, &input.LastFrame} {
		if *frame != "" {
			if e := checkImage(frame); e != nil {
				return s, e
			}
		}
	}
	for _, list := range [][]string{input.Videos, input.Audios} {
		for i, v := range list {
			normalized, ok := normalizeVideoRelayReferenceURL(v)
			if !ok {
				return s, videoRelayReferenceError("Reference videos and audio must be HTTP or HTTPS links. 参考视频和音频必须使用HTTP或HTTPS链接。")
			}
			if normalize {
				list[i] = normalized
			}
		}
	}
	if s.PreviousVideo {
		normalized, ok := normalizeVideoRelayReferenceURL(input.PreviousVideo)
		if !ok {
			return s, videoRelayReferenceError("The previous_video.video_url must be an HTTP or HTTPS video link. 续写视频请提供有效的HTTP或HTTPS链接。")
		}
		if normalize {
			input.PreviousVideo = normalized
		}
	}
	return s, checkVideoRelayImageReferences(input.Prompt, s.ImageCount())
}

// ValidateVideoRelayReferences is shared by candidate filtering, final route
// admission and background authorization; it uses only small validated counts.
// The catalog also checks material combinations without a customer request.
// Only the submission path has a real aspect ratio to validate.
func validateVideoRelaySubmission(s VideoRelayReferenceSummary, settings OpenAIVideoRelaySettings, resolution, aspect string) *VideoRelayError {
	if settings.referenceFormat() == VideoRelayReferenceFitH3 {
		if fitH3Orientation(aspect) == "" {
			return videoRelayReferenceError("Use 16:9 landscape or 9:16 portrait. 请填写 16:9 横屏或 9:16 竖屏。")
		}
		if s.InlineCount > 0 || s.FirstFrame || s.LastFrame || s.Videos > 0 || s.Audios > 0 {
			return videoRelayReferenceError("Use only image links or text. 仅支持文字和图片链接，请移除视频、音频、首尾帧，或将图片改为链接。")
		}
	}
	return ValidateVideoRelayReferences(s, settings, resolution)
}

func ValidateVideoRelayReferences(s VideoRelayReferenceSummary, settings OpenAIVideoRelaySettings, resolution string) *VideoRelayError {
	l := settings.referenceLimits()
	if s.Images < 0 || s.Videos < 0 || s.Audios < 0 || s.InlineCount < 0 || s.InlineBytes < 0 || s.MaxImageBytes < 0 || s.TotalImageBytes < 0 ||
		s.Images > videoRelayMaxImages || s.Videos > videoRelayMaxVideos || s.Audios > videoRelayMaxAudios || s.ImageCount() > videoRelayMaxImages ||
		s.TotalCount() > videoRelayMaxMaterials ||
		s.InlineCount > s.ImageCount() || s.MaxImageBytes > s.TotalImageBytes || s.TotalImageBytes > videoRelayMaxTotalImageBytes ||
		s.MaxImageBytes > videoRelayMaxImageBytes || s.InlineBytes > videoRelayMaxInlineBytes ||
		(s.InlineCount == 0) != (s.InlineBytes == 0) || (s.InlineCount == 0) != (s.TotalImageBytes == 0) ||
		s.InlineCount > 0 && (s.MaxImageBytes == 0 || s.TotalImageBytes > s.InlineCount*s.MaxImageBytes) {
		return videoRelayReferenceUnavailable()
	}
	images := s.Images
	if l.CountFramesAsImages {
		images = s.ImageCount()
	}
	if images > l.MaxImages {
		return videoRelayReferenceQuantity("images", "图片", images, l.MaxImages)
	}
	if s.Videos > l.MaxVideos {
		return videoRelayReferenceQuantity("videos", "视频", s.Videos, l.MaxVideos)
	}
	if s.Audios > l.MaxAudios {
		return videoRelayReferenceQuantity("audio references", "音频", s.Audios, l.MaxAudios)
	}
	if total := s.TotalCount(); total > l.MaxTotal {
		return videoRelayReferenceQuantity("reference materials", "参考素材", total, l.MaxTotal)
	}
	if s.FirstFrame && !l.AllowFirstFrame || s.LastFrame && !l.AllowLastFrame ||
		settings.referenceFormat() == VideoRelayReferenceFrames && (s.Videos > 0 || s.Audios > 0) {
		return videoRelayReferenceUnavailable()
	}
	if s.LastFrame && !s.FirstFrame && !l.AllowLastFrameWithoutFirst {
		return videoRelayReferenceError("This model requires a first frame with a last frame. 当前型号不支持单独尾帧，请同时提供首帧。")
	}
	if (s.FirstFrame || s.LastFrame) && (s.Images+s.Videos+s.Audios > 0 || s.PreviousVideo) && !l.AllowFramesWithReferences {
		return videoRelayReferenceError("This model cannot mix frames with reference materials. 当前型号不支持首尾帧与其他素材混用。")
	}
	if s.PreviousVideo && (!l.AllowPreviousVideo || settings.referenceFormat() != VideoRelayReferenceArrays) {
		return videoRelayReferenceError("This model does not support video continuation. 当前型号不支持视频续写。")
	}
	if s.MuteVoiceSet && (!l.AllowMuteVoice || settings.referenceFormat() != VideoRelayReferenceArrays) {
		return videoRelayReferenceError("This model does not support mute_voice. 当前型号不支持人物静音参数。")
	}
	if s.InlineCount > 0 && !l.AllowImageBase64 {
		return videoRelayImageFormatError()
	}
	if settings.referenceFormat() == VideoRelayReferenceSingleVideoURL {
		if s.Videos == 0 {
			return videoRelayReferenceError("This model requires one reference video URL. 此模型必须提供一段参考视频链接。")
		}
		if s.Videos != 1 || s.ImageCount() > 0 || s.Audios > 0 {
			return videoRelayReferenceUnavailable()
		}
	}
	hasVisual := s.ImageCount()+s.Videos > 0 || s.PreviousVideo
	if l.RequireImageOrVideo && !hasVisual {
		return videoRelayReferenceError("Provide at least one image or video. 请至少提供一张图或一段视频。")
	}
	if s.Audios > 0 && !hasVisual && !l.AllowAudioOnly {
		return videoRelayReferenceError("Audio-only reference requests are not supported. 此模型不支持仅使用参考音频。")
	}
	if s.HasMaterials() && !slices.Contains(l.ReferenceResolutions, resolution) {
		return videoRelayReferenceError("Reference materials are not supported at this resolution. 此分辨率不支持参考素材，请调整档位。")
	}
	if s.MaxImageBytes > l.ImageBase64MaxBytes && s.InlineCount > 0 {
		return videoRelayReferenceSize(l.ImageBase64MaxBytes)
	}
	if s.TotalImageBytes > l.Base64TotalMaxBytes && s.InlineCount > 0 {
		return videoRelayReferenceSize(l.Base64TotalMaxBytes)
	}
	return nil
}

// The comparison uses only conditions for which a locally valid request
// exists, not an assumed or fabricated multimedia combination.
func videoRelayReferenceConditionPossible(settings OpenAIVideoRelaySettings, resolution string, withVideo bool) bool {
	l := settings.referenceLimits()
	if withVideo {
		return ValidateVideoRelayReferences(VideoRelayReferenceSummary{Videos: 1}, settings, resolution) == nil
	}
	if !l.RequireImageOrVideo {
		return true
	}
	return ValidateVideoRelayReferences(VideoRelayReferenceSummary{Images: 1}, settings, resolution) == nil ||
		ValidateVideoRelayReferences(VideoRelayReferenceSummary{FirstFrame: true}, settings, resolution) == nil ||
		ValidateVideoRelayReferences(VideoRelayReferenceSummary{LastFrame: true}, settings, resolution) == nil ||
		ValidateVideoRelayReferences(VideoRelayReferenceSummary{PreviousVideo: true}, settings, resolution) == nil
}
