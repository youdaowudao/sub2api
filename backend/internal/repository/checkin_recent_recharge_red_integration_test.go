//go:build integration

package repository

import (
	"context"
	"fmt"
	"testing"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// Exercise only the existing service API so the RED check also compiles
// against the old lifetime-based reward implementation.
func TestCheckinRepositoryRecentRechargeSelectsTier(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	settings := NewSettingRepository(client)
	s := service.NewCheckinService(NewCheckinRepository(client), settings, nil, nil, nil, nil, nil, nil, nil)
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	s.Clock = func() time.Time { return now }
	s.Random = func(int64) int64 {
		t.Fatal("a target at either endpoint should not draw")
		return 0
	}
	const config = `{"enabled":true,"veteran_threshold":5,"veteran_min":0.01,"veteran_max":0.40,"newcomer_min":0.01,"newcomer_max":0.05,"newcomer_cap":0.05,"newcomer_after_cap":0.01,"newcomer_captcha":false,"min_account_age_days":1,"ip_daily_limit":3,"email_verify_enabled":false,"email_verify_first":3,"email_verify_every":7,"email_verify_skip_reserved":true,"reward_policy":{"enabled":true,"base_mean":0.01,"tiers":[{"min_recharge":100,"mean":0.40}],"concentration":19,"lucky_enabled":false,"lucky_probability":3,"lucky_min":0.30}}`
	_, err := s.SaveConfig(ctx, []byte(config))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, settings.Delete(ctx, service.SettingKeyCheckinConfig)) })

	var id int64
	require.NoError(t, integrationDB.QueryRow(`INSERT INTO users(email,password_hash,balance,total_recharged,created_at)
        VALUES($1,'fixture-only',0,2000,$2) RETURNING id`,
		fmt.Sprintf("checkin-recent-red-%d@example.test", time.Now().UnixNano()), now.AddDate(0, -2, 0)).Scan(&id))
	t.Cleanup(func() {
		_, err := integrationDB.Exec(`DELETE FROM users WHERE id=$1`, id)
		require.NoError(t, err)
	})

	// No recent paid orders: lifetime status stays veteran, but only
	// the base tier applies. Old code incorrectly selects the maximum tier.
	result, err := s.Checkin(ctx, id, "", service.CheckinProof{}, "")
	require.NoError(t, err)
	require.Equal(t, .01, result.Amount)
	require.Equal(t, .01, result.Balance)
	_, err = s.Checkin(ctx, id, "", service.CheckinProof{}, "")
	require.Equal(t, "CHECKIN_ALREADY_DONE", infraerrors.Reason(err))
	var balance, total string
	var count int
	require.NoError(t, integrationDB.QueryRow(`SELECT balance::text,total_recharged::text,
        (SELECT COUNT(*) FROM checkin_records WHERE user_id=$1) FROM users WHERE id=$1`, id).Scan(&balance, &total, &count))
	require.Equal(t, "0.01000000", balance)
	require.Equal(t, "2000.00000000", total)
	require.Equal(t, 1, count)
}
