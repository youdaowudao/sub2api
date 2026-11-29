package service

import (
	"context"
	"errors"
	"io"
	"os"
)

// VideoStorage is the private streaming surface of the shared object storage
// client. Keys are complete, persisted task keys; there is no public URL API.
type VideoStorage interface {
	PutFile(ctx context.Context, key, marker string, file *os.File, size int64) (version string, err error)
	Head(ctx context.Context, key string) (VideoStorageObject, error)
	Open(ctx context.Context, key, version, byteRange string) (VideoStorageObject, error)
	Delete(ctx context.Context, key, version string) error
}

type VideoStorageObject struct {
	Body            io.ReadCloser
	Status          int   // actual SDK HTTP response status
	Length          int64 // -1 if not supplied
	ContentType     string
	ContentRange    string
	ContentEncoding string
	Marker          string
	SizeMetadata    string // length of the complete stored object, including in range replies
	Version         string
}

// VideoStorageSnapshot is immutable once published. Store/Target remain
// available when the switch is off, so existing downloads and cleanup can finish.
type VideoStorageSnapshot struct {
	Target  string
	Prefix  string
	Enabled bool
	Store   VideoStorage
}

var (
	ErrVideoStorageNotFound       = errors.New("video storage object not found")
	ErrVideoStorageVersionUnknown = errors.New("video storage object version unresolved")
)

const (
	VideoStorageMetadataOwner = "sub2api-video-owner"
	VideoStorageMetadataSize  = "sub2api-video-size"
)
