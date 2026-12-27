package service

import (
	"context"
	"slices"
	"strconv"
	"sync"
)

// Only live preview connections are retained, never keys or user objects.
// Database-backed ordinary requests keep their request-scoped host. A worker
// takes a private copy for each new turn, so an edit cannot reprice in-flight work.
type PartnerTurns struct {
	mu            sync.RWMutex
	host          PartnerHost
	online        bool
	platform      bool
	addressOnline bool
}

var partnerConnections sync.Map

func WatchPartnerTurns(site *PartnerHost) *PartnerTurns {
	if site == nil {
		return nil
	}
	turns := &PartnerTurns{host: *site, online: site.Enabled, platform: true, addressOnline: true}
	partnerConnections.Store(turns, struct{}{})
	return turns
}

func (t *PartnerTurns) Close() {
	if t != nil {
		partnerConnections.Delete(t)
	}
}

func (t *PartnerTurns) Current(ctx context.Context) (context.Context, bool) {
	if t == nil {
		return ctx, true
	}
	t.mu.RLock()
	h, active := t.host, t.online && t.platform && t.addressOnline
	t.mu.RUnlock()
	return WithPartnerHost(ctx, &h), active
}

func updatePartnerTurns(apply func(*PartnerTurns)) {
	partnerConnections.Range(func(k, _ any) bool {
		t, ok := k.(*PartnerTurns)
		if !ok || t == nil {
			return true
		}
		t.mu.Lock()
		apply(t)
		t.mu.Unlock()
		return true
	})
}

func notifyPartnerQuote(owner, revision int64) {
	updatePartnerTurns(func(t *PartnerTurns) {
		if t.host.OwnerID == owner && t.host.PriceRevision < revision {
			t.host.PriceRevision = revision
		}
	})
}

func notifyPartnerState(site int64, active bool) {
	updatePartnerTurns(func(t *PartnerTurns) {
		if t.host.ID == site {
			t.online = active
		}
	})
}

func notifyPartnerPolicy(p *PartnerPolicy) {
	updatePartnerTurns(func(t *PartnerTurns) {
		t.platform = p.Enabled
		if !t.host.Managed {
			t.addressOnline = partnerAddressOnline(t.host, p)
		}
		t.host.GroupOffers = p.GroupOffers
	})
}

func partnerAddressOnline(h PartnerHost, p *PartnerPolicy) bool {
	if len(p.VerifiedSites) == 0 {
		return h.ToolProfile == nil
	}
	id := strconv.FormatInt(h.ID, 10)
	for _, site := range p.VerifiedSites {
		if site.SiteID == id {
			if h.ToolProfile == nil {
				return true
			}
			name := h.RequestHost
			if name == "" {
				name = h.Host
			}
			return slices.Contains(site.Web, "https://"+name) || slices.Contains(site.API, "https://"+name)
		}
	}
	return false
}
