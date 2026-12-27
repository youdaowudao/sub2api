package service

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/redis/go-redis/v9"
)

type PartnerAllocation struct {
	Prefix, Suffix string
	Reserved       []string
}

func (p *PartnerPolicy) DomainReady() bool {
	if p.DomainSuffix == "" || ToolHostname(p.DomainSuffix) != p.DomainSuffix {
		return false
	}
	for _, row := range p.VerifiedSites {
		if row.SiteID == "main" && len(row.Web) > 0 {
			return true
		}
	}
	return false
}

// Labels on the public wildcard must be one DNS component. Preserve the
// spelling through a later username change by allocating only at creation.
func temporaryLabel(username, email string) string {
	username, _, _ = strings.Cut(username, "@")
	mailbox, _, _ := strings.Cut(email, "@")
	mailbox, _, _ = strings.Cut(mailbox, "+")
	for _, raw := range []string{username, mailbox} {
		var b strings.Builder
		letter := false
		for _, c := range raw {
			switch {
			case c >= 'A' && c <= 'Z':
				c += 'a' - 'A'
			case c >= 'a' && c <= 'z':
			case c >= '0' && c <= '9':
				b.WriteRune(c)
				continue
			default:
				continue
			}
			letter = true
			b.WriteRune(c)
		}
		if letter {
			return b.String()
		}
	}
	// Numeric mailboxes (including QQ) have no usable English prefix.
	raw := make([]byte, 10)
	rand.Read(raw)
	for i, n := range raw {
		raw[i] = 'a' + n%26
	}
	return string(raw)
}

func platformAddress(host, suffix string) bool {
	return suffix != "" && (host == suffix || strings.HasSuffix(host, "."+suffix))
}

func (p *PartnerPolicy) Allocate(username, email string) PartnerAllocation {
	a := PartnerAllocation{Prefix: temporaryLabel(username, email), Suffix: p.DomainSuffix}
	for _, label := range []string{"api", "admin", "www"} {
		a.Reserved = append(a.Reserved, label+"."+a.Suffix)
	}
	for _, row := range p.VerifiedSites {
		for _, origins := range [][]string{row.Web, row.API} {
			for _, origin := range origins {
				a.Reserved = append(a.Reserved, strings.TrimPrefix(origin, "https://"))
			}
		}
	}
	return a
}

// Only a successful custom hostname swap starts a new hour. Changing which
// entry is preferred, adding a backup and withdrawing a broken route remain safe.
func (a SiteAddresses) Replaces(live SiteAddresses) bool {
	names := func(o SiteAddresses) map[string]bool {
		result := make(map[string]bool)
		for _, role := range [][]string{o.Web, o.API} {
			for _, origin := range role {
				result[origin] = true
			}
		}
		return result
	}
	old, next := names(live), names(a)
	missing := func(from, in map[string]bool) bool {
		for host := range from {
			if !in[host] {
				return true
			}
		}
		return false
	}
	return missing(old, next) && missing(next, old)
}

func (site *PartnerSite) SetDomainView() {
	site.DomainWaitSeconds = 0
	if site.DomainReplacedAt != nil {
		remain := time.Until(site.DomainReplacedAt.Add(time.Hour))
		if remain > 0 {
			site.DomainWaitSeconds = int((remain + time.Second - 1) / time.Second)
		}
	}
	if site.Published == nil {
		return
	}
	if site.Temporary == "" && site.Host != "" && !strings.HasSuffix(site.Host, ".localhost") {
		site.Temporary = "https://" + site.Host
	}
	site.Addresses = site.Published
	if site.Temporary != "" {
		site.Host = strings.TrimPrefix(site.Temporary, "https://")
	}
	if len(site.Published.Web) > 0 {
		site.Host = strings.TrimPrefix(site.Published.Web[0], "https://")
	}
}

// Only explicitly published origins can be copied to end-user tools. The
// platform name remains reachable for the owner's diagnostics.
func PartnerProfile(id int64, host string, official SiteAddresses) *ToolSite {
	row := &ToolSite{Managed: true, Version: 1, SiteID: strconv.FormatInt(id, 10), WebOrigins: official.Web, APIOrigins: official.API}
	if len(row.WebOrigins) > 0 {
		row.WebOrigin = row.WebOrigins[0]
		if len(row.APIOrigins) == 0 {
			row.APIOrigins = []string{row.WebOrigin}
		}
	}
	if len(row.APIOrigins) > 0 {
		row.APIOrigin = row.APIOrigins[0]
	}
	row.backupHost = host
	return row
}

// The existing owner record stores the draft independently from live aliases.
type ManagedBinding struct {
	ID        int64
	Pending   []string
	Backup    string
	Published SiteAddresses
}

type bindingReader interface {
	Bindings(context.Context) ([]ManagedBinding, error)
}

type partnerDomains interface {
	Bindings(context.Context) ([]ManagedBinding, error)
	PreparePartnerDomains(context.Context, int64, SiteAddresses, string) (int64, error)
	PublishPartnerDomains(context.Context, int64, SiteAddresses, string, bool) error
	PartnerCertificate(context.Context, string) (string, error)
}

func (d *SiteDirectory) addBindings(bindings []ManagedBinding) error {
	if len(bindings) > 0 && d.ByID["main"] == nil {
		return errors.New("primary directory not ready")
	}
	for _, binding := range bindings {
		for _, name := range binding.Pending {
			if d.pendingTLS == nil {
				d.pendingTLS = make(map[string]bool)
			}
			d.pendingTLS[name] = true
		}
		row := PartnerProfile(binding.ID, binding.Backup, binding.Published)
		if _, present := d.ByID[row.SiteID]; present {
			return errors.New("duplicate site registration")
		}
		d.ByID[row.SiteID] = row
		for _, origins := range [][]string{row.WebOrigins, row.APIOrigins, {"https://" + binding.Backup}} {
			for _, origin := range origins {
				host := strings.TrimPrefix(origin, "https://")
				if ToolHostname(host) != host || host == "" {
					return errors.New("invalid registered origin")
				}
				if prev := d.ByHost[host]; prev != nil && prev.SiteID != row.SiteID {
					return errors.New("conflicting registration")
				}
				d.ByHost[host] = row
			}
		}
	}
	return nil
}

func (s *PartnerService) loadBindings(ctx context.Context, d *SiteDirectory) error {
	data, ok := s.sites.(bindingReader)
	if !ok {
		return nil
	}
	aliases, err := data.Bindings(ctx)
	if err != nil {
		return err
	}
	return d.addBindings(aliases)
}

func (s *PartnerService) domainChanged(ctx context.Context) {
	if s.onDomainChange != nil {
		s.onDomainChange(ctx)
	} else if s.ToolDirectory.refresh.Load() != nil {
		s.reloadAfterChange()
	}
}

func (s *PartnerService) ReloadDomains(ctx context.Context) error {
	if s == nil {
		return nil
	}
	src := s.ToolDirectory.refresh.Load()
	if src == nil {
		return nil
	}
	s.ToolDirectory.mu.Lock()
	defer s.ToolDirectory.mu.Unlock()
	dir, err := src.ReadSiteDirectory(ctx)
	if err == nil {
		err = s.loadBindings(ctx, dir)
	}
	if err != nil {
		slog.Warn("domain directory refresh failed", "err", err)
		return err
	}
	s.installBindings(dir)
	return nil
}

func (s *PartnerService) installBindings(d *SiteDirectory) {
	s.ToolDirectory.Store(d)
	s.ToolDirectory.failedRefresh.Store(false)
	updatePartnerTurns(func(t *PartnerTurns) {
		h := t.host
		if !h.Managed {
			return
		}
		host := h.RequestHost
		if host == "" {
			host = h.Host
		}
		row := d.ByHost[host]
		t.addressOnline = row != nil && row.SiteID == strconv.FormatInt(h.ID, 10)
	})
}

// The caller serializes the original settings read and this installation.
func (s *PartnerService) loadInitial(ctx context.Context, raw map[string]string) error {
	d, err := directoryFromSettings(raw)
	if err == nil {
		err = s.loadBindings(ctx, d)
	}
	if err != nil {
		return err
	}
	s.installBindings(d)
	return nil
}

func (s *PartnerService) reloadAfterChange() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.ReloadDomains(ctx); err != nil {
		s.ToolDirectory.failedRefresh.Store(true)
	}
}

func (s *SettingService) ReloadPartnerDomains(ctx context.Context) error {
	return s.partnerSites.Load().ReloadDomains(ctx)
}

var (
	ErrPartnerDomainCooldown = infraerrors.Conflict("PARTNER_DOMAIN_COOLDOWN", "每小时可更换一次域名，请等倒计时结束后再试")
	ErrPartnerDomainChanged  = infraerrors.Conflict("PARTNER_DOMAIN_CHANGED", "域名设置已更新，请刷新后重新核验")
	ErrPartnerDomainTaken    = infraerrors.Conflict("PARTNER_DOMAIN_TAKEN", "这个网址已被使用，请检查填写的地址")
)

func (s *PartnerService) CertificateProbe(ctx context.Context, host string) (string, error) {
	store, ok := s.sites.(partnerDomains)
	if !ok || host == "" || ToolHostname(host) != host {
		return "", ErrPartnerSiteNotFound
	}
	directory := s.ToolDirectory.Load()
	if directory == nil || directory.Failed || !directory.Strict {
		return "", ErrPartnerSiteNotFound
	}
	if known := directory.ByHost[host]; known == nil && !directory.pendingTLS[host] || known != nil && (!known.Managed || known.backupHost == host) {
		return "", ErrPartnerSiteNotFound
	}
	return store.PartnerCertificate(ctx, host)
}

const partnerDirectoryTopic = "partner:directory:changed"

// The publish is a wakeup only. Startup, reconnect and the worker handoff
// recover the actual committed state. No periodic reads on the request path.
func (s *PartnerService) WatchDirectory(rdb *redis.Client) {
	if s == nil || rdb == nil {
		return
	}
	s.ToolDirectory.changes.Do(func() {
		sender := rand.Text()
		sub := rdb.Subscribe(context.Background(), partnerDirectoryTopic)
		s.onDomainChange = func(ctx context.Context) {
			s.reloadAfterChange()
			if err := rdb.Publish(context.WithoutCancel(ctx), partnerDirectoryTopic, sender).Err(); err != nil {
				slog.Warn("directory change not broadcast", "err", err)
				time.AfterFunc(time.Second, func() { _ = rdb.Publish(context.Background(), partnerDirectoryTopic, sender).Err() })
			}
		}
		go func() {
			defer sub.Close()
			for event := range sub.ChannelWithSubscriptions() {
				switch msg := event.(type) {
				case *redis.Message:
					if msg.Payload != sender {
						s.reloadAfterChange()
					}
				case *redis.Subscription:
					s.reloadAfterChange()
				}
			}
		}()
	})
}

// An administrator saving an old settings tab cannot take a live address
// away from a tenant or change its routing to the main site.
func (s *SettingService) CheckManagedOrigins(p *PartnerPolicy) error {
	sites := s.partnerSites.Load()
	if sites == nil {
		return nil
	}
	live := sites.ToolDirectory.Load()
	if live == nil || live.Failed {
		return nil
	}
	for _, entry := range p.VerifiedSites {
		if v := live.ByID[entry.SiteID]; v != nil && v.Managed {
			return ErrPartnerDomainTaken
		}
		for _, set := range [][]string{entry.Web, entry.API} {
			for _, origin := range set {
				name := strings.TrimPrefix(websiteOrigin(origin), "https://")
				if row := live.ByHost[name]; row != nil && row.Managed {
					return ErrPartnerDomainTaken
				}
			}
		}
	}
	return nil
}
