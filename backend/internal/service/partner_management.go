package service

import (
	"context"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

type PartnerDirectoryQuery struct {
	Search        string
	Offset, Limit int
}

type PartnerDirectory struct {
	Sites     []PartnerSummary `json:"sites"`
	Total     int64            `json:"total"`
	Running   int64            `json:"running"`
	Customers int64            `json:"customers"`
}

type PartnerSummary struct {
	Requested   *SiteAddresses `json:"requested_addresses,omitempty"`
	ID          int64          `json:"id"`
	OwnerID     int64          `json:"owner_id"`
	Email       string         `json:"email"`
	Host        string         `json:"host"`
	Name        string         `json:"name"`
	OwnerPaused bool           `json:"owner_paused"`
	AdminPaused bool           `json:"admin_paused"`
	State       string         `json:"state"`
	PauseReason string         `json:"pause_reason"`
	Customers   int64          `json:"customers"`
	CreatedAt   time.Time      `json:"created_at"`
}

// Handlers derive this scope from the authenticated user and the route group.
// The owner route always joins on the authenticated account, even for reads.
type PartnerScope struct {
	ActorID int64
	SiteID  int64
	Admin   bool
}

// PartnerOperation returns the effective serving state and the independent holds.
type PartnerOperation struct {
	Active      bool   `json:"active"`
	SiteID      int64  `json:"-"`
	State       string `json:"state"`
	OwnerPaused bool   `json:"owner_paused"`
	AdminPaused bool   `json:"admin_paused"`
	PauseReason string `json:"pause_reason"`
}

type PartnerEvent struct {
	ID        int64          `json:"id"`
	SiteID    int64          `json:"site_id"`
	ActorID   int64          `json:"actor_id"`
	Action    string         `json:"action"`
	Before    map[string]any `json:"before"`
	After     map[string]any `json:"after"`
	Reason    string         `json:"reason"`
	IP        string         `json:"ip"`
	CreatedAt time.Time      `json:"created_at"`
}

type PartnerCustomer struct {
	ID          int64     `json:"id"`
	SiteID      int64     `json:"site_id"`
	Email       string    `json:"email"`
	Username    string    `json:"username"`
	Status      string    `json:"status"`
	Reason      string    `json:"reason"`
	Balance     float64   `json:"balance"`
	Concurrency int       `json:"concurrency"`
	RPM         int       `json:"rpm"`
	CreatedAt   time.Time `json:"created_at"`
}

func (s *PartnerService) Directory(ctx context.Context, q PartnerDirectoryQuery) (*PartnerDirectory, error) {
	return s.sites.Directory(ctx, q)
}

func (s *PartnerService) SetState(ctx context.Context, scope PartnerScope, active bool, reason string) (PartnerOperation, error) {
	row, err := s.sites.SetState(ctx, scope, active, reason)
	if err == nil {
		row.Active = row.State == "active"
		notifyPartnerState(row.SiteID, row.Active)
	}
	return row, err
}

func (s *PartnerService) Events(ctx context.Context, scope PartnerScope, offset, limit int) ([]PartnerEvent, int64, error) {
	return s.sites.ReadEvents(ctx, scope, offset, limit)
}
func (s *PartnerService) Customers(ctx context.Context, scope PartnerScope, search string, offset, limit int) ([]PartnerCustomer, int64, error) {
	return s.sites.ListCustomers(ctx, scope, search, offset, limit)
}

// Keep the original user status cache invalidation after the scoped state and
// operation log have committed. Identity, balances and historical orders stay put.
func (u *UserService) ChangePartnerCustomerStatus(ctx context.Context, p *PartnerService, scope PartnerScope, id int64, active bool, reason string) error {
	err := p.sites.SetCustomerState(ctx, scope, id, active, reason)
	if err != nil {
		return err
	}
	if u.authCacheInvalidator != nil {
		u.authCacheInvalidator.InvalidateAuthCacheByUserID(ctx, id)
	}
	return nil
}

func InvalidPartnerSetting(key string) error {
	return infraerrors.BadRequest("INVALID_PARTNER_SETTING", "Invalid site setting: "+key)
}
