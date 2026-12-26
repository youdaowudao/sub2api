package service

import (
	"context"
	"errors"
	"net"
	"net/mail"
	"net/netip"
	"strconv"
	"strings"
	"syscall"
)

// The owner form and the public settings response are both explicit projections.
// Empty secret inputs mean keep the stored value. Only write-only fields in this
// allowlist are accepted, each encrypted independently with the project cipher.
type PartnerVerificationForm struct {
	Fields     map[string]string `json:"fields"`
	Configured []string          `json:"configured"`
	Secrets    map[string]string `json:"secrets,omitempty"`
}

var sitePublicVerificationKeys = []string{
	SettingKeySMTPHost, SettingKeySMTPPort, SettingKeySMTPUsername, SettingKeySMTPFrom, SettingKeySMTPFromName, SettingKeySMTPUseTLS,
	SettingKeyTurnstileEnabled, SettingKeyTurnstileSiteKey,
	SettingKeyTencentCaptchaEnabled, SettingKeyTencentCaptchaAppID, SettingKeyTencentCaptchaRegion,
	SettingKeyAliyunCaptchaEnabled, SettingKeyAliyunCaptchaSceneID, SettingKeyAliyunCaptchaPrefix, SettingKeyAliyunCaptchaRegion,
}
var siteCaptchaSecrets = []string{
	SettingKeyTurnstileSecretKey, SettingKeyTencentCaptchaAppSecretKey, SettingKeyTencentCaptchaCloudSecretID,
	SettingKeyTencentCaptchaCloudSecretKey, SettingKeyAliyunCaptchaAccessKeyID, SettingKeyAliyunCaptchaAccessKeySecret,
}

func partnerVerificationSummary(values map[string]string) *PartnerVerificationForm {
	form := &PartnerVerificationForm{Fields: map[string]string{}, Configured: []string{}}
	for _, key := range sitePublicVerificationKeys {
		form.Fields[key] = values[key]
	}
	for _, key := range append([]string{SettingKeySMTPPassword}, siteCaptchaSecrets...) {
		if values[key] != "" {
			form.Configured = append(form.Configured, key)
		}
	}
	return form
}

func (v *PartnerVerificationForm) writeSettings(values map[string]string, cipher SecretEncryptor) error {
	for _, k := range sitePublicVerificationKeys {
		if raw, ok := v.Fields[k]; ok {
			if strings.ContainsAny(raw, "\r\n\x00") {
				return InvalidPartnerSetting(k)
			}
			values[k] = strings.TrimSpace(raw)
		}
	}
	if host := values[SettingKeySMTPHost]; host != "" {
		if strings.ContainsAny(host, " /\\%?#@[]") || strings.Contains(host, ":") && net.ParseIP(host) == nil {
			return InvalidPartnerSetting(SettingKeySMTPHost)
		}
		port, err := strconv.Atoi(values[SettingKeySMTPPort])
		if err != nil || port <= 0 || port > 65535 {
			return InvalidPartnerSetting(SettingKeySMTPPort)
		}
		sender, err := mail.ParseAddress(values[SettingKeySMTPFrom])
		if err != nil || sender.Address != values[SettingKeySMTPFrom] {
			return InvalidPartnerSetting(SettingKeySMTPFrom)
		}
	}
	for _, key := range append([]string{SettingKeySMTPPassword}, siteCaptchaSecrets...) {
		if value := v.Secrets[key]; value != "" {
			if cipher == nil {
				return ErrServiceUnavailable
			}
			// Bind the plaintext to its purpose before encrypting. No secret appears
			// in a public response, a registration diff, or the owner's saved form.
			sealed, err := cipher.Encrypt(key + "\x00" + value)
			if err != nil {
				return ErrServiceUnavailable
			}
			values[key] = sealed
		}
	}
	return nil
}

func (site *PartnerHost) verificationValue(key string) (string, error) {
	ciphertext := site.Registration[key]
	if ciphertext == "" {
		return "", nil
	}
	if site.verificationCipher == nil {
		return "", ErrRegistrationVerificationUnavailable
	}
	v, err := site.verificationCipher.Decrypt(ciphertext)
	if err != nil || !strings.HasPrefix(v, key+"\x00") {
		return "", ErrRegistrationVerificationUnavailable
	}
	return strings.TrimPrefix(v, key+"\x00"), nil
}

func (site *PartnerHost) captchaSettings() (map[string]string, error) {
	values := make(map[string]string, len(sitePublicVerificationKeys)+len(siteCaptchaSecrets)+1)
	for _, k := range sitePublicVerificationKeys {
		values[k] = site.Registration[k]
	}
	// A missing policy uses the legacy provider switches. The owner form
	// also writes an empty value when clearing a previously saved policy.
	if policy := site.Registration[SettingKeyCaptchaScenePolicy]; policy != "" {
		values[SettingKeyCaptchaScenePolicy] = policy
	}
	for _, key := range siteCaptchaSecrets {
		value, err := site.verificationValue(key)
		if err != nil {
			return nil, err
		}
		values[key] = value
	}
	return values, nil
}

func (site *PartnerHost) smtpConfig() (*SMTPConfig, error) {
	values := site.Registration
	port, err := strconv.Atoi(values[SettingKeySMTPPort])
	if err != nil || port <= 0 || port > 65535 || values[SettingKeySMTPHost] == "" || values[SettingKeySMTPFrom] == "" {
		return nil, ErrRegistrationVerificationUnavailable
	}
	secret, err := site.verificationValue(SettingKeySMTPPassword)
	if err != nil {
		return nil, err
	}
	if values[SettingKeySMTPUsername] != "" && secret == "" {
		return nil, ErrRegistrationVerificationUnavailable
	}
	return &SMTPConfig{Host: values[SettingKeySMTPHost], Port: port, From: values[SettingKeySMTPFrom], FromName: values[SettingKeySMTPFromName],
		Username: values[SettingKeySMTPUsername], Password: secret, UseTLS: values[SettingKeySMTPUseTLS] == "true", partner: true}, nil
}

type partnerBindingKey struct{}

func partnerBindContext(ctx context.Context, userID int64) context.Context {
	if PartnerFromContext(ctx) == nil {
		return ctx
	}
	return context.WithValue(ctx, partnerBindingKey{}, userID)
}

func verificationMailboxKey(ctx context.Context, email string) string {
	if site := PartnerFromContext(ctx); site != nil {
		actor, _ := ctx.Value(partnerBindingKey{}).(int64)
		return "partner:" + strconv.FormatInt(site.ID, 10) + ":" + strconv.FormatInt(actor, 10) + ":" + strings.ToLower(strings.TrimSpace(email))
	}
	return email
}

// SMTP hosts are owner-controlled. Check the actual dial address on every
// attempt, including implicit-TLS fallback. TLS still uses the original name.
var nonPublicMailNetworks = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("2001::/32"),
}
var errPartnerSMTPDestination = errors.New("invalid public mail server address")

func checkPartnerSMTPDestination(_ string, addr string, _ syscall.RawConn) error {
	endpoint, err := netip.ParseAddrPort(addr)
	if err != nil {
		return errPartnerSMTPDestination
	}
	ip := endpoint.Addr().Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return errPartnerSMTPDestination
	}
	for _, prefix := range nonPublicMailNetworks {
		if prefix.Contains(ip) {
			return errPartnerSMTPDestination
		}
	}
	return nil
}
