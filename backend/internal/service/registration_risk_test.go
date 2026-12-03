//go:build unit && !red_old

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The real row-lock/transaction behavior is exercised in repository integration tests.
// This stub verifies every service creation path carries the right trusted input,
// and that only the send request performs a separate history read.
type registrationRiskRepo struct {
	*userRepoStub
	active                map[string]bool
	historyReads          int
	lastIP                string
	lastDual, lastEnabled bool
	readErr               error
}

func (r *registrationRiskRepo) HasRecentRegistration(_ context.Context, ip string) (bool, error) {
	r.historyReads++
	return r.active[ip], r.readErr
}
func (r *registrationRiskRepo) Create(ctx context.Context, user *User) error {
	r.lastIP, r.lastDual, r.lastEnabled = RegistrationActivityFromContext(ctx)
	if r.lastEnabled && r.active[r.lastIP] && !r.lastDual {
		return ErrRegistrationVerificationRequired
	}
	if err := r.userRepoStub.Create(ctx, user); err != nil {
		return err
	}
	if r.lastEnabled {
		r.active[r.lastIP] = true
	}
	return nil
}
func (r *registrationRiskRepo) CreateWithEmailAliasGuard(ctx context.Context, user *User) error {
	return r.Create(ctx, user)
}

// This email fixture models successful one-time consumption, not the original
// permissive stub that returns the same code even after deletion.
type registrationRiskEmailCache struct {
	*emailCacheStub
	gets, increments, deletes, sets int
	issuedTo                        string
}

func (c *registrationRiskEmailCache) GetVerificationCode(ctx context.Context, email string) (*VerificationCodeData, error) {
	c.gets++
	if c.issuedTo != "" && c.issuedTo != email {
		return nil, nil
	}
	return c.emailCacheStub.GetVerificationCode(ctx, email)
}
func (c *registrationRiskEmailCache) SetVerificationCode(_ context.Context, email string, data *VerificationCodeData, _ time.Duration) error {
	c.sets++
	c.data = data
	c.issuedTo = email
	return nil
}
func (c *registrationRiskEmailCache) IncrVerificationCodeAttempts(ctx context.Context, email string) (int, error) {
	c.increments++
	return c.emailCacheStub.IncrVerificationCodeAttempts(ctx, email)
}
func (c *registrationRiskEmailCache) DeleteVerificationCode(context.Context, string) error {
	c.deletes++
	c.data = nil
	return nil
}

func newRegistrationRiskTestService(t *testing.T, settings map[string]string) (*AuthService, *registrationRiskRepo, *registrationRiskEmailCache, *turnstileVerifierSpy) {
	t.Helper()
	settings[SettingKeyRegistrationEnabled] = "true"
	// Older risk regressions exercise the combined setting explicitly. New
	// independent/default tests below supply the email setting separately.
	if _, exists := settings[SettingKeyRegistrationOverseasEmailVerifyEnabled]; !exists {
		if settings[SettingKeyRegistrationOverseasVerifyEnabled] == "false" {
			settings[SettingKeyRegistrationOverseasEmailVerifyEnabled] = "false"
		} else {
			settings[SettingKeyRegistrationOverseasEmailVerifyEnabled] = "true"
		}
	}
	settings[SettingKeyCaptchaScenePolicy] = `{"provider":"turnstile","register":false,"login":false,"forgot_password":false}`
	settings[SettingKeyTurnstileSecretKey] = "fixture"
	settings[SettingKeyTurnstileSiteKey] = "fixture-site-key"
	base := &userRepoStub{nextID: 1}
	repo := &registrationRiskRepo{userRepoStub: base, active: make(map[string]bool)}
	cache := &registrationRiskEmailCache{emailCacheStub: &emailCacheStub{}}
	// The legacy fixture deliberately disables both switches; restore their missing
	// state if this test wants to exercise the upgrade default.
	_, overseasSet := settings[SettingKeyRegistrationOverseasVerifyEnabled]
	_, repeatSet := settings[SettingKeyRegistrationRepeatIPVerifyEnabled]
	svc := newAuthService(base, settings, cache, nil)
	if !overseasSet {
		delete(settings, SettingKeyRegistrationOverseasVerifyEnabled)
	}
	if !repeatSet {
		delete(settings, SettingKeyRegistrationRepeatIPVerifyEnabled)
	}
	svc.userRepo = repo
	svc.refreshTokenCache = &refreshTokenCacheStub{}
	verifier := &turnstileVerifierSpy{}
	svc.turnstileService = NewTurnstileService(svc.settingService, verifier)
	return svc, repo, cache, verifier
}

func TestRegistrationRiskDomesticFirstAndRepeatRequireRealDoubleProof(t *testing.T) {
	svc, repo, cache, verifier := newRegistrationRiskTestService(t, map[string]string{})
	ctx := WithRegistrationNetwork(context.Background(), RegistrationNetwork{IP: "::ffff:192.0.2.1", Country: "CN"})
	token, first, err := svc.Register(ctx, "first@example.com", "password")
	require.NoError(t, err)
	require.NotEmpty(t, token)
	require.NotNil(t, first)
	require.Equal(t, "192.0.2.1", repo.lastIP)
	require.True(t, repo.lastEnabled)
	require.False(t, repo.lastDual)
	require.Zero(t, repo.historyReads)
	require.Zero(t, cache.gets)
	token, second, err := svc.Register(ctx, "second@example.com", "password")
	require.ErrorIs(t, err, ErrRegistrationVerificationRequired)
	require.Empty(t, token)
	require.Nil(t, second)
	require.Len(t, repo.created, 1)
	require.Zero(t, repo.historyReads)

	cache.data = &VerificationCodeData{Code: "123456", ExpiresAt: time.Now().Add(time.Minute)}
	_, _, err = svc.RegisterWithVerification(ctx, "second@example.com", "password", "123456", "", "", "")
	require.ErrorIs(t, err, ErrRegistrationVerificationRequired, "valid old code is not a real human verification")
	require.Len(t, repo.created, 1)

	// This uses the original async email queue but does not start a worker or contact SMTP.
	svc.emailQueueService = &EmailQueueService{taskChan: make(chan EmailTask, 1)}
	_, err = svc.SendRegistrationVerifyCodeAsync(ctx, "second@example.com", CaptchaProof{}, "192.0.2.1")
	require.ErrorIs(t, err, ErrRegistrationVerificationRequired)
	require.Empty(t, svc.emailQueueService.taskChan)
	_, err = svc.SendRegistrationVerifyCodeAsync(ctx, "second@example.com", CaptchaProof{TurnstileToken: "once"}, "192.0.2.1")
	require.NoError(t, err)
	require.Equal(t, 2, repo.historyReads)
	require.Equal(t, 1, verifier.called)
	task := <-svc.emailQueueService.taskChan
	require.True(t, task.RegistrationHumanVerified)
	cache.data = &VerificationCodeData{Code: "654321", RegistrationHumanVerified: task.RegistrationHumanVerified, ExpiresAt: time.Now().Add(time.Minute)}
	_, _, err = svc.RegisterWithVerification(ctx, "second@example.com", "password", "wrong", "", "", "")
	require.ErrorIs(t, err, ErrInvalidVerifyCode)
	require.Len(t, repo.created, 1)
	_, second, err = svc.RegisterWithVerification(ctx, "second@example.com", "password", "654321", "", "", "")
	require.NoError(t, err)
	require.NotNil(t, second)
	require.True(t, repo.lastDual)
	require.Equal(t, 1, verifier.called, "should not consume the same challenge again")
	require.Len(t, repo.created, 2)
}

func TestRegistrationRiskIndependentSwitchesAndUnknownNetwork(t *testing.T) {
	for _, tc := range []struct {
		name, human, email, repeat, mode string
		network                          RegistrationNetwork
		tracked                          bool
	}{
		{"default overseas", "", "", "", "captcha", RegistrationNetwork{IP: "192.0.2.1", Country: "JP"}, true},
		{"default unknown", "", "", "", "both", RegistrationNetwork{}, false},
		{"unknown location reliable IP", "", "", "", "captcha", RegistrationNetwork{IP: "192.0.2.1"}, true},
		{"repeat only unknown", "false", "false", "true", "both", RegistrationNetwork{}, false},
		{"repeat only overseas first", "false", "false", "true", "", RegistrationNetwork{IP: "192.0.2.1", Country: "JP"}, true},
		{"email only", "false", "true", "false", "email", RegistrationNetwork{IP: "192.0.2.1", Country: "JP"}, false},
		{"both overseas", "true", "true", "false", "both", RegistrationNetwork{IP: "192.0.2.1", Country: "JP"}, false},
		{"overseas only domestic", "true", "true", "false", "", RegistrationNetwork{IP: "192.0.2.1", Country: "CN"}, false},
		{"invalid human fail closed", "invalid", "false", "false", "captcha", RegistrationNetwork{IP: "192.0.2.1", Country: "JP"}, false},
		{"invalid email fail closed", "false", "invalid", "false", "email", RegistrationNetwork{IP: "192.0.2.1", Country: "JP"}, false},
		{"all disabled", "false", "false", "false", "", RegistrationNetwork{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := map[string]string{}
			if tc.human != "" {
				settings[SettingKeyRegistrationOverseasVerifyEnabled] = tc.human
			}
			if tc.email != "" {
				settings[SettingKeyRegistrationOverseasEmailVerifyEnabled] = tc.email
			}
			if tc.repeat != "" {
				settings[SettingKeyRegistrationRepeatIPVerifyEnabled] = tc.repeat
			}
			svc, repo, cache, verifier := newRegistrationRiskTestService(t, settings)
			if tc.email == "" {
				delete(settings, SettingKeyRegistrationOverseasEmailVerifyEnabled)
			}
			ctx := WithRegistrationNetwork(context.Background(), tc.network)
			_, user, err := svc.Register(ctx, "signup@example.com", "password")
			if tc.mode != "" {
				require.Equal(t, tc.mode, RegistrationVerificationMode(err))
				require.Nil(t, user)
				require.Empty(t, repo.created)
			} else {
				require.NoError(t, err)
				require.NotNil(t, user)
				require.Equal(t, tc.tracked, repo.lastEnabled)
			}
			require.Zero(t, repo.historyReads)
			require.Zero(t, cache.gets)
			require.Zero(t, verifier.called)
		})
	}
}

func TestRegistrationRiskOverseasDefaultAndRepeat(t *testing.T) {
	settings := map[string]string{SettingKeyRegistrationOverseasEmailVerifyEnabled: "false"}
	svc, repo, cache, verifier := newRegistrationRiskTestService(t, settings)
	ctx := WithRegistrationNetwork(context.Background(), RegistrationNetwork{IP: "192.0.2.2", Country: "JP"})
	input := OAuthRegistrationCaptcha{Proof: CaptchaProof{TurnstileToken: "fixture"}}
	verifier.result = &TurnstileVerifyResponse{Success: false}
	_, rejected, err := svc.RegisterWithVerification(ctx, "first@example.com", "password", "", "", "", "", input)
	require.ErrorIs(t, err, ErrTurnstileVerificationFailed)
	require.Nil(t, rejected)
	require.Empty(t, repo.created)
	require.Zero(t, cache.gets)
	verifier.result = nil
	verifier.called = 0
	_, first, err := svc.RegisterWithVerification(ctx, "first@example.com", "password", "", "", "", "", input)
	require.NoError(t, err)
	require.NotNil(t, first)
	require.False(t, repo.lastDual)
	require.Zero(t, cache.gets)
	require.Equal(t, 1, verifier.called)
	_, second, err := svc.RegisterWithVerification(ctx, "second@example.com", "password", "", "", "", "", OAuthRegistrationCaptcha{Proof: CaptchaProof{TurnstileToken: "second-fixture"}})
	require.ErrorIs(t, err, ErrRegistrationVerificationRequired)
	require.Nil(t, second)
	require.Len(t, repo.created, 1)
	require.Zero(t, repo.historyReads)
	cache.data = &VerificationCodeData{Code: "123456", RegistrationHumanVerified: true}
	_, second, err = svc.RegisterWithVerification(ctx, "second@example.com", "password", "123456", "", "", "")
	require.NoError(t, err)
	require.NotNil(t, second)
	require.True(t, repo.lastDual)
	require.Equal(t, 2, verifier.called)
}

func TestRegistrationRiskOverseasEmailOnlyAndUnrelatedDomesticCode(t *testing.T) {
	settings := map[string]string{SettingKeyRegistrationOverseasVerifyEnabled: "false", SettingKeyRegistrationOverseasEmailVerifyEnabled: "true", SettingKeyRegistrationRepeatIPVerifyEnabled: "false"}
	svc, _, cache, verifier := newRegistrationRiskTestService(t, settings)
	svc.turnstileService = nil
	ctx := WithRegistrationNetwork(context.Background(), RegistrationNetwork{IP: "192.0.2.2", Country: "JP"})
	cache.data = &VerificationCodeData{Code: "123456"}
	_, first, err := svc.RegisterWithVerification(ctx, "first@example.com", "password", "123456", "", "", "")
	require.NoError(t, err)
	require.NotNil(t, first)
	require.Equal(t, 1, cache.deletes)
	require.Zero(t, verifier.called)
	ctx = WithRegistrationNetwork(context.Background(), RegistrationNetwork{IP: "192.0.2.3", Country: "CN"})
	_, second, err := svc.RegisterWithVerification(ctx, "second@example.com", "password", "irrelevant", "", "", "")
	require.NoError(t, err)
	require.NotNil(t, second)
	require.Equal(t, 1, cache.gets)
	require.Zero(t, verifier.called)
}

func TestRegistrationRiskEmailOnlyReusesExistingGlobalHumanProof(t *testing.T) {
	settings := map[string]string{SettingKeyRegistrationOverseasVerifyEnabled: "false", SettingKeyRegistrationOverseasEmailVerifyEnabled: "true", SettingKeyRegistrationRepeatIPVerifyEnabled: "false"}
	svc, _, cache, verifier := newRegistrationRiskTestService(t, settings)
	settings[SettingKeyCaptchaScenePolicy] = `{"provider":"turnstile","register":true,"login":false,"forgot_password":false}`
	ctx := WithRegistrationNetwork(context.Background(), RegistrationNetwork{IP: "192.0.2.7", Country: "JP"})
	cache.data = &VerificationCodeData{Code: "123456", RegistrationHumanVerified: true}
	_, user, err := svc.RegisterWithVerification(ctx, "target@example.com", "password", "123456", "", "", "")
	require.NoError(t, err)
	require.NotNil(t, user)
	require.Equal(t, 1, cache.deletes)
	require.Zero(t, verifier.called)
}

func TestRegistrationRiskEmailOnlySendPreservesRepeatProtection(t *testing.T) {
	settings := map[string]string{SettingKeyRegistrationOverseasVerifyEnabled: "false", SettingKeyRegistrationOverseasEmailVerifyEnabled: "true", SettingKeyRegistrationRepeatIPVerifyEnabled: "true"}
	svc, repo, _, verifier := newRegistrationRiskTestService(t, settings)
	svc.emailQueueService = &EmailQueueService{taskChan: make(chan EmailTask, 1)}
	ctx := WithRegistrationNetwork(context.Background(), RegistrationNetwork{IP: "192.0.2.8", Country: "JP"})
	_, err := svc.SendRegistrationVerifyCodeAsync(ctx, "first@example.com", CaptchaProof{}, "192.0.2.8")
	require.NoError(t, err)
	require.Equal(t, 1, repo.historyReads)
	require.False(t, (<-svc.emailQueueService.taskChan).RegistrationHumanVerified)
	require.Zero(t, verifier.called)
	repo.active["192.0.2.8"] = true
	_, err = svc.SendRegistrationVerifyCodeAsync(ctx, "second@example.com", CaptchaProof{}, "192.0.2.8")
	require.ErrorIs(t, err, ErrRegistrationVerificationRequired)
	require.Equal(t, 2, repo.historyReads)
	require.Empty(t, svc.emailQueueService.taskChan)
	_, err = svc.SendRegistrationVerifyCodeAsync(ctx, "second@example.com", CaptchaProof{TurnstileToken: "fixture"}, "192.0.2.8")
	require.NoError(t, err)
	require.Equal(t, 3, repo.historyReads)
	require.True(t, (<-svc.emailQueueService.taskChan).RegistrationHumanVerified)
	require.Equal(t, 1, verifier.called)
}

func TestRegistrationRiskOverseasCaptchaOnlyOAuthCreation(t *testing.T) {
	ctx := WithRegistrationNetwork(context.Background(), RegistrationNetwork{IP: "192.0.2.9", Country: "JP"})
	for _, provider := range []string{"linuxdo", "oidc", "wechat", "dingtalk", "google", "github"} {
		t.Run(provider, func(t *testing.T) {
			svc, repo, cache, verifier := newRegistrationRiskTestService(t, map[string]string{SettingKeyRegistrationOverseasEmailVerifyEnabled: "false"})
			input := OAuthRegistrationCaptcha{Proof: CaptchaProof{TurnstileToken: "fixture"}}
			var user *User
			var err error
			if provider == "google" || provider == "github" {
				_, user, err = svc.RegisterVerifiedOAuthEmailAccount(ctx, "target@example.com", "password", "", provider, input)
			} else if provider == "oidc" {
				user, err = svc.createEmailOAuthUser(ctx, "target@example.com", "verified", provider, "", "", input)
			} else {
				_, user, err = svc.LoginOrRegisterOAuthWithTokenPairAndPromoCode(ctx, "target@example.com", "new", "", "", "", provider, input)
			}
			require.NoError(t, err)
			require.NotNil(t, user)
			require.False(t, repo.lastDual)
			require.Zero(t, cache.gets)
			require.Equal(t, 1, verifier.called)
		})
	}
}

func TestRegistrationRiskLegacyGlobalEmailCodeCompatibility(t *testing.T) {
	for _, risk := range []string{"false", "true"} {
		t.Run(risk, func(t *testing.T) {
			settings := map[string]string{SettingKeyEmailVerifyEnabled: "true", SettingKeyRegistrationOverseasVerifyEnabled: risk, SettingKeyRegistrationRepeatIPVerifyEnabled: risk}
			svc, repo, cache, verifier := newRegistrationRiskTestService(t, settings)
			settings[SettingKeyCaptchaScenePolicy] = `{"provider":"turnstile","register":true,"login":false,"forgot_password":false}`
			ctx := WithRegistrationNetwork(context.Background(), RegistrationNetwork{IP: "192.0.2.1", Country: "CN"})
			cache.data = &VerificationCodeData{Code: "123456"} // old JSON has no marker
			_, user, err := svc.RegisterWithVerification(ctx, "oldflow@example.com", "password", "123456", "", "", "")
			require.NoError(t, err)
			require.NotNil(t, user)
			require.Zero(t, verifier.called)
			require.False(t, repo.lastDual)
		})
	}
}

func TestRegistrationRiskAllActualCreationServicesAndExistingLogin(t *testing.T) {
	const email = "new@example.com"
	ctx := WithRegistrationNetwork(context.Background(), RegistrationNetwork{IP: "192.0.2.1", Country: "JP"})
	for _, entry := range []struct {
		name string
		run  func(*AuthService) (*User, error)
	}{
		{"ordinary", func(s *AuthService) (*User, error) { _, u, e := s.Register(ctx, email, "password"); return u, e }},
		{"legacy", func(s *AuthService) (*User, error) { _, u, e := s.LoginOrRegisterOAuth(ctx, email, "new"); return u, e }},
		{"linuxdo", func(s *AuthService) (*User, error) {
			_, u, e := s.LoginOrRegisterOAuthWithTokenPair(ctx, email, "new", "", "", "linuxdo")
			return u, e
		}},
		{"wechat", func(s *AuthService) (*User, error) {
			_, u, e := s.LoginOrRegisterOAuthWithTokenPair(ctx, email, "new", "", "", "wechat")
			return u, e
		}},
		{"dingtalk", func(s *AuthService) (*User, error) {
			_, u, e := s.LoginOrRegisterOAuthWithTokenPair(ctx, email, "new", "", "", "dingtalk")
			return u, e
		}},
		{"oidc verified", func(s *AuthService) (*User, error) { return s.createEmailOAuthUser(ctx, email, "new", "oidc", "", "") }},
		{"google", func(s *AuthService) (*User, error) {
			_, u, e := s.RegisterVerifiedOAuthEmailAccount(ctx, email, "password", "", "google")
			return u, e
		}},
		{"github", func(s *AuthService) (*User, error) {
			_, u, e := s.RegisterVerifiedOAuthEmailAccount(ctx, email, "password", "", "github")
			return u, e
		}},
		{"pending real email", func(s *AuthService) (*User, error) {
			_, u, e := s.RegisterOAuthEmailAccount(ctx, email, "password", "123456", "", "linuxdo")
			return u, e
		}},
	} {
		t.Run(entry.name, func(t *testing.T) {
			svc, repo, cache, verifier := newRegistrationRiskTestService(t, map[string]string{})
			cache.data = &VerificationCodeData{Code: "123456"}
			user, err := entry.run(svc)
			require.ErrorIs(t, err, ErrRegistrationVerificationRequired)
			require.Nil(t, user)
			require.Empty(t, repo.created)
			require.Zero(t, repo.historyReads)
			require.Zero(t, verifier.called)
		})
	}

	svc, repo, _, _ := newRegistrationRiskTestService(t, map[string]string{})
	hash, err := svc.HashPassword("password")
	require.NoError(t, err)
	repo.user = &User{ID: 1, Email: email, Username: "new", PasswordHash: hash, Role: RoleUser, Status: StatusActive}
	settings := svc.settingService.settingRepo.(*settingRepoStub)
	settings.err = errors.New("registration settings unavailable")
	before := settings.getMultipleCalls
	_, user, err := svc.Login(ctx, email, "password")
	require.NoError(t, err)
	require.NotNil(t, user)
	_, user, err = svc.LoginOrRegisterOAuth(ctx, email, "new")
	require.NoError(t, err)
	require.NotNil(t, user)
	_, user, err = svc.LoginOrRegisterOAuthWithTokenPair(ctx, email, "new", "", "", "linuxdo")
	require.NoError(t, err)
	require.NotNil(t, user)
	require.Equal(t, before, settings.getMultipleCalls)
	require.Zero(t, repo.historyReads)
}

func TestRegistrationRiskUnavailableVerifierAndHistory(t *testing.T) {
	svc, repo, _, verifier := newRegistrationRiskTestService(t, map[string]string{})
	ctx := WithRegistrationNetwork(context.Background(), RegistrationNetwork{IP: "192.0.2.1", Country: "JP"})
	verifier.err = errors.New("verification upstream unavailable")
	_, err := svc.SendRegistrationVerifyCodeAsync(ctx, "new@example.com", CaptchaProof{TurnstileToken: "once"}, "192.0.2.1")
	require.ErrorIs(t, err, ErrRegistrationVerificationUnavailable)
	require.Zero(t, repo.historyReads)
	ctx = WithRegistrationNetwork(context.Background(), RegistrationNetwork{IP: "192.0.2.1", Country: "CN"})
	repo.readErr = errors.New("history unavailable")
	_, err = svc.SendRegistrationVerifyCodeAsync(ctx, "new@example.com", CaptchaProof{}, "192.0.2.1")
	require.ErrorIs(t, err, ErrRegistrationVerificationUnavailable)
	require.Equal(t, 1, repo.historyReads)
}

func TestRegistrationRiskThirdPartyVerifiedEmailStillNeedsLocalCodeAndHuman(t *testing.T) {
	ctx := WithRegistrationNetwork(context.Background(), RegistrationNetwork{IP: "192.0.2.9", Country: "JP"})
	for _, entry := range []struct {
		name string
		run  func(*AuthService, string) (*User, error)
	}{
		{"oidc verified", func(s *AuthService, email string) (*User, error) {
			return s.createEmailOAuthUser(ctx, email, "verified", "oidc", "", "", OAuthRegistrationCaptcha{EmailCode: "123456"})
		}},
		{"github verified", func(s *AuthService, email string) (*User, error) {
			_, u, e := s.RegisterVerifiedOAuthEmailAccount(ctx, email, "password", "", "github", OAuthRegistrationCaptcha{EmailCode: "123456"})
			return u, e
		}},
		{"google verified", func(s *AuthService, email string) (*User, error) {
			_, u, e := s.RegisterVerifiedOAuthEmailAccount(ctx, email, "password", "", "google", OAuthRegistrationCaptcha{EmailCode: "123456"})
			return u, e
		}},
		{"real email converted", func(s *AuthService, email string) (*User, error) {
			_, u, e := s.RegisterOAuthEmailAccount(ctx, email, "password", "123456", "", "linuxdo", OAuthRegistrationCaptcha{RiskEmailConversion: true, Username: "converted"})
			return u, e
		}},
	} {
		t.Run(entry.name, func(t *testing.T) {
			svc, repo, cache, verifier := newRegistrationRiskTestService(t, map[string]string{SettingKeyDefaultUserRPMLimit: "42"})
			cache.issuedTo = "other@example.com"
			cache.data = &VerificationCodeData{Code: "123456", RegistrationHumanVerified: true}
			user, err := entry.run(svc, "target@example.com")
			require.ErrorIs(t, err, ErrInvalidVerifyCode)
			require.Nil(t, user)
			require.Empty(t, repo.created)
			cache.issuedTo = "target@example.com"
			user, err = entry.run(svc, "target@example.com")
			require.NoError(t, err)
			require.NotNil(t, user)
			require.True(t, repo.lastEnabled)
			require.True(t, repo.lastDual)
			require.Equal(t, 42, user.RPMLimit)
			if entry.name == "real email converted" {
				require.Equal(t, "converted", user.Username)
			}
			require.Zero(t, repo.historyReads)
			require.Zero(t, verifier.called)
		})
	}
}

func TestRegistrationRiskQueueWorkerPersistsRealVerificationMarker(t *testing.T) {
	svc, _, cache, _ := newRegistrationRiskTestService(t, map[string]string{})
	queue := &EmailQueueService{emailService: svc.emailService, taskChan: make(chan EmailTask, 1)}
	require.NoError(t, queue.enqueueRegistrationVerifyCode("target@example.com", "Sub2API", true))
	// No SMTP host configured: the original worker stores the generated code,
	// then fails locally while reading SMTP config. No external call is made.
	queue.processTask(0, <-queue.taskChan)
	require.NotNil(t, cache.data)
	require.True(t, cache.data.RegistrationHumanVerified)
	marker, err := svc.emailService.verifyRegistrationCode(context.Background(), "target@example.com", cache.data.Code)
	require.NoError(t, err)
	require.True(t, marker)
	// An ordinary non-registration email task must not set the registration marker.
	require.NoError(t, queue.EnqueueVerifyCode("target@example.com", "Sub2API"))
	queue.processTask(0, <-queue.taskChan)
	require.NotNil(t, cache.data)
	require.False(t, cache.data.RegistrationHumanVerified)
}

func TestRegistrationRiskUsesSelectedProviderWhenGlobalRegisterSceneIsOff(t *testing.T) {
	settings := map[string]string{}
	for k, v := range tencentCaptchaSettings() {
		settings[k] = v
	}
	for k, v := range aliyunEnabledSettings() {
		settings[k] = v
	}
	svc, repo, _, turnstile := newRegistrationRiskTestService(t, settings)
	tencent := &tencentCaptchaVerifierStub{response: &TencentCaptchaVerifyResponse{CaptchaCode: 1}}
	aliyun := &aliyunVerifierSpy{}
	svc.SetTencentCaptchaService(NewTencentCaptchaService(svc.settingService, tencent))
	svc.SetAliyunCaptchaService(NewAliyunCaptchaService(svc.settingService, aliyun))
	svc.emailQueueService = &EmailQueueService{taskChan: make(chan EmailTask, 1)}
	ctx := WithRegistrationNetwork(context.Background(), RegistrationNetwork{IP: "192.0.2.10", Country: "JP"})
	settings[SettingKeyCaptchaScenePolicy] = `{"provider":"tencent","register":false,"login":false,"forgot_password":false}`
	_, err := svc.SendRegistrationVerifyCodeAsync(ctx, "tencent@example.com", CaptchaProof{TencentTicket: "fixture-ticket", TencentRandstr: "fixture-randstr"}, "192.0.2.10")
	require.NoError(t, err)
	task := <-svc.emailQueueService.taskChan
	require.True(t, task.RegistrationHumanVerified)
	require.Equal(t, 1, tencent.calls)
	require.Zero(t, aliyun.called)
	settings[SettingKeyCaptchaScenePolicy] = `{"provider":"aliyun","register":false,"login":false,"forgot_password":false}`
	_, err = svc.SendRegistrationVerifyCodeAsync(ctx, "aliyun@example.com", CaptchaProof{TurnstileToken: "fixture-param"}, "192.0.2.10")
	require.NoError(t, err)
	task = <-svc.emailQueueService.taskChan
	require.True(t, task.RegistrationHumanVerified)
	require.Equal(t, 1, tencent.calls)
	require.Equal(t, 1, aliyun.called)
	require.Zero(t, turnstile.called)
	require.Zero(t, repo.historyReads)
	// In legacy mode conflicting providers must not permit overseas registration.
	delete(settings, SettingKeyCaptchaScenePolicy)
	_, err = svc.SendRegistrationVerifyCodeAsync(ctx, "conflict@example.com", CaptchaProof{TurnstileToken: "fixture-param"}, "192.0.2.10")
	require.ErrorIs(t, err, ErrRegistrationVerificationUnavailable)
	require.Empty(t, svc.emailQueueService.taskChan)
}

func TestRegistrationRiskOldOAuthGlobalChallengeCannotBeReplacedByCodeMarker(t *testing.T) {
	for _, risk := range []string{"false", "true"} {
		t.Run(risk, func(t *testing.T) {
			settings := map[string]string{SettingKeyRegistrationOverseasVerifyEnabled: risk, SettingKeyRegistrationRepeatIPVerifyEnabled: risk}
			svc, repo, cache, verifier := newRegistrationRiskTestService(t, settings)
			settings[SettingKeyCaptchaScenePolicy] = `{"provider":"turnstile","register":true,"login":false,"forgot_password":false}`
			ctx := WithRegistrationNetwork(context.Background(), RegistrationNetwork{IP: "192.0.2.11", Country: "CN"})
			cache.data = &VerificationCodeData{Code: "123456", RegistrationHumanVerified: true}
			// A marker from the earlier send cannot satisfy the old standalone
			// OAuth final captcha gate, even with both new switches switched off.
			_, user, err := svc.RegisterOAuthEmailAccount(ctx, "target@example.com", "password", "123456", "", "linuxdo")
			require.ErrorIs(t, err, ErrTurnstileVerificationFailed)
			require.Nil(t, user)
			require.Zero(t, cache.gets)
			require.Zero(t, cache.increments)
			require.Zero(t, cache.deletes)
			require.Empty(t, repo.created)
			_, user, err = svc.RegisterOAuthEmailAccount(ctx, "target@example.com", "password", "123456", "", "linuxdo", OAuthRegistrationCaptcha{Proof: CaptchaProof{TurnstileToken: "fresh"}})
			require.NoError(t, err)
			require.NotNil(t, user)
			require.Equal(t, 1, cache.gets)
			require.Equal(t, 1, cache.increments)
			require.Equal(t, 1, cache.deletes)
			require.Equal(t, 1, verifier.called)
			require.Zero(t, repo.historyReads)
		})
	}
}

func TestRegistrationRiskOldVerifiedOAuthGlobalChallengeRemainsIndependent(t *testing.T) {
	svc, repo, cache, verifier := newRegistrationRiskTestService(t, map[string]string{})
	settings := svc.settingService.settingRepo.(*settingRepoStub).values
	settings[SettingKeyCaptchaScenePolicy] = `{"provider":"turnstile","register":true,"login":false,"forgot_password":false}`
	ctx := WithRegistrationNetwork(context.Background(), RegistrationNetwork{IP: "192.0.2.12", Country: "CN"})
	cache.data = &VerificationCodeData{Code: "123456", RegistrationHumanVerified: true}
	_, user, err := svc.RegisterVerifiedOAuthEmailAccount(ctx, "target@example.com", "password", "", "google", OAuthRegistrationCaptcha{EmailCode: "123456"})
	require.ErrorIs(t, err, ErrOAuthRegistrationCaptchaRequired)
	require.Nil(t, user)
	require.Zero(t, cache.gets)
	require.Zero(t, cache.deletes)
	require.Empty(t, repo.created)
	_, user, err = svc.RegisterVerifiedOAuthEmailAccount(ctx, "target@example.com", "password", "", "google", OAuthRegistrationCaptcha{EmailCode: "123456", Proof: CaptchaProof{TurnstileToken: "fresh"}})
	require.NoError(t, err)
	require.NotNil(t, user)
	require.Equal(t, 1, verifier.called)
	require.Equal(t, 1, cache.gets)
	require.Equal(t, 1, cache.increments)
	require.Equal(t, 1, cache.deletes)
	require.Zero(t, repo.historyReads)
}

func TestRegistrationRiskMissingHumanProofDoesNotConsumeValidEmailCode(t *testing.T) {
	svc, repo, cache, verifier := newRegistrationRiskTestService(t, map[string]string{})
	ctx := WithRegistrationNetwork(context.Background(), RegistrationNetwork{IP: "192.0.2.13", Country: "JP"})
	cache.data = &VerificationCodeData{Code: "123456"}
	_, user, err := svc.RegisterWithVerification(ctx, "target@example.com", "password", "123456", "", "", "")
	require.ErrorIs(t, err, ErrRegistrationVerificationRequired)
	require.Nil(t, user)
	require.NotNil(t, cache.data)
	require.Equal(t, 1, cache.gets)
	require.Equal(t, 1, cache.increments)
	require.Zero(t, cache.deletes)
	require.Zero(t, verifier.called)
	verifier.result = &TurnstileVerifyResponse{Success: false}
	_, user, err = svc.RegisterWithVerification(ctx, "target@example.com", "password", "123456", "", "", "", OAuthRegistrationCaptcha{Proof: CaptchaProof{TurnstileToken: "invalid"}})
	require.ErrorIs(t, err, ErrTurnstileVerificationFailed)
	require.Nil(t, user)
	require.NotNil(t, cache.data)
	require.Zero(t, cache.deletes)
	verifier.result = &TurnstileVerifyResponse{Success: true}
	_, user, err = svc.RegisterWithVerification(ctx, "target@example.com", "password", "123456", "", "", "", OAuthRegistrationCaptcha{Proof: CaptchaProof{TurnstileToken: "fresh"}})
	require.NoError(t, err)
	require.NotNil(t, user)
	require.Equal(t, 3, cache.gets)
	require.Equal(t, 3, cache.increments)
	require.Equal(t, 1, cache.deletes)
	require.Equal(t, 2, verifier.called)
	require.True(t, repo.lastDual)
}

func TestRegistrationRiskCurrentProviderMustBeUsableEvenWithMarkedCode(t *testing.T) {
	svc, repo, cache, verifier := newRegistrationRiskTestService(t, map[string]string{})
	settings := svc.settingService.settingRepo.(*settingRepoStub).values
	delete(settings, SettingKeyTurnstileSiteKey) // No browser widget can issue a new challenge.
	ctx := WithRegistrationNetwork(context.Background(), RegistrationNetwork{IP: "192.0.2.14", Country: "JP"})
	cache.data = &VerificationCodeData{Code: "123456", RegistrationHumanVerified: true}
	_, _, err := svc.RegisterWithVerification(ctx, "target@example.com", "password", "123456", "", "", "")
	require.ErrorIs(t, err, ErrRegistrationVerificationUnavailable)
	require.Zero(t, cache.gets)
	require.Zero(t, cache.deletes)
	require.Empty(t, repo.created)
	_, err = svc.SendRegistrationVerifyCodeAsync(ctx, "target@example.com", CaptchaProof{TurnstileToken: "fixture"}, "192.0.2.14")
	require.ErrorIs(t, err, ErrRegistrationVerificationUnavailable)
	require.Zero(t, verifier.called)
	ctx = WithRegistrationNetwork(context.Background(), RegistrationNetwork{IP: "192.0.2.14", Country: "CN"})
	_, user, err := svc.RegisterWithVerification(ctx, "first@example.com", "password", "123456", "", "", "")
	require.NoError(t, err)
	require.NotNil(t, user)
	require.False(t, repo.lastDual)
	_, user, err = svc.RegisterWithVerification(ctx, "target@example.com", "password", "123456", "", "", "")
	require.ErrorIs(t, err, ErrRegistrationVerificationUnavailable)
	require.Nil(t, user)
	require.Len(t, repo.created, 1)
	require.Zero(t, repo.historyReads)
	require.Zero(t, cache.deletes)
	require.Zero(t, verifier.called)
}

func TestRegistrationRiskSinglePolicyBatchAndNoDuplicateVerificationIO(t *testing.T) {
	svc, repo, cache, verifier := newRegistrationRiskTestService(t, map[string]string{})
	settings := svc.settingService.settingRepo.(*settingRepoStub)
	ctx := WithRegistrationNetwork(context.Background(), RegistrationNetwork{IP: "192.0.2.15", Country: "CN"})
	_, _, err := svc.Register(ctx, "first@example.com", "password")
	require.NoError(t, err)
	require.Equal(t, 1, settings.riskPolicyReads)
	require.Zero(t, settings.riskPolicySingleReads)
	require.Zero(t, repo.historyReads)
	require.Zero(t, cache.gets)
	require.Zero(t, verifier.called)
	_, _, err = svc.Register(ctx, "second@example.com", "password")
	require.ErrorIs(t, err, ErrRegistrationVerificationRequired)
	require.Equal(t, 2, settings.riskPolicyReads)
	require.Zero(t, repo.historyReads)
	svc.emailQueueService = &EmailQueueService{emailService: svc.emailService, taskChan: make(chan EmailTask, 1)}
	_, err = svc.SendRegistrationVerifyCodeAsync(ctx, "second@example.com", CaptchaProof{TurnstileToken: "once"}, "192.0.2.15")
	require.NoError(t, err)
	require.Equal(t, 3, settings.riskPolicyReads)
	require.Equal(t, 1, repo.historyReads)
	require.Equal(t, 1, verifier.called)
	svc.emailQueueService.processTask(0, <-svc.emailQueueService.taskChan)
	require.Equal(t, 1, cache.gets, "send uses existing single cooldown cache lookup")
	require.Equal(t, 1, cache.sets)
	require.NotNil(t, cache.data)
	_, user, err := svc.RegisterWithVerification(ctx, "second@example.com", "password", cache.data.Code, "", "", "")
	require.NoError(t, err)
	require.NotNil(t, user)
	require.Equal(t, 4, settings.riskPolicyReads)
	require.Zero(t, settings.riskPolicySingleReads)
	require.Equal(t, 1, repo.historyReads)
	require.Equal(t, 2, cache.gets, "final validation uses the original code lookup only")
	require.Equal(t, 1, cache.increments)
	require.Equal(t, 1, cache.sets)
	require.Equal(t, 1, cache.deletes)
	require.Equal(t, 1, verifier.called)
	require.True(t, repo.lastDual)
}

func TestRegistrationRiskOrdinaryCaptchaOnlyLateRepeatUsesExactlyTwoChallenges(t *testing.T) {
	svc, repo, cache, verifier := newRegistrationRiskTestService(t, map[string]string{})
	settings := svc.settingService.settingRepo.(*settingRepoStub)
	settings.values[SettingKeyCaptchaScenePolicy] = `{"provider":"turnstile","register":true,"login":false,"forgot_password":false}`
	ctx := WithRegistrationNetwork(context.Background(), RegistrationNetwork{IP: "192.0.2.20", Country: "CN"})
	_, first, err := svc.RegisterWithVerification(ctx, "first@example.com", "password", "", "", "", "", OAuthRegistrationCaptcha{Proof: CaptchaProof{TurnstileToken: "first"}})
	require.NoError(t, err)
	require.NotNil(t, first)
	require.Equal(t, 1, verifier.called)

	before := verifier.called
	_, second, err := svc.RegisterWithVerification(ctx, "second@example.com", "password", "", "", "", "", OAuthRegistrationCaptcha{Proof: CaptchaProof{TurnstileToken: "initial-repeat"}})
	require.ErrorIs(t, err, ErrRegistrationVerificationRequired)
	require.Nil(t, second)
	require.Equal(t, before+1, verifier.called, "the first submission consumes the original standalone challenge")
	require.Zero(t, repo.historyReads)
	require.Zero(t, cache.gets)

	svc.emailQueueService = &EmailQueueService{emailService: svc.emailService, taskChan: make(chan EmailTask, 1)}
	_, err = svc.SendRegistrationVerifyCodeAsync(ctx, "second@example.com", CaptchaProof{TurnstileToken: "send-code"}, "192.0.2.20")
	require.NoError(t, err)
	require.Equal(t, before+2, verifier.called, "sending the demanded code uses one fresh challenge")
	require.Zero(t, repo.historyReads, "the global captcha requirement already makes the history lookup unnecessary")
	svc.emailQueueService.processTask(0, <-svc.emailQueueService.taskChan)
	require.NotNil(t, cache.data)
	require.True(t, cache.data.RegistrationHumanVerified)

	_, second, err = svc.RegisterWithVerification(ctx, "second@example.com", "password", cache.data.Code, "", "", "")
	require.NoError(t, err)
	require.NotNil(t, second)
	require.Equal(t, before+2, verifier.called, "the valid, human-verified code is not a third standalone challenge")
	require.Len(t, repo.created, 2)
	require.True(t, repo.lastDual)
	require.Zero(t, repo.historyReads)
	require.Equal(t, 4, settings.riskPolicyReads)
	require.Zero(t, settings.riskPolicySingleReads)
	require.Equal(t, 2, cache.gets)
	require.Equal(t, 1, cache.increments)
	require.Equal(t, 1, cache.deletes)
}

func TestRegistrationRiskOrdinaryCaptchaOnlyCannotReuseUnverifiedCode(t *testing.T) {
	for _, tc := range []struct {
		name                                          string
		switchesDisabled, unavailable, absent, marked bool
		enteredCode                                   string
	}{
		{name: "old unmarked code", enteredCode: "123456"},
		{name: "wrong code with marker", marked: true, enteredCode: "wrong"},
		{name: "expired code", absent: true, enteredCode: "123456"},
		{name: "risk disabled", switchesDisabled: true, marked: true, enteredCode: "123456"},
		{name: "risk provider incomplete", unavailable: true, marked: true, enteredCode: "123456"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, repo, cache, verifier := newRegistrationRiskTestService(t, map[string]string{})
			settings := svc.settingService.settingRepo.(*settingRepoStub).values
			settings[SettingKeyCaptchaScenePolicy] = `{"provider":"turnstile","register":true,"login":false,"forgot_password":false}`
			if tc.switchesDisabled {
				settings[SettingKeyRegistrationOverseasVerifyEnabled] = "false"
				settings[SettingKeyRegistrationOverseasEmailVerifyEnabled] = "false"
				settings[SettingKeyRegistrationRepeatIPVerifyEnabled] = "false"
			}
			if tc.unavailable {
				delete(settings, SettingKeyTurnstileSiteKey)
			}
			if !tc.absent {
				cache.data = &VerificationCodeData{Code: "123456", RegistrationHumanVerified: tc.marked}
			}
			ctx := WithRegistrationNetwork(context.Background(), RegistrationNetwork{IP: "192.0.2.21", Country: "CN"})
			_, user, err := svc.RegisterWithVerification(ctx, "target@example.com", "password", tc.enteredCode, "", "", "")
			require.ErrorIs(t, err, ErrTurnstileVerificationFailed)
			require.Nil(t, user)
			require.Empty(t, repo.created)
			require.Zero(t, cache.deletes, "the old captcha failure must not consume any valid email code")
			require.Zero(t, repo.historyReads)
			// With the original global challenge fulfilled, a domestic first user
			// can complete old registration even if an optional code was not usable.
			_, user, err = svc.RegisterWithVerification(ctx, "target@example.com", "password", tc.enteredCode, "", "", "", OAuthRegistrationCaptcha{Proof: CaptchaProof{TurnstileToken: "fresh"}})
			require.NoError(t, err)
			require.NotNil(t, user)
			require.Equal(t, 1, verifier.called)
			require.Len(t, repo.created, 1)
			require.Zero(t, repo.historyReads)
		})
	}
}
