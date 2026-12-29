package service

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

const (
	VideoRelayStatusSubmitting  = "submitting"
	VideoRelayStatusUnconfirmed = "unconfirmed"
	VideoRelayStatusQueued      = "queued"
	VideoRelayStatusInProgress  = "in_progress"
	VideoRelayStatusCompleted   = "completed"
	VideoRelayStatusFailed      = "failed"

	VideoRelayHeld     = "held"
	VideoRelayCharged  = "charged"
	VideoRelayRefunded = "refunded"

	VideoRelayNotSent          = "not_sent"
	VideoRelayUpstreamRejected = "upstream_rejected"
	VideoRelayUpstreamFailed   = "upstream_failed"
	VideoRelayUnconfirmed      = "unconfirmed_unresolvable"
	VideoRelayTrackingExpired  = "tracking_expired"
	VideoRelayAccountDeleted   = "account_deleted"
	VideoRelayAPIKeyDeleted    = "api_key_deleted"
	VideoRelayUserDeleted      = "user_deleted"
)

var (
	ErrVideoRelayNotFound           = errors.New("video task not found")
	ErrVideoRelaySendBlocked        = errors.New("video route is confirming an earlier submission")
	ErrVideoRelayNoSend             = errors.New("task is no longer eligible to submit a video")
	ErrVideoRelayLeaseLost          = errors.New("video tracking lease is no longer current")
	ErrVideoRelayQueueUnavailable   = errors.New("video queue cannot accept another order")
	ErrVideoRelayInlineCapacity     = errors.New("video inline queue capacity temporarily unavailable")
	ErrVideoRelayReserveUncertain   = errors.New("video acceptance commit is uncertain")
	ErrVideoRelayGrantUncertain     = errors.New("video send authorization commit is uncertain")
	ErrVideoRelayQueueSourceChanged = errors.New("video queue source changed during authorization")
)

type VideoRelayTask struct {
	PartnerSiteID       int64   `json:"-"`
	PartnerPurchaseRate float64 `json:"-"`

	OpsDiagnostic                 string `json:"-"`
	LateSubmissionEvidenceApplied bool   `json:"-"`
	LateRefundCorrectionApplied   bool   `json:"-"`
	TaskID                        string
	UserID                        int64
	PayerID                       int64
	QuotaExceeded                 bool
	APIKeyID                      int64
	GroupID                       int64
	AccountID                     int64

	Model                       string
	UpstreamModel               string
	Seconds                     int
	Resolution                  string
	TotalCost                   float64
	TotalCostText               string `json:"-"`
	HoldAmount                  float64
	HoldAmountText              string                      `json:"-"`
	ChargedAmountText           *string                     `json:"-"`
	ReservationQuote            *VideoRelayReservationQuote `json:"-"`
	BillingSnapshotRaw          []byte                      `json:"-"`
	BillingCompletionObservedAt *time.Time                  `json:"-"`
	BillingReconciliationRaw    []byte                      `json:"-"`
	BillingGrantedAt            time.Time                   `json:"-"`
	BillingSnapshotPresent      bool                        `json:"-"`
	BillingBasis                *string                     `json:"-"`
	BillingReferenceSeconds     *string                     `json:"-"`

	RateMultiplier float64
	// UpstreamCost is the optional submission-time estimate, not a customer charge.
	// A nil value means unknown; an explicit zero remains a known cost.
	UpstreamCost     *float64
	UpstreamCostText *string `json:"-"`

	SiteFingerprint       string
	CredentialFingerprint string
	RouteFingerprint      string
	UpstreamTaskID        string
	UpstreamRequestID     string

	Status        string
	BillingState  string
	Progress      int
	ErrorMessage  string
	FailureReason string

	SentAt       *time.Time
	LastLookupAt *time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
	SettledAt    *time.Time
	NextCheckAt  *time.Time

	// Private storage fields. A blank state denotes a legacy/unmanaged task.
	StorageState       string     `json:"-"`
	StorageDueAt       *time.Time `json:"-"`
	StorageKey         string     `json:"-"`
	StorageTarget      string     `json:"-"`
	StorageSize        *int64     `json:"-"`
	StorageVersion     string     `json:"-"`
	StorageAttempts    int        `json:"-"`
	StorageError       string     `json:"-"`
	StorageReadAt      time.Time  `json:"-"`
	StorageMayTransfer bool       `json:"-"`

	// TrackingLease is set only for an owned background claim. A foreground
	// read can see NextCheckAt without acquiring the right to use this lease.
	TrackingLease         *time.Time
	TrackingStartedAt     time.Time
	TrackingSourceRemoval string

	// A transient observation is used only on a local copy for foreground progress.
	StatusIDObservation *VideoRelayStatusIDObservation `json:"-"`

	// Transient admission/claim data; never part of a regular task projection.
	QueuedPayload       []byte `json:"-"`
	QueuedInlinePayload string `json:"-"` // Only present at admission, never returned from a queue claim.
	QueuedInlineLength  int64  `json:"-"` // Actual database byte length, only present on a claim.
	QueueUserLimit      int    `json:"-"`
	QueuePending        bool   `json:"-"`
}

const VideoRelayConfirmationWindow = 30 * time.Minute

func (task *VideoRelayTask) BalancePayerID() int64 {
	if task.PayerID > 0 {
		return task.PayerID
	}
	return task.UserID
}

func (task *VideoRelayTask) IsEnterpriseMember() bool {
	return task.BalancePayerID() != task.UserID
}

func (task *VideoRelayTask) UsageRequestID() string {
	return "video_relay:" + task.TaskID
}

func (task *VideoRelayTask) CanDownload() bool {
	return task.Status == VideoRelayStatusCompleted && task.BillingState == VideoRelayCharged &&
		ValidVideoRelayUpstreamTaskID(task.UpstreamTaskID)
}

func (task *VideoRelayTask) CanLookupSubmission() bool {
	return task.SentAt != nil && !ValidVideoRelayUpstreamTaskID(task.UpstreamTaskID) &&
		(task.BillingState == VideoRelayHeld ||
			(task.BillingState == VideoRelayRefunded && task.FailureReason == VideoRelayUnconfirmed))
}

func ValidVideoRelayTaskID(id string) bool {
	const prefix = "video_"
	if len(id) != len(prefix)+32 || !strings.HasPrefix(id, prefix) {
		return false
	}
	for i := len(prefix); i < len(id); i++ {
		c := id[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// VideoRelayGroup identifies groups whose video endpoints use the OpenAI relay.
func VideoRelayGroup(platform string, cards []ChannelModelPricing) bool {
	return platform == PlatformOpenAI || platform == PlatformComposite && groupHasVideoRules(cards)
}

func isVideoRelayGroupPlatform(platform string) bool {
	return platform == PlatformOpenAI || platform == PlatformComposite
}

func IsOpenAIVideoRelayRoute(key *APIKey, method, template string) bool {
	if key == nil || key.Group == nil || !VideoRelayGroup(key.Group.Platform, key.Group.ModelPricing) {
		return false
	}
	switch template {
	case "/v1/videos", "/videos":
		return method == http.MethodPost || method == http.MethodGet
	case "/v1/videos/:request_id", "/videos/:request_id", "/v1/videos/:request_id/content", "/videos/:request_id/content":
		return method == http.MethodGet
	default:
		return false
	}
}

func isVideoRelayRequestPath(path string) bool {
	path = strings.TrimPrefix(path, "/v1/")
	prefix := "videos"
	path = strings.TrimPrefix(path, "/")
	if path == prefix {
		return true
	}
	id, ok := strings.CutPrefix(path, prefix+"/")
	return ok && ValidVideoRelayTaskID(strings.TrimSuffix(id, "/content"))
}

func ValidVideoRelayUpstreamTaskID(id string) bool {
	if len(id) == 0 || len(id) > 128 || strings.Trim(id, ".") == "" {
		return false
	}
	for i := range len(id) {
		c := id[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') &&
			c != '_' && c != '-' && c != '.' {
			return false
		}
	}
	return true
}

type VideoRelayChargeRecord struct {
	RequestID string
	TaskID    string
	Model     string
	Path      string
}

// VideoRelayStatusIDObservation holds non-authoritative identifiers returned by
// an already bound status request. It is never used to address a task.
type VideoRelayStatusIDObservation struct {
	ID     string
	TaskID string
}

type VideoRelayStatusIDHistory struct {
	First  string `json:"first"`
	Latest string `json:"latest"`
}

type VideoRelayStatusIDs struct {
	ID     *VideoRelayStatusIDHistory `json:"id,omitempty"`
	TaskID *VideoRelayStatusIDHistory `json:"task_id,omitempty"`
}

type VideoRelaySettlement struct {
	OpsObservation      *VideoRelayOpsObservation
	UpstreamDiagnostic  string
	StatusIDObservation *VideoRelayStatusIDObservation
	Completed           bool
	FailureReason       string
	ErrorMessage        string
	AccountType         string
	Billing             UsageBillingCommand
	Amounts             *VideoRelaySettlementAmounts
	Reconciliation      *VideoRelayReconcileDecision
	BuildBilling        func(*VideoRelayTask, *VideoRelayBillingSources, VideoRelaySettlementAmounts) UsageBillingCommand
	StorageBinding      *VideoRelayStorageBinding
}

type VideoRelayBillingSources struct {
	User       User
	Key        APIKey
	Account    Account
	KeyDeleted bool
}

type VideoRelayAdminFilter struct {
	IncludeUpstreamDiagnostic          bool
	SendState                          string
	AccountID, GroupID, APIKeyID       int64
	Model, BillingState, FailureReason string
	StartAt, EndAt                     *time.Time
	UserID                             int64
	TaskID                             string
	Status                             string
	RiskOnly                           bool
	HideChargeCheck                    bool
	BillingCheck                       string
}

type VideoRelayAdminRow struct {
	HasUpstreamDiagnostic        bool                          `json:"has_upstream_diagnostic"`
	UpstreamDiagnostic           *VideoRelayUpstreamDiagnostic `json:"upstream_diagnostic,omitempty"`
	UpstreamDiagnosticUnreadable bool                          `json:"upstream_diagnostic_unreadable,omitempty"`
	Progress                     int                           `json:"progress"`
	DisplayStage                 string                        `json:"display_stage"`
	FailureMessage               string                        `json:"failure_message,omitempty"`
	APIKeyID                     string                        `json:"api_key_id"`
	SentAt                       *time.Time                    `json:"sent_at"`
	UpdatedAt                    time.Time                     `json:"updated_at"`
	TaskID                       string                        `json:"task_id"`
	UserID                       int64                         `json:"user_id"`
	UserEmail                    string                        `json:"user_email"`
	UserName                     string                        `json:"user_name"`
	AccountName                  string                        `json:"account_name"`
	AccountDeleted               bool                          `json:"account_deleted"`
	GroupName                    string                        `json:"group_name"`
	GroupID                      int64                         `json:"group_id"`
	AccountID                    int64                         `json:"account_id"`
	Model                        string                        `json:"model"`
	UpstreamModel                string                        `json:"upstream_model"`
	Seconds                      int                           `json:"seconds"`
	Resolution                   string                        `json:"resolution"`
	HoldAmount                   float64                       `json:"hold_amount"`
	Billing                      VideoRelayBilling             `json:"billing"`
	BillingCheck                 *VideoRelayBillingCheck       `json:"billing_check,omitempty"`
	UpstreamCost                 *float64                      `json:"upstream_cost,omitempty"`
	Profit                       *float64                      `json:"profit,omitempty"`
	Status                       string                        `json:"status"`
	BillingState                 string                        `json:"billing_state"`
	FailureReason                string                        `json:"failure_reason"`
	UpstreamTaskID               string                        `json:"upstream_task_id"`
	UpstreamStatusIDs            *VideoRelayStatusIDs          `json:"upstream_status_ids,omitempty"`
	CreatedAt                    time.Time                     `json:"created_at"`
	SettledAt                    *time.Time                    `json:"settled_at"`
	Risk                         bool                          `json:"risk"`
	UpstreamChargeCheck          *VideoRelayChargeSummary      `json:"upstream_charge_check,omitempty"`
	StorageState                 *string                       `json:"storage_state"`
	StorageDueAt                 *time.Time                    `json:"storage_due_at"`
	StorageSize                  *int64                        `json:"storage_size"`
	StorageAttempts              int                           `json:"storage_attempts"`
	StorageError                 *string                       `json:"storage_error"`
	StorageVersioned             bool                          `json:"storage_versioned"`
	RetentionExpiresAt           *int64                        `json:"retention_expires_at"`
	StorageExpired               bool                          `json:"storage_expired"`
}

type VideoRelayTrackingFinish struct {
	UpstreamDiagnostic  string
	Reconciliation      *VideoRelayReconcileFinish
	StatusIDObservation *VideoRelayStatusIDObservation
	Status              string
	Progress            int
	Retry               bool
	AccountRemoved      bool
}

type VideoRelayRepository interface {
	Reserve(ctx context.Context, task *VideoRelayTask) error
	Get(ctx context.Context, taskID string, userID, apiKeyID int64) (*VideoRelayTask, error)
	AcquireSend(ctx context.Context, task *VideoRelayTask) (*VideoRelayTask, error)
	RecordSubmission(ctx context.Context, sent *VideoRelayTask, requestID, upstreamTaskID string) (*VideoRelayTask, error)
	ClaimLookup(ctx context.Context, taskID string) (task *VideoRelayTask, claimed bool, err error)
	ConfirmLookup(ctx context.Context, ticket *VideoRelayTask, collectionPath string, logs []VideoRelayChargeRecord) (*VideoRelayTask, error)
	UpdateProgress(ctx context.Context, task *VideoRelayTask, status string, progress int) (*VideoRelayTask, error)
	Settle(ctx context.Context, task *VideoRelayTask, change VideoRelaySettlement) (*VideoRelayTask, *UsageBillingApplyResult, error)
	ClaimDue(ctx context.Context) (*VideoRelayTask, error)
	ClaimTrackingLookup(ctx context.Context, claim *VideoRelayTask) (*VideoRelayTask, bool, error)
	FinishClaim(ctx context.Context, claim *VideoRelayTask, finish VideoRelayTrackingFinish) (*VideoRelayTask, error)
	ListAdmin(ctx context.Context, filter VideoRelayAdminFilter, offset, limit int) ([]VideoRelayAdminRow, int64, error)
	GetAdminChargeCheck(ctx context.Context, taskID string) (*VideoRelayChargeSnapshot, error)
	SaveAdminChargeCheck(ctx context.Context, snapshot *VideoRelayChargeSnapshot, evidence *VideoRelayChargeEvidence) (saved *VideoRelayChargeEvidence, conflict bool, err error)
}
