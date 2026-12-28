//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/stretchr/testify/require"
)

type scopedClaudeResetRepo struct {
	AccountRepository
	accounts map[int64]*Account
}

func (s scopedClaudeResetRepo) GetByID(_ context.Context, id int64) (*Account, error) {
	return s.accounts[id], nil
}

func TestScopedAdminClaudeResetRechecksScopeBeforeUpstream(t *testing.T) {
	for _, tc := range []struct {
		name, permission string
		group            int64
		parentGroup      int64
		allowed          bool
	}{
		{"已授权", "claude.resets.read", 1, 0, true},
		{"母账户同范围", "claude.resets.read", 1, 1, true},
		{"母账户越界", "claude.resets.read", 1, 2, false},
		{"分组不匹配", "claude.resets.read", 2, 0, false},
		{"权限不匹配", "accounts.usage.read", 1, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			a := &Account{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeOAuth, GroupIDs: []int64{tc.group}, Credentials: map[string]any{"scope": "user:profile"}}
			repo := scopedClaudeResetRepo{accounts: map[int64]*Account{1: a}}
			if tc.parentGroup != 0 {
				parentID := int64(2)
				a.ParentAccountID = &parentID
				repo.accounts[2] = &Account{ID: parentID, Platform: PlatformAnthropic, Type: AccountTypeOAuth, GroupIDs: []int64{tc.parentGroup}}
			}
			s := &ClaudeResetCreditService{
				accounts: repo,
				tokens:   resetTokenStub{}, now: time.Now,
				do: func(req *http.Request, _ string) (*http.Response, error) {
					require.Equal(t, http.MethodGet, req.Method)
					require.Equal(t, claudeResetUsageURL, req.URL.String())
					calls++
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"cedar_ember":{"eligible":true,"next_grant_id":"sample","grants":[{"id":"sample","resets_left":2,"clears":["five_hour"],"usable_now":true,"use_requires_limit":false}]}}`))}, nil
				},
			}
			ctx := adminaccess.WithPrincipal(context.Background(), &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{tc.permission}, GroupIDs: []int64{1}, AccountTypes: []string{"oauth"}, Platforms: []string{"anthropic"}}}}})
			r, err := s.Query(ctx, 1)
			if tc.allowed {
				require.NoError(t, err)
				require.NotNil(t, r)
				require.Equal(t, 2, r.AvailableCount)
				require.Equal(t, 1, calls)
			} else {
				require.ErrorContains(t, err, "SCOPED_ACCOUNT_NOT_FOUND")
				require.Nil(t, r)
				require.Zero(t, calls)
			}
		})
	}
}
