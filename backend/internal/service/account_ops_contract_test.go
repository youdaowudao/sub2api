//go:build unit

package service

import (
	"context"
	"maps"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	dbent "github.com/Wei-Shaw/sub2api/ent"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/stretchr/testify/require"
)

func accountOpsTestContext(group int64) context.Context {
	ctx := adminaccess.WithPrincipal(context.Background(), &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{
		Permissions: []string{"accounts.full"}, GroupIDs: []int64{group}, AccountTypes: []string{AccountTypeAPIKey}, Platforms: []string{PlatformOpenAI},
	}}}})
	return adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(ctx))
}

// Use the existing ordinary account service entry, including on the RED base.
func TestAccountFullEvidenceContract(t *testing.T) {
	for _, group := range []int64{10, 20} {
		t.Run(map[bool]string{true: "authorized", false: "outside_scope"}[group == 10], func(t *testing.T) {
			a := fullRelayAccount(99)
			a.GroupIDs = []int64{10}
			a.Credentials[OpenAIVideoRelayCredentialsKey] = map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 10, "default_seconds": 5, "reference_limits": map[string]any{"max_videos": 1, "max_total": 1, "reference_resolutions": []string{"720p"}}, "reference_upstream_limits": map[string]any{"video_total_le_output": true}}
			repo := &updateAccountCredsRepoStub{account: &a}
			svc := &adminServiceImpl{accountRepo: repo}
			profile := map[string]any{
				"id": "newapi_token_log_v1", "expected_version": "synthetic-v1", "initial_reference_seconds_final": true,
				"finality": "completed_bill_final", "models": map[string][]string{"base-video": {"720p"}}, "quota_source": "fixed",
				"expected_qpu": "500000", "unit_factor": "1", "proof_note": "Synthetic test evidence only", "confirm_verified": true,
			}
			ctx := accountOpsTestContext(group)
			before := maps.Clone(a.Credentials)
			updated, err := svc.UpdateAccount(ctx, a.ID, &UpdateAccountInput{OrdinaryVideoForm: true, Credentials: map[string]any{VideoRelayEvidenceProfileKey: profile}})
			if group != 10 {
				require.ErrorIs(t, err, ErrAccountNotFound)
				require.Zero(t, repo.updateCalls)
				return
			}
			require.NoError(t, err)
			require.Equal(t, 1, repo.updateCalls)
			require.Equal(t, before["api_key"], updated.Credentials["api_key"])
			require.Equal(t, before[OpenAIVideoRelayCredentialsKey], updated.Credentials[OpenAIVideoRelayCredentialsKey])
			public := VideoRelayEvidencePublic(StandardAccountResponse(ctx, updated))
			require.Equal(t, true, public["verified"])
			require.NotContains(t, public, "verified_config_hash")
			require.NotContains(t, public, "verified_route_fingerprint")
			fine := adminaccess.WithPrincipal(context.Background(), adminaccess.FromContext(ctx))
			require.NotContains(t, StandardAccountResponse(fine, updated).Credentials, VideoRelayEvidenceProfileKey)
		})
	}
}

func TestAccountFullWhitelistContract(t *testing.T) {
	ctx := accountOpsTestContext(10)
	repo := &accountOpsWhitelistViewRepo{plan: &ScheduledTestPlan{ID: 9, AccountID: 99, Enabled: true, Kind: ScheduledTestWhitelistManual}}
	view, err := NewScheduledTestService(repo, nil, nil).GetManualWhitelistRun(ctx, 99)
	require.NoError(t, err, "standard account actor can read the actual whitelist operation")
	require.NotNil(t, view.Plan)
	require.EqualValues(t, 99, view.Plan.AccountID)
	require.Equal(t, 1, repo.reads)
	require.False(t, SingleScheduledPlansOnly(WithSingleScheduledPlans(ctx)), "ordinary account operations inherit whitelist plans")
	require.True(t, SingleScheduledPlansOnly(adminaccess.WithPrincipal(context.Background(), adminaccess.FromContext(ctx))), "legacy granular contract stays single-only")
}

type accountOpsRepairRepo struct {
	AccountRepository
	reads int
}

func (r *accountOpsRepairRepo) ListVideoRepairAccounts(context.Context, int64, int, int) ([]Account, error) {
	r.reads++
	return []Account{}, nil
}

func TestAccountFullVideoRepairScope(t *testing.T) {
	repo := &accountOpsRepairRepo{}
	plaza := &ModelPlazaService{videoGateway: &OpenAIGatewayService{accountRepo: repo}}
	got, err := plaza.ListVideoRepairAccounts(accountOpsTestContext(10), 10, 1, 20)
	require.NoError(t, err)
	require.Empty(t, got.Accounts)
	require.Equal(t, 1, repo.reads)
	_, err = plaza.ListVideoRepairAccounts(accountOpsTestContext(20), 10, 1, 20)
	require.ErrorIs(t, err, ErrGroupNotFound)
	require.Equal(t, 1, repo.reads, "unauthorized group must not be queried")
}

// The service entry must reach the existing repository port, not just pass a
// stand-alone identity helper. The real repository's scope is tested with DB.
type accountOpsWhitelistViewRepo struct {
	ScheduledTestPlanRepository
	ScheduledWhitelistRepo
	plan  *ScheduledTestPlan
	reads int
}

func (r *accountOpsWhitelistViewRepo) GetManualWhitelistPlan(context.Context, int64) (*ScheduledTestPlan, error) {
	r.reads++
	return r.plan, nil
}

type accountOpsSettingsRepo struct {
	AccountRepository
	account                  *Account
	reads, writes, committed int
}

func (r *accountOpsSettingsRepo) GetVideoSettingsAccountForUpdate(ctx context.Context, _ int64) (*Account, error) {
	if dbent.TxFromContext(ctx) == nil {
		panic("settings read must use the original transaction")
	}
	r.reads++
	return r.account, nil
}
func (r *accountOpsSettingsRepo) PatchVideoSettingsLocked(context.Context, *Account) error {
	r.writes++
	return nil
}
func (r *accountOpsSettingsRepo) ScopedAdminCommitted(context.Context, int64, bool) { r.committed++ }

func TestAccountFullVideoSettingsContract(t *testing.T) {
	for _, group := range []int64{7, 8} {
		t.Run(map[bool]string{true: "authorized", false: "outside_scope"}[group == 7], func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
			t.Cleanup(func() {
				mock.ExpectClose()
				require.NoError(t, client.Close())
				require.NoError(t, mock.ExpectationsWereMet())
			})
			a := videoSettingsTestAccount()
			repo := &accountOpsSettingsRepo{account: a}
			svc := &adminServiceImpl{accountRepo: repo, entClient: client}
			mock.ExpectBegin()
			if group == 7 {
				mock.ExpectCommit()
			} else {
				mock.ExpectRollback()
			}
			patch := VideoSettingsPatch{GroupID: 7, Target: "override", BaseModel: "video-upstream", ExpectedRevision: videoSettingsSource(a, nil).ExpectedRevision, Spec: map[string]any{"resolutions": []any{"1080p"}}}
			_, err = svc.PatchAccountVideoSettings(accountOpsTestContext(group), a.ID, patch)
			require.Equal(t, 1, repo.reads)
			if group != 7 {
				require.ErrorIs(t, err, ErrAccountNotFound)
				require.Zero(t, repo.writes)
				require.Zero(t, repo.committed)
			} else {
				require.NoError(t, err)
				require.Equal(t, 1, repo.writes)
				require.Equal(t, 1, repo.committed)
				settings, valid := a.VideoRelaySettingsForModel("video-upstream")
				require.True(t, valid)
				require.Equal(t, []string{"1080p"}, settings.Resolutions)
				require.Equal(t, "synthetic-value", a.GetCredential("api_key"))
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
