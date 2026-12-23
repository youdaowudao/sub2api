//go:build unit

package handler

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// This test also runs on the previous implementation through the CI RED
// target. The four compatibility subtests must pass on both versions.
func TestAsyncImageTaskReferenceCompatibility(t *testing.T) {
	const (
		referenceJSON = "application/vnd.usegoodai.task-image+json"
		referenceForm = "multipart/vnd.usegoodai.task-image"
		source        = `{"task_id":"imgtask_00000000000000000000000000000000","index":0}`
		imagesPath    = "/v1/images/edits/async"
		imagesAlias   = "/images/edits/async"
		geminiPath    = "/v1beta/models/nano-banana-3:generateContent/async"
	)
	submit := func(t *testing.T, path, platform, target, model string) *httptest.ResponseRecorder {
		t.Helper()
		store := &asyncImageMemoryStore{tasks: make(map[string]*service.ImageTaskRecord)}
		h := NewAsyncImageHandler(service.NewImageTaskServiceWithUploader(store, nil, time.Hour, time.Minute),
			&OpenAIGatewayHandler{gatewayService: &service.OpenAIGatewayService{}})
		var executions atomic.Int64
		h.execute = func(string, *gin.Context) { executions.Add(1) }
		budget := httputil.NewBodyMemoryBudget(1 << 20)
		router := gin.New()
		router.Use(middleware2.RequestBodyLimit(1<<20, budget), func(c *gin.Context) {
			groupID := int64(3)
			c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 7})
			c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{ID: 9, UserID: 7, GroupID: &groupID,
				Group: &service.Group{ID: groupID, Platform: platform, AllowImageGeneration: true}})
			ctx := httputil.WithDecodedRequestBodyLimit(c.Request.Context(), 1<<20)
			if target != "" {
				ctx = service.WithCompositeRouteDecision(ctx, service.CompositeRouteDecision{
					Matched: true, GroupID: groupID, TargetPlatform: target, UpstreamModel: model,
				})
			}
			c.Request = c.Request.WithContext(ctx)
			c.Next()
		})
		router.POST(imagesPath, h.Submit)
		router.POST(imagesAlias, h.Submit)
		router.POST("/v1beta/models/*modelAction", func(c *gin.Context) { h.SubmitGemini(c, &GatewayHandler{}, "") })
		var req *http.Request
		if target == service.PlatformGemini {
			body := `{"contents":[{"parts":[{"taskImage":` + source + `}]}],"generationConfig":{"responseModalities":["IMAGE"]}}`
			req = httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
			req.Header.Set("Content-Type", referenceJSON)
		} else {
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			require.NoError(t, writer.WriteField("model", model))
			header := make(textproto.MIMEHeader)
			header.Set("Content-Disposition", `form-data; name="image"`)
			header.Set("Content-Type", referenceJSON)
			part, err := writer.CreatePart(header)
			require.NoError(t, err)
			_, err = io.WriteString(part, source)
			require.NoError(t, err)
			require.NoError(t, writer.Close())
			req = httptest.NewRequest(http.MethodPost, path, &body)
			req.Header.Set("Content-Type", referenceForm+"; boundary="+writer.Boundary())
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.False(t, gjson.Get(w.Body.String(), "task_id").Exists())
		store.mu.RLock()
		taskCount := len(store.tasks)
		store.mu.RUnlock()
		require.Zero(t, taskCount)
		require.Zero(t, executions.Load())
		require.Zero(t, budget.Snapshot().Used)
		return w
	}
	for _, tc := range []struct {
		name, path, platform, target, model, oldMessage string
		oldStatus                                       int
	}{
		{"OpenAI", imagesPath, service.PlatformOpenAI, "", "gpt-image-2", "failed to parse request body", http.StatusBadRequest},
		{"Grok", imagesPath, service.PlatformGrok, "", "grok-imagine-image-2.0", "model is required", http.StatusBadRequest},
		{"CompositeImages", imagesPath, service.PlatformComposite, service.PlatformOpenAI, "gpt-image-2", "failed to parse request body", http.StatusBadRequest},
		{"Gemini", geminiPath, service.PlatformComposite, service.PlatformGemini, "nano-banana-3", "Gemini image tasks require application/json", http.StatusUnsupportedMediaType},
		{"OpenAIRootAlias", imagesAlias, service.PlatformOpenAI, "", "gpt-image-2", "failed to parse request body", http.StatusBadRequest},
		{"GrokRootAlias", imagesAlias, service.PlatformGrok, "", "grok-imagine-image-2.0", "model is required", http.StatusBadRequest},
		{"CompositeRootAlias", imagesAlias, service.PlatformComposite, service.PlatformOpenAI, "gpt-image-2", "failed to parse request body", http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := submit(t, tc.path, tc.platform, tc.target, tc.model)
			if w.Code == tc.oldStatus {
				require.Contains(t, w.Body.String(), tc.oldMessage)
			} else {
				require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
				require.Equal(t, "image_source_not_found", gjson.Get(w.Body.String(), "error.code").String())
			}
		})
	}
	for _, tc := range []struct{ name, path string }{{"UnderstandsReferences", imagesPath}, {"UnderstandsReferencesRootAlias", imagesAlias}} {
		t.Run(tc.name, func(t *testing.T) {
			w := submit(t, tc.path, service.PlatformOpenAI, "", "gpt-image-2")
			require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
			require.Equal(t, "image_source_not_found", gjson.Get(w.Body.String(), "error.code").String())
		})
	}
}
