package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

// Keep the application default in one place. Old policies have no field and
// setting a literal zero means the end of this hour, not the default delay.
const financeHoursSQL = `COALESCE((SELECT (value::jsonb->>'settlement_hours')::bigint FROM settings WHERE key=$1),24)`
const matureHourSQL = `hour_start + interval '1 hour' + hours * interval '1 hour' <= statement_timestamp()`

type incomeAccount struct {
	site, owner, version    int64
	wallet, income, settled decimal.Decimal
	payee                   string
	auto                    bool
	hours                   int64
}

func (r *partnerRepository) PostFinance(ctx context.Context, scope service.PartnerScope, op service.FinanceCommand) error {
	return r.InTransaction(ctx, func(ctx context.Context) error {
		db := clientFromContext(ctx, r.client)
		// Only the authenticated owner can operate without a site parameter. A
		// payout also serializes the personal debt check with main balance changes.
		var a incomeAccount
		var owes bool
		q := `SELECT s.id,u.id,u.balance<0,` + financeHoursSQL + `
   FROM partner_sites s JOIN users u ON u.id=s.owner_id
   WHERE (($2::bigint>0 AND s.id=$2) OR ($2=0 AND s.owner_id=$3))
   AND u.partner_site_id IS NULL AND u.deleted_at IS NULL`
		if op.Action == "withdraw" || op.Action == "approve" {
			q += " FOR NO KEY UPDATE OF u"
		}
		err := scanSingleRow(ctx, db, q, []any{service.SettingKeyPartnerPolicy, scope.SiteID, scope.ActorID}, &a.site, &a.owner, &owes, &a.hours)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrPartnerSiteNotFound
		}
		if err != nil {
			return err
		}
		err = scanSingleRow(ctx, db, `SELECT balance,income,auto_stock,payee_cipher,payee_version FROM partner_wallets
   WHERE site_id=$1 FOR UPDATE`, []any{a.site}, &a.wallet, &a.income, &a.auto, &a.payee, &a.version)
		if err != nil {
			return err
		}

		// Use a fresh statement snapshot after acquiring the site lock. This covers
		// both an HTTP retry and two instances catching up after downtime.
		if op.Action == "automatic" {
			if !a.auto {
				return nil
			}
			scope.ActorID = a.owner
		} else {
			var matches bool
			err = scanSingleRow(ctx, db, `SELECT kind=$4 AND command=$5::jsonb FROM partner_income_entries WHERE site_id=$1 AND actor_id=$2 AND request_id=$3`,
				[]any{a.site, scope.ActorID, op.RequestID, op.Action, op.Receipt()}, &matches)
			if err == nil {
				// A destination is deliberately absent from a financial receipt.
				// A prior identity check cannot certify a second destination.
				if !matches || op.Action == "payee" {
					return service.ErrPartnerRequestMismatch
				}
				return nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		if owes && (op.Action == "withdraw" || op.Action == "approve") {
			return service.ErrPartnerFinanceDebt
		}
		switch op.Action {
		case "withdraw", "transfer", "income", "automatic":
			if err = a.settle(ctx, db); err != nil {
				return err
			}
		}
		return a.post(ctx, db, scope.ActorID, op)
	})
}

func (a *incomeAccount) settle(ctx context.Context, db sqlQueryer) error {
	const stmt = `WITH due AS MATERIALIZED (
 SELECT site_id,hour_start,owner_income-settled_income AS delta FROM partner_hourly_usage
 CROSS JOIN (SELECT $2::bigint AS hours) policy
 WHERE site_id=$1 AND owner_income>settled_income AND ` + matureHourSQL + `
 ORDER BY hour_start FOR UPDATE OF partner_hourly_usage
 ), booked AS (
 UPDATE partner_hourly_usage h SET settled_income=h.owner_income
 FROM due d WHERE h.site_id=d.site_id AND h.hour_start=d.hour_start RETURNING d.delta
 ) SELECT COALESCE(sum(delta),0) FROM booked`
	err := scanSingleRow(ctx, db, stmt, []any{a.site, a.hours}, &a.settled)
	if err == nil {
		a.income = a.income.Add(a.settled)
	}
	return err
}

func (a *incomeAccount) request(ctx context.Context, db sqlQueryer, op *service.FinanceCommand) error {
	if a.payee == "" || a.version != op.Version {
		return service.ErrPartnerFinanceChanged
	}
	const stmt = `INSERT INTO partner_payouts(site_id,amount,destination,state) VALUES ($1,$2,$3,'requested') RETURNING id`
	return scanSingleRow(ctx, db, stmt, []any{a.site, *op.Amount, a.payee}, &op.PayoutID)
}

// No gateway calls. Approval before manual payment releases the immutable
// recipient to the operator. The receipt describes an already completed payout.
func (a *incomeAccount) review(ctx context.Context, db sqlQueryer, actor int64, op service.FinanceCommand) (decimal.Decimal, error) {
	const stmt = `UPDATE partner_payouts SET
 state=CASE $3::text WHEN 'approve' THEN 'approved' WHEN 'paid' THEN 'paid' ELSE 'rejected' END,
 reviewed_by=COALESCE(reviewed_by,$4),reviewed_at=COALESCE(reviewed_at,now()),
 finished_by=CASE WHEN $3<>'approve' THEN $4 END,finished_at=CASE WHEN $3<>'approve' THEN now() END,
 note=$5
 WHERE site_id=$1 AND id=$2 AND ($3<>'reject' OR state=$6) AND ((state='requested' AND $3 IN ('approve','reject'))
 OR (state='approved' AND $3 IN ('paid','reject'))) RETURNING amount`
	var amount decimal.Decimal
	err := scanSingleRow(ctx, db, stmt, []any{a.site, op.PayoutID, op.Action, actor, op.Reason, op.ExpectedState}, &amount)
	if errors.Is(err, sql.ErrNoRows) {
		return amount, service.ErrPartnerFinanceChanged
	}
	if op.Action != "reject" {
		return decimal.Zero, err
	}
	return amount, err
}

func adjustPartnerMoney(before decimal.Decimal, op service.FinanceCommand) decimal.Decimal {
	switch op.Mode {
	case "set":
		return *op.Amount
	case "subtract":
		return before.Sub(*op.Amount)
	default:
		return before.Add(*op.Amount)
	}
}

func (a *incomeAccount) post(ctx context.Context, db sqlQueryer, actor int64, op service.FinanceCommand) error {
	beforeIncome, beforeWallet := a.income, a.wallet
	kind := "admin_wallet"
	opVersion, wasAuto := a.version, a.auto
	switch op.Action {
	case "payee":
		if op.Sealed == "" || a.version != op.Version {
			return service.ErrPartnerFinanceChanged
		}
		a.payee = op.Sealed
		a.version++
	case "auto":
		a.auto = *op.Automatic
	case "automatic", "transfer", "withdraw":
		if op.Action == "automatic" {
			if !a.income.IsPositive() {
				// A late margin can reduce a negative correction without leaving
				// transferable income. Still post the settlement in this transaction.
				if a.settled.IsZero() {
					return nil
				}
				break
			}
			op.Amount = &beforeIncome
		}
		if a.income.LessThan(*op.Amount) {
			return service.ErrPartnerFinanceChanged
		}
		a.income = a.income.Sub(*op.Amount)
		if op.Action == "withdraw" {
			if err := a.request(ctx, db, &op); err != nil {
				return err
			}
		} else {
			a.wallet = a.wallet.Add(*op.Amount)
			kind = "income_transfer"
		}
	case "approve", "paid", "reject":
		returned, err := a.review(ctx, db, actor, op)
		if err != nil {
			return err
		}
		a.income = a.income.Add(returned)
	case "wallet":
		a.wallet = adjustPartnerMoney(a.wallet, op)
		if a.wallet.IsNegative() {
			return service.ErrPartnerInventoryShort
		}
	case "income":
		a.income = adjustPartnerMoney(a.income, op)
	default:
		return service.ErrPartnerFinanceInvalid
	}

	const post = `WITH moved AS (
 UPDATE partner_wallets SET income=$2,balance=$3,payee_cipher=$4,payee_version=$5,auto_stock=$6
 WHERE site_id=$1 AND payee_version=$7
 RETURNING site_id,balance,income,auto_stock,payee_version
 ), receipt AS (
 INSERT INTO partner_income_entries(site_id,actor_id,kind,amount,income_after,wallet_delta,wallet_after,settled,request_id,payout_id,reason,command)
 SELECT site_id,$8,$9,income-$10::numeric,income,balance-$11::numeric,balance,$12,NULLIF($13,''),NULLIF($14::bigint,0),$15,$19::jsonb FROM moved
 RETURNING *
 ), inventory AS (
 INSERT INTO partner_wallet_entries(site_id,actor_id,kind,amount,balance_after,reason)
 SELECT site_id,actor_id,$16,wallet_delta,wallet_after,reason FROM receipt WHERE wallet_delta<>0
 ), audit AS (
 INSERT INTO partner_events(site_id,actor_id,action,reason,before_data,after_data,client_ip)
 SELECT r.site_id,r.actor_id,'finance_'||r.kind,r.reason,
 jsonb_build_object('income',$10::numeric,'wallet',$11::numeric,'automatic',$17::boolean,'payee_version',$7::bigint),
 jsonb_build_object('income',r.income_after,'wallet',r.wallet_after,'receipt',r.id,'payout',r.payout_id,
 'settled',r.settled,'automatic',m.auto_stock,'payee_version',m.payee_version),NULLIF($18,'')::inet
 FROM receipt r JOIN moved m USING(site_id)
 ) SELECT id FROM receipt`
	var id int64
	err := scanSingleRow(ctx, db, post, []any{a.site, a.income, a.wallet, a.payee, a.version, a.auto, opVersion,
		actor, op.Action, beforeIncome, beforeWallet, a.settled, op.RequestID, op.PayoutID, op.Reason, kind, wasAuto, service.PartnerClientIP(ctx), op.Receipt()}, &id)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrPartnerFinanceChanged
	}
	return err
}

const incomeParts = `WITH chosen AS (
 SELECT s.id AS site_id,s.owner_id,w.balance,w.income,w.payee_version,w.auto_stock,
 greatest(0,-u.balance) AS debt
 FROM partner_sites s JOIN partner_wallets w ON w.site_id=s.id JOIN users u ON u.id=s.owner_id
 WHERE ($2::bigint=0 OR s.id=$2) AND ($3::bigint=0 OR s.owner_id=$3)
 ), policy AS (SELECT ` + financeHoursSQL + ` AS hours),
 usage AS (
 SELECT h.site_id,sum(amount_due) AS due,sum(amount_paid) AS received,sum(main_income) AS wholesale,
 sum(owner_income) AS earned,sum(settled_income) AS booked,
 sum(owner_income-settled_income) FILTER(WHERE ` + matureHourSQL + `) AS mature,
 sum(abs(amount_paid-owner_income-main_income)) AS split_error
 FROM partner_hourly_usage h JOIN chosen USING(site_id) CROSS JOIN policy GROUP BY h.site_id
 ), income AS (
 SELECT e.site_id,sum(e.amount) AS movements,sum(e.settled) AS credits,
 sum(e.amount) FILTER(WHERE e.kind='income') AS adjustments,
 sum(e.wallet_delta) FILTER(WHERE e.kind='wallet') AS inventory_adjustments,
 sum(e.wallet_delta) FILTER(WHERE e.kind IN ('transfer','automatic')) AS transferred
 FROM partner_income_entries e JOIN chosen USING(site_id) GROUP BY e.site_id
 ), payouts AS (
 SELECT p.site_id,sum(p.amount) FILTER(WHERE p.state IN ('requested','approved')) AS pending,
 sum(p.amount) FILTER(WHERE p.state='paid') AS paid
 FROM partner_payouts p JOIN chosen USING(site_id) GROUP BY p.site_id
 ), inventory AS (
 SELECT e.site_id,sum(e.amount) AS posted,
 sum(e.amount) FILTER(WHERE e.customer_id IS NOT NULL) AS internal_credit,
 sum(e.amount) FILTER(WHERE e.kind IN ('owner_transfer','partner_stock')) AS replenished,
 sum(e.amount) FILTER(WHERE e.payment_order_id IS NOT NULL) AS posted_online
 FROM partner_wallet_entries e JOIN chosen USING(site_id) GROUP BY e.site_id
 ), billing AS (
 SELECT p.site_id,sum(p.amount) AS credits FROM partner_customer_payments p JOIN chosen USING(site_id) GROUP BY p.site_id
 ), receipts AS (
 SELECT o.id,o.order_type,o.pay_amount,o.amount,o.status,o.paid_at,s.site_id,
 CASE WHEN o.status IN ('REFUNDED','PARTIALLY_REFUNDED') THEN o.refund_amount ELSE 0 END AS refunded,
 CASE WHEN o.status='REFUND_PENDING' THEN o.refund_amount ELSE 0 END AS reserved,
 CASE WHEN o.status IN ('REFUNDED','PARTIALLY_REFUNDED') THEN
  (SELECT (l.detail::jsonb->>'gatewayAmount')::numeric FROM payment_audit_logs l
   WHERE l.order_id=o.id::text AND l.action='PARTNER_REFUND_PAID') ELSE 0 END AS returned,
 o.completed_at IS NULL AS awaiting
 FROM chosen s JOIN payment_orders o ON o.provider_snapshot->>'partner_site_id'=s.site_id::text
 WHERE o.order_type IN ('partner_customer','partner_stock') AND o.paid_at IS NOT NULL
 ), collections AS (
 SELECT site_id,sum(pay_amount) AS gross,sum(returned) AS refunded,sum(reserved) AS held,
 sum(CASE WHEN awaiting THEN amount ELSE 0 END) AS awaiting,
 sum(pay_amount-amount-returned+refunded) AS fees,
 sum(CASE WHEN awaiting THEN 0 ELSE amount-refunded-reserved END) AS credited,
 count(*) FILTER(WHERE returned IS NULL) AS missing_refund
 FROM receipts GROUP BY site_id
 ), totals AS (
 SELECT s.*,p.hours,COALESCE(u.earned,0) AS earned,COALESCE(u.booked,0) AS booked,
 COALESCE(u.mature,0) AS mature,COALESCE(u.due,0) AS due,COALESCE(u.received,0) AS received,
 COALESCE(u.wholesale,0) AS wholesale,COALESCE(u.split_error,0) AS split_error,
 COALESCE(i.transferred,0) AS transferred,COALESCE(i.adjustments,0) AS adjustments,
 COALESCE(i.inventory_adjustments,0) AS inventory_adjustments,
 COALESCE(i.credits,0) AS credits,COALESCE(i.movements,0) AS movements,
 COALESCE(w.posted,0) AS posted,COALESCE(w.replenished,0) AS replenished,
 COALESCE(w.internal_credit,0) AS internal_credit,COALESCE(w.posted_online,0) AS posted_online,
 COALESCE(b.credits,0) AS customer_paid,COALESCE(d.pending,0) AS pending,COALESCE(d.paid,0) AS paid,
 COALESCE(c.gross,0) AS gross,COALESCE(c.refunded,0) AS refunded,COALESCE(c.fees,0) AS fees,
 COALESCE(c.held,0) AS held,COALESCE(c.awaiting,0) AS awaiting,COALESCE(c.credited,0) AS credited,
 COALESCE(c.missing_refund,0) AS missing_refund
 FROM chosen s CROSS JOIN policy p LEFT JOIN usage u USING(site_id) LEFT JOIN income i USING(site_id)
 LEFT JOIN payouts d USING(site_id) LEFT JOIN inventory w USING(site_id) LEFT JOIN billing b USING(site_id)
 LEFT JOIN collections c USING(site_id)
 )`

// Each equality uses the same MVCC snapshot. Treat negative customer funds as
// debt, not as negative cash in the grand total. Held refunds appear once.
// Offline shop turnover cannot be inferred from issued or redeemed inventory.
const auditParts = `, customer AS (
 SELECT u.partner_site_id AS site_id,u.id,u.balance+COALESCE(u.frozen_balance,0) AS funds
 FROM users u JOIN chosen s ON s.site_id=u.partner_site_id
 ), debt AS (
 SELECT d.site_id,d.customer_id AS id,sum(main_due+owner_due) AS owed
 FROM partner_usage_debt d JOIN chosen USING(site_id) GROUP BY d.site_id,d.customer_id
 ), customers AS (
 SELECT site_id,sum(funds) AS actual,sum(greatest(funds,0)) AS positive,
 sum(abs(greatest(-funds,0)-COALESCE(owed,0))) AS debt_gap,
 min(id) FILTER(WHERE greatest(-funds,0)<>COALESCE(owed,0)) AS debtor
 FROM customer FULL JOIN debt USING(site_id,id) GROUP BY site_id
 ), differences AS (
 SELECT t.site_id, jsonb_build_object(
 'split',split_error,'debt',COALESCE(c.debt_gap,0),'customer_id',c.debtor,
 'customers',COALESCE(c.actual,0)-customer_paid+internal_credit+due,
 'wallet',balance-posted,'income',income+pending+paid+transferred-adjustments-booked,
 'journal',income-movements-credits,'hours',booked-credits,
 'online',credited-customer_paid-posted_online,'missing_refund',missing_refund,
 'total',gross+replenished+adjustments+inventory_adjustments-refunded-paid-balance-COALESCE(c.positive,0)
 -income-(earned-booked)-pending-held-awaiting-wholesale-fees
 ) AS gaps FROM totals t LEFT JOIN customers c USING(site_id)
 )`
const zeroDiscrepancies = `'{"split":0,"debt":0,"customer_id":null,"customers":0,"wallet":0,"income":0,"journal":0,"hours":0,"online":0,"missing_refund":0,"total":0}'::jsonb`

func (r *partnerRepository) ReconcileSites(ctx context.Context) ([]service.PartnerDiscrepancy, error) {
	const q = incomeParts + auditParts + ` SELECT site_id,gaps FROM differences WHERE gaps<>` + zeroDiscrepancies
	rows, err := r.client.QueryContext(ctx, q, service.SettingKeyPartnerPolicy, 0, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var result []service.PartnerDiscrepancy
	for rows.Next() {
		var d service.PartnerDiscrepancy
		var data []byte
		if err = rows.Scan(&d.SiteID, &data); err != nil {
			return nil, err
		}
		d.Differences = data
		result = append(result, d)
	}
	return result, rows.Err()
}

func (r *partnerRepository) AutoStockSites(ctx context.Context) ([]int64, error) {
	const q = `WITH policy AS (SELECT ` + financeHoursSQL + ` AS hours)
 SELECT site_id FROM partner_wallets w CROSS JOIN policy WHERE auto_stock
 AND (w.income>0 OR EXISTS(SELECT 1 FROM partner_hourly_usage h WHERE h.site_id=w.site_id
 AND owner_income>settled_income AND ` + matureHourSQL + `)) ORDER BY site_id`
	rows, err := r.client.QueryContext(ctx, q, service.SettingKeyPartnerPolicy)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r *partnerRepository) ReadFinance(ctx context.Context, scope service.PartnerScope, offset, limit int) (*service.PartnerFinance, error) {
	owner := scope.ActorID
	if scope.Admin {
		owner = 0
	}
	const lists = `, history AS (
 SELECT e.id,e.actor_id,e.kind,e.amount::text,e.income_after::text,e.wallet_delta::text,e.wallet_after::text,
 e.settled::text,e.payout_id,e.reason,e.created_at
 FROM partner_income_entries e JOIN chosen USING(site_id) ORDER BY e.id DESC LIMIT $4 OFFSET $5
 ), applications AS (
 SELECT p.id,p.amount::text,p.state,p.created_at,p.reviewed_at,p.reviewed_by,p.finished_by,p.finished_at,p.note,
 CASE WHEN $6::boolean AND p.state='approved' THEN p.destination ELSE '' END AS destination
 FROM partner_payouts p JOIN chosen USING(site_id) ORDER BY p.id DESC LIMIT $4 OFFSET $5
 ), orders AS (
 SELECT id,paid_at,order_type,pay_amount::text,amount::text,(pay_amount-amount)::text AS fee,
 refunded::text,returned::text,reserved::text,status
 FROM receipts ORDER BY id DESC LIMIT $4 OFFSET $5
 ) SELECT t.site_id,t.owner_id,jsonb_build_object('balance',balance::text,'earned',earned::text,'auto',auto_stock,
 'income',(income+mature)::text,'waiting',(earned-booked-mature)::text,'debt',debt::text,
 'pending',pending::text,'paid',paid::text,'transferred',transferred::text,'hours',hours,'version',payee_version,
 'fees',fees::text,'gross',gross::text,'returned',refunded::text,'reserved',held::text,
 'due',due::text,'received',received::text,'wholesale',wholesale::text,'unposted',awaiting::text),
 COALESCE((SELECT jsonb_agg(h ORDER BY id DESC) FROM history h),'[]'),
 (SELECT count(*) FROM partner_income_entries WHERE site_id=t.site_id),
 COALESCE((SELECT jsonb_agg(a ORDER BY id DESC) FROM applications a),'[]'),
 (SELECT count(*) FROM partner_payouts WHERE site_id=t.site_id),
 COALESCE((SELECT jsonb_agg(o ORDER BY id DESC) FROM orders o),'[]'),(SELECT count(*) FROM receipts),`
	q, tail := incomeParts, "NULL::jsonb FROM totals t"
	if scope.Admin {
		q += auditParts
		tail = "gaps FROM totals t JOIN differences USING(site_id)"
	}
	var f service.PartnerFinance
	var summary, history, payouts, orders, check []byte
	err := scanSingleRow(ctx, r.client, q+lists+tail, []any{service.SettingKeyPartnerPolicy, scope.SiteID, owner, limit, offset, scope.Admin},
		&f.SiteID, &f.OwnerID, &summary, &history, &f.Total, &payouts, &f.PayoutCount, &orders, &f.PaymentCount, &check)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrPartnerSiteNotFound
	}
	if err != nil {
		return nil, err
	}
	f.Summary, f.History, f.Payments, f.Check = summary, history, orders, check
	if err = json.Unmarshal(payouts, &f.Payouts); err != nil {
		return nil, err
	}
	return &f, nil
}
