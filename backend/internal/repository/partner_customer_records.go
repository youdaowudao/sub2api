package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Each SELECT is a whitelist. Keep the one-row customer scope in the same
// snapshot as the records, including when a link pins one original record.
// No query uses the current price, a host name, or an email to reconstruct history.
func customerBook(book string) (string, error) {
	switch book {
	case "usage":
		return `SELECT u.id,u.created_at AS at,u.request_id,u.api_key_id AS key_id,
    COALESCE(NULLIF(u.requested_model,''),u.model) AS model,
    u.input_tokens AS input,u.output_tokens AS output,u.cache_creation_tokens AS cache_write,
    u.cache_read_tokens AS cache_read,u.image_count AS images,u.duration_ms AS duration,
    u.total_cost::text AS original,u.actual_cost::text AS amount
   FROM usage_logs u WHERE u.user_id=c.id`, nil
	case "errors":
		// Return the customer-facing category only, without request bodies, logs or upstream diagnostics.
		where, _ := buildOpsErrorLogsWhere(&service.OpsErrorLogFilter{View: "all", ExcludeCountTokens: true})
		return `SELECT e.id,e.created_at AS at,COALESCE(NULLIF(e.requested_model,''),e.model) AS model,
    e.api_key_id AS key_id,e.request_id,COALESCE(e.error_phase,'') AS phase,COALESCE(e.error_type,'') AS error_type,
    CASE WHEN e.async_task IS NOT NULL THEN COALESCE(e.status_code,0)
         ELSE COALESCE(e.upstream_status_code,e.status_code,0) END AS http
   FROM ops_error_logs e ` + where + ` AND e.user_id=c.id`, nil
	case "orders":
		return `SELECT o.id,o.created_at AS at,o.status,o.provider_snapshot->>'currency' AS currency,o.amount::text AS amount,o.pay_amount::text AS original,
    CASE WHEN o.status IN ('REFUNDED','PARTIALLY_REFUNDED') THEN o.refund_amount ELSE 0 END::text AS refunded
   FROM payment_orders o WHERE o.user_id=c.id AND o.order_type='partner_customer'
    AND o.provider_snapshot->>'partner_site_id'=c.site_id::text`, nil
	case "balance":
		// Wallet rows use the site's sign. Reverse it for the customer and use
		// customer_after, never the operating wallet's balance_after.
		return `SELECT p.id,p.created_at AS at,p.kind,p.amount::text AS amount,p.balance_after::text AS balance,p.order_id,
      NULL::bigint AS code_id,NULL::bigint AS source_id
   FROM partner_customer_payments p
   WHERE p.site_id=c.site_id AND p.customer_id=c.id AND ($7::bigint=0 OR p.order_id=$7)
   UNION ALL
   SELECT w.id,w.created_at,w.kind,(-w.amount)::text,w.customer_after::text,NULL::bigint,w.code_id,w.source_id
   FROM partner_wallet_entries w WHERE w.site_id=c.site_id AND w.customer_id=c.id AND $7=0`, nil
	case "keys":
		return `SELECT k.id,k.created_at AS at,k.status,
    CASE WHEN length(k.key)>12 THEN left(k.key,6)||'…'||right(k.key,4)
         WHEN length(k.key)>4 THEN left(k.key,4)||'…' ELSE '…' END AS mask
   FROM api_keys k WHERE k.user_id=c.id AND k.deleted_at IS NULL`, nil
	}
	return "", service.ErrUserNotFound
}

func (r *partnerRepository) CustomerRecords(ctx context.Context, scope service.PartnerScope, q service.PartnerRecordQuery) (*service.PartnerCustomerRecords, error) {
	book, err := customerBook(q.Book)
	if err != nil {
		return nil, err
	}
	// Fetch one look-ahead row rather than counting the entire usage history.
	// The two balance journals have independent sequences, so kind breaks ties.
	order := "at DESC,id DESC"
	args := []any{scope.Admin, scope.ActorID, scope.SiteID, q.CustomerID, q.Limit + 1, q.Offset}
	if q.Book == "balance" {
		order += ",kind"
		args = append(args, q.OrderID)
	}
	if q.RecordID > 0 {
		args = append(args, q.RecordID)
		book = "SELECT * FROM (" + book + ") records WHERE id=$" + strconv.Itoa(len(args)) + "::bigint"
	}
	stmt := partnerVisibleCustomers + `
 AND c.id=$4
 ) SELECT to_jsonb(c),COALESCE((
 SELECT jsonb_agg(to_jsonb(page) ORDER BY ` + order + `) FROM (
 SELECT * FROM (` + book + `) entries ORDER BY ` + order + ` LIMIT $5 OFFSET $6
 ) page),'[]'::jsonb) FROM visible c`
	var user, rows []byte
	if err = scanSingleRow(ctx, r.client, stmt, args, &user, &rows); errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrUserNotFound
	} else if err != nil {
		return nil, err
	}
	var out service.PartnerCustomerRecords
	if err = json.Unmarshal(user, &out.Customer); err != nil {
		return nil, err
	}
	if out.Customer.ID != q.CustomerID || out.Customer.SiteID <= 0 || scope.SiteID > 0 && out.Customer.SiteID != scope.SiteID {
		return nil, service.ErrUserNotFound
	}
	var items []struct {
		service.PartnerCustomerRecord
		Phase     string `json:"phase"`
		ErrorType string `json:"error_type"`
	}
	if err = json.Unmarshal(rows, &items); err != nil {
		return nil, err
	}
	out.More = len(items) > q.Limit
	out.Items = make([]service.PartnerCustomerRecord, 0, min(len(items), q.Limit))
	for _, item := range items[:min(len(items), q.Limit)] {
		if q.Book == "errors" {
			item.Category = service.MapUserErrorCategory(item.Phase, item.ErrorType)
		}
		out.Items = append(out.Items, item.PartnerCustomerRecord)
	}
	return &out, nil
}
