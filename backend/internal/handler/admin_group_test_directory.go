package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const (
	groupProbeMessages  = "messages"
	groupProbeResponses = "responses"
	groupProbeChat      = "chat_completions"
	groupProbeGemini    = "gemini"
)

func groupProbeProtocol(group *service.Group, requested string) (string, error) {
	defaultProtocol := groupProbeChat
	switch group.Platform {
	case service.PlatformOpenAI:
		defaultProtocol = groupProbeResponses
	case service.PlatformAnthropic, service.PlatformAntigravity:
		defaultProtocol = groupProbeMessages
	case service.PlatformGemini:
		defaultProtocol = groupProbeGemini
	}
	if requested == "" {
		requested = defaultProtocol
	}
	allowed := false
	switch group.Platform {
	case service.PlatformComposite:
		allowed = requested == groupProbeChat || requested == groupProbeResponses || requested == groupProbeMessages || requested == groupProbeGemini
	case service.PlatformAntigravity:
		allowed = requested == groupProbeMessages || requested == groupProbeGemini
	case service.PlatformOpenAI, service.PlatformAnthropic, service.PlatformGemini, service.PlatformTypeSafe:
		allowed = requested == defaultProtocol
	default:
		allowed = domain.UsesOpenAIGateway(group.Platform) && requested == defaultProtocol
	}
	if !allowed {
		return "", infraerrors.BadRequest("GROUP_TEST_PROTOCOL_UNSUPPORTED", "The specified interface is not available for this group")
	}
	return requested, nil
}

// groupCatalogueWriter captures a bounded, internal response solely to normalize
// existing client catalogue entries. It never forwards the raw upstream body or
// headers to the administrator.
type groupCatalogueWriter struct {
	header   http.Header
	body     bytes.Buffer
	status   int
	overflow bool
}

func (w *groupCatalogueWriter) Header() http.Header { return w.header }
func (w *groupCatalogueWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}
func (w *groupCatalogueWriter) Write(p []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	if w.body.Len()+len(p) > 8<<20 {
		w.overflow = true
		return 0, errors.New("group model catalogue exceeds the size limit")
	}
	return w.body.Write(p)
}

// GroupTestCatalogue is called only by the authenticated admin GroupHandler.
// No client API key, auth header, or browser-controlled URL is forwarded.
func (h *GatewayHandler) GroupTestCatalogue(ctx context.Context, group *service.Group, requestedProtocol string) (admin.GroupTestCatalogue, error) {
	if group == nil || !group.IsActive() || group.ID <= 0 {
		return admin.GroupTestCatalogue{}, infraerrors.BadRequest("GROUP_TEST_INACTIVE", "Group is disabled; no request was made")
	}
	protocol, err := groupProbeProtocol(group, requestedProtocol)
	if err != nil {
		return admin.GroupTestCatalogue{}, err
	}
	result := admin.GroupTestCatalogue{Protocol: protocol, Models: make([]admin.GroupTestModel, 0)}
	path := "/v1/models"
	if protocol == groupProbeGemini {
		path = "/v1beta/models"
	}
	if group.Platform == service.PlatformAntigravity {
		path = "/antigravity" + path
	}
	// The admin read reuses the client's effective group/force-platform
	// catalogue, without any customer or administrator-specific session fields.
	parent := ctx
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stop := context.AfterFunc(parent, cancel)
	defer stop()
	if parent.Err() != nil {
		return admin.GroupTestCatalogue{}, parent.Err()
	}
	ctx = context.WithValue(ctx, ctxkey.Group, group)
	if protocol == groupProbeGemini && group.Platform == service.PlatformComposite {
		// The existing GET /v1beta/models composite middleware derives Gemini
		// when there is no model/modelAction parameter to resolve.
		ctx = service.WithResolvedTargetPlatform(ctx, service.PlatformGemini)
	}
	writer := &groupCatalogueWriter{header: make(http.Header)}
	c, _ := gin.CreateTestContext(writer)
	c.Request, err = http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	if err != nil {
		return admin.GroupTestCatalogue{}, err
	}
	if group.Platform == service.PlatformAntigravity {
		c.Set(string(middleware.ContextKeyForcePlatform), service.PlatformAntigravity)
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), ctxkey.ForcePlatform, service.PlatformAntigravity))
	}
	if protocol == groupProbeGemini {
		h.geminiV1BetaListModelsForGroup(c, group, &group.ID, effectiveAPIKeyPlatformForGroup(c, group))
	} else if group.Platform == service.PlatformAntigravity {
		h.antigravityModelsForGroup(c, group)
	} else {
		h.modelsForGroup(c, group, func() (map[string]*service.VideoModelSpec, error) {
			return h.openAIGatewayService.VideoCatalogForGroup(c.Request.Context(), group)
		})
	}
	if c.Writer.Status() != http.StatusOK || writer.overflow || ctx.Err() != nil {
		return admin.GroupTestCatalogue{}, infraerrors.ServiceUnavailable("GROUP_TEST_DIRECTORY_FAILED", "Could not read the group model directory; please retry")
	}
	entries, err := normalizeGroupProbeCatalogue(group.Platform, protocol, writer.body.Bytes())
	if err != nil {
		return admin.GroupTestCatalogue{}, infraerrors.ServiceUnavailable("GROUP_TEST_DIRECTORY_FAILED", "Could not read the group model directory; please retry")
	}
	result.Models = entries
	return result, nil
}

func normalizeGroupProbeCatalogue(platform, protocol string, raw []byte) ([]admin.GroupTestModel, error) {
	var decoded struct {
		Data []struct {
			ID    string          `json:"id"`
			Video json.RawMessage `json:"video"`
		} `json:"data"`
		Models []struct {
			Name    string   `json:"name"`
			Methods []string `json:"supportedGenerationMethods"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, err
	}
	result := make([]admin.GroupTestModel, 0)
	ids := make(map[string]struct{})
	add := func(id, reason string) {
		if id == "" {
			return
		}
		if _, exists := ids[id]; exists {
			return
		}
		ids[id] = struct{}{}
		if reason == "" {
			reason = service.GroupProbeModelReason(platform, id)
		}
		result = append(result, admin.GroupTestModel{ID: id, Testable: reason == "", Reason: reason})
	}
	if protocol == groupProbeGemini {
		for _, entry := range decoded.Models {
			reason := ""
			if len(entry.Methods) > 0 {
				generate := false
				for _, method := range entry.Methods {
					if method == "generateContent" {
						generate = true
					}
				}
				if !generate {
					reason = "protocol"
				}
			}
			add(strings.TrimPrefix(entry.Name, "models/"), reason)
		}
	} else {
		for _, entry := range decoded.Data {
			reason := ""
			if len(entry.Video) > 0 && string(entry.Video) != "null" {
				reason = "media"
			}
			add(entry.ID, reason)
		}
	}
	return result, nil
}
