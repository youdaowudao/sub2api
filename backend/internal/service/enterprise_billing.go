package service

import (
	"strconv"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// Both rates are percentages. A bank transfer is already invoiced in full.
type EnterpriseBillingRates struct {
	BankCreditPercent float64 `json:"bank_credit_percent"`
	InvoiceFeePercent float64 `json:"invoice_fee_percent"`
}

var ErrEnterpriseBillingRates = infraerrors.BadRequest("ENTERPRISE_BILLING_RATES", "请输入大于 0 且不超过 100 的对公到账比例和开票费率")

func (r EnterpriseBillingRates) Valid() bool {
	return r.BankCreditPercent > 0 && r.BankCreditPercent <= 100 &&
		r.InvoiceFeePercent > 0 && r.InvoiceFeePercent <= 100
}

func parseEnterpriseBillingRates(values map[string]string) EnterpriseBillingRates {
	return EnterpriseBillingRates{
		BankCreditPercent: pcParseFloat(values[SettingKeyEnterpriseBankCreditPercent], 80),
		InvoiceFeePercent: pcParseFloat(values[SettingKeyEnterpriseInvoiceFeePercent], 6),
	}
}

func (r EnterpriseBillingRates) writeTo(updates map[string]string) error {
	if !r.Valid() {
		return ErrEnterpriseBillingRates
	}
	updates[SettingKeyEnterpriseBankCreditPercent] = strconv.FormatFloat(r.BankCreditPercent, 'f', -1, 64)
	updates[SettingKeyEnterpriseInvoiceFeePercent] = strconv.FormatFloat(r.InvoiceFeePercent, 'f', -1, 64)
	return nil
}
