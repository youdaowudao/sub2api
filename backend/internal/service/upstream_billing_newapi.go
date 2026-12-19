package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const UpstreamBillingNewAPIGroupExtraKey = "upstream_newapi_group"
const UpstreamNewAPIManualExtraKey = "upstream_newapi_manual"
const UpstreamNewAPIDetectedExtraKey = "upstream_newapi_detected"

func (a *Account) IsNewAPIUpstream() bool {
	if a == nil || a.Type != AccountTypeAPIKey {
		return false
	}
	if manual, ok := a.Extra[UpstreamNewAPIManualExtraKey].(bool); ok {
		return manual
	}
	if HasUpstreamNewAPIGroup(a) {
		return true
	}
	detected, _ := a.Extra[UpstreamNewAPIDetectedExtraKey].(string)
	return detected != "" && detected == a.GetCredential("base_url")
}

func hasNewAPIResponseHeader(header http.Header) bool {
	values := header.Values("X-Oneapi-Request-Id")
	return len(values) == 1 && strings.TrimSpace(values[0]) != ""
}

// NewAPIUpstreamMarkerRepository saves an observation only if the account
// still has the same upstream address and has no authoritative classification.
type NewAPIUpstreamMarkerRepository interface {
	MarkNewAPIUpstreamDetected(ctx context.Context, id int64, baseURL string) (bool, error)
}

const newAPIPublicBillingScope = "newapi_public_group"

var (
	ErrNewAPIGroupInvalid         = infraerrors.BadRequest("NEWAPI_GROUP_INVALID", "上游 New API 固定分组格式无效，本次未保存")
	ErrNewAPIGroupIdentityChanged = infraerrors.Conflict("NEWAPI_GROUP_IDENTITY_CHANGED", "账号凭据、地址或上游分组已变化，本次未保存；请重新核对关联后重试")
	ErrNewAPIGroupUnconfirmed     = infraerrors.BadRequest("NEWAPI_GROUP_UNCONFIRMED", "未确认上游固定分组，请在调度站核对 Key 所属分组后重试")
	ErrNewAPISyncUnsupported      = infraerrors.BadRequest("NEWAPI_SYNC_UNSUPPORTED", "New API 仅支持公开分组倍率探测，不支持自动同步账号倍率或名称备注")
)

func upstreamNewAPIGroupPtr(account *Account) *string {
	if account == nil || account.Type != AccountTypeAPIKey {
		return nil
	}
	group, ok := account.Extra[UpstreamBillingNewAPIGroupExtraKey].(string)
	if !ok {
		return nil
	}
	return &group
}
func HasUpstreamNewAPIGroup(account *Account) bool { return upstreamNewAPIGroupPtr(account) != nil }

func ValidateUpstreamNewAPIGroup(group string, allowEmpty bool) error {
	if group == "" && allowEmpty {
		return nil
	}
	if strings.TrimSpace(group) == "" || group == "auto" || !utf8.ValidString(group) {
		return ErrNewAPIGroupInvalid
	}
	for _, r := range group {
		if unicode.IsControl(r) {
			return ErrNewAPIGroupInvalid
		}
	}
	return nil
}

// ParseOptionalUpstreamNewAPIGroup distinguishes an omitted field from explicit null/non-string input.
func ParseOptionalUpstreamNewAPIGroup(raw json.RawMessage) (*string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if !utf8.Valid(raw) || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, ErrNewAPIGroupInvalid
	}
	var group string
	if err := json.Unmarshal(raw, &group); err != nil {
		return nil, ErrNewAPIGroupInvalid
	}
	if err := ValidateUpstreamNewAPIGroup(group, false); err != nil {
		return nil, err
	}
	return &group, nil
}

type NewAPIGroupUpdate struct {
	Group                *string `json:"group" binding:"required"`
	ExpectedGroup        *string `json:"expected_group" binding:"required"`
	ExpectedBaseURL      *string `json:"expected_base_url" binding:"required"`
	ExpectedAPIKeySHA256 *string `json:"expected_api_key_sha256" binding:"required"`
}

func (u *NewAPIGroupUpdate) UnmarshalJSON(raw []byte) error {
	if !utf8.Valid(raw) {
		return ErrNewAPIGroupInvalid
	}
	type request NewAPIGroupUpdate
	return json.Unmarshal(raw, (*request)(u))
}

type NewAPIGroupUpdateResult struct {
	AccountID           int64  `json:"account_id"`
	UpstreamNewAPIGroup string `json:"upstream_newapi_group"`
	Changed             bool   `json:"changed"`
}

type upstreamNewAPIGroupWriter interface {
	UpdateUpstreamNewAPIGroup(context.Context, *Account, string) error
}

// UpdateNewAPIGroup reuses ordinary account permission and the loaded identity.
// The repository compares the current row again in its atomic write.
func (s *UpstreamBillingProbeService) UpdateNewAPIGroup(ctx context.Context, id int64, req NewAPIGroupUpdate) (*NewAPIGroupUpdateResult, error) {
	if s == nil || s.accountRepo == nil {
		return nil, ErrUpstreamBillingProbeUnavailable
	}
	if req.Group == nil || req.ExpectedGroup == nil || req.ExpectedBaseURL == nil || req.ExpectedAPIKeySHA256 == nil || strings.TrimSpace(*req.ExpectedBaseURL) == "" {
		return nil, ErrNewAPIGroupInvalid
	}
	if err := ValidateUpstreamNewAPIGroup(*req.Group, true); err != nil {
		return nil, err
	}
	if err := ValidateUpstreamNewAPIGroup(*req.ExpectedGroup, true); err != nil {
		return nil, err
	}
	expected := *req.ExpectedAPIKeySHA256
	decoded, err := hex.DecodeString(expected)
	if err != nil || len(decoded) != sha256.Size || expected != strings.ToLower(expected) {
		return nil, ErrNewAPIGroupInvalid
	}
	account, err := loadStandardAccount(ctx, s.accountRepo, id)
	if err != nil {
		return nil, err
	}
	if !isUpstreamBillingProbeAccount(account) {
		return nil, ErrUpstreamBillingProbeAccountInvalid
	}
	key, keyOK := account.Credentials["api_key"].(string)
	base, baseOK := account.Credentials["base_url"].(string)
	hash := sha256.Sum256([]byte(strings.TrimSpace(key)))
	if !keyOK || strings.TrimSpace(key) == "" || !baseOK || base != *req.ExpectedBaseURL || subtle.ConstantTimeCompare(hash[:], decoded) != 1 {
		return nil, ErrNewAPIGroupIdentityChanged
	}
	current := upstreamNewAPIGroupPtr(account)
	result := &NewAPIGroupUpdateResult{AccountID: id, UpstreamNewAPIGroup: *req.Group}
	if current != nil && *current == *req.Group {
		return result, nil
	}
	old := ""
	if current != nil {
		old = *current
	}
	if old != *req.ExpectedGroup {
		return nil, ErrNewAPIGroupIdentityChanged
	}
	writer, ok := s.accountRepo.(upstreamNewAPIGroupWriter)
	if !ok {
		return nil, ErrUpstreamBillingProbeUnavailable
	}
	if err := writer.UpdateUpstreamNewAPIGroup(ctx, account, *req.Group); err != nil {
		return nil, err
	}
	result.Changed = true
	return result, nil
}

func newAPIPublicGroupURL(base string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u == nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", errors.New("invalid_base_url")
	}
	escaped := strings.TrimRight(u.EscapedPath(), "/")
	escaped = strings.TrimSuffix(escaped, "/v1") + "/api/user/groups"
	path, err := url.PathUnescape(escaped)
	if err != nil {
		return "", errors.New("invalid_base_url")
	}
	u.Path, u.RawPath = path, escaped
	return u.String(), nil
}

func (s *UpstreamBillingProbeService) fetchNewAPIPublicGroups(ctx context.Context, account *Account, now time.Time) (upstreamBillingReply, error) {
	var reply upstreamBillingReply
	if s.accountTestService == nil || s.accountTestService.httpUpstream == nil {
		return reply, errors.New("transport_unavailable")
	}
	raw := account.GetCredential("base_url")
	target, err := newAPIPublicGroupURL(raw)
	if err != nil {
		return reply, err
	}
	if upstreamBillingProbeTargetIsOfficialAPI(raw) {
		return reply, errBillingUnsupported
	}
	// Validate the derived anonymous target on the same host; preserve the escaped tenant path.
	if _, err = s.accountTestService.validateUpstreamBaseURL(target); err != nil {
		return reply, errors.New("invalid_base_url")
	}
	proxyURL := ""
	if account.ProxyID != nil {
		if account.Proxy == nil {
			return reply, errors.New("proxy_unavailable")
		}
		if account.Proxy.ID != *account.ProxyID {
			return reply, ErrUpstreamBillingProbeIdentityChanged
		}
		proxyURL = account.Proxy.URL()
	}
	// No Key, cookie or account header override belongs in a public metadata request.
	return s.doBillingProbeRequest(ctx, account, target, proxyURL, "", false, now)
}

func parseNewAPIPublicGroup(body []byte, group string, now time.Time) (map[string]any, error) {
	invalid := errors.New("invalid_response")
	if !utf8.Valid(body) {
		return nil, invalid
	}
	envelope, err := decodeVideoRelayObject(body)
	if err != nil || !bytes.Equal(bytes.TrimSpace(envelope["success"]), []byte("true")) {
		return nil, invalid
	}
	groups, err := decodeVideoRelayObject(envelope["data"])
	if err != nil {
		return nil, invalid
	}
	raw, ok := groups[group]
	if !ok {
		return nil, errors.New("newapi_group_unavailable")
	}
	row, err := decodeVideoRelayObject(raw)
	if err != nil {
		return nil, invalid
	}
	var ratio *float64
	if json.Unmarshal(row["ratio"], &ratio) != nil || ratio == nil || *ratio < 0 || math.IsNaN(*ratio) || math.IsInf(*ratio, 0) {
		return nil, invalid
	}
	return map[string]any{"object": "newapi.public_group_billing", "schema_version": 1, "billing_scope": newAPIPublicBillingScope, "group_name": group, "group_rate_multiplier": *ratio, "observed_at": now.UTC().Format(time.RFC3339Nano)}, nil
}

func newAPIBillingDataMatches(data map[string]any, group string) bool {
	return data != nil && data["billing_scope"] == newAPIPublicBillingScope && data["group_name"] == group
}

func (s *UpstreamBillingProbeService) probeNewAPIGroup(ctx context.Context, account *Account, group string, schedule upstreamProbeSchedule, now time.Time) (*UpstreamBillingProbeSnapshot, error) {
	reply, err := s.fetchNewAPIPublicGroups(ctx, account, now)
	if errors.Is(err, ErrUpstreamBillingProbeIdentityChanged) {
		return nil, err
	}
	if err != nil {
		return s.persistProbeFailure(ctx, account, schedule, now, reply.status, err.Error(), reply.retryAfter, reply.newAPIDetected)
	}
	data, err := parseNewAPIPublicGroup(reply.body, group, now)
	if err != nil {
		return s.persistProbeFailure(ctx, account, schedule, now, reply.status, err.Error(), reply.retryAfter, reply.newAPIDetected)
	}
	snapshot := &UpstreamBillingProbeSnapshot{Status: UpstreamBillingProbeStatusOK, Data: data, ReceivedAt: probeTimePtr(now), FreshUntil: probeTimePtr(now.Add(2 * time.Duration(schedule.intervalMinutes) * time.Minute)), LastAttemptAt: now, NextProbeAt: schedule.next(now, false, 0), HTTPStatus: reply.status, NewAPIDetected: reply.newAPIDetected}
	if err := s.updateSnapshot(ctx, account, snapshot, nil, BillingGroupInfo{}); err != nil {
		return nil, err
	}
	return snapshot, nil
}
