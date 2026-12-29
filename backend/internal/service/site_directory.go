package service

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/idna"
)

// Keep the unvalidated draft separate from exact, verified HTTPS origins.
type SiteAddresses struct {
	Web []string `json:"web"`
	API []string `json:"api"`
}
type VerifiedSite struct {
	SiteID string `json:"site_id"`
	SiteAddresses
}
type ToolSite struct {
	backupHost string
	Managed    bool     `json:"-"`
	Version    int      `json:"v"`
	SiteID     string   `json:"site_id"`
	SiteName   string   `json:"site_name"`
	LogoPath   string   `json:"logo_path,omitempty"`
	WebOrigin  string   `json:"web_origin"`
	APIOrigin  string   `json:"api_origin"`
	WebOrigins []string `json:"web_origins"`
	APIOrigins []string `json:"api_origins"`
}
type SiteDirectory struct {
	refreshFailed bool
	pendingTLS    map[string]bool
	ByHost        map[string]*ToolSite
	ByID          map[string]*ToolSite
	Strict        bool
	Failed        bool
}

type SiteDirectoryCache struct {
	mu          sync.Mutex
	changes     sync.Once
	snapshot    atomic.Pointer[SiteDirectory]
	refresh     atomic.Pointer[SettingService]
	nextAttempt atomic.Int64
}

func (c *SiteDirectoryCache) Load() *SiteDirectory   { return c.snapshot.Load() }
func (c *SiteDirectoryCache) Store(d *SiteDirectory) { c.snapshot.Store(d) }

// Keep the last verified routes available during a refresh failure. Publish
// the failure with the snapshot so an older attempt cannot mark a newer
// directory as stale, and tools cannot bind to an unverified address.
func (c *SiteDirectoryCache) markRefreshFailed() {
	before := c.Load()
	if before == nil {
		c.snapshot.CompareAndSwap(nil, &SiteDirectory{Failed: true})
		return
	}
	if before.Failed || before.refreshFailed {
		return
	}
	stale := *before
	stale.refreshFailed = true
	c.snapshot.CompareAndSwap(before, &stale)
}

func (d *SiteDirectory) canLookup() bool {
	return d != nil && !d.Failed && !d.refreshFailed
}

// The caller supplies a domain hint, never a network destination. Use one
// canonical spelling for admin registration, routing and the tool endpoint.
func ToolHostname(input string) string {
	raw := strings.TrimSpace(input)
	if raw == "" || strings.ContainsAny(raw, "\\?#@/:%* ") {
		return ""
	}
	host, err := idna.Lookup.ToASCII(strings.ToLower(raw))
	host = strings.TrimSuffix(host, ".")
	if err != nil || len(host) > 253 || !strings.Contains(host, ".") || net.ParseIP(host) != nil || strings.HasSuffix(host, ".localhost") {
		return ""
	}
	for _, part := range strings.Split(host, ".") {
		if len(part) == 0 || len(part) > 63 || part[0] == '-' || part[len(part)-1] == '-' {
			return ""
		}
		for _, c := range part {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return ""
			}
		}
	}
	return strings.ToLower(host)
}

func websiteOrigin(value string) string {
	raw := strings.TrimSpace(value)
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(raw, "#\\") || u.EscapedPath() != "" && u.EscapedPath() != "/" || u.Port() != "" && u.Port() != "443" || strings.HasSuffix(u.Host, ":") {
		return ""
	}
	if host := ToolHostname(u.Hostname()); host != "" {
		return "https://" + host
	}
	return ""
}

func (a *SiteAddresses) Normalize() error {
	if a == nil {
		return nil
	}
	for _, list := range []*[]string{&a.Web, &a.API} {
		seen := make(map[string]bool)
		var normalized []string
		for _, raw := range *list {
			if strings.TrimSpace(raw) == "" {
				continue
			}
			addr := websiteOrigin(raw)
			if addr == "" || seen[addr] {
				return errors.New("invalid or duplicate HTTPS site address")
			}
			normalized = append(normalized, addr)
			seen[addr] = true
		}
		*list = normalized
	}
	return nil
}

func buildSiteDirectory(bindings []VerifiedSite, name, logo string) (*SiteDirectory, error) {
	d := &SiteDirectory{ByHost: map[string]*ToolSite{}, ByID: map[string]*ToolSite{}, Strict: len(bindings) > 0}
	for _, info := range bindings {
		id := info.SiteID
		num, e := strconv.ParseInt(id, 10, 64)
		if id != "main" && (e != nil || num <= 0 || strconv.FormatInt(num, 10) != id) {
			return nil, errors.New("invalid site ID")
		}
		if d.ByID[id] != nil || info.Normalize() != nil || (len(info.Web) == 0 && (id == "main" || len(info.API) == 0)) {
			return nil, errors.New("invalid website registration")
		}
		if len(info.API) == 0 {
			info.API = []string{info.Web[0]}
		}
		row := &ToolSite{Version: 1, SiteID: id, APIOrigin: info.API[0], WebOrigins: info.Web, APIOrigins: info.API}
		if len(info.Web) > 0 {
			row.WebOrigin = info.Web[0]
		}
		if id == "main" {
			row.SiteName = name
			row.LogoPath = publicToolLogo(logo)
		}
		d.ByID[id] = row
		for _, addresses := range [][]string{info.Web, info.API} {
			for _, address := range addresses {
				host := strings.TrimPrefix(address, "https://")
				if old := d.ByHost[host]; old != nil && old != row {
					return nil, errors.New("site address already registered")
				}
				d.ByHost[host] = row
			}
		}
	}
	if d.Strict && d.ByID["main"] == nil {
		return nil, errors.New("register the main website before activating partner domains")
	}
	return d, nil
}

func publicToolLogo(logo string) string {
	if strings.HasPrefix(logo, "/") && !strings.ContainsAny(logo, " \t\r\n") && !strings.HasPrefix(logo, "//") && !strings.ContainsAny(logo, "\\?#%") && !strings.Contains(logo, "..") {
		return logo
	}
	return ""
}

func (d *SiteDirectory) Lookup(host, id string) (*ToolSite, error) {
	if !d.canLookup() {
		return nil, errors.New("directory unavailable")
	}
	if (host == "") == (id == "") {
		return nil, ErrPartnerSiteNotFound
	}
	var current *ToolSite
	if id != "" {
		current = d.ByID[id]
	} else {
		host = ToolHostname(host)
		current = d.ByHost[host]
	}
	if current == nil || (host != "" && current.backupHost == host) {
		return nil, ErrPartnerSiteNotFound
	}
	cp := *current
	// Cached aliases are immutable. A caller or response filter must never
	// be able to change a subsequent lookup through the returned slices.
	cp.WebOrigins = append([]string(nil), current.WebOrigins...)
	cp.APIOrigins = append([]string(nil), current.APIOrigins...)
	for _, web := range cp.WebOrigins {
		if web == "https://"+host {
			cp.WebOrigin = web
			break
		}
	}
	if cp.SiteName == "" {
		cp.SiteName = strings.TrimPrefix(cp.WebOrigin, "https://")
	}
	return &cp, nil
}

// Only approved secondary model origins appear in the customer's copy menu.
func extraAPIEndpoints(origins []string) string {
	if len(origins) < 2 {
		return ""
	}
	type endpoint struct {
		Name     string `json:"name"`
		Endpoint string `json:"endpoint"`
	}
	items := make([]endpoint, 0, len(origins)-1)
	for _, origin := range origins[1:] {
		items = append(items, endpoint{Name: strings.TrimPrefix(origin, "https://"), Endpoint: origin})
	}
	data, _ := json.Marshal(items)
	return string(data)
}

// Use the existing post-save notification and startup path. Invalid entries
// must not turn a signed-in customer into a main-site customer.
func (s *SettingService) ReadSiteDirectory(ctx context.Context) (*SiteDirectory, error) {
	values, err := s.settingRepo.GetMultiple(ctx, []string{SettingKeyPartnerPolicy, SettingKeySiteName, SettingKeySiteLogo})
	if err != nil {
		return nil, err
	}
	return directoryFromSettings(values)
}

func directoryFromSettings(values map[string]string) (*SiteDirectory, error) {
	var policy PartnerPolicy
	if raw := values[SettingKeyPartnerPolicy]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &policy); err != nil {
			return nil, err
		}
	}
	return buildSiteDirectory(policy.VerifiedSites, values[SettingKeySiteName], values[SettingKeySiteLogo])
}

func (s *PartnerService) LookupToolSite(ctx context.Context, d *SiteDirectory, host, id string) (*ToolSite, error) {
	row, err := d.Lookup(host, id)
	if err != nil || row.SiteID == "main" {
		return row, err
	}
	// The directory may predate an address edit. Only this requested name
	// must still belong to this site; use fresh defaults and aliases in the reply.
	lookup := "partner-" + row.SiteID + ".localhost"
	if row.Managed {
		lookup = strings.TrimPrefix(row.WebOrigin, "https://")
		if host != "" {
			lookup = ToolHostname(host)
		}
		if lookup == "" || !row.BoundTo(lookup) {
			return nil, ErrPartnerSiteNotFound
		}
	}
	site, err := s.ResolveSite(ctx, lookup)
	if err != nil {
		return nil, err
	}
	if site == nil || !site.Enabled || site.ToolProfile == nil || site.ToolProfile.SiteID != row.SiteID || strconv.FormatInt(site.ID, 10) != row.SiteID {
		return nil, ErrPartnerSiteNotFound
	}
	row, err = (&SiteDirectory{ByID: map[string]*ToolSite{row.SiteID: site.ToolProfile}}).Lookup("", row.SiteID)
	if err != nil || row.WebOrigin == "" {
		return nil, ErrPartnerSiteNotFound
	}
	if host != "" {
		target := ToolHostname(host)
		if site.Temporary || !row.BoundTo(target) {
			return nil, ErrPartnerSiteNotFound
		}
		if row.ServesPage(target) {
			row.WebOrigin = "https://" + target
		}
	}
	row.SiteName = site.Name
	if row.SiteName == "" {
		row.SiteName = strings.TrimPrefix(row.WebOrigin, "https://")
	}
	row.LogoPath = publicToolLogo(site.Logo)
	return row, nil
}

// A different alias may have been added, removed or reordered since the
// directory was loaded. Never change the site selected for this request.
func (h *PartnerHost) AcceptsAddress(cached *ToolSite, authority, path string) bool {
	return cached != nil && h.ToolProfile != nil && cached.SiteID == h.ToolProfile.SiteID &&
		strconv.FormatInt(h.ID, 10) == cached.SiteID && h.ToolProfile.accepts(authority, path)
}

// A cold failure must stay closed until verified. Permit one recovery read
// per cooldown across simultaneous requests, only while the directory is down.
func (c *SiteDirectoryCache) Recover(ctx context.Context) *SiteDirectory {
	before := c.Load()
	if before == nil || before.canLookup() {
		return before
	}
	src := c.refresh.Load()
	next := c.nextAttempt.Load()
	now := time.Now()
	if src == nil || next > now.UnixNano() || !c.nextAttempt.CompareAndSwap(next, now.Add(5*time.Second).UnixNano()) {
		return before
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if sites := src.partnerSites.Load(); sites != nil {
		_ = sites.ReloadDomains(ctx)
		return c.Load()
	}
	if d, err := src.ReadSiteDirectory(ctx); err == nil && d != nil {
		// A settings save can finish while the recovery read is in flight.
		c.snapshot.CompareAndSwap(before, d)
	}
	return c.Load()
}

// Pass the same service used by the router's existing startup snapshot.
func (s *PartnerService) DirectorySource(settings *SettingService) {
	s.ToolDirectory.refresh.Store(settings)
	settings.partnerSites.Store(s)
}

func (s *PartnerService) InstallDirectory(d *SiteDirectory, err error) {
	if err != nil || d == nil {
		s.ToolDirectory.markRefreshFailed()
		return
	}
	s.ToolDirectory.Store(d)
}

func (d *SiteDirectory) MatchHTTP(authority string) (*ToolSite, bool) {
	if d == nil || d.Failed {
		return nil, false
	}
	name := strings.ToLower(authority)
	if bare, _, err := net.SplitHostPort(name); err == nil {
		name = bare
	}
	name = strings.TrimSuffix(name, ".")
	profile := d.ByHost[name]
	if profile == nil {
		return nil, false
	}
	return profile, true
}

func (row *ToolSite) ServesPage(host string) bool {
	if host != "" && host == row.backupHost {
		return true
	}
	for _, origin := range row.WebOrigins {
		if strings.TrimPrefix(origin, "https://") == host {
			return true
		}
	}
	return false
}

func (row *ToolSite) BoundTo(host string) bool {
	return row.ServesPage(host) || row.ServesAPI(host)
}

func (row *ToolSite) ServesAPI(host string) bool {
	for _, origin := range row.APIOrigins {
		if strings.TrimPrefix(origin, "https://") == host {
			return true
		}
	}
	return false
}

// No credentials, private brand fields, owner contacts or upstream account
// information are projected through the public lookup.
func (d *SiteDirectory) ResolveRequest(host, path string) (*ToolSite, bool) {
	row, found := d.MatchHTTP(host)
	if !found || !row.accepts(host, path) {
		return nil, false
	}
	return row, true
}

// Separate API addresses are defaults for new clients. Existing customers
// may continue using a registered website for the same authenticated routes.
func (row *ToolSite) accepts(authority, path string) bool {
	name := strings.ToLower(authority)
	if h, _, err := net.SplitHostPort(name); err == nil {
		name = h
	}
	name = strings.TrimSuffix(name, ".")
	if row.ServesPage(name) {
		return true
	}
	if !row.ServesAPI(name) {
		return false
	}
	return gatewayRequestPath(path) || row.SiteID != "main" && row.WebOrigin == "" && path == "/api/v1/settings/email-unsubscribe" || path == "/v1/usage" || path == "/v1/images/batches" || strings.HasPrefix(path, "/v1/images/batches/")
}

func (p *PartnerPolicy) VerifyMainAccess(host string) error {
	dir, err := buildSiteDirectory(p.VerifiedSites, "", "")
	if err != nil {
		return err
	}
	current, ok := dir.ResolveRequest(host, "/")
	if !ok || current.SiteID != "main" {
		return errors.New("keep the current administrator website registered on the main site")
	}
	return nil
}

// API-only aliases never serve sign-in, management, or the browser panel.
func gatewayRequestPath(path string) bool {
	for _, prefix := range []string{"/v1/", "/v1beta/", "/backend-api/", "/videos/", "/api/v3/", "/images/", "/audio/", "/chat/", "/files/", "/contents/", "/v3/", "/codex/", "/antigravity/"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	for _, endpoint := range []string{"/messages", "/responses", "/embeddings", "/models", "/files", "/videos", "/alpha/search", "/custom-voices", "/realtime", "/web_search", "/x_search", "/completions", "/stt", "/tts"} {
		if path == endpoint || strings.HasPrefix(path, endpoint+"/") {
			return true
		}
	}
	return false
}
