package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// Decode before applying defaults so a mode-only request can preserve fields
// saved by another administrator after the page was opened.
func (in *ImageStorageSettings) UnmarshalJSON(data []byte) error {
	var request struct {
		imageStorageValues
		Patch json.RawMessage `json:"image_storage_patch"`
	}
	if err := json.Unmarshal(data, &request); err != nil {
		return err
	}
	*in = ImageStorageSettings(request.imageStorageValues)
	if len(request.Patch) == 0 {
		return nil
	}
	if bytes.Equal(bytes.TrimSpace(request.Patch), []byte("null")) {
		return errors.New("image_storage_patch must specify local disk or S3")
	}
	if err := json.Unmarshal(request.Patch, &in.ImageStoragePatch); err != nil {
		return err
	}
	return json.Unmarshal(data, &in.patchFields)
}

func (s *ImageStorageSettingService) settingsValues(record *imageStorageRecord) ImageStorageSettings {
	return imageStorageSettingsValues(record, s.fallback)
}

func imageStorageSettingsValues(record *imageStorageRecord, fallback config.ImageStorageConfig) ImageStorageSettings {
	if record == nil {
		return *settingsFromConfig(fallback)
	}
	values := ImageStorageSettings(record.imageStorageValues)
	if record.S3FromDeployment {
		deployment := settingsFromConfig(fallback)
		deployment.Enabled = values.Enabled
		deployment.VideoStorageEnabled = values.VideoStorageEnabled
		deployment.MaxDownloadBytes = values.MaxDownloadBytes
		return *deployment
	}
	return values
}

func mergeImageStoragePatch(in, current ImageStorageSettings) (ImageStorageSettings, error) {
	if in.ImageStoragePatch == nil || in.patchFields == nil {
		return in, nil
	}
	// Unmarshal only recognized fields into a copy of the current values.
	// The credential is deliberately omitted from the overlay base.
	current.SecretAccessKey = ""
	values := imageStorageValues(current)
	data, err := json.Marshal(in.patchFields)
	if err != nil {
		return ImageStorageSettings{}, err
	}
	if err := json.Unmarshal(data, &values); err != nil {
		return ImageStorageSettings{}, err
	}
	return ImageStorageSettings(values), nil
}

func readImageStorageRecord(row *Setting) (*imageStorageRecord, error) {
	if row == nil {
		return nil, nil //nolint:nilnil // a setting may not have been saved yet
	}
	var record *imageStorageRecord
	if err := json.Unmarshal([]byte(row.Value), &record); err != nil || record == nil {
		return nil, errors.New("image storage settings are invalid")
	}
	if record.Mode != "" && record.Mode != imageStorageLocal && record.Mode != imageStorageS3 {
		return nil, errors.New("image storage mode is invalid")
	}
	return record, nil
}

type pendingImageStorageWrite struct {
	previous *Setting
	record   *imageStorageRecord
	store    *LocalImageStore
	value    string
	revision time.Time
}

func sameImageStorageVersion(a, b *Setting) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.UpdatedAt.Equal(b.UpdatedAt) && a.Value == b.Value
}

// readAdminImageStorage runs under saveMu and uses the request's normal read
// to reconcile a write for which the database never returned a result.
func (s *ImageStorageSettingService) readAdminImageStorage(ctx context.Context) (*Setting, *imageStorageRecord, error) {
	if s.settingRepo == nil {
		return nil, nil, errors.New("image storage settings repository is unavailable")
	}
	row, err := s.settingRepo.Get(ctx, settingKeyImageStorageConfig)
	if err != nil && !errors.Is(err, ErrSettingNotFound) {
		return nil, nil, errors.New("image storage settings could not be read")
	}
	record, err := readImageStorageRecord(row)
	if err != nil {
		return nil, nil, err
	}
	if pending := s.pendingWrite; pending != nil && !sameImageStorageVersion(row, pending.previous) {
		s.publishConfirmedImageStorageWrite(row, record, pending)
		s.finishImageVideoChange(s.videoSettingsChangedFromPending(record))
		s.pendingWrite = nil
	}
	return row, record, nil
}

// Caller holds saveMu and has confirmed that the row differs from the
// pre-write revision. Reuse a staged directory when our write won.
func (s *ImageStorageSettingService) publishConfirmedImageStorageWrite(row *Setting, record *imageStorageRecord, pending *pendingImageStorageWrite) {
	if row != nil && row.UpdatedAt.Equal(pending.revision) && row.Value == pending.value {
		s.publishImageStorage(pending.record, pending.store)
	} else {
		ready := s.restoreImageDirectories(record, nil)
		s.mu.Lock()
		s.localQuotaReady = ready
		s.mu.Unlock()
		s.publishImageStorage(record, nil)
	}
}

func (s *ImageStorageSettingService) GetWithSelection(ctx context.Context) (*ImageStorageSettings, ImageStorageSelection, error) {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	_, record, err := s.readAdminImageStorage(ctx)
	if err != nil {
		return nil, ImageStorageSelection{}, err
	}
	values := s.settingsValues(record)
	values.SecretAccessKey = ""
	selection := s.localSelection(record)
	if selection.LocalDir == "" {
		selection.LocalDir = suggestedImageDirectory()
	}
	return &values, selection, nil
}

func (s *ImageStorageSettingService) prepareImageStorageSave(previous *imageStorageRecord, in ImageStorageSettings) (*imageStorageRecord, *LocalImageStore, error) {
	next := &imageStorageRecord{imageStorageValues: imageStorageValues(in)}
	if previous != nil {
		next.Mode = previous.Mode
		next.LocalDir = previous.LocalDir
		next.LocalBaseURL = previous.LocalBaseURL
		next.PreviousDirs = slices.Clone(previous.PreviousDirs)
		next.LegacyLocalDir = previous.LegacyLocalDir
	}
	if next.LegacyLocalDir == "" {
		next.LegacyLocalDir, _ = normalizeLocalImageDir(s.fallback.LocalDir)
	}
	patch := in.ImageStoragePatch
	values := ImageStorageSettings(next.imageStorageValues)
	values.ImageStoragePatch, values.patchFields = nil, nil
	next.imageStorageValues = imageStorageValues(values)
	if patch == nil {
		s.retainImageDirectories(next, "")
		return next, nil, nil
	}

	if patch.Mode == imageStorageS3 {
		if next.Mode == "" {
			old := s.localSelection(previous)
			next.LocalDir, _ = normalizeLocalImageDir(old.LocalDir)
			next.LocalBaseURL = old.LocalBaseURL
		}
		next.Mode = imageStorageS3
		s.retainImageDirectories(next, "")
		return next, nil, nil
	}
	if patch.Mode != imageStorageLocal {
		return nil, nil, infraerrors.BadRequest("IMAGE_STORAGE_MODE_INVALID", "Choose local disk or S3 for image storage.")
	}
	origin, err := normalizeLocalImageOrigin(patch.LocalBaseURL)
	if err != nil {
		return nil, nil, infraerrors.BadRequest("IMAGE_STORAGE_ADDRESS_INVALID", "Image settings were not saved: "+err.Error()+".")
	}
	dir, err := normalizeLocalImageDir(patch.LocalDir)
	if err != nil {
		return nil, nil, imageDirectorySaveError(err)
	}
	old, _ := normalizeLocalImageDir(s.localSelection(previous).LocalDir)
	next.Mode, next.LocalDir, next.LocalBaseURL = imageStorageLocal, dir, origin
	s.retainImageDirectories(next, old)
	store, err := s.prepareImageDirectory(dir, true, true, s.directoryPaths(next))
	if err != nil {
		return nil, nil, imageDirectorySaveError(err)
	}
	return next, store, nil
}

func imageDirectorySaveError(err error) error {
	return infraerrors.BadRequest("IMAGE_STORAGE_DIRECTORY_INVALID", "Image settings were not saved: "+err.Error()+". Choose a writable private image directory and try again.")
}

func (s *ImageStorageSettingService) publishImageStorage(record *imageStorageRecord, staged *LocalImageStore) {
	s.mu.Lock()
	s.publishImageStorageLocked(record, staged)
	s.mu.Unlock()
	s.startImageDirectoryWorker()
}

// Caller holds mu.
func (s *ImageStorageSettingService) publishImageStorageLocked(record *imageStorageRecord, staged *LocalImageStore) {
	s.imageRecord, s.imageLoaded = record, true
	s.resolved = false
	paths := s.directoryPaths(record)
	if staged != nil {
		s.attachDirectoryLocked(staged)
	}
	for id, dir := range s.directories {
		if _, keep := paths[dir.path]; !s.handoffPending && !keep && dir.drained() {
			delete(s.directories, id)
		}
	}
	s.localQuotaReady = s.imageDirectoriesAccountedLocked(paths)
	s.publishImageDownloadIndexLocked(record)
}

func sameImageS3Settings(a, b ImageStorageSettings) bool {
	return a.ReuseBackupS3 == b.ReuseBackupS3 &&
		a.Bucket == b.Bucket && a.Prefix == b.Prefix && a.PublicBaseURL == b.PublicBaseURL &&
		a.PresignExpiry == b.PresignExpiry && a.Endpoint == b.Endpoint && a.Region == b.Region &&
		a.AccessKeyID == b.AccessKeyID && a.ForcePathStyle == b.ForcePathStyle
}

func (s *ImageStorageSettingService) videoSettingsChanged(old, next *imageStorageRecord) bool {
	a, b := s.settingsValues(old), s.settingsValues(next)
	return a.VideoStorageEnabled != b.VideoStorageEnabled || a.ReuseBackupS3 != b.ReuseBackupS3 ||
		a.Endpoint != b.Endpoint || a.Region != b.Region || a.Bucket != b.Bucket || a.Prefix != b.Prefix ||
		a.AccessKeyID != b.AccessKeyID || a.SecretAccessKey != b.SecretAccessKey || a.ForcePathStyle != b.ForcePathStyle
}

func (s *ImageStorageSettingService) videoSettingsChangedFromPending(next *imageStorageRecord) bool {
	s.videoMu.Lock()
	defer s.videoMu.Unlock()
	return s.videoWritePending && s.videoSettingsChanged(s.videoWritePrior, next)
}

func (s *ImageStorageSettingService) beginImageVideoChange(previous *imageStorageRecord, changed bool) bool {
	s.videoMu.Lock()
	defer s.videoMu.Unlock()
	if !changed || s.videoWritePending {
		return false
	}
	s.videoGeneration++
	s.videoWritePrior, s.videoWritePending = previous, true
	return true
}

func (s *ImageStorageSettingService) finishImageVideoChange(changed bool) {
	s.videoMu.Lock()
	s.videoWritePrior, s.videoWritePending = nil, false
	if changed {
		s.videoGeneration++
		s.videoSnapshot.Store(nil)
	}
	s.videoMu.Unlock()
	if changed {
		select {
		case s.videoWake <- struct{}{}:
		default:
		}
	}
}

func (s *ImageStorageSettingService) sharedConnectionChanged(old, next *imageStorageRecord) bool {
	a, b := s.settingsValues(old), s.settingsValues(next)
	if a.ReuseBackupS3 != b.ReuseBackupS3 {
		return true
	}
	// Compare the same effective path as the video resolver. Saving unchanged
	// deployment credentials into the encrypted DB row must not block switches.
	ca, cb := imageStorageConfigFromSettings(&a), imageStorageConfigFromSettings(&b)
	normalizeVideoStorageTarget(ca)
	normalizeVideoStorageTarget(cb)
	if ca.Bucket != cb.Bucket || normalizeVideoStoragePrefix(ca.Prefix) != normalizeVideoStoragePrefix(cb.Prefix) {
		return true
	}
	if a.ReuseBackupS3 {
		return false // inherited endpoint and credentials are guarded at their source
	}
	if ca.Endpoint != cb.Endpoint || ca.Region != cb.Region || ca.AccessKeyID != cb.AccessKeyID || ca.ForcePathStyle != cb.ForcePathStyle {
		return true
	}
	oldStored, nextStored := old != nil && !old.S3FromDeployment, next != nil && !next.S3FromDeployment
	if oldStored == nextStored && ca.SecretAccessKey == cb.SecretAccessKey {
		return false
	}
	decode := func(secret string, stored bool) (string, error) {
		if !stored || secret == "" {
			return secret, nil
		}
		if s.encryptor == nil {
			return "", errors.New("storage credential cannot be decoded")
		}
		return s.encryptor.Decrypt(secret)
	}
	sa, ea := decode(ca.SecretAccessKey, oldStored)
	sb, eb := decode(cb.SecretAccessKey, nextStored)
	return ea != nil || eb != nil || sa != sb
}

func (s *ImageStorageSettingService) saveImageStorageRecord(ctx context.Context, row *Setting, old, next *imageStorageRecord, store *LocalImageStore) error {
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	repository, ok := s.settingRepo.(interface {
		CompareAndSetImageStorageConfig(context.Context, *time.Time, time.Time, string) (bool, error)
	})
	if !ok {
		return errors.New("image storage setting writes are unavailable")
	}
	var expected *time.Time
	revision := time.Now().UTC().Truncate(time.Microsecond)
	if row != nil {
		expected = &row.UpdatedAt
		if !revision.After(*expected) {
			revision = expected.Add(time.Microsecond)
		}
	}
	changedVideo := s.videoSettingsChanged(old, next)
	startedVideoChange := s.beginImageVideoChange(old, changedVideo)
	write := repository.CompareAndSetImageStorageConfig
	if guarded, ok := s.settingRepo.(interface {
		CompareAndSetSharedMediaStorageConfig(context.Context, *time.Time, time.Time, string) (bool, error)
	}); ok && s.sharedConnectionChanged(old, next) {
		write = guarded.CompareAndSetSharedMediaStorageConfig
	}
	written, err := write(ctx, expected, revision, string(data))
	if errors.Is(err, ErrSharedMediaConnectionInUse) || errors.Is(err, ErrSharedMediaConnectionBusy) {
		if startedVideoChange {
			s.finishImageVideoChange(false)
		}
		return err
	}
	if err != nil {
		s.pendingWrite = &pendingImageStorageWrite{previous: row, record: next, store: store, value: string(data), revision: revision}
		return infraerrors.ServiceUnavailable("IMAGE_STORAGE_SAVE_UNCONFIRMED", "The image settings save could not be confirmed. Reload the settings to check which values were saved.").WithCause(err)
	}
	if !written {
		if startedVideoChange {
			s.finishImageVideoChange(false)
		}
		return infraerrors.Conflict("IMAGE_STORAGE_SETTINGS_CHANGED", "The storage settings changed before this save. Reload the settings and try again.")
	}
	s.publishImageStorage(next, store)
	s.finishImageVideoChange(changedVideo || s.videoSettingsChangedFromPending(next))
	s.pendingWrite = nil
	return nil
}
