package service

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

// One worker per process; database leases coordinate multiple instances.
func (s *VideoRelayService) runStorageWorker(ctx context.Context, repo VideoRelayStorageRepository) {
	var nextLoad time.Time
	for ctx.Err() == nil {
		select {
		case <-s.storage.VideoStorageWake():
			nextLoad = time.Time{}
		default:
		}
		snapshot := s.storage.VideoStorageSnapshot()
		if s.storage.sharedWorkers {
			// A cached client may belong to a previous worker's administrative
			// configuration. Only a confirmed shared read authorizes a new claim.
			snapshot = nil
		}
		if snapshot == nil && !time.Now().Before(nextLoad) {
			loadCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			loaded, err := s.storage.LoadVideoStorage(loadCtx)
			cancel()
			if err != nil {
				nextLoad = time.Now().Add(time.Minute)
			} else {
				nextLoad = time.Time{}
				snapshot = loaded
			}
		}
		var target string
		var enabled bool
		if snapshot != nil && snapshot.Store != nil {
			target, enabled = snapshot.Target, snapshot.Enabled
		}
		started := time.Now()
		claimCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		task, err := repo.ClaimVideoStorage(claimCtx, target, enabled)
		cancel()
		if err == nil && task != nil {
			s.ProcessStorageClaim(ctx, repo, task, started, snapshot)
			continue
		}
		if err != nil && ctx.Err() == nil {
			logger.LegacyPrintf("service.video_relay", "video storage claim failed")
		}
		timer := time.NewTimer(time.Minute)
		select {
		case <-ctx.Done():
		case <-s.storageWake:
		case <-s.storage.VideoStorageWake():
			nextLoad = time.Time{}
		case <-timer.C:
		}
		timer.Stop()
	}
}

func storageSnapshotReason(snapshot *VideoStorageSnapshot, task *VideoRelayTask, requireEnabled bool) string {
	if snapshot == nil || snapshot.Store == nil {
		return "config_unavailable"
	}
	if snapshot.Target != task.StorageTarget {
		return "target_changed"
	}
	if requireEnabled && !snapshot.Enabled {
		return "disabled"
	}
	return ""
}

// ProcessStorageClaim consumes a previously acquired database lease.
func (s *VideoRelayService) ProcessStorageClaim(parent context.Context, repo VideoRelayStorageRepository, task *VideoRelayTask, started time.Time, admitted ...*VideoStorageSnapshot) {
	if task.StorageDueAt == nil || task.SettledAt == nil || task.StorageReadAt.IsZero() {
		return
	}
	dbNow := func() time.Time { return task.StorageReadAt.Add(time.Since(started)) }
	leaseDeadline := started.Add(task.StorageDueAt.Sub(task.StorageReadAt))
	work, cancel := context.WithDeadline(parent, earlierStorageTime(started.Add(25*time.Minute), leaseDeadline))
	defer cancel()
	windowEnd := task.SettledAt.Add(videoStorageWindow)
	expiry := task.SettledAt.Add(VideoRelayRetention)

	finish := func(result VideoRelayStorageFinish) {
		if parent.Err() != nil || videoDeadlinePassed(leaseDeadline) {
			return
		}
		writeCtx, cancel := context.WithDeadline(parent, earlierStorageTime(time.Now().Add(5*time.Second), leaseDeadline))
		defer cancel()
		applied, err := repo.FinishVideoStorage(writeCtx, task, result)
		if err != nil && parent.Err() == nil {
			logger.LegacyPrintf("service.video_relay", "video storage finish failed")
		}
		if err == nil && applied && task.StorageState == VideoStoragePending && result.State == VideoStorageFailed {
			s.reportVideoFailure(writeCtx, task, task, VideoRelaySettlement{ErrorMessage: result.Reason}, 0, "delivery")
		}
	}
	retry := func(reason string, uncertainPut bool) {
		finish(storagePendingResult(task, dbNow(), reason, uncertainPut))
	}
	if work.Err() != nil {
		return
	}

	if task.StorageState != VideoStoragePending {
		// Only stored-at-expiry or failed-with-PUT-intent may be cleaned up.
		if task.StorageState == VideoStorageStored && dbNow().Before(expiry) {
			finish(VideoRelayStorageFinish{State: task.StorageState, Version: task.StorageVersion, DueAt: &expiry})
			return
		}
		if task.StorageSize == nil {
			finish(VideoRelayStorageFinish{State: task.StorageState, Reason: task.StorageError, Version: task.StorageVersion})
			return
		}
		var snapshot *VideoStorageSnapshot
		if len(admitted) == 0 || admitted[0] != nil || !s.storage.sharedWorkers {
			snapshot = s.storage.videoStorageForAdmission(work)
		}
		if reason := storageSnapshotReason(snapshot, task, false); reason != "" {
			finish(VideoRelayStorageFinish{State: task.StorageState, Reason: reason, Version: task.StorageVersion, RetryCleanup: true})
			return
		}
		if work.Err() != nil {
			return
		}
		err := snapshot.Store.Delete(work, task.StorageKey, task.StorageVersion)
		switch {
		case errors.Is(err, ErrVideoStorageVersionUnknown):
			finish(VideoRelayStorageFinish{State: task.StorageState, Reason: "version_unknown", Version: task.StorageVersion})
		case err == nil || errors.Is(err, ErrVideoStorageNotFound):
			state := task.StorageState
			if state == VideoStorageStored {
				state = VideoStorageDeleted
			}
			finish(VideoRelayStorageFinish{State: state, Version: task.StorageVersion})
		default:
			finish(VideoRelayStorageFinish{State: task.StorageState, Reason: "cleanup_failed", Version: task.StorageVersion, RetryCleanup: true})
		}
		return
	}

	if !dbNow().Before(expiry) {
		finish(storagePendingResult(task, dbNow(), "retry_exhausted", false))
		return
	}

	// A persisted PUT intent may represent an object even when the previous
	// process never observed the PUT result. Reconcile before sending again.
	var snapshot *VideoStorageSnapshot
	if len(admitted) != 0 && s.storage.sharedWorkers && (task.StorageSize == nil || admitted[0] == nil) {
		snapshot = admitted[0] // the fresh claim read suffices until transfer admission
	} else {
		snapshot = s.storage.videoStorageForAdmission(work)
	}
	if reason := storageSnapshotReason(snapshot, task, false); reason != "" {
		retry(reason, false)
		return
	}
	if task.StorageSize != nil {
		if work.Err() != nil {
			return
		}
		head, err := snapshot.Store.Head(work, task.StorageKey)
		if head.Body != nil {
			_ = head.Body.Close()
		}
		switch {
		case err == nil:
			// Preserve already-observed identity and version evidence even if
			// the HEAD response arrived just after the retention cutoff.
			if head.Marker != videoStorageMarker(task) {
				finish(VideoRelayStorageFinish{State: VideoStorageFailed, Reason: "object_conflict", Version: head.Version})
				return
			}
			task.StorageVersion = head.Version
			if !dbNow().Before(expiry) {
				retry("retry_exhausted", false)
				return
			}
			if !validStorageHead(task, head) {
				retry("head_failed", false)
				return
			}
			finish(VideoRelayStorageFinish{State: VideoStorageStored, Version: head.Version, DueAt: &expiry})
			return
		case errors.Is(err, ErrVideoStorageVersionUnknown):
			finish(VideoRelayStorageFinish{State: VideoStorageFailed, Reason: "version_unknown", Version: task.StorageVersion})
			return
		case !errors.Is(err, ErrVideoStorageNotFound):
			retry("head_failed", false)
			return
		}
	}

	snapshot = s.storage.VideoStorageSnapshot()
	if reason := storageSnapshotReason(snapshot, task, true); reason != "" {
		retry(reason, false)
		return
	}
	if !task.StorageMayTransfer || !dbNow().Before(windowEnd) {
		retry("retry_exhausted", false)
		return
	}
	// Bound all new transfer I/O by the 12-hour window as well as the lease.
	windowDeadline := started.Add(windowEnd.Sub(task.StorageReadAt))
	transfer, stopTransfer := context.WithDeadline(work, windowDeadline)
	defer stopTransfer()
	file, size, closeFile, reason := s.copyVideoToTemp(transfer, task)
	if reason != "" {
		retry(reason, false)
		return
	}
	defer closeFile()

	snapshot = s.storage.VideoStorageSnapshot()
	if reason := storageSnapshotReason(snapshot, task, true); reason != "" {
		retry(reason, false)
		return
	}
	if transfer.Err() != nil {
		retry("retry_exhausted", false)
		return
	}
	ok, err := repo.PrepareVideoStoragePut(transfer, task, size)
	if err != nil || !ok {
		// A false CAS or uncertain DB write is never authority to send a PUT.
		return
	}
	task.StorageSize = &size
	// Last admission point: read the shared configuration after the copy and
	// persisted PUT intent, including any peer update during those operations.
	snapshot = s.storage.videoStorageForAdmission(transfer)
	if reason := storageSnapshotReason(snapshot, task, true); reason != "" {
		retry(reason, false)
		return
	}
	if transfer.Err() != nil {
		retry("retry_exhausted", false)
		return
	}
	putCtx, putCancel := context.WithTimeout(transfer, 15*time.Minute)
	version, err := snapshot.Store.PutFile(putCtx, task.StorageKey, videoStorageMarker(task), file, size)
	putCancel()
	if err != nil {
		retry("upload_failed", true)
		return
	}
	finish(VideoRelayStorageFinish{State: VideoStorageStored, Version: version, DueAt: &expiry})
}

func earlierStorageTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func storagePendingResult(task *VideoRelayTask, now time.Time, reason string, uncertainPut bool) VideoRelayStorageFinish {
	result := VideoRelayStorageFinish{State: VideoStoragePending, Reason: reason, Version: task.StorageVersion}
	window := task.SettledAt.Add(videoStorageWindow)
	expiry := task.SettledAt.Add(VideoRelayRetention)
	if uncertainPut && now.Before(expiry) {
		// Let at most one final HEAD reconcile an uncertain last PUT. The
		// previous lease must expire before it can be recovered or cleaned.
		due := *task.StorageDueAt
		if now.Before(window) && task.StorageAttempts < videoStorageMaxAttempts {
			if next := nextStorageMilestone(*task.SettledAt, now); next.After(due) {
				due = next
			}
		}
		result.DueAt = &due
		return result
	}
	if !now.Before(window) || task.StorageAttempts >= videoStorageMaxAttempts {
		result.State = VideoStorageFailed
		if task.StorageSize != nil {
			result.DueAt = &now
		}
		return result
	}
	due := nextStorageMilestone(*task.SettledAt, now)
	result.DueAt = &due
	return result
}

func nextStorageMilestone(settled, now time.Time) time.Time {
	for _, delay := range []time.Duration{5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour, videoStorageWindow} {
		due := settled.Add(delay)
		if due.After(now) {
			return due
		}
	}
	return settled.Add(videoStorageWindow)
}

func validStorageHead(task *VideoRelayTask, head VideoStorageObject) bool {
	if head.Status != http.StatusOK || task.StorageSize == nil || *task.StorageSize <= 0 || head.Length != *task.StorageSize ||
		head.SizeMetadata != strconv.FormatInt(*task.StorageSize, 10) || head.Marker != videoStorageMarker(task) {
		return false
	}
	kind, _, err := mime.ParseMediaType(head.ContentType)
	encoding := strings.ToLower(strings.TrimSpace(head.ContentEncoding))
	return err == nil && kind == "video/mp4" && (encoding == "" || encoding == "identity") && head.ContentRange == ""
}

// A distinct private file is opened with mode 0600 in a 0700 directory.
// POSIX permits unlinking the name while retaining the current file descriptor.
func openVideoStorageTemp() (*os.File, func(), error) {
	dir, err := os.MkdirTemp("", "sub2api-video-storage-")
	if err != nil {
		return nil, nil, err
	}
	file, err := os.CreateTemp(dir, "video-*.mp4")
	if err != nil {
		_ = os.Remove(dir)
		return nil, nil, err
	}
	path := file.Name()
	unlinked := os.Remove(path) == nil
	if unlinked {
		_ = os.Remove(dir)
	}
	return file, func() {
		_ = file.Close()
		if !unlinked {
			_ = os.Remove(path)
			_ = os.Remove(dir)
		}
	}, nil
}

func (s *VideoRelayService) copyVideoToTemp(parent context.Context, task *VideoRelayTask) (*os.File, int64, func(), string) {
	upstream, cancel := context.WithTimeout(videoRelayTrackingRequestContext(parent, task), 10*time.Minute)
	defer cancel()
	gateway := s.gateway
	if gateway == nil || gateway.accountRepo == nil {
		return nil, 0, nil, "route_unavailable"
	}
	var account *Account
	var err error
	if reader, ok := gateway.accountRepo.(videoRelayRouteReader); ok {
		account, err = reader.GetVideoRelayAccount(upstream, task.AccountID)
	} else {
		account, err = gateway.accountRepo.GetByID(upstream, task.AccountID)
	}
	if err != nil || account == nil || upstream.Err() != nil {
		return nil, 0, nil, "route_unavailable"
	}
	route, err := gateway.videoRelayRoute(account)
	if err != nil || !route.matches(task) {
		return nil, 0, nil, "route_unavailable"
	}
	var release func()
	if gateway.concurrencyService != nil {
		if account.Concurrency > 0 {
			ttl := 30 * time.Minute
			if gateway.cfg != nil {
				ttl = time.Duration(gateway.cfg.Gateway.ConcurrencySlotTTLMinutes) * time.Minute
			}
			if ttl <= 10*time.Second {
				return nil, 0, nil, "slot_busy"
			}
			slotCtx, slotCancel := context.WithTimeout(upstream, ttl-10*time.Second)
			defer slotCancel()
			upstream = slotCtx
		}
		observed := gateway.concurrencyService.RunningTracker().BindVideoOperation(upstream, task, account)
		slot, err := gateway.concurrencyService.acquireAccountSlot(observed, context.WithoutCancel(parent), account.ID, account.Concurrency)
		if err != nil || slot == nil || !slot.Acquired {
			return nil, 0, nil, "slot_busy"
		}
		release = endObservedOperation(observed, slot.ReleaseFunc)
	}
	defer releaseVideoRelaySlot(release)

	if upstream.Err() != nil {
		return nil, 0, nil, "slot_busy"
	}
	req, err := buildVideoRelayMediaRequest(upstream, route, task, "")
	if err != nil {
		return nil, 0, nil, "route_unavailable"
	}
	resp, err := gateway.httpUpstream.Do(req, route.proxyURL, account.ID, account.Concurrency)
	if err != nil {
		if upstream.Err() == nil {
			_ = gateway.handleOpenAIUpstreamTransportError(upstream, nil, account, err, false)
		}
		return nil, 0, nil, "route_unavailable"
	}
	if resp == nil || resp.Body == nil {
		return nil, 0, nil, "media_invalid"
	}
	stop := context.AfterFunc(upstream, func() { _ = resp.Body.Close() })
	defer func() { stop(); _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		body, _ := readVideoRelayBody(resp.Body, videoRelayResponseLimit)
		if upstream.Err() == nil {
			s.recordUpstreamError(upstream, nil, route, resp, body, task.UpstreamModel, "http_error")
		}
		return nil, 0, nil, "media_invalid"
	}
	if resp.ContentLength > videoStorageMaxSize {
		return nil, 0, nil, "too_large"
	}
	download, err := validateVideoRelayMedia(resp, nil)
	if err != nil {
		if upstream.Err() == nil {
			s.recordUpstreamError(upstream, nil, route, resp, nil, task.UpstreamModel, "invalid_response")
		}
		return nil, 0, nil, "media_invalid"
	}
	file, closeFile, err := openVideoStorageTemp()
	if err != nil {
		return nil, 0, nil, "local_io"
	}
	size, reason := copyVideoStorageFile(upstream, file, download.Reader, download.Length)
	if reason != "" {
		closeFile()
		if reason == "media_invalid" && upstream.Err() == nil {
			s.recordUpstreamError(upstream, nil, route, resp, nil, task.UpstreamModel, "invalid_response")
		}
		return nil, 0, nil, reason
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		closeFile()
		return nil, 0, nil, "local_io"
	}
	// Deferred body close and slot release complete before the caller's PUT.
	return file, size, closeFile, ""
}

func copyVideoStorageFile(ctx context.Context, file io.Writer, reader io.Reader, expected int64) (int64, string) {
	var total int64
	buffer := make([]byte, 64*1024)
	for {
		if ctx.Err() != nil {
			return total, "route_unavailable"
		}
		n, readErr := reader.Read(buffer[:min(int64(len(buffer)), videoStorageMaxSize+1-total)])
		if n > 0 {
			total += int64(n)
			if total > videoStorageMaxSize {
				return total, "too_large"
			}
			wrote, err := file.Write(buffer[:n])
			if err != nil || wrote != n {
				return total, "local_io"
			}
		}
		if errors.Is(readErr, io.EOF) {
			if total < 12 || expected >= 0 && total != expected {
				return total, "media_invalid"
			}
			return total, ""
		}
		if readErr != nil {
			return total, "media_invalid"
		}
	}
}
