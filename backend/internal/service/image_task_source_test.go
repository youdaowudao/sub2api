//go:build !red_old

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/imagetaskref"
	"github.com/stretchr/testify/require"
)

type sourceTestStore struct {
	ImageTaskStore
	task  *ImageTaskRecord
	reads int
}

func (s *sourceTestStore) Get(context.Context, string) (*ImageTaskRecord, error) {
	s.reads++
	if s.task == nil {
		return nil, ErrImageTaskNotFound
	}
	return s.task, nil
}

type sourceTestTransport func(*http.Request) (*http.Response, error)

func (f sourceTestTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestImageTaskSourceResolvesPublishedS3IndicesAndExpiry(t *testing.T) {
	const id = "imgtask_0123456789abcdef0123456789abcdef"
	now := time.Now().UTC().Truncate(time.Second)
	signedAddress := fmt.Sprintf("https://image.example.test/photos%s-1.png?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Date=%s&X-Amz-Expires=3600",
		id, now.Format("20060102T150405Z"))
	task := &ImageTaskRecord{ID: id, UserID: 7, APIKeyID: 9, Status: ImageTaskStatusCompleted,
		ExpiresAt: now.Add(24 * time.Hour).Unix()}
	task.Result = json.RawMessage(fmt.Sprintf(`{"data":[{"url":%q},{"url":"https://image.example.test/images/%s-3.webp"}]}`, signedAddress, id))
	owner := ImageTaskOwner{UserID: 7, APIKeyID: 9}
	refs := []imagetaskref.Reference{{Key: imagetaskref.Key{TaskID: id, Index: 0}}, {Key: imagetaskref.Key{TaskID: id, Index: 1}}}
	store := &sourceTestStore{task: task}
	svc := NewImageTaskService(store)
	ctx := context.Background()

	sources, err := svc.ResolveImageTaskSources(ctx, owner, refs)
	require.NoError(t, err)
	require.Equal(t, 1, store.reads)
	require.Equal(t, signedAddress, sources[0].url.String(), "public index zero must preserve the actual object index one")
	require.Equal(t, now.Add(time.Hour).Unix(), sources[0].expiresAt)
	require.Equal(t, task.ExpiresAt, sources[1].expiresAt)
	require.NotEmpty(t, task.Result, "resolving sources must not mutate the original record")

	withBudget, release := httputil.WithRequestBodyMemoryBudget(ctx, httputil.NewBodyMemoryBudget(1<<20))
	defer release()
	view, err := svc.Get(withBudget, owner, id)
	require.NoError(t, err)
	require.Equal(t, now.Add(time.Hour).Unix(), view.ReferenceExpiresAt)
	view, err = svc.Get(ctx, owner, id)
	require.NoError(t, err)
	require.Zero(t, view.ReferenceExpiresAt)
	task.StorageKind = imageTaskStorageGeminiS3
	_, err = svc.ResolveImageTaskSources(ctx, owner, refs)
	require.NoError(t, err)
	_, err = svc.ResolveImageTaskSources(ctx, ImageTaskOwner{UserID: 7, APIKeyID: 10}, refs)
	var sourceErr *ImageTaskSourceError
	require.ErrorAs(t, err, &sourceErr)
	require.Equal(t, "image_source_not_found", sourceErr.Code)

	task.StorageKind = ""
	task.Status = ImageTaskStatusProcessing
	task.ExecutionUntil = now.Add(-time.Minute).UnixMilli()
	_, err = svc.ResolveImageTaskSources(ctx, owner, refs)
	require.ErrorAs(t, err, &sourceErr)
	require.Equal(t, "image_source_not_completed", sourceErr.Code)
	require.Equal(t, ImageTaskStatusProcessing, task.Status, "the read-only source path must not time out or write the task")
}

func TestImageTaskObjectReadsOneStoredAddressWithoutRedirect(t *testing.T) {
	const id = "imgtask_0123456789abcdef0123456789abcdef"
	task := &ImageTaskRecord{ID: id, ExpiresAt: time.Now().Add(time.Hour).Unix(), Status: ImageTaskStatusCompleted}
	ref := imagetaskref.Reference{Key: imagetaskref.Key{TaskID: id, Index: 0}}
	signedAddress := "https://images.example.test/folder/" + id + "-2.png?X-Amz-Signature=synthetic"
	source, ok := imageTaskSourceLocation(task, ref, imageTaskResultItem{URL: signedAddress})
	require.True(t, ok)
	for _, tc := range []struct {
		status int
		code   string
	}{
		{200, ""}, {302, "image_source_not_reusable"}, {403, "image_source_unavailable"}, {404, "image_source_gone"},
	} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			calls := 0
			client := *imageTaskSourceHTTPClient()
			client.Transport = sourceTestTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				require.Equal(t, signedAddress, req.URL.String())
				require.Equal(t, http.MethodGet, req.Method)
				require.Empty(t, req.Header.Get("Referer"))
				require.Empty(t, req.Header.Get("Authorization"))
				response := &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader("original")), ContentLength: 8, Header: make(http.Header)}
				if tc.status == 302 {
					response.Header.Set("Location", "https://elsewhere.example.test/fixture")
				}
				return response, nil
			})
			data, err := readImageTaskObject(context.Background(), &client, source, 8)
			require.Equal(t, 1, calls)
			if tc.code == "" {
				require.NoError(t, err)
				require.Equal(t, "original", string(data))
				return
			}
			var sourceErr *ImageTaskSourceError
			require.ErrorAs(t, err, &sourceErr)
			require.Equal(t, tc.code, sourceErr.Code)
			require.NotContains(t, err.Error(), "https://")
		})
	}
	for _, invalid := range []string{
		"http://image.example.test/" + id + "-2.png",
		"https://127.0.0.1/" + id + "-2.png",
		"https://user@image.example.test/" + id + "-2.png",
		"https://image.example.test/" + id + "-2.png/",
		"https://image.example.test/unrelated-2.png",
	} {
		_, ok := imageTaskSourceLocation(task, ref, imageTaskResultItem{URL: invalid})
		require.False(t, ok, invalid)
	}
}

func TestImageTaskSourceRetainsStoredSVGUnderSmallerUploadLimit(t *testing.T) {
	const id = "imgtask_0123456789abcdef0123456789abcdef"
	root := filepath.Join(t.TempDir(), "images")
	local, err := NewLocalImageStore(root, "https://images.example.test", 1<<20)
	require.NoError(t, err)
	t.Cleanup(local.Stop)
	image := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><path d="M 0 0 ` + strings.Repeat("L 1 1 ", 10000) + `"/></svg>`)
	require.NoError(t, os.Mkdir(filepath.Join(root, id), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, id, "0.svg"), image, 0o600))
	svc := &ImageTaskService{localStore: local}
	source := ImageTaskSource{
		ref:       imagetaskref.Reference{Key: imagetaskref.Key{TaskID: id}},
		local:     &LocalImageReference{Key: id + "/0.svg", ContentType: ImageSVGContentType, SizeBytes: int64(len(image))},
		expiresAt: time.Now().Add(time.Hour).Unix(),
	}
	ctx, release := httputil.WithRequestBodyMemoryBudget(context.Background(), httputil.NewBodyMemoryBudget(64<<20))
	defer release()
	got, err := svc.ReadImageTaskSource(ctx, source, 1<<20)
	require.NoError(t, err)
	require.Equal(t, ImageSVGContentType, got.MIME)
	require.Equal(t, image, got.Data)
}
