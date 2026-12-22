package service

import (
	"context"
	"errors"
	"math"
	"os"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

// ReloadAfterPredecessors loads the committed storage setting once without
// clearing a usable video snapshot. Only the new worker may accept local
// image tasks after a fresh inventory of every retained directory.
func (s *ImageStorageSettingService) ReloadAfterPredecessors(ctx context.Context) error {
	s.mu.Lock()
	s.predecessorsExited = true
	s.mu.Unlock()

	s.saveMu.Lock()
	err := s.reloadHandoffStorageLocked(ctx)
	s.saveMu.Unlock()
	if ctx.Err() == nil {
		s.mu.Lock()
		ready := s.handoffPending && s.handoffConfigReady
		s.mu.Unlock()
		if ready {
			s.imageDirectoryRound(ctx)
		}
		s.startImageDirectoryWorker()
	}
	return err
}

// Caller holds saveMu. Read each authoritative row just once on successful
// handoff. Invalid stored configuration belongs to the existing storage
// workers' recovery path, not the temporary handoff retry loop.
func (s *ImageStorageSettingService) reloadHandoffStorageLocked(ctx context.Context) error {
	s.videoMu.Lock()
	generation := s.videoGeneration
	cachedCfg, cachedClient := s.videoClientCfg, s.videoClient
	s.videoMu.Unlock()

	if s.settingRepo == nil {
		return errors.New("image storage settings repository is unavailable")
	}
	row, err := s.settingRepo.Get(ctx, settingKeyImageStorageConfig)
	if err != nil && !errors.Is(err, ErrSettingNotFound) {
		return err
	}
	pending := s.pendingWrite
	confirmedPending := pending != nil && !sameImageStorageVersion(row, pending.previous)
	record, err := readImageStorageRecord(row)
	if err != nil {
		// The existing directory worker will retry at its original cadence.
		s.mu.Lock()
		firstInvalid := !s.handoffInvalidRecord
		s.handoffInvalidRecord = true
		s.mu.Unlock()
		if confirmedPending {
			s.pendingWrite = nil
			s.finishImageVideoChange(true)
		} else if firstInvalid {
			s.invalidateVideoStorage()
		}
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	settings := s.settingsValues(record)
	local := s.localSelection(record).Mode == imageStorageLocal
	s.mu.Lock()
	waiting := s.handoffPending
	if confirmedPending && waiting {
		// A confirmed write supersedes an earlier partial handoff.
		s.handoffConfigReady = false
	}
	s.mu.Unlock()
	if confirmedPending && !waiting && local {
		// Admissions may have resumed while only video refresh was
		// retrying. Reconcile as the original administrator read would,
		// preserving captured bindings, without clearing the video snapshot.
		s.publishConfirmedImageStorageWrite(row, record, pending)
	}
	if local {
		s.mu.Lock()
		s.publishHandoffImageRecordLocked(record, nil)
		s.mu.Unlock()
	}

	var imageBackupCfg, videoBackupCfg *BackupS3Config
	var videoErr error
	if settings.ReuseBackupS3 {
		if s.backup == nil || s.backup.settingRepo == nil {
			videoErr = errors.New("backup storage settings are unavailable")
		} else {
			raw, err := s.backup.settingRepo.GetValue(ctx, settingKeyBackupS3Config)
			if err != nil && !errors.Is(err, ErrSettingNotFound) {
				return err
			}
			if err == nil && raw != "" {
				// Image storage retains the legacy plaintext fallback; video
				// requires the strictly decoded credentials. Reuse these bytes.
				imageBackupCfg, _, _ = s.backup.decodeS3Config(raw)
				videoBackupCfg, videoErr = s.backup.decodeS3ConfigForVideo(raw)
			}
		}
	}

	var resolved *config.ImageStorageConfig
	var snapshot *VideoStorageSnapshot
	if videoErr == nil {
		resolved, videoErr = s.imageStorageConfig(ctx, &settings, record != nil && !record.S3FromDeployment, true, videoBackupCfg)
	}
	if videoErr == nil {
		snapshot, videoErr = s.buildVideoStorageSnapshot(ctx, resolved, cachedCfg, cachedClient)
	}
	var imageUploader *ImageResultUploader
	s.mu.Lock()
	needsImage := (!s.handoffConfigReady || confirmedPending) && !local
	s.mu.Unlock()
	if needsImage {
		imageUploader, err = s.prepareHandoffImageUploader(ctx, record, &settings, imageBackupCfg, resolved, snapshot)
		if err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if errors.Is(videoErr, context.DeadlineExceeded) || errors.Is(videoErr, context.Canceled) {
		return videoErr
	}

	// Same lock order as resolveLocked. Publish the freshly read image and
	// video credentials together only if neither was invalidated meanwhile.
	s.mu.Lock()
	s.videoMu.Lock()
	if generation != s.videoGeneration {
		s.videoMu.Unlock()
		s.mu.Unlock()
		return errors.New("video storage configuration changed during handoff")
	}
	s.videoGeneration++
	if confirmedPending {
		s.pendingWrite = nil
		s.videoWritePrior, s.videoWritePending = nil, false
	}
	if videoErr == nil {
		s.publishVideoStorageSnapshotLocked(snapshot, resolved, settings.ReuseBackupS3)
	} else {
		// Confirmed invalid settings: resume the original lazy worker recovery.
		s.videoSnapshot.Store(nil)
	}
	if needsImage {
		if confirmedPending && !waiting {
			// A pending local-to-S3 save can become authoritative after
			// local admissions resumed. Publish the prepared uploader
			// together with the record only after its backup read succeeds.
			s.publishImageStorageLocked(record, nil)
			s.resolved = true
			s.uploader, s.enabled, s.localUnavailable = imageUploader, imageUploader != nil, false
		} else {
			s.publishHandoffImageRecordLocked(record, imageUploader)
		}
	}
	s.videoMu.Unlock()
	s.mu.Unlock()
	if videoErr != nil {
		logger.L().Warn("video_storage.handoff_configuration_invalid")
		select {
		case s.videoWake <- struct{}{}:
		default:
		}
	}
	return nil
}

// Reuse the video client (or the previous cached client) for an identical
// image configuration, as resolveLocked does. An invalid S3 configuration
// keeps image tasks disabled just as the ordinary resolver would.
func (s *ImageStorageSettingService) prepareHandoffImageUploader(ctx context.Context, record *imageStorageRecord, settings *ImageStorageSettings, backupCfg *BackupS3Config, videoCfg *config.ImageStorageConfig, snapshot *VideoStorageSnapshot) (*ImageResultUploader, error) {
	cfg, err := s.imageStorageConfig(ctx, settings, record != nil && !record.S3FromDeployment, false, backupCfg)
	if err != nil || !cfg.Enabled || !cfg.IsConfigured() {
		return nil, ctx.Err()
	}
	var storage ImageStorage
	if videoCfg != nil && snapshot != nil && *videoCfg == *cfg {
		storage, _ = snapshot.Store.(ImageStorage)
	}
	if storage == nil {
		storage = s.currentVideoImageClient(cfg)
	}
	if storage == nil && s.factory != nil {
		storage, err = s.factory(ctx, cfg)
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err != nil || storage == nil {
		return nil, nil
	}
	return NewImageResultUploader(storage, cfg.Prefix, cfg.MaxDownloadByte, nil), nil
}

// Caller holds saveMu and mu. On a retry after the image side is already ready,
// retain its current configuration and avoid clearing or rebuilding it.
func (s *ImageStorageSettingService) publishHandoffImageRecordLocked(record *imageStorageRecord, uploader *ImageResultUploader) {
	if s.handoffConfigReady {
		return
	}
	s.imageRecord, s.imageLoaded = record, true
	s.handoffConfigReady = true
	s.handoffInvalidRecord = false
	s.localQuotaReady = false
	s.resolved = false
	if s.localSelection(record).Mode != imageStorageLocal {
		s.resolved = true
		s.uploader, s.enabled, s.localUnavailable = uploader, uploader != nil, false
	}
}

// Caller holds saveMu. There are no local bindings in this worker yet. Build
// a replacement directory map and quota without exposing partial results or
// cleaning files while another worker may still write.
func (s *ImageStorageSettingService) inventoryAfterPredecessors(record *imageStorageRecord) {
	paths := s.directoryPaths(record)
	directories := make(map[string]*imageDirectory, len(paths))
	var total int64
	for path, active := range paths {
		id := localImageDirectoryID(path)
		store, err := s.scanImageDirectory(path, active, active, paths)
		if errors.Is(err, os.ErrNotExist) && !active {
			directories[id] = &imageDirectory{path: path}
			continue
		}
		if err != nil || store.used > math.MaxInt64-total {
			logger.L().Warn("image_storage.handoff_inventory_failed")
			return
		}
		total += store.used
		directories[id] = &imageDirectory{path: path, store: store}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.localQuota.Lock()
	defer s.localQuota.Unlock()
	for _, directory := range directories {
		if directory.store != nil {
			directory.store.quota = &s.localQuota
		}
	}
	s.directories = directories
	s.localQuota.used = total
	s.localQuotaReady = true
	s.handoffPending = false
	if s.localSelection(record).Mode == imageStorageLocal {
		s.resolved = false
	}
	s.publishImageDownloadIndexLocked(record)
}
