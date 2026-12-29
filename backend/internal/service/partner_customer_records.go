package service

import (
	"context"
	"time"

	apierr "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// PartnerCustomerRecords is a single customer and one page of their original records.
// Historical amounts travel as decimal strings, including negative reversals.
type PartnerCustomerRecords struct {
	Customer PartnerCustomer         `json:"customer"`
	Items    []PartnerCustomerRecord `json:"items"`
	More     bool                    `json:"more"`
}

type PartnerCustomerRecord struct {
	ID         int64     `json:"id"`
	At         time.Time `json:"at"`
	Kind       string    `json:"kind,omitempty"`
	Status     string    `json:"status,omitempty"`
	Model      string    `json:"model,omitempty"`
	RequestID  string    `json:"request_id,omitempty"`
	KeyID      int64     `json:"key_id,omitempty"`
	Mask       string    `json:"mask,omitempty"`
	Input      int64     `json:"input,omitempty"`
	Output     int64     `json:"output,omitempty"`
	CacheWrite int64     `json:"cache_write,omitempty"`
	CacheRead  int64     `json:"cache_read,omitempty"`
	Images     int64     `json:"images,omitempty"`
	Duration   *int64    `json:"duration,omitempty"`
	Amount     string    `json:"amount,omitempty"`
	Currency   string    `json:"currency,omitempty"`
	Original   string    `json:"original,omitempty"`
	Balance    string    `json:"balance,omitempty"`
	Refunded   string    `json:"refunded,omitempty"`
	OrderID    int64     `json:"order_id,omitempty"`
	SourceID   int64     `json:"source_id,omitempty"`
	CodeID     int64     `json:"code_id,omitempty"`
	HTTP       int       `json:"http,omitempty"`
	Category   string    `json:"category,omitempty"`
}

type PartnerRecordQuery struct {
	CustomerID    int64
	Book          string
	RecordID      int64
	OrderID       int64
	Offset, Limit int
}

func (p *PartnerService) CustomerRecords(ctx context.Context, scope PartnerScope, q PartnerRecordQuery) (*PartnerCustomerRecords, error) {
	if q.CustomerID <= 0 || scope.ActorID <= 0 || scope.Admin != (scope.SiteID > 0) || scope.SiteID < 0 || q.Offset < 0 || q.Limit < 1 ||
		q.RecordID < 0 || q.Book == "balance" && q.RecordID != 0 || q.OrderID < 0 || q.OrderID > 0 && (q.Book != "balance" || q.RecordID != 0) {
		return nil, apierr.BadRequest("INVALID_CUSTOMER_RECORD", "Invalid customer record")
	}
	return p.sites.CustomerRecords(ctx, scope, q)
}
