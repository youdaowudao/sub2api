package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *GatewayHandler) pinnedOpenAIModelsForGroup(c *gin.Context, group *service.Group, videoCatalog func() (map[string]*service.VideoModelSpec, error)) {
	if c.Request.Context().Err() != nil {
		return
	}
	if h.openAIGatewayService == nil {
		writeOpenAIModelsError(c, http.StatusInternalServerError, "api_error", "OpenAI model discovery is not configured")
		return
	}
	// The final response, with locally resolved specs and effective prices,
	// is the only representation that can be compared with client ETags.
	response, account, err := h.openAIGatewayService.FetchPinnedOpenAIModelsList(
		c.Request.Context(), group, h.maxAccountSwitches, "",
	)
	if c.Request.Context().Err() != nil {
		return
	}
	if err != nil {
		if errors.Is(err, service.ErrNoPinnedCodexModelsAccounts) {
			writeOpenAIModelsError(c, http.StatusServiceUnavailable, "upstream_error", "No available OpenAI model discovery accounts")
			return
		}
		writeOpenAIModelsError(c, infraerrors.Code(err), "upstream_error", infraerrors.Message(err))
		return
	}
	observeOpsSelectedAccount(c, account)
	h.writeVideoAwareOpenAIModelsForGroup(c, group, videoCatalog, response, true)
}

type openAIModelCatalog struct {
	Object       string            `json:"object"`
	Data         []json.RawMessage `json:"data"`
	VideoCatalog string            `json:"video_catalog,omitempty"`
}

func (h *GatewayHandler) writeVideoAwareOpenAIModelsForGroup(c *gin.Context, group *service.Group, videoCatalog func() (map[string]*service.VideoModelSpec, error), response *service.OpenAIModelsResponse, pinned bool) {
	videos, err := videoCatalog()
	if c.Request.Context().Err() != nil {
		return
	}
	status := ""
	if err != nil {
		if modelID := c.Param("model"); modelID != "" && service.HasExactVideoCatalogPrice(group, modelID) {
			c.Header("Cache-Control", "no-store")
			writeOpenAIModelsError(c, http.StatusServiceUnavailable, "api_error", "视频规格暂时无法读取，请稍后重试。")
			return
		}
		status = service.VideoCatalogTemporarilyUnavailable
	}
	body, changed, mergeErr := mergeOpenAIModelVideos(response.Body, videos, status, group)
	if mergeErr != nil {
		writeOpenAIModelsError(c, http.StatusInternalServerError, "api_error", "Failed to encode model catalogue")
		return
	}
	response.Body = body
	if status != "" {
		c.Header("Cache-Control", "no-store")
		response.ETag = ""
	} else if pinned && c.Param("model") == "" {
		if changed {
			response.ETag = service.CodexModelsManifestETag(body)
		}
		response.NotModified = service.CodexModelsManifestETagMatches(c.GetHeader("If-None-Match"), response.ETag)
	}
	writeOpenAIModelsResponse(c, response)
}

func mergeOpenAIModelVideos(body []byte, videos map[string]*service.VideoModelSpec, status string, groups ...*service.Group) ([]byte, bool, error) {
	var catalog openAIModelCatalog
	if err := json.Unmarshal(body, &catalog); err != nil {
		return nil, false, err
	}
	catalog.VideoCatalog = status
	changed := status != ""
	if len(groups) > 0 && groups[0] != nil && (groups[0].HasPausedVideo() || groups[0].ModelAllowlistEnabled()) {
		group := groups[0]
		filtered := catalog.Data[:0]
		for _, raw := range catalog.Data {
			var item struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(raw, &item); err != nil {
				return nil, false, err
			}
			if group.VideoPaused(item.ID) || !group.ModelAllowlist.Allows(item.ID) {
				changed = true
				continue
			}
			filtered = append(filtered, raw)
		}
		catalog.Data = filtered
	}
	seen := make(map[string]struct{}, len(videos))
	for i, raw := range catalog.Data {
		var item struct {
			ID    string          `json:"id"`
			Video json.RawMessage `json:"video"`
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, false, err
		}
		video := videos[item.ID]
		if video == nil && len(item.Video) == 0 {
			continue
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil, false, err
		}
		if video == nil {
			delete(fields, "video")
		} else {
			value, err := json.Marshal(video)
			if err != nil {
				return nil, false, err
			}
			fields["video"] = value
			seen[item.ID] = struct{}{}
		}
		entry, err := json.Marshal(fields)
		if err != nil {
			return nil, false, err
		}
		catalog.Data[i] = entry
		changed = true
	}
	for _, id := range slices.Sorted(maps.Keys(videos)) {
		if _, exists := seen[id]; exists {
			continue
		}
		entry, err := json.Marshal(struct {
			openai.Model
			Video *service.VideoModelSpec `json:"video"`
		}{Model: openAIModelEntry(id), Video: videos[id]})
		if err != nil {
			return nil, false, err
		}
		catalog.Data = append(catalog.Data, entry)
		changed = true
	}
	if !changed {
		return body, false, nil
	}
	body, err := json.Marshal(catalog)
	return body, true, err
}

func writeOpenAIModelsError(c *gin.Context, status int, errorType, message string) {
	c.JSON(status, gin.H{"error": gin.H{"type": errorType, "message": message}})
}

func writeOpenAIModelsResponse(c *gin.Context, manifest *service.OpenAIModelsResponse) {
	if c.Param("model") != "" {
		writeRetrievedModel(c, manifest.Body)
		return
	}
	if manifest.ETag != "" {
		c.Header("ETag", manifest.ETag)
	}
	if manifest.NotModified {
		c.Status(http.StatusNotModified)
		c.Writer.WriteHeaderNow()
		return
	}
	c.Data(http.StatusOK, "application/json", manifest.Body)
}

// Both discovery endpoints consume the same final catalogue, after group/platform
// selection and allowlist filtering. Preserve every field on the selected entry.
func writeModelsListResponse(c *gin.Context, models any) {
	response := gin.H{"object": "list", "data": models}
	if c.Param("model") == "" {
		c.JSON(http.StatusOK, response)
		return
	}
	body, err := json.Marshal(response)
	if err != nil {
		writeOpenAIModelsError(c, http.StatusInternalServerError, "api_error", "Failed to encode model catalogue")
		return
	}
	writeRetrievedModel(c, body)
}

func writeRetrievedModel(c *gin.Context, body []byte) {
	var catalog struct {
		Data []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &catalog); err != nil {
		writeOpenAIModelsError(c, http.StatusBadGateway, "upstream_error", "Invalid model catalogue")
		return
	}
	modelID := c.Param("model")
	for _, raw := range catalog.Data {
		var model map[string]json.RawMessage
		if err := json.Unmarshal(raw, &model); err != nil {
			writeOpenAIModelsError(c, http.StatusBadGateway, "upstream_error", "Invalid model catalogue entry")
			return
		}
		var id string
		if err := json.Unmarshal(model["id"], &id); err != nil {
			writeOpenAIModelsError(c, http.StatusBadGateway, "upstream_error", "Invalid model catalogue ID")
			return
		}
		if id == modelID {
			c.Data(http.StatusOK, "application/json", raw)
			return
		}
	}
	c.JSON(http.StatusNotFound, gin.H{"error": gin.H{
		"type": "invalid_request_error", "code": "model_not_found", "param": "model",
		"message": fmt.Sprintf("Model %q does not exist or is not available for this group", modelID),
	}})
}
