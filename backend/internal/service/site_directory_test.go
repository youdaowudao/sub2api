//go:build !red_old

package service

import (
	"context"
	"testing"
)

func siteFixtureBindings() []VerifiedSite {
	return []VerifiedSite{
		{SiteID: "main", SiteAddresses: SiteAddresses{Web: []string{"www.main.example", "main.example"}, API: []string{"api.main.example"}}},
		{SiteID: "101", SiteAddresses: SiteAddresses{Web: []string{"www.a.example", "a.example"}, API: []string{"api.a.example", "gateway.example.net"}}},
		{SiteID: "202", SiteAddresses: SiteAddresses{Web: []string{"www.b.example"}}},
	}
}

func TestDirectoryAliasesRetainSiteAndDefaultAPI(t *testing.T) {
	d, err := buildSiteDirectory(siteFixtureBindings(), "Public", "/main.svg")
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"www.a.example.", "A.EXAMPLE", "api.a.example", "gateway.example.net"} {
		profile, err := d.Lookup(h, "")
		if err != nil || profile.SiteID != "101" || profile.APIOrigin != "https://api.a.example" {
			t.Fatalf("wrong profile for %q", h)
		}
	}
	p, _ := d.Lookup("a.example", "")
	if p.WebOrigin != "https://a.example" {
		t.Fatal("lost the site the customer clicked")
	}
	p, _ = d.Lookup("", "101")
	if p.WebOrigin != "https://www.a.example" {
		t.Fatal("an alias changed the default website")
	}
	if b, _ := d.Lookup("", "202"); b.APIOrigin != b.WebOrigin {
		t.Fatal("explicit same-origin API missing")
	}
	if _, ok := d.ResolveRequest("api.a.example:443", "/v1/models"); !ok {
		t.Fatal("registered API unreachable")
	}
	if _, ok := d.ResolveRequest("api.a.example", "/login"); ok {
		t.Fatal("API host must never serve the login page")
	}
	if _, ok := d.ResolveRequest("random.example", "/"); ok {
		t.Fatal("unregistered host reached the main website")
	}
	for _, host := range []string{"api.unknown.example", "a.example.evil.example", "a.example/path", "https://www.a.example", "a.example:443", "a.example@www.main.example", "example"} {
		if got, err := d.Lookup(host, ""); err == nil || got != nil {
			t.Fatalf("unknown hint resolved: %q", host)
		}
	}
}
func TestRegisteredWebPagesKeepUsageAndBatchActions(t *testing.T) {
	d, err := buildSiteDirectory(siteFixtureBindings(), "Main", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"/v1/usage", "/v1/images/batches", "/v1/images/batches/models", "/v1/images/batches/42/items/X/content", "/v1/images/batches/42/cancel"} {
		for host, want := range map[string]string{
			"www.main.example": "main", "api.main.example": "main",
			"www.a.example": "101", "api.a.example": "101", "www.b.example": "202",
		} {
			row, ok := d.ResolveRequest(host, route)
			if !ok || row.SiteID != want {
				t.Errorf("website feature %s on %s did not reach site %s", route, host, want)
			}
		}
		if _, ok := d.ResolveRequest("unlisted.example", route); ok {
			t.Errorf("unlisted website reached %s", route)
		}
	}
	for _, route := range []string{"/v1/usage-other", "/v1/images/batches-extra", "/v1/images/generations", "/v1/responses"} {
		if got, ok := d.ResolveRequest("www.a.example", route); !ok || got.SiteID != "101" {
			t.Errorf("an existing website lost its API route %s", route)
		}
	}
}

func TestDirectoryRegistrationAndRemoval(t *testing.T) {
	entries := siteFixtureBindings()
	if err := (&PartnerPolicy{VerifiedSites: entries}).VerifyMainAccess("a.example"); err == nil {
		t.Fatal("admin address reassigned to customer")
	}
	entries[1].API = append(entries[1].API, "MAIN.EXAMPLE.")
	if _, err := buildSiteDirectory(entries, "", ""); err == nil {
		t.Fatal("shared host silently reassigned")
	}
	entries = siteFixtureBindings()
	entries[1].Web = []string{"https://changed.example"}
	d, err := buildSiteDirectory(entries, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.Lookup("a.example", ""); err == nil {
		t.Fatal("revoked hostname retained")
	}
	p, err := d.Lookup("", "101")
	if err != nil || p.WebOrigin != "https://changed.example" {
		t.Fatal("stable site identity not retained")
	}
	if _, err = d.Lookup("missing.example", "main"); err == nil {
		t.Fatal("ambiguous input")
	}
	if _, err = d.Lookup("", "07"); err == nil {
		t.Fatal("noncanonical site number")
	}
	for _, bad := range []string{"http://a.example", "//a.example", "https://a.example:8080", "https://x.example/#ref", "https://x.example?a=b", "https://x.example:", "https://x.example/path", "user@a.example", "x.localhost", "*.example", "127.0.0.1"} {
		if websiteOrigin(bad) != "" {
			t.Errorf("accepted invalid registration %q", bad)
		}
	}
}

func TestDirectoryRetainsOnlyApprovedExactAliases(t *testing.T) {
	list := siteFixtureBindings()
	d, err := buildSiteDirectory(list, "Main", "https://external.example/logo.png")
	if err != nil {
		t.Fatal(err)
	}
	if d.ByID["main"].LogoPath != "" {
		t.Fatal("untrusted image URL disclosed")
	}
	if _, err := d.Lookup("", "101"); err != nil {
		t.Fatal(err)
	}
	if _, ok := d.ResolveRequest("api.a.example", "/api/v1/settings/public"); ok {
		t.Fatal("private settings reachable from model-only host")
	}
	for _, endpoint := range []string{"/videos", "/videos/123", "/custom-voices", "/custom-voices/1/audio", "/alpha/search", "/v1/responses"} {
		if _, ok := d.ResolveRequest("api.a.example", endpoint); !ok {
			t.Errorf("registered API alias rejected %q", endpoint)
		}
		if _, ok := d.ResolveRequest("www.a.example", endpoint); !ok {
			t.Errorf("model route %q stopped working on an existing website", endpoint)
		}
	}
	if _, ok := d.ResolveRequest("www.a.example", "/auto-connect"); !ok {
		t.Fatal("authorization page rejected")
	}
	if _, ok := d.ResolveRequest("www.a.example", "/v1/responses"); !ok {
		t.Fatal("website stopped accepting existing model requests")
	}
	d.ByID["101"].SiteName = "Sample"
	found, _ := d.Lookup("www.a.example", "")
	found.WebOrigins[0] = "https://wrong.example"
	if d.ByID["101"].WebOrigins[0] == "https://wrong.example" {
		t.Fatal("public lookup mutated registered profile")
	}

	var holder PartnerService
	holder.InstallDirectory(d, nil)
	holder.InstallDirectory(nil, context.DeadlineExceeded)
	stale := holder.ToolDirectory.Load()
	if _, err := stale.Lookup("www.a.example", ""); err == nil {
		t.Fatal("directory outage routed a customer")
	}
	if _, err := stale.Lookup("", "main"); err == nil {
		t.Fatal("directory outage published stale main site information")
	}
	if row, ok := stale.ResolveRequest("www.a.example", "/login"); !ok || row.SiteID != "101" {
		t.Fatal("refresh failure interrupted a registered website")
	}
	holder.InstallDirectory(d, nil)
	if _, err := holder.ToolDirectory.Load().Lookup("www.a.example", ""); err != nil {
		t.Fatal("a successful refresh did not restore tool lookup")
	}
}

func TestPublicPartnerAPIAlternativesStayOnTheVerifiedSite(t *testing.T) {
	d, err := buildSiteDirectory(siteFixtureBindings(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	profile := d.ByID["101"]
	customer := (&PartnerHost{ID: 101, Host: "www.a.example", ToolProfile: profile}).PublicSettings()
	if customer.APIBaseURL != "https://api.a.example" || customer.ToolSiteID != "101" ||
		customer.CustomEndpoints != `[{"name":"gateway.example.net","endpoint":"https://gateway.example.net"}]` {
		t.Fatal("customer is missing its verified endpoint choices")
	}
	preview := (&PartnerHost{ID: 101, Host: "partner-101.localhost", ToolProfile: profile}).PublicSettings()
	if preview.APIBaseURL != "" || preview.ToolSiteID != "" || preview.CustomEndpoints != "" {
		t.Fatal("preview treated as approved")
	}
}

func TestDirectoryColdReadRecoversWithoutAnotherSave(t *testing.T) {
	repo := &autoConnectSettingsStub{values: map[string]string{SettingKeyPartnerPolicy: `{"verified_sites":[{"site_id":"main","web":["https://www.main.example"]}]}`}}
	settings := &SettingService{settingRepo: repo}
	var holder PartnerService
	holder.DirectorySource(settings)
	holder.InstallDirectory(nil, context.DeadlineExceeded)
	recovered := holder.ToolDirectory.Recover(context.Background())
	if recovered == nil || !recovered.Strict || recovered.Failed || recovered.ByID["main"] == nil || repo.reads != 1 {
		t.Fatal("startup recovery did not install the trusted profile")
	}
	if holder.ToolDirectory.Recover(context.Background()) != recovered || repo.reads != 1 {
		t.Fatal("healthy requests should only read the snapshot")
	}
	// A failed recovery read is shared for the duration of the cooldown.
	var outage PartnerService
	repo.err = context.DeadlineExceeded
	outage.DirectorySource(settings)
	outage.InstallDirectory(nil, repo.err)
	for i := 0; i < 3; i++ {
		if d := outage.ToolDirectory.Recover(context.Background()); d == nil || !d.Failed || repo.reads != 2 {
			t.Fatal("directory outage caused retry fan-out or unverified traffic")
		}
	}
}

func TestDirectoryRefreshFailureWithLiveRoutes(t *testing.T) {
	ctx := context.Background()
	repo := &autoConnectSettingsStub{values: map[string]string{SettingKeyPartnerPolicy: `{"verified_sites":[{"site_id":"main","web":["https://www.main.example"]}]}`}}
	settings := &SettingService{settingRepo: repo}
	var sites PartnerService
	sites.DirectorySource(settings)
	if _, err := settings.GetFrameSrcOrigins(ctx, &sites); err != nil {
		t.Fatal(err)
	}
	repo.err = context.DeadlineExceeded
	if _, err := settings.GetFrameSrcOrigins(ctx, &sites); err == nil {
		t.Fatal("refresh failure was lost")
	}
	stale := sites.ToolDirectory.Load()
	if _, ok := stale.ResolveRequest("www.main.example", "/login"); !ok {
		t.Fatal("lost the verified route")
	}
	if _, err := stale.Lookup("", "main"); err == nil {
		t.Fatal("stale address delivered to a tool")
	}
	repo.err = nil
	repo.values[SettingKeyPartnerPolicy] = `{"verified_sites":[{"site_id":"main","web":["https://new.main.example"]}]}`
	fresh := sites.ToolDirectory.Recover(ctx)
	if _, err := fresh.Lookup("www.main.example", ""); err == nil {
		t.Fatal("revoked address survived recovery")
	}
	if row, err := fresh.Lookup("", "main"); err != nil || row.WebOrigin != "https://new.main.example" {
		t.Fatal("recovery did not publish the new address")
	}
	if sites.ToolDirectory.Recover(ctx) != fresh || repo.reads != 3 {
		t.Fatal("healthy requests must reuse the recovered directory")
	}
}
