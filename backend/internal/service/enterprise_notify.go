package service

import (
	"context"
	"log/slog"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"
)

// The shared gateway settings read supplies the site default. Billing never
// starts a settings lookup of its own on the ordinary charge path.
func (c *cachedGatewayForwardingSettings) enterpriseThresholdOrDefault() float64 {
	if c != nil && c.enterpriseThreshold > 0 {
		return c.enterpriseThreshold
	}
	return 10
}

type EnterpriseChargeAlert struct {
	CompanyID                    int64
	Company                      bool
	Available, Frozen, Threshold float64
	Members                      []EnterpriseMemberAlert
}

type EnterpriseMemberAlert struct {
	ID         int64    `json:"id"`
	Threshold  float64  `json:"threshold"`
	DailyLimit *float64 `json:"daily_limit"`
	DailyUsed  float64  `json:"daily_used"`
	TotalLimit *float64 `json:"total_limit"`
	TotalUsed  float64  `json:"total_used"`
	Monthly    bool     `json:"monthly"`
}

func NewEnterpriseChargeAlert(company int64, available, frozen, actual, threshold float64, kind string, recharged float64) EnterpriseChargeAlert {
	if threshold <= 0 {
		cached, _ := gatewayForwardingCache.Load().(*cachedGatewayForwardingSettings)
		threshold = cached.enterpriseThresholdOrDefault()
		kind = thresholdTypeFixed
	}
	threshold = resolveBalanceThreshold(threshold, kind, recharged)
	after := decimal.NewFromFloat(available).Add(decimal.NewFromFloat(frozen))
	line := decimal.NewFromFloat(threshold)
	return EnterpriseChargeAlert{CompanyID: company, Available: available, Frozen: frozen, Threshold: threshold,
		Company: after.LessThan(line) && after.Add(decimal.NewFromFloat(actual)).GreaterThanOrEqual(line)}
}

type EnterpriseAlertRecipient struct {
	ID          int64
	Email, Role string
	Extra       []NotifyEmailEntry
}

type enterpriseAlertReader interface {
	EnterpriseAlertRecipients(context.Context, int64, bool, []int64) ([]EnterpriseAlertRecipient, error)
}

// One lookup per charge or batch. Each delivery gets its own deadline in
// the existing bounded worker pool, so one slow recipient cannot block the rest.
func (s *BalanceNotifyService) submitEnterpriseAlert(alert *EnterpriseChargeAlert, key string) {
	if s == nil || alert == nil || s.usageNotifications == nil || s.enterpriseReader == nil || s.notificationEmailService == nil {
		return
	}
	s.usageNotifications.submit(func(ctx context.Context) {
		ids := make([]int64, 0, len(alert.Members))
		for _, m := range alert.Members {
			ids = append(ids, m.ID)
		}
		recipients, err := s.enterpriseReader.EnterpriseAlertRecipients(ctx, alert.CompanyID, alert.Company, ids)
		if err != nil {
			slog.Warn("enterprise alert recipient lookup failed", "company_id", alert.CompanyID)
			return
		}
		for _, input := range alert.mail(recipients, key) {
			s.usageNotifications.submit(func(ctx context.Context) {
				if err := s.notificationEmailService.Send(ctx, input); err != nil {
					slog.Warn("enterprise notification failed", "event", input.Event, "user_id", input.UserID)
				}
			})
		}
	})
}

func (alert *EnterpriseChargeAlert) mail(recipients []EnterpriseAlertRecipient, key string) []NotificationEmailSendInput {
	var deliveries []NotificationEmailSendInput
	reminder := balanceLowReminderKey(key)
	companyEmails := make(map[string]bool)
	members := make(map[int64]EnterpriseMemberAlert, len(alert.Members))
	for _, m := range alert.Members {
		members[m.ID] = m
	}
	for _, recipient := range recipients {
		if alert.Company && (recipient.Role == EnterpriseOwner || recipient.Role == EnterpriseAdmin) {
			for _, email := range balanceNotifyRecipients(recipient.Email, recipient.Extra) {
				normalized := strings.ToLower(strings.TrimSpace(email))
				if companyEmails[normalized] {
					continue
				}
				companyEmails[normalized] = true
				deliveries = append(deliveries, NotificationEmailSendInput{Event: NotificationEmailEventEnterpriseBalance, RecipientEmail: email,
					UserID: recipient.ID, SourceType: "enterprise", SourceID: strconv.FormatInt(alert.CompanyID, 10), ReminderKey: reminder,
					Variables: map[string]string{"current_balance": enterpriseAmount(alert.Available), "frozen_balance": enterpriseAmount(alert.Frozen), "threshold": enterpriseAmount(alert.Threshold)}})
			}
		}
		if own, ok := members[recipient.ID]; ok && recipient.ID != alert.CompanyID && usableBalanceNotifyEmail(recipient.Email) {
			deliveries = append(deliveries, NotificationEmailSendInput{Event: NotificationEmailEventEnterpriseQuota, RecipientEmail: recipient.Email,
				UserID: recipient.ID, SourceType: "enterprise", SourceID: strconv.FormatInt(recipient.ID, 10), ReminderKey: reminder, Variables: own.variables()})
		}
	}
	return deliveries
}

func enterpriseAmount(value float64) string {
	return decimal.NewFromFloat(value).Round(UsageBillingMonetaryScale).String()
}

func (m EnterpriseMemberAlert) variables() map[string]string {
	vars := map[string]string{"threshold": enterpriseAmount(m.Threshold), "daily_limit": "—", "daily_used": "—", "daily_remaining": "—",
		"total_limit": "—", "total_used": "—", "total_remaining": "—", "monthly_reset": "—"}
	if m.DailyLimit != nil {
		vars["daily_limit"] = enterpriseAmount(*m.DailyLimit)
		vars["daily_used"] = enterpriseAmount(m.DailyUsed)
		vars["daily_remaining"] = enterpriseAmount(max(0, *m.DailyLimit-m.DailyUsed))
	}
	if m.TotalLimit != nil {
		vars["total_limit"] = enterpriseAmount(*m.TotalLimit)
		vars["total_used"] = enterpriseAmount(m.TotalUsed)
		vars["total_remaining"] = enterpriseAmount(max(0, *m.TotalLimit-m.TotalUsed))
		if m.Monthly {
			vars["monthly_reset"] = "1"
		}
	}
	return vars
}
