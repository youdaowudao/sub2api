package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/tidwall/gjson"
)

const (
	GeminiImageCapabilitiesHeader       = "X-Image-Capabilities"
	AccountExtraGeminiImageCapabilities = "gemini_image_capabilities"
	GeminiImageCapabilityErrorCode      = "image_capability_unavailable"
)

var (
	ErrGeminiImageCapabilityUnavailable = fmt.Errorf("%w: requested Gemini image capabilities unavailable", ErrNoAvailableAccounts)
	geminiImageCapabilityID             = regexp.MustCompile("^[a-z0-9_]+$")
	geminiImageCapabilitySize           = regexp.MustCompile("^[0-9]+(\\.[0-9]+)?k$")
)

// GeminiImageCapabilities carries only facts from this native request. The
// model is the prepared ForwardNative input, before the account's mapping.
type GeminiImageCapabilities struct {
	model         string
	required      []string
	bodyAsksImage bool
	independent   bool
}

func (r *GeminiImageCapabilities) Independent() bool {
	return r != nil && r.independent
}

func (r *GeminiImageCapabilities) UnavailableMessage() string {
	return fmt.Sprintf("No image request was sent. No available Gemini account satisfies the requested image capabilities (%s). Please contact the administrator or try again later.", strings.Join(r.required, ", "))
}

func geminiCapabilityField(root gjson.Result, camel, snake string) gjson.Result {
	if value := root.Get(camel); value.Exists() {
		return value
	}
	return root.Get(snake)
}

// ParseGeminiImageCapabilities accepts declarations and infers only positive
// structural facts. Unknown or malformed body fields remain upstream input.
func ParseGeminiImageCapabilities(headers []string, body []byte, model string, inputModels ...string) (*GeminiImageCapabilities, error) {
	required := make(map[string]struct{})
	for _, value := range headers {
		for _, item := range strings.Split(value, ",") {
			id := strings.TrimSpace(item)
			if id == "" {
				continue
			}
			if !geminiImageCapabilityID.MatchString(id) {
				return nil, errors.New("Invalid X-Image-Capabilities: use lowercase letters, digits and underscores, separated by commas")
			}
			required[id] = struct{}{}
		}
	}
	r := &GeminiImageCapabilities{model: model}
	root := parseRawJSONView(body)
	if root.IsObject() && gjson.ValidBytes(body) {
		config := geminiCapabilityField(root, "generationConfig", "generation_config")
		imageConfig := geminiCapabilityField(config, "imageConfig", "image_config")
		r.bodyAsksImage = geminiGenerationConfigAsksForImage(root.Get("generationConfig")) ||
			geminiGenerationConfigAsksForImage(root.Get("generation_config"))
		images, mask, uncertain, history, signature := geminiCapabilityInputs(root)
		r.independent = !history && !signature
		imageIntent := r.bodyAsksImage || imageConfig.IsObject() || mask || len(required) != 0 ||
			isGeminiImageOutputModel(model) || slices.ContainsFunc(inputModels, isGeminiImageOutputModel)
		if imageIntent {
			task := strings.ToUpper(strings.TrimSpace(imageConfig.Get("task").String()))
			size := strings.ToLower(strings.TrimSpace(geminiCapabilityField(imageConfig, "imageSize", "image_size").String()))
			addTier := func(prefix string) {
				if geminiImageCapabilitySize.MatchString(size) {
					required[prefix+strings.ReplaceAll(size, ".", "_")] = struct{}{}
				}
			}
			switch {
			case task == "UPSCALE":
				required["upscale"] = struct{}{}
				addTier("upscale_")
			case task == "SVG_LAYERING":
				if images > 0 {
					required["svg_from_image"] = struct{}{}
				} else if !uncertain {
					required["svg_from_text"] = struct{}{}
				}
			case task != "":
				// An unknown operation retains its original protocol semantics.
			case mask:
				required["mask_edit"] = struct{}{}
				addTier("mask_")
			default:
				addTier("output_")
				if images >= 2 {
					required["multi_reference"] = struct{}{}
				}
				if strings.EqualFold(strings.TrimSpace(imageConfig.Get("background").String()), "TRANSPARENT") {
					if images > 0 {
						required["transparent_edit"] = struct{}{}
					} else if !uncertain {
						required["transparent_generate"] = struct{}{}
					}
				}
			}
		}
	}
	for id := range required {
		r.required = append(r.required, id)
	}
	slices.Sort(r.required)
	return r, nil
}

// geminiCapabilityInputs reads current user references, not historical model
// outputs. Presence of an unrecognized attachment is insufficient to infer
// a text-only operation.
func geminiCapabilityInputs(root gjson.Result) (images int, mask, uncertain, history, signature bool) {
	historicalAttachment := false
	currentAttachment := false
	root.Get("contents").ForEach(func(_, content gjson.Result) bool {
		role := strings.ToLower(strings.TrimSpace(content.Get("role").String()))
		if role == "model" {
			history = true
			historicalAttachment = historicalAttachment || currentAttachment
			images, mask, currentAttachment = 0, false, false
		}
		content.Get("parts").ForEach(func(_, part gjson.Result) bool {
			if sig := geminiCapabilityField(part, "thoughtSignature", "thought_signature"); sig.Exists() && sig.String() != "" {
				signature = true
			}
			attachment := geminiCapabilityField(part, "inlineData", "inline_data").Exists() ||
				geminiCapabilityField(part, "fileData", "file_data").Exists()
			if role == "model" {
				historicalAttachment = historicalAttachment || attachment
				return true
			}
			if attachment {
				currentAttachment = true
			}
			if role == "" || role == "user" {
				metadata := geminiCapabilityField(part, "imageMetadata", "image_metadata")
				if strings.EqualFold(geminiCapabilityField(metadata, "referenceType", "reference_type").String(), "MASK") {
					mask = true
				}
				if geminiPartIsImage(part) {
					images++
				}
			}
			return true
		})
		return true
	})
	// A model turn with known image history, or an explicit cache reference,
	// can carry image inputs not present in the current user parts.
	uncertain = currentAttachment || historicalAttachment
	for _, path := range []string{"cachedContent", "cached_content", "generateContentRequest.cachedContent", "generateContentRequest.cached_content"} {
		if value := root.Get(path); value.Exists() && value.String() != "" {
			uncertain = true
		}
	}
	return
}

// validateGeminiImageCapabilitiesExtra validates only the newly supplied key.
func validateGeminiImageCapabilitiesExtra(extra map[string]any) error {
	raw, present := extra[AccountExtraGeminiImageCapabilities]
	if !present {
		return nil
	}
	models, ok := raw.(map[string]any)
	if !ok {
		return infraerrors.BadRequest("INVALID_GEMINI_IMAGE_CAPABILITIES", "Image capabilities must be a model-to-capabilities object")
	}
	for model, value := range models {
		capabilities, ok := value.(map[string]any)
		if !ok || strings.TrimSpace(model) == "" {
			return infraerrors.BadRequest("INVALID_GEMINI_IMAGE_CAPABILITIES", "Each image capability configuration must have an actual upstream model and capability object")
		}
		for id, value := range capabilities {
			if _, ok := value.(bool); !ok || !geminiImageCapabilityID.MatchString(id) {
				return infraerrors.BadRequest("INVALID_GEMINI_IMAGE_CAPABILITIES", "Image capability IDs must use lowercase letters, digits and underscores, and values must be boolean")
			}
		}
	}
	return nil
}

type geminiImageCapabilityContextKey struct{}
type geminiImageCapabilitySelectionKey struct{}
type geminiImageCapabilitySelection struct{ rejected bool }

func WithGeminiImageCapabilities(ctx context.Context, r *GeminiImageCapabilities) context.Context {
	if r == nil || len(r.required) == 0 {
		return ctx
	}
	return context.WithValue(ctx, geminiImageCapabilityContextKey{}, r)
}

func geminiImageCapabilitiesFromContext(ctx context.Context) *GeminiImageCapabilities {
	if ctx == nil {
		return nil
	}
	r, _ := ctx.Value(geminiImageCapabilityContextKey{}).(*GeminiImageCapabilities)
	return r
}

func geminiNativeMappedModel(account *Account, original string) string {
	if account.Type == AccountTypeAPIKey || account.Type == AccountTypeServiceAccount {
		return account.GetMappedModel(original)
	}
	return original
}

func geminiImageCapabilityModelAllowed(ctx context.Context, account *Account, model string) bool {
	r := geminiImageCapabilitiesFromContext(ctx)
	if r == nil || account == nil || account.Platform != PlatformGemini {
		return true
	}
	// AI Studio and Vertex URL builders trim the model path. Code Assist
	// sends its model as a JSON field instead, preserving the original name.
	if account.Type != AccountTypeOAuth || strings.TrimSpace(account.GetCredential("project_id")) == "" {
		model = strings.TrimSpace(model)
	}
	models, _ := account.Extra[AccountExtraGeminiImageCapabilities].(map[string]any)
	capabilities, _ := models[model].(map[string]any)
	for _, id := range r.required {
		if allowed, ok := capabilities[id].(bool); ok && !allowed {
			return false
		}
	}
	return true
}

// The selector and post-slot check use the prepared transfer model, even when
// the legacy composite selector resolved a different model for its old gates.
// When the old text fallback is genuinely active, any compatible available
// target qualifies; the forwarder subsequently checks the actual target.
func (s *GatewayService) GeminiImageCapabilityAccountEligible(ctx context.Context, account *Account) bool {
	r := geminiImageCapabilitiesFromContext(ctx)
	if r == nil || account == nil || account.Platform != PlatformGemini {
		return true
	}
	mapped := geminiNativeMappedModel(account, r.model)
	if s.rateLimitService != nil && !r.bodyAsksImage && !isGeminiImageOutputModel(r.model) && !isGeminiImageOutputModel(mapped) &&
		geminiImageTaskResponseFromContext(ctx) == nil && !geminiCachedContentBoundFromContext(ctx) {
		if available, active := account.geminiFallbackAvailable(ctx, r.model); active {
			// An existing model-rate-limit failure is not a capability failure.
			if len(available) == 0 {
				return true
			}
			for _, target := range available {
				if geminiImageCapabilityModelAllowed(ctx, account, target) {
					return true
				}
			}
			return false
		}
	}
	return geminiImageCapabilityModelAllowed(ctx, account, mapped)
}

func geminiCapabilityFallbackTargets(ctx context.Context, account *Account, available []string) []string {
	if geminiImageCapabilitiesFromContext(ctx) == nil {
		return available
	}
	allowed := make([]string, 0, len(available))
	for _, target := range available {
		if geminiImageCapabilityModelAllowed(ctx, account, target) {
			allowed = append(allowed, target)
		}
	}
	return allowed
}

// Only actual availability may invalidate the existing shared preference. A
// target substituted solely for this request's capability must not train it.
func (p *geminiFallbackPreferences) chooseForImageCapabilities(key geminiFallbackPreferenceKey, available, allowed []string) (string, uint64, bool) {
	target, epoch := p.choose(key, available)
	if slices.Contains(allowed, target) {
		return target, epoch, false
	}
	return allowed[0], epoch, true
}
