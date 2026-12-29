//go:build integration && !red_old

package repository

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// One mailbox, three logins: read each account back through the same predicates
// as password login, session refresh, profile, and the main admin user table.
// The settings adapter only controls this test's registration switches. Other
// calls still read the real database so the main flow runs its own defaults.
type partnerOrdinaryRegistrationSettings struct{ service.SettingRepository }

func (p partnerOrdinaryRegistrationSettings) GetMultiple(ctx context.Context, keys []string) (map[string]string, error) {
	values, err := p.SettingRepository.GetMultiple(ctx, keys)
	if err != nil {
		return nil, err
	}
	values[service.SettingKeyRegistrationEnabled] = "true"
	values[service.SettingKeyEmailVerifyEnabled] = "false"
	values[service.SettingKeyRegistrationOverseasVerifyEnabled] = "false"
	values[service.SettingKeyRegistrationRepeatIPVerifyEnabled] = "false"
	values[service.SettingKeyRegistrationOverseasEmailVerifyEnabled] = "false"
	return values, nil
}

type testPartnerMailboxOTP struct {
	service.EmailCache
	authorized string
}

func (c *testPartnerMailboxOTP) GetVerificationCode(_ context.Context, address string) (*service.VerificationCodeData, error) {
	if c.authorized != "" && c.authorized == address {
		return &service.VerificationCodeData{Code: "123456", CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Minute)}, nil
	}
	return nil, nil
}
func (c *testPartnerMailboxOTP) DeleteVerificationCode(_ context.Context, address string) error {
	if c.authorized == address {
		c.authorized = ""
	}
	return nil
}
func (c *testPartnerMailboxOTP) IncrVerificationCodeAttempts(_ context.Context, _ string) (int, error) {
	return 1, nil
}

func TestPartnerMailboxCanRegisterOnMainAndTwoSites(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	enablePartnerCustomerRegistration(t)
	accounts := newUserRepositoryWithSQL(client, integrationDB)
	cfg := &config.Config{}
	fixture := make([]byte, 32)
	_, err := rand.Read(fixture)
	require.NoError(t, err)
	cfg.JWT.Secret = string(fixture)
	cfg.JWT.ExpireHour = 1
	sites := NewPartnerRepository(client, cfg)
	invitations := NewRedeemCodeRepository(client)
	settings := service.NewSettingService(partnerOrdinaryRegistrationSettings{NewSettingRepository(client)}, cfg)
	otp := &testPartnerMailboxOTP{}
	emailService := service.NewEmailService(nil, otp)
	auth := service.NewAuthService(client, accounts, invitations, nil, cfg, settings, emailService, nil, nil, nil, nil, nil, nil)
	mailbox := fmt.Sprintf("site-%d@example.org", time.Now().UnixNano())
	ordinary := func(email string) *service.User {
		return &service.User{Email: email, Role: service.RoleUser, Status: service.StatusActive, Concurrency: 4}
	}
	ownerA := mustCreateUser(t, client, ordinary("owner-"+mailbox))
	ownerB := mustCreateUser(t, client, ordinary(""))
	createHost := func(owner *service.User) *service.PartnerHost {
		snapshot := map[string]string{
			service.SettingKeyDefaultConcurrency: "8", service.SettingKeyDefaultUserRPMLimit: "20",
			service.SettingKeyTotpEnabled: "true", service.SettingKeyRegistrationEnabled: "true",
			service.SettingKeyRegistrationOverseasVerifyEnabled: "false",
			service.SettingKeyRegistrationRepeatIPVerifyEnabled: "false",
		}
		site, err := sites.CreateSite(ctx, owner.ID, "age", snapshot)
		require.NoError(t, err)
		return &service.PartnerHost{ID: site.ID, OwnerID: owner.ID, Enabled: true, OwnerEmail: owner.Email, Registration: snapshot}
	}
	a, b := createHost(ownerA), createHost(ownerB)
	require.NoError(t, sites.UpdateRegistration(ctx, ownerA.ID, map[string]string{service.SettingKeyDefaultUserRPMLimit: "41"}))
	saved, err := sites.ReadRegistration(ctx, ownerA.ID)
	require.NoError(t, err)
	require.Equal(t, "true", saved[service.SettingKeyTotpEnabled])
	require.Equal(t, "41", saved[service.SettingKeyDefaultUserRPMLimit])
	require.Equal(t, "true", saved[service.SettingKeyRegistrationEnabled])
	a.Registration = saved
	ctxA := service.WithPartnerHost(ctx, a)
	ctxB := service.WithPartnerHost(ctx, b)
	var ids []int64
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(ctx, "DELETE FROM redeem_codes WHERE partner_site_id IN ($1,$2)", a.ID, b.ID)
		require.NoError(t, err)
		for _, id := range ids {
			_, err := integrationDB.ExecContext(ctx, "DELETE FROM auth_identities WHERE user_id=$1", id)
			require.NoError(t, err)
			_, err = integrationDB.ExecContext(ctx, "DELETE FROM users WHERE id=$1", id)
			require.NoError(t, err)
		}
		for _, table := range []string{"partner_events", "partner_domains", "partner_sites"} {
			col := "site_id"
			if table == "partner_sites" {
				col = "id"
			}
			_, err := integrationDB.ExecContext(ctx, "DELETE FROM "+table+" WHERE "+col+" IN ($1,$2)", a.ID, b.ID)
			require.NoError(t, err)
		}
	})
	require.ErrorIs(t, accounts.CreateWithEmailAliasGuard(ctxA, ordinary(ownerA.Email)), service.ErrEmailExists)
	manager := service.NewPartnerService(sites, invitations)
	issued, err := manager.IssueInvitations(ctx, ownerA.ID, 1)
	require.NoError(t, err)
	require.Len(t, issued, 1)
	invitation := issued[0].Code
	require.Equal(t, 32, len(invitation))
	for _, outside := range []context.Context{ctx, ctxB} {
		_, err = invitations.GetByCode(outside, invitation)
		require.ErrorIs(t, err, service.ErrRedeemCodeNotFound)
	}
	a.Registration[service.SettingKeyInvitationCodeEnabled] = "true"
	scopes := []context.Context{ctxA, ctx, ctxB}
	password := func(i int) string { return fmt.Sprintf("synthetic-%d", i) }
	for i, scope := range scopes {
		localInvite := ""
		if i == 0 {
			localInvite = invitation
		}
		_, customer, err := auth.RegisterWithVerification(scope, mailbox, password(i), "", "", localInvite, "")
		require.NoError(t, err, "registration scope %d", service.PartnerSiteID(scope))
		input := customer
		if i != 1 {
			require.Equal(t, 8, input.Concurrency)
			require.Equal(t, map[int]int{0: 41, 2: 20}[i], input.RPMLimit)
		}
		ids = append(ids, input.ID)
		require.ErrorIs(t, accounts.CreateWithEmailAliasGuard(scope, ordinary(mailbox)), service.ErrEmailExists)
		require.ErrorIs(t, accounts.CreateWithEmailAliasGuard(scope, ordinary(strings.ToUpper(mailbox))), service.ErrEmailExists)
	}
	require.Len(t, map[int64]bool{ids[0]: true, ids[1]: true, ids[2]: true}, 3)
	claimed, err := invitations.GetByCode(ctxA, invitation)
	require.NoError(t, err)
	require.Equal(t, service.StatusUsed, claimed.Status)
	require.Equal(t, &ids[0], claimed.UsedBy)
	for i, scope := range scopes {
		got, err := accounts.GetByEmail(scope, mailbox)
		require.NoError(t, err)
		require.Equal(t, ids[i], got.ID)
		require.True(t, got.CheckPassword(password(i)))
		token, signedIn, err := auth.Login(scope, mailbox, password(i))
		require.NoError(t, err)
		require.Equal(t, ids[i], signedIn.ID)
		claims, err := auth.ValidateToken(token)
		require.NoError(t, err)
		require.Equal(t, service.PartnerSiteID(scope), claims.PartnerSiteID)
		auth.RecordSuccessfulLogin(scope, signedIn.ID)
		_, _, err = auth.Login(scope, mailbox, password((i+1)%len(scopes)))
		require.ErrorIs(t, err, service.ErrInvalidCredentials)
		for _, other := range scopes {
			_, err = auth.RefreshToken(other, token)
			if service.PartnerSiteID(other) == service.PartnerSiteID(scope) {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, service.ErrInvalidToken)
			}
		}
		for j, id := range ids {
			_, err = accounts.GetByID(scope, id)
			if i != j {
				require.ErrorIs(t, err, service.ErrUserNotFound)
			} else {
				require.NoError(t, err)
			}
		}
	}
	for i, id := range ids {
		var count int
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*) FROM auth_identities WHERE user_id=$1 AND provider_type='email'", id).Scan(&count))
		if i == 1 {
			require.Equal(t, 1, count)
		} else {
			require.Zero(t, count)
		}
	}
	// Password changes and token revocation follow the account ID, not the email.
	profiles := service.NewUserService(accounts, nil, nil, nil)
	changed := "changed-" + password(0)
	require.ErrorIs(t, profiles.ChangePassword(ctxB, ids[0], service.ChangePasswordRequest{CurrentPassword: password(0), NewPassword: changed}), service.ErrUserNotFound)
	require.NoError(t, profiles.ChangePassword(ctxA, ids[0], service.ChangePasswordRequest{CurrentPassword: password(0), NewPassword: changed}))
	_, _, err = auth.Login(ctxA, mailbox, password(0))
	require.ErrorIs(t, err, service.ErrInvalidCredentials)
	for i, scope := range scopes {
		credential := password(i)
		if i == 0 {
			credential = changed
		}
		_, signedIn, err := auth.Login(scope, mailbox, credential)
		require.NoError(t, err)
		require.Equal(t, ids[i], signedIn.ID)
	}
	// An owner may share an address with another site's customer, but cannot
	// turn an existing customer of their own site into their owner login.
	extra := ordinary("local-" + mailbox)
	require.NoError(t, accounts.CreateWithEmailAliasGuard(ctxA, extra))
	ids = append(ids, extra.ID)
	attemptedOwner := *ownerA
	attemptedOwner.Email = extra.Email
	require.ErrorIs(t, accounts.Update(ctx, &attemptedOwner, service.UserUpdateFields{Email: true}), service.ErrEmailExists)
	persistedOwner, err := accounts.GetByID(ctx, ownerA.ID)
	require.NoError(t, err)
	require.Equal(t, ownerA.Email, persistedOwner.Email)
	otherCustomer := ordinary(ownerA.Email)
	require.NoError(t, accounts.CreateWithEmailAliasGuard(ctxB, otherCustomer))
	ids = append(ids, otherCustomer.ID)
	probes := []string{service.EmailAliasProbeKey(service.EmailAliasDedupProbes(mailbox)[0])}
	hits, err := accounts.ListActiveUsersByEmailAliasProbeKeys(ctx, probes)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	require.Equal(t, ids[1], hits[0].ID)
	disabled, err := accounts.BatchDisableUsers(ctx, []int64{ids[0], ids[2]})
	require.NoError(t, err)
	require.Empty(t, disabled)
	mainInviter, err := (&affiliateRepository{client: client}).LookupInviter(ctx, service.InviterLookup{Email: mailbox})
	require.NoError(t, err)
	require.Equal(t, ids[1], mainInviter.ID)
	before, err := profiles.GetByID(ctx, ids[0])
	require.ErrorIs(t, err, service.ErrUserNotFound)
	require.Nil(t, before)
	// B may use A's owner address, but A's customer cannot bind it even
	// with a verification code valid for this exact site and account.
	replacement := otherCustomer.Email
	otp.authorized = fmt.Sprintf("partner:%d:%d:%s", a.ID, ids[0], strings.ToLower(replacement))
	_, err = auth.BindEmailIdentity(ctxA, ids[0], replacement, "123456", changed)
	require.ErrorIs(t, err, service.ErrEmailBlocked)
	require.Empty(t, otp.authorized)

	// Use an ordinary address for the positive case. It already belongs
	// to distinct customers on the main site and B.
	replacement = "other-" + mailbox
	otherScopes := []context.Context{ctx, ctxB}
	otherIDs := make([]int64, len(otherScopes))
	for i, scope := range otherScopes {
		u := ordinary(replacement)
		require.NoError(t, u.SetPassword(password(i+len(scopes))))
		require.NoError(t, accounts.CreateWithEmailAliasGuard(scope, u))
		ids = append(ids, u.ID)
		otherIDs[i] = u.ID
	}
	otp.authorized = fmt.Sprintf("partner:%d:%d:%s", a.ID, ids[0], strings.ToLower(replacement))
	_, err = auth.BindEmailIdentity(ctxB, ids[2], replacement, "123456", password(2))
	require.ErrorIs(t, err, service.ErrInvalidVerifyCode)
	_, err = auth.BindEmailIdentity(ctxA, ids[0], replacement, "123456", changed)
	require.NoError(t, err)
	newA, err := accounts.GetByEmail(ctxA, replacement)
	require.NoError(t, err)
	require.Equal(t, ids[0], newA.ID)
	require.Empty(t, otp.authorized)
	for i, scope := range otherScopes {
		_, existing, lookupErr := auth.Login(scope, replacement, password(i+len(scopes)))
		require.NoError(t, lookupErr)
		require.Equal(t, otherIDs[i], existing.ID)
	}
	_, rebound, err := auth.Login(ctxA, replacement, changed)
	require.NoError(t, err)
	require.Equal(t, ids[0], rebound.ID)
	_, err = accounts.GetByEmail(ctxA, mailbox)
	require.ErrorIs(t, err, service.ErrUserNotFound)
	for i, scope := range scopes {
		addr := mailbox
		if i == 0 {
			addr = replacement
		}
		account, err := accounts.GetByEmail(scope, addr)
		require.NoError(t, err)
		require.Equal(t, ids[i], account.ID)
	}
	aScope := service.PartnerScope{ActorID: ownerA.ID, SiteID: a.ID}
	require.ErrorIs(t, sites.SetCustomerState(ctx, aScope, ids[2], false, "cross site"), service.ErrUserNotFound)
	require.ErrorIs(t, sites.SetCustomerState(ctx, aScope, ids[1], false, "main"), service.ErrUserNotFound)
	require.NoError(t, sites.SetCustomerState(ctx, aScope, ids[0], false, "test hold"))
	for i, scope := range scopes {
		got, err := accounts.GetByID(scope, ids[i])
		require.NoError(t, err)
		require.Equal(t, i != 0, got.IsActive())
	}
	require.NoError(t, sites.SetCustomerState(ctx, aScope, ids[0], true, "test restored"))
	for i, id := range ids[:len(scopes)] {
		var stored sql.NullInt64
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT partner_site_id FROM users WHERE id=$1", id).Scan(&stored))
		require.Equal(t, service.PartnerSiteID(scopes[i]), stored.Int64)
		require.Equal(t, i != 1, stored.Valid)
	}
}
