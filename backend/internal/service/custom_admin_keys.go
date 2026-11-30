package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"math"
	"net/netip"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var ErrScopedAdminKeyInvalid = infraerrors.Unauthorized("INVALID_ADMIN_KEY", "Invalid admin API key")
var ErrScopedAdminKeyConflict = infraerrors.Conflict("ADMIN_KEY_CONFLICT", "密钥已变化，请刷新后重试")
var ErrScopedAdminKeyNotFound = infraerrors.NotFound("ADMIN_KEY_NOT_FOUND", "Admin key not found")

type ScopedAdminKeyInput struct {
	ClientExpectedUpdatedAt  *time.Time         `json:"expected_updated_at,omitempty"`
	ConfirmFullAccess        bool               `json:"confirm_full_access,omitempty"`
	ConfirmAccountFullAccess bool               `json:"confirm_account_full_access,omitempty"`
	Name                     string             `json:"name"`
	Description              string             `json:"description"`
	Enabled                  bool               `json:"enabled"`
	ExpiresAt                *time.Time         `json:"expires_at"`
	AllowedIPs               []string           `json:"allowed_ips"`
	Policy                   adminaccess.Policy `json:"policy"`
}
type ScopedAdminKey struct {
	ScopedAdminKeyInput
	EnabledUntil              *time.Time `json:"enabled_until"`
	DenialReason              string     `json:"-"`
	PreviousFullAccess        bool       `json:"-"`
	PreviousAccountFullAccess bool       `json:"-"`
	ExpectedUpdatedAt         time.Time  `json:"-"`
	ID                        string     `json:"id"`
	KeyPrefix                 string     `json:"key_prefix"`
	Hash                      string     `json:"-"`
	CreatedBy                 int64      `json:"created_by"`
	CreatedAt                 time.Time  `json:"created_at"`
	UpdatedAt                 time.Time  `json:"updated_at"`
	LastUsedAt                *time.Time `json:"last_used_at"`
	LastUsedIP                string     `json:"last_used_ip"`
	RevokedAt                 *time.Time `json:"revoked_at"`
}
type ScopedAdminKeyRepository interface {
	ListScopedAdminKeys(context.Context) ([]*ScopedAdminKey, error)
	GetScopedAdminKey(context.Context, string) (*ScopedAdminKey, error)
	InsertScopedAdminKey(context.Context, *ScopedAdminKey) error
	UpdateScopedAdminKey(context.Context, *ScopedAdminKey) error
	RotateScopedAdminKeyHash(context.Context, *ScopedAdminKey, string) error
	UpdateScopedAdminKeyStatus(context.Context, *ScopedAdminKey) error
	TouchScopedAdminKey(context.Context, string, string, time.Time, string, time.Time) error
	RevokeScopedAdminKey(context.Context, string, time.Time) error
	DeleteScopedAdminKeyRecord(context.Context, string, time.Time) error
}

func validateScopedAdminKeyInput(in *ScopedAdminKeyInput) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 100 || len(in.Description) > 1000 || len(in.AllowedIPs) > 100 {
		return infraerrors.BadRequest("INVALID_ADMIN_KEY_INPUT", "名称、备注或 IP 列表无效")
	}
	if in.ExpiresAt != nil && !in.ExpiresAt.After(time.Now()) {
		return infraerrors.BadRequest("INVALID_ADMIN_KEY_EXPIRY", "有效期必须在未来")
	}
	for _, ip := range in.AllowedIPs {
		if _, e := netip.ParseAddr(ip); e != nil {
			if _, e = netip.ParsePrefix(ip); e != nil {
				return infraerrors.BadRequest("INVALID_ADMIN_KEY_IP", "IP 或 CIDR 无效")
			}
		}
	}
	if in.AllowedIPs == nil {
		in.AllowedIPs = []string{}
	}
	if err := adminaccess.ValidatePolicy(in.Policy); err != nil {
		return infraerrors.BadRequest("INVALID_ADMIN_KEY_POLICY", "权限策略无效")
	}
	return nil
}
func generateScopedAdminKey(id string) (string, string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	key := "adm_sc_" + id + "_" + hex.EncodeToString(b)
	hash := sha256.Sum256([]byte(key))
	return key, hex.EncodeToString(hash[:]), nil
}
func verifyScopedAdminKey(key, hash string) bool {
	h := sha256.Sum256([]byte(key))
	return subtle.ConstantTimeCompare([]byte(hex.EncodeToString(h[:])), []byte(hash)) == 1
}
func scopedAdminIPAllowed(allowed []string, ip string) bool {
	if len(allowed) == 0 {
		return true
	}
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	for _, s := range allowed {
		if a, e := netip.ParseAddr(s); e == nil && a.Unmap() == addr {
			return true
		}
		if p, e := netip.ParsePrefix(s); e == nil {
			candidate := addr
			if p.Addr().Is4In6() && addr.Is4() {
				// 使用前缀的映射地址表示，保留原始位数和网段边界。
				candidate = netip.AddrFrom16(addr.As16())
			}
			if p.Contains(candidate) {
				return true
			}
		}
	}
	return false
}
func (s *SettingService) scopedAdminKeys() (ScopedAdminKeyRepository, error) {
	if s.scopedAdminKeyRepo == nil {
		return nil, errors.New("管理密钥存储未配置")
	}
	return s.scopedAdminKeyRepo, nil
}
func (s *SettingService) ListScopedAdminKeys(ctx context.Context) ([]*ScopedAdminKey, error) {
	r, e := s.scopedAdminKeys()
	if e != nil {
		return nil, e
	}
	return r.ListScopedAdminKeys(ctx)
}
func (s *SettingService) CreateScopedAdminKey(ctx context.Context, in ScopedAdminKeyInput, creator int64) (string, *ScopedAdminKey, error) {
	if in.Policy.FullAccess && !in.ConfirmFullAccess {
		return "", nil, infraerrors.BadRequest("ADMIN_KEY_FULL_ACCESS_CONFIRMATION_REQUIRED", "开启全权访问需要显式确认")
	}
	if in.Policy.AccountFullAccess && !in.ConfirmAccountFullAccess {
		return "", nil, infraerrors.BadRequest("ADMIN_KEY_ACCOUNT_FULL_ACCESS_CONFIRMATION_REQUIRED", "开启账号管理全权访问需要显式确认")
	}
	in.ConfirmFullAccess = false
	in.ConfirmAccountFullAccess = false
	in.ClientExpectedUpdatedAt = nil
	if e := validateScopedAdminKeyInput(&in); e != nil {
		return "", nil, e
	}
	r, e := s.scopedAdminKeys()
	if e != nil {
		return "", nil, e
	}
	idBytes := make([]byte, 12)
	if _, e = rand.Read(idBytes); e != nil {
		return "", nil, e
	}
	id := hex.EncodeToString(idBytes)
	key, hash, e := generateScopedAdminKey(id)
	if e != nil {
		return "", nil, e
	}
	now := time.Now().UTC()
	item := &ScopedAdminKey{ScopedAdminKeyInput: in, ID: id, Hash: hash, KeyPrefix: "adm_sc_" + id, CreatedBy: creator, CreatedAt: now, UpdatedAt: now}
	if e = r.InsertScopedAdminKey(ctx, item); e != nil {
		return "", nil, e
	}
	return key, item, nil
}
func (s *SettingService) UpdateScopedAdminKey(ctx context.Context, id string, in ScopedAdminKeyInput) (*ScopedAdminKey, error) {
	r, e := s.scopedAdminKeys()
	if e != nil {
		return nil, e
	}
	item, e := r.GetScopedAdminKey(ctx, id)
	if e != nil {
		return nil, e
	}
	if item.RevokedAt != nil {
		return nil, ErrScopedAdminKeyNotFound
	}
	if in.ClientExpectedUpdatedAt != nil && !item.UpdatedAt.Equal(*in.ClientExpectedUpdatedAt) {
		return nil, ErrScopedAdminKeyConflict
	}
	in.ClientExpectedUpdatedAt = nil
	if in.Policy.FullAccess && !item.Policy.FullAccess && !in.ConfirmFullAccess {
		return nil, infraerrors.BadRequest("ADMIN_KEY_FULL_ACCESS_CONFIRMATION_REQUIRED", "开启全权访问需要显式确认")
	}
	if in.Policy.AccountFullAccess && !item.Policy.AccountFullAccess && !in.ConfirmAccountFullAccess {
		return nil, infraerrors.BadRequest("ADMIN_KEY_ACCOUNT_FULL_ACCESS_CONFIRMATION_REQUIRED", "开启账号管理全权访问需要显式确认")
	}
	in.ConfirmFullAccess = false
	in.ConfirmAccountFullAccess = false
	if e := validateScopedAdminKeyInputForUpdate(&in, item.ExpiresAt); e != nil {
		return nil, e
	}
	item.PreviousFullAccess = item.Policy.FullAccess
	item.PreviousAccountFullAccess = item.Policy.AccountFullAccess
	item.ExpectedUpdatedAt = item.UpdatedAt
	item.ScopedAdminKeyInput = in
	item.UpdatedAt = time.Now().UTC()
	if e = r.UpdateScopedAdminKey(ctx, item); e != nil {
		return nil, e
	}
	return item, nil
}

func validateScopedAdminKeyInputForUpdate(in *ScopedAdminKeyInput, existingExpiry *time.Time) error {
	if in.ExpiresAt != nil && !in.ExpiresAt.After(time.Now()) && (existingExpiry == nil || !in.ExpiresAt.Equal(*existingExpiry)) {
		return infraerrors.BadRequest("INVALID_ADMIN_KEY_EXPIRY", "新的有效期必须在未来")
	}
	expiry := in.ExpiresAt
	in.ExpiresAt = nil
	err := validateScopedAdminKeyInput(in)
	in.ExpiresAt = expiry
	return err
}
func (s *SettingService) RotateScopedAdminKey(ctx context.Context, id string) (string, *ScopedAdminKey, error) {
	r, e := s.scopedAdminKeys()
	if e != nil {
		return "", nil, e
	}
	item, e := r.GetScopedAdminKey(ctx, id)
	if e != nil {
		return "", nil, e
	}
	if item.RevokedAt != nil {
		return "", nil, ErrScopedAdminKeyNotFound
	}
	key, hash, e := generateScopedAdminKey(id)
	if e != nil {
		return "", nil, e
	}
	previousHash := item.Hash
	item.Hash = hash
	item.UpdatedAt = time.Now().UTC()
	if e = r.RotateScopedAdminKeyHash(ctx, item, previousHash); e != nil {
		return "", nil, e
	}
	return key, item, nil
}
func (s *SettingService) RevokeScopedAdminKey(ctx context.Context, id string) error {
	r, e := s.scopedAdminKeys()
	if e != nil {
		return e
	}
	return r.RevokeScopedAdminKey(ctx, id, time.Now().UTC())
}

func (s *SettingService) DeleteScopedAdminKeyRecord(ctx context.Context, id string) error {
	r, e := s.scopedAdminKeys()
	if e != nil {
		return e
	}
	return r.DeleteScopedAdminKeyRecord(ctx, id, time.Now().UTC())
}

func (s *SettingService) AuthenticateScopedAdminKey(ctx context.Context, key, ip string) (*ScopedAdminKey, error) {
	parts := strings.Split(key, "_")
	if len(parts) != 4 || parts[0] != "adm" || parts[1] != "sc" || len(parts[2]) != 24 || len(parts[3]) != 64 {
		return nil, ErrScopedAdminKeyInvalid
	}
	r, e := s.scopedAdminKeys()
	if e != nil {
		return nil, e
	}
	item, e := r.GetScopedAdminKey(ctx, parts[2])
	if e != nil {
		return nil, ErrScopedAdminKeyInvalid
	}
	if !verifyScopedAdminKey(key, item.Hash) {
		return nil, ErrScopedAdminKeyInvalid
	}
	now := time.Now().UTC()
	item.DenialReason = ""
	switch {
	case item.RevokedAt != nil:
		item.DenialReason = "revoked"
	case item.ExpiresAt != nil && !item.ExpiresAt.After(now):
		item.DenialReason = "expired"
	case !scopedAdminIPAllowed(item.AllowedIPs, ip):
		item.DenialReason = "ip_denied"
	case !item.Enabled:
		item.DenialReason = "paused"
	case item.EnabledUntil != nil && !item.EnabledUntil.After(now):
		item.DenialReason = "window_elapsed"
	}
	if item.DenialReason != "" {
		return item, ErrScopedAdminKeyInvalid
	}
	if e = r.TouchScopedAdminKey(ctx, item.ID, item.Hash, item.UpdatedAt, ip, time.Now().UTC()); e != nil {
		item.DenialReason = "verification_failed"
		if errors.Is(e, ErrScopedAdminKeyNotFound) || errors.Is(e, ErrScopedAdminKeyConflict) {
			item.DenialReason = "state_changed"
		}
		return item, ErrScopedAdminKeyInvalid
	}
	return item, nil
}

// SetScopedAdminKeyRepository 注入独立密钥存储。
func (s *SettingService) SetScopedAdminKeyRepository(repo ScopedAdminKeyRepository) {
	s.scopedAdminKeyRepo = repo
}

type ScopedAdminKeyStatusInput struct {
	Enabled           *bool      `json:"enabled"`
	Hours             *int64     `json:"hours,omitempty"`
	ExpectedUpdatedAt *time.Time `json:"expected_updated_at,omitempty"`
}

func (s *SettingService) UpdateScopedAdminKeyStatus(ctx context.Context, id string, in ScopedAdminKeyStatusInput) (*ScopedAdminKey, error) {
	invalid := infraerrors.BadRequest("INVALID_ADMIN_KEY_WINDOW", "请选择有效的启用时长，暂停不能设置时长")
	if in.Enabled == nil || (in.Hours != nil && (!*in.Enabled || *in.Hours <= 0 || *in.Hours > math.MaxInt64/int64(time.Hour))) {
		return nil, invalid
	}
	r, err := s.scopedAdminKeys()
	if err != nil {
		return nil, err
	}
	item, err := r.GetScopedAdminKey(ctx, id)
	if err != nil {
		return nil, err
	}
	if item.RevokedAt != nil {
		return nil, ErrScopedAdminKeyNotFound
	}
	if in.ExpectedUpdatedAt != nil && !item.UpdatedAt.Equal(*in.ExpectedUpdatedAt) {
		return nil, ErrScopedAdminKeyConflict
	}
	now := time.Now().UTC()
	if *in.Enabled && item.ExpiresAt != nil && !item.ExpiresAt.After(now) {
		return nil, infraerrors.BadRequest("ADMIN_KEY_EXPIRED", "密钥已过期，请先修改有效期")
	}
	item.EnabledUntil = nil
	if in.Hours != nil {
		until := now.Add(time.Duration(*in.Hours) * time.Hour)
		if until.Year() > 9999 {
			return nil, invalid
		}
		if item.ExpiresAt != nil && until.After(*item.ExpiresAt) {
			return nil, infraerrors.BadRequest("ADMIN_KEY_WINDOW_EXCEEDS_EXPIRY", "启用截止不能晚于密钥有效期，请缩短时长或修改有效期")
		}
		item.EnabledUntil = &until
	}
	item.Enabled = *in.Enabled
	item.ExpectedUpdatedAt = item.UpdatedAt
	item.UpdatedAt = now
	if err = r.UpdateScopedAdminKeyStatus(ctx, item); err != nil {
		return nil, err
	}
	return item, nil
}
