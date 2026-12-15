package service

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
)

// ScopedVideoTaskRow is an explicit operational projection. It never contains
// customer identifiers, connection credentials, raw errors or storage keys.
type ScopedVideoTaskRow struct {
	HasUpstreamDiagnostic        bool                          `json:"has_upstream_diagnostic,omitempty"`
	UpstreamDiagnostic           *VideoRelayUpstreamDiagnostic `json:"upstream_diagnostic,omitempty"`
	UpstreamDiagnosticUnreadable bool                          `json:"upstream_diagnostic_unreadable,omitempty"`
	TaskID                       string                        `json:"task_id"`
	AccountID                    int64                         `json:"account_id"`
	AccountName                  string                        `json:"account_name"`
	GroupID                      int64                         `json:"group_id"`
	GroupName                    string                        `json:"group_name"`
	Model                        string                        `json:"model"`
	UpstreamModel                string                        `json:"upstream_model"`
	Seconds                      int                           `json:"seconds"`
	Resolution                   string                        `json:"resolution"`
	UpstreamTaskID               string                        `json:"upstream_task_id,omitempty"`
	UpstreamStatusIDs            *VideoRelayStatusIDs          `json:"upstream_status_ids,omitempty"`
	Status                       string                        `json:"status"`
	GenerationStatus             string                        `json:"generation_status"`
	BillingState                 string                        `json:"billing_state"`
	Progress                     int                           `json:"progress"`
	Billing                      VideoRelayBilling             `json:"billing"`
	BillingCheck                 *VideoRelayBillingCheck       `json:"billing_check,omitempty"`
	HoldAmount                   float64                       `json:"hold_amount"`
	ChargedAmount                float64                       `json:"charged_amount"`
	RefundedAmount               float64                       `json:"refunded_amount"`
	CreatedAt                    time.Time                     `json:"created_at"`
	SettledAt                    *time.Time                    `json:"settled_at"`
	SentAt                       *time.Time                    `json:"sent_at"`
	FailureReason                string                        `json:"failure_reason,omitempty"`
	FailureMessage               string                        `json:"failure_message,omitempty"`
	ChargeIdentifierAvailable    bool                          `json:"charge_identifier_available"`
	UpstreamCost                 *float64                      `json:"upstream_cost,omitempty"`
	Risk                         bool                          `json:"risk"`
	UpstreamChargeCheck          *VideoRelayChargeSummary      `json:"upstream_charge_check,omitempty"`
	ChargeCheckReason            string                        `json:"charge_check_reason,omitempty"`
	StorageState                 *string                       `json:"storage_state"`
	StorageDueAt                 *time.Time                    `json:"storage_due_at"`
	StorageSize                  *int64                        `json:"storage_size"`
	StorageAttempts              int                           `json:"storage_attempts"`
	StorageVersioned             bool                          `json:"storage_versioned"`
	RetentionExpiresAt           *int64                        `json:"retention_expires_at"`
	StorageExpired               bool                          `json:"storage_expired"`
	StorageError                 string                        `json:"storage_error,omitempty"`
}

func (task *VideoRelayTask) ChargeIdentifierAvailable() bool {
	return (task.UpstreamRequestID == "" || validVideoRelayChargeRequestID(task.UpstreamRequestID)) && videoRelayStoredChargeIDs(task) != (videoRelayChargeIDs{})
}
func (task *VideoRelayTask) EligibleForScopedChargeCheck() bool {
	return task.EligibleForChargeCheck() || task.SentAt != nil && (task.BillingState == VideoRelayCharged || task.BillingState == VideoRelayRefunded && task.FailureReason == VideoRelayUpstreamFailed)
}

// ScopedChargeCheckReason distinguishes a verified quota from unavailable conversion.
func ScopedChargeCheckReason(summary *VideoRelayChargeSummary) string {
	if summary != nil && summary.Quota != "0" && summary.Amount == "" {
		return "ratio_unavailable"
	}
	return ""
}

// VideoTaskOperationRules preserves old granular grants alongside the explicit
// ordinary account contract. Each rule must still match the whole resource.
func VideoTaskOperationRules(ctx context.Context, permission string) []adminaccess.Rule {
	p := adminaccess.RestrictedFromContext(ctx)
	if p == nil {
		return nil
	}
	if permission == adminaccess.GroupFullPermission {
		return p.Policy.RulesFor(permission)
	}
	if permission == adminaccess.AccountFullPermission {
		if adminaccess.StandardAccountPrincipal(ctx) == nil {
			return p.Policy.RulesFor(adminaccess.GroupFullPermission)
		}
		return p.Policy.RulesFor(permission)
	}
	rules := p.Policy.RulesFor(permission)
	if adminaccess.StandardAccountPrincipal(ctx) != nil {
		for _, r := range p.Policy.RulesFor(adminaccess.AccountFullPermission) {
			if !r.GroupFull() {
				rules = append(rules, r)
			}
		}
	}
	return rules
}
