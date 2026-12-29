//go:build integration && !red_old

package repository

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/user"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestAdminInviterChangesCurrentRelationshipWithoutMovingRebate(t *testing.T) {
	tx := testEntTx(t)
	ctx := dbent.NewTxContext(context.Background(), tx)
	client := tx.Client()
	repo := NewAffiliateRepository(client, integrationDB)
	invitee := newInviterFixture(t, client, "invitee")
	oldInviter := newInviterFixture(t, client, "original")
	newInviter := newInviterFixture(t, client, "replacement")

	initial, err := repo.GetUserInviter(ctx, invitee.ID)
	require.NoError(t, err)
	require.Nil(t, initial)
	bound, err := repo.SetUserInviter(ctx, invitee.ID, 0, oldInviter.ID)
	require.NoError(t, err)
	require.True(t, bound.Changed)
	require.Equal(t, oldInviter.ID, bound.Inviter.ID)

	applied, err := repo.AccrueQuota(ctx, oldInviter.ID, invitee.ID, 3.5, 24, nil)
	require.NoError(t, err)
	require.True(t, applied)
	replaced, err := repo.SetUserInviter(ctx, invitee.ID, oldInviter.ID, newInviter.ID)
	require.NoError(t, err)
	require.True(t, replaced.Changed)
	require.Equal(t, oldInviter.ID, replaced.PreviousID)

	same, err := repo.SetUserInviter(ctx, invitee.ID, oldInviter.ID, newInviter.ID)
	require.NoError(t, err)
	require.False(t, same.Changed)
	_, err = repo.SetUserInviter(ctx, invitee.ID, oldInviter.ID, 0)
	require.ErrorIs(t, err, service.ErrInviterChanged)
	require.Equal(t, 0, querySingleInt(t, ctx, client, "SELECT aff_count FROM user_affiliates WHERE user_id = $1", oldInviter.ID))
	require.Equal(t, 1, querySingleInt(t, ctx, client, "SELECT aff_count FROM user_affiliates WHERE user_id = $1", newInviter.ID))

	current, err := repo.GetUserInviter(ctx, invitee.ID)
	require.NoError(t, err)
	require.Equal(t, newInviter.ID, current.ID)
	newProfile, err := repo.EnsureUserAffiliate(ctx, newInviter.ID)
	require.NoError(t, err)
	for _, lookup := range []service.InviterLookup{
		{ID: newInviter.ID}, {Email: newInviter.Email}, {Code: newProfile.AffCode},
	} {
		found, err := repo.LookupInviter(ctx, lookup)
		require.NoError(t, err)
		require.Equal(t, newInviter.ID, found.ID)
	}
	_, err = client.User.UpdateOneID(oldInviter.ID).SetDeletedAt(time.Now()).Save(ctx)
	require.NoError(t, err)
	archived, err := repo.LookupInviter(ctx, service.InviterLookup{Email: oldInviter.Email})
	require.NoError(t, err)
	require.Nil(t, archived)
	_, err = repo.SetUserInviter(ctx, invitee.ID, 0, oldInviter.ID)
	require.ErrorIs(t, err, service.ErrInviterChanged)
	_, err = repo.SetUserInviter(ctx, invitee.ID, newInviter.ID, oldInviter.ID)
	require.ErrorIs(t, err, service.ErrInviterUnavailable)
	_, err = client.User.UpdateOneID(newInviter.ID).SetStatus(service.StatusDisabled).Save(ctx)
	require.NoError(t, err)
	alreadySet, err := repo.SetUserInviter(ctx, invitee.ID, oldInviter.ID, newInviter.ID)
	require.NoError(t, err)
	require.False(t, alreadySet.Changed)
	require.Equal(t, &service.InviterAccount{ID: newInviter.ID}, alreadySet.Inviter)
	require.InDelta(t, 3.5, querySingleFloat(t, ctx, client,
		"SELECT amount::double precision FROM user_affiliate_ledger WHERE user_id = $1 AND source_user_id = $2 AND frozen_until IS NOT NULL",
		oldInviter.ID, invitee.ID), 1e-9)

	unlinked, err := repo.SetUserInviter(ctx, invitee.ID, newInviter.ID, 0)
	require.NoError(t, err)
	require.True(t, unlinked.Changed)
	require.Nil(t, unlinked.Inviter)
	require.Equal(t, 0, querySingleInt(t, ctx, client, "SELECT aff_count FROM user_affiliates WHERE user_id = $1", newInviter.ID))
}

func TestAdminInviterRejectsEnterpriseParticipants(t *testing.T) {
	tx := testEntTx(t)
	ctx := dbent.NewTxContext(context.Background(), tx)
	client := tx.Client()
	repo := NewAffiliateRepository(client, integrationDB)
	owner := newInviterFixture(t, client, "owner")
	employee := newInviterFixture(t, client, "employee")
	personal := newInviterFixture(t, client, "personal")
	_, err := repo.SetUserInviter(ctx, personal.ID, 0, owner.ID)
	require.NoError(t, err)
	_, err = client.ExecContext(ctx, "INSERT INTO enterprises(owner_id,name) VALUES ($1,'公司')", owner.ID)
	require.NoError(t, err)
	_, err = client.ExecContext(ctx, `UPDATE users SET enterprise_id=$1,
		enterprise_role=CASE WHEN id=$1 THEN 'owner' ELSE 'member' END WHERE id IN ($1,$2)`, owner.ID, employee.ID)
	require.NoError(t, err)
	for _, id := range []int64{owner.ID, employee.ID} {
		_, err := repo.SetUserInviter(ctx, id, 0, personal.ID)
		require.ErrorIs(t, err, service.ErrInviterRequiresUserRole)
		found, err := repo.LookupInviter(ctx, service.InviterLookup{ID: id})
		require.NoError(t, err)
		require.Nil(t, found)
	}
	_, err = repo.SetUserInviter(ctx, personal.ID, owner.ID, employee.ID)
	require.ErrorIs(t, err, service.ErrInviterUnavailable)
	bound, err := repo.BindInviter(ctx, employee.ID, personal.ID)
	require.NoError(t, err)
	require.False(t, bound)
	bound, err = repo.BindInviter(ctx, employee.ID, owner.ID)
	require.NoError(t, err)
	require.False(t, bound)
	applied, err := repo.AccrueQuota(ctx, owner.ID, personal.ID, 5, 0, nil)
	require.NoError(t, err)
	require.False(t, applied)
	profile, err := repo.EnsureUserAffiliate(ctx, owner.ID)
	require.NoError(t, err)
	require.Equal(t, 1, profile.AffCount)
	require.Zero(t, profile.AffQuota)
	byCode, err := repo.GetAffiliateByCode(ctx, profile.AffCode)
	require.NoError(t, err)
	require.True(t, byCode.Enterprise)
	employeeProfile, err := repo.EnsureUserAffiliate(ctx, employee.ID)
	require.NoError(t, err)
	require.Nil(t, employeeProfile.InviterID)
}

func TestAdminInviterCountFailureRollsBackRelationship(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	repo := NewAffiliateRepository(client, integrationDB)
	invitee := newInviterFixture(t, client, "rollback-invitee")
	inviter := newInviterFixture(t, client, "rollback-inviter")
	t.Cleanup(func() {
		_, err := client.ExecContext(ctx, "DELETE FROM users WHERE id IN ($1, $2)", invitee.ID, inviter.ID)
		require.NoError(t, err)
	})

	_, err := repo.EnsureUserAffiliate(ctx, inviter.ID)
	require.NoError(t, err)
	_, err = client.ExecContext(ctx, "UPDATE user_affiliates SET aff_count = 2147483647 WHERE user_id = $1", inviter.ID)
	require.NoError(t, err)

	_, err = repo.SetUserInviter(ctx, invitee.ID, 0, inviter.ID)
	require.ErrorIs(t, err, service.ErrInviterChangeRolledBack)
	current, err := repo.GetUserInviter(ctx, invitee.ID)
	require.NoError(t, err)
	require.Nil(t, current)
	require.Equal(t, 0, querySingleInt(t, ctx, client, "SELECT COUNT(*) FROM user_affiliates WHERE user_id = $1", invitee.ID))

	// The same failure inside the admin account creation must roll back the user and binding.
	admin := newInviterAdminService(client, integrationDB)
	email := fmt.Sprintf("inviter-new-%d@example.invalid", time.Now().UnixNano())
	_, err = admin.CreateUser(ctx, &service.CreateUserInput{Email: email, Password: "test-password", InviterID: inviter.ID})
	require.ErrorIs(t, err, service.ErrInviterChangeRolledBack)
	exists, err := client.User.Query().Where(user.EmailEQ(email)).Exist(ctx)
	require.NoError(t, err)
	require.False(t, exists)

	_, err = client.ExecContext(ctx, "UPDATE user_affiliates SET aff_count = 0 WHERE user_id = $1", inviter.ID)
	require.NoError(t, err)
	created, err := admin.CreateUser(ctx, &service.CreateUserInput{Email: email, Password: "test-password", InviterID: inviter.ID})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := client.ExecContext(ctx, "DELETE FROM users WHERE id = $1", created.ID)
		require.NoError(t, err)
	})
	confirmed, err := repo.GetUserInviter(ctx, created.ID)
	require.NoError(t, err)
	require.Equal(t, inviter.ID, confirmed.ID)
	require.Equal(t, 1, querySingleInt(t, ctx, client, "SELECT aff_count FROM user_affiliates WHERE user_id = $1", inviter.ID))
}

func TestAdminInviterCommitAcknowledgmentLossPreservesSavedData(t *testing.T) {
	ctx := context.Background()
	ordinaryClient := testEntClient(t)
	first := newInviterFixture(t, ordinaryClient, "commit-first")
	second := newInviterFixture(t, ordinaryClient, "commit-second")
	email := fmt.Sprintf("inviter-commit-%d@example.invalid", time.Now().UnixNano())
	t.Cleanup(func() {
		_, err := ordinaryClient.ExecContext(ctx, "DELETE FROM users WHERE email = $1 OR id IN ($2, $3)", email, first.ID, second.ID)
		require.NoError(t, err)
	})

	possiblyCommitted, err := pq.NewConnector(integrationDSN)
	require.NoError(t, err)
	ackDB := sql.OpenDB(videoRelayCommitConnector{Connector: possiblyCommitted, commit: func(_ context.Context, tx driver.Tx) error {
		if err := tx.Commit(); err != nil {
			return err
		}
		return driver.ErrBadConn
	}})
	t.Cleanup(func() { require.NoError(t, ackDB.Close()) })
	ackClient := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, ackDB)))
	admin := newInviterAdminService(ackClient, ackDB)

	_, err = admin.CreateUser(ctx, &service.CreateUserInput{
		Email: email, Password: strings.Repeat("界", 25), InviterID: first.ID,
	})
	require.ErrorIs(t, err, service.ErrInvitedUserPasswordTooLong)
	exists, err := ordinaryClient.User.Query().Where(user.EmailEQ(email)).Exist(ctx)
	require.NoError(t, err)
	require.False(t, exists)

	_, err = admin.CreateUser(ctx, &service.CreateUserInput{Email: email, Password: "test-password", InviterID: first.ID})
	require.ErrorIs(t, err, service.ErrInviterNotConfirmed)
	invitee, err := ordinaryClient.User.Query().Where(user.EmailEQ(email)).Only(ctx)
	require.NoError(t, err)
	repo := NewAffiliateRepository(ordinaryClient, integrationDB)
	bound, err := repo.GetUserInviter(ctx, invitee.ID)
	require.NoError(t, err)
	require.Equal(t, first.ID, bound.ID)

	_, err = admin.SetUserInviter(ctx, invitee.ID, first.ID, second.ID)
	require.ErrorIs(t, err, service.ErrInviterNotConfirmed)
	bound, err = repo.GetUserInviter(ctx, invitee.ID)
	require.NoError(t, err)
	require.Equal(t, second.ID, bound.ID)
	require.Equal(t, 0, querySingleInt(t, ctx, ordinaryClient, "SELECT aff_count FROM user_affiliates WHERE user_id = $1", first.ID))
	require.Equal(t, 1, querySingleInt(t, ctx, ordinaryClient, "SELECT aff_count FROM user_affiliates WHERE user_id = $1", second.ID))
}

func newInviterAdminService(client *dbent.Client, db *sql.DB) service.AdminService {
	return service.NewAdminService(
		nil, NewUserRepository(client, db), nil, nil, nil, nil, nil, nil, nil, nil, nil,
		nil, nil, client, nil, nil, nil, nil, nil, service.NewAffiliateService(NewAffiliateRepository(client, db), nil, nil, nil),
		nil, nil, nil, nil, nil,
	)
}

func TestAdminInviterConcurrentChangesKeepCountsAndAllowTransfer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client := testEntClient(t)
	repo := NewAffiliateRepository(client, integrationDB)
	invitee := newInviterFixture(t, client, "race-invitee")
	oldInviter := newInviterFixture(t, client, "race-original")
	first := newInviterFixture(t, client, "race-first")
	second := newInviterFixture(t, client, "race-second")
	t.Cleanup(func() {
		_, err := client.ExecContext(context.Background(), "DELETE FROM users WHERE id IN ($1, $2, $3, $4)",
			invitee.ID, oldInviter.ID, first.ID, second.ID)
		require.NoError(t, err)
	})
	_, err := repo.SetUserInviter(ctx, invitee.ID, 0, oldInviter.ID)
	require.NoError(t, err)
	_, err = repo.EnsureUserAffiliate(ctx, first.ID)
	require.NoError(t, err)
	_, err = repo.EnsureUserAffiliate(ctx, second.ID)
	require.NoError(t, err)
	_, err = repo.AccrueQuota(ctx, first.ID, invitee.ID, 7.5, 0, nil)
	require.NoError(t, err)

	// Hold the invitee row until both setters have read the old relationship and reached their updates.
	lockTx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = lockTx.Rollback() }()
	_, err = lockTx.ExecContext(ctx, "SELECT user_id FROM user_affiliates WHERE user_id = $1 FOR UPDATE", invitee.ID)
	require.NoError(t, err)

	changeErrors := make(chan error, 2)
	for _, candidateID := range []int64{first.ID, second.ID} {
		go func() {
			_, err := repo.SetUserInviter(ctx, invitee.ID, oldInviter.ID, candidateID)
			changeErrors <- err
		}()
	}
	require.Eventually(t, func() bool {
		var waiting int
		err := integrationDB.QueryRowContext(ctx, `
SELECT COUNT(*) FROM pg_stat_activity
WHERE datname = current_database() AND pid <> pg_backend_pid()
  AND wait_event_type = 'Lock' AND query LIKE '%UPDATE user_affiliates%inviter_id IS NOT DISTINCT FROM%'`).Scan(&waiting)
		return err == nil && waiting == 2
	}, 10*time.Second, 10*time.Millisecond, "both setters must reach the conditional update before the row is released")

	_, _, err = repo.TransferQuotaToBalance(ctx, first.ID)
	require.NoError(t, err, "a candidate can transfer while both admin changes are in flight")
	require.NoError(t, lockTx.Commit())
	firstErr, secondErr := <-changeErrors, <-changeErrors
	require.True(t, (firstErr == nil && errors.Is(secondErr, service.ErrInviterChanged)) ||
		(secondErr == nil && errors.Is(firstErr, service.ErrInviterChanged)), "competing changes returned %v and %v", firstErr, secondErr)

	require.Equal(t, 0, querySingleInt(t, ctx, client, "SELECT aff_count FROM user_affiliates WHERE user_id = $1", oldInviter.ID))
	require.Equal(t, 1, querySingleInt(t, ctx, client,
		"SELECT COALESCE(SUM(aff_count), 0) FROM user_affiliates WHERE user_id IN ($1, $2)", first.ID, second.ID))
	require.InDelta(t, 7.5, querySingleFloat(t, ctx, client, "SELECT balance::double precision FROM users WHERE id = $1", first.ID), 1e-9)
}

func newInviterFixture(t *testing.T, client *dbent.Client, name string) *service.User {
	t.Helper()
	return mustCreateUser(t, client, &service.User{
		Email:        fmt.Sprintf("admin-inviter-%s-%d@example.invalid", name, time.Now().UnixNano()),
		PasswordHash: "hash",
		Status:       service.StatusActive,
		Role:         service.RoleUser,
		Concurrency:  1,
	})
}
