package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/imagecontent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/imagetaskref"
)

type ImageTaskSourceError struct {
	Key     *imagetaskref.Key
	Status  int
	Code    string
	Message string
}

func (e *ImageTaskSourceError) Error() string { return e.Message }

type ImageTaskSource struct {
	ref       imagetaskref.Reference
	expiresAt int64
	url       *url.URL
	local     *LocalImageReference
	directory string
}

func (source ImageTaskSource) failure(status int, code, message string) error {
	return &ImageTaskSourceError{Key: &source.ref.Key, Status: status, Code: code, Message: message}
}

func (source ImageTaskSource) notFound() error {
	return source.failure(http.StatusNotFound, "image_source_not_found", "The source image was not found.")
}

func (source ImageTaskSource) unavailable() error {
	return source.failure(http.StatusServiceUnavailable, "image_source_unavailable", "The source image is temporarily unavailable.")
}

func (source ImageTaskSource) expired() error {
	return source.failure(http.StatusGone, "image_source_expired", "The source image has expired.")
}

func (source ImageTaskSource) notReusable() error {
	return source.failure(http.StatusGone, "image_source_not_reusable", "The stored result cannot be reused as an image input.")
}

type imageTaskResultItem struct {
	URL string `json:"url"`
}

func imageTaskResultItems(raw json.RawMessage) []imageTaskResultItem {
	var result struct {
		Data []imageTaskResultItem `json:"data"`
	}
	if json.Unmarshal(raw, &result) != nil {
		return nil
	}
	return result.Data
}

// ResolveImageTaskSources checks all sources before opening any original. The
// caller passes distinct keys in wire order. Each task record is read once.
func (s *ImageTaskService) ResolveImageTaskSources(ctx context.Context, owner ImageTaskOwner, refs []imagetaskref.Reference) ([]ImageTaskSource, error) {
	type record struct {
		task  *ImageTaskRecord
		items []imageTaskResultItem
	}
	tasks := make(map[string]record)
	sources := make([]ImageTaskSource, 0, len(refs))
	for _, ref := range refs {
		source := ImageTaskSource{ref: ref}
		if owner.UserID <= 0 || owner.APIKeyID <= 0 || !localImageTaskID.MatchString(ref.TaskID) {
			return nil, source.notFound()
		}
		if ctx.Err() != nil || s == nil || s.store == nil {
			return nil, source.unavailable()
		}
		current, found := tasks[ref.TaskID]
		if !found {
			task, err := s.store.Get(ctx, ref.TaskID)
			if errors.Is(err, ErrImageTaskNotFound) {
				return nil, source.notFound()
			}
			if err != nil || ctx.Err() != nil {
				return nil, source.unavailable()
			}
			if task == nil || task.ID != ref.TaskID || task.UserID != owner.UserID || task.APIKeyID != owner.APIKeyID {
				return nil, source.notFound()
			}
			if task.ExpiresAt <= time.Now().Unix() {
				return nil, source.expired()
			}
			if task.Status != ImageTaskStatusCompleted {
				return nil, source.failure(http.StatusConflict, "image_source_not_completed", "The source task has no completed result.")
			}
			// The decoded Redis record is transient. Budget the results we
			// retain for resolving additional references to this task.
			if err := httputil.ReserveRequestBodyMemory(ctx, 3*int64(len(task.Result))+512); err != nil {
				return nil, err
			}
			snapshot := *task
			snapshot.Result = nil
			current = record{task: &snapshot, items: imageTaskResultItems(task.Result)}
			tasks[ref.TaskID] = current
		}
		if ref.Index < 0 || ref.Index >= len(current.items) {
			return nil, source.notFound()
		}
		source, found = imageTaskSourceLocation(current.task, ref, current.items[ref.Index])
		if !found {
			return nil, source.notReusable()
		}
		if source.expiresAt <= time.Now().Unix() {
			return nil, source.expired()
		}
		sources = append(sources, source)
	}
	return sources, nil
}

// imageTaskSourceLocation recognizes storage metadata produced by the existing
// writers. It does no I/O and is also used when projecting reference expiry.
func imageTaskSourceLocation(task *ImageTaskRecord, ref imagetaskref.Reference, item imageTaskResultItem) (ImageTaskSource, bool) {
	source := ImageTaskSource{ref: ref, expiresAt: task.ExpiresAt}
	switch task.StorageKind {
	case "local":
		if ref.Index < 0 || ref.Index >= len(task.LocalResults) || task.ResultExpiresAt <= 0 {
			return source, false
		}
		local := &task.LocalResults[ref.Index]
		if !validLocalImageReference(task.ID, ref.Index, *local) {
			return source, false
		}
		source.local = local
		source.directory = task.LocalDirectoryID
		source.expiresAt = min(source.expiresAt, task.ResultExpiresAt)
	case "", imageTaskStorageGeminiS3:
		address, err := url.Parse(item.URL)
		if err != nil || address.Scheme != "https" || address.User != nil || address.Opaque != "" ||
			address.Fragment != "" || isBlockedImageDownloadHost(address.Hostname()) || !imageTaskObjectName(task.ID, address.Path[strings.LastIndexByte(address.Path, '/')+1:]) {
			return source, false
		}
		source.url = address
		if signedUntil := imageTaskSignatureExpiry(address); signedUntil > 0 {
			source.expiresAt = min(source.expiresAt, signedUntil)
		}
	default:
		return source, false
	}
	return source, true
}

func imageTaskObjectName(taskID, name string) bool {
	marker := taskID + "-"
	at := strings.LastIndex(name, marker)
	if at < 0 || !localImageTaskID.MatchString(taskID) {
		return false
	}
	rest := name[at+len(marker):]
	index, extension, ok := strings.Cut(rest, ".")
	if !ok || !imagecontent.IsExtension("."+extension) {
		return false
	}
	number, err := strconv.Atoi(index)
	return err == nil && number >= 0 && strconv.Itoa(number) == index
}

func imageTaskSignatureExpiry(address *url.URL) int64 {
	values := address.Query()
	if values.Get("X-Amz-Algorithm") != "AWS4-HMAC-SHA256" || len(values["X-Amz-Date"]) != 1 || len(values["X-Amz-Expires"]) != 1 {
		return 0
	}
	date, err := time.Parse("20060102T150405Z", values.Get("X-Amz-Date"))
	seconds, secondsErr := strconv.ParseInt(values.Get("X-Amz-Expires"), 10, 64)
	if err != nil || secondsErr != nil || seconds <= 0 || seconds > int64(7*24*time.Hour/time.Second) {
		return 0
	}
	return date.Add(time.Duration(seconds) * time.Second).Unix()
}

func imageTaskReferenceExpiry(task *ImageTaskRecord, items []imageTaskResultItem) int64 {
	if task.Status != ImageTaskStatusCompleted {
		return 0
	}
	expiresAt := task.ExpiresAt
	recognized := false
	for index, item := range items {
		source, ok := imageTaskSourceLocation(task, imagetaskref.Reference{Key: imagetaskref.Key{TaskID: task.ID, Index: index}}, item)
		if ok {
			recognized = true
			expiresAt = min(expiresAt, source.expiresAt)
		}
	}
	if recognized && expiresAt > time.Now().Unix() {
		return expiresAt
	}
	return 0
}

var imageTaskSourceHTTPClient = sync.OnceValue(func() *http.Client {
	return &http.Client{
		Transport:     defaultImageDownloadHTTPClient().Transport,
		Timeout:       defaultImageDownloadHTTPClient().Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
})

func (s *ImageTaskService) ReadImageTaskSource(ctx context.Context, source ImageTaskSource, limit int64) (imagetaskref.Image, error) {
	if ctx.Err() != nil {
		return imagetaskref.Image{}, source.unavailable()
	}
	if time.Now().Unix() >= source.expiresAt {
		return imagetaskref.Image{}, source.expired()
	}
	var data []byte
	var err error
	if source.local != nil {
		data, err = s.readLocalImageTaskSource(ctx, source, limit)
	} else {
		data, err = readImageTaskObject(ctx, imageTaskSourceHTTPClient(), source, limit)
	}
	if err != nil {
		return imagetaskref.Image{}, err
	}
	if ctx.Err() != nil {
		return imagetaskref.Image{}, source.unavailable()
	}
	// The byte limit applies to the uploaded original. Validation of stored
	// SVG must have the same workspace available as the storage writer.
	_, mediaType, err := inspectImageOriginal(ctx, data, geminiTaskMaxOriginalBytes)
	if errors.Is(err, httputil.ErrRequestBodyMemoryBudget) {
		return imagetaskref.Image{}, err
	}
	if err != nil || ctx.Err() != nil {
		return imagetaskref.Image{}, source.unavailable()
	}
	if source.ref.HasDigest && sha256.Sum256(data) != source.ref.Digest {
		return imagetaskref.Image{}, source.failure(http.StatusConflict, "image_source_digest_mismatch", "The source image does not match the requested SHA-256 digest.")
	}
	return imagetaskref.Image{Data: data, MIME: mediaType, Extension: extensionForContentType(mediaType)}, nil
}

func (s *ImageTaskService) readLocalImageTaskSource(ctx context.Context, source ImageTaskSource, limit int64) ([]byte, error) {
	if source.local.SizeBytes > limit {
		return nil, &http.MaxBytesError{Limit: limit}
	}
	directory := s.localStore
	if s.lookupLocalStore != nil {
		directory = s.lookupLocalStore(source.directory)
	}
	download, err := directory.openResult(source.ref.TaskID, source.ref.Index, *source.local, source.expiresAt)
	if errors.Is(err, errLocalImageMissing) {
		return nil, source.failure(http.StatusGone, "image_source_gone", "The source image is no longer stored.")
	}
	if err != nil {
		return nil, source.unavailable()
	}
	defer func() { _ = download.Reader.Close() }()
	return readImageTaskSourceBytes(ctx, source, download.Reader, download.SizeBytes, limit)
}

func readImageTaskObject(ctx context.Context, client *http.Client, source ImageTaskSource, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source.url.String(), nil)
	if err != nil {
		return nil, source.notReusable()
	}
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := client.Do(req)
	if err != nil {
		// HTTP client errors may embed the presigned URL.
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, source.failure(http.StatusServiceUnavailable, "image_source_unavailable", "The object store did not return the source image before the read deadline.")
		}
		return nil, source.unavailable()
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
		if resp.Header.Get("Content-Range") != "" || resp.Uncompressed ||
			(resp.Header.Get("Content-Encoding") != "" && !strings.EqualFold(resp.Header.Get("Content-Encoding"), "identity")) {
			return nil, source.unavailable()
		}
		return readImageTaskSourceBytes(ctx, source, resp.Body, resp.ContentLength, limit)
	case http.StatusNotFound, http.StatusGone:
		return nil, source.failure(http.StatusGone, "image_source_gone", "The source image is no longer stored.")
	case http.StatusForbidden:
		return nil, source.failure(http.StatusServiceUnavailable, "image_source_unavailable", "The object store denied access to the source image (HTTP 403).")
	default:
		if resp.StatusCode >= 300 && resp.StatusCode < 400 && resp.Header.Get("Location") != "" {
			return nil, source.notReusable()
		}
		return nil, source.unavailable()
	}
}

func readImageTaskSourceBytes(ctx context.Context, source ImageTaskSource, reader io.Reader, length, limit int64) ([]byte, error) {
	data, err := httputil.ReadBoundedBodyWithMemoryBudget(ctx, reader, length, limit)
	var maxBytes *http.MaxBytesError
	if errors.As(err, &maxBytes) || errors.Is(err, httputil.ErrRequestBodyMemoryBudget) {
		return nil, err
	}
	if err != nil || (length >= 0 && int64(len(data)) != length) {
		return nil, source.unavailable()
	}
	return data, nil
}
