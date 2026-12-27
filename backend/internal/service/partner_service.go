package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var ErrPartnerSiteNotFound = infraerrors.NotFound("PARTNER_SITE_NOT_FOUND", "No partner site for this user")

type partnerIPKey struct{}

func WithPartnerClientIP(ctx context.Context, ip string) context.Context {
	return context.WithValue(ctx, partnerIPKey{}, ip)
}

func PartnerClientIP(ctx context.Context) string {
	ip, _ := ctx.Value(partnerIPKey{}).(string)
	return ip
}

// ToolDownloads belongs to the platform. Only the script URL is used on customer pages.
type ToolDownloads struct {
	HelperUnix   string `json:"helper_unix,omitempty"`
	ImageScript  string `json:"image_script,omitempty"`
	ImageUnix    string `json:"image_unix,omitempty"`
	Windows      string `json:"windows,omitempty"`
	Mac          string `json:"mac,omitempty"`
	ImageWindows string `json:"image_windows,omitempty"`
	ImageMac     string `json:"image_mac,omitempty"`
	CodexScripts string `json:"codex_scripts,omitempty"`
	HelperScript string `json:"helper_script,omitempty"`
}

func (tools *ToolDownloads) ScriptURL() string {
	if tools == nil {
		return ""
	}
	return tools.HelperScript
}

type PartnerPolicy struct {
	VerifiedSites     []VerifiedSite `json:"verified_sites,omitempty"`
	SettlementHours   *int           `json:"settlement_hours,omitempty"`
	CollectionEnabled bool           `json:"collection_enabled"`
	CollectionRate    float64        `json:"collection_rate"`
	GroupOffers       map[int64]bool `json:"group_offers,omitempty"`
	Tools             *ToolDownloads `json:"tools,omitempty"`
	Enabled           bool           `json:"enabled"`
	MinRecharge       float64        `json:"min_recharge"`
	MinDays           int            `json:"min_days"`
}

func (p PartnerPolicy) Validate() error {
	if p.SettlementHours != nil && *p.SettlementHours < 0 {
		return errors.New("partner_policy: 结算等待小时数不能小于零")
	}
	if math.IsNaN(p.CollectionRate) || math.IsInf(p.CollectionRate, 0) || p.CollectionRate < 0 || p.CollectionRate >= 100 {
		return errors.New("partner_policy: collection rate must leave a positive credit")
	}
	for i := range p.VerifiedSites {
		if err := p.VerifiedSites[i].Normalize(); err != nil {
			return err
		}
	}
	if _, err := buildSiteDirectory(p.VerifiedSites, "", ""); err != nil {
		return err
	}
	for id := range p.GroupOffers {
		if id < 1 {
			return errors.New("partner_policy: invalid group ID")
		}
	}
	if tools := p.Tools; tools != nil {
		for _, address := range []string{tools.Windows, tools.Mac, tools.ImageWindows, tools.ImageMac, tools.HelperUnix, tools.ImageScript, tools.ImageUnix, tools.HelperScript, tools.CodexScripts} {
			address = strings.ReplaceAll(address, "[host]", "example.org")
			if address != "" && (!strings.HasPrefix(address, "https://") || !validBrandURL(address, false) || strings.ContainsAny(address, "{}[]")) {
				return errors.New("partner_policy: use an HTTPS tool address")
			}
		}
	}
	if p.MinRecharge < 0 || math.IsNaN(p.MinRecharge) || math.IsInf(p.MinRecharge, 0) || p.MinDays < 0 {
		return errors.New("partner_policy: recharge and days must be non-negative")
	}
	return nil
}

func ParsePartnerPolicy(raw string) *PartnerPolicy {
	defaults := PartnerPolicy{CollectionRate: 1.6, MinRecharge: 100, MinDays: 15}
	p := defaults
	if json.Unmarshal([]byte(raw), &p) != nil || p.Validate() != nil {
		return &defaults
	}
	return &p
}

type PartnerSite struct {
	OnlinePayment bool           `json:"online_payment"`
	Requested     *SiteAddresses `json:"requested_addresses,omitempty"`
	Addresses     *SiteAddresses `json:"addresses,omitempty"`
	WalletBalance float64        `json:"wallet_balance"`
	ID            int64          `json:"id"`
	Name          string         `json:"name"`
	Logo          string         `json:"logo"`
	Host          string         `json:"host"`
	State         string         `json:"state"`
	Brand         *SiteBrand     `json:"site_brand"`
	OpenedBy      string         `json:"opened_by"`
	PauseReason   string         `json:"pause_reason"`
	CreatedAt     time.Time      `json:"created_at"`
}

type PartnerWorkspace struct {
	Site     *PartnerSite   `json:"site"`
	Policy   *PartnerPolicy `json:"policy"`
	Recharge float64        `json:"recharge"`
	AgeDays  int            `json:"age_days"`
	Eligible bool           `json:"eligible"`
}

type PartnerSnapshot struct {
	Site         *PartnerSite
	RegisteredAt time.Time
	AsOf         time.Time
	Settings     map[string]string
}

type PartnerRepository interface {
	ReadFinance(context.Context, PartnerScope, int, int) (*PartnerFinance, error)
	PostFinance(context.Context, PartnerScope, FinanceCommand) error
	AutoStockSites(context.Context) ([]int64, error)
	ReconcileSites(context.Context) ([]PartnerDiscrepancy, error)
	OwnerTransfer(ctx context.Context, ownerID int64) (*PartnerOwnerTransfer, error)
	TransferToWallet(ctx context.Context, ownerID, expectedSite int64, amount float64) (*PartnerOwnerTransfer, error)
	PartnerGroupCatalog(ctx context.Context, ownerID int64) (*PartnerGroupCatalog, error)
	StorePartnerGroups(ctx context.Context, ownerID int64, rows []PartnerGroupRow, assistant ...*AssistantGroupEdit) error
	ListBalanceCodes(ctx context.Context, ownerID int64, batchID int64, offset, limit int) ([]PartnerBalanceCode, int64, error)
	VoidBalanceCodes(ctx context.Context, ownerID int64, ids []int64) (int64, error)
	ListCustomerReceipts(ctx context.Context, ownerID, customerID int64, offset, limit int) ([]PartnerCustomerReceipt, int64, error)
	MoveCustomerMoney(ctx context.Context, ownerID, customerID int64, op PartnerCustomerTransfer) (*PartnerTransferResult, error)
	ListWalletEntries(ctx context.Context, ownerID int64, offset, limit int) ([]PartnerWalletEntry, int64, error)
	ListInvitations(ctx context.Context, ownerID int64, offset, limit int) ([]PartnerInvitation, int64, error)
	VoidInvitations(ctx context.Context, ownerID int64, ids []int64) (int64, error)
	Directory(ctx context.Context, query PartnerDirectoryQuery) (*PartnerDirectory, error)
	SetState(ctx context.Context, actorID, siteID int64, active bool, reason string) error
	ReadEvents(ctx context.Context, scope PartnerScope, offset, limit int) ([]PartnerEvent, int64, error)
	ListCustomers(ctx context.Context, scope PartnerScope, search string, offset, limit int) ([]PartnerCustomer, int64, error)
	SetCustomerState(ctx context.Context, scope PartnerScope, userID int64, active bool, reason string) error
	ReadRegistration(ctx context.Context, ownerID int64) (map[string]string, error)
	UpdateRegistration(ctx context.Context, ownerID int64, settings map[string]string) error
	FindSiteByHost(ctx context.Context, host string) (*PartnerHost, error)
	OwnerSnapshot(ctx context.Context, ownerID int64, lock bool) (*PartnerSnapshot, error)
	CreateSite(ctx context.Context, ownerID int64, reason string, defaults map[string]string) (*PartnerSite, error)
	UpdateBrand(ctx context.Context, ownerID int64, name, logo string, brand *SiteBrand, online *bool, requested *SiteAddresses) (*PartnerSite, error)
	InTransaction(ctx context.Context, fn func(context.Context) error) error
}

type PartnerService struct {
	ToolDirectory      SiteDirectoryCache
	financeAuth        *TotpService
	verificationCipher SecretEncryptor
	sites              PartnerRepository
	codes              RedeemCodeRepository
}

func ProvidePartnerService(sites PartnerRepository, codes RedeemCodeRepository, cipher SecretEncryptor, auth *TotpService, wheel *TimingWheelService, db *sql.DB) *PartnerService {
	s := NewPartnerService(sites, codes)
	s.verificationCipher = cipher
	s.financeAuth = auth
	s.scheduleFinance(wheel, db)
	return s
}

func NewPartnerService(sites PartnerRepository, codes RedeemCodeRepository) *PartnerService {
	return &PartnerService{sites: sites, codes: codes}
}

// The same recharge calculation is used in the admin balance history.
// Re-evaluate on submission, irrespective of what the browser last displayed.
func (s *PartnerService) Workspace(ctx context.Context, ownerID int64, create bool) (*PartnerWorkspace, error) {
	var result *PartnerWorkspace
	load := func(ctx context.Context) error {
		snapshot, err := s.sites.OwnerSnapshot(ctx, ownerID, create)
		if err != nil {
			return err
		}
		result = &PartnerWorkspace{Site: snapshot.Site, Policy: ParsePartnerPolicy(snapshot.Settings[SettingKeyPartnerPolicy])}
		// A list of private groups is only for the platform administrator.
		result.Policy.GroupOffers = nil
		if snapshot.Site != nil {
			for _, v := range result.Policy.VerifiedSites {
				if v.SiteID == strconv.FormatInt(snapshot.Site.ID, 10) {
					snapshot.Site.Addresses = &v.SiteAddresses
					break
				}
			}
		}
		result.Policy.VerifiedSites = nil
		if snapshot.Site != nil && snapshot.Site.Addresses != nil && len(snapshot.Site.Addresses.Web) > 0 {
			snapshot.Site.Host = strings.TrimPrefix(snapshot.Site.Addresses.Web[0], "https://")
		}
		if snapshot.Site != nil {
			return nil
		}
		if !result.Policy.Enabled {
			if create {
				return infraerrors.Forbidden("PARTNER_DISABLED", "Partner sites are disabled")
			}
			return nil
		}
		result.Recharge, err = s.codes.SumPositiveBalanceByUser(ctx, ownerID)
		if err != nil {
			return err
		}
		result.AgeDays = int(snapshot.AsOf.Sub(snapshot.RegisteredAt) / (24 * time.Hour))
		reason := result.qualification()
		result.Eligible = reason != ""
		if !create {
			return nil
		}
		if !result.Eligible {
			return infraerrors.Forbidden("PARTNER_NOT_ELIGIBLE", "Neither partner site requirement is met")
		}
		// Only registration choices are copied. Blacklists, bonuses, brand, and credentials start empty.
		delete(snapshot.Settings, SettingKeyPartnerPolicy)
		snapshotEmailSignupConcurrency(snapshot.Settings)
		result.Site, err = s.sites.CreateSite(ctx, ownerID, reason, snapshot.Settings)
		return err
	}
	var err error
	if create {
		err = s.sites.InTransaction(ctx, load)
	} else {
		err = load(ctx)
	}
	if err != nil {
		return nil, err
	}
	if result.Site == nil {
		result.Policy.Tools = nil
	}
	return result, nil
}

// Derive the concurrency the main email signup flow actually grants. Store
// only that value so future source overrides cannot change an existing site.
func snapshotEmailSignupConcurrency(values map[string]string) {
	provider := parseProviderDefaultGrantSettings(values, emailAuthSourceDefaultKeys)
	if provider.GrantOnSignup && provider.Concurrency > 0 {
		values[SettingKeyDefaultConcurrency] = strconv.Itoa(provider.Concurrency)
	}
	delete(values, SettingKeyAuthSourceDefaultEmailGrantOnSignup)
	delete(values, SettingKeyAuthSourceDefaultEmailConcurrency)
}

func (w *PartnerWorkspace) qualification() string {
	paid := w.Recharge >= w.Policy.MinRecharge
	old := w.AgeDays >= w.Policy.MinDays
	switch {
	case paid && old:
		return "both"
	case paid:
		return "recharge"
	case old:
		return "age"
	default:
		return ""
	}
}

func (s *PartnerService) SaveBrand(ctx context.Context, ownerID int64, name, logo string, brand *SiteBrand, online *bool, requested *SiteAddresses) (*PartnerSite, error) {
	b, err := NormalizeSiteBrand(brand)
	if err != nil {
		return nil, infraerrors.BadRequest("INVALID_SITE_BRAND", err.Error())
	}
	logo = strings.TrimSpace(logo)
	if !validBrandURL(logo, true) {
		return nil, infraerrors.BadRequest("INVALID_SITE_LOGO", "Invalid logo URL")
	}
	if requested != nil && (requested.Normalize() != nil || len(requested.Web) == 0 && len(requested.API) > 0) {
		return nil, InvalidPartnerSetting("requested_addresses")
	}
	return s.sites.UpdateBrand(ctx, ownerID, strings.TrimSpace(name), logo, b, online, requested)
}
