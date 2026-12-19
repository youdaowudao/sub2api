package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
)

const videoRelayPayloadLimit = 64 * 1024
const videoRelayNoIPRules = "no-ip-rules-v1"

type videoRelayQueuePayload struct {
	Prompt      string                     `json:"prompt"`
	AspectRatio string                     `json:"aspect_ratio,omitempty"`
	Images      []string                   `json:"images,omitempty"`
	IPPolicy    string                     `json:"ip_policy"`
	Format      string                     `json:"-"`
	Summary     VideoRelayReferenceSummary `json:"-"`
	manifest    *videoRelayManifestRequest `json:"-"`
}

type videoRelayIPPolicyKey struct{}

// VideoRelayIPPolicy hashes policy only, never the actual source address or key.
func VideoRelayIPPolicy(key *APIKey, cfg *config.Config, settings config.ForwardedClientIPSettings) string {
	if key == nil {
		return ""
	}
	if len(key.IPWhitelist) == 0 && len(key.IPBlacklist) == 0 {
		return videoRelayNoIPRules
	}
	if cfg == nil {
		return ""
	}
	// Encode lists separately, so ordering and list boundaries cannot collide.
	raw, err := json.Marshal(struct {
		White, Black []string
		Trust        bool
		Headers      []string
		Proxies      []string
		Configured   bool
	}{append([]string{}, key.IPWhitelist...), append([]string{}, key.IPBlacklist...), settings.TrustForwardedIP,
		append([]string{}, settings.Headers...), videoRelayTrustedProxyPolicy(cfg.Server), cfg.Server.TrustedProxiesConfigured})
	if err != nil {
		return ""
	}
	return videoRelayFingerprint("ip-policy-v1", string(raw))
}

// Match the server's effective startup policy: an unconfigured or invalid
// list disables the Gin proxy chain. Store neither the original IP nor headers.
func videoRelayTrustedProxyPolicy(server config.ServerConfig) []string {
	proxies := []string{}
	if !server.TrustedProxiesConfigured {
		return proxies
	}
	for _, value := range server.TrustedProxies {
		if ip := net.ParseIP(value); ip != nil {
			if v4 := ip.To4(); v4 != nil {
				proxies = append(proxies, v4.String()+"/32")
			} else {
				proxies = append(proxies, ip.String()+"/128")
			}
			continue
		}
		_, network, err := net.ParseCIDR(value)
		if err != nil {
			return []string{}
		}
		proxies = append(proxies, network.String())
	}
	return proxies
}

func WithVideoRelayIPPolicy(ctx context.Context, policy string) context.Context {
	return context.WithValue(ctx, videoRelayIPPolicyKey{}, policy)
}

type videoRelayAdmissionKey struct{}
type videoRelayAdmission struct {
	payload     []byte
	manifest    videoRelayQueuePayload
	inline      string
	concurrency int
	release     func()
}

type videoRelayManifestMaterial struct {
	URL      string `json:"url,omitempty"`
	Position int    `json:"inline_position,omitempty"`
	Bytes    int    `json:"bytes,omitempty"`
}
type videoRelayManifestRequest struct {
	Prompt        string                       `json:"prompt"`
	AspectRatio   string                       `json:"aspect_ratio,omitempty"`
	Images        []videoRelayManifestMaterial `json:"images,omitempty"`
	Videos        []string                     `json:"videos,omitempty"`
	Audios        []string                     `json:"audios,omitempty"`
	FirstFrame    *videoRelayManifestMaterial  `json:"first_frame,omitempty"`
	LastFrame     *videoRelayManifestMaterial  `json:"last_frame,omitempty"`
	PreviousVideo string                       `json:"previous_video,omitempty"`
	MuteVoice     *bool                        `json:"mute_voice,omitempty"`
	Summary       VideoRelayReferenceSummary   `json:"summary"`
}
type videoRelayManifestV2 struct {
	Version         int                       `json:"format"`
	ReferenceFormat string                    `json:"reference_format"`
	Request         videoRelayManifestRequest `json:"request"`
	Policy          string                    `json:"policy"`
}

var errInvalidVideoRelayManifest = errors.New("invalid queued video manifest")

func (p videoRelayQueuePayload) encode(format string) ([]byte, *VideoRelayError) {
	var raw []byte
	var err error
	if format == VideoRelayReferenceArrays && p.Summary.Images <= 1 && p.Summary.InlineCount == 0 &&
		p.Summary.Videos == 0 && p.Summary.Audios == 0 && !p.Summary.FirstFrame && !p.Summary.LastFrame && !p.Summary.PreviousVideo && !p.Summary.MuteVoiceSet {
		raw, err = json.Marshal(p)
	} else {
		raw, err = json.Marshal(videoRelayManifestV2{Version: 2, ReferenceFormat: format, Request: *p.manifest, Policy: p.IPPolicy})
	}
	if err != nil || len(raw) > videoRelayPayloadLimit {
		return nil, videoRelayManifestSizeError()
	}
	return raw, nil
}

func videoRelayManifestSizeError() *VideoRelayError {
	return &VideoRelayError{Status: http.StatusRequestEntityTooLarge, Code: "invalid_request_error", Message: "Video submission text and links exceed 64 KiB. 视频提交的文本和链接超过64KiB，请缩短后重试。本次未提交、未扣费。"}
}
func VideoRelayBufferBusyError() *VideoRelayError {
	return &VideoRelayError{Status: http.StatusServiceUnavailable, Code: "upstream_error", Message: httputil.VideoRelayBodyBusyMessage}
}

// Build a small, format-independent manifest and one contiguous encoded inline
// representation. Only the selected candidate decides the accepted wire format.
func PrepareVideoRelayAdmission(ctx context.Context, key *APIKey, input VideoRelayRequest, limit int, release func()) (context.Context, *VideoRelayError) {
	if key == nil {
		return ctx, videoRelayBillingUnavailable()
	}
	if strings.TrimSpace(input.Prompt) == "" {
		return ctx, invalidVideoRelayRequest("Provide a prompt. 请填写提示词。")
	}
	policy := videoRelayNoIPRules
	if len(key.IPWhitelist) != 0 || len(key.IPBlacklist) != 0 {
		policy, _ = ctx.Value(videoRelayIPPolicyKey{}).(string)
		if policy == "" {
			return ctx, videoRelayBillingUnavailable()
		}
	}
	summary, referenceError := input.referencesSummary()
	if referenceError != nil {
		return ctx, referenceError
	}
	if summary.InlineBytes < 0 || summary.InlineBytes > 64<<20 {
		return ctx, videoRelayManifestSizeError()
	}
	// Limit unencoded small data before constructing any manifest. The retained
	// template text and the serialized manifest are distinct representations.
	size := len(input.Prompt) + len(input.AspectRatio) + len(input.PreviousVideo)
	for _, values := range [][]string{input.Images, input.Videos, input.Audios, {input.FirstFrame, input.LastFrame}} {
		for _, value := range values {
			if _, ok := normalizeVideoRelayReferenceURL(value); ok {
				size += len(value)
			}
		}
	}
	if size > videoRelayPayloadLimit {
		return ctx, videoRelayManifestSizeError()
	}
	if err := httputil.ReserveRequestBodyMemory(ctx, int64(summary.InlineBytes)+int64(size)+videoRelayPayloadLimit); err != nil {
		return ctx, VideoRelayBufferBusyError()
	}
	var inline strings.Builder
	inline.Grow(summary.InlineBytes)
	position := 0
	material := func(value string) videoRelayManifestMaterial {
		if normalized, ok := normalizeVideoRelayReferenceURL(value); ok {
			return videoRelayManifestMaterial{URL: normalized}
		}
		position++
		if position > 1 {
			_ = inline.WriteByte('\n')
		}
		_, _ = inline.WriteString(value)
		return videoRelayManifestMaterial{Position: position, Bytes: len(value)}
	}
	m := videoRelayManifestRequest{Prompt: input.Prompt, AspectRatio: input.AspectRatio, Videos: input.Videos, Audios: input.Audios, PreviousVideo: input.PreviousVideo, MuteVoice: input.MuteVoice, Summary: summary}
	p := videoRelayQueuePayload{Prompt: input.Prompt, AspectRatio: input.AspectRatio, IPPolicy: policy, Summary: summary, manifest: &m}
	for _, image := range input.Images {
		item := material(image)
		m.Images = append(m.Images, item)
		if item.URL != "" {
			p.Images = append(p.Images, item.URL)
		}
	}
	if input.FirstFrame != "" {
		item := material(input.FirstFrame)
		m.FirstFrame = &item
	}
	if input.LastFrame != "" {
		item := material(input.LastFrame)
		m.LastFrame = &item
	}
	if inline.Len() != summary.InlineBytes || position != summary.InlineCount {
		return ctx, invalidVideoRelayRequest("Invalid reference image. 参考图格式有误。本次未提交、未扣费。")
	}
	raw, failure := p.encode(VideoRelayReferenceArrays)
	if failure != nil {
		return ctx, failure
	}
	return context.WithValue(ctx, videoRelayAdmissionKey{}, videoRelayAdmission{payload: raw, manifest: p, inline: inline.String(), concurrency: limit, release: release}), nil
}

func decodeVideoRelayQueuePayload(raw []byte, inlineLength int64) (videoRelayQueuePayload, error) {
	var p videoRelayQueuePayload
	if len(raw) == 0 || len(raw) > videoRelayPayloadLimit || inlineLength < 0 || inlineLength > 64<<20 {
		return p, errInvalidVideoRelayManifest
	}
	object, err := decodeVideoRelayObject(raw)
	if err != nil {
		return p, errInvalidVideoRelayManifest
	}
	if _, conflict := requestmodel.ConflictingField("application/json", raw); conflict {
		return p, errInvalidVideoRelayManifest
	}
	if object["format"] == nil {
		for field := range object {
			switch field {
			case "prompt", "aspect_ratio", "images", "ip_policy":
			default:
				return p, errInvalidVideoRelayManifest
			}
		}
		if inlineLength != 0 || strictVideoRelayManifestDecode(raw, &p) != nil || p.Prompt == "" || p.IPPolicy == "" || len(p.Images) > 1 {
			return p, errInvalidVideoRelayManifest
		}
		p.Format = VideoRelayReferenceArrays
		input := VideoRelayRequest{AspectRatio: p.AspectRatio, Images: p.Images}
		summary, failure := SummarizeVideoRelayReferences(input)
		if failure != nil || summary.InlineCount != 0 {
			return p, errInvalidVideoRelayManifest
		}
		p.Summary = summary
		return p, nil
	}
	var v videoRelayManifestV2
	if strictVideoRelayManifestDecode(raw, &v) != nil || v.Version != 2 || v.Request.Prompt == "" || v.Policy == "" ||
		!validVideoRelayEffectiveFormat(v.ReferenceFormat) ||
		int64(v.Request.Summary.InlineBytes) != inlineLength {
		return p, errInvalidVideoRelayManifest
	}
	if !validVideoRelayManifestSummary(v.Request, inlineLength) {
		return p, errInvalidVideoRelayManifest
	}
	p = videoRelayQueuePayload{Prompt: v.Request.Prompt, AspectRatio: v.Request.AspectRatio, IPPolicy: v.Policy, Format: v.ReferenceFormat, Summary: v.Request.Summary, manifest: &v.Request}
	return p, nil
}
func strictVideoRelayManifestDecode(raw []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errInvalidVideoRelayManifest
	}
	return nil
}
func validVideoRelayManifestSummary(m videoRelayManifestRequest, inlineLength int64) bool {
	s := m.Summary
	if s.Images != len(m.Images) || s.Videos != len(m.Videos) || s.Audios != len(m.Audios) || s.FirstFrame != (m.FirstFrame != nil) || s.LastFrame != (m.LastFrame != nil) ||
		s.PreviousVideo != (m.PreviousVideo != "") || s.MuteVoiceSet != (m.MuteVoice != nil) ||
		s.ImageCount() > videoRelayMaxImages || s.Videos > videoRelayMaxVideos || s.Audios > videoRelayMaxAudios || s.TotalCount() > videoRelayMaxMaterials ||
		s.InlineCount < 0 || s.InlineCount > s.ImageCount() || s.InlineBytes < 0 || s.MaxImageBytes < 0 || s.MaxImageBytes > 29999999 || s.TotalImageBytes < s.MaxImageBytes || s.TotalImageBytes > 48<<20 {
		return false
	}
	if m.PreviousVideo != "" {
		if _, ok := normalizeVideoRelayReferenceURL(m.PreviousVideo); !ok {
			return false
		}
	}
	count, total := 0, 0
	check := func(item videoRelayManifestMaterial) bool {
		if item.URL != "" {
			_, ok := normalizeVideoRelayReferenceURL(item.URL)
			return ok && item.Bytes == 0 && item.Position == 0
		}
		count++
		if item.Position != count || item.Bytes <= 0 || item.Bytes > 64<<20-total {
			return false
		}
		total += item.Bytes
		return true
	}
	for _, item := range m.Images {
		if !check(item) {
			return false
		}
	}
	for _, item := range []*videoRelayManifestMaterial{m.FirstFrame, m.LastFrame} {
		if item != nil && !check(*item) {
			return false
		}
	}
	for _, list := range [][]string{m.Videos, m.Audios} {
		for _, url := range list {
			if _, ok := normalizeVideoRelayReferenceURL(url); !ok {
				return false
			}
		}
	}
	if count > 0 {
		total += count - 1
	}
	return count == s.InlineCount && total == s.InlineBytes && int64(total) == inlineLength
}

func (p videoRelayQueuePayload) request(inline string) (VideoRelayRequest, error) {
	input := VideoRelayRequest{Prompt: p.Prompt, AspectRatio: p.AspectRatio, Images: p.Images}
	if p.manifest != nil {
		if len(inline) != p.Summary.InlineBytes {
			return VideoRelayRequest{}, errInvalidVideoRelayManifest
		}
		var values []string
		if inline != "" {
			if p.Summary.InlineCount < 1 || p.Summary.InlineCount > 30 {
				return VideoRelayRequest{}, errInvalidVideoRelayManifest
			}
			values = strings.SplitN(inline, "\n", p.Summary.InlineCount+1)
		}
		if len(values) != p.Summary.InlineCount {
			return VideoRelayRequest{}, errInvalidVideoRelayManifest
		}
		next := 0
		item := func(m videoRelayManifestMaterial) (string, error) {
			if m.URL != "" && m.Position == 0 && m.Bytes == 0 {
				return m.URL, nil
			}
			if m.URL != "" || m.Position != next+1 || next >= len(values) || len(values[next]) != m.Bytes {
				return "", errInvalidVideoRelayManifest
			}
			value := values[next]
			next++
			// Inline positions must not masquerade as URL entries; the full
			// summary scan below revalidates encoding and decoded byte counts.
			if strings.HasPrefix(value, "http://") || strings.HasPrefix(value, "https://") {
				return "", errInvalidVideoRelayManifest
			}
			return value, nil
		}
		var err error
		input.Images = nil
		for _, m := range p.manifest.Images {
			value, e := item(m)
			if e != nil {
				return VideoRelayRequest{}, e
			}
			input.Images = append(input.Images, value)
		}
		input.Videos = p.manifest.Videos
		input.Audios = p.manifest.Audios
		input.PreviousVideo = p.manifest.PreviousVideo
		input.MuteVoice = p.manifest.MuteVoice
		if p.manifest.FirstFrame != nil {
			input.FirstFrame, err = item(*p.manifest.FirstFrame)
			if err != nil {
				return VideoRelayRequest{}, err
			}
		}
		if p.manifest.LastFrame != nil {
			input.LastFrame, err = item(*p.manifest.LastFrame)
			if err != nil {
				return VideoRelayRequest{}, err
			}
		}
		if next != len(values) {
			return VideoRelayRequest{}, errInvalidVideoRelayManifest
		}
	}
	verification := input
	// Historical v1 admitted before image-index validation; do not apply the
	// newly introduced prompt rule retroactively to already accepted orders.
	if p.manifest == nil {
		verification.Prompt = ""
	}
	summary, failure := SummarizeVideoRelayReferences(verification)
	if failure != nil || summary != p.Summary {
		return VideoRelayRequest{}, errInvalidVideoRelayManifest
	}
	input.References = summary
	return input, nil
}

func videoRelayBindOnly(ctx context.Context, capability OpenAIEndpointCapability) bool {
	state, _ := ctx.Value(videoRelayChannelModelKey{}).(videoRelayChannelModel)
	return state.bindOnly && capability == OpenAIEndpointCapabilityVideos
}

func (s *OpenAIGatewayService) newVideoRelayBinding(ctx context.Context, groupID *int64, account *Account, requestedModel string) (*AccountSelectionResult, error) {
	fresh, err := s.hydrateSelectedAccount(ctx, groupID, account, requestedModel)
	if err != nil {
		return nil, err
	}
	return &AccountSelectionResult{Account: fresh, videoRelayBound: true}, nil
}

func videoRelayUncertainAcceptance(taskID string) *VideoRelayError {
	return &VideoRelayError{Status: http.StatusServiceUnavailable, Code: "billing_error", Message: "The acceptance result is uncertain. Check the video status using this task ID before submitting again: " + taskID + ". 受理结果不确定，请先用此本站任务号查询状态，不要重复提交：" + taskID + "。"}
}

func videoRelayQueueIdentity(route *videoRelayRoute) string {
	return route.site + ":" + route.credential
}

func WithVideoRelayAdmissionRelease(ctx context.Context, release func()) context.Context {
	admission, _ := ctx.Value(videoRelayAdmissionKey{}).(videoRelayAdmission)
	admission.release = release
	return context.WithValue(ctx, videoRelayAdmissionKey{}, admission)
}
