package repository

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

type referenceMediaS3 struct {
	client  *s3.Client
	presign *s3.PresignClient
	bucket  string
}

func ProvideReferenceMediaStoreFactory() service.ReferenceMediaStoreFactory {
	return func(ctx context.Context, cfg service.ReferenceMediaConfig) (service.ReferenceMediaStore, error) {
		client, err := newS3Client(ctx, s3ClientParams{Endpoint: cfg.Endpoint, Region: cfg.Region,
			AccessKeyID: cfg.AccessKeyID, SecretAccessKey: cfg.SecretAccessKey, ForcePathStyle: cfg.ForcePathStyle, RetryMaxAttempts: 1})
		if err != nil {
			return nil, errors.New("reference media client configuration failed")
		}
		return &referenceMediaS3{client: client, presign: s3.NewPresignClient(client), bucket: cfg.Bucket}, nil
	}
}
func validReferenceMediaSignedURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	return u, err == nil && u.Scheme == "https" && u.User == nil && strings.HasSuffix(u.Hostname(), ".r2.cloudflarestorage.com") && u.Fragment == ""
}
func (s *referenceMediaS3) PresignPut(ctx context.Context, it service.ReferenceMediaItem, ttl time.Duration) (*service.ReferenceMediaPut, error) {
	out, err := s.presign.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(s.bucket), Key: aws.String(it.ObjectKey), ContentLength: aws.Int64(it.SizeBytes),
		ContentType: aws.String(it.ContentType), IfNoneMatch: aws.String("*"),
	}, s3.WithPresignExpires(ttl.Truncate(time.Second)))
	if err != nil {
		return nil, errors.New("reference media PUT signing failed")
	}
	u, ok := validReferenceMediaSignedURL(out.URL)
	if !ok || out.Method != http.MethodPut {
		return nil, errors.New("unexpected reference media PUT target")
	}
	// Both SDK SignedHeader and URL signed-header list must bind these
	// values. Host and length are automatically produced by HTTP clients.
	actual := make(map[string]string, len(out.SignedHeader))
	for k, values := range out.SignedHeader {
		if len(values) != 1 {
			return nil, errors.New("unexpected signed header")
		}
		actual[strings.ToLower(k)] = values[0]
	}
	signed := map[string]bool{}
	for _, k := range strings.Split(u.Query().Get("X-Amz-SignedHeaders"), ";") {
		signed[k] = true
	}
	if !signed["host"] || !signed["content-length"] || !signed["content-type"] || !signed["if-none-match"] ||
		actual["content-length"] != strconv.FormatInt(it.SizeBytes, 10) || actual["content-type"] != it.ContentType ||
		actual["if-none-match"] != "*" {
		return nil, errors.New("reference media required PUT constraints were not signed")
	}
	headers := map[string]string{}
	for k := range signed {
		switch k {
		case "host", "content-length":
		case "content-type":
			headers["Content-Type"] = actual[k]
		case "if-none-match":
			headers["If-None-Match"] = actual[k]
		default:
			return nil, errors.New("unexpected reference media signed header")
		}
	}
	return &service.ReferenceMediaPut{Method: out.Method, URL: out.URL, Headers: headers}, nil
}
func (s *referenceMediaS3) PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error) {
	out, err := s.presign.PresignGetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key)}, s3.WithPresignExpires(ttl.Truncate(time.Second)))
	if err != nil {
		return "", errors.New("reference media GET signing failed")
	}
	if _, ok := validReferenceMediaSignedURL(out.URL); !ok || out.Method != http.MethodGet {
		return "", errors.New("unexpected reference media GET target")
	}
	return out.URL, nil
}
func (s *referenceMediaS3) Head(ctx context.Context, key string) (service.ReferenceMediaObject, bool, error) {
	out, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key)})
	if err != nil {
		var api smithy.APIError
		if errors.As(err, &api) && (api.ErrorCode() == "NotFound" || api.ErrorCode() == "NoSuchKey") {
			return service.ReferenceMediaObject{}, false, nil
		}
		return service.ReferenceMediaObject{}, false, errors.New("reference media HEAD unavailable")
	}
	if out.ContentLength == nil || out.ContentType == nil || aws.ToBool(out.DeleteMarker) {
		return service.ReferenceMediaObject{}, false, errors.New("reference media object metadata unavailable")
	}
	return service.ReferenceMediaObject{Size: *out.ContentLength, ContentType: *out.ContentType}, true, nil
}
func (s *referenceMediaS3) Delete(ctx context.Context, keys []string) (map[string]bool, error) {
	items := make([]types.ObjectIdentifier, 0, len(keys))
	for _, key := range keys {
		items = append(items, types.ObjectIdentifier{Key: aws.String(key)})
	}
	out, err := s.client.DeleteObjects(ctx, &s3.DeleteObjectsInput{Bucket: aws.String(s.bucket), Delete: &types.Delete{Objects: items, Quiet: aws.Bool(false)}})
	if err != nil {
		return nil, errors.New("reference media cleanup unavailable")
	}
	deleted := make(map[string]bool, len(out.Deleted))
	for _, x := range out.Deleted {
		deleted[aws.ToString(x.Key)] = true
	}
	for _, x := range out.Errors {
		delete(deleted, aws.ToString(x.Key))
	}
	return deleted, nil
}
func (s *referenceMediaS3) HeadBucket(ctx context.Context) error {
	_, err := s.client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(s.bucket)})
	if err != nil {
		return errors.New("reference media connection unavailable")
	}
	return nil
}
