//go:build !red_old

package handler

import (
	"context"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestWalletExclusionSurvivesBackoffAndFallback(t *testing.T) {
	fs := NewFailoverState(5, false)
	repo := &mockTempUnscheduler{}
	ctx := context.Background()
	walletErr := &service.UpstreamFailoverError{StatusCode: 403, Reason: service.UpstreamBalanceExhaustedReason}
	require.Equal(t, FailoverContinue, fs.HandleFailoverError(ctx, repo, 101, service.PlatformAnthropic, 3, walletErr))
	require.Empty(t, repo.calls, "wallet decisions must not use same-account retry punishment")
	require.Equal(t, FailoverContinue, fs.HandleFailoverError(ctx, repo, 102, service.PlatformAnthropic, 3, &service.UpstreamFailoverError{StatusCode: 503}))
	require.Equal(t, FailoverContinue, fs.HandleSelectionExhausted(ctx))
	require.Contains(t, fs.FailedAccountIDs, int64(101))
	require.NotContains(t, fs.FailedAccountIDs, int64(102))
	fallback := NewFailoverState(5, false)
	fallback.inheritBalanceRejections(fs.balanceRejectedAccountIDs)
	require.Contains(t, fallback.FailedAccountIDs, int64(101))
	require.NotContains(t, fallback.FailedAccountIDs, int64(102))
	fallback.RecordProfitVeto(103)
	fallback.LastFailoverErr = &service.UpstreamFailoverError{StatusCode: 503}
	require.Equal(t, FailoverExhausted, fallback.HandleSelectionExhausted(ctx))
}
