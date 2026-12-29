package service

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
)

type PartnerHost struct {
	Temporary          bool             `json:"-"`
	Managed            bool             `json:"-"`
	OnlinePayment      bool             `json:"-"`
	CollectionRate     float64          `json:"-"`
	PreviewOrigin      string           `json:"-"`
	RequestHost        string           `json:"-"`
	ToolProfile        *ToolSite        `json:"-"`
	AssistantGroups    map[string]int64 `json:"-"`
	GroupOffers        map[int64]bool   `json:"-"`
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

// Production aliases are routed to a stable local site ID after verification.
// Treat only the reserved localhost suffix as a preview without a binding.
func PartnerPreviewHost(authority string) (string, bool) {
	host := strings.ToLower(authority)
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	host = strings.TrimRight(host, ".")
	return host, strings.HasPrefix(host, "partner-") && strings.HasSuffix(host, ".localhost")
}

func (site *PartnerHost) SetPreviewOrigin(authority string, https bool) {
	name, ok := PartnerPreviewHost(authority)
	if !ok || name != site.Host {
		return
	}
	target := name
	if _, port, e := net.SplitHostPort(authority); e == nil {
		if n, e := strconv.ParseUint(port, 10, 16); e == nil && n > 0 {
			target = net.JoinHostPort(name, port)
		}
	}
	scheme := "http://"
	if https {
		scheme = "https://"
	}
	site.PreviewOrigin = scheme + target
}

func (s *PartnerService) ResolveSite(ctx context.Context, host string) (*PartnerHost, error) {
	site, err := s.sites.FindSiteByHost(ctx, host)
	if err == nil && site != nil {
		site.verificationCipher = s.verificationCipher
	}
	return site, err
}

// Only registered websites may receive a reset link. The HTTP handler
// has already matched the request to an active owner, site and host.
func (site *PartnerHost) ResetOrigin() string {
	if site == nil || !site.Enabled {
		return ""
	}
	if p := site.ToolProfile; p != nil {
		if !site.Temporary && p.ServesPage(site.Host) {
			return "https://" + site.Host
		}
		return p.WebOrigin
	}
	if _, ok := PartnerPreviewHost(site.Host); ok {
		if site.PreviewOrigin != "" {
			return site.PreviewOrigin
		}
		return "http://" + site.Host
	}
	return ""
}

func (site *PartnerHost) PublicSettings() *PublicSettings {
	settings := site.Registration
	name := site.Name
	if name == "" {
		if site.Temporary && site.ToolProfile != nil {
			name = strings.TrimPrefix(site.ToolProfile.WebOrigin, "https://")
		} else {
			name = site.Host
		}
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
	var api, toolID, aliases string
	if site.ToolProfile != nil && site.ToolProfile.APIOrigin != "" && site.ToolProfile.BoundTo(site.Host) {
		api = site.ToolProfile.APIOrigin
		aliases = extraAPIEndpoints(site.ToolProfile.APIOrigins)
		toolID = strconv.FormatInt(site.ID, 10)
	}
	return &PublicSettings{
		APIBaseURL:              api,
		CustomEndpoints:         aliases,
		ToolSiteID:              toolID,
		QuickImportImageGroupID: site.AssistantGroups["image"],
		PartnerCustomer:         true,
		PartnerPreviewOnly:      site.Temporary,
		PaymentEnabled:          site.OnlinePayment && site.Enabled,
		RedeemPageEnabled:       true,
		HelperScript:            site.HelperScript,
		DocURL:                  guide,
		TurnstileEnabled:        settings[SettingKeyTurnstileEnabled] == "true",
		TurnstileSiteKey:        settings[SettingKeyTurnstileSiteKey],
		TencentCaptchaEnabled:   settings[SettingKeyTencentCaptchaEnabled] == "true",
		TencentCaptchaAppID:     settings[SettingKeyTencentCaptchaAppID],
		TencentCaptchaRegion:    normalizeTencentCaptchaRegion(settings[SettingKeyTencentCaptchaRegion]),
		AliyunCaptchaEnabled:    settings[SettingKeyAliyunCaptchaEnabled] == "true",
		AliyunCaptchaSceneID:    settings[SettingKeyAliyunCaptchaSceneID],
		AliyunCaptchaPrefix:     settings[SettingKeyAliyunCaptchaPrefix],
		AliyunCaptchaRegion:     normalizeAliyunCaptchaRegion(settings[SettingKeyAliyunCaptchaRegion]),
		TotpEnabled:             settings[SettingKeyTotpEnabled] == "true",
		SiteName:                name, SiteLogo: site.Logo, SiteBrand: site.Brand,
		CompactHomeEnabled:                  true,
		RegistrationEnabled:                 settings[SettingKeyRegistrationEnabled] == "true",
		EmailVerifyEnabled:                  settings[SettingKeyEmailVerifyEnabled] == "true",
		PasswordResetEnabled:                settings[SettingKeyPasswordResetEnabled] != "false",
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
