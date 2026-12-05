package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVideoPriceWarningSettings(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		raw  string
		want int
	}{
		{"", 50}, {"no", 50}, {"1.5", 50}, {"-1", 50}, {"1001", 50}, {"0", 0}, {"100", 100}, {"1000", 1000},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			repo := &panelRateLimitSettingRepo{values: map[string]string{SettingKeyVideoPriceWarningMarginPercent: tc.raw}}
			require.Equal(t, tc.want, newPanelRateLimitTestService(repo).GetVideoPriceWarningMarginPercent(ctx))
			require.Equal(t, 1, repo.getValueCalls)
		})
	}
	repo := &panelRateLimitSettingRepo{}
	s := newPanelRateLimitTestService(repo)
	require.Equal(t, 50, s.GetVideoPriceWarningMarginPercent(ctx))
	repo.getValueErr = errors.New("fixture read failure")
	require.Equal(t, 50, s.GetVideoPriceWarningMarginPercent(ctx))
	for _, p := range []int{0, 50, 1000} {
		require.NoError(t, s.SetVideoPriceWarningMarginPercent(ctx, p))
		repo.getValueErr = nil
		require.Equal(t, p, s.GetVideoPriceWarningMarginPercent(ctx))
	}
	for _, p := range []int{-1, 1001} {
		require.Error(t, s.SetVideoPriceWarningMarginPercent(ctx, p))
		require.Equal(t, "1000", repo.values[SettingKeyVideoPriceWarningMarginPercent])
	}
}
