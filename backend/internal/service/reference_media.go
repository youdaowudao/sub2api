package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	ReferenceMediaSettingKey           = "reference_media_config"
	ReferenceMediaMaxItems             = 20
	ReferenceMediaMaxSafeInteger int64 = 9007199254740991
	referenceMediaPutTTL               = 15 * time.Minute
	referenceMediaReadTTL              = 24 * time.Hour
	referenceMediaReadReserve          = 8 * time.Hour
	referenceMediaDBTimeout            = 2 * time.Second
)

type ReferenceMediaConfig struct {
	Revision        int64  `json:"revision"`
	Enabled         bool   `json:"enabled"`
	Endpoint        string `json:"endpoint"`
	Region          string `json:"region"`
	Bucket          string `json:"bucket"`
	Prefix          string `json:"prefix"`
	AccessKeyID     string `json:"access_key_id"`
	SecretAccessKey string `json:"secret_access_key,omitempty"` // Encrypted in the settings record.
	ForcePathStyle  bool   `json:"force_path_style"`
	MaxVideoBytes   int64  `json:"max_video_bytes"`
	MaxAudioBytes   int64  `json:"max_audio_bytes"`
	MaxBatchBytes   int64  `json:"max_batch_bytes"`
	MaxUserBytes    int64  `json:"max_user_bytes"`
	MaxSiteBytes    int64  `json:"max_site_bytes"`
	MaxUserItems    int64  `json:"max_user_items"`
	MaxSiteItems    int64  `json:"max_site_items"`
}

func DefaultReferenceMediaConfig() ReferenceMediaConfig {
	return ReferenceMediaConfig{
		Region: "auto", Prefix: "reference-media", ForcePathStyle: true,
		MaxVideoBytes: 220_000_000, MaxAudioBytes: 60_000_000, MaxBatchBytes: 3_000_000_000,
		MaxUserBytes: 4_000_000_000, MaxSiteBytes: 8_000_000_000, MaxUserItems: 60, MaxSiteItems: 1000,
	}
}

func DecodeReferenceMediaConfig(raw string) (ReferenceMediaConfig, error) {
	cfg := DefaultReferenceMediaConfig()
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
			return cfg, errors.New("invalid reference media configuration")
		}
	}
	return cfg, nil
}

func (c ReferenceMediaConfig) TargetFingerprint() string {
	// Includes the credential identity, not the secret itself. Credential
	// rotation is separately prohibited while any reservation is live.
	raw, _ := json.Marshal([]any{c.Endpoint, c.Region, c.Bucket, c.Prefix, c.AccessKeyID, c.ForcePathStyle})
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}
func (c *ReferenceMediaConfig) Normalize() {
	c.Endpoint = strings.TrimRight(strings.TrimSpace(c.Endpoint), "/")
	c.Region = strings.TrimSpace(c.Region)
	if c.Region == "" {
		c.Region = "auto"
	}
	c.Bucket = strings.TrimSpace(c.Bucket)
	c.Prefix = strings.Trim(strings.TrimSpace(c.Prefix), "/")
	c.AccessKeyID = strings.TrimSpace(c.AccessKeyID)
	// R2 S3 endpoints use ordinary DNS names; normalize case once.
	if u, err := url.Parse(c.Endpoint); err == nil && u.Host != "" {
		u.Scheme, u.Host = strings.ToLower(u.Scheme), strings.ToLower(u.Host)
		c.Endpoint = u.String()
	}
}
func (c ReferenceMediaConfig) limitsValid() bool {
	for _, n := range []int64{c.MaxVideoBytes, c.MaxAudioBytes, c.MaxBatchBytes, c.MaxUserBytes, c.MaxSiteBytes, c.MaxUserItems, c.MaxSiteItems} {
		if n <= 0 || n > ReferenceMediaMaxSafeInteger {
			return false
		}
	}
	return true
}

func (c ReferenceMediaConfig) storageValid() bool {
	u, err := url.Parse(c.Endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" || u.Port() != "" || u.Opaque != "" {
		return false
	}
	// Only the currently supported Cloudflare R2 target, not arbitrary
	// user-supplied hosts or a new media-proxy service.
	const suffix = ".r2.cloudflarestorage.com"
	host := u.Hostname()
	if !strings.HasSuffix(host, suffix) || len(host) <= len(suffix) {
		return false
	}
	if c.Bucket == "" || c.Prefix == "" || c.AccessKeyID == "" || c.SecretAccessKey == "" {
		return false
	}
	if !referenceMediaSafePath(c.Bucket, false) || !referenceMediaSafePath(c.Prefix, true) {
		return false
	}
	return true
}

func referenceMediaSafePath(s string, slashes bool) bool {
	if len(s) > 256 {
		return false
	}
	for _, p := range strings.Split(s, "/") {
		if p == "" || p == "." || p == ".." {
			return false
		}
		for _, r := range p {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
				continue
			}
			return false
		}
	}
	return slashes || !strings.Contains(s, "/")
}

type ReferenceMediaFile struct {
	SizeBytes   int64  `json:"size_bytes"`
	ContentType string `json:"content_type"`
}
type ReferenceMediaCreate struct {
	ClientBatchID string               `json:"client_batch_id"`
	Files         []ReferenceMediaFile `json:"files"`
}
type ReferenceMediaComplete struct {
	UploadIDs      []string `json:"upload_ids"`
	RenewUploadIDs []string `json:"renew_upload_ids"`
}
type ReferenceMediaOwner struct {
	UserID, KeyID, GroupID int64
}
type ReferenceMediaItem struct {
	UploadID  string `json:"upload_id"`
	ObjectKey string `json:"object_key"`
	ReferenceMediaFile
	PutExpiresAt time.Time  `json:"put_expires_at"`
	ConfirmedAt  *time.Time `json:"confirmed_at,omitempty"`
	ActualSize   *int64     `json:"actual_size,omitempty"`
	Rejected     string     `json:"rejected,omitempty"`
}
type ReferenceMediaBatch struct {
	ID                string               `json:"id"`
	UserID            int64                `json:"user_id"`
	KeyID             int64                `json:"api_key_id"`
	GroupID           int64                `json:"group_id"`
	ClientBatchID     string               `json:"client_batch_id"`
	FilesDigest       string               `json:"files_digest"`
	Items             []ReferenceMediaItem `json:"items"`
	TotalBytes        int64                `json:"total_bytes"`
	ItemCount         int                  `json:"item_count"`
	TargetFingerprint string               `json:"target_fingerprint"`
	CreatedAt         time.Time            `json:"created_at"`
	UploadBefore      time.Time            `json:"upload_before"`
	ReadUntil         time.Time            `json:"read_until"`
	CleanedAt         *time.Time           `json:"cleaned_at"`
	CleanupDueAt      time.Time            `json:"cleanup_due_at"`
	CleanupError      string               `json:"cleanup_error"`
}
type ReferenceMediaUsage struct {
	SiteBytes      int64 `json:"site_bytes"`
	SiteItems      int64 `json:"site_items"`
	UserBytes      int64 `json:"-"`
	UserItems      int64 `json:"-"`
	BlockedUser    bool  `json:"-"`
	ActiveBatches  int64 `json:"active_batches"`
	ConfirmedBytes int64 `json:"confirmed_bytes"`
	ConfirmedItems int64 `json:"confirmed_items"`
	AnomalyBatches int64 `json:"anomaly_batches"`
}
type ReferenceMediaAdminView struct {
	Config           ReferenceMediaConfig `json:"config"`
	SecretConfigured bool                 `json:"secret_configured"`
	Usage            ReferenceMediaUsage  `json:"usage"`
}
type ReferenceMediaLease struct {
	Batch   *ReferenceMediaBatch
	Success bool
}
type ReferenceMediaRepository interface {
	Reserve(context.Context, ReferenceMediaOwner, string, func(ReferenceMediaConfig, *ReferenceMediaBatch, ReferenceMediaUsage, time.Time) (*ReferenceMediaBatch, error)) (*ReferenceMediaBatch, ReferenceMediaConfig, error)
	ReadBatch(context.Context, ReferenceMediaOwner, string) (*ReferenceMediaBatch, ReferenceMediaConfig, time.Time, error)
	Merge(context.Context, ReferenceMediaOwner, string, bool, func(*ReferenceMediaBatch, ReferenceMediaConfig, time.Time) (bool, error)) (*ReferenceMediaBatch, ReferenceMediaConfig, time.Time, error)
	AdminRead(context.Context) (ReferenceMediaConfig, ReferenceMediaUsage, error)
	ReadConfig(context.Context) (ReferenceMediaConfig, error)
	SaveConfig(context.Context, func(ReferenceMediaConfig, bool) (ReferenceMediaConfig, error)) (ReferenceMediaConfig, error)
	ClaimDue(context.Context) ([]*ReferenceMediaBatch, ReferenceMediaConfig, error)
	FinishCleanup(context.Context, []ReferenceMediaLease) error
	PurgeHistory(context.Context) error
}

var ErrReferenceMediaNotFound = errors.New("reference media batch not found")
var ErrReferenceMediaBusy = errors.New("reference media admission busy")

type ReferenceMediaPut struct {
	Method    string            `json:"method"`
	URL       string            `json:"url"`
	Headers   map[string]string `json:"headers"`
	ExpiresAt time.Time         `json:"expires_at"`
}
type ReferenceMediaObject struct {
	Size        int64
	ContentType string
}
type ReferenceMediaStore interface {
	PresignPut(context.Context, ReferenceMediaItem, time.Duration) (*ReferenceMediaPut, error)
	PresignGet(context.Context, string, time.Duration) (string, error)
	Head(context.Context, string) (ReferenceMediaObject, bool, error)
	Delete(context.Context, []string) (map[string]bool, error)
	HeadBucket(context.Context) error
}
type ReferenceMediaStoreFactory func(context.Context, ReferenceMediaConfig) (ReferenceMediaStore, error)
type ReferenceMediaFault struct {
	Status    int
	Code      string `json:"code"`
	Message   string `json:"message"`
	Stage     string `json:"stage"`
	Retryable bool   `json:"retryable"`
}

func (e *ReferenceMediaFault) Error() string { return e.Message }
func mediaFault(status int, code, stage, message string, retry bool) *ReferenceMediaFault {
	return &ReferenceMediaFault{Status: status, Code: code, Message: message, Stage: stage, Retryable: retry}
}
func ReferenceMediaFailure(err error, stage string) *ReferenceMediaFault {
	var known *ReferenceMediaFault
	if errors.As(err, &known) {
		return known
	}
	if errors.Is(err, ErrReferenceMediaNotFound) {
		return mediaFault(404, "upload_not_found", stage, "未找到该上传批次。请检查原上传编号。", false)
	}
	if errors.Is(err, ErrReferenceMediaBusy) {
		return mediaFault(503, "storage_unavailable", stage, "素材申请或设置正在处理，请稍后按原操作重试。", true)
	}
	if stage == "settings" {
		return mediaFault(503, "storage_unavailable", stage, "素材存储暂时不可用，请核对连接或重新读取素材设置。", true)
	}
	return mediaFault(503, "storage_unavailable", stage, "素材服务暂时不可用，请按原编号恢复。", true)
}

type ReferenceMediaFileResult struct {
	UploadID string             `json:"upload_id"`
	Index    int                `json:"index"`
	State    string             `json:"state"`
	Put      *ReferenceMediaPut `json:"put,omitempty"`
	GetURL   string             `json:"get_url,omitempty"`
	Reason   string             `json:"reason,omitempty"`
}
type ReferenceMediaResult struct {
	BatchID      string                     `json:"batch_id"`
	State        string                     `json:"state"`
	UploadBefore time.Time                  `json:"upload_before"`
	ReadUntil    time.Time                  `json:"read_until"`
	Files        []ReferenceMediaFileResult `json:"files"`
}
type ReferenceMediaService struct {
	repo         ReferenceMediaRepository
	encryptor    SecretEncryptor
	backup       *BackupService
	factory      ReferenceMediaStoreFactory
	mu           sync.Mutex
	cachedConfig ReferenceMediaConfig
	cachedStore  ReferenceMediaStore
	workerMu     sync.Mutex
	cancel       context.CancelFunc
	done         chan struct{}
}

func NewReferenceMediaService(repo ReferenceMediaRepository, encryptor SecretEncryptor, backup *BackupService, factory ReferenceMediaStoreFactory) *ReferenceMediaService {
	return &ReferenceMediaService{repo: repo, encryptor: encryptor, backup: backup, factory: factory}
}
func (s *ReferenceMediaService) encryptionAvailable() bool {
	return s.encryptor != nil && s.backup.EncryptionKeyConfigured()
}
func (s *ReferenceMediaService) decryptConfig(cfg ReferenceMediaConfig) (ReferenceMediaConfig, error) {
	if !cfg.storageValid() || !s.encryptionAvailable() {
		return cfg, errors.New("reference media storage not configured")
	}
	secret, err := s.encryptor.Decrypt(cfg.SecretAccessKey)
	if err != nil || secret == "" {
		return cfg, errors.New("reference media storage secret unavailable")
	}
	cfg.SecretAccessKey = secret
	return cfg, nil
}
func (s *ReferenceMediaService) store(ctx context.Context, cfg ReferenceMediaConfig) (ReferenceMediaStore, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cachedStore != nil && s.cachedConfig == cfg {
		return s.cachedStore, nil
	}
	decrypted, err := s.decryptConfig(cfg)
	if err != nil || s.factory == nil {
		return nil, errors.New("reference media storage unavailable")
	}
	store, err := s.factory(ctx, decrypted)
	if err != nil {
		return nil, errors.New("reference media storage unavailable")
	}
	s.cachedConfig, s.cachedStore = cfg, store
	return store, nil
}

func normalizeReferenceMediaCreate(in *ReferenceMediaCreate) (string, int64, error) {
	if len(in.ClientBatchID) < 1 || len(in.ClientBatchID) > 64 || strings.TrimSpace(in.ClientBatchID) == "" || strings.ContainsRune(in.ClientBatchID, 0) || len(in.Files) < 1 || len(in.Files) > ReferenceMediaMaxItems {
		if len(in.Files) > ReferenceMediaMaxItems {
			return "", 0, mediaFault(413, "media_limit", "create", "每批最多20份素材。", false)
		}
		return "", 0, mediaFault(400, "invalid_metadata", "create", "请提供有效批次编号和文件清单。", false)
	}
	var total int64
	for i := range in.Files {
		f := &in.Files[i]
		f.ContentType = strings.ToLower(strings.TrimSpace(f.ContentType))
		switch f.ContentType {
		case "video/mp4", "video/webm", "video/quicktime", "audio/mpeg", "audio/wav", "audio/mp4":
		default:
			return "", 0, mediaFault(400, "invalid_metadata", "create", fmt.Sprintf("第%d份素材的类型不受支持。", i+1), false)
		}
		if f.SizeBytes <= 0 || f.SizeBytes > ReferenceMediaMaxSafeInteger || total > ReferenceMediaMaxSafeInteger-f.SizeBytes {
			return "", 0, mediaFault(400, "invalid_metadata", "create", fmt.Sprintf("第%d份素材大小无效或合计超出整数范围。", i+1), false)
		}
		total += f.SizeBytes
	}
	raw, _ := json.Marshal(in.Files)
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:]), total, nil
}
func validateReferenceMediaQuota(cfg ReferenceMediaConfig, files []ReferenceMediaFile, total int64, usage ReferenceMediaUsage) error {
	if !cfg.limitsValid() {
		return errors.New("invalid reference media limits")
	}
	for i, f := range files {
		limit := cfg.MaxVideoBytes
		if strings.HasPrefix(f.ContentType, "audio/") {
			limit = cfg.MaxAudioBytes
		}
		if f.SizeBytes > limit {
			return mediaFault(413, "media_limit", "create", fmt.Sprintf("第%d份%s素材声明%d B，超过单件上限%d B。", i+1, f.ContentType, f.SizeBytes, limit), false)
		}
	}
	if total > cfg.MaxBatchBytes {
		return mediaFault(413, "media_limit", "create", fmt.Sprintf("本批声明%d B，超过累计上限%d B。", total, cfg.MaxBatchBytes), false)
	}
	if usage.BlockedUser {
		return mediaFault(429, "capacity_full", "create", "您的异常素材尚待清理，暂不能申请新上传。", false)
	}
	if usage.UserBytes > cfg.MaxUserBytes-total || usage.UserItems > cfg.MaxUserItems-int64(len(files)) {
		return mediaFault(429, "capacity_full", "create", "您的未清理素材容量或数量已达上限，请等待清理后再试。", false)
	}
	if usage.SiteBytes > cfg.MaxSiteBytes-total || usage.SiteItems > cfg.MaxSiteItems-int64(len(files)) {
		return mediaFault(429, "capacity_full", "create", "全站素材容量或数量已达上限，请稍后再试。", false)
	}
	return nil
}
func batchState(b *ReferenceMediaBatch) string {
	all := true
	for _, it := range b.Items {
		if it.Rejected != "" {
			return "rejected"
		}
		if it.ConfirmedAt == nil {
			all = false
		}
	}
	if all {
		return "ready"
	}
	return "pending"
}
func batchResult(b *ReferenceMediaBatch) *ReferenceMediaResult {
	if b == nil {
		return nil
	}
	r := &ReferenceMediaResult{BatchID: b.ID, State: batchState(b), UploadBefore: b.UploadBefore, ReadUntil: b.ReadUntil, Files: make([]ReferenceMediaFileResult, len(b.Items))}
	for i, it := range b.Items {
		f := ReferenceMediaFileResult{UploadID: it.UploadID, Index: i + 1, State: "pending"}
		if it.Rejected != "" {
			f.State = "rejected"
			f.Reason = it.Rejected
		} else if it.ConfirmedAt != nil {
			f.State = "confirmed"
		}
		r.Files[i] = f
	}
	return r
}
func referenceMediaTerminal(b *ReferenceMediaBatch, now time.Time, stage string) error {
	if batchState(b) == "rejected" {
		return mediaFault(409, "object_mismatch", stage, "该批次存在元数据不符的素材，不能继续使用。", false)
	}
	if b.CleanedAt != nil || !now.Before(b.UploadBefore) {
		return mediaFault(410, "upload_expired", stage, "该批次上传或确认期限已结束。", false)
	}
	return nil
}
func minMediaTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
func (s *ReferenceMediaService) Create(ctx context.Context, owner ReferenceMediaOwner, in ReferenceMediaCreate) (*ReferenceMediaResult, error) {
	digest, total, err := normalizeReferenceMediaCreate(&in)
	if err != nil {
		return nil, err
	}
	dbctx, cancel := context.WithTimeout(ctx, referenceMediaDBTimeout)
	var dbNow time.Time
	b, cfg, err := s.repo.Reserve(dbctx, owner, in.ClientBatchID, func(cfg ReferenceMediaConfig, existing *ReferenceMediaBatch, usage ReferenceMediaUsage, now time.Time) (*ReferenceMediaBatch, error) {
		dbNow = now
		if existing != nil {
			if existing.FilesDigest != digest {
				return nil, mediaFault(409, "batch_conflict", "create", "相同批次编号的文件清单已改变。", false)
			}
			return existing, nil
		}
		if !cfg.Enabled {
			return nil, mediaFault(503, "storage_unavailable", "create", "素材上传暂未开放。", false)
		}
		if _, e := s.decryptConfig(cfg); e != nil {
			return nil, e
		}
		if e := validateReferenceMediaQuota(cfg, in.Files, total, usage); e != nil {
			return nil, e
		}
		b := &ReferenceMediaBatch{ID: uuid.NewString(), UserID: owner.UserID, KeyID: owner.KeyID, GroupID: owner.GroupID, ClientBatchID: in.ClientBatchID, FilesDigest: digest, TotalBytes: total, ItemCount: len(in.Files), TargetFingerprint: cfg.TargetFingerprint(), CreatedAt: now, ReadUntil: now.Add(referenceMediaReadTTL), UploadBefore: now.Add(referenceMediaReadTTL - referenceMediaReadReserve)}
		b.CleanupDueAt = b.ReadUntil
		for _, f := range in.Files {
			id := uuid.NewString()
			b.Items = append(b.Items, ReferenceMediaItem{UploadID: id, ObjectKey: cfg.Prefix + "/" + id, ReferenceMediaFile: f, PutExpiresAt: minMediaTime(now.Add(referenceMediaPutTTL), b.UploadBefore)})
		}
		return b, nil
	})
	cancel()
	if err != nil {
		return nil, err
	}
	r := batchResult(b)
	if err = referenceMediaTerminal(b, dbNow, "create"); err != nil {
		return r, err
	}
	if !cfg.Enabled || r.State == "ready" {
		return r, nil
	}
	if b.TargetFingerprint != cfg.TargetFingerprint() {
		return r, errors.New("reference media target unavailable")
	}
	store, err := s.store(ctx, cfg)
	if err != nil {
		return r, err
	}
	return s.signPuts(ctx, store, b, r, nil)
}
func (s *ReferenceMediaService) signPuts(ctx context.Context, store ReferenceMediaStore, b *ReferenceMediaBatch, r *ReferenceMediaResult, eligible map[string]bool) (*ReferenceMediaResult, error) {
	for i, it := range b.Items {
		if it.ConfirmedAt != nil || (eligible != nil && !eligible[it.UploadID]) {
			continue
		}
		ttl := time.Until(it.PutExpiresAt)
		if ttl < time.Second {
			continue
		}
		put, err := store.PresignPut(ctx, it, ttl)
		if err != nil {
			for j := range r.Files {
				r.Files[j].Put = nil
			}
			return r, errors.New("reference media upload signing unavailable")
		}
		put.ExpiresAt = it.PutExpiresAt
		r.Files[i].Put = put
	}
	return r, nil
}

type referenceMediaHeadResult struct {
	object ReferenceMediaObject
	found  bool
	err    error
}

func selectReferenceMediaItems(b *ReferenceMediaBatch, in ReferenceMediaComplete) (map[string]bool, map[string]bool, error) {
	all := make(map[string]bool, len(b.Items))
	for _, it := range b.Items {
		all[it.UploadID] = true
	}
	sel := map[string]bool{}
	if in.UploadIDs == nil {
		sel = all
	} else {
		for _, id := range in.UploadIDs {
			if !all[id] || sel[id] {
				return nil, nil, mediaFault(http.StatusBadRequest, "invalid_metadata", "complete", "上传编号不属于本批次或重复。", false)
			}
			sel[id] = true
		}
	}
	renew := map[string]bool{}
	for _, id := range in.RenewUploadIDs {
		if !sel[id] || renew[id] {
			return nil, nil, mediaFault(http.StatusBadRequest, "invalid_metadata", "complete", "续领编号必须属于本次核对集合，且不得重复。", false)
		}
		renew[id] = true
	}
	return sel, renew, nil
}
func (s *ReferenceMediaService) Complete(ctx context.Context, owner ReferenceMediaOwner, id string, in ReferenceMediaComplete) (*ReferenceMediaResult, error) {
	dbctx, cancel := context.WithTimeout(ctx, referenceMediaDBTimeout)
	b, cfg, now, err := s.repo.ReadBatch(dbctx, owner, id)
	cancel()
	if err != nil {
		return nil, err
	}
	r := batchResult(b)
	if err = referenceMediaTerminal(b, now, "complete"); err != nil {
		return r, err
	}
	if b.TargetFingerprint != cfg.TargetFingerprint() {
		return r, errors.New("reference media target unavailable")
	}
	selected, renew, err := selectReferenceMediaItems(b, in)
	if err != nil {
		return r, err
	}
	store, err := s.store(ctx, cfg)
	if err != nil {
		return r, err
	}
	if r.State == "ready" {
		return s.signGets(ctx, store, b, r)
	}
	var pending []ReferenceMediaItem
	for _, it := range b.Items {
		if selected[it.UploadID] && it.ConfirmedAt == nil {
			pending = append(pending, it)
		}
	}
	if len(pending) == 0 {
		return r, nil
	}
	// Only HEAD bounded selected items. The parent deadline includes queueing
	// behind the four in-flight metadata requests.
	headCtx, stop := context.WithTimeout(ctx, 30*time.Second)
	observed := make(map[string]referenceMediaHeadResult, len(pending))
	var headMu sync.Mutex
	jobs := make(chan ReferenceMediaItem, len(pending))
	for _, it := range pending {
		jobs <- it
	}
	close(jobs)
	var wg sync.WaitGroup
	for i := 0; i < min(4, len(pending)); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for it := range jobs {
				itemCtx, cancel := context.WithTimeout(headCtx, 10*time.Second)
				o, found, e := store.Head(itemCtx, it.ObjectKey)
				cancel()
				headMu.Lock()
				observed[it.UploadID] = referenceMediaHeadResult{o, found, e}
				headMu.Unlock()
			}
		}()
	}
	wg.Wait()
	stop()
	missing := map[string]bool{}
	unknown := map[string]bool{}
	dbctx, cancel = context.WithTimeout(ctx, referenceMediaDBTimeout)
	b, cfg, now, err = s.repo.Merge(dbctx, owner, id, len(renew) > 0, func(current *ReferenceMediaBatch, latest ReferenceMediaConfig, t time.Time) (bool, error) {
		if current.TargetFingerprint != latest.TargetFingerprint() {
			return false, errors.New("reference media target unavailable")
		}
		if e := referenceMediaTerminal(current, t, "complete"); e != nil {
			return false, e
		}
		changed := false
		for i := range current.Items {
			it := &current.Items[i]
			if it.ConfirmedAt != nil || it.Rejected != "" {
				continue
			}
			o, ok := observed[it.UploadID]
			if !ok {
				continue
			}
			if o.err != nil {
				unknown[it.UploadID] = true
				continue
			}
			if !o.found {
				missing[it.UploadID] = true
				continue
			}
			sz := o.object.Size
			it.ActualSize = &sz
			if sz != it.SizeBytes || o.object.ContentType != it.ContentType {
				it.Rejected = "存储对象的实际大小或类型与原声明不符。"
			} else {
				confirmed := t
				it.ConfirmedAt = &confirmed
			}
			changed = true
		}
		if batchState(current) == "rejected" || len(unknown) > 0 || !latest.Enabled {
			return changed, nil
		}
		for i := range current.Items {
			it := &current.Items[i]
			if missing[it.UploadID] && renew[it.UploadID] && !t.Before(it.PutExpiresAt) {
				it.PutExpiresAt = minMediaTime(t.Add(referenceMediaPutTTL), current.UploadBefore)
				changed = true
			}
		}
		return changed, nil
	})
	cancel()
	if err != nil {
		if b != nil {
			return batchResult(b), err
		}
		return r, err
	}
	r = batchResult(b)
	if err = referenceMediaTerminal(b, now, "complete"); err != nil {
		return r, err
	}
	if len(unknown) > 0 {
		for i := range r.Files {
			if unknown[r.Files[i].UploadID] && r.Files[i].State == "pending" {
				r.Files[i].Reason = "暂时无法确认存储对象，请只重试确认。"
				r.Files[i].State = "unknown"
			}
		}
		return r, mediaFault(503, "confirmation_unavailable", "complete", "部分素材确认结果未知，请按原编号重试确认。", true)
	}
	if r.State == "ready" {
		return s.signGets(ctx, store, b, r)
	}
	for i := range r.Files {
		if missing[r.Files[i].UploadID] && r.Files[i].State == "pending" {
			r.Files[i].Reason = "尚未确认存储对象，可能仍在上传。"
		}
	}
	if !cfg.Enabled {
		return r, nil
	}
	return s.signPuts(ctx, store, b, r, missing)
}
func (s *ReferenceMediaService) signGets(ctx context.Context, store ReferenceMediaStore, b *ReferenceMediaBatch, r *ReferenceMediaResult) (*ReferenceMediaResult, error) {
	if batchState(b) != "ready" || !time.Now().Before(b.UploadBefore) {
		return r, mediaFault(410, "upload_expired", "complete", "该批次确认期限已结束。", false)
	}
	for i, it := range b.Items {
		ttl := time.Until(b.ReadUntil)
		if ttl < time.Second {
			return r, mediaFault(410, "upload_expired", "complete", "该批次已过期。", false)
		}
		u, err := store.PresignGet(ctx, it.ObjectKey, ttl)
		if err != nil {
			for j := range r.Files {
				r.Files[j].GetURL = ""
			}
			return r, errors.New("reference media read signing unavailable")
		}
		r.Files[i].GetURL = u
	}
	return r, nil
}

func (s *ReferenceMediaService) AdminGet(ctx context.Context) (ReferenceMediaAdminView, error) {
	cfg, usage, err := s.repo.AdminRead(ctx)
	secret := cfg.SecretAccessKey != ""
	cfg.SecretAccessKey = ""
	return ReferenceMediaAdminView{Config: cfg, SecretConfigured: secret, Usage: usage}, err
}
func (s *ReferenceMediaService) AdminSave(ctx context.Context, in ReferenceMediaConfig) (ReferenceMediaAdminView, error) {
	in.Normalize()
	if !in.limitsValid() {
		return ReferenceMediaAdminView{}, mediaFault(400, "invalid_metadata", "settings", "容量和数量必须是有效的正整数。", false)
	}
	dbctx, cancel := context.WithTimeout(ctx, referenceMediaDBTimeout)
	defer cancel()
	cfg, err := s.repo.SaveConfig(dbctx, func(old ReferenceMediaConfig, active bool) (ReferenceMediaConfig, error) {
		if in.Revision != old.Revision || old.Revision < 0 || old.Revision >= ReferenceMediaMaxSafeInteger {
			return in, mediaFault(409, "batch_conflict", "settings", "素材设置已改变，请重新读取后再保存。", false)
		}
		in.Revision = old.Revision + 1
		if in.SecretAccessKey == "" && in.TargetFingerprint() == old.TargetFingerprint() {
			in.SecretAccessKey = old.SecretAccessKey
		} else if in.SecretAccessKey != "" {
			if !s.encryptionAvailable() {
				return in, mediaFault(400, "invalid_metadata", "settings", "尚未配置固定的密钥加密保护，不能保存存储凭据。", false)
			}
			secret, e := s.encryptor.Encrypt(in.SecretAccessKey)
			if e != nil {
				return in, errors.New("reference media secret encryption unavailable")
			}
			in.SecretAccessKey = secret
		}
		if active && (old.TargetFingerprint() != in.TargetFingerprint() || old.SecretAccessKey != in.SecretAccessKey) {
			return in, mediaFault(409, "batch_conflict", "settings", "请先停用新上传并等待已有素材全部清理，再更换存储目标或凭据。", false)
		}
		if (in.Enabled || in.SecretAccessKey != "") && !in.storageValid() {
			return in, mediaFault(400, "invalid_metadata", "settings", "请填写有效的私有R2连接、专用前缀和凭据。", false)
		}
		if in.Enabled {
			if _, e := s.decryptConfig(in); e != nil {
				return in, mediaFault(400, "invalid_metadata", "settings", "存储凭据无法使用，暂不能开启。", false)
			}
		}
		return in, nil
	})
	secret := cfg.SecretAccessKey != ""
	cfg.SecretAccessKey = ""
	return ReferenceMediaAdminView{Config: cfg, SecretConfigured: secret}, err
}
func (s *ReferenceMediaService) AdminTest(ctx context.Context, in ReferenceMediaConfig) error {
	old, err := s.repo.ReadConfig(ctx)
	if err != nil {
		return err
	}
	in.Normalize()
	if in.SecretAccessKey == "" && in.TargetFingerprint() == old.TargetFingerprint() {
		in, err = s.decryptConfig(old)
		if err != nil {
			return mediaFault(400, "invalid_metadata", "settings", "请填写有效存储连接和凭据。", false)
		}
	}
	if !in.storageValid() || s.factory == nil {
		return mediaFault(400, "invalid_metadata", "settings", "请填写有效的私有R2连接和凭据。", false)
	}
	testCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	store, err := s.factory(testCtx, in)
	if err != nil {
		return errors.New("reference media connection unavailable")
	}
	if err = store.HeadBucket(testCtx); err != nil {
		return errors.New("reference media connection unavailable")
	}
	return nil
}

// The worker owns only reference-media reservations. It continues to drain
// existing objects when new grants are disabled.
func ProvideReferenceMediaService(repo ReferenceMediaRepository, encryptor SecretEncryptor, backup *BackupService, factory ReferenceMediaStoreFactory) *ReferenceMediaService {
	s := NewReferenceMediaService(repo, encryptor, backup, factory)
	s.Start()
	return s
}
func (s *ReferenceMediaService) Start() {
	s.workerMu.Lock()
	defer s.workerMu.Unlock()
	if s.done != nil || s.repo == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.done = make(chan struct{})
	go func() {
		defer close(s.done)
		timer := time.NewTicker(time.Minute)
		defer timer.Stop()
		var lastPurge time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				s.cleanupOnce(ctx)
				if time.Since(lastPurge) >= 24*time.Hour {
					c, cancel := context.WithTimeout(ctx, referenceMediaDBTimeout)
					lastPurge = time.Now()
					_ = s.repo.PurgeHistory(c)
					cancel()
				}
			}
		}
	}()
}
func (s *ReferenceMediaService) Stop() {
	if s == nil {
		return
	}
	s.workerMu.Lock()
	cancel, done := s.cancel, s.done
	s.workerMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}
func (s *ReferenceMediaService) cleanupOnce(ctx context.Context) {
	dbctx, cancel := context.WithTimeout(ctx, referenceMediaDBTimeout)
	batches, cfg, err := s.repo.ClaimDue(dbctx)
	cancel()
	if err != nil || len(batches) == 0 {
		return
	}
	results := make([]ReferenceMediaLease, len(batches))
	var keys []string
	eligible := map[string]bool{}
	for i, b := range batches {
		results[i].Batch = b
		if b.TargetFingerprint != cfg.TargetFingerprint() {
			continue
		}
		valid := len(b.Items) > 0
		for _, it := range b.Items {
			if _, e := uuid.Parse(it.UploadID); e != nil || it.ObjectKey != cfg.Prefix+"/"+it.UploadID {
				valid = false
				break
			}
		}
		if valid {
			eligible[b.ID] = true
			for _, it := range b.Items {
				keys = append(keys, it.ObjectKey)
			}
		}
	}
	if len(keys) > 0 {
		netctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		store, e := s.store(netctx, cfg)
		if e == nil {
			deleted, e := store.Delete(netctx, keys)
			if e == nil {
				for i, b := range batches {
					ok := eligible[b.ID]
					for _, it := range b.Items {
						ok = ok && deleted[it.ObjectKey]
					}
					results[i].Success = ok
				}
			}
		}
		cancel()
	}
	dbctx, cancel = context.WithTimeout(ctx, referenceMediaDBTimeout)
	defer cancel()
	_ = s.repo.FinishCleanup(dbctx, results)
}
