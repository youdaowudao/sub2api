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
	"github.com/Wei-Shaw/sub2api/internal/service/ticket"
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
	require.Empty(t, controls.Profiles)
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
	type claimResult struct {
		id  int64
		err error
	}
	claims := make(chan claimResult, 2)
	for i := 0; i < 2; i++ {
		go func() { id, err := billing.SubmitEnterpriseInvoice(ctx, owner, input); claims <- claimResult{id, err} }()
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
	require.Len(t, controls.Profiles, 5)
	require.Equal(t, profile, controls.Profiles[0])
	require.Equal(t, 80.0, controls.BankCreditPercent)
	admin := &service.User{Email: tag + "-admin-site@example.test", Role: service.RoleAdmin, Status: service.StatusActive}
	require.NoError(t, admin.SetPassword("fixture-password"))
	require.NoError(t, repo.Create(ctx, admin))
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(ctx, "DELETE FROM users WHERE id=$1", admin.ID)
		require.NoError(t, err)
	})
	receipt := service.EnterpriseBankReceipt{CompanyID: account.ID, RequestID: tag,
		Paid: decimal.NewFromInt(12500), Credit: decimal.NewFromInt(10000)}
	result, err := billing.RegisterEnterpriseBankReceipt(ctx, admin.ID, receipt)
	require.NoError(t, err)
	require.Equal(t, "unissued", result.InvoiceStatus)
	bank := result.ID
	history, total, err := billing.EnterpriseInvoices(ctx, owner, false, 1, 10)
	require.NoError(t, err)
	require.Equal(t, int64(1), total)
	require.Equal(t, "rejected", history[0].Status)
	ticketRepo := NewTicketRepository(integrationDB)
	before, err := ticketRepo.Summary(ctx, ticket.Actor{ID: admin.ID, Admin: true})
	require.NoError(t, err)
	registered, err := client.PaymentOrder.Get(ctx, bank)
	require.NoError(t, err)
	require.Empty(t, registered.PaymentTradeNo)
	require.NotEmpty(t, registered.OutTradeNo)
	require.NotNil(t, registered.PaidAt)
	require.Equal(t, 12500.0, registered.PayAmount)
	require.Equal(t, 10000.0, registered.Amount)
	receipt.InvoiceStatus = "pending"
	receipt.ProfileID = profile.ID
	receipt.Revision = profile.Revision
	repeated, err := billing.RegisterEnterpriseBankReceipt(ctx, admin.ID, receipt)
	require.NoError(t, err)
	require.Equal(t, bank, repeated.ID)
	require.Equal(t, "unissued", repeated.InvoiceStatus)
	changed := receipt
	changed.Paid = decimal.NewFromInt(12501)
	_, err = billing.RegisterEnterpriseBankReceipt(ctx, admin.ID, changed)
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
	require.Len(t, preview.Items, 2)
	require.Equal(t, bank, preview.Items[0].ID)
	require.Equal(t, "bank", preview.Items[0].Source)
	require.Equal(t, order.ID, preview.Items[1].ID)
	bankInput := service.EnterpriseInvoiceRequest{ProfileID: profile.ID, Revision: profile.Revision, Source: "bank", IDs: []int64{bank}, Amount: receipt.Paid}
	_, err = billing.SubmitEnterpriseInvoice(ctx, owner, bankInput)
	require.NoError(t, err)
	_, err = repo.RestorePersonal(ctx, owner.UserID)
	require.ErrorIs(t, err, service.ErrEnterprisePendingBank)
	history, total, err = billing.EnterpriseInvoices(ctx, owner, false, 1, 10)
	require.NoError(t, err)
	require.Equal(t, int64(2), total)
	require.Equal(t, "12500", history[0].Amount.String())
	require.True(t, history[0].Fee.IsZero())
	require.NoError(t, billing.RejectEnterpriseInvoice(ctx, admin.ID, history[0].ID, "Bank"))
	balance(9980)
	repeated, err = billing.RegisterEnterpriseBankReceipt(ctx, admin.ID, receipt)
	require.NoError(t, err)
	require.Equal(t, "unissued", repeated.InvoiceStatus)
	_, err = billing.SubmitFinanceInvoice(ctx, account.ID, account.ID, bankInput, "issued", "")
	require.ErrorIs(t, err, service.ErrInvoiceChanged)
	id, err := billing.SubmitFinanceInvoice(ctx, admin.ID, account.ID, bankInput, "pending", "")
	require.NoError(t, err)
	history, total, err = billing.EnterpriseInvoices(ctx, owner, false, 1, 10)
	require.NoError(t, err)
	require.Equal(t, int64(3), total)
	require.Equal(t, id, history[0].ID)
	summary, err := ticketRepo.Summary(ctx, ticket.Actor{ID: admin.ID, Admin: true})
	require.NoError(t, err)
	require.Equal(t, before.Finance+1, summary.Finance)
	require.Equal(t, id, summary.LatestInvoice)
	require.Equal(t, before.Managed, summary.Managed)
	nonstaff, err := ticketRepo.Summary(ctx, ticket.Actor{ID: owner.UserID})
	require.NoError(t, err)
	require.Zero(t, nonstaff.Finance)
	require.Zero(t, nonstaff.LatestInvoice)
	query := service.FinancePaymentQuery{InvoiceID: id, Search: fmt.Sprintf("#%d", order.ID), Page: 1, Size: 1}
	data, err := billing.FinancePayments(ctx, admin.ID, query)
	require.NoError(t, err)
	var payments struct {
		Items, Selected []struct {
			ID     int64
			Net    float64
			Number string
			Status string `json:"invoice_status"`
		}
	}
	require.NoError(t, json.Unmarshal(data, &payments))
	require.Len(t, payments.Selected, 1)
	require.Equal(t, bank, payments.Selected[0].ID)
	require.Equal(t, "pending", payments.Selected[0].Status)
	require.Equal(t, 12500.0, payments.Selected[0].Net)
	require.Len(t, payments.Items, 1)
	require.Equal(t, order.ID, payments.Items[0].ID)
	require.Equal(t, "unissued", payments.Items[0].Status)
	_, err = integrationDB.ExecContext(ctx, "UPDATE payment_orders SET pay_amount=12501 WHERE id=$1", bank)
	require.NoError(t, err)
	require.ErrorIs(t, billing.IssueEnterpriseInvoice(ctx, admin.ID, id, tag), service.ErrInvoiceChanged)
	_, err = integrationDB.ExecContext(ctx, "UPDATE payment_orders SET pay_amount=12500 WHERE id=$1", bank)
	require.NoError(t, err)
	require.ErrorIs(t, billing.IssueEnterpriseInvoice(ctx, 0, history[0].ID, ""), service.ErrInvoiceInput)
	require.NoError(t, billing.IssueEnterpriseInvoice(ctx, 1, history[0].ID, " "+tag+" "))
	require.ErrorIs(t, billing.IssueEnterpriseInvoice(ctx, 1, history[0].ID, tag+"-again"), service.ErrInvoiceChanged)
	data, err = billing.FinancePayments(ctx, admin.ID, query)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(data, &payments))
	require.Equal(t, "issued", payments.Selected[0].Status)
	require.Equal(t, tag, payments.Selected[0].Number)
	require.Equal(t, "unissued", payments.Items[0].Status)
	summary, err = ticketRepo.Summary(ctx, ticket.Actor{ID: admin.ID, Admin: true})
	require.NoError(t, err)
	require.Equal(t, before.Finance, summary.Finance)
	require.Equal(t, before.Managed, summary.Managed)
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
	_, err = billing.RegisterEnterpriseBankReceipt(ctx, admin.ID, otherReceipt)
	require.ErrorIs(t, err, service.ErrEnterpriseForbidden)
	_, err = repo.OpenEnterprise(ctx, owner.UserID, "New name", "fixture-password", "")
	require.NoError(t, err)
	got, count, err := billing.EnterpriseInvoices(ctx, owner, false, 1, 10)
	require.NoError(t, err)
	require.Equal(t, total, count)
	require.Equal(t, history[0].ID, got[0].ID)
	require.Equal(t, "issued", got[0].Status)
	require.Equal(t, tag, got[0].Number)
	require.Equal(t, details, got[0].EnterpriseInvoiceDetails)
	hidden, count, err = billing.EnterpriseInvoices(ctx, service.EnterpriseIdentity{UserID: owner.UserID, CompanyID: owner.CompanyID + 1, Role: service.EnterpriseAdmin}, false, 1, 10)
	require.NoError(t, err)
	require.Empty(t, hidden)
	require.Zero(t, count)
	data, err = repo.EnterpriseFinance(ctx, owner, service.EnterpriseReportFilter{Start: now.Add(-time.Hour), Cutoff: time.Now().Add(time.Hour), Page: 1, Size: 20})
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
		SetAmount(100).SetRefundAmount(99.99).Save(ctx)
	require.NoError(t, err)
	preview, err = billing.EnterpriseInvoiceSources(ctx, owner)
	require.NoError(t, err)
	require.Empty(t, preview.Items)
	_, err = billing.SubmitEnterpriseInvoice(ctx, owner, input)
	require.ErrorIs(t, err, service.ErrInvoiceChanged)
	balance(9980)

	// Another registration can legitimately have the same company and amounts.
	receipt.RequestID = tag + "-second"
	receipt.InvoiceStatus = "issued"
	receipt.Number = tag + "-direct"
	receipt.Revision = profile.Revision
	another, err := billing.RegisterEnterpriseBankReceipt(ctx, admin.ID, receipt)
	require.NoError(t, err)
	require.NotEqual(t, bank, another.ID)
	require.Equal(t, "issued", another.InvoiceStatus)
	require.Equal(t, receipt.Number, another.Number)
	mismatch := receipt
	mismatch.Number = tag + "-other"
	again, err := billing.RegisterEnterpriseBankReceipt(ctx, admin.ID, mismatch)
	require.NoError(t, err)
	require.Equal(t, receipt.Number, again.Number)
	require.NotEmpty(t, again.Warning)
	balance(19980)
	t.Run("duplicate_invoice_does_not_reverse_credit", func(t *testing.T) {
		duplicate := receipt
		duplicate.RequestID = tag + "-another"
		duplicate.Credit = decimal.NewFromInt(80)
		duplicate.Paid = decimal.NewFromInt(100)
		saved, err := billing.RegisterEnterpriseBankReceipt(ctx, admin.ID, duplicate)
		require.NoError(t, err)
		require.NotEmpty(t, saved.Warning)
		require.Equal(t, "unissued", saved.InvoiceStatus)
		balance(20060)
		duplicate.Number = tag + "-new"
		again, err := billing.RegisterEnterpriseBankReceipt(ctx, admin.ID, duplicate)
		require.NoError(t, err)
		require.Equal(t, saved.ID, again.ID)
		require.Equal(t, "unissued", again.InvoiceStatus)
		balance(20060)
		_, err = integrationDB.ExecContext(ctx, "UPDATE payment_orders SET status='FAILED' WHERE id=$1", saved.ID)
		require.NoError(t, err)
		_, err = repo.RestorePersonal(ctx, owner.UserID)
		require.ErrorIs(t, err, service.ErrEnterprisePendingBank)
		_, err = integrationDB.ExecContext(ctx, "UPDATE payment_orders SET status='REFUNDED' WHERE id=$1", saved.ID)
		require.NoError(t, err)
	})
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
		balance(20060)
	})
	t.Run("main_site_combines_only_the_selected_company_orders", func(t *testing.T) {
		var ids []int64
		for i := 0; i < 3; i++ {
			ref := fmt.Sprintf("%s-group-%d", tag, i)
			o, err := client.PaymentOrder.Create().SetUserID(account.ID).SetUserEmail(account.Email).SetUserName("test").
				SetOrderType(payment.OrderTypeBalance).SetPaymentType(payment.TypeAlipay).SetPaymentTradeNo("").SetStatus(service.OrderStatusCompleted).
				SetAmount(100).SetPayAmount(100).SetPaidAt(time.Now()).SetExpiresAt(now).
				SetOutTradeNo(ref).SetRechargeCode("PAY-" + ref).SetClientIP("").SetSrcHost("").Save(ctx)
			require.NoError(t, err)
			ids = append(ids, o.ID)
		}
		request := service.EnterpriseInvoiceRequest{ProfileID: profile.ID, Revision: profile.Revision, Source: "order", IDs: ids[:2], Amount: decimal.NewFromInt(200),
			FeePercent: decimal.NewFromInt(6), Fee: decimal.NewFromInt(12)}
		_, err = billing.SubmitFinanceInvoice(ctx, admin.ID, account.ID, request, "", tag)
		require.ErrorIs(t, err, service.ErrInvoiceDuplicate)
		balance(20060)
		id, err := billing.SubmitFinanceInvoice(ctx, admin.ID, account.ID, request, "issued", "")
		require.NoError(t, err)
		balance(20048)
		_, err = billing.SubmitFinanceInvoice(ctx, admin.ID, account.ID, request, "issued", "")
		require.ErrorIs(t, err, service.ErrInvoiceChanged)
		require.ErrorIs(t, billing.IssueEnterpriseInvoice(ctx, admin.ID, id, tag+"-group"), service.ErrInvoiceChanged)
		summary, err := ticketRepo.Summary(ctx, ticket.Actor{ID: admin.ID, Admin: true})
		require.NoError(t, err)
		require.Equal(t, before.Finance, summary.Finance)
		query := service.FinancePaymentQuery{CompanyID: account.ID, InvoiceID: id, Page: 1, Size: 1, Status: "unissued", SelectAll: "order"}
		data, err := billing.FinancePayments(ctx, admin.ID, query)
		require.NoError(t, err)
		var list struct {
			Selected, Items, Matches []struct {
				ID     int64
				Number string
				Status string `json:"invoice_status"`
			}
		}
		require.NoError(t, json.Unmarshal(data, &list))
		require.Len(t, list.Selected, 2)
		for i, row := range list.Selected {
			require.Equal(t, ids[i], row.ID)
			require.Empty(t, row.Number)
			require.Equal(t, "issued", row.Status)
		}
		require.Len(t, list.Items, 1)
		require.Equal(t, ids[2], list.Items[0].ID)
		require.Equal(t, "unissued", list.Items[0].Status)
		require.Len(t, list.Matches, 1)
		require.Equal(t, ids[2], list.Matches[0].ID)
		balance(20048)
	})
	t.Run("issued_without_number", func(t *testing.T) {
		check := func(orderID int64) {
			t.Helper()
			var status string
			var empty, reviewed bool
			err := integrationDB.QueryRowContext(ctx, `SELECT i.status, i.invoice_number IS NULL,
 i.reviewer_id=$1 AND i.reviewed_at IS NOT NULL FROM enterprise_invoices i
 JOIN payment_orders o ON o.invoice_id=i.id WHERE o.id=$2`, admin.ID, orderID).Scan(&status, &empty, &reviewed)
			require.NoError(t, err)
			require.Equal(t, "issued", status)
			require.True(t, empty)
			require.True(t, reviewed)
		}
		transfer := receipt
		transfer.RequestID = tag + "-without-number"
		transfer.Number = ""
		transfer.Credit = decimal.NewFromInt(80)
		transfer.Paid = decimal.NewFromInt(100)
		saved, err := billing.RegisterEnterpriseBankReceipt(ctx, admin.ID, transfer)
		require.NoError(t, err)
		require.Equal(t, "issued", saved.InvoiceStatus)
		require.Empty(t, saved.Warning)
		check(saved.ID)
		replay, err := billing.RegisterEnterpriseBankReceipt(ctx, admin.ID, transfer)
		require.NoError(t, err)
		require.Equal(t, saved, replay)
		balance(20128)

		transfer.RequestID = tag + "-pending"
		transfer.InvoiceStatus = "pending"
		saved, err = billing.RegisterEnterpriseBankReceipt(ctx, admin.ID, transfer)
		require.NoError(t, err)
		require.Equal(t, "pending", saved.InvoiceStatus)
		var pendingID int64
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT invoice_id FROM payment_orders WHERE id=$1", saved.ID).Scan(&pendingID))
		require.NoError(t, billing.IssueEnterpriseInvoice(ctx, admin.ID, pendingID, "  "))
		check(saved.ID)
		require.ErrorIs(t, billing.IssueEnterpriseInvoice(ctx, admin.ID, pendingID, ""), service.ErrInvoiceChanged)
		summary, err := ticketRepo.Summary(ctx, ticket.Actor{ID: admin.ID, Admin: true})
		require.NoError(t, err)
		require.Equal(t, before.Finance, summary.Finance)
		balance(20208)
	})

	newRequest := func(t *testing.T, name string, amounts []float64, fee float64) (int64, []int64) {
		t.Helper()
		ids := make([]int64, 0, len(amounts))
		total := decimal.Zero
		for i, paid := range amounts {
			ref := fmt.Sprintf("%s-%s-%d", tag, name, i)
			o, err := client.PaymentOrder.Create().SetUserID(account.ID).SetUserEmail(account.Email).SetUserName("test").
				SetOrderType(payment.OrderTypeBalance).SetPaymentType(payment.TypeAlipay).SetPaymentTradeNo("").SetStatus(service.OrderStatusCompleted).
				SetAmount(paid).SetPayAmount(paid).SetPaidAt(time.Now()).SetCompletedAt(time.Now()).SetExpiresAt(now).
				SetOutTradeNo(ref).SetRechargeCode("PAY-" + ref).SetClientIP("").SetSrcHost("").Save(ctx)
			require.NoError(t, err)
			ids = append(ids, o.ID)
			total = total.Add(decimal.NewFromFloat(paid))
		}
		id, err := billing.SubmitEnterpriseInvoice(ctx, owner, service.EnterpriseInvoiceRequest{
			ProfileID: profile.ID, Revision: profile.Revision, Source: "order", IDs: ids, Amount: total,
			FeePercent: decimal.NewFromInt(6), Fee: decimal.NewFromFloat(fee),
		})
		require.NoError(t, err)
		return id, ids
	}
	type paymentRow struct {
		ID        int64
		Number    string
		Status    string `json:"invoice_status"`
		InvoiceID int64  `json:"invoice_id"`
		Charge    *struct {
			Fee, Rate, Refunded string
			Count               int
		}
	}
	getPayments := func(t *testing.T, id int64) ([]paymentRow, []paymentRow) {
		t.Helper()
		data, err := billing.FinancePayments(ctx, admin.ID, service.FinancePaymentQuery{InvoiceID: id, Page: 1, Size: 100})
		require.NoError(t, err)
		var result struct{ Selected, Items []paymentRow }
		require.NoError(t, json.Unmarshal(data, &result))
		return result.Selected, result.Items
	}
	type undoProgress struct {
		CanUndo           bool `json:"can_undo"`
		Direct, Cancelled bool
		Status            string
		ReviewedAt        time.Time       `json:"reviewed_at"`
		Remaining         []int64         `json:"remaining_ids"`
		Refundable        decimal.Decimal `json:"refundable_fee"`
		Refunded          decimal.Decimal `json:"refunded_fee"`
		Batches           []struct{ ID int64 }
	}
	readProgress := func(t *testing.T, id int64) undoProgress {
		t.Helper()
		records, count, err := billing.InvoiceList(ctx, service.EnterpriseIdentity{UserID: admin.ID}, true, 1, 10, "all", fmt.Sprintf("申请 #%d", id))
		require.NoError(t, err)
		require.Equal(t, int64(1), count)
		var state undoProgress
		require.NoError(t, json.Unmarshal(records[0].Progress, &state))
		return state
	}
	t.Run("undo_last_batch_and_reopen", func(t *testing.T) {
		id, ids := newRequest(t, "undo", []float64{200, 500, 80, 120}, 54)
		require.NoError(t, billing.IssueEnterpriseInvoiceBatch(ctx, admin.ID, id, tag+"-one", ids[:1], ids))
		first := readProgress(t, id)
		require.True(t, first.CanUndo)
		require.Len(t, first.Batches, 1)
		one := service.InvoiceUndo{BatchID: first.Batches[0].ID, Remaining: first.Remaining}
		require.NoError(t, billing.IssueEnterpriseInvoiceBatch(ctx, admin.ID, id, tag+"-two", ids[1:2], ids[1:]))
		_, err := billing.UndoEnterpriseInvoice(ctx, admin.ID, id, one)
		require.Error(t, err)
		mid := readProgress(t, id)
		require.Len(t, mid.Batches, 2)
		require.Equal(t, "12", mid.Refundable.String())
		two := service.InvoiceUndo{BatchID: mid.Batches[1].ID, Remaining: mid.Remaining}
		_, err = billing.UndoEnterpriseInvoice(ctx, owner.UserID, id, two)
		require.Error(t, err)
		result, err := billing.UndoEnterpriseInvoice(ctx, admin.ID, id, two)
		require.NoError(t, err)
		var restored undoProgress
		require.NoError(t, json.Unmarshal(result.Progress, &restored))
		require.Equal(t, first, restored)
		require.Equal(t, restored, readProgress(t, id))
		selected, items := getPayments(t, id)
		require.Equal(t, "issued", selected[0].Status)
		require.Equal(t, "pending", selected[1].Status)
		require.Equal(t, "pending", items[2].Status)
		require.Equal(t, "42", restored.Refundable.String())
		balance(20154)
		require.NoError(t, billing.IssueEnterpriseInvoiceBatch(ctx, admin.ID, id, tag+"-two", ids[1:2], ids[1:]))
		require.NoError(t, billing.IssueEnterpriseInvoiceBatch(ctx, admin.ID, id, tag+"-three", ids[2:], ids[2:]))
		done := readProgress(t, id)
		require.Equal(t, "issued", done.Status)
		require.Len(t, done.Batches, 3)
		last := service.InvoiceUndo{BatchID: done.Batches[2].ID, Remaining: done.Remaining}
		_, err = billing.UndoEnterpriseInvoice(ctx, admin.ID, id, two)
		require.Error(t, err)
		doneResults := make(chan error, 2)
		for i := 0; i < 2; i++ {
			go func() { _, err := billing.UndoEnterpriseInvoice(ctx, admin.ID, id, last); doneResults <- err }()
		}
		a, b := <-doneResults, <-doneResults
		require.NotEqual(t, a == nil, b == nil)
		reopened := readProgress(t, id)
		require.Len(t, reopened.Batches, 2)
		require.Equal(t, ids[2:], reopened.Remaining)
		require.Equal(t, "12", reopened.Refundable.String())
		selected, _ = getPayments(t, id)
		require.Equal(t, "issued", selected[0].Status)
		require.Equal(t, "issued", selected[1].Status)
		require.Equal(t, "pending", selected[2].Status)
		require.Equal(t, "pending", selected[3].Status)
		_, err = billing.UndoEnterpriseInvoice(ctx, admin.ID, id, service.InvoiceUndo{BatchID: reopened.Batches[1].ID, Remaining: reopened.Remaining})
		require.NoError(t, err)
		summary, err := ticketRepo.Summary(ctx, ticket.Actor{ID: admin.ID, Admin: true})
		require.NoError(t, err)
		require.Equal(t, before.Finance+1, summary.Finance)
		_, err = billing.UndoEnterpriseInvoice(ctx, admin.ID, id, one)
		require.NoError(t, err)
		initial := readProgress(t, id)
		require.Equal(t, ids, initial.Remaining)
		require.Empty(t, initial.Batches)
		require.False(t, initial.CanUndo)
		require.Equal(t, "54", initial.Refundable.String())
		balance(20154)
		require.NoError(t, billing.RejectEnterpriseInvoice(ctx, admin.ID, id, "退回"))
		balance(20208)
	})
	t.Run("undo_direct_and_same_admin_completion", func(t *testing.T) {
		id, ids := newRequest(t, "undo-direct", []float64{200, 500}, 42)
		require.NoError(t, billing.RejectEnterpriseInvoice(ctx, admin.ID, id, "退回"))
		req := service.EnterpriseInvoiceRequest{ProfileID: profile.ID, Revision: profile.Revision, Source: "order", IDs: ids,
			Amount: decimal.NewFromInt(700), FeePercent: decimal.NewFromInt(6), Fee: decimal.NewFromInt(42)}
		number := tag + "-undo-direct"
		directID, err := billing.SubmitFinanceInvoice(ctx, admin.ID, account.ID, req, "issued", number)
		require.NoError(t, err)
		direct := readProgress(t, directID)
		require.True(t, direct.Direct)
		balance(20166)
		undo := service.InvoiceUndo{Direct: true, ReviewedAt: direct.ReviewedAt}
		results := make(chan error, 2)
		for i := 0; i < 2; i++ {
			go func() { _, err := billing.UndoEnterpriseInvoice(ctx, admin.ID, directID, undo); results <- err }()
		}
		a, b := <-results, <-results
		require.NotEqual(t, a == nil, b == nil)
		balance(20208)
		cancelled := readProgress(t, directID)
		require.True(t, cancelled.Cancelled)
		require.False(t, cancelled.CanUndo)
		require.Equal(t, "42", cancelled.Refunded.String())
		data, err := repo.EnterpriseFinance(ctx, owner, service.EnterpriseReportFilter{Start: now.Add(-time.Hour), Cutoff: time.Now().Add(time.Hour), Page: 1, Size: 100})
		require.NoError(t, err)
		var ledger struct {
			Items []struct {
				ID     int64
				Kind   string
				Amount float64
			}
		}
		require.NoError(t, json.Unmarshal(data, &ledger))
		movements := map[string]float64{}
		for _, row := range ledger.Items {
			if row.ID == directID && (row.Kind == "invoiceCharge" || row.Kind == "invoiceReturn") {
				movements[row.Kind] = row.Amount
			}
		}
		require.Equal(t, map[string]float64{"invoiceCharge": -42, "invoiceReturn": 42}, movements)
		_, items := getPayments(t, directID)
		for _, row := range items[:2] {
			require.Equal(t, "unissued", row.Status)
			require.Zero(t, row.InvoiceID)
		}
		pendingID, err := billing.SubmitFinanceInvoice(ctx, admin.ID, account.ID, req, "pending", "")
		require.NoError(t, err)
		require.NoError(t, billing.IssueEnterpriseInvoice(ctx, admin.ID, pendingID, number))
		issued := readProgress(t, pendingID)
		require.False(t, issued.Direct)
		_, err = billing.UndoEnterpriseInvoice(ctx, admin.ID, pendingID, service.InvoiceUndo{ReviewedAt: issued.ReviewedAt, Direct: true})
		require.Error(t, err)
		_, err = billing.UndoEnterpriseInvoice(ctx, admin.ID, pendingID, service.InvoiceUndo{ReviewedAt: issued.ReviewedAt})
		require.NoError(t, err)
		balance(20166)
		require.Equal(t, "pending", readProgress(t, pendingID).Status)
		require.NoError(t, billing.IssueEnterpriseInvoice(ctx, admin.ID, pendingID, number))
		_, err = billing.UndoEnterpriseInvoice(ctx, admin.ID, pendingID, service.InvoiceUndo{ReviewedAt: issued.ReviewedAt})
		require.Error(t, err)
		require.Equal(t, "issued", readProgress(t, pendingID).Status)
		latest := readProgress(t, pendingID)
		_, err = billing.UndoEnterpriseInvoice(ctx, admin.ID, pendingID, service.InvoiceUndo{ReviewedAt: latest.ReviewedAt})
		require.NoError(t, err)
		require.NoError(t, billing.RejectEnterpriseInvoice(ctx, admin.ID, pendingID, "退回"))
		balance(20208)
	})
	t.Run("split_review_and_refund_only_remaining", func(t *testing.T) {
		id, ids := newRequest(t, "split", []float64{200, 500, 80, 120}, 54)
		balance(20154)
		issue := func(number string, chosen []int64) error {
			return billing.IssueEnterpriseInvoiceBatch(ctx, admin.ID, id, number, chosen, ids)
		}
		require.ErrorIs(t, issue("", []int64{ids[0], ids[0]}), service.ErrInvoiceChanged)
		require.ErrorIs(t, issue("", []int64{ids[0], order.ID}), service.ErrInvoiceChanged)
		require.ErrorIs(t, issue(tag, ids[:2]), service.ErrInvoiceDuplicate)
		results := make(chan error, 2)
		for i := 0; i < 2; i++ {
			go func() { results <- issue(tag+"-split", ids[:2]) }()
		}
		first, second := <-results, <-results
		if first != nil {
			first, second = second, first
		}
		require.NoError(t, first)
		require.ErrorIs(t, second, service.ErrInvoiceChanged)
		require.ErrorIs(t, billing.IssueEnterpriseInvoice(ctx, admin.ID, id, ""), service.ErrInvoiceChanged)
		require.ErrorIs(t, billing.RejectEnterpriseInvoiceRemainder(ctx, admin.ID, id, "stale", ids), service.ErrInvoiceChanged)
		balance(20154)
		summary, err := ticketRepo.Summary(ctx, ticket.Actor{ID: admin.ID, Admin: true})
		require.NoError(t, err)
		require.Equal(t, before.Finance+1, summary.Finance)
		require.Equal(t, id, summary.LatestInvoice)
		hist, n, err := billing.InvoiceList(ctx, owner, false, 1, 10, "pending", tag+"-split")
		require.NoError(t, err)
		require.Equal(t, int64(1), n)
		require.Equal(t, ids, hist[0].IDs)
		require.Equal(t, "54", hist[0].Fee.String())
		var progress struct {
			Remaining []int64         `json:"remaining_ids"`
			Issued    decimal.Decimal `json:"issued_amount"`
			Refund    decimal.Decimal `json:"refundable_fee"`
			Batches   []struct {
				IDs    []int64
				Number string
			}
		}
		require.NoError(t, json.Unmarshal(hist[0].Progress, &progress))
		require.Equal(t, ids[2:], progress.Remaining)
		require.Equal(t, "700", progress.Issued.String())
		require.Equal(t, "12", progress.Refund.String())
		require.Len(t, progress.Batches, 1)
		require.Equal(t, ids[:2], progress.Batches[0].IDs)
		require.Equal(t, tag+"-split", progress.Batches[0].Number)
		selected, items := getPayments(t, id)
		require.Len(t, selected, 4)
		require.Equal(t, "issued", selected[0].Status)
		require.Equal(t, "pending", selected[3].Status)
		require.Equal(t, tag+"-split", selected[0].Number)
		require.Equal(t, "issued", items[3].Status)
		require.Equal(t, "pending", items[0].Status)
		require.NotNil(t, items[0].Charge)
		require.Equal(t, 4, items[0].Charge.Count)
		require.Equal(t, "54", decimal.RequireFromString(items[0].Charge.Fee).String())
		require.Equal(t, "6", decimal.RequireFromString(items[0].Charge.Rate).String())
		require.NoError(t, billing.RejectEnterpriseInvoiceRemainder(ctx, admin.ID, id, "取消", ids[2:]))
		afterReject := readProgress(t, id)
		require.False(t, afterReject.CanUndo)
		_, err = billing.UndoEnterpriseInvoice(ctx, admin.ID, id, service.InvoiceUndo{BatchID: afterReject.Batches[0].ID, Remaining: afterReject.Remaining})
		require.Error(t, err)
		require.ErrorIs(t, billing.RejectEnterpriseInvoiceRemainder(ctx, admin.ID, id, "重复", ids[2:]), service.ErrInvoiceChanged)
		balance(20166)
		summary, err = ticketRepo.Summary(ctx, ticket.Actor{ID: admin.ID, Admin: true})
		require.NoError(t, err)
		require.Equal(t, before.Finance, summary.Finance)
		data, err := repo.EnterpriseFinance(ctx, owner, service.EnterpriseReportFilter{Start: now.Add(-time.Hour), Cutoff: time.Now().Add(time.Hour), Page: 1, Size: 100})
		require.NoError(t, err)
		var ledger struct {
			InvoiceFees float64 `json:"invoice_fees"`
			Items       []struct {
				ID     int64
				Kind   string
				Amount float64
			}
		}
		require.NoError(t, json.Unmarshal(data, &ledger))
		var changes []float64
		var netFees float64
		for _, row := range ledger.Items {
			if row.Kind == "invoiceCharge" || row.Kind == "invoiceReturn" {
				netFees -= row.Amount
				if row.ID == id {
					changes = append(changes, row.Amount)
				}
			}
		}
		require.InDelta(t, netFees, ledger.InvoiceFees, 1e-8)
		require.ElementsMatch(t, []float64{-54, 12}, changes)
		request := service.EnterpriseInvoiceRequest{ProfileID: profile.ID, Revision: profile.Revision, Source: "order", IDs: ids[2:],
			Amount: decimal.NewFromInt(200), FeePercent: decimal.NewFromInt(6), Fee: decimal.NewFromInt(12)}
		newID, err := billing.SubmitFinanceInvoice(ctx, admin.ID, account.ID, request, "issued", "")
		require.NoError(t, err)
		selected, items = getPayments(t, id)
		require.Equal(t, id, selected[2].InvoiceID)
		require.Equal(t, "rejected", selected[2].Status)
		require.Equal(t, newID, items[0].InvoiceID)
		require.Equal(t, "issued", items[0].Status)
		require.Equal(t, id, items[3].InvoiceID)
		require.Nil(t, selected[2].Charge)
		require.Equal(t, "12", decimal.RequireFromString(items[3].Charge.Refunded).String())
		require.Equal(t, "12", decimal.RequireFromString(items[0].Charge.Fee).String())
		// The old and the new request share an order. Search by order across
		// states, but by request number only when explicitly requested.
		for search, expected := range map[string][]int64{
			fmt.Sprintf("#%d", ids[2]): {newID, id},
			fmt.Sprintf("申请 #%d", id):  {id},
			tag + "-split":             {id},
		} {
			results, count, err := billing.InvoiceList(ctx, service.EnterpriseIdentity{UserID: admin.ID}, true, 1, 10, "all", search)
			require.NoError(t, err)
			require.Equal(t, int64(len(expected)), count)
			for pos, item := range results {
				require.Equal(t, expected[pos], item.ID)
				require.Equal(t, "issued", item.Status)
			}
		}
		balance(20154)
	})
	t.Run("last_batch_and_rounding", func(t *testing.T) {
		id, ids := newRequest(t, "finish", []float64{80, 120}, 12)
		require.NoError(t, billing.IssueEnterpriseInvoiceBatch(ctx, admin.ID, id, "", ids[:1], ids))
		require.ErrorIs(t, billing.IssueEnterpriseInvoiceBatch(ctx, admin.ID, id, tag+"-split", ids[1:], ids[1:]), service.ErrInvoiceDuplicate)
		require.NoError(t, billing.IssueEnterpriseInvoiceBatch(ctx, admin.ID, id, tag+"-finish", ids[1:], ids[1:]))
		selected, _ := getPayments(t, id)
		require.Len(t, selected, 2)
		require.Equal(t, "issued", selected[0].Status)
		require.Empty(t, selected[0].Number)
		require.Equal(t, tag+"-finish", selected[1].Number)
		balance(20142)
		id, ids = newRequest(t, "cents", []float64{0.01, 0.01}, 0.01)
		require.NoError(t, billing.IssueEnterpriseInvoiceBatch(ctx, admin.ID, id, "", ids[:1], ids))
		require.NoError(t, billing.RejectEnterpriseInvoiceRemainder(ctx, admin.ID, id, "取消", ids[1:]))
		balance(20141.99)
	})
	t.Run("refund_at_wallet_precision", func(t *testing.T) {
		settings := NewSettingRepository(client)
		key := service.SettingBalanceRechargeMult
		original, settingErr := settings.GetValue(ctx, key)
		if settingErr != nil {
			require.ErrorIs(t, settingErr, service.ErrSettingNotFound)
		}
		t.Cleanup(func() {
			if settingErr == nil {
				require.NoError(t, settings.Set(ctx, key, original))
			} else {
				require.NoError(t, settings.Delete(ctx, key))
			}
		})
		require.NoError(t, settings.Set(ctx, key, "1.200001"))
		id, ids := newRequest(t, "precision", []float64{155583.69, 4416.32}, 11520.02160001)
		require.NoError(t, billing.IssueEnterpriseInvoiceBatch(ctx, admin.ID, id, "", ids[:1], ids))
		history, _, err := billing.InvoiceList(ctx, owner, false, 1, 10, "pending", fmt.Sprint(id))
		require.NoError(t, err)
		require.Len(t, history, 1)
		var progress struct {
			Refund decimal.Decimal `json:"refundable_fee"`
		}
		require.NoError(t, json.Unmarshal(history[0].Progress, &progress))
		require.Equal(t, "317.97561632", progress.Refund.String())
		require.NoError(t, billing.RejectEnterpriseInvoiceRemainder(ctx, admin.ID, id, "取消", ids[1:]))
		var refund decimal.Decimal
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT refunded_fee FROM enterprise_invoices WHERE id=$1", id).Scan(&refund))
		require.Equal(t, progress.Refund.String(), refund.String())
		balance(8939.94401631)
	})
	t.Run("undo_direct_bank_preserves_credit", func(t *testing.T) {
		input := receipt
		input.RequestID = tag + "-undo-bank"
		input.InvoiceStatus = "issued"
		input.Number = ""
		input.Credit = decimal.NewFromInt(80)
		input.Paid = decimal.NewFromInt(100)
		bank, err := billing.RegisterEnterpriseBankReceipt(ctx, admin.ID, input)
		require.NoError(t, err)
		require.Equal(t, "issued", bank.InvoiceStatus)
		var id int64
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT invoice_id FROM payment_orders WHERE id=$1", bank.ID).Scan(&id))
		state := readProgress(t, id)
		require.True(t, state.Direct)
		_, err = billing.UndoEnterpriseInvoice(ctx, admin.ID, id, service.InvoiceUndo{ReviewedAt: state.ReviewedAt, Direct: true})
		require.NoError(t, err)
		replay, err := billing.RegisterEnterpriseBankReceipt(ctx, admin.ID, input)
		require.NoError(t, err)
		require.Equal(t, bank.ID, replay.ID)
		require.Equal(t, "unissued", replay.InvoiceStatus)
		balance(9019.94401631)
	})

}
