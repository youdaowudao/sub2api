package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/shopspring/decimal"
)

var (
	ErrPartnerFinanceInvalid = infraerrors.BadRequest("PARTNER_FINANCE_INVALID", "请核对操作、金额、收款资料及备注")
	ErrPartnerFinanceChanged = infraerrors.Conflict("PARTNER_FINANCE_CHANGED", "余额、收款资料或申请状态已变化，请刷新核对再操作")
	ErrPartnerFinanceDebt    = infraerrors.Conflict("PARTNER_FINANCE_DEBT", "主站个人钱包有欠款，请补齐再办理提现")
)

// Money is submitted as decimal text, never rounded from a browser float.
type FinanceCommand struct {
	Action        string           `json:"action"`
	RequestID     string           `json:"request_id"`
	Amount        *decimal.Decimal `json:"amount"`
	Mode          string           `json:"mode"`
	Reason        string           `json:"reason"`
	ExpectedState string           `json:"expected_state"`
	PayoutID      int64            `json:"payout_id"`
	Version       int64            `json:"version"`
	Automatic     *bool            `json:"automatic"`
	Payee         string           `json:"payee"`
	EmailCode     string           `json:"email_code"`
	Password      string           `json:"password"`
	Sealed        string           `json:"-"`
}

type PartnerFinance struct {
	SiteID            int64           `json:"site_id"`
	OwnerID           int64           `json:"-"`
	Summary           json.RawMessage `json:"summary"`
	History           json.RawMessage `json:"history"`
	Total             int64           `json:"total"`
	Payouts           []PartnerPayout `json:"payouts"`
	PayoutCount       int64           `json:"payout_count"`
	Payments          json.RawMessage `json:"payments"`
	PaymentCount      int64           `json:"payment_count"`
	Check             json.RawMessage `json:"check,omitempty"`
	EmailVerification bool            `json:"email_verification"`
}

type PartnerPayout struct {
	ID          int64           `json:"id"`
	Amount      decimal.Decimal `json:"amount"`
	State       string          `json:"state"`
	Created     time.Time       `json:"created_at"`
	Reviewer    *int64          `json:"reviewed_by"`
	Reviewed    *time.Time      `json:"reviewed_at"`
	Operator    *int64          `json:"finished_by"`
	Finished    *time.Time      `json:"finished_at"`
	Reason      string          `json:"note"`
	Destination string          `json:"destination,omitempty"`
}

type PartnerDiscrepancy struct {
	SiteID      int64           `json:"site_id"`
	Differences json.RawMessage `json:"differences"`
}

// Receipt contains only business inputs. No identity proofs or destination.
func (op FinanceCommand) Receipt() string {
	if op.Action == "withdraw" {
		op.PayoutID = 0
	}
	b, _ := json.Marshal([]any{op.Amount, op.Mode, op.PayoutID, op.ExpectedState, op.Version, op.Automatic, op.Reason})
	return string(b)
}

func (op FinanceCommand) valid(admin bool) bool {
	// Validate optional money before any early exit or decimal rescaling.
	if op.Amount != nil && (op.Amount.Exponent() < -30 || op.Amount.Exponent() > 30) {
		return false
	}
	if strings.TrimSpace(op.RequestID) == "" || strings.ContainsRune(op.RequestID, 0) {
		return false
	}
	switch op.Action {
	case "auto":
		return !admin && op.Automatic != nil
	case "payee":
		return !admin && op.Payee != "" && !strings.ContainsRune(op.Payee, 0)
	case "approve", "paid", "reject":
		return admin && op.PayoutID > 0 && (op.Action == "approve" || op.Reason != "") &&
			(op.Action != "reject" || op.ExpectedState == "requested" || op.ExpectedState == "approved")
	case "wallet", "income":
		if !admin || op.Reason == "" || op.Mode != "add" && op.Mode != "subtract" && op.Mode != "set" {
			return false
		}
	case "transfer", "withdraw":
		if admin {
			return false
		}
	default:
		return false
	}
	if op.Amount == nil || !op.Amount.Equal(op.Amount.Truncate(8)) || op.Amount.Abs().GreaterThanOrEqual(decimal.New(1, 22)) {
		return false
	}
	if op.Mode == "set" && admin {
		return op.Action == "income" || !op.Amount.IsNegative()
	}
	return op.Amount.IsPositive()
}

func financeRecipientKey(ownerID int64) string {
	return fmt.Sprintf("partner:recipient:%d\x00", ownerID)
}

func (s *PartnerService) Finance(ctx context.Context, scope PartnerScope, page, size int) (*PartnerFinance, error) {
	if PartnerFromContext(ctx) != nil || scope.ActorID <= 0 || scope.Admin != (scope.SiteID > 0) || scope.SiteID < 0 {
		return nil, ErrPartnerSiteNotFound
	}
	f, err := s.sites.ReadFinance(ctx, scope, (page-1)*size, size)
	if err != nil {
		return nil, err
	}
	if !scope.Admin && s.financeAuth != nil {
		u, e := s.financeAuth.userRepo.GetByID(ctx, scope.ActorID)
		if e != nil {
			return nil, e
		}
		f.EmailVerification = s.financeAuth.usesEmailVerification(ctx, u)
	}
	for i := range f.Payouts {
		p := &f.Payouts[i]
		if p.Destination == "" {
			continue
		}
		if !scope.Admin || p.State != "approved" || s.verificationCipher == nil {
			return nil, errors.New("invalid payout scope")
		}
		plain, e := s.verificationCipher.Decrypt(p.Destination)
		if e != nil {
			return nil, e
		}
		var ok bool
		if p.Destination, ok = strings.CutPrefix(plain, financeRecipientKey(f.OwnerID)); !ok {
			return nil, errors.New("payout recipient mismatch")
		}
	}
	return f, nil
}

func (s *PartnerService) ChangeFinance(ctx context.Context, scope PartnerScope, op FinanceCommand) error {
	op.Reason = strings.TrimSpace(op.Reason)
	op.Payee = strings.TrimSpace(op.Payee)
	op.Sealed = ""
	if op.Action != "approve" && op.Action != "reject" && op.Action != "paid" {
		op.PayoutID = 0
	}
	if PartnerFromContext(ctx) != nil || scope.ActorID <= 0 || scope.SiteID < 0 || scope.Admin != (scope.SiteID > 0) || !op.valid(scope.Admin) {
		return ErrPartnerFinanceInvalid
	}
	if op.Action == "payee" {
		if s.financeAuth == nil || s.verificationCipher == nil {
			return ErrPartnerFinanceInvalid
		}
		u, err := s.financeAuth.userRepo.GetByID(ctx, scope.ActorID)
		if err != nil {
			return err
		}
		if err = s.financeAuth.verifyIdentity(ctx, u, op.EmailCode, op.Password); err != nil {
			return err
		}
		op.Sealed, err = s.verificationCipher.Encrypt(financeRecipientKey(scope.ActorID) + op.Payee)
		if err != nil {
			return err
		}
	}
	op.EmailCode, op.Password, op.Payee = "", "", ""
	return s.sites.PostFinance(ctx, scope, op)
}

// Jobs use the existing timing wheel. Mature deltas remain in the original
// hours until commit. The next run therefore also recovers missed hours.
func (s *PartnerService) scheduleFinance(wheel *TimingWheelService, db *sql.DB) {
	run := func(name string, every time.Duration, job func(context.Context) error) {
		var tick func()
		schedule := func() {
			now := time.Now()
			wheel.Schedule(name, now.Truncate(every).Add(every).Sub(now), tick)
		}
		tick = func() {
			defer schedule()
			ctx, cancel := context.WithTimeout(context.Background(), every)
			defer cancel()
			release, ok := tryAcquireSingletonLeaderLock(ctx, nil, db, name, "partner", every)
			if !ok {
				return
			}
			defer release()
			if err := job(ctx); err != nil {
				slog.Error("partner finance job failed", "job", name, "error", err)
			}
		}
		schedule()
	}
	run("partner.stock", time.Hour, s.TransferPartnerIncome)
	run("partner.audit", 24*time.Hour, s.CheckPartnerAccounts)
}

func (s *PartnerService) TransferPartnerIncome(ctx context.Context) error {
	sites, err := s.sites.AutoStockSites(ctx)
	if err != nil {
		return err
	}
	for _, id := range sites {
		if e := s.sites.PostFinance(ctx, PartnerScope{SiteID: id}, FinanceCommand{Action: "automatic"}); e != nil {
			slog.Error("partner automatic transfer failed", "site_id", id, "error", e)
			err = errors.Join(err, e)
		}
	}
	return err
}
func (s *PartnerService) CheckPartnerAccounts(ctx context.Context) error {
	rows, err := s.sites.ReconcileSites(ctx)
	for _, r := range rows {
		slog.Error("partner accounts out of balance", "site_id", r.SiteID, "differences", string(r.Differences))
	}
	return err
}
