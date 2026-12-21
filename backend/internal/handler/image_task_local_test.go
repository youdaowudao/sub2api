//go:build unit && !red_old

package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func localAsyncPNG(t *testing.T, side int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, side, side))
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 128
	}
	var output bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	require.NoError(t, encoder.Encode(&output, img))
	return output.Bytes()
}

func newLocalAsyncFixture(t *testing.T, cap int64) (*AsyncImageHandler, *asyncImageMemoryStore, *service.ImageStorageSettingService, string) {
	t.Helper()
	repo := &toggleSettingRepo{values: map[string]string{"image_storage_config": `{"enabled":true}`}}
	root := filepath.Join(t.TempDir(), "images")
	settings := service.ProvideImageStorageSettingService(repo, nil, nil, nil, &config.Config{ImageStorage: config.ImageStorageConfig{
		LocalDir: root, LocalBaseURL: "https://api.example.test", LocalMaxBytes: cap,
	}})
	t.Cleanup(settings.StopLocalStorage)
	require.Eventually(t, func() bool {
		_, enabled := settings.Resolver()()
		return enabled
	}, time.Second, 5*time.Millisecond)
	store := &asyncImageMemoryStore{tasks: make(map[string]*service.ImageTaskRecord)}
	tasks := service.ProvideImageTaskService(store, settings, nil)
	return &AsyncImageHandler{tasks: tasks}, store, settings, root
}

func localAsyncRouter(h *AsyncImageHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(middleware2.Recovery())
	group := router.Group("/v1")
	group.Use(func(c *gin.Context) {
		keyID := int64(9)
		if c.GetHeader("Authorization") == "different-test-key" {
			keyID = 10
		}
		c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{ID: keyID, UserID: 7, Group: &service.Group{ID: 3, Platform: service.PlatformOpenAI, AllowImageGeneration: true}})
		c.Next()
	})
	group.POST("/images/generations/async", h.Submit)
	group.GET("/images/tasks/:task_id", h.Get)
	group.POST("/images/generations", func(c *gin.Context) { h.execute(service.PlatformOpenAI, c) })
	router.GET("/v1/images/tasks/:task_id/content/:index", h.DownloadLocal)
	return router
}

func submitLocalAsync(router *gin.Engine, ctx context.Context) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/v1/images/generations/async", strings.NewReader(`{"model":"gpt-image-1","prompt":"test"}`)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestLocalAsyncImageRecoversOriginalTask(t *testing.T) {
	data := localAsyncPNG(t, 8)
	h, store, settings, root := newLocalAsyncFixture(t, int64(len(data)))
	var calls atomic.Int32
	release := make(chan struct{})
	h.execute = func(_ string, c *gin.Context) {
		calls.Add(1)
		<-release
		if c.Request.Context().Err() != nil {
			c.JSON(http.StatusGatewayTimeout, gin.H{"error": gin.H{"type": "timeout_error", "message": "generation context was canceled"}})
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": []gin.H{{"b64_json": base64.StdEncoding.EncodeToString(data)}}})
	}
	router := localAsyncRouter(h)
	ctx, cancel := context.WithCancel(context.Background())
	accepted := submitLocalAsync(router, ctx)
	cancel()
	require.Equal(t, http.StatusAccepted, accepted.Code)
	var task service.ImageTask
	require.NoError(t, json.Unmarshal(accepted.Body.Bytes(), &task))
	close(release)
	owner := service.ImageTaskOwner{UserID: 7, APIKeyID: 9}
	require.Eventually(t, func() bool {
		got, err := h.tasks.Get(context.Background(), owner, task.ID)
		return err == nil && got.Status == service.ImageTaskStatusCompleted
	}, 3*time.Second, 10*time.Millisecond)
	full := submitLocalAsync(router, context.Background())
	require.Equal(t, http.StatusServiceUnavailable, full.Code)
	require.Equal(t, int32(1), calls.Load())
	store.mu.RLock()
	require.Len(t, store.tasks, 1)
	store.mu.RUnlock()
	_, err := settings.Update(context.Background(), service.ImageStorageSettings{Enabled: false, ReuseBackupS3: true})
	require.NoError(t, err)
	require.Equal(t, http.StatusNotFound, submitLocalAsync(router, context.Background()).Code)
	pollPath := "/v1/images/tasks/" + task.ID
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, pollPath, nil)
	req.Header.Set("Authorization", "different-test-key")
	router.ServeHTTP(w, req)
	require.Equal(t, http.StatusNotFound, w.Code)
	// Reconnect with the original key after the submit connection has gone.
	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, pollPath, nil))
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &task))
	require.Positive(t, task.ResultExpiresAt)
	link, err := url.Parse(task.ImageURL)
	require.NoError(t, err)
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, link.RequestURI(), nil)
		req.Header.Set("Range", "bytes=0-1")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
		require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
		require.Equal(t, "image/png", rec.Header().Get("Content-Type"))
		require.Equal(t, data, rec.Body.Bytes())
	}
	require.Equal(t, int32(1), calls.Load())
	require.NoError(t, os.Remove(filepath.Join(root, task.ID, "0.png")))
	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, link.RequestURI(), nil))
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
	require.Contains(t, w.Body.String(), "image_result_unavailable")
	require.NotContains(t, w.Body.String(), root)
	store.mu.Lock()
	store.tasks[task.ID].ResultExpiresAt = time.Now().Unix()
	store.mu.Unlock()
	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, link.RequestURI(), nil))
	require.Equal(t, http.StatusGone, w.Code)
	require.Contains(t, w.Body.String(), "image_result_expired")
	require.Equal(t, int32(1), calls.Load())
}

func TestLocalAsyncImageCompletionErrors(t *testing.T) {
	testCases := []struct {
		name         string
		status       int
		body         string
		executionErr error
		wantStatus   int
		wantType     string
	}{
		{"timeout", 200, "", context.DeadlineExceeded, 504, "result_unknown"},
		{"empty", 200, "", nil, 502, "result_unknown"},
		{"invalid_json", 200, "not json", nil, 502, "result_unknown"},
		{"no_images", 200, `{"data":[]}`, nil, 502, "result_unknown"},
		{"error_200", 200, `{"error":{"type":"invalid_request_error","message":"invalid prompt"}}`, nil, 502, "invalid_request_error"},
		{"error_200_without_message", 200, `{"error":{"type":"api_error"}}`, nil, 502, "result_unknown"},
		{"business_error", 400, `{"error":{"type":"invalid_request_error","message":"invalid prompt"}}`, nil, 400, "invalid_request_error"},
		{"generic_error", 502, `{"error":{"type":"upstream_error","message":"upstream unavailable"}}`, nil, 502, "result_unknown"},
	}
	h, store, _, _ := newLocalAsyncFixture(t, 1<<20)
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			binding, err := h.tasks.ResolveForSubmit()
			require.NoError(t, err)
			task, err := h.tasks.CreateBound(context.Background(), service.ImageTaskOwner{UserID: 7, APIKeyID: 9}, binding)
			require.NoError(t, err)
			h.finishLocal(context.Background(), task.ID, tc.status, []byte(tc.body), tc.executionErr, binding)
			got, err := store.Get(context.Background(), task.ID)
			require.NoError(t, err)
			require.Equal(t, service.ImageTaskStatusFailed, got.Status)
			require.Equal(t, tc.wantStatus, got.HTTPStatus)
			require.Contains(t, string(got.Error), `"type":"`+tc.wantType+`"`)
			require.Empty(t, got.Result)
			if tc.name == "error_200_without_message" {
				require.Contains(t, string(got.Error), "HTTP 200")
				require.NotContains(t, string(got.Error), "HTTP 502")
				require.Contains(t, string(got.Error), "error object")
			}
		})
	}
}

func TestLocalImageDownloadPartialStreamAbortsWithoutJSON(t *testing.T) {
	router := gin.New()
	router.Use(middleware2.Recovery())
	router.GET("/content", func(c *gin.Context) {
		writeLocalImageDownload(c, &service.LocalImageDownload{
			Reader: io.NopCloser(strings.NewReader("partial")), ContentType: "image/png",
			SizeBytes: 100, ExpiresAt: time.Now().Add(time.Hour).Unix(),
		})
	})
	w := httptest.NewRecorder()
	require.PanicsWithValue(t, http.ErrAbortHandler, func() {
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/content", nil))
	})
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "100", w.Header().Get("Content-Length"))
	require.Equal(t, "partial", w.Body.String())
}

func imageDurationPercentile(samples []time.Duration, percent int) time.Duration {
	sorted := append([]time.Duration(nil), samples...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	return sorted[(len(sorted)*percent+99)/100-1]
}

// Synthetic 5.7 MB fixture, identical simulated generation in both paths.
// The real three-second poll interval is included; no upstream is contacted.
func TestLocalAsyncImageSyntheticDeliveryLatency(t *testing.T) {
	data := localAsyncPNG(t, 1200)
	encoded, err := json.Marshal(gin.H{"data": []gin.H{{"b64_json": base64.StdEncoding.EncodeToString(data)}}})
	require.NoError(t, err)
	h, _, _, _ := newLocalAsyncFixture(t, 128<<20)
	h.execute = func(_ string, c *gin.Context) {
		time.Sleep(500 * time.Millisecond)
		c.Data(http.StatusOK, "application/json", encoded)
	}
	router := localAsyncRouter(h)
	saveDir := t.TempDir()
	var syncSamples, asyncSamples, deltaSamples, downloadSamples []time.Duration
	for i := 0; i < 7; i++ {
		start := time.Now()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(`{"model":"gpt-image-1","prompt":"test"}`))
		router.ServeHTTP(w, req)
		require.Equal(t, 200, w.Code)
		var original struct {
			Data []struct {
				Base64 string `json:"b64_json"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &original))
		decoded, err := base64.StdEncoding.DecodeString(original.Data[0].Base64)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(saveDir, "sync.png"), decoded, 0o600))
		syncElapsed := time.Since(start)
		syncSamples = append(syncSamples, syncElapsed)
		start = time.Now()
		w = submitLocalAsync(router, context.Background())
		require.Equal(t, 202, w.Code)
		var task service.ImageTask
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &task))
		for poll := 0; poll < 3; poll++ {
			time.Sleep(3 * time.Second)
			w = httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/images/tasks/"+task.ID, nil))
			require.Equal(t, 200, w.Code)
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &task))
			if task.Status == service.ImageTaskStatusCompleted {
				break
			}
		}
		require.Equal(t, service.ImageTaskStatusCompleted, task.Status)
		link, err := url.Parse(task.ImageURL)
		require.NoError(t, err)
		downloadStart := time.Now()
		w = httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, link.RequestURI(), nil))
		require.Equal(t, 200, w.Code)
		require.Equal(t, data, w.Body.Bytes())
		require.NoError(t, os.WriteFile(filepath.Join(saveDir, "async.png"), w.Body.Bytes(), 0o600))
		downloadSamples = append(downloadSamples, time.Since(downloadStart))
		asyncElapsed := time.Since(start)
		asyncSamples = append(asyncSamples, asyncElapsed)
		deltaSamples = append(deltaSamples, asyncElapsed-syncElapsed)
	}
	t.Logf("synthetic bytes=%d samples=%d sync P50=%s P95=%s async P50=%s P95=%s added P50=%s P95=%s download+save P50=%s P95=%s",
		len(data), len(syncSamples), imageDurationPercentile(syncSamples, 50), imageDurationPercentile(syncSamples, 95),
		imageDurationPercentile(asyncSamples, 50), imageDurationPercentile(asyncSamples, 95),
		imageDurationPercentile(deltaSamples, 50), imageDurationPercentile(deltaSamples, 95),
		imageDurationPercentile(downloadSamples, 50), imageDurationPercentile(downloadSamples, 95))
	require.LessOrEqual(t, imageDurationPercentile(deltaSamples, 50), 3*time.Second)
	require.LessOrEqual(t, imageDurationPercentile(deltaSamples, 95), 5*time.Second)
}

func TestLocalAsyncImageDataURLUsesActualDownloadMIME(t *testing.T) {
	data := localAsyncPNG(t, 8)
	h, _, _, _ := newLocalAsyncFixture(t, 1<<20)
	var calls atomic.Int32
	h.execute = func(_ string, c *gin.Context) {
		calls.Add(1)
		c.JSON(http.StatusOK, gin.H{"data": []gin.H{{"url": "data:image/webp;base64," + base64.StdEncoding.EncodeToString(data)}}})
	}
	router := localAsyncRouter(h)
	accepted := submitLocalAsync(router, context.Background())
	require.Equal(t, http.StatusAccepted, accepted.Code)
	var task service.ImageTask
	require.NoError(t, json.Unmarshal(accepted.Body.Bytes(), &task))
	owner := service.ImageTaskOwner{UserID: 7, APIKeyID: 9}
	var finished *service.ImageTask
	require.Eventually(t, func() bool {
		var err error
		finished, err = h.tasks.Get(context.Background(), owner, task.ID)
		return err == nil && finished.Status == service.ImageTaskStatusCompleted
	}, 3*time.Second, 10*time.Millisecond)
	link, err := url.Parse(finished.ImageURL)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodGet, link.RequestURI(), nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, "image/png", recorder.Header().Get("Content-Type"))
	require.Equal(t, data, recorder.Body.Bytes())
	require.Equal(t, int32(1), calls.Load())
}
