//go:build unit && !red_old

package repository

import (
	"context"
	"io"
	"net/http"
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
