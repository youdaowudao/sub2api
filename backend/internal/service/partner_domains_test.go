//go:build !red_old

package service

import (
	"context"
	"encoding/json"
	"errors"

	"strings"
	"testing"
)

func TestPartnerBackupLabelAndReadiness(t *testing.T) {
	for _, tc := range []struct{ user, mail, want string }{
		{"Ming_2", "other@example.org", "ming2"},
		{"王明", "Alice+tag@example.org", "alice"},
		{"", "Ming.3@example.org", "ming3"},
		{"-a.b--c", "30@example.org", "abc"},
	} {
		if got := temporaryLabel(tc.user, tc.mail); got != tc.want {
			t.Errorf("label: got %s want %s", got, tc.want)
		}
	}
	if v := temporaryLabel("中文", "12345@example.org"); strings.Trim(v, "abcdefghijklmnopqrstuvwxyz") != "" || v == "" {
		t.Fatalf("generated label: %q", v)
	}
	p := &PartnerPolicy{DomainSuffix: "shops.example"}
	if p.DomainReady() {
		t.Fatal("no primary address")
	}
	p.VerifiedSites = []VerifiedSite{{SiteID: "main", SiteAddresses: SiteAddresses{Web: []string{"https://main.example"}}}}
	if !p.DomainReady() {
		t.Fatal("configured site not ready")
	}
	p.DomainSuffix = ""
	if p.DomainReady() {
		t.Fatal("missing wildcard")
	}
}

func TestPartnerBackupStillRoutesWithoutBecomingASharedURL(t *testing.T) {
	const backup = "ming.shops.example"
	const primary = "https://www.owner.example"
	for _, official := range []SiteAddresses{{}, {Web: []string{primary}, API: []string{"https://api.owner.example"}}} {
		d, err := buildSiteDirectory([]VerifiedSite{{SiteID: "main", SiteAddresses: SiteAddresses{Web: []string{"https://main.example"}}}}, "", "")
		if err != nil {
			t.Fatal(err)
		}
		if err = d.addBindings([]ManagedBinding{{ID: 3, Backup: backup, Published: official}}); err != nil {
			t.Fatal(err)
		}
		profile, ok := d.ResolveRequest(backup, "/")
		if !ok || profile.SiteID != "3" {
			t.Fatal("owner cannot inspect site")
		}
		if _, err = d.Lookup(backup, ""); err == nil {
			t.Fatal("diagnostic origin was importable")
		}
		site := &PartnerHost{ID: 3, Host: backup, Temporary: true, Enabled: true, ToolProfile: profile}
		if !site.PublicSettings().PartnerPreviewOnly {
			t.Fatal("assistant links must never use a backup origin")
		}
		for _, data := range []any{profile, site.PublicSettings()} {
			encoded, err := json.Marshal(data)
			if err != nil || strings.Contains(string(encoded), backup) {
				t.Fatalf("published a backup: %v", err)
			}
		}
		if len(official.Web) == 0 {
			if site.ResetOrigin() != "" {
				t.Fatal("mail would contain the diagnostic link")
			}
			continue
		}
		live, ok := d.ResolveRequest("www.owner.example", "/v1/responses")
		if !ok || live.SiteID != profile.SiteID || site.ResetOrigin() != primary || site.PublicSettings().APIBaseURL != "https://api.owner.example" {
			t.Fatal("official and backup no longer agree")
		}
		if _, ok = d.ResolveRequest("api.owner.example", "/login"); ok {
			t.Fatal("API alias became a login origin")
		}
	}
}

type partnerDomainFixture struct {
	*partnerTestSites
	prepared, published int
}

func (r *partnerDomainFixture) Bindings(context.Context) ([]ManagedBinding, error) {
	return []ManagedBinding{{ID: 3, Backup: "ming.shops.example", Published: *r.snapshot.Site.Published}}, nil
}
func (r *partnerDomainFixture) PreparePartnerDomains(context.Context, int64, SiteAddresses, string) (int64, error) {
	r.prepared++
	return 3, nil
}
func (r *partnerDomainFixture) PublishPartnerDomains(_ context.Context, _ int64, draft SiteAddresses, proof string, _ bool) error {
	if r.snapshot.Site.Proof != proof {
		return ErrPartnerDomainChanged
	}
	r.snapshot.Site.Published = &draft
	r.published++
	return nil
}
func (r *partnerDomainFixture) PartnerCertificate(context.Context, string) (string, error) {
	return "fixture", nil
}

func TestPartnerOwnerVerificationKeepsBackupUntilAndAfterSuccess(t *testing.T) {
	ctx := context.Background()
	const raw = `{"enabled":true,"domain_suffix":"shops.example","verified_sites":[{"site_id":"main","web":["https://main.example"]}]}`
	seed := map[string]string{SettingKeyPartnerPolicy: raw}
	site := &PartnerSite{ID: 3, Host: "ming.shops.example", Proof: "revision", Published: &SiteAddresses{Web: []string{"https://old.example"}}, Requested: &SiteAddresses{Web: []string{"WWW.Owner.example/"}}}
	store := &partnerDomainFixture{partnerTestSites: &partnerTestSites{snapshot: PartnerSnapshot{Site: site, Settings: seed}}}
	app := NewPartnerService(store, nil)
	if err := app.loadInitial(ctx, seed); err != nil {
		t.Fatal(err)
	}
	changes := 0
	app.onDomainChange = func(context.Context) { changes++ }
	if _, err := app.Workspace(ctx, 10, true); err != nil || changes != 0 {
		t.Fatalf("reopening changed the live directory: %v / %d", err, changes)
	}
	app.onDomainChange = func(ctx context.Context) {
		if err := app.loadInitial(ctx, seed); err != nil {
			t.Fatal(err)
		}
	}
	verify := func(validDNS, validHTTPS bool) error {
		_, err := app.verifyPartnerAddresses(ctx, 10, "revision", domainChecks{
			txt: func(_ context.Context, h string) ([]string, error) {
				if !validDNS || h != "_sub2api.www.owner.example." {
					return nil, nil
				}
				return []string{"sub2api=revision"}, nil
			},
			probe: func(_ context.Context, h, probe string) error {
				if !validHTTPS || h != "www.owner.example" || probe != "fixture" {
					return errors.New("route mismatch")
				}
				return nil
			},
		})
		return err
	}
	if verify(false, true) == nil || store.prepared != 0 {
		t.Fatal("unproven registration")
	}
	if verify(true, false) == nil || store.published != 0 || site.Published.Web[0] != "https://old.example" {
		t.Fatal("failed TLS changed existing address")
	}
	if err := verify(true, true); err != nil {
		t.Fatal(err)
	}
	if store.published != 1 || site.Host != "www.owner.example" || site.Temporary != "https://ming.shops.example" {
		t.Fatalf("unexpected live view %v", site.Host)
	}
	for _, host := range []string{"ming.shops.example", "www.owner.example"} {
		row, ok := app.ToolDirectory.Load().ResolveRequest(host, "/")
		if !ok || row.SiteID != "3" {
			t.Fatal("missing route", host)
		}
	}
	if _, ok := app.ToolDirectory.Load().ResolveRequest("old.example", "/"); ok {
		t.Fatal("old customer origin still visible")
	}
	site.Requested = &SiteAddresses{Web: []string{"main.example"}}
	if err := verify(true, true); !errors.Is(err, ErrPartnerDomainTaken) {
		t.Fatal("main origin claimed", err)
	}
	if store.published != 1 {
		t.Fatal("foreign hostname changed live registration")
	}

	// A second attempt to replace must be blocked before DNS work.
	site.Requested = &SiteAddresses{Web: []string{"https://old.example"}}
	before := store.prepared
	if err := verify(false, false); err == nil || !strings.Contains(err.Error(), "PARTNER_DOMAIN_COOLDOWN") || store.prepared != before {
		t.Fatalf("second switch should report remaining time, got %v", err)
	}

	site.Requested = &SiteAddresses{}
	if err := verify(false, false); err != nil {
		t.Fatal(err)
	}
	if site.Temporary != "https://ming.shops.example" || site.Host != "ming.shops.example" || site.Addresses == nil || len(site.Addresses.Web) != 0 {
		t.Fatal("lost the backup on formal unbinding")
	}
	if _, ok := app.ToolDirectory.Load().ResolveRequest("www.owner.example", "/"); ok {
		t.Fatal("revoked custom origin still accepts requests")
	}
	if _, ok := app.ToolDirectory.Load().ResolveRequest("ming.shops.example", "/"); !ok {
		t.Fatal("backup went offline on unbinding")
	}
}

func TestPartnerReplacementOnlyAfterSuccessfulCustomSwap(t *testing.T) {
	before := SiteAddresses{Web: []string{"https://a.example", "https://b.example"}, API: []string{"https://a.example"}}
	same := SiteAddresses{Web: []string{"https://b.example"}, API: []string{"https://a.example"}}
	for _, a := range []SiteAddresses{
		{}, same, {Web: []string{"https://a.example"}},
		{Web: []string{"https://b.example", "https://a.example", "https://c.example"}},
	} {
		if a.Replaces(before) || a.Replaces(SiteAddresses{}) {
			t.Fatalf("first registration, retirement, additional host or role changes cannot spend a switch: %v", a)
		}
	}
	if !(SiteAddresses{Web: []string{"https://b.example"}, API: []string{"https://c.example"}}).Replaces(before) {
		t.Fatal("swapping A for C is a site-wide replacement")
	}
}
