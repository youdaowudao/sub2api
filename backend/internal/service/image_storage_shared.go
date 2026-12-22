package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

// All workers spawned by the supervisor inherit the same working directory.
// Use its directory inode as the process-wide lock, avoiding lock files inside
// the strictly validated image storage directories.
func lockSharedImageStorage(ctx context.Context) (*os.File, error) {
	return lockLocalImageDirectory(ctx, ".", nil, true, true)
}

func (s *ImageStorageSettingService) lockImageStorageIfShared(ctx context.Context) (func(), error) {
	if !s.sharedWorkers {
		return func() {}, nil
	}
	lock, err := lockSharedImageStorage(ctx)
	if err != nil {
		return nil, err
	}
	return func() { _ = lock.Close() }, nil
}

// The shared database setting is the authority for current and retired roots.
// The caller holds both the cross-process lock and saveMu; a published index
// is only a process-local acceleration of these persisted directory paths.
func (s *ImageStorageSettingService) syncSharedImageRecord(record *imageStorageRecord) {
	ready := s.restoreImageDirectories(record, nil)
	paths := s.directoryPaths(record)
	s.mu.Lock()
	changedVideo := s.imageLoaded && s.videoSettingsChanged(s.imageRecord, record)
	if !reflect.DeepEqual(s.imageRecord, record) || s.localQuotaReady != ready || !s.imageLoaded {
		s.resolved = false
	}
	s.imageRecord, s.imageLoaded, s.localQuotaReady = record, true, ready
	for id, dir := range s.directories {
		if _, keep := paths[dir.path]; !keep && dir.users == 0 {
			delete(s.directories, id)
		}
	}
	s.publishImageDownloadIndexLocked(record)
	s.mu.Unlock()
	if changedVideo {
		s.invalidateVideoStorage()
	}
}

// Enumerate only the configured private roots. The cross-process lock excludes
// every writer while counting and reserving a file, including reservations for
// its entire actual byte length until the write/rename or error cleanup ends.
// There is no persistent quota counter to leak on process death.
func (s *ImageStorageSettingService) sharedImageUsage(ctx context.Context, record *imageStorageRecord) (int64, error) {
	var total int64
	maxBytes := s.fallback.LocalMaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultLocalImageCapacity
	}
	for path, active := range s.directoryPaths(record) {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		store, err := openLocalImageStore(path, maxBytes, false)
		if errors.Is(err, os.ErrNotExist) && !active {
			continue
		}
		if err != nil {
			return 0, err
		}
		if store.used > math.MaxInt64-total {
			return 0, errLocalImageUnavailable
		}
		total += store.used
	}
	return total, ctx.Err()
}

// A retired root can disappear from the persistent configuration only when no
// worker holds a captured binding and its actual directory is empty.
func sharedImageDirectoryDrained(path string) bool {
	info, err := privateImageDirectory(path)
	if err != nil {
		_, statErr := os.Lstat(path)
		return errors.Is(statErr, os.ErrNotExist)
	}
	lock, err := lockImageBindingDirectory(context.Background(), path, info, true, false)
	if err != nil || lock == nil {
		return false
	}
	defer func() { _ = lock.Close() }()
	files, err := os.ReadDir(path)
	return err == nil && len(files) == 0
}

func lockImageBindingDirectory(ctx context.Context, path string, info os.FileInfo, exclusive, wait bool) (*os.File, error) {
	workingDir, err := os.Stat(".")
	if err != nil {
		return nil, err
	}
	if os.SameFile(workingDir, info) {
		// A dedicated image root can itself be the inherited working
		// directory (e.g. an environment-configured service). Use its parent
		// inode solely as the binding lock in that case to keep it distinct
		// from the global quota lock. No parent entries are read or modified.
		path = filepath.Dir(path)
		info, err = os.Stat(path)
		if err != nil {
			return nil, err
		}
	}
	return lockLocalImageDirectory(ctx, path, info, exclusive, wait)
}

func (s *ImageStorageSettingService) resolveSharedSubmission(ctx context.Context) (ImageTaskBinding, error) {
	lock, err := lockSharedImageStorage(ctx)
	if err != nil {
		return ImageTaskBinding{}, ErrImageTaskUnavailable.WithCause(err)
	}
	defer func() { _ = lock.Close() }()
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	record, err := s.loadStrict(ctx)
	if err != nil {
		return ImageTaskBinding{}, ErrImageTaskUnavailable.WithCause(err)
	}
	s.syncSharedImageRecord(record)
	var backupRows []*Setting
	settings := s.settingsValues(record)
	if s.localSelection(record).Mode != imageStorageLocal && settings.Enabled && settings.ReuseBackupS3 {
		if s.backup == nil || s.backup.settingRepo == nil {
			return ImageTaskBinding{}, ErrImageTasksDisabled
		}
		row, err := s.backup.settingRepo.Get(ctx, settingKeyBackupS3Config)
		if err != nil && !errors.Is(err, ErrSettingNotFound) {
			return ImageTaskBinding{}, ErrImageTaskUnavailable.WithCause(err)
		}
		backupRows = append(backupRows, row)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(backupRows) != 0 {
		row := backupRows[0]
		if row == nil || row.UpdatedAt.IsZero() || row.ID != s.imageBackupID || !row.UpdatedAt.Equal(s.imageBackupUpdatedAt) {
			s.resolved = false
			s.imageBackupID, s.imageBackupUpdatedAt = 0, time.Time{}
			if row != nil {
				s.imageBackupID, s.imageBackupUpdatedAt = row.ID, row.UpdatedAt
			}
		}
	}
	uploader, enabled := s.resolveLocked(backupRows...)
	if s.localUnavailable {
		return ImageTaskBinding{}, ErrImageTaskUnavailable
	}
	if !enabled {
		return ImageTaskBinding{}, ErrImageTasksDisabled
	}
	binding := ImageTaskBinding{uploader: uploader}
	if !binding.IsLocal() {
		return binding, nil
	}
	store := uploader.localStore
	used, err := s.sharedImageUsage(ctx, record)
	if err != nil || used >= store.maxBytes {
		return ImageTaskBinding{}, ErrImageTaskUnavailable
	}
	rootLock, err := lockImageBindingDirectory(ctx, store.root, store.rootInfo, false, true)
	if err != nil {
		return ImageTaskBinding{}, ErrImageTaskUnavailable.WithCause(err)
	}
	directory := s.directories[uploader.localDirectoryID]
	directory.users++
	binding.release = sync.OnceFunc(func() { s.mu.Lock(); directory.users--; s.mu.Unlock(); _ = rootLock.Close() })
	return binding, nil
}

func (s *ImageStorageSettingService) refreshSharedDownloadIndex(ctx context.Context) {
	lock, err := lockSharedImageStorage(ctx)
	if err != nil {
		return
	}
	defer func() { _ = lock.Close() }()
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	record, err := s.loadStrict(ctx)
	if err == nil {
		s.syncSharedImageRecord(record)
	}
}

func (s *ImageStorageSettingService) sharedImageDirectoryRound(ctx context.Context) {
	lock, err := lockSharedImageStorage(ctx)
	if err != nil {
		return
	}
	defer func() { _ = lock.Close() }()
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	loadCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	record, err := s.loadStrict(loadCtx)
	cancel()
	if err != nil {
		logger.L().Warn("image_storage.settings_load_failed")
	} else {
		s.syncSharedImageRecord(record)
	}
	// Known private roots still have to be cleaned during a transient
	// settings read failure. New admissions and writes require a fresh row.
	s.mu.Lock()
	stores := make([]*LocalImageStore, 0, len(s.directories))
	for _, dir := range s.directories {
		if dir.store != nil {
			stores = append(stores, dir.store)
		}
	}
	s.mu.Unlock()
	for _, store := range stores {
		store.cleanupShared(ctx, time.Now())
	}
}

func (s *LocalImageStore) cleanupShared(ctx context.Context, now time.Time) {
	if s.checkRoot() != nil {
		return
	}
	entries, err := os.ReadDir(s.root)
	if err != nil {
		logger.L().Warn("image_storage.local_cleanup_failed")
		return
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return
		}
		id := entry.Name()
		if !localImageTaskID.MatchString(id) {
			continue
		}
		path := filepath.Join(s.root, id)
		info, err := privateImageDirectory(path)
		if err != nil {
			continue
		}
		lock, err := lockLocalImageDirectory(ctx, path, info, true, false)
		if err != nil || lock == nil {
			continue
		}
		current, err := privateImageDirectory(path)
		if err == nil && os.SameFile(info, current) {
			s.quota.Lock()
			entry := s.dirs[id]
			pending := entry != nil && entry.cleanupPending
			s.quota.Unlock()
			removed, retry := s.removeExpiredTask(id, pending, now)
			if retry {
				// A partial unlink changes directory mtime. Keep the original
				// expiry on the locked inode for every other worker and retain
				// the existing in-memory retry flag if the filesystem fails.
				if err := restoreLockedImageDirectoryTime(lock, current.ModTime()); err != nil {
					logger.L().Warn("image_storage.local_cleanup_expiry_restore_failed")
				}
			}
			s.quota.Lock()
			if removed {
				delete(s.dirs, id)
			} else if retry {
				if entry == nil {
					entry = &localImageDirectory{}
					s.dirs[id] = entry
				}
				entry.cleanupPending = true
			}
			s.quota.Unlock()
		}
		_ = lock.Close()
	}
}

func (w *localImageWriter) reserveSharedWrite(ctx context.Context, size int64) (func(), error) {
	owner := w.store.sharedOwner
	lock, err := lockSharedImageStorage(ctx)
	if err != nil {
		return nil, err
	}
	release := func() { _ = lock.Close() }
	loadCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	record, err := owner.loadStrict(loadCtx)
	cancel()
	if err != nil {
		release()
		return nil, fmt.Errorf("%w: could not read image storage settings", errLocalImageUnavailable)
	}
	if _, known := owner.directoryPaths(record)[w.store.root]; !known {
		release()
		return nil, errLocalImageUnavailable
	}
	used, err := owner.sharedImageUsage(ctx, record)
	if err != nil {
		release()
		return nil, fmt.Errorf("%w: could not verify shared image capacity", errLocalImageUnavailable)
	}
	if size > w.store.maxBytes-used {
		release()
		return nil, fmt.Errorf("%w: local capacity limit reached", errLocalImageUnavailable)
	}
	return release, nil
}
