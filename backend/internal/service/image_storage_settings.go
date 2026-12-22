package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"go.uber.org/zap"
)

const settingKeyImageStorageConfig = "image_storage_config"

// ErrImageStorageIncomplete 表示开关已打开但凭证不全，无法启用异步生图。
var ErrImageStorageIncomplete = errors.New("image storage is enabled but bucket/access_key_id/secret_access_key are incomplete")

// ImageStorageFactory 由 repository 层提供，把配置变成一个可用的对象存储实现。
// 与 BackupObjectStoreFactory 同样的注入方式，避免 service 反向依赖 repository。
type ImageStorageFactory func(ctx context.Context, cfg *config.ImageStorageConfig) (ImageStorage, error)

// ImageStorageSettings 是后台可编辑的异步生图对象存储配置。
//
// ReuseBackupS3 为真时不保存自己的凭证，直接借用数据库备份已配置的 S3 端点与密钥，
// 只用自己的 Bucket/Prefix 区分对象；这样"数据走 backups/、图片走 images/"无需重复配置。
type ImageStorageSettings struct {
	Enabled             bool `json:"enabled"`
	VideoStorageEnabled bool `json:"video_storage_enabled"`
	ReuseBackupS3       bool `json:"reuse_backup_s3"`

	Bucket           string `json:"bucket"` // 留空且复用备份时，沿用备份桶
	Prefix           string `json:"prefix"`
	PublicBaseURL    string `json:"public_base_url"`
	PresignExpiry    int    `json:"presign_expiry_hours"`
	MaxDownloadBytes int64  `json:"max_download_bytes"`

	// 以下仅在 ReuseBackupS3 为假时使用
	Endpoint        string `json:"endpoint"`
	Region          string `json:"region"`
	AccessKeyID     string `json:"access_key_id"`
	SecretAccessKey string `json:"secret_access_key,omitempty"` //nolint:revive // field name follows AWS convention
	ForcePathStyle  bool   `json:"force_path_style"`

	ImageStoragePatch *ImageStorageSelection `json:"image_storage_patch,omitempty"`
	patchFields       map[string]json.RawMessage
}

// ImageStorageSettingService 读写后台设置，并把结果解析成一个可直接使用的 uploader。
//
// 解析结果带缓存：网关每次请求都要判断功能是否开启，不能每次都查库。保存设置时调用
// Invalidate 清缓存，下一次请求即重建客户端——这是"后台开关立即生效、无需重启"的实现。
type ImageStorageSettingService struct {
	settingRepo   SettingRepository
	encryptor     SecretEncryptor
	backup        *BackupService
	factory       ImageStorageFactory
	sharedWorkers bool

	// fallback 是 config.yaml 里的配置。后台从未保存过设置时沿用它，
	// 保证升级前已用配置文件开启该功能的部署不被打断。
	fallback config.ImageStorageConfig

	saveMu       sync.Mutex
	pendingWrite *pendingImageStorageWrite

	mu                     sync.Mutex
	resolved               bool
	uploader               *ImageResultUploader
	enabled                bool
	imageRecord            *imageStorageRecord
	imageLoaded            bool
	managedStartup         bool
	localQuota             localImageQuota
	localQuotaReady        bool
	directories            map[string]*imageDirectory
	directoryWorker        *imageDirectoryWorker
	directoryWorkerStopped bool
	downloadIndex          atomic.Pointer[imageDownloadIndex]
	localUnavailable       bool
	imageBackupID          int64
	imageBackupUpdatedAt   time.Time

	// Video has an independent resolver: hot financial and download paths only
	// read an immutable snapshot. Loading outside the publication lock must not
	// publish an old snapshot after configuration invalidation.
	videoMu           sync.Mutex
	videoLoadMu       sync.Mutex
	videoGeneration   uint64
	videoWritePrior   *imageStorageRecord
	videoWritePending bool
	videoUsesBackup   bool // meaningful only while a snapshot is published
	videoSnapshot     atomic.Pointer[VideoStorageSnapshot]
	videoClientCfg    *config.ImageStorageConfig
	videoClient       VideoStorage
	videoWake         chan struct{}
}

func NewImageStorageSettingService(
	settingRepo SettingRepository,
	encryptor SecretEncryptor,
	backup *BackupService,
	factory ImageStorageFactory,
	fallback config.ImageStorageConfig,
) *ImageStorageSettingService {
	svc := &ImageStorageSettingService{
		settingRepo:   settingRepo,
		encryptor:     encryptor,
		backup:        backup,
		factory:       factory,
		fallback:      fallback,
		videoWake:     make(chan struct{}, 1),
		directories:   make(map[string]*imageDirectory),
		sharedWorkers: localImageSharedWorkersEnabled(),
	}
	if backup != nil {
		backup.setVideoStorageInvalidator(svc.invalidateVideoStorageForBackup)
	}
	return svc
}

// Resolver 返回可注入 ImageTaskService 的解析函数。
func (s *ImageStorageSettingService) Resolver() ImageStorageResolver {
	return func() (*ImageResultUploader, bool) {
		return s.resolve()
	}
}

func (s *ImageStorageSettingService) resolve() (*ImageResultUploader, bool) {
	if s == nil {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.resolveLocked()
}

func (s *ImageStorageSettingService) resolveLocked(backupRows ...*Setting) (*ImageResultUploader, bool) {
	if s.resolved {
		return s.uploader, s.enabled
	}

	ctx := context.Background()
	s.resolved = true
	s.uploader, s.enabled = nil, false
	s.localUnavailable = false
	if !s.imageLoaded {
		if s.managedStartup {
			s.localUnavailable = true
			return nil, false
		}
		record, err := s.loadStrict(ctx)
		if err != nil && s.fallback.LocalDir != "" {
			s.localUnavailable = true
			return nil, false
		}
		s.imageRecord, s.imageLoaded = record, true
	}
	selection := s.localSelection(s.imageRecord)
	settings := s.settingsValues(s.imageRecord)
	if selection.Mode == imageStorageLocal {
		if !settings.Enabled {
			return nil, false
		}
		dir, pathErr := normalizeLocalImageDir(selection.LocalDir)
		origin, urlErr := normalizeLocalImageOrigin(selection.LocalBaseURL)
		directory := s.directories[localImageDirectoryID(dir)]
		if pathErr != nil || urlErr != nil || directory == nil || directory.store == nil || !s.localQuotaReady {
			s.localUnavailable = true
			return nil, false
		}
		s.uploader = NewImageResultUploader(nil, "", settings.MaxDownloadBytes, nil)
		s.uploader.localStore = directory.store
		s.uploader.localDirectoryID = localImageDirectoryID(dir)
		s.uploader.localBaseURL = origin
		s.enabled = true
		return s.uploader, true
	}

	cfg, err := s.imageStorageConfig(ctx, &settings, s.imageRecord != nil && !s.imageRecord.S3FromDeployment, false, backupRows...)
	if err != nil {
		logger.L().Warn("image_storage.settings_load_failed; async image tasks stay disabled", zap.Error(err))
		return nil, false
	}
	if !cfg.Enabled {
		return nil, false
	}
	if !cfg.IsConfigured() {
		logger.L().Warn("image_storage is enabled but not fully configured; async image tasks are disabled",
			zap.Strings("missing_keys", cfg.MissingCredentialKeys()))
		return nil, false
	}

	storage := s.currentVideoImageClient(cfg)
	if storage == nil {
		if s.factory == nil {
			return nil, false
		}
		storage, err = s.factory(ctx, cfg)
	}
	if err != nil {
		logger.L().Error("image_storage.client_build_failed; async image tasks stay disabled", zap.Error(err))
		return nil, false
	}
	s.uploader = NewImageResultUploader(storage, cfg.Prefix, cfg.MaxDownloadByte, nil)
	s.rememberImageClientForVideo(cfg, storage)
	s.enabled = true
	return s.uploader, true
}

// ResolveSubmission retrieves the cached binding and local availability reason
// under the same lock, without a second configuration read.
func (s *ImageStorageSettingService) ResolveSubmission(contexts ...context.Context) (ImageTaskBinding, error) {
	if s == nil {
		return ImageTaskBinding{}, ErrImageTasksDisabled
	}
	if s.sharedWorkers {
		ctx := context.Background()
		if len(contexts) > 0 {
			ctx = contexts[0]
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return s.resolveSharedSubmission(ctx)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	uploader, enabled := s.resolveLocked()
	if s.localUnavailable {
		return ImageTaskBinding{}, ErrImageTaskUnavailable
	}
	if !enabled {
		return ImageTaskBinding{}, ErrImageTasksDisabled
	}
	binding := ImageTaskBinding{uploader: uploader}
	if binding.IsLocal() {
		directory := s.directories[uploader.localDirectoryID]
		directory.users++
		binding.release = sync.OnceFunc(func() {
			s.mu.Lock()
			directory.users--
			s.mu.Unlock()
		})
	}
	return binding, nil
}

// StopLocalStorage cancels and joins the directory worker.
func (s *ImageStorageSettingService) StopLocalStorage() {
	if s == nil {
		return
	}
	s.mu.Lock()
	worker := s.directoryWorker
	s.mu.Unlock()
	if worker != nil {
		worker.cancel()
		<-worker.done
	}
}

// StopLocalStorageBackground retires the periodic inventory worker without
// invalidating captured bindings or request-serving downloads.
func (s *ImageStorageSettingService) StopLocalStorageBackground() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.directoryWorkerStopped = true
	s.mu.Unlock()
	s.StopLocalStorage()
}

// Invalidate 丢弃缓存，使下一次请求按最新设置重新解析。
func (s *ImageStorageSettingService) Invalidate() {
	if s == nil {
		return
	}
	s.invalidateVideoStorage()
	s.mu.Lock()
	s.resolved = false
	s.imageLoaded = false
	s.uploader = nil
	s.enabled = false
	s.localUnavailable = false
	s.mu.Unlock()
	if s.managedStartup {
		s.startImageDirectoryWorker()
	}
}

// Get 返回后台设置（SecretAccessKey 已脱敏）。从未保存过时返回 config.yaml 的等价值。
func (s *ImageStorageSettingService) Get(ctx context.Context) (*ImageStorageSettings, error) {
	settings, _, err := s.GetWithSelection(ctx)
	return settings, err
}

// SecretConfigured 供前端展示"已配置"占位符。
func (s *ImageStorageSettingService) SecretConfigured(ctx context.Context) bool {
	record, err := s.loadStrict(ctx)
	if err != nil {
		return false
	}
	settings := s.settingsValues(record)
	if settings.ReuseBackupS3 {
		cfg, err := s.backupCredentials(ctx)
		return err == nil && cfg != nil && cfg.SecretAccessKey != ""
	}
	return settings.SecretAccessKey != ""
}

// Update 保存设置并立即生效。SecretAccessKey 留空表示沿用已保存的值。
func (s *ImageStorageSettingService) Update(ctx context.Context, in ImageStorageSettings) (*ImageStorageSettings, error) {
	unlock, err := s.lockImageStorageIfShared(ctx)
	if err != nil {
		return nil, ErrImageTaskUnavailable.WithCause(err)
	}
	defer unlock()
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	row, previous, err := s.readAdminImageStorage(ctx)
	if err != nil {
		return nil, err
	}
	current := s.settingsValues(previous)
	in, err = mergeImageStoragePatch(in, current)
	if err != nil {
		return nil, err
	}

	normalizeImageStorageSettings(&in)
	normalized := current
	normalizeImageStorageSettings(&normalized)
	sameS3 := in.SecretAccessKey == "" && sameImageS3Settings(in, normalized)
	var fromDeployment bool
	switch {
	case sameS3 && (in.ImageStoragePatch != nil || previous != nil && previous.S3FromDeployment):
		// Copy the original values without changing their defaults or source.
		current.Enabled = in.Enabled
		current.VideoStorageEnabled = in.VideoStorageEnabled
		current.MaxDownloadBytes = in.MaxDownloadBytes
		current.ImageStoragePatch = in.ImageStoragePatch
		fromDeployment = previous == nil || previous.S3FromDeployment
		if fromDeployment {
			current.SecretAccessKey = ""
		}
		in = current
	case in.ReuseBackupS3:
		in.Endpoint, in.Region, in.AccessKeyID, in.SecretAccessKey = "", "", "", ""
		in.ForcePathStyle = false
	default:
		stored, err := s.inheritImageStorageSecret(previous, &in)
		if err != nil {
			return nil, err
		}
		if !stored && in.SecretAccessKey != "" {
			if s.backup == nil || !s.backup.EncryptionKeyConfigured() {
				return nil, ErrSecretEncryptionKeyNotConfigured
			}
			encrypted, err := s.encryptor.Encrypt(in.SecretAccessKey)
			if err != nil {
				return nil, fmt.Errorf("encrypt secret: %w", err)
			}
			in.SecretAccessKey = encrypted
		}
	}
	record, staged, err := s.prepareImageStorageSave(previous, in)
	if err != nil {
		return nil, err
	}
	if staged != nil {
		s.mu.Lock()
		accounted := s.imageDirectoriesAccountedLocked(s.directoryPaths(record))
		s.mu.Unlock()
		if !accounted {
			s.restoreImageDirectories(record, staged)
		}
	}
	record.S3FromDeployment = fromDeployment
	if err := s.saveImageStorageRecord(ctx, row, previous, record, staged); err != nil {
		return nil, err
	}
	out := s.settingsValues(record)
	out.SecretAccessKey = ""
	return &out, nil
}

// TestConnection 用给定设置试建一次客户端，用于后台的"测试连接"按钮。
// 与 Update 一样支持留空 SecretAccessKey 表示沿用已保存的值。
func (s *ImageStorageSettingService) TestConnection(ctx context.Context, in ImageStorageSettings) error {
	normalizeImageStorageSettings(&in)
	stored := false
	if !in.ReuseBackupS3 && in.SecretAccessKey == "" {
		old, err := s.loadStrict(ctx)
		if err != nil {
			return err
		}
		stored, err = s.inheritImageStorageSecret(old, &in)
		if err != nil {
			return err
		}
	}
	cfg, err := s.imageStorageConfig(ctx, &in, stored, in.VideoStorageEnabled)
	if err != nil {
		return err
	}
	if !cfg.IsConfigured() {
		return ErrImageStorageIncomplete
	}
	if _, err := s.factory(ctx, cfg); err != nil {
		return err
	}
	return nil
}

func imageStorageConfigFromSettings(in *ImageStorageSettings) *config.ImageStorageConfig {
	return &config.ImageStorageConfig{
		Enabled:             in.Enabled,
		VideoStorageEnabled: in.VideoStorageEnabled,
		Bucket:              in.Bucket,
		Prefix:              in.Prefix,
		PublicBaseURL:       in.PublicBaseURL,
		PresignExpiry:       in.PresignExpiry,
		MaxDownloadByte:     in.MaxDownloadBytes,
		Endpoint:            in.Endpoint,
		Region:              in.Region,
		AccessKeyID:         in.AccessKeyID,
		SecretAccessKey:     in.SecretAccessKey,
		ForcePathStyle:      in.ForcePathStyle,
	}
}

func inheritStorageConnection(cfg *config.ImageStorageConfig, backupCfg *BackupS3Config) {
	cfg.Endpoint = backupCfg.Endpoint
	cfg.Region = backupCfg.Region
	cfg.AccessKeyID = backupCfg.AccessKeyID
	cfg.SecretAccessKey = backupCfg.SecretAccessKey
	cfg.ForcePathStyle = backupCfg.ForcePathStyle
	if cfg.Bucket == "" {
		cfg.Bucket = backupCfg.Bucket
	}
}

func (s *ImageStorageSettingService) imageStorageConfig(ctx context.Context, in *ImageStorageSettings, storedSecret, strictVideo bool, backupRows ...*Setting) (*config.ImageStorageConfig, error) {
	cfg := imageStorageConfigFromSettings(in)
	if in.ReuseBackupS3 {
		var backupCfg *BackupS3Config
		var err error
		if strictVideo {
			if s.backup == nil {
				return nil, errors.New("backup service is unavailable")
			}
			backupCfg, err = s.backup.loadS3ConfigForVideo(ctx)
		} else if len(backupRows) != 0 {
			// The supervised admission already read the shared backup row.
			if backupRows[0] != nil && backupRows[0].Value != "" && s.backup != nil {
				backupCfg, _, err = s.backup.decodeS3Config(backupRows[0].Value)
			}
		} else {
			backupCfg, err = s.backupCredentials(ctx)
		}
		if err != nil {
			return nil, err
		}
		if backupCfg == nil {
			return nil, errors.New("image storage is set to reuse the backup S3 configuration, but no backup S3 configuration exists")
		}
		inheritStorageConnection(cfg, backupCfg)
	} else if storedSecret && cfg.SecretAccessKey != "" {
		decrypted, err := s.encryptor.Decrypt(cfg.SecretAccessKey)
		if err != nil {
			if strictVideo {
				return nil, errors.New("video storage credentials could not be decrypted")
			}
			// 兼容未加密的旧数据，与备份配置的处理保持一致。
			logger.L().Warn("image_storage secret decrypt failed; treating the stored value as plaintext", zap.Error(err))
		} else {
			cfg.SecretAccessKey = decrypted
		}
	}
	return cfg, nil
}

// backupCredentials 取备份已配置的 S3 凭证（已解密）。
func (s *ImageStorageSettingService) backupCredentials(ctx context.Context) (*BackupS3Config, error) {
	if s.backup == nil {
		return nil, errors.New("backup service is unavailable")
	}
	return s.backup.loadS3Config(ctx)
}

func settingsFromConfig(cfg config.ImageStorageConfig) *ImageStorageSettings {
	return &ImageStorageSettings{
		Enabled:             cfg.Enabled,
		VideoStorageEnabled: cfg.VideoStorageEnabled,
		Bucket:              cfg.Bucket,
		Prefix:              cfg.Prefix,
		PublicBaseURL:       cfg.PublicBaseURL,
		PresignExpiry:       cfg.PresignExpiry,
		MaxDownloadBytes:    cfg.MaxDownloadByte,
		Endpoint:            cfg.Endpoint,
		Region:              cfg.Region,
		AccessKeyID:         cfg.AccessKeyID,
		SecretAccessKey:     cfg.SecretAccessKey,
		ForcePathStyle:      cfg.ForcePathStyle,
	}
}

func normalizeImageStorageSettings(in *ImageStorageSettings) {
	in.Bucket = strings.TrimSpace(in.Bucket)
	in.Endpoint = strings.TrimSpace(in.Endpoint)
	in.Region = strings.TrimSpace(in.Region)
	in.AccessKeyID = strings.TrimSpace(in.AccessKeyID)
	in.SecretAccessKey = strings.TrimSpace(in.SecretAccessKey)
	in.PublicBaseURL = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(in.PublicBaseURL), "/"))

	in.Prefix = strings.TrimSpace(in.Prefix)
	if in.Prefix == "" {
		in.Prefix = "images/"
	}
	if !strings.HasSuffix(in.Prefix, "/") {
		in.Prefix += "/"
	}
	if in.Region == "" {
		in.Region = "auto"
	}
	if in.PresignExpiry <= 0 {
		in.PresignExpiry = 24
	}
	if in.MaxDownloadBytes <= 0 {
		in.MaxDownloadBytes = defaultImageMaxDownloadBytes
	}
}

// loadStrict falls back to deployment config only for a missing row.
func (s *ImageStorageSettingService) loadStrict(ctx context.Context) (*imageStorageRecord, error) {
	if s.settingRepo == nil {
		return nil, errors.New("image storage settings repository is unavailable")
	}
	raw, err := s.settingRepo.GetValue(ctx, settingKeyImageStorageConfig)
	if errors.Is(err, ErrSettingNotFound) {
		return nil, nil //nolint:nilnil // explicitly absent record
	}
	if err != nil {
		return nil, errors.New("image storage settings could not be read")
	}
	return readImageStorageRecord(&Setting{Value: raw})
}

// inheritImageStorageSecret returns whether the caller must preserve/decrypt
// the original database bytes, rather than encrypt plaintext. Omitted secrets
// on a first save may reuse the YAML secret only for the same target/account.
func (s *ImageStorageSettingService) inheritImageStorageSecret(old *imageStorageRecord, in *ImageStorageSettings) (bool, error) {
	if in.SecretAccessKey != "" {
		return false, nil
	}
	if old != nil && !old.S3FromDeployment {
		in.SecretAccessKey = old.SecretAccessKey
		return true, nil
	}
	fallback := settingsFromConfig(s.fallback)
	secret := fallback.SecretAccessKey
	normalizeImageStorageSettings(fallback)
	if secret == "" {
		return false, nil
	}
	if normalizeVideoStorageEndpoint(fallback.Endpoint) != normalizeVideoStorageEndpoint(in.Endpoint) || fallback.Region != in.Region ||
		fallback.Bucket != in.Bucket || fallback.AccessKeyID != in.AccessKeyID {
		return false, infraerrors.BadRequest("IMAGE_STORAGE_SECRET_REQUIRED", "Enter the storage secret when changing the initial storage target or access key.")
	}
	in.SecretAccessKey = secret
	return false, nil
}

// VideoStorageSnapshot is a pure in-memory read, deliberately not a resolver.
func (s *ImageStorageSettingService) VideoStorageSnapshot() *VideoStorageSnapshot {
	if s == nil {
		return nil
	}
	return s.videoSnapshot.Load()
}

// VideoStorageWake notifies the serial storage worker of a configuration
// change without introducing a polling request or an unbounded queue.
func (s *ImageStorageSettingService) VideoStorageWake() <-chan struct{} {
	if s == nil {
		return nil
	}
	return s.videoWake
}

func (s *ImageStorageSettingService) invalidateVideoStorage() {
	s.invalidateVideoStorageCache(false)
}

func (s *ImageStorageSettingService) invalidateVideoStorageForBackup() {
	s.invalidateVideoStorageCache(true)
}

func (s *ImageStorageSettingService) invalidateVideoStorageCache(backupOnly bool) {
	s.videoMu.Lock()
	if backupOnly && s.videoSnapshot.Load() != nil && !s.videoUsesBackup {
		// Independent storage credentials are unaffected by a backup update.
		s.videoMu.Unlock()
		return
	}
	s.videoGeneration++
	s.videoSnapshot.Store(nil)
	s.videoMu.Unlock()
	select {
	case s.videoWake <- struct{}{}:
	default:
	}
}

// LoadVideoStorage lazily resolves only the video configuration. Successful
// disabled/incomplete configurations are also cached until invalidation;
// failures are retried by the serial worker rather than financial requests.
func (s *ImageStorageSettingService) LoadVideoStorage(ctx context.Context) (*VideoStorageSnapshot, error) {
	return s.loadVideoStorage(ctx, false)
}

// An optional settlement binding must never wait behind another storage load.
func (s *ImageStorageSettingService) loadVideoStorage(ctx context.Context, optional bool) (*VideoStorageSnapshot, error) {
	if s == nil {
		return nil, errors.New("video storage settings are unavailable")
	}
	if s.sharedWorkers {
		// Serialize local publication while every actual supervised admission
		// reads the authoritative configuration. Client construction is still
		// reused when the effective configuration is identical.
		if optional {
			if !s.videoLoadMu.TryLock() {
				return nil, errors.New("video storage loading is busy")
			}
		} else {
			s.videoLoadMu.Lock()
		}
		defer s.videoLoadMu.Unlock()
	} else if loaded := s.VideoStorageSnapshot(); loaded != nil {
		return loaded, nil
	}
	if optional {
		if !s.videoMu.TryLock() {
			return nil, errors.New("video storage settings are busy")
		}
	} else {
		s.videoMu.Lock()
	}
	generation := s.videoGeneration
	cachedCfg, cachedClient := s.videoClientCfg, s.videoClient
	record, pending := s.videoWritePrior, s.videoWritePending
	s.videoMu.Unlock()

	if !pending || s.sharedWorkers {
		var err error
		record, err = s.loadStrict(ctx)
		if err != nil {
			return nil, err
		}
	}
	settings := s.settingsValues(record)
	resolved, err := s.imageStorageConfig(ctx, &settings, record != nil && !record.S3FromDeployment, true)
	if err != nil {
		return nil, err
	}
	cfg := *resolved
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	normalizeVideoStorageTarget(&cfg)
	prefix := normalizeVideoStoragePrefix(cfg.Prefix)
	snapshot := &VideoStorageSnapshot{Prefix: prefix}
	if cfg.IsConfigured() {
		if !utf8.ValidString(cfg.Endpoint) || !utf8.ValidString(cfg.Region) || !utf8.ValidString(cfg.Bucket) {
			return nil, errors.New("video storage target is invalid")
		}
		if cfg.Endpoint != "" {
			endpoint, err := url.Parse(cfg.Endpoint)
			if err != nil || (endpoint.Scheme != "https" && endpoint.Scheme != "http") || endpoint.Host == "" || endpoint.User != nil || endpoint.Fragment != "" || endpoint.RawQuery != "" {
				return nil, errors.New("video storage endpoint is invalid")
			}
		}
		targetBytes, err := json.Marshal([3]string{cfg.Endpoint, cfg.Region, cfg.Bucket})
		if err != nil {
			return nil, errors.New("video storage target is invalid")
		}
		target := sha256.Sum256(targetBytes)
		snapshot.Target = hex.EncodeToString(target[:])
		if cachedCfg != nil && *cachedCfg == cfg && cachedClient != nil {
			snapshot.Store = cachedClient
		} else {
			if s.factory == nil {
				return nil, errors.New("video storage factory is unavailable")
			}
			storage, err := s.factory(ctx, &cfg)
			if err != nil {
				return nil, errors.New("video storage client could not be created")
			}
			video, ok := storage.(VideoStorage)
			if !ok {
				return nil, errors.New("shared storage does not support video")
			}
			snapshot.Store = video
		}
		const suffix = "videos/0123456789abcdef0123456789abcdef.mp4"
		snapshot.Enabled = cfg.VideoStorageEnabled && utf8.ValidString(prefix) && len(prefix)+len(suffix) <= 1024
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if optional {
		if !s.videoMu.TryLock() {
			return nil, errors.New("video storage settings are busy")
		}
	} else {
		s.videoMu.Lock()
	}
	defer s.videoMu.Unlock()
	if generation != s.videoGeneration {
		return nil, errors.New("video storage configuration changed while loading")
	}
	if loaded := s.videoSnapshot.Load(); loaded != nil && !s.sharedWorkers {
		return loaded, nil
	}
	if snapshot.Store != nil {
		s.videoClientCfg = &cfg
		s.videoClient = snapshot.Store
	} else {
		s.videoClientCfg = nil
		s.videoClient = nil
	}
	s.videoUsesBackup = settings.ReuseBackupS3
	s.videoSnapshot.Store(snapshot)
	return snapshot, nil
}

func (s *ImageStorageSettingService) videoStorageForAdmission(ctx context.Context) *VideoStorageSnapshot {
	if s == nil || !s.sharedWorkers {
		return s.VideoStorageSnapshot()
	}
	loadCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	snapshot, err := s.LoadVideoStorage(loadCtx)
	if err != nil {
		return nil
	}
	return snapshot
}

func normalizeVideoStorageTarget(cfg *config.ImageStorageConfig) {
	cfg.Endpoint = normalizeVideoStorageEndpoint(cfg.Endpoint)
	cfg.Region = strings.TrimSpace(cfg.Region)
	if cfg.Region == "" {
		cfg.Region = "auto"
	}
	cfg.Bucket = strings.TrimSpace(cfg.Bucket)
}

func normalizeVideoStorageEndpoint(value string) string {
	value = strings.TrimRight(strings.TrimSpace(value), "/")
	if value == "" {
		return ""
	}
	parsed, err := url.Parse(value)
	if err == nil && parsed.Host != "" {
		parsed.Host = strings.ToLower(parsed.Host)
		parsed.Scheme = strings.ToLower(parsed.Scheme)
		return parsed.String()
	}
	return value
}

// Share the previously constructed client when all effective settings match.
// The legacy image reinitialization path otherwise remains unchanged.
func (s *ImageStorageSettingService) currentVideoImageClient(cfg *config.ImageStorageConfig) ImageStorage {
	s.videoMu.Lock()
	defer s.videoMu.Unlock()
	if s.videoSnapshot.Load() == nil || s.videoClientCfg == nil || *s.videoClientCfg != *cfg {
		return nil
	}
	image, _ := s.videoClient.(ImageStorage)
	return image
}

func (s *ImageStorageSettingService) rememberImageClientForVideo(cfg *config.ImageStorageConfig, image ImageStorage) {
	video, ok := image.(VideoStorage)
	if !ok {
		return
	}
	s.videoMu.Lock()
	defer s.videoMu.Unlock()
	if s.videoSnapshot.Load() == nil && s.videoClient == nil {
		copyCfg := *cfg
		s.videoClientCfg = &copyCfg
		s.videoClient = video
	}
}
