//go:build integration && !red_old

package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestRegistrationActivityConcurrentCreationAndRollback(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	repo := newUserRepositoryWithSQL(client, integrationDB)
	const address = "192.0.2.201"
	const rolledBackAddress = "192.0.2.202"
	_, err := integrationDB.ExecContext(ctx, `DELETE FROM registration_ip_activity WHERE client_ip IN ($1::inet,$2::inet)`, address, rolledBackAddress)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM registration_ip_activity WHERE client_ip IN ($1::inet,$2::inet)`, address, rolledBackAddress)
	})
	stamp := time.Now().UnixNano()
	user := func(n int) *service.User {
		return &service.User{Email: fmt.Sprintf("registration-activity-%d-%d@example.com", stamp, n), PasswordHash: "test-hash", Role: service.RoleUser, Status: service.StatusActive}
	}
	users := []*service.User{user(1), user(2)}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i, u := range users {
		addr := address
		if i == 1 {
			addr = "::ffff:" + address
		}
		wg.Add(1)
		go func(u *service.User, addr string) {
			defer wg.Done()
			results <- repo.CreateWithEmailAliasGuard(service.WithRegistrationActivity(ctx, addr, false, true), u)
		}(u, addr)
	}
	wg.Wait()
	close(results)
	success, required := 0, 0
	for e := range results {
		if e == nil {
			success++
		} else if errors.Is(e, service.ErrRegistrationVerificationRequired) {
			required++
		} else {
			require.NoError(t, e)
		}
	}
	require.Equal(t, 1, success)
	require.Equal(t, 1, required)
	for _, u := range users {
		if u.ID != 0 {
			id := u.ID
			t.Cleanup(func() { _ = repo.Delete(ctx, id) })
		}
	}
	exists, err := repo.HasRecentRegistration(ctx, address)
	require.NoError(t, err)
	require.True(t, exists)
	verified := user(3)
	require.NoError(t, repo.CreateWithEmailAliasGuard(service.WithRegistrationActivity(ctx, address, true, true), verified))
	t.Cleanup(func() { _ = repo.Delete(ctx, verified.ID) })

	// A user creation inside an outer transaction must leave no activity after rollback.
	outer, err := client.Tx(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = outer.Rollback() })
	txCtx := dbent.NewTxContext(ctx, outer)
	require.NoError(t, repo.CreateWithEmailAliasGuard(service.WithRegistrationActivity(txCtx, rolledBackAddress, false, true), user(4)))
	require.NoError(t, outer.Rollback())
	exists, err = repo.HasRecentRegistration(ctx, rolledBackAddress)
	require.NoError(t, err)
	require.False(t, exists)

	// The record expires based on the rolling timestamp, not the cleanup schedule.
	_, err = integrationDB.ExecContext(ctx, `UPDATE registration_ip_activity SET last_registered_at=clock_timestamp()-INTERVAL '25 hours' WHERE client_ip=$1::inet`, address)
	require.NoError(t, err)
	exists, err = repo.HasRecentRegistration(ctx, address)
	require.NoError(t, err)
	require.False(t, exists)
	afterExpiry := user(5)
	require.NoError(t, repo.CreateWithEmailAliasGuard(service.WithRegistrationActivity(ctx, address, false, true), afterExpiry))
	t.Cleanup(func() { _ = repo.Delete(ctx, afterExpiry.ID) })
}

func TestRegistrationActivityCleanupAndDisabled(t *testing.T) {
	ctx := context.Background()
	repo := newUserRepositoryWithSQL(testEntClient(t), integrationDB)
	const fresh, expired, disabled = "192.0.2.203", "192.0.2.204", "192.0.2.205"
	_, err := integrationDB.ExecContext(ctx, `DELETE FROM registration_ip_activity WHERE client_ip IN ($1::inet,$2::inet,$3::inet)`, fresh, expired, disabled)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM registration_ip_activity WHERE client_ip IN ($1::inet,$2::inet,$3::inet)`, fresh, expired, disabled)
	})
	_, err = integrationDB.ExecContext(ctx, `INSERT INTO registration_ip_activity(client_ip,last_registered_at) VALUES ($1::inet,clock_timestamp()),($2::inet,clock_timestamp()-INTERVAL '25 hours')`, fresh, expired)
	require.NoError(t, err)
	require.NoError(t, (&auditLogRepository{db: integrationDB}).DeleteExpiredRegistrationActivity(ctx))
	var n int
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM registration_ip_activity WHERE client_ip IN ($1::inet,$2::inet)`, fresh, expired).Scan(&n))
	require.Equal(t, 1, n)
	u := &service.User{Email: fmt.Sprintf("registration-disabled-%d@example.com", time.Now().UnixNano()), PasswordHash: "test-hash", Role: service.RoleUser, Status: service.StatusActive}
	require.NoError(t, repo.Create(service.WithRegistrationActivity(ctx, disabled, false, false), u))
	t.Cleanup(func() { _ = repo.Delete(ctx, u.ID) })
	exists, err := repo.HasRecentRegistration(ctx, disabled)
	require.NoError(t, err)
	require.False(t, exists)
}

func TestRegistrationActivityExpiredDuringRowLockWait(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	repo := newUserRepositoryWithSQL(testEntClient(t), integrationDB)
	const address = "2001:db8::201"
	_, err := integrationDB.ExecContext(ctx, `INSERT INTO registration_ip_activity(client_ip,last_registered_at)
VALUES ($1::inet, clock_timestamp()-INTERVAL '24 hours'+INTERVAL '3 seconds')
ON CONFLICT(partner_site_id,client_ip) DO UPDATE SET last_registered_at=EXCLUDED.last_registered_at`, address)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(context.Background(), `DELETE FROM registration_ip_activity WHERE client_ip=$1::inet`, address)
	})
	holder, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = holder.Rollback() }()
	var locked string
	require.NoError(t, holder.QueryRowContext(ctx, `SELECT client_ip::text FROM registration_ip_activity WHERE client_ip=$1::inet FOR UPDATE`, address).Scan(&locked))
	contender, err := testEntClient(t).Tx(ctx)
	require.NoError(t, err)
	defer func() { _ = contender.Rollback() }()
	rows, err := contender.Client().QueryContext(ctx, `SELECT last_registered_at>transaction_timestamp()-INTERVAL '24 hours' FROM registration_ip_activity WHERE client_ip=$1::inet`, address)
	require.NoError(t, err)
	require.True(t, rows.Next())
	var recentAtStart bool
	require.NoError(t, rows.Scan(&recentAtStart))
	require.NoError(t, rows.Close())
	require.True(t, recentAtStart, "the contender transaction starts within the window")
	u := &service.User{Email: fmt.Sprintf("registration-boundary-%d@example.com", time.Now().UnixNano()), PasswordHash: "test-hash", Role: service.RoleUser, Status: service.StatusActive}
	result := make(chan error, 1)
	go func() {
		result <- repo.CreateWithEmailAliasGuard(service.WithRegistrationActivity(dbent.NewTxContext(ctx, contender), address, false, true), u)
	}()
	require.Eventually(t, func() bool {
		var waiting bool
		_ = integrationDB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE wait_event_type='Lock' AND query LIKE '%INSERT INTO registration_ip_activity%')`).Scan(&waiting)
		return waiting
	}, 4*time.Second, 20*time.Millisecond, "registration must wait for the activity row lock")
	require.Eventually(t, func() bool {
		var expired bool
		_ = integrationDB.QueryRowContext(ctx, `SELECT last_registered_at<=clock_timestamp()-INTERVAL '24 hours' FROM registration_ip_activity WHERE client_ip=$1::inet`, address).Scan(&expired)
		return expired
	}, 5*time.Second, 20*time.Millisecond)
	require.NoError(t, holder.Commit())
	require.NoError(t, <-result)
	require.NoError(t, contender.Commit())
	t.Cleanup(func() { _ = repo.Delete(context.Background(), u.ID) })
	recent, err := repo.HasRecentRegistration(ctx, address)
	require.NoError(t, err)
	require.True(t, recent)
}

func TestRegistrationActivityIPv6AndCleanupWaitForUpdatedRecord(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	client := testEntClient(t)
	repo := newUserRepositoryWithSQL(client, integrationDB)
	const address, other = "2001:db8::202", "2001:db8::203"
	_, err := integrationDB.ExecContext(ctx, `DELETE FROM registration_ip_activity WHERE client_ip IN ($1::inet,$2::inet)`, address, other)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(context.Background(), `DELETE FROM registration_ip_activity WHERE client_ip IN ($1::inet,$2::inet)`, address, other)
	})
	_, err = integrationDB.ExecContext(ctx, `INSERT INTO registration_ip_activity(client_ip,last_registered_at) VALUES ($1::inet,clock_timestamp()-INTERVAL '25 hours')`, address)
	require.NoError(t, err)
	outer, err := client.Tx(ctx)
	require.NoError(t, err)
	defer func() { _ = outer.Rollback() }()
	create := func(n int) *service.User {
		return &service.User{Email: fmt.Sprintf("registration-ipv6-%d-%d@example.com", time.Now().UnixNano(), n), PasswordHash: "test-hash", Role: service.RoleUser, Status: service.StatusActive}
	}
	u := create(1)
	require.NoError(t, repo.CreateWithEmailAliasGuard(service.WithRegistrationActivity(dbent.NewTxContext(ctx, outer), address, false, true), u))
	cleanup := make(chan error, 1)
	go func() { cleanup <- (&auditLogRepository{db: integrationDB}).DeleteExpiredRegistrationActivity(ctx) }()
	require.Eventually(t, func() bool {
		var waiting bool
		_ = integrationDB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE wait_event_type='Lock' AND query LIKE '%DELETE FROM registration_ip_activity%')`).Scan(&waiting)
		return waiting
	}, 4*time.Second, 20*time.Millisecond, "cleanup must wait for the concurrently updated activity row")
	require.NoError(t, outer.Commit())
	require.NoError(t, <-cleanup)
	t.Cleanup(func() { _ = repo.Delete(context.Background(), u.ID) })
	recent, err := repo.HasRecentRegistration(ctx, address)
	require.NoError(t, err)
	require.True(t, recent, "a fresh record is not deleted by a waiting cleanup")
	independent := create(2)
	require.NoError(t, repo.CreateWithEmailAliasGuard(service.WithRegistrationActivity(ctx, other, false, true), independent))
	t.Cleanup(func() { _ = repo.Delete(context.Background(), independent.ID) })
	require.ErrorIs(t, repo.CreateWithEmailAliasGuard(service.WithRegistrationActivity(ctx, "2001:0db8:0:0:0:0:0:202", false, true), create(3)), service.ErrRegistrationVerificationRequired)

	// The cleanup cutoff is statement-stable, so the time index covers it.
	// Force an index plan only for this small fixture, not for production.
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `SET LOCAL enable_seqscan=off`)
	require.NoError(t, err)
	plans, err := tx.QueryContext(ctx, `EXPLAIN DELETE FROM registration_ip_activity WHERE last_registered_at<=statement_timestamp()-INTERVAL '24 hours'`)
	require.NoError(t, err)
	var plan strings.Builder
	for plans.Next() {
		var line string
		require.NoError(t, plans.Scan(&line))
		plan.WriteString(line)
		plan.WriteByte('\n')
	}
	require.NoError(t, plans.Err())
	require.NoError(t, plans.Close())
	require.Contains(t, plan.String(), "registration_ip_activity_last_registered_at_idx")
}

func TestRegistrationActivityActualSQLCount(t *testing.T) {
	ctx := context.Background()
	const address = "192.0.2.206"
	_, err := integrationDB.ExecContext(ctx, `DELETE FROM registration_ip_activity WHERE client_ip=$1::inet`, address)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM registration_ip_activity WHERE client_ip=$1::inet`, address)
	})
	// Use the existing integration database/driver and capture only SQL operation
	// counts, not arguments. The shared database pool is owned by the test harness.
	var sqlCount, activityCount int
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, integrationDB)), dbent.Debug(), dbent.Log(func(v ...any) {
		message := fmt.Sprint(v...)
		if strings.Contains(message, "query=") {
			sqlCount++
			if strings.Contains(message, "registration_ip_activity") {
				activityCount++
			}
		}
	}))
	repo := newUserRepositoryWithSQL(client, integrationDB)
	makeUser := func(n int) *service.User {
		return &service.User{Email: fmt.Sprintf("registration-cost-%d-%d@example.com", time.Now().UnixNano(), n), PasswordHash: "test-hash", Role: service.RoleUser, Status: service.StatusActive}
	}
	old := makeUser(1)
	require.NoError(t, repo.CreateWithEmailAliasGuard(ctx, old))
	baseline := sqlCount
	require.Zero(t, activityCount)
	t.Cleanup(func() { _ = repo.Delete(ctx, old.ID) })
	current := makeUser(2)
	sqlCount, activityCount = 0, 0
	require.NoError(t, repo.CreateWithEmailAliasGuard(service.WithRegistrationActivity(ctx, address, false, true), current))
	require.Equal(t, 1, activityCount)
	require.Equal(t, baseline+1, sqlCount, "successful registration adds exactly one SQL statement in the same transaction")
	t.Cleanup(func() { _ = repo.Delete(ctx, current.ID) })
	sqlCount, activityCount = 0, 0
	_, err = repo.GetByID(ctx, current.ID)
	require.NoError(t, err)
	require.Zero(t, activityCount, "normal account lookup never touches registration history")
	t.Logf("repository creation SQL: old=%d new=%d; daily lookup activity statements=%d", baseline, baseline+1, activityCount)
}
