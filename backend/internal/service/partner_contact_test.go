//go:build !red_old

package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// The production user repository always scopes both the read and the update.
type siteModerationUsers struct {
	*contentModerationTestUserRepo
	site int64
}

func (r *siteModerationUsers) GetByID(ctx context.Context, id int64) (*User, error) {
	if PartnerSiteID(ctx) != r.site || r.user.ID != id {
		return nil, ErrUserNotFound
	}
	return r.contentModerationTestUserRepo.GetByID(ctx, id)
}
func (r *siteModerationUsers) Update(ctx context.Context, user *User, fields UserUpdateFields) error {
	if PartnerSiteID(ctx) != r.site || r.user.ID != user.ID {
		return ErrUserNotFound
	}
	return r.contentModerationTestUserRepo.Update(ctx, user, fields)
}

type phaseFourDirectoryRepo struct {
	PartnerRepository
	row *PartnerHost
}

func (f phaseFourDirectoryRepo) FindSiteByHost(context.Context, string) (*PartnerHost, error) {
	cp := *f.row
	return &cp, nil
}

type phaseFourResetCache struct {
	EmailCache
	mailbox string
}

func (c *phaseFourResetCache) GetPasswordResetToken(_ context.Context, mailbox string) (*PasswordResetTokenData, error) {
	c.mailbox = mailbox
	return nil, ErrInvalidResetToken
}

func TestPartnerExistingCustomerPaths(t *testing.T) {
	ctx := context.Background()
	t.Run("KeepOriginalModelAddress", func(t *testing.T) {
		d, err := buildSiteDirectory(siteFixtureBindings(), "", "")
		require.NoError(t, err)
		for h, want := range map[string]string{"www.main.example": "main", "main.example": "main", "www.a.example": "101", "a.example": "101", "api.a.example": "101", "api.main.example": "main"} {
			for _, r := range []string{"/v1/responses", "/v1/messages", "/v1/models", "/v1beta/models", "/chat/completions"} {
				profile, ok := d.ResolveRequest(h, r)
				require.True(t, ok, "%s %s", h, r)
				require.Equal(t, want, profile.SiteID)
			}
		}
		for _, page := range []string{"/login", "/dashboard", "/api/v1/settings/public"} {
			_, ok := d.ResolveRequest("api.a.example", page)
			require.False(t, ok)
		}
		_, ok := d.ResolveRequest("absent.example", "/v1/models")
		require.False(t, ok)
	})
	t.Run("UnchangedAddressSurvivesNewAlias", func(t *testing.T) {
		old, err := buildSiteDirectory(siteFixtureBindings(), "", "")
		require.NoError(t, err)
		next := siteFixtureBindings()
		next[1].Web = []string{"www.a.example", "new.a.example"}
		current, err := buildSiteDirectory(next, "", "")
		require.NoError(t, err)
		h := &PartnerHost{ID: 101, Enabled: true, ToolProfile: current.ByID["101"]}
		s := NewPartnerService(phaseFourDirectoryRepo{row: h}, nil)
		row, err := s.LookupToolSite(ctx, old, "www.a.example", "")
		require.NoError(t, err, "another alias changed but www.a.example is still registered")
		require.Equal(t, current.ByID["101"].WebOrigins, row.WebOrigins)
		require.Equal(t, "https://www.a.example", row.WebOrigin)
		_, err = s.LookupToolSite(ctx, old, "a.example", "")
		require.ErrorIs(t, err, ErrPartnerSiteNotFound)
		h.Enabled = false
		_, err = s.LookupToolSite(ctx, old, "www.a.example", "")
		require.ErrorIs(t, err, ErrPartnerSiteNotFound)
	})
	t.Run("RetainExistingSMTPAndCaptchas", TestPartnerVerificationSettingsAndDelivery)
	t.Run("ProtectExistingApprovedAliases", TestDirectoryAliasesRetainSiteAndDefaultAPI)
	t.Run("RetainUsageAndModelCatalogPaths", TestRegisteredWebPagesKeepUsageAndBatchActions)
	t.Run("RetainDirectoryOwnership", TestDirectoryRegistrationAndRemoval)
	t.Run("KeepOnlyVerifiedAliases", TestDirectoryRetainsOnlyApprovedExactAliases)
	t.Run("KeepAPIAlternativesScoped", TestPublicPartnerAPIAlternativesStayOnTheVerifiedSite)
	t.Run("OnlyLastBindingPausesService", func(t *testing.T) {
		active := siteFixtureBindings()
		for i := range active {
			require.NoError(t, active[i].Normalize())
		}
		left := "api.a.example"
		active[1].Web = nil
		dir, err := buildSiteDirectory(active, "", "")
		require.NoError(t, err)
		_, ok := dir.ResolveRequest(left, "/v1/models")
		require.True(t, ok)
		_, ok = dir.ResolveRequest(left, "/login")
		require.False(t, ok)
		apiCtx := WithPartnerHost(ctx, &PartnerHost{ID: 101, Enabled: true, Host: left, ToolProfile: dir.ByID["101"]})
		require.Empty(t, PartnerFromContext(apiCtx).ResetOrigin())
		require.Equal(t, "https://"+left, (&NotificationEmailService{}).baseURL(apiCtx))
		_, ok = dir.ResolveRequest(left, "/api/v1/settings/email-unsubscribe")
		require.True(t, ok)
		require.Equal(t, "<a href=\"other\">other</a>", balanceRechargeAnchor.ReplaceAllString(`<a class="button" href="{{recharge_url}}">Checkout</a><a href="other">other</a>`, ""))
		a := WatchPartnerTurns(&PartnerHost{ID: 101, Enabled: true, ToolProfile: dir.ByID["101"], RequestHost: left})
		defer a.Close()
		b := WatchPartnerTurns(&PartnerHost{ID: 202, Enabled: true, ToolProfile: dir.ByID["202"], RequestHost: "www.b.example"})
		defer b.Close()
		check := func(alive bool) {
			_, onA := a.Current(ctx)
			_, onB := b.Current(ctx)
			require.Equal(t, alive, onA)
			require.True(t, onB)
		}
		notifyPartnerPolicy(&PartnerPolicy{Enabled: true, VerifiedSites: active})
		check(true)
		noA := []VerifiedSite{active[0], active[2]}
		notifyPartnerPolicy(&PartnerPolicy{Enabled: true, VerifiedSites: noA})
		check(false)
		notifyPartnerState(101, false)
		notifyPartnerPolicy(&PartnerPolicy{Enabled: true, VerifiedSites: active})
		check(false)
		notifyPartnerState(101, true)
		check(true)
	})
	t.Run("FlaggedCustomerInBackground", func(t *testing.T) {
		cfg := defaultContentModerationConfig()
		cfg.Enabled = true
		cfg.Mode = ContentModerationModePreBlock
		cfg.AutoBanEnabled = true
		cfg.BanThreshold = 1
		cfg.BlockedKeywords = []string{"synthetic-fixture"}
		cfg.BaseURL = "http://127.0.0.1:1"
		raw, err := json.Marshal(cfg)
		require.NoError(t, err)
		repo := &contentModerationTestRepo{}
		users := &siteModerationUsers{contentModerationTestUserRepo: &contentModerationTestUserRepo{user: &User{ID: 987, Role: RoleUser, Status: StatusActive}}, site: 101}
		repoCfg := &contentModerationTestSettingRepo{values: map[string]string{SettingKeyRiskControlEnabled: "true", SettingKeyContentModerationConfig: string(raw)}}
		app := NewContentModerationService(repoCfg, repo, &contentModerationTestHashCache{}, nil, users, nil, nil, nil)
		t.Cleanup(func() { stopContentModerationForTest(app) })
		req := WithPartnerHost(ctx, &PartnerHost{ID: 101, Enabled: true})
		decision, err := app.Check(req, ContentModerationCheckInput{UserID: 987, Endpoint: "/v1/messages", Provider: "anthropic", Protocol: ContentModerationProtocolAnthropicMessages, Body: []byte(`{"messages":[{"role":"user","content":"synthetic-fixture"}]}`)})
		require.NoError(t, err)
		require.True(t, decision.Blocked)
		logs := requireContentModerationLogCount(t, repo, 1)
		require.True(t, logs[0].Flagged)
		require.True(t, logs[0].AutoBanned, "the queued decision must find the user in the original site")
		require.Equal(t, StatusDisabled, users.user.Status)
	})
	t.Run("OwnerSelectsEmail", func(t *testing.T) {
		const host = "relay.test.example"
		smtp := map[string]string{SettingKeySMTPHost: host, SettingKeySMTPFrom: "mailer@example.test"}
		sender := NewEmailService(&contentModerationTestSettingRepo{values: smtp}, nil)
		site := &PartnerHost{ID: 101, Name: "A"}
		run := WithPartnerHost(ctx, site)
		cfg, err := sender.GetSMTPConfig(run)
		require.NoError(t, err)
		require.Equal(t, host, cfg.Host)
		require.Equal(t, "A", cfg.FromName)
		site.Registration = map[string]string{SettingKeySMTPHost: "sender.a.example", SettingKeySMTPFrom: "owner@a.example", SettingKeySMTPPort: "587"}
		cfg, err = sender.GetSMTPConfig(run)
		require.NoError(t, err)
		require.Equal(t, "sender.a.example", cfg.Host)
		site.Registration[SettingKeySMTPPort] = "broken"
		_, err = sender.GetSMTPConfig(run)
		require.Error(t, err)
		cfg, err = sender.GetSMTPConfig(ctx)
		require.NoError(t, err)
		require.Equal(t, host, cfg.Host)
	})
	t.Run("MissingMailIsReportedBeforePasswordLookup", func(t *testing.T) {
		h := &PartnerHost{ID: 202, Enabled: true, Name: "Store B", Host: "partner-202.localhost", Registration: map[string]string{}}
		req := WithPartnerHost(ctx, h)
		repo := &contentModerationTestSettingRepo{values: map[string]string{}}
		sender := NewEmailService(repo, nil)
		q := &EmailQueueService{emailService: sender, partnerQueue: make(chan EmailTask, 1)}
		auth := &AuthService{emailService: sender, emailQueueService: q, settingService: &SettingService{}}
		for _, mode := range []string{"platform", "owner"} {
			h.Registration[settingPartnerSMTPMode] = mode
			require.Error(t, sender.checkPartnerDelivery(req))
			require.Error(t, auth.RequestPasswordResetAsync(req, "unknown@b.example", "https://wrong.example"))
			require.Empty(t, q.partnerQueue)
		}
		h.Registration[settingPartnerSMTPMode] = "platform"
		repo.values[SettingKeySMTPHost] = "mail.example"
		repo.values[SettingKeySMTPFrom] = "store@example.org"
		require.NoError(t, sender.checkPartnerDelivery(req))
	})
	t.Run("PreferencesKeepEarlierOptOutsAndScopeNewOnes", func(t *testing.T) {
		repo := newNotificationEmailMemorySettingRepo()
		notices := NewNotificationEmailService(repo, nil)
		mail := "customer@a.example"
		a := WithPartnerHost(ctx, &PartnerHost{ID: 101, Enabled: true})
		b := WithPartnerHost(ctx, &PartnerHost{ID: 202, Enabled: true})
		const event = NotificationEmailEventBalanceLow
		for _, key := range []string{notificationEmailPreferenceKey(event, mail), legacyNotificationEmailPreferenceKey(event, mail)} {
			require.NoError(t, repo.Set(ctx, key, "unsubscribed"))
			for _, req := range []context.Context{ctx, a, b} {
				off, err := notices.IsUnsubscribed(req, mail, event)
				require.NoError(t, err)
				require.Equal(t, PartnerSiteID(req) == 0, off)
			}
			repo = newNotificationEmailMemorySettingRepo()
			notices = NewNotificationEmailService(repo, nil)
		}

		// Main's pre-partner links have a zero, omitted site claim. A fresh
		// store must keep using the same main key, including after rollback.
		for _, req := range []context.Context{ctx, a, b} {
			link, err := notices.createUnsubscribeToken(req, mail, event)
			require.NoError(t, err)
			for _, other := range []context.Context{ctx, a, b} {
				if PartnerSiteID(req) == PartnerSiteID(other) {
					continue
				}
				_, err = notices.Unsubscribe(other, link)
				require.ErrorIs(t, err, ErrPartnerSiteNotFound)
				off, e := notices.IsUnsubscribed(other, mail, event)
				require.NoError(t, e)
				require.False(t, off)
			}
			_, err = notices.Unsubscribe(req, link)
			require.NoError(t, err)
			if PartnerSiteID(req) == 0 {
				val, err := repo.GetValue(ctx, notificationEmailPreferenceKey(event, mail))
				require.NoError(t, err)
				require.Equal(t, "unsubscribed", val)
			}
			for _, other := range []context.Context{ctx, a, b} {
				off, e := notices.IsUnsubscribed(other, mail, event)
				require.NoError(t, e)
				require.Equal(t, PartnerSiteID(req) == PartnerSiteID(other), off)
			}
			repo = newNotificationEmailMemorySettingRepo()
			notices = NewNotificationEmailService(repo, nil)
		}
	})
	t.Run("QueuedRecoveryUsesTheOriginalWebsite", func(t *testing.T) {
		d, err := buildSiteDirectory(siteFixtureBindings(), "", "")
		require.NoError(t, err)
		local := &PartnerHost{ID: 101, Host: "partner-101.localhost", Enabled: true}
		for _, p := range []string{"0", "99999", "abc"} {
			local.SetPreviewOrigin("partner-101.localhost:"+p, false)
			require.Equal(t, "http://partner-101.localhost", local.ResetOrigin())
		}
		local.SetPreviewOrigin("partner-101.localhost:8111", false)
		require.Equal(t, "http://partner-101.localhost:8111", local.ResetOrigin())
		local.SetPreviewOrigin("partner-202.localhost:9000", true)
		require.Equal(t, "http://partner-101.localhost:8111", local.ResetOrigin())
		queue := &EmailQueueService{emailService: &EmailService{settingRepo: &contentModerationTestSettingRepo{values: map[string]string{SettingKeySMTPHost: "relay.example", SettingKeySMTPFrom: "support@a.example"}}}, partnerQueue: make(chan EmailTask, 1), taskChan: make(chan EmailTask, 1)}
		for _, name := range []string{"www.a.example", "a.example"} {
			h := &PartnerHost{ID: 101, Name: "Store A", Host: name, Enabled: true, ToolProfile: d.ByID["101"]}
			c := WithPartnerHost(ctx, h)
			require.Equal(t, "https://"+name, h.ResetOrigin())
			require.NoError(t, queue.queueReset(c, 0, "test@example.org", "Store A", h.ResetOrigin()+"/reset-password", "zh"))
			msg := <-queue.partnerQueue
			require.Same(t, h, msg.partner)
			require.Equal(t, TaskTypePasswordReset, msg.TaskType)
			require.Equal(t, "https://"+name+"/reset-password", msg.ResetURL)
			require.Empty(t, queue.taskChan)
		}
		h := &PartnerHost{ID: 101, Enabled: true, Host: "main.example", ToolProfile: d.ByID["101"]}
		require.Equal(t, d.ByID["101"].WebOrigin, h.ResetOrigin())
		h.Enabled = false
		require.Empty(t, h.ResetOrigin())
	})
	t.Run("ResetUsesAccountSite", func(t *testing.T) {
		cache := &phaseFourResetCache{}
		es := NewEmailService(nil, cache)
		const email = "same@example.test"
		used := map[string]bool{}
		for _, station := range []int64{0, 101, 202} {
			c := ctx
			if station != 0 {
				c = WithPartnerHost(ctx, &PartnerHost{ID: station})
			}
			require.Error(t, es.VerifyPasswordResetToken(c, email, "test"))
			if station == 0 {
				require.Equal(t, email, cache.mailbox)
			}
			require.NotEmpty(t, cache.mailbox)
			require.False(t, used[cache.mailbox], "independent reset must not replace another account's link")
			used[cache.mailbox] = true
		}
	})
	t.Run("VideoSettlementKeepsSiteWithoutReadingOnEveryTask", func(t *testing.T) {
		task := &VideoRelayTask{PartnerSiteID: 101}
		s := &VideoRelayService{}
		params := s.videoRelayBillingParams(task, &VideoRelayBillingSources{}, VideoRelaySettlementAmounts{})
		require.Equal(t, int64(101), params.APIKey.PartnerSiteID)
		settings := &contentModerationTestSettingRepo{values: map[string]string{
			SettingKeyBalanceLowNotifyEnabled: "true", SettingKeyBalanceLowNotifyThreshold: "5",
		}}
		sender := NewEmailService(settings, nil)
		notify := NewBalanceNotifyService(sender, settings, nil)
		reads := 0
		notify.partnerSites = NewPartnerService(&phaseFourLazyRepo{read: func() { reads++ }}, nil)
		user := &User{ID: 84, BalanceNotifyEnabled: true}
		notify.checkBalanceTransitionWithKey(ctx, user, 10, 4, "", 101)
		require.Zero(t, reads)
		notify.checkBalanceTransitionWithKey(ctx, user, 10, 9, "", 101)
		require.Zero(t, reads)
		user.Email = "buyer@a.example"
		notify.checkBalanceTransitionWithKey(ctx, user, 10, 4, "", 101)
		require.Equal(t, 1, reads)
		// The request path keeps its host even on a crossing.
		user.Email = ""
		notify.checkBalanceTransitionWithKey(ctx, user, 10, 4, "", 101)
		require.Equal(t, 1, reads)
		settings.values[SettingKeyBalanceLowNotifyEnabled] = "true"
		req := WithPartnerHost(ctx, &PartnerHost{ID: 101, Enabled: true, Name: "Store A", Host: "partner-101.localhost"})
		user.Email = "buyer@a.example"
		user.BalanceNotifyEnabled = true
		notify.checkBalanceTransitionWithKey(req, user, 10, 4, "", 101)
		require.Equal(t, 1, reads)
	})

}

type phaseFourLazyRepo struct {
	PartnerRepository
	read func()
}

func (r *phaseFourLazyRepo) FindSiteByHost(context.Context, string) (*PartnerHost, error) {
	r.read()
	return nil, ErrPartnerSiteNotFound
}
