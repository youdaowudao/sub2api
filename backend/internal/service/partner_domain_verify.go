package service

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// The same check is used at both ends: Caddy requests permission on a
// loopback connection, then the application verifies the public TLS route.
const PartnerProbePath = "/.well-known/partner-routing"
const PartnerAskPath = "/internal/partner-tls"

type domainChecks struct {
	txt   func(context.Context, string) ([]string, error)
	probe func(context.Context, string, string) error
}

func checkPartnerHTTPS(ctx context.Context, host, want string) error {
	// Check the IP actually selected for the socket. Do not follow redirects,
	// inherit a proxy, pass cookies, or accept a certificate for another host.
	dialer := &net.Dialer{Control: checkPartnerSMTPDestination}
	tr := &http.Transport{DialContext: dialer.DialContext, DisableKeepAlives: true,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+PartnerProbePath, nil)
	if err != nil {
		return err
	}
	res, err := tr.RoundTrip(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, int64(len(want)+1)))
	if err != nil || res.StatusCode != http.StatusOK || string(data) != want {
		return errors.New("wrong routing confirmation")
	}
	return nil
}

func (s *PartnerService) BindPartnerDomains(ctx context.Context, owner int64, proof string) (*PartnerSite, error) {
	return s.verifyPartnerAddresses(ctx, owner, proof, domainChecks{net.DefaultResolver.LookupTXT, checkPartnerHTTPS})
}

// Recheck the saved draft on both sides of external work. The live addresses
// stay intact while the owner edits a different draft or the CA is unavailable.
func (s *PartnerService) verifyPartnerAddresses(ctx context.Context, owner int64, proof string, checks domainChecks) (*PartnerSite, error) {
	store, ok := s.sites.(partnerDomains)
	if !ok || proof == "" {
		return nil, ErrPartnerDomainChanged
	}
	state, err := s.Workspace(ctx, owner, false)
	if err != nil {
		return nil, err
	}
	site := state.Site
	if site == nil || site.Proof != proof || site.Requested == nil || site.Published == nil || !state.Ready {
		return nil, ErrPartnerDomainChanged
	}
	draft := SiteAddresses{Web: slices.Clone(site.Requested.Web), API: slices.Clone(site.Requested.API)}
	if err = draft.Normalize(); err != nil || (len(draft.Web)+len(draft.API) == 0 && len(site.Published.Web)+len(site.Published.API) == 0) {
		return nil, InvalidPartnerSetting("requested_addresses")
	}
	replacing := draft.Replaces(*site.Published)
	dir := s.ToolDirectory.Load()
	if dir == nil || dir.Failed || !dir.Strict {
		return nil, ErrPartnerDomainChanged
	}
	hosts := make(map[string]bool)
	var names []string
	for _, ls := range [][]string{draft.Web, draft.API} {
		for _, origin := range ls {
			name := strings.TrimPrefix(origin, "https://")
			if hosts[name] {
				continue
			}
			if platformAddress(name, state.Policy.DomainSuffix) || net.ParseIP(name) != nil {
				return nil, ErrPartnerDomainTaken
			}
			if row := dir.ByHost[name]; row != nil && (!row.Managed || row.SiteID != fmt.Sprint(site.ID)) {
				return nil, ErrPartnerDomainTaken
			}
			hosts[name] = true
			names = append(names, name)
		}
	}
	if replacing && site.DomainWaitSeconds > 0 {
		return nil, ErrPartnerDomainCooldown.WithMetadata(map[string]string{"wait_seconds": fmt.Sprint(site.DomainWaitSeconds)})
	}
	// Published names stay live during replacement. The TXT record is
	// address-specific and must be visible before reserving a new name.
	for _, name := range names {
		if slices.Contains(site.Published.Web, "https://"+name) || slices.Contains(site.Published.API, "https://"+name) {
			continue
		}
		lookup, cancel := context.WithTimeout(ctx, 8*time.Second)
		records, e := checks.txt(lookup, "_sub2api."+name+".")
		cancel()
		if e != nil || !slices.Contains(records, "sub2api="+proof) {
			return nil, infraerrors.BadRequest("PARTNER_DNS_PENDING", "尚未查到 "+name+" 的 TXT 归属记录，请检查解析生效后重试。原地址仍可用。")
		}
	}
	id, err := store.PreparePartnerDomains(ctx, owner, draft, proof)
	if err != nil {
		return nil, err
	}
	if id != site.ID {
		return nil, ErrPartnerDomainChanged
	}
	// Make verified names visible to the local TLS permission callback first.
	// They are absent from the routing map until every probe succeeds.
	s.domainChanged(ctx)
	for _, host := range names {
		probe, err := store.PartnerCertificate(ctx, host)
		if err != nil {
			return nil, err
		}
		if probe == "" {
			return nil, ErrPartnerDomainChanged
		}
		live, cancel := context.WithTimeout(ctx, 60*time.Second)
		err = checks.probe(live, host, probe)
		cancel()
		if err != nil {
			return nil, infraerrors.BadRequest("PARTNER_TLS_PENDING", "尚未确认 "+host+" 的 HTTPS 证书和本站入口。请检查解析后重试，原地址仍可用。")
		}
	}
	if err = store.PublishPartnerDomains(ctx, owner, draft, proof, replacing); err != nil {
		return nil, err
	}
	s.domainChanged(ctx)
	if replacing {
		now := time.Now()
		site.DomainReplacedAt = &now
	}
	site.Published = &draft
	site.Requested = &draft
	site.SetDomainView()
	return site, nil
}
