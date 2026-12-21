//go:build unit && !red_old

package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestWSQuotaFallbackHintsOneShotAndExpiry(t *testing.T) {
	var hints wsQuotaFallbackHints
	now := time.Now()
	hints.put("thread-a", now)
	require.False(t, hints.take("thread-b", now))
	require.True(t, hints.take("thread-a", now))
	require.False(t, hints.take("thread-a", now))
	hints.put("thread-a", now)
	require.False(t, hints.take("thread-a", now.Add(wsQuotaFallbackTTL)))
}
