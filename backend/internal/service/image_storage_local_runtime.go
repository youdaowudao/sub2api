package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"go.uber.org/zap"
)

const (
	imageStorageLocal = "local"
	imageStorageS3    = "s3"
)

type imageStorageValues ImageStorageSettings

// The database record is separate from the input and public response.
type imageStorageRecord struct {
	imageStorageValues
	Mode             string   `json:"image_storage_mode,omitempty"`
	LocalDir         string   `json:"local_dir,omitempty"`
	LocalBaseURL     string   `json:"local_base_url,omitempty"`
	PreviousDirs     []string `json:"local_previous_dirs,omitempty"`
	LegacyLocalDir   string   `json:"legacy_local_dir,omitempty"`
	S3FromDeployment bool     `json:"s3_from_deployment,omitempty"`
}

type ImageStorageSelection struct {
	Mode         string `json:"mode"`
	LocalDir     string `json:"local_dir"`
	LocalBaseURL string `json:"local_base_url"`
}

type imageDirectory struct {
	path  string
	store *LocalImageStore
	users int
}

func (d *imageDirectory) drained() bool {
	return d.users == 0 && (d.store == nil || d.store.empty())
}

type imageDownloadIndex struct {
	stores map[string]*LocalImageStore
	legacy *LocalImageStore
}

type imageDirectoryWorker struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func (s *ImageStorageSettingService) localSelection(record *imageStorageRecord) ImageStorageSelection {
	selection := ImageStorageSelection{Mode: imageStorageS3}
	if s.fallback.LocalDir != "" {
		selection.Mode = imageStorageLocal
		selection.LocalDir = s.fallback.LocalDir
		selection.LocalBaseURL = s.fallback.LocalBaseURL
	}
	if record != nil && record.Mode != "" {
		return ImageStorageSelection{Mode: record.Mode, LocalDir: record.LocalDir, LocalBaseURL: record.LocalBaseURL}
	}
	return selection
}

func (s *ImageStorageSettingService) legacyDirectory(record *imageStorageRecord) string {
	if record != nil && record.LegacyLocalDir != "" {
		return record.LegacyLocalDir
	}
	return s.fallback.LocalDir
}

func localImageDirectoryID(path string) string {
	hash := sha256.Sum256([]byte(path))
	return hex.EncodeToString(hash[:])
}

func suggestedImageDirectory() string {
	base := strings.TrimSpace(os.Getenv("DATA_DIR"))
	if base == "" {
		if info, err := os.Stat("/app/data"); err == nil && info.IsDir() {
			base = "/app/data"
		} else {
			base = "data"
		}
	}
	dir, err := filepath.Abs(filepath.Join(base, "async-images"))
	if err != nil {
		return ""
	}
	return dir
}

func (s *ImageStorageSettingService) directoryPaths(record *imageStorageRecord) map[string]bool {
	selection := s.localSelection(record)
	paths := make(map[string]bool)
	if record != nil {
		for _, dir := range record.PreviousDirs {
			if clean, err := normalizeLocalImageDir(dir); err == nil {
				paths[clean] = false
			}
		}
	}
	if dir, err := normalizeLocalImageDir(s.legacyDirectory(record)); err == nil {
		paths[dir] = false
	}
	if dir, err := normalizeLocalImageDir(selection.LocalDir); err == nil {
		paths[dir] = selection.Mode == imageStorageLocal
	}
	return paths
}

func imageDirectoriesOverlap(first, second string) bool {
	return first == second || strings.HasPrefix(first, second+string(filepath.Separator)) ||
		strings.HasPrefix(second, first+string(filepath.Separator))
}

// prepareImageDirectory is serialized with setting writes and recovery, but
// does its filesystem work outside the lock used by admissions and downloads.
func (s *ImageStorageSettingService) prepareImageDirectory(dir string, create, probe bool, others map[string]bool) (*LocalImageStore, error) {
	s.mu.Lock()
	existing := s.directories[localImageDirectoryID(dir)]
	s.mu.Unlock()
	var store *LocalImageStore
	if existing != nil {
		store = existing.store
	}
	return s.validateImageDirectory(dir, create, probe, others, store)
}

func (s *ImageStorageSettingService) scanImageDirectory(dir string, create, probe bool, others map[string]bool) (*LocalImageStore, error) {
	return s.validateImageDirectory(dir, create, probe, others, nil)
}

func (s *ImageStorageSettingService) validateImageDirectory(dir string, create, probe bool, others map[string]bool, store *LocalImageStore) (*LocalImageStore, error) {
	for other := range others {
		if other != dir && imageDirectoriesOverlap(other, dir) {
			return nil, errors.New("choose a directory outside the current and previous image directories")
		}
	}
	maxBytes := s.fallback.LocalMaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultLocalImageCapacity
	}
	if store == nil {
		var err error
		store, err = openLocalImageStore(dir, maxBytes, create)
		if err != nil {
			return nil, err
		}
	}
	for other := range others {
		if other == dir {
			continue
		}
		info, err := os.Lstat(other)
		if err == nil && os.SameFile(store.rootInfo, info) {
			return nil, errors.New("this path points to an existing image directory; use its original path")
		}
	}
	if probe {
		if err := store.probeWritable(); err != nil {
			return nil, err
		}
	}
	return store, nil
}

func (s *ImageStorageSettingService) attachDirectoryLocked(store *LocalImageStore) bool {
	id := localImageDirectoryID(store.root)
	if existing := s.directories[id]; existing != nil && existing.store != nil {
		return true
	}
	s.localQuota.Lock()
	defer s.localQuota.Unlock()
	if store.used > math.MaxInt64-s.localQuota.used {
		return false
	}
	s.localQuota.used += store.used
	store.quota = &s.localQuota
	s.directories[id] = &imageDirectory{path: store.root, store: store}
	return true
}

func (s *ImageStorageSettingService) restoreImageDirectories(record *imageStorageRecord, prepared *LocalImageStore) bool {
	paths := s.directoryPaths(record)
	ready := true
	for path, active := range paths {
		if prepared != nil && prepared.root == path {
			continue
		}
		id := localImageDirectoryID(path)
		s.mu.Lock()
		existing := s.directories[id]
		s.mu.Unlock()
		if existing != nil && (existing.store != nil || !active) {
			continue
		}
		store, err := s.prepareImageDirectory(path, active, active, paths)
		if errors.Is(err, os.ErrNotExist) && !active {
			s.mu.Lock()
			s.directories[id] = &imageDirectory{path: path}
			s.mu.Unlock()
			continue
		}
		if err != nil {
			ready = false
			logger.L().Warn("image_storage.local_initialization_failed", zap.Error(err))
			continue
		}
		s.mu.Lock()
		ready = s.attachDirectoryLocked(store) && ready
		s.mu.Unlock()
	}
	return ready
}

// Keep the last local directory in the settings for the next switch back to
// local mode. Retired directories are removable once both bindings and files
// have drained. Reference counts and directory selection share s.mu.
func (s *ImageStorageSettingService) retainImageDirectories(record *imageStorageRecord, previous string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	candidates := append([]string(nil), record.PreviousDirs...)
	if previous != "" && previous != record.LocalDir && previous != record.LegacyLocalDir {
		candidates = append(candidates, previous)
	}
	record.PreviousDirs = nil
	seen := make(map[string]bool)
	for _, path := range candidates {
		if seen[path] || path == record.LocalDir || path == record.LegacyLocalDir {
			continue
		}
		seen[path] = true
		dir := s.directories[localImageDirectoryID(path)]
		if !s.handoffPending && path != previous && dir != nil && dir.drained() {
			continue
		}
		record.PreviousDirs = append(record.PreviousDirs, path)
	}
}

func (s *ImageStorageSettingService) imageDirectoriesAccountedLocked(paths map[string]bool) bool {
	for path, active := range paths {
		entry := s.directories[localImageDirectoryID(path)]
		if entry == nil || active && entry.store == nil {
			return false
		}
	}
	return true
}

func (s *ImageStorageSettingService) publishImageDownloadIndexLocked(record *imageStorageRecord) {
	index := &imageDownloadIndex{stores: make(map[string]*LocalImageStore, len(s.directories))}
	for id, dir := range s.directories {
		if dir.store != nil {
			index.stores[id] = dir.store
		}
	}
	if path, err := normalizeLocalImageDir(s.legacyDirectory(record)); err == nil {
		index.legacy = index.stores[localImageDirectoryID(path)]
	}
	s.downloadIndex.Store(index)
}

func (s *ImageStorageSettingService) openImageDirectory(id string) *LocalImageStore {
	index := s.downloadIndex.Load()
	if index == nil {
		return nil
	}
	if id == "" {
		return index.legacy
	}
	return index.stores[id]
}

// Start at most one process-level worker, including in the absence of a store
// when settings could not be read. The provider never waits for this read.
func (s *ImageStorageSettingService) startImageDirectoryWorker() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.directoryWorker != nil || s.directoryWorkerStopped {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	worker := &imageDirectoryWorker{cancel: cancel, done: make(chan struct{})}
	s.directoryWorker = worker
	go s.runImageDirectoryWorker(ctx, worker)
}

func (s *ImageStorageSettingService) runImageDirectoryWorker(ctx context.Context, worker *imageDirectoryWorker) {
	defer func() {
		s.mu.Lock()
		if s.directoryWorker == worker {
			s.directoryWorker = nil
		}
		s.mu.Unlock()
		close(worker.done)
	}()
	for ctx.Err() == nil {
		s.imageDirectoryRound(ctx)
		s.mu.Lock()
		if !s.needsImageDirectoryWorkerLocked() {
			s.directoryWorker = nil
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
		timer := time.NewTimer(localImageCleanupInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (s *ImageStorageSettingService) needsImageDirectoryWorkerLocked() bool {
	if s.handoffPending || !s.imageLoaded || !s.localQuotaReady {
		return true
	}
	selection := s.localSelection(s.imageRecord)
	active, _ := normalizeLocalImageDir(selection.LocalDir)
	for _, dir := range s.directories {
		if selection.Mode == imageStorageLocal && dir.path == active || !dir.drained() {
			return true
		}
	}
	return false
}

func (s *ImageStorageSettingService) imageDirectoryRound(ctx context.Context) {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.mu.Lock()
	record, loaded, ready := s.imageRecord, s.imageLoaded, s.localQuotaReady
	wasLoaded, wasReady := loaded, ready
	pending, exited, configurationReady, invalidRecord := s.handoffPending, s.predecessorsExited, s.handoffConfigReady, s.handoffInvalidRecord
	s.mu.Unlock()
	if pending && exited {
		if invalidRecord {
			loadCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			_ = s.reloadHandoffStorageLocked(loadCtx)
			cancel()
			s.mu.Lock()
			record, configurationReady = s.imageRecord, s.handoffConfigReady
			s.mu.Unlock()
		}
		if configurationReady {
			s.inventoryAfterPredecessors(record)
		}
		return
	}
	if pending && loaded && ready {
		return
	}
	if !loaded && s.pendingWrite == nil {
		loadCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		var err error
		var loadedRecord *imageStorageRecord
		loadedRecord, err = s.loadStrict(loadCtx)
		cancel()
		if err == nil {
			record, loaded = loadedRecord, true
		} else {
			logger.L().Warn("image_storage.settings_load_failed")
		}
	}
	restored := !wasReady || !wasLoaded
	if restored {
		ready = s.restoreImageDirectories(record, nil)
	}
	s.mu.Lock()
	s.imageRecord, s.imageLoaded, s.localQuotaReady = record, loaded, ready
	if restored {
		s.publishImageDownloadIndexLocked(record)
	}
	if loaded != wasLoaded || ready != wasReady {
		s.resolved = false
	}
	var stores []*LocalImageStore
	for _, dir := range s.directories {
		if dir.store != nil && !dir.store.empty() {
			stores = append(stores, dir.store)
		}
	}
	s.mu.Unlock()
	if !pending {
		for _, store := range stores {
			store.cleanup(time.Now())
		}
	}
}
