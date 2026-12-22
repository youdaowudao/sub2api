//go:build unit && !red_old

package service

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestProvideConcurrencyServiceStartupSlotCleanupConfig(t *testing.T) {
	t.Setenv(SkipStartupSlotCleanupEnv, "")
	cfg := &config.Config{}
	cfg.Gateway.Scheduling.SkipStartupSlotCleanup = true
	cache := &trackingConcurrencyCache{}
	ProvideConcurrencyService(cache, nil, cfg)
	require.Empty(t, cache.cleanupPrefix, "skipped when config flag is enabled")
}
