package imagetaskref

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/textproto"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/stretchr/testify/require"
)

const referenceFixture = `{"task_id":"imgtask_0123456789abcdef0123456789abcdef","index":2}`

func TestGeminiReferenceRestoresImagesAndMetadataInPlace(t *testing.T) {
	raw := []byte(`   {"contents":[{"role":"model","parts":[{"text":"history"}]},{"parts":[
		{"image_metadata":{"reference_type":"BASE_IMAGE"},"taskImage":` + referenceFixture + `,"thoughtSignature":"fixture"},
		{"inlineData":{"mimeType":"image/png","data":"bWFzaw=="},"imageMetadata":{"referenceType":"MASK"}},
		{"taskImage":` + referenceFixture + `},{"text":"edit"}]}],
		"generationConfig":{"responseModalities":["IMAGE"]}}`)
	budget := httputil.NewBodyMemoryBudget(1 << 20)
	ctx, release := httputil.WithRequestBodyMemoryBudget(context.Background(), budget)
	defer release()
	scope, releaseScope := httputil.WithRequestBodyMemoryScope(ctx)
	defer releaseScope()

	plan, err := Parse(scope, JSON, raw)
	require.NoError(t, err)
	require.Len(t, plan.Sources(), 1)
	calls := 0
	original := []byte("original")
	load := func(context.Context, int, int64) (Image, error) {
		calls++
		return Image{Data: original, MIME: "image/png", Extension: ".png"}, nil
	}
	got, mediaType, err := plan.Materialize(scope, ctx, 1<<20, 0, load)
	require.NoError(t, err)
	require.Equal(t, "application/json", mediaType)
	require.Equal(t, 1, calls)
	want := strings.ReplaceAll(string(raw), `"taskImage":`+referenceFixture,
		`"inlineData":{"mimeType":"image/png","data":"`+base64.StdEncoding.EncodeToString(original)+`"}`)
	require.True(t, json.Valid(got))
	require.Equal(t, want, string(got))
	require.Equal(t, len(got), cap(got))
	releaseScope()
	require.Equal(t, int64(len(got)), budget.Snapshot().Used)
}

func TestMultipartReferenceRetainsLocalImageAndMaskHeaders(t *testing.T) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	require.NoError(t, writer.WriteField("model", "gpt-image-2"))
	for _, input := range []struct{ name, filename, mimeType, data string }{
		{"image[]", "", JSON, referenceFixture},
		{"image[]", "local.png", "image/png", "local-image"},
		{"mask", "mask.png", "image/png", "local-mask"},
		{"image[2]", "", JSON, referenceFixture},
	} {
		header := make(textproto.MIMEHeader)
		params := map[string]string{"name": input.name}
		if input.filename != "" {
			params["filename"] = input.filename
			header.Set("X-Image-Width", "1024")
		}
		header.Set("Content-Disposition", mime.FormatMediaType("form-data", params))
		header.Set("Content-Type", input.mimeType)
		part, err := writer.CreatePart(header)
		require.NoError(t, err)
		_, err = io.WriteString(part, input.data)
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	ctx := context.Background()
	plan, err := Parse(ctx, Multipart+"; boundary="+writer.Boundary(), body.Bytes())
	require.NoError(t, err)
	require.Len(t, plan.Sources(), 1)
	calls := 0
	got, mediaType, err := plan.Materialize(ctx, ctx, 1<<20, 50<<20, func(context.Context, int, int64) (Image, error) {
		calls++
		return Image{Data: []byte("original"), MIME: "image/png", Extension: ".png"}, nil
	})
	require.NoError(t, err)
	require.Equal(t, 1, calls)
	kind, params, err := mime.ParseMediaType(mediaType)
	require.NoError(t, err)
	require.Equal(t, "multipart/form-data", kind)
	read := multipart.NewReader(bytes.NewReader(got), params["boundary"])
	for _, want := range []struct{ name, filename, width, data string }{
		{"model", "", "", "gpt-image-2"},
		{"image[]", "reference-0.png", "", "original"},
		{"image[]", "local.png", "1024", "local-image"},
		{"mask", "mask.png", "1024", "local-mask"},
		{"image[2]", "reference-1.png", "", "original"},
	} {
		part, err := read.NextPart()
		require.NoError(t, err)
		data, err := io.ReadAll(part)
		require.NoError(t, err)
		require.Equal(t, want.name, part.FormName())
		require.Equal(t, want.filename, part.FileName())
		require.Equal(t, want.width, part.Header.Get("X-Image-Width"))
		require.Equal(t, want.data, string(data))
	}
	_, err = read.NextPart()
	require.ErrorIs(t, err, io.EOF)
}

func TestImageReferenceRejectsAmbiguityAndBodyGrowth(t *testing.T) {
	for _, part := range []string{
		`{"taskImage":` + referenceFixture + `,"inline_data":{}}`,
		`{"taskImage":` + strings.Replace(referenceFixture, `"index":2`, `"index":null`, 1) + `}`,
		`{"taskImage":` + strings.Replace(referenceFixture, `"index":2`, `"index":2,"index":2`, 1) + `}`,
		`{"taskImage":` + strings.Replace(referenceFixture, `"index":2`, `"index":2.0`, 1) + `}`,
		`{"taskImage":` + strings.Replace(referenceFixture, `"index":2`, `"index":2,"sha256":null`, 1) + `}`,
		`{"text":"ordinary"}`,
	} {
		_, err := Parse(context.Background(), JSON, []byte(fmt.Sprintf(`{"contents":[{"parts":[%s]}]}`, part)))
		require.ErrorIs(t, err, ErrInvalid, part)
	}
	for _, field := range []string{"systemInstruction", "system_instruction"} {
		raw := []byte(fmt.Sprintf(`{"contents":[{"parts":[{"taskImage":%s}]}],%q:{"parts":[{"taskImage":%s}]}}`,
			referenceFixture, field, referenceFixture))
		_, err := Parse(context.Background(), JSON, raw)
		require.ErrorIs(t, err, ErrInvalid, field)
	}

	raw := []byte(`{"contents":[{"parts":[{"taskImage":` + referenceFixture + `}]}]}`)
	ctx := context.Background()
	plan, err := Parse(ctx, JSON, raw)
	require.NoError(t, err)
	load := func(_ context.Context, _ int, limit int64) (Image, error) {
		require.Less(t, limit, int64(64))
		return Image{MIME: "image/png", Data: bytes.Repeat([]byte{'a'}, 16)}, nil
	}
	_, _, err = plan.Materialize(ctx, ctx, 64, 0, load)
	require.ErrorIs(t, err, ErrTooLarge, "include JSON wrapping as well as base64")
}

func TestImageReferenceCancellationStopsFurtherSourcesAndReleasesBuffers(t *testing.T) {
	body := []byte(`{"contents":[{"parts":[{"taskImage":` + referenceFixture +
		`},{"taskImage":` + strings.Replace(referenceFixture, `"index":2`, `"index":3`, 1) + `}]}]}`)
	budget := httputil.NewBodyMemoryBudget(1 << 20)
	ctx, release := httputil.WithRequestBodyMemoryBudget(context.Background(), budget)
	defer release()
	cancelled, cancel := context.WithCancel(ctx)
	defer cancel()
	scope, releaseScope := httputil.WithRequestBodyMemoryScope(cancelled)
	defer releaseScope()
	plan, err := Parse(scope, JSON, body)
	require.NoError(t, err)
	calls := 0
	_, _, err = plan.Materialize(scope, ctx, 1<<20, 0, func(ctx context.Context, _ int, _ int64) (Image, error) {
		calls++
		require.NoError(t, httputil.ReserveRequestBodyMemory(ctx, 32))
		cancel()
		return Image{Data: []byte("fixture"), MIME: "image/png"}, nil
	})
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, 1, calls)
	releaseScope()
	require.Zero(t, budget.Snapshot().Used)
}
