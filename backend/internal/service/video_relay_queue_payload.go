package service

import (
	"context"
	"encoding/json"
	"net"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

const videoRelayPayloadLimit = 64 * 1024
const videoRelayNoIPRules = "no-ip-rules-v1"

type videoRelayQueuePayload struct {
	Prompt      string   `json:"prompt"`
	AspectRatio string   `json:"aspect_ratio,omitempty"`
	Images      []string `json:"images,omitempty"`
	IPPolicy    string   `json:"ip_policy"`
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
	concurrency int
	release     func()
}

// PrepareVideoRelayAdmission encodes the very same normalized request that is
// passed to the existing content audit. The body is never re-encoded on intake.
func PrepareVideoRelayAdmission(ctx context.Context, key *APIKey, input VideoRelayRequest, limit int, release func()) (context.Context, *VideoRelayError) {
	if key == nil {
		return ctx, videoRelayBillingUnavailable()
	}
	if input.Prompt == "" {
		return ctx, invalidVideoRelayRequest("Provide a prompt. 请填写提示词。")
	}
	policy := videoRelayNoIPRules
	if len(key.IPWhitelist) != 0 || len(key.IPBlacklist) != 0 {
		policy, _ = ctx.Value(videoRelayIPPolicyKey{}).(string)
		if policy == "" {
			return ctx, videoRelayBillingUnavailable()
		}
	}
	tooLarge := &VideoRelayError{Status: http.StatusRequestEntityTooLarge, Code: "invalid_request_error", Message: "Video submission data exceeds the 64 KiB limit. Shorten the text or reference link and try again. 视频提交数据超过 64 KiB，请缩短提示词或参考链接后重试。本次未提交、未扣费。"}
	if len(input.Images) > 1 {
		return ctx, invalidVideoRelayRequest("Provide at most one reference image. 最多提供一张参考图。")
	}
	if len(input.Prompt) > videoRelayPayloadLimit || len(input.AspectRatio) > videoRelayPayloadLimit {
		return ctx, tooLarge
	}
	size := len(input.Prompt) + len(input.AspectRatio)
	for _, img := range input.Images {
		if len(img) > videoRelayPayloadLimit {
			return ctx, tooLarge
		}
		size += len(img)
	}
	if size > videoRelayPayloadLimit {
		return ctx, tooLarge
	}
	raw, err := json.Marshal(videoRelayQueuePayload{Prompt: input.Prompt, AspectRatio: input.AspectRatio, Images: input.Images, IPPolicy: policy})
	if err != nil || len(raw) > videoRelayPayloadLimit {
		return ctx, tooLarge
	}
	return context.WithValue(ctx, videoRelayAdmissionKey{}, videoRelayAdmission{payload: raw, concurrency: limit, release: release}), nil
}

func videoRelayBindOnly(ctx context.Context, capability OpenAIEndpointCapability) bool {
	state, _ := ctx.Value(videoRelayChannelModelKey{}).(videoRelayChannelModel)
	return state.bindOnly && capability == OpenAIEndpointCapabilityVideos
}

func (s *OpenAIGatewayService) newVideoRelayBinding(ctx context.Context, account *Account) (*AccountSelectionResult, error) {
	fresh, err := s.hydrateSelectedAccount(ctx, account)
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
