//go:build unit

package service

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAccountAvoidanceSnapshotAllowsConcurrentModelRead(t *testing.T) {
	state := newOpenAIAccountModelTransientState(16)
	now := time.Now()
	state.recordFailure(1, "gpt-test", now)

	// The old implementation uses the same exclusive lock for both reads.
	var readLock sync.Locker = &state.mu
	if reader, ok := readLock.(interface{ RLocker() sync.Locker }); ok {
		readLock = reader.RLocker()
	}
	readLock.Lock()
	result := make(chan []avoidanceSample, 1)
	go func() {
		result <- state.copyForAvoidance(map[int64]struct{}{1: {}})
	}()

	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case samples := <-result:
		readLock.Unlock()
		require.Equal(t, []avoidanceSample{{id: 1, model: "gpt-test", count: 1, last: now}}, samples)
	case <-timer.C:
		readLock.Unlock()
		<-result
		t.Fatal("model snapshot waited for another reader to release the lock")
	}
}
