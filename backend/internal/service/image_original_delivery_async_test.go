//go:build unit && !red_old

package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Use the actual account backfill and completion entry points. The result is
// large enough to exceed the old synchronous 20 MiB cap.
func TestAsyncImageOriginalAccountDownloadOnce(t *testing.T) {
	data := append([]byte(nil), jpegBytes[:2]...)
	segment := append([]byte{0xff, 0xe1, 0xff, 0xff}, make([]byte, 65533)...)
	for len(data) < 21<<20 {
		data = append(data, segment...)
	}
	data = append(data, jpegBytes[2:]...)
	for _, limit := range []int64{8 << 20, 32 << 20, 200 << 20} {
		for _, localMode := range []bool{false, true} {
			t.Run(fmt.Sprintf("limit=%d/local=%t", limit, localMode), func(t *testing.T) {
				ctx, release := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), pkghttputil.NewBodyMemoryBudget(128<<20))
				defer release()
				account := b64BackfillAccount(true)
				proxyID := int64(3)
				account.ProxyID = &proxyID
				account.Proxy = &Proxy{Protocol: "http", Host: "127.0.0.1", Port: 7890}
				upstream := &httpUpstreamRecorder{resp: b64BackfillImageResponse(http.StatusOK, "image/png", data)}
				gateway := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
				genericCalls := 0
				client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
					genericCalls++
					return nil, fmt.Errorf("unexpected second download")
				})}
				store := &imageTaskMemoryStore{}
				storage := &fakeImageStorage{}
				uploader := NewImageResultUploader(storage, "images/", limit, client)
				tasks := NewImageTaskServiceWithUploader(store, uploader, time.Hour, time.Minute)
				if localMode {
					local := testLocalStore(t, 100<<20)
					uploader.storage = nil
					uploader.localStore = local
					tasks.localStore = local
				}
				binding, err := tasks.ResolveForSubmit()
				require.NoError(t, err)
				binding = binding.ForOriginalDelivery("api.example.test", "https://app.example.test")
				ctx = binding.WithOriginalDeliveryContext(ctx)
				raw := []byte(`{"data":[{"url":"https://cdn.example.com/original.png"}]}`)
				out := gateway.backfillOpenAIImagesB64JSON(ctx, account, nil, raw)
				require.Equal(t, raw, out)
				require.Empty(t, upstream.requests)
				task, err := tasks.CreateBound(ctx, ImageTaskOwner{UserID: 7, APIKeyID: 9}, binding)
				require.NoError(t, err)
				require.NoError(t, tasks.CompleteBound(ctx, task.ID, http.StatusOK, json.RawMessage(out), binding))
				require.Len(t, upstream.requests, 1)
				require.Equal(t, "http://127.0.0.1:7890", upstream.lastProxyURL)
				require.True(t, HTTPUpstreamPublicHostsOnly(upstream.requests[0].Context()))
				require.Zero(t, genericCalls)
				if limit < int64(len(data)) {
					require.Equal(t, ImageTaskStatusFailed, store.task.Status)
					return
				}
				require.Equal(t, ImageTaskStatusCompleted, store.task.Status)
				if localMode {
					download, err := uploader.localStore.openResult(task.ID, 0, store.task.LocalResults[0], store.task.ResultExpiresAt)
					require.NoError(t, err)
					defer download.Reader.Close()
					actual, err := io.ReadAll(download.Reader)
					require.NoError(t, err)
					require.True(t, bytes.Equal(data, actual))
					require.Equal(t, "image/jpeg", download.ContentType)
				} else {
					require.Len(t, storage.saved, 1)
					require.Equal(t, "image/jpeg", storage.saved[0].contentType)
					require.True(t, bytes.Equal(data, storage.saved[0].data))
				}
			})
		}
	}
}
func TestGeminiTaskActualMIMEAndNewCandidateCount(t *testing.T) {
	webp, err := os.ReadFile("../pkg/imagecontent/testdata/webp.webp")
	require.NoError(t, err)
	avif, err := os.ReadFile("../pkg/imagecontent/testdata/avif.avif")
	require.NoError(t, err)
	svg := []byte("<!--" + strings.Repeat(" ", 4096) + "-->" + geminiTaskSVG)
	encodedSVG := base64.StdEncoding.EncodeToString(svg)
	encodedSVG = encodedSVG[:100] + strings.Repeat("\r\n", 8000) + encodedSVG[100:]
	parts := []string{
		`{"inlineData":{"mimeType":"image/png","data":"` + base64.StdEncoding.EncodeToString(webp) + `"}}`,
		`{"inline_data":{"mime_type":"application/octet-stream","data":"` + base64.StdEncoding.EncodeToString(avif) + `"}}`,
		`{"inlineData":{"data":"` + base64.StdEncoding.EncodeToString(pngBytes) + `"}}`,
		`{"inlineData":` + geminiTaskInline("application/octet-stream", encodedSVG) + `}`,
	}
	response := geminiTaskPayload(strings.Join(parts, ","), false)
	response.SVG = false
	require.Equal(t, 4, countGeminiAsyncImageParts(response.body.Get("candidates"), response.SVG))
	require.Equal(t, 1, countGeminiImageParts(response.body.Get("candidates")))
	originals := [][]byte{webp, avif, pngBytes, svg}
	mimes := []string{"image/webp", "image/avif", "image/png", ImageSVGContentType}
	extensions := []string{".webp", ".avif", ".png", ".svg"}
	for _, localMode := range []bool{false, true} {
		t.Run(fmt.Sprint(localMode), func(t *testing.T) {
			budget := pkghttputil.NewBodyMemoryBudget(imageSVGWorkspace(len(svg), response.originalMax))
			ctx, release := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
			defer release()
			store := &imageTaskMemoryStore{}
			storage := &geminiTaskObjectStorage{url: "https://images.example.test/original.png"}
			uploader := NewImageResultUploader(storage, "images/", 0, nil)
			tasks := NewImageTaskServiceWithUploader(store, uploader, time.Hour, time.Minute)
			if localMode {
				local := testLocalStore(t, 1<<20)
				uploader.storage = nil
				uploader.localStore = local
				tasks.localStore = local
			}
			binding, err := tasks.ResolveForSubmit()
			require.NoError(t, err)
			binding, err = binding.ForGemini(ctx, "api.example.test", "https://app.example.test", false)
			require.NoError(t, err)
			task, err := tasks.CreateBound(ctx, ImageTaskOwner{UserID: 7, APIKeyID: 9}, binding)
			require.NoError(t, err)
			require.NoError(t, tasks.CompleteGeminiBound(ctx, task.ID, response, binding))
			require.Equal(t, ImageTaskStatusCompleted, store.task.Status)
			require.Zero(t, budget.Snapshot().Used)
			require.Len(t, gjson.GetBytes(store.task.Result, "data").Array(), 4)
			if localMode {
				require.Len(t, store.task.LocalResults, 4)
				for i, ref := range store.task.LocalResults {
					require.Equal(t, mimes[i], ref.ContentType)
					require.True(t, strings.HasSuffix(ref.Key, extensions[i]))
					downloaded, err := uploader.localStore.openResult(task.ID, i, ref, store.task.ResultExpiresAt)
					require.NoError(t, err)
					actual, err := io.ReadAll(downloaded.Reader)
					require.NoError(t, err)
					require.NoError(t, downloaded.Reader.Close())
					require.Equal(t, originals[i], actual)
					require.Equal(t, mimes[i], downloaded.ContentType)
				}
			} else {
				require.Equal(t, mimes, storage.types)
				require.Equal(t, originals, storage.originals)
				for i, key := range storage.keys {
					require.True(t, strings.HasSuffix(key, extensions[i]))
				}
			}
		})
	}
}

func TestUnexpectedSVGUsesOriginalXMLWorkspaceAndSafeHost(t *testing.T) {
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><path d="M0 0 ` + strings.Repeat("L1 1 ", 20000) + `"/></svg>`)
	_, mime, err := inspectImageOriginal(context.Background(), svg, 200<<20)
	require.NoError(t, err)
	require.Equal(t, ImageSVGContentType, mime)
	storage := &geminiTaskObjectStorage{url: "https://app.example.test/original.svg"}
	store := &imageTaskMemoryStore{}
	svc := NewImageTaskServiceWithUploader(store, NewImageResultUploader(storage, "images/", 0, nil), time.Hour, time.Minute)
	binding, err := svc.ResolveForSubmit()
	require.NoError(t, err)
	binding, err = binding.ForGemini(context.Background(), "api.example.test", "https://app.example.test", false)
	require.NoError(t, err)
	task, err := svc.CreateBound(context.Background(), ImageTaskOwner{UserID: 7, APIKeyID: 9}, binding)
	require.NoError(t, err)
	response := geminiTaskPayload(`{"inlineData":{"data":"`+base64.StdEncoding.EncodeToString(svg)+`"}}`, false)
	response.SVG = false
	require.NoError(t, svc.CompleteGeminiBound(context.Background(), task.ID, response, binding))
	require.Equal(t, ImageTaskStatusFailed, store.task.Status)
	require.Empty(t, storage.keys)
}

func TestInlineSVGUsesActualXMLWorkspaceWithSmallURLLimit(t *testing.T) {
	data := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><path d="M0 0 ` + strings.Repeat("L1 1 ", 10000) + `"/></svg>`)
	storage := &geminiTaskObjectStorage{url: "https://images.example.test/original.svg"}
	tasks := NewImageTaskServiceWithUploader(&imageTaskMemoryStore{}, NewImageResultUploader(storage, "images/", 1<<20, nil), time.Hour, time.Minute)
	binding, err := tasks.ResolveForSubmit()
	require.NoError(t, err)
	binding = binding.ForOriginalDelivery("api.example.test", "https://app.example.test")
	task, err := tasks.CreateBound(context.Background(), ImageTaskOwner{UserID: 7, APIKeyID: 9}, binding)
	require.NoError(t, err)
	raw := json.RawMessage(`{"data":[{"b64_json":"` + base64.StdEncoding.EncodeToString(data) + `"}]}`)
	require.NoError(t, tasks.CompleteBound(context.Background(), task.ID, 200, raw, binding))
	require.Equal(t, [][]byte{data}, storage.originals)
	require.Equal(t, []string{ImageSVGContentType}, storage.types)
}
func TestImageModerationRecognizesSVGBeyondInitialPrefix(t *testing.T) {
	data := []byte("<!--" + strings.Repeat(" ", 4096) + "-->" + geminiTaskSVG)
	upload := OpenAIImagesUpload{ContentType: "application/octet-stream", Data: data}
	require.Equal(t, "data:image/svg+xml;base64,"+base64.StdEncoding.EncodeToString(data), upload.ModerationDataURL())
}
