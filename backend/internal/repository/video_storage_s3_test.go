//go:build unit && !red_old

package repository

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func TestS3VideoStoragePrivateMethods(t *testing.T) {
	const key = "images/videos/0123456789abcdef0123456789abcdef.mp4"
	const owner = "fixture-owner"
	video := []byte{0, 0, 0, 16, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0, 1, 2, 3}
	var mu sync.Mutex
	methods := []string{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		methods = append(methods, r.Method)
		mu.Unlock()
		assert.Equal(t, "/fixture-bucket/"+key, r.URL.Path)
		assert.Empty(t, r.URL.Query().Get("X-Amz-Signature"), "no presigned URLs")
		if r.Method == http.MethodPut {
			assert.Equal(t, "video/mp4", r.Header.Get("Content-Type"))
			assert.Equal(t, owner, r.Header.Get("x-amz-meta-sub2api-video-owner"))
			assert.Equal(t, strconv.Itoa(len(video)), r.Header.Get("x-amz-meta-sub2api-video-size"))
			assert.Empty(t, r.Header.Get("x-amz-acl"), "the adapter must not request a public ACL")
			assert.Equal(t, int64(len(video)), r.ContentLength)
			got, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.Equal(t, video, got)
			w.Header().Set("x-amz-version-id", "fixture-version")
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.Method == http.MethodDelete {
			assert.Equal(t, "fixture-version", r.URL.Query().Get("versionId"))
			w.Header().Set("x-amz-version-id", "fixture-version")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("x-amz-meta-sub2api-video-owner", owner)
		w.Header().Set("x-amz-meta-sub2api-video-size", strconv.Itoa(len(video)))
		w.Header().Set("x-amz-version-id", "fixture-version")
		if r.Method == http.MethodHead {
			assert.Empty(t, r.URL.Query().Get("versionId"))
			w.Header().Set("Content-Length", strconv.Itoa(len(video)))
			w.WriteHeader(http.StatusOK)
			return
		}
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "fixture-version", r.URL.Query().Get("versionId"))
		if r.Header.Get("Range") == "bytes=8-11" {
			w.Header().Set("Content-Range", "bytes 8-11/16")
			w.Header().Set("Content-Length", "4")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(video[8:12])
			return
		}
		assert.Empty(t, r.Header.Get("Range"))
		w.Header().Set("Content-Length", strconv.Itoa(len(video)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(video)
	}))
	defer server.Close()

	ctx := context.Background()
	store, err := NewS3ImageStorage(ctx, &config.ImageStorageConfig{
		Endpoint: server.URL, Bucket: "fixture-bucket", Region: "auto",
		AccessKeyID: "fixture-ak", SecretAccessKey: "fixture-sk", ForcePathStyle: true,
		PublicBaseURL: "https://public-images.example.invalid",
	})
	require.NoError(t, err)
	file, err := os.CreateTemp(t.TempDir(), "video-*.mp4")
	require.NoError(t, err)
	defer func() { _ = file.Close() }()
	_, err = file.Write(video)
	require.NoError(t, err)

	version, err := store.PutFile(ctx, key, owner, file, int64(len(video)))
	require.NoError(t, err)
	require.Equal(t, "fixture-version", version)
	head, err := store.Head(ctx, key)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, head.Status)
	require.Equal(t, int64(len(video)), head.Length)
	require.Equal(t, owner, head.Marker)
	require.Equal(t, "16", head.SizeMetadata)
	require.Equal(t, version, head.Version)
	require.Equal(t, "video/mp4", head.ContentType)
	require.Empty(t, head.ContentEncoding)
	require.Nil(t, head.Body)

	for _, tc := range []struct {
		byteRange, contentRange string
		status                  int
		data                    []byte
	}{
		{"", "", http.StatusOK, video},
		{"bytes=8-11", "bytes 8-11/16", http.StatusPartialContent, video[8:12]},
	} {
		obj, err := store.Open(ctx, key, version, tc.byteRange)
		require.NoError(t, err)
		got, readErr := io.ReadAll(obj.Body)
		closeErr := obj.Body.Close()
		require.NoError(t, readErr)
		require.NoError(t, closeErr)
		require.Equal(t, tc.data, got)
		require.Equal(t, tc.status, obj.Status)
		require.Equal(t, int64(len(tc.data)), obj.Length)
		require.Equal(t, tc.contentRange, obj.ContentRange)
		require.Equal(t, "video/mp4", obj.ContentType)
		require.Equal(t, owner, obj.Marker)
		require.Equal(t, "16", obj.SizeMetadata, "range metadata describes the full object")
		require.Equal(t, version, obj.Version)
	}
	require.NoError(t, store.Delete(ctx, key, version))
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, []string{"PUT", "HEAD", "GET", "GET", "DELETE"}, methods)
}

func TestS3VideoStorageDeleteMarkersAndObjectErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/fixture-bucket/marker":
			assert.Empty(t, r.URL.Query().Get("versionId"))
			w.Header().Set("x-amz-delete-marker", "true")
			w.Header().Set("x-amz-version-id", "delete-marker")
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusNotFound)
			} else {
				w.WriteHeader(http.StatusNoContent)
			}
		case "/fixture-bucket/missing":
			w.WriteHeader(http.StatusNotFound)
			if r.Method != http.MethodHead {
				_, _ = io.WriteString(w, "<Error><Code>NoSuchKey</Code></Error>")
			}
		case "/fixture-bucket/wrong-size":
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("Content-Length", "8")
			w.Header().Set("x-amz-meta-sub2api-video-size", "30")
			w.Header().Set("x-amz-meta-sub2api-video-owner", "different-owner")
			if r.Method == http.MethodGet {
				w.Header().Set("Content-Range", "bytes 8-15/32")
				w.WriteHeader(http.StatusPartialContent)
				_, _ = io.WriteString(w, "12345678")
			} else {
				w.WriteHeader(http.StatusOK)
			}
		default:
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, "<Error><Code>AccessDenied</Code></Error>")
		}
	}))
	defer server.Close()

	ctx := context.Background()
	store, err := NewS3ImageStorage(ctx, &config.ImageStorageConfig{
		Endpoint: server.URL, Bucket: "fixture-bucket", Region: "auto",
		AccessKeyID: "fixture-ak", SecretAccessKey: "fixture-sk", ForcePathStyle: true,
	})
	require.NoError(t, err)
	_, err = store.Head(ctx, "marker")
	require.ErrorIs(t, err, service.ErrVideoStorageVersionUnknown)
	require.ErrorIs(t, store.Delete(ctx, "marker", ""), service.ErrVideoStorageVersionUnknown)
	_, err = store.Head(ctx, "missing")
	require.ErrorIs(t, err, service.ErrVideoStorageNotFound)
	require.NoError(t, store.Delete(ctx, "missing", ""))
	err = store.Delete(ctx, "denied", "")
	require.Error(t, err)
	require.NotErrorIs(t, err, service.ErrVideoStorageNotFound)
	require.NotErrorIs(t, err, service.ErrVideoStorageVersionUnknown)
	require.Equal(t, "video storage request failed", err.Error())

	// The service owns the expected size / marker checks. The real adapter must
	// return conflicting metadata verbatim rather than deriving either field
	// from the requested task or requested byte range.
	head, err := store.Head(ctx, "wrong-size")
	require.NoError(t, err)
	require.Equal(t, int64(8), head.Length)
	require.Equal(t, "30", head.SizeMetadata)
	require.Equal(t, "different-owner", head.Marker)
	part, err := store.Open(ctx, "wrong-size", "", "bytes=8-15")
	require.NoError(t, err)
	defer func() { _ = part.Body.Close() }()
	require.Equal(t, http.StatusPartialContent, part.Status)
	require.Equal(t, int64(8), part.Length)
	require.Equal(t, "bytes 8-15/32", part.ContentRange)
	require.Equal(t, "30", part.SizeMetadata)
	require.Equal(t, "different-owner", part.Marker)
}

// Only this fixture supplies the settings repo and local HTTP transport. The
// production factory, AWS signer, metadata parser and endpoint resolution run.
type videoStorageSettingsFixture struct {
	service.SettingRepository
	value    string
	revision time.Time
}

func (r *videoStorageSettingsFixture) GetValue(_ context.Context, key string) (string, error) {
	if key != "image_storage_config" || r.value == "" {
		return "", service.ErrSettingNotFound
	}
	return r.value, nil
}

func (r *videoStorageSettingsFixture) Get(ctx context.Context, key string) (*service.Setting, error) {
	value, err := r.GetValue(ctx, key)
	if err != nil {
		return nil, err
	}
	return &service.Setting{Key: key, Value: value, UpdatedAt: r.revision}, nil
}

func (r *videoStorageSettingsFixture) CompareAndSetImageStorageConfig(_ context.Context, expected *time.Time, revision time.Time, value string) (bool, error) {
	if (r.value != "") != (expected != nil) || expected != nil && !expected.Equal(r.revision) {
		return false, nil
	}
	r.value, r.revision = value, revision
	return true, nil
}

func (r *videoStorageSettingsFixture) Set(_ context.Context, key, value string) error {
	if key == "image_storage_config" {
		r.value = value
	}
	return nil
}

type videoFixtureEncryptor struct{}

func (videoFixtureEncryptor) Encrypt(v string) (string, error) { return "enc:" + v, nil }
func (videoFixtureEncryptor) Decrypt(v string) (string, error) {
	return strings.TrimPrefix(v, "enc:"), nil
}

func TestVideoStorageResolverUsesRotatedSDKCredentialsAndPathStyle(t *testing.T) {
	type observedRequest struct {
		host, path, authorization string
	}
	var mu sync.Mutex
	requests := []observedRequest{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, observedRequest{r.Host, r.URL.Path, r.Header.Get("Authorization")})
		mu.Unlock()
		assert.Equal(t, http.MethodHead, r.Method)
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Length", "16")
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	localURL, err := url.Parse(server.URL)
	require.NoError(t, err)

	// Resolve the SDK's requested endpoint to the isolated local server; this
	// lets the actual SDK distinguish virtual-hosted and path-style requests,
	// without a DNS dependency or any call to a live bucket.
	dialer := &net.Dialer{}
	transport := &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, localURL.Host)
	}}
	defer transport.CloseIdleConnections()
	httpClient := &http.Client{Transport: transport}

	ctx := context.Background()
	built := 0
	factory := func(ctx context.Context, cfg *config.ImageStorageConfig) (service.ImageStorage, error) {
		store, err := NewS3ImageStorage(ctx, cfg)
		if err != nil {
			return nil, err
		}
		// Override transport only: retain the production credentials, endpoint,
		// path mode, signer, checksum and middleware from the real client.
		options := store.client.Options()
		options.HTTPClient = httpClient
		store.client = s3.New(options)
		built++
		return store, nil
	}
	repo := &videoStorageSettingsFixture{}
	encryptor := videoFixtureEncryptor{}
	backup := service.NewBackupService(repo, &config.Config{Totp: config.TotpConfig{EncryptionKeyConfigured: true}}, encryptor, nil, nil)
	settings := service.NewImageStorageSettingService(repo, encryptor, backup, factory, config.ImageStorageConfig{})
	input := service.ImageStorageSettings{
		VideoStorageEnabled: true, Endpoint: "http://storage.example.invalid",
		Region: "auto", Bucket: "fixture-bucket", Prefix: "images/",
		AccessKeyID: "fixture-old-ak", SecretAccessKey: "fixture-old-sk", ForcePathStyle: true,
	}
	_, err = settings.Update(ctx, input)
	require.NoError(t, err)
	first, err := settings.LoadVideoStorage(ctx)
	require.NoError(t, err)
	require.True(t, first.Enabled)
	_, err = first.Store.Head(ctx, "images/videos/one.mp4")
	require.NoError(t, err)

	input.AccessKeyID, input.SecretAccessKey = "fixture-new-ak", "fixture-new-sk"
	_, err = settings.Update(ctx, input)
	require.NoError(t, err)
	second, err := settings.LoadVideoStorage(ctx)
	require.NoError(t, err)
	require.Equal(t, first.Target, second.Target, "same endpoint/region/bucket allow credential rotation")
	require.NotSame(t, first.Store, second.Store)
	_, err = second.Store.Head(ctx, "images/videos/two.mp4")
	require.NoError(t, err)

	input.ForcePathStyle = false
	_, err = settings.Update(ctx, input)
	require.NoError(t, err)
	third, err := settings.LoadVideoStorage(ctx)
	require.NoError(t, err)
	require.Equal(t, first.Target, third.Target)
	require.NotSame(t, second.Store, third.Store)
	_, err = third.Store.Head(ctx, "images/videos/three.mp4")
	require.NoError(t, err)

	// Reloading the identical effective config after saving the same values
	// (including the old encrypted secret) must reuse that SDK client.
	input.SecretAccessKey = ""
	_, err = settings.Update(ctx, input)
	require.NoError(t, err)
	fourth, err := settings.LoadVideoStorage(ctx)
	require.NoError(t, err)
	require.Same(t, third.Store, fourth.Store)
	require.Equal(t, 3, built)
	_, err = fourth.Store.Head(ctx, "images/videos/four.mp4")
	require.NoError(t, err)
	var db service.ImageStorageSettings
	require.NoError(t, json.Unmarshal([]byte(repo.value), &db))
	require.Equal(t, "enc:fixture-new-sk", db.SecretAccessKey)

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, requests, 4)
	require.Equal(t, "storage.example.invalid", requests[0].host)
	require.Equal(t, "/fixture-bucket/images/videos/one.mp4", requests[0].path)
	require.True(t, strings.Contains(requests[0].authorization, "Credential=fixture-old-ak/"))
	require.Equal(t, "storage.example.invalid", requests[1].host)
	require.Equal(t, "/fixture-bucket/images/videos/two.mp4", requests[1].path)
	require.True(t, strings.Contains(requests[1].authorization, "Credential=fixture-new-ak/"))
	require.Equal(t, "fixture-bucket.storage.example.invalid", requests[2].host)
	require.Equal(t, "/images/videos/three.mp4", requests[2].path)
	require.True(t, strings.Contains(requests[2].authorization, "Credential=fixture-new-ak/"))
	require.Equal(t, "fixture-bucket.storage.example.invalid", requests[3].host)
	require.Equal(t, "/images/videos/four.mp4", requests[3].path)
}
