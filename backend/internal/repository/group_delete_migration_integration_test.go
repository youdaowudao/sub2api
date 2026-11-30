//go:build integration && !red_old

package repository

import (
	"context"
	"fmt"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/apikey"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type groupDeletionFixture struct {
	t      *testing.T
	ctx    context.Context
	client *dbent.Client
	repo   *groupRepository
	keys   *apiKeyRepository
}

func newGroupDeletionFixture(t *testing.T) *groupDeletionFixture {
	t.Helper()
	client := testEntClient(t)
	return &groupDeletionFixture{t: t, ctx: context.Background(), client: client,
		repo: newGroupRepositoryWithSQL(client, integrationDB), keys: newAPIKeyRepositoryWithSQL(client, integrationDB)}
}

func (f *groupDeletionFixture) group(platform string, exclusive bool, subscription string) *service.Group {
	f.t.Helper()
	g := mustCreateGroup(f.t, f.client, &service.Group{Name: fmt.Sprintf("group-deletion-%d", time.Now().UnixNano()), Platform: platform, IsExclusive: exclusive, SubscriptionType: subscription, RateMultiplier: 1})
	f.t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(f.ctx, "DELETE FROM scheduler_outbox WHERE group_id=$1", g.ID)
		_, _ = integrationDB.ExecContext(f.ctx, "DELETE FROM groups WHERE id=$1", g.ID)
	})
	return g
}

func (f *groupDeletionFixture) user(restricted bool, groups ...int64) *service.User {
	f.t.Helper()
	u := mustCreateUser(f.t, f.client, &service.User{AllowedGroups: groups, Balance: 25})
	f.t.Cleanup(func() { _, _ = integrationDB.ExecContext(f.ctx, "DELETE FROM users WHERE id=$1", u.ID) })
	if restricted {
		_, err := f.client.User.UpdateOneID(u.ID).SetRestrictPublicGroups(true).Save(f.ctx)
		require.NoError(f.t, err)
	}
	return u
}

func (f *groupDeletionFixture) key(u *service.User, g *service.Group, label, status string) *service.APIKey {
	f.t.Helper()
	k := mustCreateApiKey(f.t, f.client, &service.APIKey{UserID: u.ID, GroupID: &g.ID, Key: fmt.Sprintf("test-deletion-%d-%s", u.ID, label), Name: label, Status: status, Quota: 10, QuotaUsed: 2, Usage5h: 1})
	f.t.Cleanup(func() {
		var currentKey string
		_ = integrationDB.QueryRowContext(f.ctx, "DELETE FROM api_keys WHERE id=$1 RETURNING key", k.ID).Scan(&currentKey)
		_, _ = integrationDB.ExecContext(f.ctx, `DELETE FROM auth_cache_invalidation_outbox WHERE cache_key IN (encode(sha256(convert_to($1,'UTF8')),'hex'), encode(sha256(convert_to($2,'UTF8')),'hex'))`, k.Key, currentKey)
	})
	return k
}

func (f *groupDeletionFixture) assertGroupID(keyID, groupID int64) {
	f.t.Helper()
	var got int64
	require.NoError(f.t, scanSingleRow(f.ctx, integrationDB, "SELECT group_id FROM api_keys WHERE id=$1", []any{keyID}, &got))
	require.Equal(f.t, groupID, got)
}

func (f *groupDeletionFixture) assertPermission(userID, groupID int64, expected bool) {
	f.t.Helper()
	var exists bool
	require.NoError(f.t, scanSingleRow(f.ctx, integrationDB, "SELECT EXISTS (SELECT 1 FROM user_allowed_groups WHERE user_id=$1 AND group_id=$2)", []any{userID, groupID}, &exists))
	require.Equal(f.t, expected, exists)
}

func TestGroupDeleteMigrationMovesKeysAndPermissions(t *testing.T) {
	for _, exclusive := range []bool{false, true} {
		t.Run(fmt.Sprintf("exclusive=%t", exclusive), func(t *testing.T) {
			f := newGroupDeletionFixture(t)
			source := f.group(service.PlatformOpenAI, true, service.SubscriptionTypeStandard)
			target := f.group(service.PlatformAnthropic, exclusive, service.SubscriptionTypeStandard)
			other := f.group(service.PlatformGemini, false, service.SubscriptionTypeStandard)
			u1 := f.user(true, source.ID, other.ID)
			u2 := f.user(false, source.ID)
			u3 := f.user(true, source.ID, target.ID)
			unused := f.user(true, source.ID)
			k1 := f.key(u1, source, "one", service.StatusActive)
			k2 := f.key(u1, source, "two-disabled", service.StatusDisabled)
			k3 := f.key(u2, source, "three", service.StatusActive)
			k4 := f.key(u3, source, "already-authorized", service.StatusActive)
			kOldTarget := f.key(u1, target, "old-target", service.StatusActive)
			kOther := f.key(u1, other, "other", service.StatusActive)
			deleted := f.key(u1, source, "deleted", service.StatusActive)
			require.NoError(t, f.keys.Delete(f.ctx, deleted.ID))

			account := mustCreateAccount(t, f.client, &service.Account{Name: fmt.Sprintf("deletion-account-%d", source.ID), Platform: source.Platform})
			t.Cleanup(func() { _, _ = integrationDB.ExecContext(f.ctx, "DELETE FROM accounts WHERE id=$1", account.ID) })
			require.NoError(t, f.repo.BindAccountsToGroup(f.ctx, source.ID, []int64{account.ID}))
			requestID := fmt.Sprintf("deletion-history-%d", source.ID)
			created, err := NewUsageLogRepository(f.client, integrationDB).Create(f.ctx, &service.UsageLog{UserID: u1.ID, APIKeyID: k1.ID, AccountID: account.ID, GroupID: &source.ID, RequestID: requestID, Model: "fixture-model", ActualCost: 1.5, CreatedAt: time.Now()})
			require.NoError(t, err)
			require.True(t, created)
			impact, err := f.repo.GetDeletionImpact(f.ctx, source.ID)
			require.NoError(t, err)
			require.EqualValues(t, 4, impact.BoundKeyCount)
			result, err := f.repo.DeleteCascadeWithOptions(f.ctx, source.ID, service.GroupDeleteOptions{Mode: service.GroupDeleteMigrate, TargetGroupID: target.ID}, false)
			require.NoError(t, err)
			require.EqualValues(t, 4, result.MigratedKeys)
			require.ElementsMatch(t, []string{k1.Key, k2.Key, k3.Key, k4.Key, kOldTarget.Key}, result.AuthKeys)
			for _, key := range []*service.APIKey{k1, k2, k3, k4} {
				f.assertGroupID(key.ID, target.ID)
				got, err := f.keys.GetByKeyForAuth(f.ctx, key.Key)
				require.NoError(t, err)
				require.Equal(t, key.Name, got.Name)
				require.Equal(t, key.Status, got.Status)
				require.Equal(t, key.Quota, got.Quota)
				require.Equal(t, key.QuotaUsed, got.QuotaUsed)
				require.Equal(t, target.ID, got.Group.ID)
				require.True(t, got.User.CanBindGroup(target.ID, target.IsExclusive))
			}
			f.assertGroupID(deleted.ID, source.ID)
			f.assertGroupID(kOther.ID, other.ID)
			f.assertPermission(u1.ID, target.ID, true)
			f.assertPermission(u2.ID, target.ID, exclusive)
			f.assertPermission(u3.ID, target.ID, true)
			f.assertPermission(unused.ID, target.ID, false)
			f.assertPermission(u1.ID, other.ID, true)
			f.assertPermission(u1.ID, source.ID, false)
			var historyGroupID int64
			var historyCost float64
			require.NoError(t, scanSingleRow(f.ctx, integrationDB, "SELECT group_id,actual_cost FROM usage_logs WHERE request_id=$1 AND api_key_id=$2", []any{requestID, k1.ID}, &historyGroupID, &historyCost))
			require.Equal(t, source.ID, historyGroupID)
			require.Equal(t, 1.5, historyCost)
			var balance float64
			require.NoError(t, scanSingleRow(f.ctx, integrationDB, "SELECT balance FROM users WHERE id=$1", []any{u1.ID}, &balance))
			require.Equal(t, 25.0, balance)
			var bindingExists bool
			require.NoError(t, scanSingleRow(f.ctx, integrationDB, "SELECT EXISTS (SELECT 1 FROM account_groups WHERE group_id=$1 AND account_id=$2)", []any{source.ID, account.ID}, &bindingExists))
			require.False(t, bindingExists)
			_, err = f.client.Account.Get(f.ctx, account.ID)
			require.NoError(t, err)

			_, err = f.repo.GetDeletionImpact(f.ctx, source.ID)
			require.ErrorIs(t, err, service.ErrGroupNotFound)
			for _, key := range []*service.APIKey{k1, k2, k3, k4, kOldTarget} {
				var count int
				require.NoError(t, scanSingleRow(f.ctx, integrationDB, `SELECT COUNT(*) FROM auth_cache_invalidation_outbox WHERE cache_key=encode(sha256(convert_to($1,'UTF8')),'hex')`, []any{key.Key}, &count))
				require.Equal(t, 1, count, "one durable invalidation per affected key")
			}
		})
	}
}

func TestGroupDeleteMigrationEligibilityAndExplicitDirectDelete(t *testing.T) {
	f := newGroupDeletionFixture(t)
	source := f.group(service.PlatformOpenAI, false, service.SubscriptionTypeStandard)
	inactive := f.group(service.PlatformGemini, false, service.SubscriptionTypeStandard)
	_, err := f.client.Group.UpdateOneID(inactive.ID).SetStatus(service.StatusDisabled).Save(f.ctx)
	require.NoError(t, err)
	subscription := f.group(service.PlatformOpenAI, true, service.SubscriptionTypeSubscription)
	composite := f.group(service.PlatformComposite, false, service.SubscriptionTypeStandard)
	deleted := f.group(service.PlatformAnthropic, false, service.SubscriptionTypeStandard)
	_, err = f.repo.DeleteCascade(f.ctx, deleted.ID)
	require.NoError(t, err)
	validTarget := f.group(service.PlatformAnthropic, false, service.SubscriptionTypeStandard)
	options, _, err := f.repo.ListGroupOptions(f.ctx, service.GroupOptionsQuery{All: true, StandardOnly: true, SimpleMode: true})
	require.NoError(t, err)
	ids := make(map[int64]bool)
	for _, option := range options {
		ids[option.ID] = true
		require.Nil(t, option.GroupOptionCommercial)
	}
	require.True(t, ids[validTarget.ID])
	require.False(t, ids[inactive.ID])
	require.False(t, ids[subscription.ID])
	require.False(t, ids[composite.ID])
	require.False(t, ids[deleted.ID])
	account := mustCreateAccount(t, f.client, &service.Account{Name: fmt.Sprintf("delete-guard-%d", source.ID), Platform: source.Platform})
	t.Cleanup(func() { _, _ = integrationDB.ExecContext(f.ctx, "DELETE FROM accounts WHERE id=$1", account.ID) })
	require.NoError(t, f.repo.BindAccountsToGroup(f.ctx, source.ID, []int64{account.ID}))
	user := f.user(false)
	key := f.key(user, source, "source", service.StatusActive)
	_, err = f.repo.DeleteCascadeWithOptions(f.ctx, source.ID, service.GroupDeleteOptions{Mode: service.GroupDeleteMigrate, TargetGroupID: validTarget.ID}, true)
	require.ErrorIs(t, err, service.ErrGroupNotEmpty)
	f.assertGroupID(key.ID, source.ID)
	for _, tc := range []struct {
		target int64
		simple bool
		reason string
	}{
		{source.ID, false, "SAME_GROUP"}, {inactive.ID, false, "GROUP_NOT_ACTIVE"}, {subscription.ID, false, "GROUP_MIGRATION_TARGET_UNSUPPORTED"}, {composite.ID, true, "SIMPLE_MODE_GROUP_NOT_BINDABLE"}, {deleted.ID, false, "GROUP_MIGRATION_TARGET_NOT_FOUND"},
	} {
		_, err = f.repo.DeleteCascadeWithOptions(f.ctx, source.ID, service.GroupDeleteOptions{Mode: service.GroupDeleteMigrate, TargetGroupID: tc.target}, tc.simple)
		require.ErrorContains(t, err, tc.reason)
		f.assertGroupID(key.ID, source.ID)
		_, err = f.repo.GetDeletionImpact(f.ctx, source.ID)
		require.NoError(t, err)
	}
	_, err = f.repo.DeleteCascadeWithOptions(f.ctx, source.ID, service.GroupDeleteOptions{Mode: service.GroupDeleteEmpty}, false)
	require.ErrorIs(t, err, service.ErrGroupHasBoundKeys)
	result, err := f.repo.DeleteCascadeWithOptions(f.ctx, source.ID, service.GroupDeleteOptions{Mode: service.GroupDeleteWithoutMigration}, false)
	require.NoError(t, err)
	require.Zero(t, result.MigratedKeys)
	require.Equal(t, []string{key.Key}, result.AuthKeys)
	f.assertGroupID(key.ID, source.ID)
	got, err := f.keys.GetByKeyForAuth(f.ctx, key.Key)
	require.NoError(t, err)
	require.Nil(t, got.Group)
	_, err = f.repo.DeleteCascadeWithOptions(f.ctx, subscription.ID, service.GroupDeleteOptions{Mode: service.GroupDeleteMigrate, TargetGroupID: composite.ID}, false)
	require.ErrorIs(t, err, service.ErrGroupMigrationSourceUnsupported)
	subKey := f.key(user, subscription, "subscription", service.StatusActive)
	sub := mustCreateSubscription(t, f.client, &service.UserSubscription{UserID: user.ID, GroupID: subscription.ID})
	result, err = f.repo.DeleteCascadeWithOptions(f.ctx, subscription.ID, service.GroupDeleteOptions{Mode: service.GroupDeleteWithoutMigration}, false)
	require.NoError(t, err)
	require.Equal(t, []int64{user.ID}, result.AffectedSubscriptionUserIDs)
	f.assertGroupID(subKey.ID, subscription.ID)
	var subDeleted bool
	require.NoError(t, scanSingleRow(f.ctx, integrationDB, "SELECT deleted_at IS NOT NULL FROM user_subscriptions WHERE id=$1", []any{sub.ID}, &subDeleted))
	require.True(t, subDeleted)

}

func TestGroupDeleteMigrationRollsBackOnCascadeFailure(t *testing.T) {
	f := newGroupDeletionFixture(t)
	source := f.group(service.PlatformOpenAI, false, service.SubscriptionTypeStandard)
	target := f.group(service.PlatformAnthropic, true, service.SubscriptionTypeStandard)
	user := f.user(false)
	key := f.key(user, source, "rollback", service.StatusActive)
	// Fault is specific to this fixture. The last group's soft-delete occurs
	// after the binding and authorization writes; none may survive its error.
	_, err := integrationDB.ExecContext(f.ctx, fmt.Sprintf(`CREATE FUNCTION test_group_delete_migration_failure() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN IF OLD.id=%d AND NEW.deleted_at IS NOT NULL THEN RAISE EXCEPTION 'test cascade failure'; END IF; RETURN NEW; END; $$`, source.ID))
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(f.ctx, "DROP FUNCTION IF EXISTS test_group_delete_migration_failure() CASCADE")
	})
	_, err = integrationDB.ExecContext(f.ctx, `CREATE TRIGGER test_group_delete_migration_failure BEFORE UPDATE OF deleted_at ON groups FOR EACH ROW EXECUTE FUNCTION test_group_delete_migration_failure()`)
	require.NoError(t, err)
	_, err = f.repo.DeleteCascadeWithOptions(f.ctx, source.ID, service.GroupDeleteOptions{Mode: service.GroupDeleteMigrate, TargetGroupID: target.ID}, false)
	require.ErrorContains(t, err, "test cascade failure")
	f.assertGroupID(key.ID, source.ID)
	f.assertPermission(user.ID, target.ID, false)
	_, err = f.repo.GetDeletionImpact(f.ctx, source.ID)
	require.NoError(t, err)
	var queued int
	require.NoError(t, scanSingleRow(f.ctx, integrationDB, `SELECT COUNT(*) FROM auth_cache_invalidation_outbox WHERE cache_key=encode(sha256(convert_to($1,'UTF8')),'hex')`, []any{key.Key}, &queued))
	require.Zero(t, queued)
}

func TestGroupDeleteBindingLockOrdering(t *testing.T) {
	f := newGroupDeletionFixture(t)
	source := f.group(service.PlatformOpenAI, false, service.SubscriptionTypeStandard)
	target := f.group(service.PlatformAnthropic, false, service.SubscriptionTypeStandard)
	user := f.user(false)
	ctx, cancel := context.WithTimeout(f.ctx, 10*time.Second)
	defer cancel()
	bindTx, err := f.client.Tx(ctx)
	require.NoError(t, err)
	defer func() { _ = bindTx.Rollback() }()
	key := &service.APIKey{UserID: user.ID, GroupID: &source.ID, Key: fmt.Sprintf("test-group-binding-race-%d", user.ID), Name: "race", Status: service.StatusActive}
	require.NoError(t, newAPIKeyRepositoryWithSQL(bindTx.Client(), bindTx).Create(ctx, key))
	done := make(chan error, 1)
	go func() {
		_, err := f.repo.DeleteCascadeWithOptions(ctx, source.ID, service.GroupDeleteOptions{Mode: service.GroupDeleteEmpty}, false)
		done <- err
	}()
	require.Eventually(t, func() bool {
		var waiting bool
		err := scanSingleRow(ctx, integrationDB, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE query LIKE '/* group_delete_source_lock */%' AND wait_event_type='Lock')`, nil, &waiting)
		return err == nil && waiting
	}, 5*time.Second, 10*time.Millisecond)
	require.NoError(t, bindTx.Commit())
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(f.ctx, "DELETE FROM api_keys WHERE id=$1", key.ID)
		_, _ = integrationDB.ExecContext(f.ctx, `DELETE FROM auth_cache_invalidation_outbox WHERE cache_key=encode(sha256(convert_to($1,'UTF8')),'hex')`, key.Key)
	})
	require.ErrorIs(t, <-done, service.ErrGroupHasBoundKeys)
	// With deletion first, binding is rejected immediately, not left waiting
	// for the group to become a soft-deleted FK target.
	deleteTx, err := f.client.Tx(ctx)
	require.NoError(t, err)
	defer func() { _ = deleteTx.Rollback() }()
	_, err = lockGroupForDeletion(ctx, deleteTx.Client(), source.ID, true)
	require.NoError(t, err)
	late := &service.APIKey{UserID: user.ID, GroupID: &source.ID, Key: fmt.Sprintf("test-group-binding-late-%d", user.ID), Name: "late", Status: service.StatusActive}
	require.ErrorIs(t, f.keys.Create(ctx, late), service.ErrGroupBindingBusy)
	// The group is still FOR UPDATE locked on another connection. Operations
	// that do not establish a new binding must continue to work.
	key.Name = "renamed"
	require.NoError(t, f.keys.Update(ctx, key, service.APIKeyUpdateFields{Name: true, GroupID: true}))
	key.Status = service.StatusDisabled
	require.NoError(t, f.keys.Update(ctx, key, service.APIKeyUpdateFields{Status: true}))
	key.GroupID = nil
	require.NoError(t, f.keys.Update(ctx, key, service.APIKeyUpdateFields{GroupID: true}))
	unchanged, err := f.keys.GetByID(ctx, key.ID)
	require.NoError(t, err)
	require.Nil(t, unchanged.GroupID)
	require.Equal(t, service.StatusDisabled, unchanged.Status)
	_, err = lockGroupForDeletion(ctx, deleteTx.Client(), target.ID, false)
	require.NoError(t, err)
	var lockID int64
	require.NoError(t, scanSingleRow(ctx, deleteTx.Client(), `SELECT id FROM api_keys WHERE id=$1 FOR NO KEY UPDATE`, []any{key.ID}, &lockID))
	// Both weak locks allow pure FK locks on another connection.
	other, err := f.client.Tx(ctx)
	require.NoError(t, err)
	defer func() { _ = other.Rollback() }()
	require.NoError(t, scanSingleRow(ctx, other.Client(), `SELECT id FROM groups WHERE id=$1 FOR KEY SHARE NOWAIT`, []any{target.ID}, &lockID))
	require.NoError(t, scanSingleRow(ctx, other.Client(), `SELECT id FROM api_keys WHERE id=$1 FOR KEY SHARE NOWAIT`, []any{key.ID}, &lockID))
	require.NoError(t, other.Commit())
	require.NoError(t, deleteTx.Rollback())
	count, err := f.client.APIKey.Query().Where(apikey.UserIDEQ(user.ID)).Count(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, count)
}

func TestGroupDeleteConcurrentMigrationsToSameTarget(t *testing.T) {
	f := newGroupDeletionFixture(t)
	left := f.group(service.PlatformOpenAI, false, service.SubscriptionTypeStandard)
	target := f.group(service.PlatformAnthropic, true, service.SubscriptionTypeStandard)
	right := f.group(service.PlatformGemini, false, service.SubscriptionTypeStandard)
	user := f.user(false)
	keys := []*service.APIKey{f.key(user, left, "left", service.StatusActive), f.key(user, right, "right", service.StatusActive)}
	ctx, cancel := context.WithTimeout(f.ctx, 10*time.Second)
	defer cancel()
	start := make(chan struct{})
	done := make(chan error, 2)
	for _, source := range []*service.Group{left, right} {
		go func(id int64) {
			<-start
			_, err := f.repo.DeleteCascadeWithOptions(ctx, id, service.GroupDeleteOptions{Mode: service.GroupDeleteMigrate, TargetGroupID: target.ID}, false)
			done <- err
		}(source.ID)
	}
	close(start)
	require.NoError(t, <-done)
	require.NoError(t, <-done)
	for _, key := range keys {
		f.assertGroupID(key.ID, target.ID)
	}
	f.assertPermission(user.ID, target.ID, true)
}

func TestGroupDeleteMigrationConcurrentUserRebinding(t *testing.T) {
	f := newGroupDeletionFixture(t)
	source := f.group(service.PlatformOpenAI, false, service.SubscriptionTypeStandard)
	target := f.group(service.PlatformOpenAI, false, service.SubscriptionTypeStandard)
	away := f.group(service.PlatformAnthropic, false, service.SubscriptionTypeStandard)
	user := f.user(false)
	leaving := f.key(user, source, "leaving", service.StatusActive)
	staying := f.key(user, source, "staying", service.StatusActive)
	arriving := f.key(user, away, "arriving", service.StatusActive)
	ctx, cancel := context.WithTimeout(f.ctx, 10*time.Second)
	defer cancel()
	// A real user's change away from the source has updated its Key row, but
	// is not committed yet. Migration must wait and recheck that row's filter.
	leaveTx, err := f.client.Tx(ctx)
	require.NoError(t, err)
	defer func() { _ = leaveTx.Rollback() }()
	leaving.GroupID = &away.ID
	require.NoError(t, newAPIKeyRepositoryWithSQL(leaveTx.Client(), leaveTx).Update(ctx, leaving, service.APIKeyUpdateFields{GroupID: true}))
	type outcome struct {
		result *service.GroupDeletionResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := f.repo.DeleteCascadeWithOptions(ctx, source.ID, service.GroupDeleteOptions{Mode: service.GroupDeleteMigrate, TargetGroupID: target.ID}, false)
		done <- outcome{res, err}
	}()
	require.Eventually(t, func() bool {
		var waiting bool
		err := scanSingleRow(ctx, integrationDB, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE query LIKE '/* group_delete_key_lock */%' AND wait_event_type='Lock')`, nil, &waiting)
		return err == nil && waiting
	}, 5*time.Second, 10*time.Millisecond, "migration must wait for the leaving Key while holding the source group lock")
	// Another actual group update must fail fast, not wait on deletion while
	// holding its own Key row lock, and not change the binding on failure.
	arriving.GroupID = &source.ID
	require.ErrorIs(t, f.keys.Update(ctx, arriving, service.APIKeyUpdateFields{GroupID: true}), service.ErrGroupBindingBusy)
	f.assertGroupID(arriving.ID, away.ID)
	require.NoError(t, leaveTx.Commit())
	result := <-done
	require.NoError(t, result.err)
	require.EqualValues(t, 1, result.result.MigratedKeys)
	f.assertGroupID(leaving.ID, away.ID)
	f.assertGroupID(staying.ID, target.ID)
	f.assertGroupID(arriving.ID, away.ID)
	// The group row still physically exists after soft deletion, but a late
	// rebind cannot make the Key an orphan.
	require.ErrorIs(t, f.keys.Update(ctx, arriving, service.APIKeyUpdateFields{GroupID: true}), service.ErrGroupNotFound)
	f.assertGroupID(arriving.ID, away.ID)
}
