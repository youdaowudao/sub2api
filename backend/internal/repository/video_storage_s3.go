package repository

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsmiddleware "github.com/aws/aws-sdk-go-v2/aws/middleware"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/servertiming"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

var _ service.VideoStorage = (*S3ImageStorage)(nil)

func (s *S3ImageStorage) PutFile(ctx context.Context, key, marker string, file *os.File, size int64) (string, error) {
	if file == nil || size <= 0 {
		return "", errors.New("invalid video upload file")
	}
	info, err := file.Stat()
	if err != nil || info.Size() != size {
		return "", errors.New("video upload file size mismatch")
	}
	if _, err := file.Seek(0, 0); err != nil {
		return "", errors.New("video upload file seek failed")
	}
	finish := servertiming.ObserveDependency(ctx, "s3")
	defer finish()
	out, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        &s.bucket,
		Key:           &key,
		Body:          file,
		ContentLength: &size,
		ContentType:   aws.String("video/mp4"),
		Metadata: map[string]string{
			service.VideoStorageMetadataOwner: marker,
			service.VideoStorageMetadataSize:  strconv.FormatInt(size, 10),
		},
	})
	if err != nil {
		return "", videoStorageS3Error(err)
	}
	return aws.ToString(out.VersionId), nil
}

func (s *S3ImageStorage) Head(ctx context.Context, key string) (service.VideoStorageObject, error) {
	finish := servertiming.ObserveDependency(ctx, "s3")
	defer finish()
	out, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &s.bucket, Key: &key})
	if err != nil {
		return service.VideoStorageObject{}, videoStorageS3Error(err)
	}
	if aws.ToBool(out.DeleteMarker) {
		return service.VideoStorageObject{}, service.ErrVideoStorageVersionUnknown
	}
	object := videoStorageObject(out.ContentLength, out.ContentType, out.ContentRange, out.ContentEncoding, out.VersionId, out.Metadata)
	if raw, ok := awsmiddleware.GetRawResponse(out.ResultMetadata).(*smithyhttp.Response); ok && raw != nil && raw.Response != nil {
		object.Status = raw.StatusCode
		if raw.Uncompressed {
			object.ContentEncoding = "decoded"
		}
	}
	return object, nil
}

func (s *S3ImageStorage) Open(ctx context.Context, key, version, byteRange string) (service.VideoStorageObject, error) {
	input := &s3.GetObjectInput{
		Bucket: &s.bucket,
		Key:    &key,
	}
	if version != "" {
		input.VersionId = &version
	}
	if byteRange != "" {
		input.Range = &byteRange
	}
	finish := servertiming.ObserveDependency(ctx, "s3")
	defer finish()
	out, err := s.client.GetObject(ctx, input)
	if err != nil {
		return service.VideoStorageObject{}, videoStorageS3Error(err)
	}
	if aws.ToBool(out.DeleteMarker) {
		if out.Body != nil {
			_ = out.Body.Close()
		}
		return service.VideoStorageObject{}, service.ErrVideoStorageVersionUnknown
	}
	object := videoStorageObject(out.ContentLength, out.ContentType, out.ContentRange, out.ContentEncoding, out.VersionId, out.Metadata)
	object.Body = out.Body
	if raw, ok := awsmiddleware.GetRawResponse(out.ResultMetadata).(*smithyhttp.Response); ok && raw != nil && raw.Response != nil {
		object.Status = raw.StatusCode
		if raw.Uncompressed {
			object.ContentEncoding = "decoded"
		}
	}
	return object, nil
}

func (s *S3ImageStorage) Delete(ctx context.Context, key, version string) error {
	input := &s3.DeleteObjectInput{Bucket: &s.bucket, Key: &key}
	if version != "" {
		input.VersionId = &version
	}
	finish := servertiming.ObserveDependency(ctx, "s3")
	defer finish()
	out, err := s.client.DeleteObject(ctx, input)
	if err != nil {
		err = videoStorageS3Error(err)
		if errors.Is(err, service.ErrVideoStorageNotFound) {
			return nil
		}
		return err
	}
	// A delete marker (or an unexpected version response) does not prove that
	// the original video object has been physically removed.
	gotVersion := aws.ToString(out.VersionId)
	if aws.ToBool(out.DeleteMarker) || gotVersion != "" && gotVersion != version {
		return service.ErrVideoStorageVersionUnknown
	}
	return nil
}

func videoStorageObject(length *int64, contentType, contentRange, encoding, version *string, metadata map[string]string) service.VideoStorageObject {
	n := int64(-1)
	if length != nil {
		n = *length
	}
	return service.VideoStorageObject{
		Length:          n,
		ContentType:     aws.ToString(contentType),
		ContentRange:    aws.ToString(contentRange),
		ContentEncoding: aws.ToString(encoding),
		Marker:          metadata[service.VideoStorageMetadataOwner],
		SizeMetadata:    metadata[service.VideoStorageMetadataSize],
		Version:         aws.ToString(version),
	}
}

// Only explicit not-found results can be treated as absence. A versioned
// delete marker is not absence: older object versions may still be present.
func videoStorageS3Error(err error) error {
	var responseErr *smithyhttp.ResponseError
	if errors.As(err, &responseErr) && responseErr.HTTPResponse() != nil &&
		responseErr.HTTPResponse().Response != nil &&
		strings.EqualFold(responseErr.HTTPResponse().Header.Get("x-amz-delete-marker"), "true") {
		return service.ErrVideoStorageVersionUnknown
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "NotFound", "NoSuchKey", "NoSuchVersion":
			return service.ErrVideoStorageNotFound
		}
	}
	// Do not propagate SDK messages, endpoint, key or response details.
	return errors.New("video storage request failed")
}
