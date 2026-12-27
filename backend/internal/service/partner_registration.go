package service

import (
	"context"
	"encoding/json"
	"strconv"
)

type PartnerRegistration struct {
	Delivery            *PartnerVerificationForm `json:"verification,omitempty"`
	Enabled             bool                     `json:"registration_enabled"`
	VerifyEmail         bool                     `json:"email_verify_enabled"`
	PasswordReset       *bool                    `json:"password_reset_enabled,omitempty"`
	AllowedSuffixes     []string                 `json:"registration_email_suffix_whitelist"`
	DomainQuota         bool                     `json:"registration_email_domain_quota_enabled"`
	VerifyOverseas      bool                     `json:"registration_overseas_verify_enabled"`
	VerifyOverseasEmail bool                     `json:"registration_overseas_email_verify_enabled"`
	VerifyRepeatIP      bool                     `json:"registration_repeat_ip_verify_enabled"`
	Invitation          bool                     `json:"invitation_code_enabled"`
	BlockedEmails       []string                 `json:"registration_email_blacklist"`
	BlockedIPs          []string                 `json:"registration_ip_blacklist"`
	Concurrency         int                      `json:"default_concurrency"`
	RPM                 int                      `json:"default_user_rpm_limit"`
	Captcha             *CaptchaScenePolicy      `json:"captcha_scene_policy"`
}

func RegistrationForPartnerSite(values map[string]string) PartnerRegistration {
	host := PartnerHost{Registration: values}
	public := host.PublicSettings()
	concurrency, _ := strconv.Atoi(values[SettingKeyDefaultConcurrency])
	rpm, _ := strconv.Atoi(values[SettingKeyDefaultUserRPMLimit])
	ips, _ := ParseRegistrationIPBlacklist(values[SettingKeyRegistrationIPBlacklist])
	return PartnerRegistration{
		Delivery: partnerVerificationSummary(values), Enabled: public.RegistrationEnabled, VerifyEmail: public.EmailVerifyEnabled, PasswordReset: &public.PasswordResetEnabled,
		AllowedSuffixes: public.RegistrationEmailSuffixWhitelist, DomainQuota: public.RegistrationEmailDomainQuotaEnabled,
		VerifyOverseas:      values[SettingKeyRegistrationOverseasVerifyEnabled] != "false",
		VerifyOverseasEmail: values[SettingKeyRegistrationOverseasEmailVerifyEnabled] == "true",
		VerifyRepeatIP:      values[SettingKeyRegistrationRepeatIPVerifyEnabled] != "false",
		Invitation:          public.InvitationCodeEnabled,
		BlockedEmails:       ParseRegistrationEmailBlacklist(values[SettingKeyRegistrationEmailBlacklist]),
		BlockedIPs:          ips, Concurrency: concurrency, RPM: rpm, Captcha: public.CaptchaScenePolicy,
	}
}

func (req PartnerRegistration) settings() (map[string]string, error) {
	a, err := NormalizeRegistrationEmailSuffixWhitelist(req.AllowedSuffixes)
	if err != nil {
		return nil, err
	}
	emails, err := NormalizeRegistrationEmailBlacklist(req.BlockedEmails)
	if err != nil {
		return nil, err
	}
	ips, err := NormalizeRegistrationIPBlacklist(req.BlockedIPs)
	if err != nil {
		return nil, err
	}
	if req.Concurrency < 1 {
		req.Concurrency = 1
	}
	if req.RPM < 0 {
		return nil, InvalidPartnerSetting(SettingKeyDefaultUserRPMLimit)
	}
	settings := map[string]string{
		SettingKeyRegistrationEnabled:                    strconv.FormatBool(req.Enabled),
		SettingKeyEmailVerifyEnabled:                     strconv.FormatBool(req.VerifyEmail),
		SettingKeyRegistrationEmailDomainQuotaEnabled:    strconv.FormatBool(req.DomainQuota),
		SettingKeyRegistrationOverseasVerifyEnabled:      strconv.FormatBool(req.VerifyOverseas),
		SettingKeyRegistrationOverseasEmailVerifyEnabled: strconv.FormatBool(req.VerifyOverseasEmail),
		SettingKeyRegistrationRepeatIPVerifyEnabled:      strconv.FormatBool(req.VerifyRepeatIP),
		SettingKeyInvitationCodeEnabled:                  strconv.FormatBool(req.Invitation),
		SettingKeyDefaultConcurrency:                     strconv.Itoa(req.Concurrency),
		SettingKeyDefaultUserRPMLimit:                    strconv.Itoa(req.RPM),
	}
	if req.PasswordReset != nil {
		settings[SettingKeyPasswordResetEnabled] = strconv.FormatBool(*req.PasswordReset)
	}
	for k, items := range map[string][]string{SettingKeyRegistrationEmailSuffixWhitelist: a, SettingKeyRegistrationEmailBlacklist: emails, SettingKeyRegistrationIPBlacklist: ips} {
		if items == nil {
			items = []string{}
		}
		encoded, err := json.Marshal(items)
		if err != nil {
			return nil, err
		}
		settings[k] = string(encoded)
	}
	if req.Delivery != nil && req.Captcha == nil {
		settings[SettingKeyCaptchaScenePolicy] = ""
	}
	if req.Captcha != nil {
		raw, err := json.Marshal(req.Captcha)
		if err != nil {
			return nil, err
		}
		if _, err = ParseCaptchaScenePolicy(raw); err != nil {
			return nil, err
		}
		settings[SettingKeyCaptchaScenePolicy] = string(raw)
	}
	return settings, nil
}
func (s *PartnerService) Registration(ctx context.Context, ownerID int64) (*PartnerRegistration, error) {
	settings, err := s.sites.ReadRegistration(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	value := RegistrationForPartnerSite(settings)
	return &value, nil
}
func (s *PartnerService) SaveRegistration(ctx context.Context, ownerID int64, req PartnerRegistration) (*PartnerRegistration, error) {
	settings, err := req.settings()
	if err != nil {
		return nil, err
	}
	if req.Delivery != nil {
		if err := req.Delivery.writeSettings(settings, s.verificationCipher); err != nil {
			return nil, err
		}
	}
	if err = s.sites.UpdateRegistration(ctx, ownerID, settings); err != nil {
		return nil, err
	}
	saved := RegistrationForPartnerSite(settings)
	return &saved, nil
}
