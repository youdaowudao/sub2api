//go:build !red_old

package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// This test-only codec makes a write/read round trip without private configuration.
type partnerFixtureCodec struct{}

func (partnerFixtureCodec) Encrypt(v string) (string, error) {
	return base64.RawStdEncoding.EncodeToString([]byte(v)), nil
}
func (partnerFixtureCodec) Decrypt(v string) (string, error) {
	raw, e := base64.RawStdEncoding.DecodeString(v)
	return string(raw), e
}

type partnerFixtureCache struct {
	EmailCache
	entries map[string]*VerificationCodeData
}

func (m *partnerFixtureCache) GetVerificationCode(_ context.Context, k string) (*VerificationCodeData, error) {
	return m.entries[k], nil
}
func (m *partnerFixtureCache) DeleteVerificationCode(_ context.Context, k string) error {
	delete(m.entries, k)
	return nil
}
func (m *partnerFixtureCache) IncrVerificationCodeAttempts(_ context.Context, k string) (int, error) {
	m.entries[k].Attempts++
	return m.entries[k].Attempts, nil
}

type partnerFixtureVerifier struct{ seen bool }

func (v *partnerFixtureVerifier) VerifyToken(_ context.Context, credential, answer, ip string) (*TurnstileVerifyResponse, error) {
	v.seen = credential == "fixture-provider" && answer == "test-response"
	return &TurnstileVerifyResponse{Success: v.seen}, nil
}
func TestPartnerCaptchaPolicyPresence(t *testing.T) {
	auth := &AuthService{settingService: &SettingService{}}
	site := &PartnerHost{ID: 1, Enabled: true, Registration: map[string]string{}}
	ctx := WithPartnerHost(context.Background(), site)
	check := func(invalid bool) {
		t.Helper()
		policy, err := auth.loadRegistrationPolicy(ctx)
		if err != nil || policy.captcha.PolicyInvalid != invalid || site.PublicSettings().CaptchaScenePolicyInvalid != invalid {
			t.Fatalf("expected invalid=%t for site registration and public settings, error=%v", invalid, err)
		}
		err = auth.VerifyCaptchaForScene(ctx, CaptchaRegister, CaptchaProof{}, "192.0.2.11")
		if invalid && err != ErrRegistrationVerificationUnavailable || !invalid && err != nil {
			t.Fatalf("unexpected verification result for invalid=%t: %v", invalid, err)
		}
	}
	check(false)
	site.Registration[SettingKeyCaptchaScenePolicy] = ""
	check(false)
	site.Registration[SettingKeyCaptchaScenePolicy] = "{}"
	check(true)
}

func TestPartnerVerificationSettingsAndDelivery(t *testing.T) {
	ctx := context.Background()
	site := &PartnerHost{ID: 17, Enabled: true, Name: "Site A", verificationCipher: partnerFixtureCodec{}}
	scope := WithPartnerHost(ctx, site)
	input := PartnerRegistration{Enabled: true, VerifyEmail: true, Concurrency: 3,
		Captcha: &CaptchaScenePolicy{Provider: "turnstile", Register: true, Login: true},
		Delivery: &PartnerVerificationForm{
			Fields:  map[string]string{SettingKeySMTPHost: "smtp.example.net", SettingKeySMTPFrom: "support@example.net", SettingKeySMTPPort: "465", SettingKeySMTPUsername: "sender", SettingKeySMTPUseTLS: "true", SettingKeyTurnstileEnabled: "true", SettingKeyTurnstileSiteKey: "public-widget"},
			Secrets: map[string]string{SettingKeySMTPPassword: "fixture-sender", SettingKeyTurnstileSecretKey: "fixture-provider"}}}
	values, err := input.settings()
	if err != nil {
		t.Fatal(err)
	}
	if err = input.Delivery.writeSettings(values, site.verificationCipher); err != nil {
		t.Fatal(err)
	}
	site.Registration = values
	for _, dto := range []any{site.PublicSettings(), RegistrationForPartnerSite(values)} {
		raw, err := json.Marshal(dto)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "fixture-") || strings.Contains(string(raw), values[SettingKeySMTPPassword]) || strings.Contains(string(raw), values[SettingKeyTurnstileSecretKey]) {
			t.Fatal("private verification settings escaped")
		}
	}
	if !site.PublicSettings().TurnstileEnabled || site.PublicSettings().TurnstileSiteKey != "public-widget" {
		t.Fatal("missing site widget")
	}
	// A migrated scene policy alone chooses the configured provider even
	// when the legacy provider toggles are switched off.
	values[SettingKeyTurnstileEnabled] = "false"
	fake := &partnerFixtureVerifier{}
	settings := &SettingService{}
	auth := &AuthService{settingService: settings, turnstileService: NewTurnstileService(settings, fake)}
	if err := auth.VerifyCaptchaForScene(scope, CaptchaLogin, CaptchaProof{TurnstileToken: "test-response"}, "192.0.2.11"); err != nil || !fake.seen {
		t.Fatalf("captcha verification: %v", err)
	}
	if err := auth.VerifyCaptchaForScene(scope, CaptchaRegister, CaptchaProof{}, "192.0.2.11"); err == nil {
		t.Fatal("missing proof accepted")
	}
	policy, err := auth.loadRegistrationPolicy(scope)
	if err != nil || !policy.emailVerifyEnabled || !policy.captcha.selectConfiguredProvider().TurnstileEnabled {
		t.Fatalf("registration did not load local rules: %v", err)
	}
	mailer := NewEmailService(&contentModerationTestSettingRepo{values: map[string]string{SettingKeySMTPHost: "smtp.main.example", SettingKeySMTPFrom: "notify@main.example"}}, nil)
	cfg, err := mailer.GetSMTPConfig(scope)
	if err != nil || cfg == nil || !cfg.partner || cfg.Host != "smtp.example.net" || cfg.Password != "fixture-sender" {
		t.Fatal("owner's protected mail relay was not resolved")
	}
	saved := partnerVerificationSummary(values)
	patch := map[string]string{}
	if err = saved.writeSettings(patch, site.verificationCipher); err != nil {
		t.Fatal(err)
	}
	if _, written := patch[SettingKeySMTPPassword]; written {
		t.Fatal("empty password should keep existing value")
	}
	queue := &EmailQueueService{emailService: mailer, partnerQueue: make(chan EmailTask, 1), taskChan: make(chan EmailTask, 1)}
	if err := queue.enqueuePartnerCode(site, "customer@example.org", "zh", true, 0); err != nil {
		t.Fatal(err)
	}
	if len(queue.taskChan) != 0 || len(queue.partnerQueue) != 1 {
		t.Fatal("delivery entered main queue")
	}
	task := <-queue.partnerQueue
	if task.partner.ID != 17 || !task.RegistrationHumanVerified || task.SiteName != "Site A" {
		t.Fatal("mail task missing origin or scene")
	}
	other := &PartnerHost{ID: 19, Enabled: true, Registration: map[string]string{}}
	if err := queue.enqueuePartnerCode(other, "customer@example.org", "zh", true, 0); err != nil {
		t.Fatalf("unconfigured site should use the platform sender: %v", err)
	}
	if len(queue.taskChan) != 0 || len(queue.partnerQueue) != 1 {
		t.Fatal("platform sender must still use the site queue")
	}
	if job := <-queue.partnerQueue; job.partner != other || job.TaskType != TaskTypeVerifyCode {
		t.Fatal("verification lost its site or task type")
	}
	other.Registration[settingPartnerSMTPMode] = "owner"
	if err := queue.enqueuePartnerCode(other, "customer@example.org", "zh", true, 0); err == nil {
		t.Fatal("incomplete owner choice fell back to main account")
	}
}

func TestPartnerMailCodeIsSingleUsePerSiteAndBindingAccount(t *testing.T) {
	ctx := context.Background()
	a := WithPartnerHost(ctx, &PartnerHost{ID: 13})
	b := WithPartnerHost(ctx, &PartnerHost{ID: 23})
	const address = "customer@example.org"
	cache := &partnerFixtureCache{entries: map[string]*VerificationCodeData{}}
	mailer := NewEmailService(nil, cache)
	issue := func(scope context.Context) {
		cache.entries[verificationMailboxKey(scope, address)] = &VerificationCodeData{Code: "123456", CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Minute)}
	}
	for _, scope := range []context.Context{a, partnerBindContext(a, 7), b, ctx} {
		issue(scope)
		for _, other := range []context.Context{ctx, a, b, partnerBindContext(a, 8), partnerBindContext(b, 7), partnerBindContext(a, 7)} {
			if verificationMailboxKey(other, address) == verificationMailboxKey(scope, address) {
				continue
			}
			if err := mailer.VerifyCode(other, address, "123456"); err == nil {
				t.Fatal("foreign code accepted")
			}
		}
		if err := mailer.VerifyCode(scope, address, "123456"); err != nil {
			t.Fatal(err)
		}
		if err := mailer.VerifyCode(scope, address, "123456"); err == nil {
			t.Fatal("code replay accepted")
		}
	}
	if verificationMailboxKey(ctx, address) != address {
		t.Fatal("main mailbox keys changed")
	}
}

func TestPartnerMailDeliveryChecksConnectedPeer(t *testing.T) {
	for _, address := range []string{"127.0.0.1:465", "[::1]:587", "10.0.0.9:25", "[::ffff:192.168.0.1]:587", "169.254.169.254:25", "100.64.0.1:25", "[fd00::1]:465", "[64:ff9b::7f00:1]:465", "invalid"} {
		if checkPartnerSMTPDestination("tcp", address, nil) == nil {
			t.Fatalf("internal destination accepted: %s", address)
		}
	}
	for _, address := range []string{"1.1.1.1:587", "[2606:4700:4700::1111]:465"} {
		if checkPartnerSMTPDestination("tcp", address, nil) != nil {
			t.Fatalf("valid public address rejected: %s", address)
		}
	}
}
