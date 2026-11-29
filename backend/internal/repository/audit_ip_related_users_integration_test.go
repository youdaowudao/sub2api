//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestAuditIPRelatedUsers(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	repo := NewAuditLogRepository(integrationDB)
	now := time.Now().UTC().Truncate(time.Second)
	suffix := uuid.NewString()
	ip, canonical, other := "2001:0db8:41::5", "2001:db8:41::5", "2001:db8:41::6"
	newUser := func(prefix, status string, created time.Time) *service.User {
		t.Helper()
		u := mustCreateUser(t, client, &service.User{Email: prefix + suffix + "@example.test", Status: status, CreatedAt: created})
		t.Cleanup(func() {
			_, err := integrationDB.ExecContext(ctx, `DELETE FROM users WHERE id=$1`, u.ID)
			require.NoError(t, err)
		})
		return u
	}
	a := newUser("literal%_", "active", now.Add(-8*24*time.Hour))
	b := newUser("disabled-", "disabled", now.Add(-6*24*time.Hour))
	c := newUser("unrelated-", "active", now.Add(-5*24*time.Hour))
	deleted := newUser("deleted-", "active", now.Add(-8*24*time.Hour))
	ambiguousA := newUser("Ambiguous-", "active", now.Add(-9*24*time.Hour))
	_ = newUser("ambiguous-", "active", now.Add(-8*24*time.Hour))
	require.NoError(t, client.User.DeleteOneID(deleted.ID).Exec(ctx))
	addAudit := func(email, address, action, path string, code int, actor *int64, at time.Time) {
		t.Helper()
		body, err := json.Marshal(map[string]string{"email": email})
		require.NoError(t, err)
		var id int64
		require.NoError(t, integrationDB.QueryRowContext(ctx, `INSERT INTO audit_logs(created_at,actor_user_id,action,method,path,client_ip,request_body,status_code) VALUES($1,$2,$3,'POST',$4,$5,$6,$7) RETURNING id`, at, actor, action, path, address, string(body), code).Scan(&id))
		t.Cleanup(func() {
			_, err := integrationDB.ExecContext(ctx, `DELETE FROM audit_logs WHERE id=$1`, id)
			require.NoError(t, err)
		})
	}
	register := func(email, address string, code int, actor *int64, at time.Time) {
		addAudit(email, address, "auth.register", "/api/v1/auth/register", code, actor, at)
	}
	register(strings.ToUpper(a.Email), ip, 200, nil, a.CreatedAt.Add(time.Second))
	register(a.Email, canonical, 201, &a.ID, a.CreatedAt.Add(2*time.Second))
	register(b.Email, canonical, 200, &b.ID, b.CreatedAt.Add(time.Second))
	register(c.Email, canonical, 302, nil, now)
	register(c.Email, canonical, 200, &a.ID, now)
	register(c.Email, canonical, 200, nil, c.CreatedAt.Add(-time.Second))
	register(c.Email, other, 200, nil, now)
	addAudit(c.Email, canonical, "auth.login", "/api/v1/auth/login", 200, nil, now)
	register(deleted.Email, canonical, 200, nil, now)
	register(ambiguousA.Email, canonical, 200, nil, now)
	register("", canonical, 200, nil, now)
	registered := service.IPRelatedUsersFilter{IP: ip, CanonicalIP: canonical, Kind: "registered", Page: 1, PageSize: 1}
	got, err := repo.ListIPRelatedUsers(ctx, registered)
	require.NoError(t, err)
	require.EqualValues(t, 2, got.Total)
	require.Len(t, got.Items, 1)
	require.Equal(t, b.ID, got.Items[0].UserID)
	require.Equal(t, "disabled", got.Items[0].Status)
	require.NotNil(t, got.Items[0].CreatedAt)
	require.Nil(t, got.Items[0].UsageCount)
	registered.Page = 2
	got, err = repo.ListIPRelatedUsers(ctx, registered)
	require.NoError(t, err)
	require.Equal(t, a.ID, got.Items[0].UserID)
	registered.Page = 3
	got, err = repo.ListIPRelatedUsers(ctx, registered)
	require.NoError(t, err)
	require.EqualValues(t, 2, got.Total)
	require.Empty(t, got.Items)
	registered.IP, registered.CanonicalIP = "2001:db8:41::7", "2001:db8:41::7"
	got, err = repo.ListIPRelatedUsers(ctx, registered)
	require.NoError(t, err)
	require.Zero(t, got.Total)
	require.Empty(t, got.Items)

	account := mustCreateAccount(t, client, &service.Account{Name: "ip-related-" + suffix})
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(ctx, `DELETE FROM accounts WHERE id=$1`, account.ID)
		require.NoError(t, err)
	})
	key := func(u *service.User) int64 {
		return mustCreateApiKey(t, client, &service.APIKey{UserID: u.ID, Key: uuid.NewString()}).ID
	}
	ka, ka2, kb, kc, kd := key(a), key(a), key(b), key(c), key(deleted)
	addUsage := func(u *service.User, kid int64, address any, at time.Time) {
		t.Helper()
		_, err := integrationDB.ExecContext(ctx, `INSERT INTO usage_logs(user_id,api_key_id,account_id,model,request_id,ip_address,created_at) VALUES($1,$2,$3,'fixture',$4,$5,$6)`, u.ID, kid, account.ID, uuid.NewString(), address, at)
		require.NoError(t, err)
	}
	start := now.Add(-24 * time.Hour)
	addUsage(a, ka, ip, start)
	addUsage(a, ka2, canonical, now.Add(-time.Second))
	addUsage(a, ka, canonical, now)                     // exclusive end
	addUsage(b, kb, canonical, now.Add(-time.Second))   // tie: higher user ID first
	addUsage(c, kc, canonical, start.Add(-time.Second)) // only in 7d
	addUsage(c, kc, other, now.Add(-time.Second))
	addUsage(c, kc, nil, now.Add(-time.Second))
	addUsage(deleted, kd, canonical, now.Add(-time.Second))
	used := service.IPRelatedUsersFilter{IP: ip, CanonicalIP: canonical, Kind: "used", Page: 1, PageSize: 1, UsageStart: start, UsageEnd: now}
	got, err = repo.ListIPRelatedUsers(ctx, used)
	require.NoError(t, err)
	require.EqualValues(t, 2, got.Total)
	require.Len(t, got.Items, 1)
	require.Equal(t, b.ID, got.Items[0].UserID)
	require.EqualValues(t, 1, *got.Items[0].UsageCount)
	used.Page = 2
	got, err = repo.ListIPRelatedUsers(ctx, used)
	require.NoError(t, err)
	require.Equal(t, a.ID, got.Items[0].UserID)
	require.EqualValues(t, 2, *got.Items[0].UsageCount)
	require.True(t, got.Items[0].LastUsedAt.Equal(now.Add(-time.Second)))
	require.Nil(t, got.Items[0].CreatedAt)
	used.Page = 3
	got, err = repo.ListIPRelatedUsers(ctx, used)
	require.NoError(t, err)
	require.EqualValues(t, 2, got.Total)
	require.Empty(t, got.Items)
	used.UsageStart = now.Add(-7 * 24 * time.Hour)
	got, err = repo.ListIPRelatedUsers(ctx, used)
	require.NoError(t, err)
	require.EqualValues(t, 3, got.Total)
	require.Equal(t, c.ID, got.Items[0].UserID)
	// Sample the real query on a transaction-local copy of the migrated usage
	// schema/indexes. Bulk synthetic rows must not perturb later shared-table
	// planner assertions, even after their deletion.
	planTx := testTx(t)
	_, err = planTx.ExecContext(ctx, `CREATE TEMP TABLE usage_logs (LIKE public.usage_logs INCLUDING ALL) ON COMMIT DROP`)
	require.NoError(t, err)
	_, err = planTx.ExecContext(ctx, `INSERT INTO pg_temp.usage_logs(id,user_id,api_key_id,account_id,model,request_id,ip_address,created_at)
 SELECT id,user_id,api_key_id,account_id,model,request_id,ip_address,created_at FROM public.usage_logs WHERE account_id=$1`, account.ID)
	require.NoError(t, err)
	result, err := planTx.ExecContext(ctx, `INSERT INTO pg_temp.usage_logs(id,user_id,api_key_id,account_id,model,request_id,ip_address,created_at)
 SELECT (SELECT COALESCE(MAX(id),0) FROM pg_temp.usage_logs)+n,$1,$2,$3,'fixture',$4::text||'-'||n::text,$5,$6::timestamptz - (n % 8) * INTERVAL '1 day' - INTERVAL '1 second'
 FROM generate_series(1,2000) n`, a.ID, ka, account.ID, suffix, canonical, now)
	require.NoError(t, err)
	inserted, err := result.RowsAffected()
	require.NoError(t, err)
	require.EqualValues(t, 2000, inserted)
	_, err = planTx.ExecContext(ctx, `ANALYZE pg_temp.usage_logs`)
	require.NoError(t, err)
	used.Page = 1
	for _, duration := range []time.Duration{24 * time.Hour, 7 * 24 * time.Hour} {
		used.UsageStart = now.Add(-duration)
		query, args, err := buildIPRelatedUsersQuery(used)
		require.NoError(t, err)
		rows, err := planTx.QueryContext(ctx, "EXPLAIN (ANALYZE, BUFFERS) "+query, args...)
		require.NoError(t, err)
		var lines []string
		for rows.Next() {
			var line string
			require.NoError(t, rows.Scan(&line))
			lines = append(lines, line)
		}
		require.NoError(t, rows.Err())
		require.NoError(t, rows.Close())
		require.NotEmpty(t, lines)
		t.Logf("synthetic 2000 repeated-IP usage rows, range %s (not production latency):\n%s", duration, strings.Join(lines, "\n"))
	}

}
