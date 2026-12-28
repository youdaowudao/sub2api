package service

import (
	"context"
	"regexp"
	"strings"
	"unicode"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var (
	invoiceTitle             = regexp.MustCompile(`^[\p{Han}（）·]+$`)
	invoiceTaxID             = regexp.MustCompile(`^[A-Z0-9]+$`)
	ErrInvoiceProfileLimit   = infraerrors.BadRequest("ENTERPRISE_INVOICE_PROFILE_LIMIT", "已有五份开票资料，请修改或删除一份后再添加")
	ErrInvoiceProfileChanged = infraerrors.Conflict("ENTERPRISE_INVOICE_PROFILE_CHANGED", "开票资料已变更，请刷新后重新选择")
)

type EnterpriseInvoiceProfile struct {
	EnterpriseInvoiceDetails
	ID       int64 `json:"id"`
	Revision int64 `json:"revision"`
}

func (v *EnterpriseInvoiceProfile) validate() error {
	if err := v.EnterpriseInvoiceDetails.validate(); err != nil {
		return err
	}
	if !invoiceTitle.MatchString(v.Title) || !strings.ContainsFunc(v.Title, func(ch rune) bool { return unicode.Is(unicode.Han, ch) }) || !invoiceTaxID.MatchString(v.TaxID) {
		return ErrInvoiceInput
	}
	return nil
}

const invoiceProfiles = `COALESCE((SELECT jsonb_agg(jsonb_build_object('id',p.id,'revision',p.revision,
 'title',p.title,'tax_id',p.tax_id,'email',p.email) ORDER BY p.slot)
 FROM enterprise_invoice_profiles p WHERE p.company_id=e.owner_id),'[]'::jsonb)`

func (s *PaymentService) EnterpriseInvoiceProfiles(ctx context.Context, actor EnterpriseIdentity) ([]byte, error) {
	if !actor.Manager() {
		return nil, ErrEnterpriseForbidden
	}
	rows, err := s.entClient.QueryContext(ctx, invoiceCompany+`) SELECT profiles FROM company`, actor.CompanyID, actor.UserID)
	if err != nil {
		return nil, err
	}
	var profiles []byte
	if err := scanInvoiceResult(rows, &profiles); err != nil {
		return nil, err
	}
	return profiles, nil
}

// The five slots are enforced by the database, including concurrent inserts.
// Editing never changes the snapshot on a submitted invoice.
func (s *PaymentService) SaveEnterpriseInvoiceProfile(ctx context.Context, actor EnterpriseIdentity, v EnterpriseInvoiceProfile, remove bool) error {
	if !actor.Manager() {
		return ErrEnterpriseForbidden
	}
	if v.ID < 0 || (v.ID > 0 && v.Revision <= 0) || (remove && v.ID == 0) {
		return ErrInvoiceInput
	}
	if !remove {
		if err := v.validate(); err != nil {
			return err
		}
	}
	const company = `WITH company AS (SELECT e.owner_id` + invoiceManagerScope + `
 AND u.enterprise_id=e.owner_id AND u.enterprise_role='owner' AND u.status='active' FOR SHARE OF e)`
	query := company + ` INSERT INTO enterprise_invoice_profiles(company_id,slot,title,tax_id,email)
 SELECT c.owner_id,n,$3,$4,$5 FROM company c CROSS JOIN generate_series(1,5) n
 WHERE NOT EXISTS(SELECT 1 FROM enterprise_invoice_profiles p WHERE p.company_id=c.owner_id AND p.slot=n)
 ORDER BY n LIMIT 1 ON CONFLICT (company_id,slot) DO NOTHING`
	args := []any{actor.CompanyID, actor.UserID, v.Title, v.TaxID, v.Email}
	if v.ID > 0 {
		const where = ` WHERE company_id=(SELECT owner_id FROM company) AND id=$3 AND revision=$4`
		args = []any{actor.CompanyID, actor.UserID, v.ID, v.Revision}
		if remove {
			query = company + ` DELETE FROM enterprise_invoice_profiles` + where
		} else {
			query = company + ` UPDATE enterprise_invoice_profiles SET title=$5,tax_id=$6,email=$7,revision=revision+1` + where
			args = append(args, v.Title, v.TaxID, v.Email)
		}
	}
	result, err := s.entClient.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil || count == 1 {
		return err
	}
	if v.ID == 0 {
		return ErrInvoiceProfileLimit
	}
	return ErrInvoiceProfileChanged
}
