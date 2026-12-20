package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Exercise the existing task entry point, including the actual local download.
func TestImageOriginalDeliveryAcceptsMismatchedDeclaredType(t *testing.T) {
	data := pngBytes
	ctx := context.Background()
	for _, declared := range []string{"image/webp", "image/jpeg", "application/octet-stream", ""} {
		t.Run(declared, func(t *testing.T) {
			local, err := NewLocalImageStore(filepath.Join(t.TempDir(), "results"), "https://api.example.test/", 1<<20)
			require.NoError(t, err)
			t.Cleanup(local.Stop)
			store := &imageTaskMemoryStore{}
			requests := 0
			client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				requests++
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {declared}}, Body: io.NopCloser(bytes.NewReader(data))}, nil
			})}
			uploader := NewImageResultUploader(nil, "", 0, client)
			uploader.localStore = local
			svc := NewImageTaskServiceWithUploader(store, uploader, time.Hour, time.Minute)
			svc.localStore = local
			binding, err := svc.ResolveForSubmit()
			require.NoError(t, err)
			task, err := svc.CreateBound(ctx, ImageTaskOwner{UserID: 7, APIKeyID: 9}, binding)
			require.NoError(t, err)
			result := json.RawMessage(`{"data":[{"url":"https://example.test/image.webp"}]}`)
			require.NoError(t, svc.CompleteBound(ctx, task.ID, 200, result, binding))
			require.Equal(t, ImageTaskStatusCompleted, store.task.Status)
			require.Equal(t, 1, requests)
			ref := store.task.LocalResults[0]
			require.Equal(t, "image/png", ref.ContentType)
			require.Contains(t, ref.Key, ".png")
			download, err := local.openResult(task.ID, 0, ref, store.task.ResultExpiresAt)
			require.NoError(t, err)
			defer func() { require.NoError(t, download.Reader.Close()) }()
			actual, err := io.ReadAll(download.Reader)
			require.NoError(t, err)
			require.Equal(t, data, actual)
			require.Equal(t, "image/png", download.ContentType)
		})
	}
}

func TestImageOriginalDeliveryS3UsesActualType(t *testing.T) {
	data := pngBytes
	for _, source := range []string{"url", "data", "b64"} {
		t.Run(source, func(t *testing.T) {
			storage := &fakeImageStorage{}
			uploader := NewImageResultUploader(storage, "images/", 0, newStaticImageDownloadClient("image/webp", data))
			item := map[string]string{}
			switch source {
			case "url":
				item["url"] = "https://example.test/wrong.webp"
			case "data":
				item["url"] = "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(data)
			case "b64":
				item["b64_json"] = base64.StdEncoding.EncodeToString(data)
			}
			raw, err := json.Marshal(map[string]any{"data": []map[string]string{item}})
			require.NoError(t, err)
			_, err = uploader.Rewrite(context.Background(), "task", raw)
			require.NoError(t, err)
			require.Len(t, storage.saved, 1)
			require.Equal(t, "image/png", storage.saved[0].contentType)
			require.Equal(t, "images/task-0.png", storage.saved[0].key)
			require.Equal(t, data, storage.saved[0].data)
		})
	}
}

func TestImageGenerationAcceptsEmptyReferenceArray(t *testing.T) {
	body := []byte(`{"model":"compatible-image","prompt":"draw","images":[]}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = req
	parsed, err := (&OpenAIGatewayService{}).ParseOpenAIImagesRequest(c, body)
	require.NoError(t, err)
	require.Empty(t, parsed.InputImageURLs)
}

func TestVideoRelayAcceptsOtherImageDataURLTypes(t *testing.T) {
	req, failure := ParseVideoRelayRequest("application/json", []byte(`{"model":"fixture","prompt":"use reference","images":["data:image/avif;base64,YQ=="]}`))
	require.Nil(t, failure)
	task := &VideoRelayTask{UpstreamModel: "fixture", Seconds: 5, Resolution: "720p"}
	body, err := BuildVideoRelaySubmitBody(req, task, VideoRelayReferenceArrays)
	require.NoError(t, err)
	require.True(t, json.Valid(body))
	require.Contains(t, string(body), "data:image/avif;base64,YQ==")
}

func TestImageOriginalDeliveryExtendedFormats(t *testing.T) {
	for _, fixture := range []struct{ name, mime, ext string }{
		{"webp.webp", "image/webp", ".webp"},
		{"avif.avif", "image/avif", ".avif"},
		{"bmp.bmp", "image/bmp", ".bmp"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			data, err := os.ReadFile("../pkg/imagecontent/testdata/" + fixture.name)
			require.NoError(t, err)
			storage := &fakeImageStorage{}
			uploader := NewImageResultUploader(storage, "images/", 0, newStaticImageDownloadClient("image/png", data))
			_, err = uploader.Rewrite(context.Background(), "task", json.RawMessage(`{"data":[{"url":"https://example.test/image.png"}]}`))
			require.NoError(t, err)
			require.Len(t, storage.saved, 1)
			require.Equal(t, fixture.mime, storage.saved[0].contentType)
			require.Equal(t, "images/task-0"+fixture.ext, storage.saved[0].key)
			require.Equal(t, data, storage.saved[0].data)
		})
	}
}

func TestImageOriginalDeliveryRejectsNonImageContent(t *testing.T) {
	for _, payload := range [][]byte{nil, []byte("<html>error</html>"), []byte(`{"error":"denied"}`), pngBytes[:len(pngBytes)/2]} {
		storage := &fakeImageStorage{}
		uploader := NewImageResultUploader(storage, "images/", 0, newStaticImageDownloadClient("image/png", payload))
		_, err := uploader.Rewrite(context.Background(), "task", json.RawMessage(`{"data":[{"url":"https://example.test/image.png"}]}`))
		require.Error(t, err)
		require.Empty(t, storage.saved)
	}
}
func TestGeminiImageTaskAcceptsCommonRequestModalities(t *testing.T) {
	for _, body := range []string{
		`{"generation_config":{"response_modalities":[2],"image_config":{"task":"SVG_LAYERING"}}}`,
		`{"generationConfig":{"response_modalities":[2],"image_config":{"task":"SVG_LAYERING"}}}`,
		`{"generation_config":{"responseModalities":["IMAGE"],"imageConfig":{"task":"SVG_LAYERING"}}}`,
	} {
		svg, err := ValidateGeminiImageTaskRequest([]byte(body))
		require.NoError(t, err)
		require.True(t, svg)
	}
}
func TestImageMultipartModerationUsesActualType(t *testing.T) {
	upload := OpenAIImagesUpload{ContentType: "application/octet-stream", Data: pngBytes}
	require.Equal(t, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(pngBytes), upload.ModerationDataURL())
}
func TestBatchImageResultUsesRealMIMEAndLegacyOrder(t *testing.T) {
	png := base64.StdEncoding.EncodeToString(pngBytes)
	jpeg := base64.StdEncoding.EncodeToString(jpegBytes)
	payload := []byte(`{"key":"a","response":{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"application/octet-stream","data":"` + png + `"}},{"inlineData":{"mimeType":"image/png","data":"` + jpeg + `"}}]}}]}}`)
	got, err := ExtractBatchImagePartsFromResultLine(payload)
	require.NoError(t, err)
	require.Len(t, got.Images, 2)
	require.Equal(t, "image/jpeg", got.Images[0].MimeType)
	require.Equal(t, jpeg, got.Images[0].Base64Data)
	require.Equal(t, "image/png", got.Images[1].MimeType)
	require.Equal(t, png, got.Images[1].Base64Data)
}
func TestBatchImageReferenceAcceptsAdditionalImages(t *testing.T) {
	item := BatchImageSubmitItem{}
	for range 6 {
		item.ReferenceImages = append(item.ReferenceImages, BatchImageReferenceInput{MimeType: "image/png", Data: pngBytes})
	}
	count, _, err := normalizeBatchImageReferenceInputs("gemini-2.5-flash-image", &item)
	require.NoError(t, err)
	require.Equal(t, 6, count)
}

func TestSpeechRequestAllowsNewOutputFormat(t *testing.T) {
	parsed, err := ParseOpenAISpeechRequest([]byte(`{"model":"fixture","input":"test","voice":"v","response_format":"m4a"}`))
	require.NoError(t, err)
	require.Equal(t, "m4a", parsed.Format)
}
func TestGrokImagePreservesExplicitNewResolution(t *testing.T) {
	out, err := applyGrokImagineImageGeometry([]byte(`{"size":"1024x1024","resolution":"4k","aspect_ratio":"1:1"}`))
	require.NoError(t, err)
	require.Contains(t, string(out), `"resolution":"4k"`)
}

func TestReferenceMediaAllowsOtherValidAudioVideoTypes(t *testing.T) {
	in := ReferenceMediaCreate{ClientBatchID: "fixture", Files: []ReferenceMediaFile{{ContentType: "audio/flac", SizeBytes: 64}, {ContentType: "video/ogg", SizeBytes: 128}}}
	_, size, err := normalizeReferenceMediaCreate(&in)
	require.NoError(t, err)
	require.Equal(t, int64(192), size)
}
func TestCodexImageURLUsesActualOriginalType(t *testing.T) {
	raw := []byte(`{"b64_json":"` + base64.StdEncoding.EncodeToString(pngBytes) + `"}`)
	got := codexDirectImageURL(raw, "", "webp")
	require.Contains(t, string(got), "data:image/png;base64,")
}
func TestImageModerationExcludesUnrecognizedNonImage(t *testing.T) {
	parsed := &OpenAIImagesRequest{Uploads: []OpenAIImagesUpload{
		{ContentType: "text/plain", Data: []byte("provider error")},
		{ContentType: "application/octet-stream", Data: pngBytes},
	}}
	input := ExtractContentModerationInput(ContentModerationProtocolOpenAIImages, parsed.ModerationBody())
	require.Equal(t, []string{"data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)}, input.Images)
}

func TestSpeechOriginalUsesActualAudioMIME(t *testing.T) {
	m4a, err := os.ReadFile("testdata/media-original/m4a.m4a")
	require.NoError(t, err)
	for _, tc := range []struct {
		format, declared, actual string
		data                     []byte
	}{
		{"mp3", "audio/mpeg", "audio/wav", makeTestWAV()},
		{"m4a", "application/octet-stream", "audio/x-m4a", m4a},
		{"pcm", "application/octet-stream", "audio/wav", makeTestWAV()},
		{"pcm", "audio/pcm", "audio/x-m4a", m4a},
	} {
		t.Run(tc.format, func(t *testing.T) {
			upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {tc.declared}}, ContentLength: int64(len(tc.data)), Body: io.NopCloser(bytes.NewReader(tc.data))}}
			svc := &OpenAIGatewayService{cfg: &config.Config{RunMode: config.RunModeStandard}, httpUpstream: upstream}
			account := &Account{ID: 819, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 2, Credentials: map[string]any{"base_url": "https://fixture.invalid", "api_key": "fixture-bearer", "openai_capabilities": []string{"audio_speech"}}}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/speech", nil)
			raw := []byte(`{"model":"fixture","input":"test","voice":"v","response_format":"` + tc.format + `"}`)
			out, err := svc.ForwardOpenAISpeech(c.Request.Context(), c, account, raw, tc.format)
			require.NoError(t, err)
			defer out.Release()
			require.Equal(t, tc.actual, out.ContentType)
			require.Equal(t, tc.data, out.Audio)
		})
	}
}
func TestGrokMultipartPreservesExplicitImageParameters(t *testing.T) {
	for _, resolution := range []string{"", "2K", "4k"} {
		var raw bytes.Buffer
		writer := multipart.NewWriter(&raw)
		part, err := writer.CreateFormFile("image", "first.png")
		require.NoError(t, err)
		_, err = part.Write(pngBytes)
		require.NoError(t, err)
		require.NoError(t, writer.WriteField("image", "https://example.test/ref.png"))
		require.NoError(t, writer.WriteField("size", "1024x1024"))
		require.NoError(t, writer.WriteField("quality", "high"))
		require.NoError(t, writer.WriteField("output_format", "webp"))
		if resolution != "" {
			require.NoError(t, writer.WriteField("resolution", resolution))
		}
		require.NoError(t, writer.Close())
		out, _, err := prepareGrokMediaForwardBody(GrokMediaEndpointImagesEdits, raw.Bytes(), writer.FormDataContentType())
		require.NoError(t, err)
		out, err = applyGrokImagineImageGeometry(out)
		require.NoError(t, err)
		expected := map[string]string{"": "1k", "2K": "2k", "4k": "4k"}[resolution]
		require.Equal(t, expected, gjson.GetBytes(out, "resolution").String())
		require.Equal(t, "high", gjson.GetBytes(out, "quality").String())
		require.Equal(t, "webp", gjson.GetBytes(out, "output_format").String())
		require.Equal(t, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(pngBytes), gjson.GetBytes(out, "images.0.url").String())
		require.Equal(t, "https://example.test/ref.png", gjson.GetBytes(out, "images.1.url").String())
	}
}
