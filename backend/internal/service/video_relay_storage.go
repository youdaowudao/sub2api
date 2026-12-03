package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

const (
	VideoStoragePending = "pending"
	VideoStorageStored  = "stored"
	VideoStorageFailed  = "failed"
	VideoStorageDeleted = "deleted"

	VideoRelayRetention     = 168 * time.Hour
	videoStorageWindow      = 12 * time.Hour
	videoStorageMaxAttempts = 5
	videoStorageMaxSize     = int64(512 * 1024 * 1024)
)

type VideoRelayStorageBinding struct {
	Key    string
	Target string
}

// DueAt is absolute in the database clock domain; RetryCleanup requests an
// hour from the actual finish time. A nil DueAt leaves no automatic work.
type VideoRelayStorageFinish struct {
	State        string
	Reason       string
	Version      string
	DueAt        *time.Time
	RetryCleanup bool
}

type VideoRelayStorageRepository interface {
	ClaimVideoStorage(context.Context, string, bool) (*VideoRelayTask, error)
	PrepareVideoStoragePut(context.Context, *VideoRelayTask, int64) (bool, error)
	FinishVideoStorage(context.Context, *VideoRelayTask, VideoRelayStorageFinish) (bool, error)
}

func (t *VideoRelayTask) RetentionExpiry() *time.Time {
	if t.StorageState == "" || t.SettledAt == nil {
		return nil
	}
	expiry := t.SettledAt.Add(VideoRelayRetention)
	return &expiry
}

func (t *VideoRelayTask) RetentionState(now time.Time) (string, *int64) {
	expiry := t.RetentionExpiry()
	if expiry == nil {
		return "legacy", nil
	}
	unix := expiry.Unix()
	if !now.Before(*expiry) || t.StorageState == VideoStorageDeleted {
		return "expired", &unix
	}
	return t.StorageState, &unix
}

func (s *VideoRelayService) storageBinding() *VideoRelayStorageBinding {
	if s.storage == nil {
		return nil
	}
	snapshot := s.storage.VideoStorageSnapshot()
	if snapshot == nil || !snapshot.Enabled || snapshot.Store == nil {
		return nil
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil
	}
	key := videoStorageObjectPrefix(snapshot.Prefix) + hex.EncodeToString(random[:]) + ".mp4"
	if len(key) > 1024 {
		return nil
	}
	return &VideoRelayStorageBinding{Key: key, Target: snapshot.Target}
}

func videoStorageMarker(task *VideoRelayTask) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "sub2api-video-storage-v1:%d:%s:%d:%s", len(task.TaskID), task.TaskID, len(task.StorageKey), task.StorageKey)
	return hex.EncodeToString(h.Sum(nil))
}

// The configured prefix is shared by completed videos and reference media.
func normalizeVideoStoragePrefix(prefix string) string {
	prefix = strings.TrimSpace(prefix)
	if prefix != "" && !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	return prefix
}

func videoStorageObjectPrefix(prefix string) string {
	return prefix + "videos/"
}
