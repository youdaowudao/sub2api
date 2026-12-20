//go:build unit && !red_old

package repository

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/stretchr/testify/require"
)

type geminiObjectHTTPClient func(*http.Request) (*http.Response, error)

func (f geminiObjectHTTPClient) Do(req *http.Request) (*http.Response, error) { return f(req) }

func TestS3GeminiSVGUsesOriginalTypeAndAttachment(t *testing.T) {
	ctx := context.Background()
	calls := 0
	const svg = `<svg xmlns="http://www.w3.org/2000/svg"><g/></svg>`
	client := s3.New(s3.Options{
		BaseEndpoint: aws.String("https://images.example.invalid"), UsePathStyle: true, Region: "us-east-1",
		Credentials: credentials.NewStaticCredentialsProvider("synthetic-access", "synthetic-secret", ""),
		HTTPClient: geminiObjectHTTPClient(func(req *http.Request) (*http.Response, error) {
			calls++
			require.Equal(t, http.MethodPut, req.Method)
			require.Equal(t, service.ImageSVGContentType, req.Header.Get("Content-Type"))
			require.Equal(t, `attachment; filename="image.svg"`, req.Header.Get("Content-Disposition"))
			body, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.Equal(t, svg, string(body))
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
		}),
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
	})
	store := &S3ImageStorage{client: client, bucket: "images", presignExpiry: time.Hour}
	download, err := store.DownloadURL(ctx, "original.svg")
	require.NoError(t, err)
	require.Zero(t, calls)
	require.True(t, strings.HasPrefix(download, "https://images.example.invalid/images/original.svg?"))
	address, err := store.Save(ctx, "original.svg", service.ImageSVGContentType, []byte(svg))
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(address, "https://images.example.invalid/images/original.svg?"))
	require.Equal(t, 1, calls)
	store.publicBaseURL = "https://cdn.example.invalid/assets"
	address, err = store.DownloadURL(ctx, "original.svg")
	require.NoError(t, err)
	require.Equal(t, "https://cdn.example.invalid/assets/original.svg", address)
	require.Equal(t, 1, calls)
}

func TestS3ImageUploaderPreservesAVIFOriginal(t *testing.T) {
	original, err := os.ReadFile("../pkg/imagecontent/testdata/avif.avif")
	require.NoError(t, err)
	calls := 0
	client := s3.New(s3.Options{
		BaseEndpoint: aws.String("https://images.example.invalid"), UsePathStyle: true, Region: "us-east-1",
		Credentials: credentials.NewStaticCredentialsProvider("synthetic-access", "synthetic-secret", ""),
		HTTPClient: geminiObjectHTTPClient(func(req *http.Request) (*http.Response, error) {
			calls++
			require.Equal(t, http.MethodPut, req.Method)
			require.Equal(t, "/images/originals/task-0.avif", req.URL.Path)
			require.Equal(t, "image/avif", req.Header.Get("Content-Type"))
			body, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.Equal(t, original, body)
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
		}),
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
	})
	store := &S3ImageStorage{client: client, bucket: "images", publicBaseURL: "https://cdn.example.invalid", presignExpiry: time.Hour}
	uploader := service.NewImageResultUploader(store, "originals/", 0, nil)
	result := []byte(`{"data":[{"url":"data:image/png;base64,` + base64.StdEncoding.EncodeToString(original) + `"}]}`)
	out, err := uploader.Rewrite(context.Background(), "task", result)
	require.NoError(t, err)
	require.JSONEq(t, `{"data":[{"url":"https://cdn.example.invalid/originals/task-0.avif"}]}`, string(out))
	require.Equal(t, 1, calls)
}
