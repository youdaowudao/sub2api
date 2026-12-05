package service

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
)

// GetVideoPriceWarningMarginPercent reads the single global warning line.
func (s *SettingService) GetVideoPriceWarningMarginPercent(ctx context.Context) int {
	if s == nil || s.settingRepo == nil {
		return 50
	}
	value, err := s.settingRepo.GetValue(ctx, SettingKeyVideoPriceWarningMarginPercent)
	p, parseErr := strconv.Atoi(value)
	if err != nil || parseErr != nil || p < 0 || p > 1000 {
		slog.Warn("video price warning line unavailable or invalid; using 50 percent")
		return 50
	}
	return p
}

func (s *SettingService) SetVideoPriceWarningMarginPercent(ctx context.Context, p int) error {
	if p < 0 || p > 1000 {
		return fmt.Errorf("利润预警线须为 0 到 1000 之间的整数")
	}
	return s.settingRepo.Set(ctx, SettingKeyVideoPriceWarningMarginPercent, strconv.Itoa(p))
}
