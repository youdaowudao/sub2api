//go:build !red_old

package routes

import (
	"bytes"
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/imagetaskref"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type imageTaskAdmissionStore struct {
	mediaImagesTaskStore
	reads atomic.Int64
}

func (s *imageTaskAdmissionStore) Get(ctx context.Context, id string) (*service.ImageTaskRecord, error) {
	s.reads.Add(1)
	return s.mediaImagesTaskStore.Get(ctx, id)
}

func TestGatewayImageTaskReferenceAdmission(t *testing.T) {
	store := &imageTaskAdmissionStore{}
	tasks := service.NewImageTaskServiceWithUploader(store, nil, time.Hour, time.Minute)
	openAI := &handler.OpenAIGatewayHandler{}
	router := gin.New()
	auth := 0
	group := allowlistGroup(service.PlatformOpenAI, true, "gpt-image-2")
	group.AllowImageGeneration = true
	RegisterGatewayRoutes(router, &handler.Handlers{Gateway: &handler.GatewayHandler{}, OpenAIGateway: openAI, AsyncImage: handler.NewAsyncImageHandler(tasks, openAI)},
		middleware.APIKeyAuthMiddleware(func(c *gin.Context) {
			auth++
			c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 9, UserID: 7, GroupID: &group.ID, Group: group})
			c.Next()
		}), nil, nil, nil, nil, nil, &config.Config{Gateway: config.GatewayConfig{
			MaxBodySize: 1 << 20, TextMaxBodySize: 1 << 20, RequestBodyMemoryBudgetBytes: 1 << 20,
		}})

	for _, tc := range []struct{ path, kind string }{
		{"/v1/images/edits", imagetaskref.Multipart + "; boundary=test"},
		{"/images/generations/async", imagetaskref.Multipart + "; boundary=test"},
		{"/v1/images/edits/async", imagetaskref.JSON},
		{"/v1beta/models/nano-banana-3:generateContent", imagetaskref.JSON},
		{"/v1beta/models/nano-banana-3:streamGenerateContent", imagetaskref.JSON},
		{"/antigravity/v1beta/models/nano-banana-3:generateContent", imagetaskref.JSON},
		{"/backend-api/codex/responses", imagetaskref.JSON},
	} {
		t.Run(tc.path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.path, bytes.NewReader([]byte("{}")))
			req.Header.Set("Content-Type", tc.kind)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			require.Equal(t, http.StatusUnsupportedMediaType, w.Code, w.Body.String())
			require.Equal(t, "image_source_unsupported_request", gjson.Get(w.Body.String(), "error.code").String())
		})
	}
	require.Zero(t, auth, "unsupported paths must stop before authentication or dispatch")

	for _, path := range []string{"/images/edits/async", "/v1/images/edits/async"} {
		for _, probe := range []string{"blocked", "duplicate", "allowed"} {
			before := store.reads.Load()
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			require.NoError(t, writer.SetBoundary(" quoted boundary"))
			model := "gpt-image-2"
			if probe == "blocked" {
				model = "gpt-image-blocked"
			}
			if probe == "duplicate" {
				require.NoError(t, writer.WriteField("prompt", "first"))
				require.NoError(t, writer.WriteField("prompt", "second"))
			}
			require.NoError(t, writer.WriteField("model", model))
			header := make(textproto.MIMEHeader)
			header.Set("Content-Disposition", `form-data; name="image"`)
			header.Set("Content-Type", imagetaskref.JSON)
			part, err := writer.CreatePart(header)
			require.NoError(t, err)
			_, err = io.WriteString(part, `{"task_id":"imgtask_0123456789abcdef0123456789abcdef","index":0}`)
			require.NoError(t, err)
			require.NoError(t, writer.Close())
			req := httptest.NewRequest(http.MethodPost, path, &body)
			req.Header.Set("Content-Type", mime.FormatMediaType(imagetaskref.Multipart, map[string]string{"boundary": writer.Boundary()}))
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			switch probe {
			case "duplicate":
				require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
				require.Contains(t, w.Body.String(), "prompt")
			case "blocked":
				require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
				require.Contains(t, w.Body.String(), model, "the allowlist must read the vendor form")
			case "allowed":
				require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
				require.Equal(t, "image_source_not_found", gjson.Get(w.Body.String(), "error.code").String())
				before++
			}
			require.Equal(t, before, store.reads.Load())
		}
	}
	count := 0
	store.tasks.Range(func(_, _ any) bool { count++; return true })
	require.Zero(t, count)
}
