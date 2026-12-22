package service

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"
)

func videoDeadlinePassed(deadline time.Time) bool {
	return !deadline.IsZero() && !time.Now().Before(deadline)
}

func (t *VideoRelayTask) downloadDeadline(start time.Time) time.Time {
	if t.StorageState == "" {
		return time.Time{}
	}
	expiry := t.RetentionExpiry()
	if expiry == nil || t.StorageReadAt.IsZero() || t.StorageState == VideoStorageDeleted {
		return start
	}
	// Query start is a local monotonic instant at or before the DB read.
	// The resulting deadline never extends the true remaining retention.
	return start.Add(expiry.Sub(t.StorageReadAt))
}

func VideoRelayRetentionError() *VideoRelayError {
	return &VideoRelayError{Status: http.StatusGone, Code: "invalid_request_error", Message: "The video has exceeded its 7-day retention period. 视频已超过7天保留期。"}
}

func (d *VideoRelayDownload) RetentionExpired() bool {
	return d != nil && videoDeadlinePassed(d.Deadline)
}

type videoStorageDownloadLimiter struct {
	mu    sync.Mutex
	total int
	users map[int64]int
}

func (l *videoStorageDownloadLimiter) acquire(userID int64) func() {
	l.mu.Lock()
	if l.total >= 64 || l.users[userID] >= 4 {
		l.mu.Unlock()
		return nil
	}
	if l.users == nil {
		l.users = make(map[int64]int)
	}
	l.total++
	l.users[userID]++
	l.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			l.total--
			l.users[userID]--
			if l.users[userID] == 0 {
				delete(l.users, userID)
			}
			l.mu.Unlock()
		})
	}
}

// A nil result and nil error means the original download may be attempted.
// No storage metadata is written during a client read.
func (s *VideoRelayService) downloadStored(ctx context.Context, task *VideoRelayTask, wanted *videoRelayRange, deadline time.Time) (*VideoRelayDownload, *VideoRelayError) {
	if task.StorageState != VideoStorageStored || task.StorageSize == nil || *task.StorageSize <= 0 || s.storage == nil {
		return nil, nil
	}
	snapshot := s.storage.videoStorageForAdmission(ctx)
	if snapshot == nil || snapshot.Store == nil || snapshot.Target != task.StorageTarget {
		return nil, nil
	}
	size := *task.StorageSize
	expectedLength, expectedRange, byteRange, status := size, "", "", http.StatusOK
	if wanted != nil {
		start, end, ok := wanted.forLength(size)
		if !ok {
			failure := videoRelayRangeError()
			failure.ContentRange = "bytes */" + strconv.FormatInt(size, 10)
			return nil, failure
		}
		expectedLength, status = end-start+1, http.StatusPartialContent
		expectedRange = fmt.Sprintf("bytes %d-%d/%d", start, end, size)
		byteRange = fmt.Sprintf("bytes=%d-%d", start, end)
	}
	if videoDeadlinePassed(deadline) {
		return nil, VideoRelayRetentionError()
	}
	if ctx.Err() != nil {
		return nil, nil
	}
	release := s.storageDownloads.acquire(task.UserID)
	if release == nil {
		return nil, &VideoRelayError{Status: http.StatusTooManyRequests, Code: "rate_limit_error", Message: "Too many video download connections. Try again later. 下载连接过多，请稍后重试。"}
	}
	// Use the current immutable snapshot as the last read admission, not a
	// stale client retained across config invalidation.
	snapshot = s.storage.VideoStorageSnapshot()
	if snapshot == nil || snapshot.Store == nil || snapshot.Target != task.StorageTarget || ctx.Err() != nil {
		release()
		return nil, nil
	}
	if videoDeadlinePassed(deadline) {
		release()
		return nil, VideoRelayRetentionError()
	}
	object, err := snapshot.Store.Open(ctx, task.StorageKey, task.StorageVersion, byteRange)
	var once sync.Once
	closeBody := func() {
		once.Do(func() {
			if object.Body != nil {
				_ = object.Body.Close()
			}
			release()
		})
	}
	stop := context.AfterFunc(ctx, closeBody)
	closeDownload := func() { stop(); closeBody() }
	if videoDeadlinePassed(deadline) {
		closeDownload()
		return nil, VideoRelayRetentionError()
	}
	if err != nil || object.Body == nil || ctx.Err() != nil || object.Length != expectedLength ||
		object.ContentRange != expectedRange || object.Marker != videoStorageMarker(task) ||
		object.SizeMetadata != strconv.FormatInt(size, 10) ||
		(task.StorageVersion != "" && object.Version != task.StorageVersion) ||
		object.Status != status {
		closeDownload()
		return nil, nil
	}
	resp := &http.Response{Body: object.Body, StatusCode: status, ContentLength: object.Length, Header: make(http.Header)}
	resp.Header.Set("Content-Type", object.ContentType)
	if object.ContentEncoding != "" {
		resp.Header.Set("Content-Encoding", object.ContentEncoding)
	}
	if expectedRange != "" {
		resp.Header.Set("Content-Range", object.ContentRange)
	}
	download, err := validateVideoRelayMedia(resp, wanted)
	if videoDeadlinePassed(deadline) {
		closeDownload()
		return nil, VideoRelayRetentionError()
	}
	if err != nil || ctx.Err() != nil {
		closeDownload()
		return nil, nil
	}
	download.TaskID, download.Close, download.Deadline = task.TaskID, closeDownload, deadline
	return download, nil
}
