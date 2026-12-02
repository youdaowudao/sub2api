//go:build unit && !red_old

package repository

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/stretchr/testify/require"
)

func TestReferenceMediaS3PresignsExactConstraints(t *testing.T) {
	cfg := service.DefaultReferenceMediaConfig()
	cfg.Endpoint = "https://synthetic.r2.cloudflarestorage.com"
	cfg.Bucket = "synthetic-bucket"
	cfg.AccessKeyID = "synthetic-access"
	cfg.SecretAccessKey = "synthetic-secret"
	store, err := ProvideReferenceMediaStoreFactory()(context.Background(), cfg)
	require.NoError(t, err)
	it := service.ReferenceMediaItem{ObjectKey: "reference-media/synthetic", ReferenceMediaFile: service.ReferenceMediaFile{SizeBytes: 220000000, ContentType: "video/mp4"}}
	put, err := store.PresignPut(context.Background(), it, 15*time.Minute)
	require.NoError(t, err)
	require.Equal(t, http.MethodPut, put.Method)
	u, err := url.Parse(put.URL)
	require.NoError(t, err)
	require.Equal(t, "https", u.Scheme)
	require.Equal(t, "/synthetic-bucket/reference-media/synthetic", u.Path)
	require.Equal(t, "content-length;content-type;host;if-none-match", u.Query().Get("X-Amz-SignedHeaders"))
	require.Equal(t, "900", u.Query().Get("X-Amz-Expires"))
	require.Equal(t, map[string]string{"Content-Type": "video/mp4", "If-None-Match": "*"}, put.Headers)
	get, err := store.PresignGet(context.Background(), it.ObjectKey, time.Hour)
	require.NoError(t, err)
	u, err = url.Parse(get)
	require.NoError(t, err)
	require.Equal(t, "3600", u.Query().Get("X-Amz-Expires"))
	require.NotEmpty(t, u.Query().Get("X-Amz-Signature"))
}
func TestReferenceMediaS3MetadataAndPartialDelete(t *testing.T) {
	var calls atomic.Int32
	var bucketFails atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch {
		case r.Method == http.MethodHead && (r.URL.Path == "/fixture" || r.URL.Path == "/fixture/"):
			if bucketFails.Load() {
				w.WriteHeader(503)
			} else {
				w.WriteHeader(200)
			}
		case r.Method == http.MethodHead && r.URL.Path == "/fixture/reference-media/key":
			w.Header().Set("Content-Length", "60000000")
			w.Header().Set("Content-Type", "audio/wav")
			w.WriteHeader(200)
		case r.Method == http.MethodHead && r.URL.Path == "/fixture/reference-media/missing":
			w.WriteHeader(404)
		case r.Method == http.MethodPost:
			w.Header().Set("Content-Type", "application/xml")
			_, _ = fmt.Fprint(w, `<DeleteResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Deleted><Key>reference-media/key</Key></Deleted><Error><Key>reference-media/failed</Key><Code>AccessDenied</Code></Error></DeleteResult>`)
		default:
			w.WriteHeader(503)
		}
	}))
	defer srv.Close()
	client, err := newS3Client(context.Background(), s3ClientParams{Endpoint: srv.URL, Region: "auto", AccessKeyID: "synthetic", SecretAccessKey: "synthetic", ForcePathStyle: true, RetryMaxAttempts: 1})
	require.NoError(t, err)
	store := &referenceMediaS3{client: client, presign: s3.NewPresignClient(client), bucket: "fixture"}
	obj, found, err := store.Head(context.Background(), "reference-media/key")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, int64(60000000), obj.Size)
	_, found, err = store.Head(context.Background(), "reference-media/missing")
	require.NoError(t, err)
	require.False(t, found)
	_, _, err = store.Head(context.Background(), "reference-media/failure")
	require.Error(t, err)
	require.Equal(t, int32(3), calls.Load())
	deleted, err := store.Delete(context.Background(), []string{"reference-media/key", "reference-media/failed"})
	require.NoError(t, err)
	require.True(t, deleted["reference-media/key"])
	require.False(t, deleted["reference-media/failed"])
	require.Equal(t, int32(4), calls.Load())
	require.NoError(t, store.HeadBucket(context.Background()))
	require.Equal(t, int32(5), calls.Load())
	bucketFails.Store(true)
	require.Error(t, store.HeadBucket(context.Background()))
	require.Equal(t, int32(6), calls.Load())
}
