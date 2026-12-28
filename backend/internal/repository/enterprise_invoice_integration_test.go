//go:build integration && !red_old

package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func TestEnterpriseInvoiceAndBankReceipt(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	repo := newUserRepositoryWithSQL(client, integrationDB)
	codes := NewRedeemCodeRepository(client)
	redeem := service.NewRedeemService(codes, repo, nil, nil, nil, client, nil, nil)
	billing := service.NewPaymentService(client, nil, nil, redeem, nil, nil, repo, nil, nil)
	tag := fmt.Sprintf("invoice-%d", time.Now().UnixNano())
	account := &service.User{Email: tag + "@example.test", Role: service.RoleUser, Status: service.StatusActive, Balance: 59.99, Concurrency: 5}
	require.NoError(t, account.SetPassword("fixture-password"))
	require.NoError(t, repo.Create(ctx, account))
	owner := service.EnterpriseIdentity{UserID: account.ID, CompanyID: account.ID, Role: service.EnterpriseOwner}
	t.Cleanup(func() {
		for _, query := range []string{
			"DELETE FROM payment_audit_logs WHERE order_id IN (SELECT id::text FROM payment_orders WHERE user_id=$1)",
			"DELETE FROM payment_orders WHERE user_id=$1",
			"DELETE FROM redeem_codes WHERE used_by=$1",
			"DELETE FROM enterprise_invoices WHERE company_id=$1",
			"DELETE FROM enterprise_invoice_profiles WHERE company_id=$1",
			"UPDATE users SET enterprise_id=NULL,enterprise_role=NULL WHERE id=$1",
			"DELETE FROM enterprises WHERE owner_id=$1",
			"DELETE FROM users WHERE id=$1",
		} {
			_, err := integrationDB.ExecContext(ctx, query, account.ID)
			require.NoError(t, err)
		}
	})
	_, err := repo.OpenEnterprise(ctx, account.ID, "Test company", "fixture-password", "")
	require.NoError(t, err)
	now := time.Now()
	order, err := client.PaymentOrder.Create().SetUserID(account.ID).SetUserEmail(account.Email).SetUserName("test").
		SetOrderType(payment.OrderTypeBalance).SetPaymentType(payment.TypeAlipay).SetPaymentTradeNo("").SetStatus(service.OrderStatusCompleted).
		SetAmount(1100).SetPayAmount(1000).SetBonusAmount(100).SetPaidAt(now).SetExpiresAt(now).
		SetOutTradeNo(tag).SetRechargeCode("PAY-" + tag).SetClientIP("").SetSrcHost("").Save(ctx)
	require.NoError(t, err)
	preview, err := billing.EnterpriseInvoiceSources(ctx, owner)
	require.NoError(t, err)
	require.Len(t, preview.Items, 1)
	require.Equal(t, "1000", preview.Items[0].Amount.String())
	details := service.EnterpriseInvoiceDetails{Title: "星河科技", TaxID: "TEST123", Email: account.Email}
	controls, err := repo.EnterpriseControls(ctx, owner.UserID)
	require.NoError(t, err)
	require.Nil(t, controls.Invoice)
	profile := service.EnterpriseInvoiceProfile{EnterpriseInvoiceDetails: details}
	bad := profile
	bad.TaxID = "a123"
	require.ErrorIs(t, billing.SaveEnterpriseInvoiceProfile(ctx, owner, bad, false), service.ErrInvoiceInput)
	bad = profile
	bad.Title = "Test company"
	require.ErrorIs(t, billing.SaveEnterpriseInvoiceProfile(ctx, owner, bad, false), service.ErrInvoiceInput)
	require.NoError(t, billing.SaveEnterpriseInvoiceProfile(ctx, owner, profile, false))
	raw, err := billing.EnterpriseInvoiceProfiles(ctx, owner)
	require.NoError(t, err)
	var profiles []service.EnterpriseInvoiceProfile
	require.NoError(t, json.Unmarshal(raw, &profiles))
	require.Len(t, profiles, 1)
	profile = profiles[0]
	for i := 0; i < 4; i++ {
		require.NoError(t, billing.SaveEnterpriseInvoiceProfile(ctx, owner, service.EnterpriseInvoiceProfile{EnterpriseInvoiceDetails: details}, false))
	}
	require.ErrorIs(t, billing.SaveEnterpriseInvoiceProfile(ctx, owner, service.EnterpriseInvoiceProfile{EnterpriseInvoiceDetails: details}, false), service.ErrInvoiceProfileLimit)
	input := service.EnterpriseInvoiceRequest{ProfileID: profile.ID, Revision: profile.Revision, Source: "order", IDs: []int64{order.ID},
		Amount: decimal.NewFromInt(1000), FeePercent: decimal.NewFromInt(6), Fee: decimal.NewFromInt(60)}
	balance := func(expected float64) {
		user, err := repo.GetByID(ctx, account.ID)
		require.NoError(t, err)
		require.InDelta(t, expected, user.Balance, 0.00000001)
	}
	_, err = billing.SubmitEnterpriseInvoice(ctx, owner, input)
	require.Error(t, err)
	balance(59.99)
	_, err = repo.AdjustBalance(ctx, account.ID, 0.01)
	require.NoError(t, err)
	type result struct {
		id  int64
		err error
	}
	claims := make(chan result, 2)
	for i := 0; i < 2; i++ {
		go func() { id, err := billing.SubmitEnterpriseInvoice(ctx, owner, input); claims <- result{id, err} }()
	}
	first, second := <-claims, <-claims
	if first.err != nil {
		first, second = second, first
	}
	require.NoError(t, first.err)
	require.ErrorIs(t, second.err, service.ErrInvoiceChanged)
	_, err = repo.RestorePersonal(ctx, owner.UserID)
	require.ErrorIs(t, err, service.ErrEnterprisePendingInvoice)
	balance(0)
	_, err = billing.ExecuteRefund(ctx, &service.RefundPlan{OrderID: order.ID, Order: order})
	require.Error(t, err)
	_, err = integrationDB.ExecContext(ctx, "UPDATE users SET balance=-80 WHERE id=$1", account.ID)
	require.NoError(t, err)
	require.NoError(t, billing.RejectEnterpriseInvoice(ctx, 1, first.id, "Incorrect title"))
	require.Error(t, billing.RejectEnterpriseInvoice(ctx, 1, first.id, "Repeat"))
	balance(-20)
	controls, err = repo.EnterpriseControls(ctx, owner.UserID)
	require.NoError(t, err)
	require.Equal(t, &details, controls.Invoice)
	require.Equal(t, 80.0, controls.BankCreditPercent)
	receipt := service.EnterpriseBankReceipt{CompanyID: account.ID, RequestID: tag,
		Paid: decimal.NewFromInt(12500), Credit: decimal.NewFromInt(10000),
		EnterpriseInvoiceDetails: service.EnterpriseInvoiceDetails{Title: "星河科技有限公司", TaxID: "TEST987", Email: account.Email}}
	bank, err := billing.RegisterEnterpriseBankReceipt(ctx, 1, receipt)
	require.NoError(t, err)
	_, err = repo.RestorePersonal(ctx, owner.UserID)
	require.ErrorIs(t, err, service.ErrEnterprisePendingBank)
	controls, err = repo.EnterpriseControls(ctx, owner.UserID)
	require.NoError(t, err)
	require.Equal(t, &details, controls.Invoice)
	registered, err := client.PaymentOrder.Get(ctx, bank)
	require.NoError(t, err)
	require.Empty(t, registered.PaymentTradeNo)
	require.NotEmpty(t, registered.OutTradeNo)
	require.NotNil(t, registered.PaidAt)
	require.Equal(t, 12500.0, registered.PayAmount)
	require.Equal(t, 10000.0, registered.Amount)
	repeated, err := billing.RegisterEnterpriseBankReceipt(ctx, 1, receipt)
	require.NoError(t, err)
	require.Equal(t, bank, repeated)
	changed := receipt
	changed.TaxID = "NEW_TAX"
	_, err = billing.RegisterEnterpriseBankReceipt(ctx, 1, changed)
	require.Error(t, err)
	balance(9980)
	credited, err := client.User.Get(ctx, account.ID)
	require.NoError(t, err)
	require.Equal(t, 10000.0, credited.TotalRecharged)
	stats, err := NewCheckinRepository(client).LoadStats(ctx, account.ID, now.Format("2006-01-02"), &service.CheckinRecentRechargeQuery{
		Start: now.Add(-time.Hour), End: time.Now().Add(time.Hour), MinAdminNet: decimal.Zero,
	})
	require.NoError(t, err)
	require.NotNil(t, stats.RecentPaidRecharge)
	require.Equal(t, "10000", stats.RecentPaidRecharge.String())
	preview, err = billing.EnterpriseInvoiceSources(ctx, owner)
	require.NoError(t, err)
	require.Len(t, preview.Items, 1)
	require.Equal(t, order.ID, preview.Items[0].ID)
	history, total, err := billing.EnterpriseInvoices(ctx, owner, false, 1, 10)
	require.NoError(t, err)
	require.Equal(t, int64(2), total)
	require.Equal(t, "12500", history[0].Amount.String())
	require.True(t, history[0].Fee.IsZero())
	require.Error(t, billing.RejectEnterpriseInvoice(ctx, 1, history[0].ID, "Bank"))
	require.ErrorIs(t, billing.IssueEnterpriseInvoice(ctx, 1, history[0].ID, "  "), service.ErrInvoiceInput)
	require.NoError(t, billing.IssueEnterpriseInvoice(ctx, 1, history[0].ID, " "+tag+" "))
	require.ErrorIs(t, billing.IssueEnterpriseInvoice(ctx, 1, history[0].ID, tag+"-again"), service.ErrInvoiceChanged)
	require.NoError(t, billing.SaveEnterpriseInvoiceProfile(ctx, owner, service.EnterpriseInvoiceProfile{ID: profile.ID, Revision: profile.Revision, EnterpriseInvoiceDetails: service.EnterpriseInvoiceDetails{Title: "新抬头", TaxID: "T123", Email: account.Email}}, false))
	_, err = billing.SubmitEnterpriseInvoice(ctx, owner, input)
	require.ErrorIs(t, err, service.ErrInvoiceChanged)
	balance(9980)
	raw, err = billing.EnterpriseInvoiceProfiles(ctx, owner)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &profiles))
	require.Equal(t, profile.Revision+1, profiles[0].Revision)
	profile = profiles[0]
	_, err = repo.RestorePersonal(ctx, owner.UserID)
	require.NoError(t, err)
	affiliates := NewAffiliateRepository(client, integrationDB)
	_, err = affiliates.EnsureUserAffiliate(ctx, account.ID)
	require.NoError(t, err)
	applied, err := affiliates.AccrueQuota(ctx, account.ID, account.ID, 1, 0, &bank)
	require.NoError(t, err)
	require.False(t, applied)
	balance(9980)
	hidden, count, err := billing.EnterpriseInvoices(ctx, owner, false, 1, 10)
	require.NoError(t, err)
	require.Empty(t, hidden)
	require.Zero(t, count)
	_, err = billing.SubmitEnterpriseInvoice(ctx, owner, input)
	require.ErrorIs(t, err, service.ErrInvoiceChanged)
	otherReceipt := receipt
	otherReceipt.RequestID = tag + "-personal"
	_, err = billing.RegisterEnterpriseBankReceipt(ctx, 1, otherReceipt)
	require.ErrorIs(t, err, service.ErrEnterpriseForbidden)
	_, err = repo.OpenEnterprise(ctx, owner.UserID, "New name", "fixture-password", "")
	require.NoError(t, err)
	got, count, err := billing.EnterpriseInvoices(ctx, owner, false, 1, 10)
	require.NoError(t, err)
	require.Equal(t, total, count)
	require.Equal(t, history[0].ID, got[0].ID)
	require.Equal(t, "issued", got[0].Status)
	require.Equal(t, tag, got[0].Number)
	require.Equal(t, receipt.EnterpriseInvoiceDetails, got[0].EnterpriseInvoiceDetails)
	hidden, count, err = billing.EnterpriseInvoices(ctx, service.EnterpriseIdentity{UserID: owner.UserID, CompanyID: owner.CompanyID + 1, Role: service.EnterpriseAdmin}, false, 1, 10)
	require.NoError(t, err)
	require.Empty(t, hidden)
	require.Zero(t, count)
	data, err := repo.EnterpriseFinance(ctx, owner, service.EnterpriseReportFilter{Start: now.Add(-time.Hour), Cutoff: time.Now().Add(time.Hour), Page: 1, Size: 20})
	require.NoError(t, err)
	var ledger struct {
		Income float64
		Items  []struct {
			Kind   string
			Amount float64
		}
	}
	require.NoError(t, json.Unmarshal(data, &ledger))
	require.Equal(t, 10000.0, ledger.Income)
	require.Len(t, ledger.Items, 3)
	_, err = client.PaymentOrder.UpdateOneID(order.ID).SetStatus(service.OrderStatusPartiallyRefunded).
		SetAmount(140).SetRefundAmount(139.99).Save(ctx)
	require.NoError(t, err)
	preview, err = billing.EnterpriseInvoiceSources(ctx, owner)
	require.NoError(t, err)
	require.Empty(t, preview.Items)
	_, err = billing.SubmitEnterpriseInvoice(ctx, owner, input)
	require.ErrorIs(t, err, service.ErrInvoiceChanged)
	balance(9980)

	// Another registration can legitimately have the same company and amounts.
	receipt.RequestID = tag + "-second"
	another, err := billing.RegisterEnterpriseBankReceipt(ctx, 1, receipt)
	require.NoError(t, err)
	require.NotEqual(t, bank, another)
	balance(19980)
	t.Run("personal_orders_are_owner_only", func(t *testing.T) {
		invitee := &service.User{Email: tag + "-admin@example.test", Role: service.RoleUser, Status: service.StatusActive, EnterpriseID: account.ID, EnterpriseRole: service.EnterpriseAdmin}
		require.NoError(t, invitee.SetPassword("fixture-password"))
		require.NoError(t, repo.Create(ctx, invitee))
		t.Cleanup(func() {
			_, err := integrationDB.ExecContext(ctx, "DELETE FROM users WHERE id=$1", invitee.ID)
			require.NoError(t, err)
		})
		manager := service.EnterpriseIdentity{UserID: invitee.ID, CompanyID: account.ID, Role: service.EnterpriseAdmin}
		t.Run("company_managers_share_profiles", func(t *testing.T) {
			require.NoError(t, billing.SaveEnterpriseInvoiceProfile(ctx, owner, profiles[4], true))
			added := service.EnterpriseInvoiceProfile{EnterpriseInvoiceDetails: service.EnterpriseInvoiceDetails{
				Title: "财务部", TaxID: "TEST456", Email: invitee.Email,
			}}
			require.NoError(t, billing.SaveEnterpriseInvoiceProfile(ctx, manager, added, false))
			saved, err := billing.EnterpriseInvoiceProfiles(ctx, owner)
			require.NoError(t, err)
			var shared []service.EnterpriseInvoiceProfile
			require.NoError(t, json.Unmarshal(saved, &shared))
			require.Len(t, shared, 5)
			current := shared[4]
			require.Equal(t, added.EnterpriseInvoiceDetails, current.EnterpriseInvoiceDetails)
			current.Title = "财务中心"
			require.NoError(t, billing.SaveEnterpriseInvoiceProfile(ctx, manager, current, false))
			require.ErrorIs(t, billing.SaveEnterpriseInvoiceProfile(ctx, owner, current, true), service.ErrInvoiceProfileChanged)
			current.Revision++
			foreign := manager
			foreign.CompanyID++
			require.ErrorIs(t, billing.SaveEnterpriseInvoiceProfile(ctx, foreign, current, true), service.ErrInvoiceProfileChanged)
			require.NoError(t, billing.SaveEnterpriseInvoiceProfile(ctx, manager, current, true))
			require.NoError(t, billing.SaveEnterpriseInvoiceProfile(ctx, owner, added, false))
			_, err = integrationDB.ExecContext(ctx, "UPDATE users SET enterprise_role='member' WHERE id=$1", manager.UserID)
			require.NoError(t, err)
			require.ErrorIs(t, billing.SaveEnterpriseInvoiceProfile(ctx, manager, profile, true), service.ErrInvoiceProfileChanged)
			_, err = integrationDB.ExecContext(ctx, "UPDATE users SET enterprise_role='admin' WHERE id=$1", manager.UserID)
			require.NoError(t, err)
		})
		// One order predates the company, another was created during the
		// personal interval. Both were paid while the company was active.
		for index, created := range []string{"created_at-interval '1 day'", "lower(personal_periods)"} {
			ref := fmt.Sprintf("%s-old-%d", tag, index)
			var id int64
			err := integrationDB.QueryRowContext(ctx, `INSERT INTO payment_orders
			 (user_id,user_email,user_name,order_type,payment_type,payment_trade_no,status,amount,pay_amount,paid_at,expires_at,
			 out_trade_no,recharge_code,client_ip,src_host,created_at)
			 SELECT e.owner_id,$2,'test','balance','alipay','','COMPLETED',100,100,now(),now(),$3::text,'PAY-'||$3::text,'','',`+created+`
			 FROM enterprises e WHERE owner_id=$1 RETURNING id`, account.ID, account.Email, ref).Scan(&id)
			require.NoError(t, err)
			input := service.EnterpriseInvoiceRequest{ProfileID: profile.ID, Revision: profile.Revision, Source: "order", IDs: []int64{id},
				Amount: decimal.NewFromInt(100), FeePercent: decimal.NewFromInt(6), Fee: decimal.NewFromInt(6)}
			_, err = billing.SubmitEnterpriseInvoice(ctx, manager, input)
			require.ErrorIs(t, err, service.ErrInvoiceChanged)
			var available bool
			require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT invoice_id IS NULL FROM payment_orders WHERE id=$1", id).Scan(&available))
			require.True(t, available)
		}
		mine, err := billing.EnterpriseInvoiceSources(ctx, owner)
		require.NoError(t, err)
		require.Len(t, mine.Items, 2)
		visible, err := billing.EnterpriseInvoiceSources(ctx, manager)
		require.NoError(t, err)
		require.Empty(t, visible.Items)
		balance(19980)
	})
}
