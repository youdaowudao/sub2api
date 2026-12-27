//go:build !red_old

package service

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"
)

type partnerTestSites struct {
	PartnerRepository
	snapshot PartnerSnapshot
	creating bool
	written  map[string]string
	writes   int
}

func (p *partnerTestSites) InTransaction(ctx context.Context, run func(context.Context) error) error {
	p.creating = true
	defer func() { p.creating = false }()
	return run(ctx)
}

func (p *partnerTestSites) OwnerSnapshot(_ context.Context, _ int64, lock bool) (*PartnerSnapshot, error) {
	if lock != p.creating {
		return nil, errors.New("opening requires a transaction")
	}
	return &p.snapshot, nil
}

func (p *partnerTestSites) CreateSite(_ context.Context, ownerID int64, reason string, defaults map[string]string, allocation ...PartnerAllocation) (*PartnerSite, error) {
	if !p.creating || ownerID != 9 {
		return nil, errors.New("wrong transaction or owner")
	}
	p.written = defaults
	p.writes++
	p.snapshot.Site = &PartnerSite{ID: 21, OpenedBy: reason}
	return p.snapshot.Site, nil
}

type partnerTestCodes struct {
	RedeemCodeRepository
	issuer int64
	amount float64
	count  int
}

func (c *partnerTestCodes) CreateBatch(ctx context.Context, codes []RedeemCode) error {
	c.issuer = PartnerIssuer(ctx)
	return nil
}

func TestPartnerInvitationsFitOriginalDatabaseColumn(t *testing.T) {
	storage := &partnerTestCodes{}
	workspace := NewPartnerService(nil, storage)
	generated, err := workspace.IssueInvitations(context.Background(), 7, 2)
	if err != nil || len(generated) != 2 || storage.issuer != 7 {
		t.Fatalf("issue invitation batch: %v", err)
	}
	for _, item := range generated {
		if len(item.Code) != 32 || item.Type != RedeemTypeInvitation || item.Value != 0 || item.Status != StatusUnused {
			t.Fatal("invalid stored invitation")
		}
	}
}

func (c *partnerTestCodes) SumPositiveBalanceByUser(_ context.Context, id int64) (float64, error) {
	c.count++
	if id != 9 {
		return 0, errors.New("wrong account")
	}
	return c.amount, nil
}

func TestPartnerEligibilityChecksCurrentPolicyAndOwner(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		amount float64
		age    time.Duration
		reason string
	}{
		{99, 15*24*time.Hour - time.Second, ""},
		{100, time.Hour, "recharge"},
		{0, 15 * 24 * time.Hour, "age"},
		{100, 15 * 24 * time.Hour, "both"},
	} {
		snapshot := PartnerSnapshot{RegisteredAt: now.Add(-tc.age), AsOf: now, Settings: map[string]string{
			SettingKeyPartnerPolicy: `{"enabled":true,"domain_suffix":"shops.example","verified_sites":[{"site_id":"main","web":["https://shop.example"]}]}`, SettingKeyDefaultConcurrency: "7", SettingKeyRegistrationEnabled: "true",
		}}
		sites := &partnerTestSites{snapshot: snapshot}
		codes := &partnerTestCodes{amount: tc.amount}
		s := NewPartnerService(sites, codes)
		ctx := context.Background()
		preview, err := s.Workspace(ctx, 9, false)
		if err != nil || preview.Eligible != (tc.reason != "") || sites.writes != 0 {
			t.Fatalf("preview: %+v %v", preview, err)
		}
		created, err := s.Workspace(ctx, 9, true)
		if tc.reason == "" {
			if err == nil || sites.writes != 0 {
				t.Fatal("below both thresholds")
			}
			continue
		}
		if err != nil || created.Site == nil || created.Site.OpenedBy != tc.reason {
			t.Fatalf("created: %+v, %v", created, err)
		}
		next, err := s.Workspace(ctx, 9, true)
		if err != nil || next.Site.ID != created.Site.ID || sites.writes != 1 || codes.count != 2 {
			t.Fatalf("retry: %+v, %v", next, err)
		}
		if sites.written[SettingKeyDefaultConcurrency] != "7" || sites.written[SettingKeyRegistrationEnabled] != "true" {
			t.Fatalf("missing defaults")
		}
		if _, ok := sites.written[SettingKeyPartnerPolicy]; ok {
			t.Fatal("main site policy copied")
		}
	}
}

func TestPartnerRechecksDisabledAndChangedPolicy(t *testing.T) {
	ctx := context.Background()
	sites := &partnerTestSites{snapshot: PartnerSnapshot{Settings: map[string]string{}}}
	codes := &partnerTestCodes{amount: 50}
	s := NewPartnerService(sites, codes)
	if _, err := s.Workspace(ctx, 9, true); err == nil || codes.count != 0 {
		t.Fatal("master switch ignored")
	}
	sites.snapshot.Settings[SettingKeyPartnerPolicy] = `{"enabled":true,"min_recharge":50}`
	page, err := s.Workspace(ctx, 9, false)
	if err != nil || !page.Eligible {
		t.Fatal("changed threshold not used")
	}
	sites.snapshot.Settings[SettingKeyPartnerPolicy] = `{"enabled":true,"min_recharge":100}`
	if _, err = s.Workspace(ctx, 9, true); err == nil || sites.writes != 0 {
		t.Fatal("stale progress accepted")
	}
}

func TestPartnerSettingsHaveNoMainSiteFallback(t *testing.T) {
	a := &PartnerHost{Name: "Example A", Brand: &SiteBrand{Kind: "qq", Account: "123"}, Registration: map[string]string{SettingKeyRegistrationEnabled: "true"}}
	b := &PartnerHost{Host: "partner-2.localhost"}
	for _, site := range []*PartnerHost{a, b, a} {
		ctx := WithPartnerHost(context.Background(), site)
		var s SettingService
		settings, err := s.GetPublicSettings(ctx)
		if err == nil || settings != nil {
			t.Fatal("suspended site accessible")
		}
		site.Enabled = true
		settings, err = s.GetPublicSettings(ctx)
		if err != nil || settings.SiteBrand != site.Brand || settings.RegistrationEnabled != (site == a) || settings.ContactInfo != "" || settings.PartnerEnabled {
			t.Fatalf("unexpected public settings for %s", site.Name)
		}
		payload, err := s.GetPublicSettingsForInjection(ctx)
		settingsPayload, ok := payload.(*PublicSettingsInjectionPayload)
		if err != nil || !ok || settingsPayload == nil || settingsPayload.SiteBrand != site.Brand {
			t.Fatal("injection differs from public API")
		}
		site.Enabled = false
	}
}

func TestPartnerPreviewHosts(t *testing.T) {
	for _, tc := range []struct {
		host    string
		preview bool
	}{
		{"partner-3.localhost:8111", true}, {"PARTNER-1.localhost.", true}, {"partner-1.localhost.example.com", false}, {"localhost:8111", false},
	} {
		if _, preview := PartnerPreviewHost(tc.host); preview != tc.preview {
			t.Fatalf("unexpected routing: %s", tc.host)
		}
	}
}

func TestPartnerLoginAndOwnerScopes(t *testing.T) {
	siteA := &PartnerHost{ID: 23, OwnerEmail: "owner@example.org"}
	siteB := &PartnerHost{ID: 24, OwnerEmail: "owner-b@example.org"}
	main := context.Background()
	a := WithPartnerHost(main, siteA)
	b := WithPartnerHost(main, siteB)
	if !siteA.OwnerEmailMatch("OWNER@example.org") || siteB.OwnerEmailMatch("owner@example.org") || siteA.OwnerEmailMatch("customer@example.org") {
		t.Fatal("owner blocked outside their own site or their own customer signup was accepted")
	}
	for _, scope := range []context.Context{main, a, b} {
		if PartnerSiteID(scope) == 0 && scope != main {
			t.Fatal("missing binding")
		}
		for _, other := range []context.Context{main, a, b} {
			if (totpSessionKey(scope, "synthetic") == totpSessionKey(other, "synthetic")) != (other == scope) {
				t.Fatal("pending 2FA session crossed a site")
			}
			if (scopedRefreshHash(scope, "synthetic") == scopedRefreshHash(other, "synthetic")) != (other == scope) {
				t.Fatal("refresh scopes collided")
			}
		}
	}
	if totpSessionKey(main, "synthetic") != "synthetic" {
		t.Fatal("existing main 2FA login changed")
	}
	if scopedRefreshHash(main, "synthetic") != hashToken("synthetic") {
		t.Fatal("main refresh sessions changed")
	}
}

func TestPartnerEmailConcurrencyCopiesEffectiveMainGrant(t *testing.T) {
	for _, tc := range []struct{ enabled, value, want string }{
		{"false", "8", "3"}, {"true", "8", "8"}, {"true", "0", "3"}, {"true", "-1", "3"}, {"true", "5", "5"},
	} {
		settings := map[string]string{
			SettingKeyDefaultConcurrency:                  "3",
			SettingKeyAuthSourceDefaultEmailConcurrency:   tc.value,
			SettingKeyAuthSourceDefaultEmailGrantOnSignup: tc.enabled,
		}
		snapshotEmailSignupConcurrency(settings)
		if len(settings) != 1 || settings[SettingKeyDefaultConcurrency] != tc.want {
			t.Fatalf("enabled %s source %s: want %s, got %s", tc.enabled, tc.value, tc.want, settings[SettingKeyDefaultConcurrency])
		}
	}
	for _, v := range []int{-1, 0, 4} {
		req := PartnerRegistration{Concurrency: v}
		settings, err := req.settings()
		if err != nil || settings[SettingKeyDefaultConcurrency] != strconv.Itoa(max(1, v)) {
			t.Fatalf("main concurrency floor: %d, %v", v, err)
		}
	}
}

func TestPartnerToolDistributionScope(t *testing.T) {
	const raw = `{"enabled":true,"tools":{"windows":"https://cdn.example/app.exe","helper_script":"https://cdn.example/[host]/install.ps1"}}`
	sites := &partnerTestSites{snapshot: PartnerSnapshot{
		Settings: map[string]string{SettingKeyPartnerPolicy: raw}, AsOf: time.Now(),
	}}
	svc := NewPartnerService(sites, &partnerTestCodes{})
	empty, err := svc.Workspace(context.Background(), 9, false)
	if err != nil || empty.Policy.Tools != nil {
		t.Fatal("distribution links must be restricted to owners")
	}
	sites.snapshot.Site = &PartnerSite{ID: 1}
	workspace, err := svc.Workspace(context.Background(), 9, false)
	if err != nil || workspace.Policy.Tools == nil || workspace.Policy.Tools.Windows != "https://cdn.example/app.exe" {
		t.Fatal("workspace must contain configured packages")
	}
	host := PartnerHost{Host: "shop.example", HelperScript: workspace.Policy.Tools.ScriptURL(), Brand: &SiteBrand{GuideURL: "https://guide.example/"}}
	settings := host.PublicSettings()
	if !settings.PartnerCustomer || settings.DocURL != host.Brand.GuideURL || settings.HelperScript != "https://cdn.example/[host]/install.ps1" {
		t.Fatal("incomplete partner instructions")
	}
	if (PartnerPolicy{Tools: &ToolDownloads{HelperScript: "http://cdn.example/file"}}).Validate() == nil {
		t.Fatal("plain HTTP script allowed")
	}
}
