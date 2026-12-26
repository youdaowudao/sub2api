package service

import (
	"context"
	"sync"
)

// Only live preview connections are retained, never keys or user objects.
// Database-backed ordinary requests keep their request-scoped host. A worker
// takes a private copy for each new turn, so an edit cannot reprice in-flight work.
type PartnerTurns struct {
	mu       sync.RWMutex
	host     PartnerHost
	online   bool
	platform bool
}

var partnerConnections sync.Map

func WatchPartnerTurns(site *PartnerHost) *PartnerTurns {
	if site == nil {
		return nil
	}
	turns := &PartnerTurns{host: *site, online: site.Enabled, platform: true}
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
	h, active := t.host, t.online && t.platform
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
		t.host.GroupOffers = p.GroupOffers
	})
}
