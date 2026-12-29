package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

// partnerHour is local to one transaction. Only successfully claimed commands
// contribute, in their original order, even when the balance update is shared.
type partnerHour struct {
	site                   int64
	due, paid, main, owner decimal.Decimal
	unpaidMain             decimal.Decimal
	requests, tokens       int64
}

func (h *partnerHour) add(meta *service.PartnerBilling, due, balance, frozen decimal.Decimal, tokens int64) error {
	if meta.SiteID <= 0 || (h.site != 0 && h.site != meta.SiteID) {
		return errors.New("inconsistent billing site")
	}
	charge := service.PartnerCharge{Due: due, Wholesale: meta.Wholesale}
	split, err := charge.Settle(balance, frozen)
	if err != nil {
		return err
	}
	h.site = meta.SiteID
	h.requests++
	h.tokens += tokens
	h.due = h.due.Add(due)
	h.paid = h.paid.Add(split.Paid)
	h.main = h.main.Add(split.Main)
	h.owner = h.owner.Add(split.Owner)
	if due.GreaterThan(split.Paid) {
		h.unpaidMain = h.unpaidMain.Add(decimal.Min(due, meta.Wholesale).Sub(split.Main))
	}
	return nil
}

// Write last so requests for one busy site share the row lock only at commit.
// The database clock determines the hour even when a request crosses a boundary.
func (h *partnerHour) write(ctx context.Context, tx *sql.Tx, customerID int64) error {
	if h == nil || h.requests == 0 {
		return nil
	}
	const summary = `
		INSERT INTO partner_hourly_usage AS h
			(site_id,hour_start,amount_due,amount_paid,main_income,owner_income,requests,tokens)
		VALUES ($1,date_trunc('hour',statement_timestamp() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC',$2,$3,$4,$5,$6,$7)
		ON CONFLICT (site_id,hour_start) DO UPDATE SET
			amount_due=h.amount_due+excluded.amount_due,
			amount_paid=h.amount_paid+excluded.amount_paid,
			main_income=h.main_income+excluded.main_income,
			owner_income=h.owner_income+excluded.owner_income,
			requests=h.requests+excluded.requests, tokens=h.tokens+excluded.tokens
	`
	if h.due.Equal(h.paid) {
		_, err := tx.ExecContext(ctx, summary, h.site, h.due, h.paid, h.main, h.owner, h.requests, h.tokens)
		return err
	}
	// Only a short payment needs a customer breakdown. Use the exact hour
	// returned by the upsert, even if the batch crossed the hour boundary.
	const unpaid = "WITH bill AS (" + summary + ` RETURNING site_id,hour_start)
		INSERT INTO partner_usage_debt AS d (site_id,customer_id,hour_start,main_due,owner_due)
		SELECT site_id,$8,hour_start,$9::numeric,$2::numeric-$3::numeric-$9::numeric FROM bill
		ON CONFLICT (site_id,customer_id,hour_start) DO UPDATE SET
			main_due=d.main_due+excluded.main_due,
			owner_due=d.owner_due+excluded.owner_due`
	_, err := tx.ExecContext(ctx, unpaid, h.site, h.due, h.paid, h.main, h.owner, h.requests, h.tokens, customerID, h.unpaidMain)
	return err
}

func (h *partnerHour) addUsage(cmd *service.UsageBillingCommand, balance, frozen decimal.Decimal) error {
	tokens := int64(cmd.InputTokens) + int64(cmd.OutputTokens) + int64(cmd.CacheCreationTokens) + int64(cmd.CacheReadTokens)
	return h.add(cmd.Partner, usageBillingAmount(cmd.BalanceCost), balance, frozen, tokens)
}

// The existing UPDATE locks the customer and returns both values at full
// precision. A zero-price request still counts, without touching the balance.
func deductPartnerBalance(ctx context.Context, tx *sql.Tx, user, site int64, total decimal.Decimal) (decimal.Decimal, decimal.Decimal, error) {
	if total.IsZero() {
		return decimal.Zero, decimal.Zero, nil
	}
	var balance, frozen decimal.Decimal
	err := tx.QueryRowContext(ctx, `
		UPDATE users
		SET balance = balance - $1, updated_at=NOW()
		WHERE id=$2 AND deleted_at IS NULL AND partner_site_id=$3
		RETURNING balance, COALESCE(frozen_balance,0)
	`, total, user, site).Scan(&balance, &frozen)
	if errors.Is(err, sql.ErrNoRows) {
		err = service.ErrUserNotFound
	}
	return balance, frozen, err
}

func applyPartnerBalance(ctx context.Context, tx *sql.Tx, cmd *service.UsageBillingCommand, result *service.UsageBillingApplyResult, hour *partnerHour) error {
	due := usageBillingAmount(cmd.BalanceCost)
	balance, frozen, err := deductPartnerBalance(ctx, tx, cmd.UserID, cmd.Partner.SiteID, due)
	if err != nil {
		return err
	}
	if due.IsPositive() {
		b := balance.InexactFloat64()
		result.NewBalance = &b
		result.BalanceOverdrafted = balance.IsNegative()
	}
	return hour.addUsage(cmd, balance, frozen)
}

func applyPartnerBatchBalance(ctx context.Context, tx *sql.Tx, userID int64, cmds []*service.UsageBillingCommand, applied []bool, outcomes []service.UsageBillingBatchOutcome, hour *partnerHour) error {
	total := decimal.Zero
	for i, cmd := range cmds {
		if applied[i] {
			total = total.Add(usageBillingAmount(cmd.BalanceCost))
		}
	}
	end, frozen, err := deductPartnerBalance(ctx, tx, userID, cmds[0].Partner.SiteID, total)
	if err != nil {
		return err
	}
	running := end.Add(total)
	for i, cmd := range cmds {
		if !applied[i] {
			continue
		}
		cost := usageBillingAmount(cmd.BalanceCost)
		running = running.Sub(cost)
		if cost.IsPositive() {
			balance := running.InexactFloat64()
			outcomes[i].Result.NewBalance = &balance
			outcomes[i].Result.BalanceOverdrafted = running.IsNegative()
		}
		if err := hour.addUsage(cmd, running, frozen); err != nil {
			return err
		}
	}
	return nil
}

// Even successful zero-rate media is one request, but no customer UPDATE
// is needed when both the reservation and the final price are zero.
func captureZeroBalance(ctx context.Context, tx *sql.Tx, meta *service.PartnerBilling) (*service.BatchImageBalanceHoldResult, error) {
	if meta != nil {
		hour := partnerHour{}
		if err := hour.add(meta, decimal.Zero, decimal.Zero, decimal.Zero, 0); err != nil {
			return nil, err
		}
		if err := hour.write(ctx, tx, 0); err != nil {
			return nil, err
		}
	}
	return &service.BatchImageBalanceHoldResult{}, nil
}
