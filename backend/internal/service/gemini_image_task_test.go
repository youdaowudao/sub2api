//go:build unit && !red_old

package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const geminiTaskSVG = `<svg xmlns="http://www.w3.org/2000/svg"><g id="layer"><rect width="8" height="8"/></g></svg>`

func TestGeminiImageTaskForwardNativePreservesUsageAndBody(t *testing.T) {
	body := `{"contents":[{"role":"user","parts":[{"text":"原文"},{"inlineData":{"mimeType":"image/png","data":"cGlj"},"imageMetadata":{"referenceType":"BASE_IMAGE"}},{"inlineData":{"mimeType":"image/png","data":"bWFzaw=="},"imageMetadata":{"referenceType":"MASK"}}]}],"generationConfig":{"responseModalities":["TEXT","IMAGE"],"imageConfig":{"imageSize":"8K","aspectRatio":"16:9","background":"TRANSPARENT","task":"UPSCALE"}}}`
	payload := `{"modelVersion":"nano-banana-3","candidates":[{"content":{"parts":[{"thought":true,"inlineData":{"mimeType":"image/png","data":"` + geminiTestPNG + `"}},{"inlineData":{"mimeType":"image/png","data":"` + geminiTestPNG + `"}},{"inlineData":{"mimeType":"image/svg+xml","data":"PHN2Zz48L3N2Zz4="}}]}}],"usageMetadata":{"promptTokenCount":9,"candidatesTokenCount":11,"candidatesTokensDetails":[{"modality":"IMAGE","tokenCount":7}]}}`
	serviceSync, _ := newGeminiSkippedWriteService(http.StatusOK, payload)
	serviceAsync, upstream := newGeminiSkippedWriteService(http.StatusOK, payload)
	c, recorder := newGeminiNativeTestContext(t)
	response := &GeminiImageTaskResponse{}
	ctx := WithGeminiImageTaskResponse(WithGeminiImageResponseReadMaxMiB(context.Background(), func(context.Context) int { return 1 }), response)
	serviceAsync.cfg.Gateway.UpstreamResponseReadMaxBytes = 1024
	account := geminiDefaultPolicyAPIKeyAccount()
	async, err := serviceAsync.ForwardNative(ctx, c, account, "nano-banana-3", "generateContent", false, []byte(body))
	require.NoError(t, err)
	syncResult, err := serviceSync.ForwardNative(context.Background(), newGeminiImageTestContext(t), account, "nano-banana-3", "generateContent", false, []byte(body))
	require.NoError(t, err)
	require.Equal(t, syncResult.Usage, async.Usage)
	require.Equal(t, "8K", async.ImageSize)
	require.Equal(t, syncResult.ImageSize, async.ImageSize)
	require.Equal(t, syncResult.ImageCount, async.ImageCount)
	require.Equal(t, 1, async.ImageCount)
	require.Equal(t, syncResult.UpstreamResponseModel, async.UpstreamResponseModel)
	require.True(t, response.HasResponse())
	require.Zero(t, recorder.Body.Len())
	require.Equal(t, 1, upstream.calls)
	require.True(t, HTTPUpstreamRedirectsDisabled(upstream.lastReq.Context()))
	got, err := io.ReadAll(upstream.lastReq.Body)
	require.NoError(t, err)
	require.JSONEq(t, body, string(got))
}

func TestGeminiImageTaskNativeDispatchAndResponseLimits(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		payload   string
		memory    int64
		wantCalls int
		wantError bool
	}{
		{name: "budget exhausted before sending", status: http.StatusOK, payload: `{}`, memory: 32, wantError: true},
		{name: "status does not retry", status: http.StatusServiceUnavailable, payload: `{"error":{"message":"upstream busy"}}`, wantCalls: 1, wantError: true},
		{name: "redirect is not followed or successful", status: http.StatusTemporaryRedirect, payload: `{}`, wantCalls: 1, wantError: true},
		{name: "response at bound", status: http.StatusOK, payload: `{}` + strings.Repeat(" ", 126), wantCalls: 1},
		{name: "response beyond bound", status: http.StatusOK, payload: `{}` + strings.Repeat(" ", 127), wantCalls: 1, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, upstream := newGeminiSkippedWriteService(tc.status, tc.payload)
			svc.cfg = &config.Config{Gateway: config.GatewayConfig{UpstreamResponseReadMaxBytes: 128, MaxSameAccountRetriesGemini: 3}}
			response := &GeminiImageTaskResponse{}
			budget := pkghttputil.NewBodyMemoryBudget(tc.memory)
			ctx, release := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
			defer release()
			ctx = WithGeminiImageTaskResponse(ctx, response)
			_, err := svc.ForwardNative(ctx, newGeminiImageTestContext(t), geminiDefaultPolicyAPIKeyAccount(), "nano-banana-3", "generateContent", false, []byte(gemini8KBody))
			if tc.wantError {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tc.wantCalls, upstream.calls)
			require.Equal(t, tc.wantCalls > 0, response.Dispatched)
			release()
			require.Zero(t, budget.Snapshot().Used)
		})
	}
}

func geminiTaskInline(contentType, encoded string) string {
	return fmt.Sprintf(`{"mimeType":%q,"data":%q}`, contentType, encoded)
}

func geminiTaskPayload(parts string, includeRejected bool) *GeminiImageTaskResponse {
	candidates := `{"finishReason":"STOP","content":{"parts":[` + parts + `]}}`
	if includeRejected {
		candidates = `{"finishReason":"IMAGE_SAFETY","content":{"parts":[` + parts + `]}},` + candidates
	}
	return &GeminiImageTaskResponse{SVG: true, status: http.StatusOK, originalMax: geminiTaskMaxOriginalBytes,
		body: gjson.Parse(`{"candidates":[` + candidates + `]}`)}
}

func TestGeminiImageTaskRetainsSVGOriginalsAndRecoversLocal(t *testing.T) {
	local := testLocalStore(t, 1<<20)
	store := &countedLocalTaskStore{}
	svc := localTestTaskService(store, local, nil)
	ctx := context.Background()
	owner := ImageTaskOwner{UserID: 7, APIKeyID: 9}
	binding, err := svc.ResolveForSubmit()
	require.NoError(t, err)
	binding, err = binding.ForGemini(ctx, "api.example.test", "", true)
	require.NoError(t, err)
	task, err := svc.CreateBound(ctx, owner, binding)
	require.NoError(t, err)
	svg1 := geminiTaskInline(ImageSVGContentType, base64.StdEncoding.EncodeToString([]byte(geminiTaskSVG)))
	svg2 := strings.Replace(geminiTaskSVG, `id="layer"`, `id="layer-two"`, 1)
	second := geminiTaskInline(ImageSVGContentType, base64.StdEncoding.EncodeToString([]byte(svg2)))
	preview := geminiTaskInline("image/png", base64.StdEncoding.EncodeToString(localTestPNG(t)))
	parts := `{"thought":true,"inlineData":` + svg1 + `},{"inlineData":` + preview + `},{"inlineData":` + svg1 + `,"inline_data":` + second + `},{"inlineData":` + geminiTaskInline(ImageSVGContentType, "bad!") + `,"inline_data":` + second + `}`
	require.NoError(t, svc.CompleteGeminiBound(ctx, task.ID, geminiTaskPayload(parts, true), binding))
	require.Equal(t, 1, store.gets)
	require.Equal(t, 2, store.sets)
	require.Zero(t, store.claims)

	reopened := localTestTaskService(store, local, nil)
	finished, err := reopened.Get(ctx, owner, task.ID)
	require.NoError(t, err)
	require.Equal(t, ImageTaskStatusCompleted, finished.Status)
	require.Positive(t, finished.ResultExpiresAt)
	var result struct{ Data []geminiImageTaskOutput }
	require.NoError(t, json.Unmarshal(finished.Result, &result))
	require.Len(t, result.Data, 3)
	for i, original := range []string{"", geminiTaskSVG, svg2} {
		if i == 0 {
			continue
		}
		link, err := url.Parse(result.Data[i].URL)
		require.NoError(t, err)
		download, err := reopened.OpenLocalResult(ctx, task.ID, fmt.Sprint(i), link.Query().Get("token"))
		require.NoError(t, err)
		data, err := io.ReadAll(download.Reader)
		require.NoError(t, err)
		require.NoError(t, download.Reader.Close())
		require.Equal(t, ImageSVGContentType, download.ContentType)
		require.Equal(t, original, string(data))
		require.True(t, strings.HasSuffix(store.record.LocalResults[i].Key, ".svg"))
	}
	_, err = reopened.Get(ctx, ImageTaskOwner{UserID: owner.UserID, APIKeyID: 10}, task.ID)
	require.ErrorIs(t, err, ErrImageTaskNotFound)
	require.Equal(t, 2, store.sets)
	require.NotContains(t, string(store.attempts[1]), "inlineData")
}

type geminiTaskObjectStorage struct {
	url       string
	keys      []string
	sizes     []int
	types     []string
	originals [][]byte
	failFirst bool
}

func (s *geminiTaskObjectStorage) DownloadURL(_ context.Context, _ string) (string, error) {
	return s.url, nil
}

func (s *geminiTaskObjectStorage) Save(_ context.Context, key, contentType string, data []byte) (string, error) {
	s.keys = append(s.keys, key)
	s.sizes = append(s.sizes, len(data))
	s.types = append(s.types, contentType)
	s.originals = append(s.originals, append([]byte(nil), data...))
	if s.failFirst && len(s.keys) == 1 {
		return "", errors.New("synthetic storage failure")
	}
	return s.url, nil
}

func TestGeminiImageTaskS3SafetyPartialSuccessAndUnknown(t *testing.T) {
	ctx := context.Background()
	storage := &geminiTaskObjectStorage{url: "http://images.example.invalid/original.svg"}
	store := &countedLocalTaskStore{}
	svc := NewImageTaskServiceWithUploader(store, NewImageResultUploader(storage, "images/", 0, nil), time.Hour, time.Minute)
	binding, err := svc.ResolveForSubmit()
	require.NoError(t, err)
	_, err = binding.ForGemini(ctx, "api.example.invalid", "https://app.example.invalid", true)
	require.ErrorIs(t, err, ErrImageTaskUnavailable)
	storage.url = "https://app.example.invalid/original.svg"
	_, err = binding.ForGemini(ctx, "127.0.0.1:8080", "https://app.example.invalid", true)
	require.ErrorIs(t, err, ErrGeminiSVGDownloadUnavailable)
	_, err = binding.ForGemini(ctx, "127.0.0.1:8080", "", true)
	require.ErrorIs(t, err, ErrGeminiSVGDownloadUnavailable)
	require.Empty(t, storage.keys)

	storage.url, storage.failFirst = "https://images.example.invalid/original.svg", true
	binding, err = binding.ForGemini(ctx, "api.example.invalid", "https://app.example.invalid", true)
	require.NoError(t, err)
	owner := ImageTaskOwner{UserID: 7, APIKeyID: 9}
	task, err := svc.CreateBound(ctx, owner, binding)
	require.NoError(t, err)
	store.record.CreatedAt = time.Now().Add(-36 * time.Minute).Unix()
	store.record.ExecutionUntil = time.Now().Add(-6 * time.Minute).UnixMilli()
	unknown, err := svc.Get(ctx, owner, task.ID)
	require.NoError(t, err)
	require.Equal(t, "unknown", unknown.Status)
	require.Equal(t, ImageTaskStatusProcessing, store.record.Status)
	encoded := geminiTaskInline(ImageSVGContentType, base64.StdEncoding.EncodeToString([]byte(geminiTaskSVG)))
	parts := `{"inlineData":` + encoded + `},{"inlineData":` + encoded + `}`
	require.NoError(t, svc.CompleteGeminiBound(ctx, task.ID, geminiTaskPayload(parts, false), binding))
	require.Equal(t, 2, store.gets, "one preceding poll and the single completion read")
	require.Equal(t, 2, store.sets)
	require.Zero(t, store.claims)
	finished, err := svc.Get(ctx, owner, task.ID)
	require.NoError(t, err)
	require.Equal(t, ImageTaskStatusCompleted, finished.Status)
	require.Zero(t, finished.ResultExpiresAt)
	require.JSONEq(t, `{"data":[{"url":"https://images.example.invalid/original.svg"}]}`, string(finished.Result))
	require.Len(t, storage.keys, 2)
	require.NotEqual(t, storage.keys[0], storage.keys[1])
	require.NoError(t, svc.CompleteGeminiBound(ctx, task.ID, geminiTaskPayload(parts, false), binding))
	require.NoError(t, svc.FailBound(ctx, task.ID, 504, imageTaskErrorJSON("timeout_error", "late failure"), binding))
	require.Len(t, storage.keys, 2)
	unchanged, err := svc.Get(ctx, owner, task.ID)
	require.NoError(t, err)
	require.Equal(t, finished, unchanged)

	task, err = svc.CreateBound(ctx, owner, binding)
	require.NoError(t, err)
	dtd := geminiTaskInline(ImageSVGContentType, base64.StdEncoding.EncodeToString([]byte(`<!DOCTYPE svg>`+geminiTaskSVG)))
	preview := geminiTaskInline("image/png", base64.StdEncoding.EncodeToString(localTestPNG(t)))
	require.NoError(t, svc.CompleteGeminiBound(ctx, task.ID, geminiTaskPayload(`{"inlineData":`+dtd+`},{"inlineData":`+preview+`}`, false), binding))
	failed, err := svc.Get(ctx, owner, task.ID)
	require.NoError(t, err)
	require.Equal(t, ImageTaskStatusFailed, failed.Status)
	require.Empty(t, failed.Result)
	require.Contains(t, string(failed.Error), "SVG original")
}

// Construct a real JPEG with large legal APP segments. The inline result must
// not inherit the old 32 MiB URL/Data URL download limit.
func TestGeminiImageTaskLargeInlineOriginal(t *testing.T) {
	const originalSize = 50041947
	var small bytes.Buffer
	require.NoError(t, jpeg.Encode(&small, image.NewRGBA(image.Rect(0, 0, 8, 8)), nil))
	original := make([]byte, 0, originalSize)
	original = append(original, small.Bytes()[:2]...)
	segmentData := make([]byte, 65533)
	for remaining := originalSize - small.Len(); remaining > 0; {
		segment := min(remaining, len(segmentData)+4)
		if left := remaining - segment; left > 0 && left < 4 {
			segment -= 4 - left
		}
		length := segment - 2
		original = append(original, 0xff, 0xef, byte(length>>8), byte(length))
		original = append(original, segmentData[:segment-4]...)
		remaining -= segment
	}
	original = append(original, small.Bytes()[2:]...)
	require.Len(t, original, originalSize)
	_, err := jpeg.DecodeConfig(bytes.NewReader(original))
	require.NoError(t, err)
	payload := `{"candidates":[{"content":{"parts":[{"inlineData":` + geminiTaskInline("image/jpeg", base64.StdEncoding.EncodeToString(original)) + `}]}}]}`
	for _, size := range []int64{73_255_652, 139_810_310} {
		ctx := context.Background()
		response := &GeminiImageTaskResponse{}
		budget := pkghttputil.NewBodyMemoryBudget(512 << 20)
		ctx, release := pkghttputil.WithRequestBodyMemoryBudget(ctx, budget)
		ctx = WithGeminiImageTaskResponse(WithGeminiImageResponseReadMaxMiB(ctx, func(context.Context) int { return 200 }), response)
		svc, upstream := newGeminiSkippedWriteService(http.StatusOK, "")
		upstream.response.Body = io.NopCloser(io.MultiReader(strings.NewReader(payload), io.LimitReader(geminiTaskSpaces{}, size-int64(len(payload)))))
		forward, err := svc.ForwardNative(ctx, newGeminiImageTestContext(t), geminiDefaultPolicyAPIKeyAccount(), "nano-banana-3", "generateContent", false, []byte(gemini8KBody))
		require.NoError(t, err)
		require.Equal(t, size, int64(len(response.body.Raw)))
		require.Equal(t, "8K", forward.ImageSize)
		store := &imageTaskMemoryStore{}
		storage := &geminiTaskObjectStorage{url: "https://images.example.invalid/original.jpg"}
		tasks := NewImageTaskServiceWithUploader(store, NewImageResultUploader(storage, "images/", 0, nil), time.Hour, time.Minute)
		binding, err := tasks.ResolveForSubmit()
		require.NoError(t, err)
		binding, err = binding.ForGemini(ctx, "api.example.invalid", "", false)
		require.NoError(t, err)
		task, err := tasks.CreateBound(ctx, ImageTaskOwner{UserID: 7, APIKeyID: 9}, binding)
		require.NoError(t, err)
		require.NoError(t, tasks.CompleteGeminiBound(ctx, task.ID, response, binding))
		require.Equal(t, ImageTaskStatusCompleted, store.task.Status)
		require.Equal(t, []int{originalSize}, storage.sizes)
		require.Equal(t, []string{"image/jpeg"}, storage.types)
		release()
		require.Zero(t, budget.Snapshot().Used)
	}
}

type geminiTaskSpaces struct{}

func (geminiTaskSpaces) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = ' '
	}
	return len(p), nil
}

func TestGeminiImageTaskSVGWorkspaceAndErrorRedaction(t *testing.T) {
	const workspace = 2048
	require.True(t, validGeminiSVG([]byte(`<svg/>`), workspace))
	require.False(t, validGeminiSVG([]byte(`<svg d="`+strings.Repeat("x", 64)+`"/>`), workspace))
	require.False(t, validGeminiSVG([]byte(`<svg><g><g/></g></svg>`), workspace))
	for _, message := range []string{
		`provider Authorization: Bearer synthetic-secret details`,
		`provider rejected {"inlineData":{"data":"synthetic-secret"}}`,
		`provider link https://example.invalid/?key=synthetic-secret`,
	} {
		require.NotContains(t, RedactGeminiImageTaskError(message), "synthetic-secret")
	}
}
