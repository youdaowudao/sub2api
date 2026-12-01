//go:build unit && !red_old

package service

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/singleflight"
)

type standardUsageScopeRepo struct {
	AccountRepository
	row   *Account
	err   error
	reads int
}

func (r *standardUsageScopeRepo) GetByID(context.Context, int64) (*Account, error) {
	return r.row, nil
}

func (r *standardUsageScopeRepo) AuthorizeStandardUsageGroup(context.Context, *Account) error {
	r.reads++
	return r.err
}

func TestStandardManualUsageRefreshChecksScopeBeforeJoiningExistingWork(t *testing.T) {
	for _, provider := range []string{"ollama", "opencode"} {
		t.Run(provider, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				repo := &standardUsageScopeRepo{row: &Account{
					ID: 5, Type: AccountTypeAPIKey, Platform: PlatformOpenAI, GroupIDs: []int64{7},
					Credentials: map[string]any{"api_key": "fixture-only"},
				}}
				var flight *singleflight.Group
				var key string
				var success any
				var refresh func(context.Context) error
				switch provider {
				case "ollama":
					repo.row.Credentials["base_url"] = "https://ollama.com/v1"
					service := &OllamaCloudUsageService{accountRepo: repo}
					flight, success = &service.refreshGroup, &OllamaCloudUsageSnapshot{}
					key, _ = ollamaCloudUsageGroupFingerprint(repo.row)
					refresh = func(ctx context.Context) error {
						_, err := service.refreshAccount(ctx, repo.row.ID, nil, false)
						return err
					}
				case "opencode":
					repo.row.Credentials["base_url"] = "https://opencode.ai/zen/go/v1"
					service := &OpenCodeGoUsageService{accountRepo: repo}
					flight, success = &service.refreshGroup, &OpenCodeGoUsageSnapshot{}
					key, _ = openCodeGoUsageGroupFingerprint(repo.row)
					refresh = func(ctx context.Context) error {
						_, err := service.refreshAccount(ctx, repo.row.ID, nil, false)
						return err
					}
				}
				require.NotEmpty(t, key)
				started, finish := make(chan struct{}), make(chan struct{})
				released := false
				defer func() {
					if !released {
						close(finish)
					}
				}()
				go func() {
					_, _, _ = flight.Do(key, func() (any, error) {
						close(started)
						<-finish
						return success, nil
					})
				}()
				<-started

				ctx := adminaccess.WithPrincipal(context.Background(), &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{
					Permissions: []string{"accounts.full"}, AccountTypes: []string{AccountTypeAPIKey}, GroupIDs: []int64{7},
				}}}})
				ctx = adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(ctx))
				repo.err = ErrAccountNotFound
				denied := make(chan error, 1)
				go func() { denied <- refresh(ctx) }()
				synctest.Wait()
				select {
				case err := <-denied:
					require.ErrorIs(t, err, ErrAccountNotFound)
				default:
					t.Fatal("an unauthorized caller must be denied before joining the existing refresh")
				}
				require.Equal(t, 1, repo.reads)

				repo.err = nil
				allowed, ordinary := make(chan error, 1), make(chan error, 1)
				go func() { allowed <- refresh(ctx) }()
				go func() { ordinary <- refresh(context.Background()) }()
				synctest.Wait()
				require.Equal(t, 2, repo.reads, "only the new scoped contract adds one read per manual request")
				close(finish)
				released = true
				require.NoError(t, <-allowed)
				require.NoError(t, <-ordinary)
			})
		})
	}
}
