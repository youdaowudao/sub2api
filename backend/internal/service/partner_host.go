package service

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
)

type PartnerHost struct {
	OnlinePayment      bool           `json:"-"`
	CollectionRate     float64        `json:"-"`
	GroupOffers        map[int64]bool `json:"-"`
	PriceRevision      int64
	verificationCipher SecretEncryptor
	ID                 int64
	OwnerID            int64
	OwnerEmail         string
	Name               string
	Logo               string
	Host               string
	Enabled            bool
	HelperScript       string
	Brand              *SiteBrand
	Registration       map[string]string
}

type partnerHostKey struct{}

func WithPartnerHost(ctx context.Context, site *PartnerHost) context.Context {
	return context.WithValue(ctx, partnerHostKey{}, site)
}

func PartnerFromContext(ctx context.Context) *PartnerHost {
	site, _ := ctx.Value(partnerHostKey{}).(*PartnerHost)
	return site
}

// Only the reserved local test namespace is resolved in phase one. DNS
// ownership and custom domains are handled separately, never via client headers.
func PartnerPreviewHost(authority string) (string, bool) {
	host := strings.ToLower(authority)
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	host = strings.TrimRight(host, ".")
	return host, strings.HasPrefix(host, "partner-") && strings.HasSuffix(host, ".localhost")
}

func (s *PartnerService) ResolveSite(ctx context.Context, host string) (*PartnerHost, error) {
	site, err := s.sites.FindSiteByHost(ctx, host)
	if err == nil && site != nil {
		site.verificationCipher = s.verificationCipher
	}
	return site, err
}

func (site *PartnerHost) PublicSettings() *PublicSettings {
	settings := site.Registration
	name := site.Name
	if name == "" {
		name = site.Host
	}
	var policy *CaptchaScenePolicy
	var invalid bool
	if settings[SettingKeyCaptchaScenePolicy] != "" {
		policy, invalid = captchaScenePolicyFromSettings(settings)
	}
	var guide string
	if site.Brand != nil {
		guide = site.Brand.GuideURL
	}
	return &PublicSettings{
		PartnerCustomer:       true,
		PaymentEnabled:        site.OnlinePayment && site.Enabled,
		RedeemPageEnabled:     true,
		HelperScript:          site.HelperScript,
		DocURL:                guide,
		TurnstileEnabled:      settings[SettingKeyTurnstileEnabled] == "true",
		TurnstileSiteKey:      settings[SettingKeyTurnstileSiteKey],
		TencentCaptchaEnabled: settings[SettingKeyTencentCaptchaEnabled] == "true",
		TencentCaptchaAppID:   settings[SettingKeyTencentCaptchaAppID],
		TencentCaptchaRegion:  normalizeTencentCaptchaRegion(settings[SettingKeyTencentCaptchaRegion]),
		AliyunCaptchaEnabled:  settings[SettingKeyAliyunCaptchaEnabled] == "true",
		AliyunCaptchaSceneID:  settings[SettingKeyAliyunCaptchaSceneID],
		AliyunCaptchaPrefix:   settings[SettingKeyAliyunCaptchaPrefix],
		AliyunCaptchaRegion:   normalizeAliyunCaptchaRegion(settings[SettingKeyAliyunCaptchaRegion]),
		TotpEnabled:           settings[SettingKeyTotpEnabled] == "true",
		SiteName:              name, SiteLogo: site.Logo, SiteBrand: site.Brand,
		CompactHomeEnabled:                  true,
		RegistrationEnabled:                 settings[SettingKeyRegistrationEnabled] == "true",
		EmailVerifyEnabled:                  settings[SettingKeyEmailVerifyEnabled] == "true",
		RegistrationEmailSuffixWhitelist:    ParseRegistrationEmailSuffixWhitelist(settings[SettingKeyRegistrationEmailSuffixWhitelist]),
		RegistrationEmailDomainQuotaEnabled: settings[SettingKeyRegistrationEmailDomainQuotaEnabled] == "true",
		InvitationCodeEnabled:               settings[SettingKeyInvitationCodeEnabled] == "true",
		CaptchaScenePolicy:                  policy, CaptchaScenePolicyInvalid: invalid,
	}
}

// Main accounts have no site ID. A missing host must never match a customer.
func PartnerSiteID(ctx context.Context) int64 {
	if site := PartnerFromContext(ctx); site != nil {
		return site.ID
	}
	return 0
}

func (host *PartnerHost) RegistrationDefault(key string) int {
	value, _ := strconv.Atoi(host.Registration[key])
	return value
}

func (h *PartnerHost) OwnerEmailMatch(email string) bool {
	owner := strings.TrimSpace(h.OwnerEmail)
	if owner == "" {
		return false
	}
	key := NormalizeEmailForAliasDedup(owner)
	return strings.EqualFold(owner, strings.TrimSpace(email)) || key != "" && key == NormalizeEmailForAliasDedup(email)
}

func scopedRefreshHash(ctx context.Context, value string) string {
	if site := PartnerFromContext(ctx); site != nil {
		return hashToken(fmt.Sprintf("partner:%d:%s", site.ID, value))
	}
	return hashToken(value)
}
