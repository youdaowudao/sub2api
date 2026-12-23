//go:build !red_old

package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A client write blocked for 60 seconds until now.
func TestOpenAIWSBridgeActivityExcludesOnlyBlockedWriteTime(t *testing.T) {
	for _, tc := range []struct {
		name       string
		lastRead   time.Duration // relative to the start of the write
		wantSilent time.Duration
	}{
		{"silence_before_write_counts", -10 * time.Second, 10 * time.Second},
		{"read_during_write_restarts_at_its_end", 50 * time.Second, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now()
			started := now.Add(-60 * time.Second)
			a := &openAIWSBridgeActivity{
				idleInterval:  30 * time.Second,
				firstDeadline: now.Add(-20 * time.Second),
				firstTimer:    time.NewTimer(time.Hour),
			}
			defer a.firstTimer.Stop()
			a.lastReadAt.Store(started.Add(tc.lastRead).UnixNano())
			a.excludeWriteTime(started)
			require.WithinDuration(t, now.Add(30*time.Second-tc.wantSilent), a.idleDeadline(), 5*time.Second)
			require.WithinDuration(t, now.Add(40*time.Second), a.firstDeadline, 5*time.Second)
		})
	}
}
