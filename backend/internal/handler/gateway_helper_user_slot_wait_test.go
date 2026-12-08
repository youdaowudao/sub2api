//go:build !red_old

package handler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAcquireUserSlotForAPIKeyWithWait_ImmediateAcquireSkipsWaitQueue(t *testing.T) {
	cache := &helperConcurrencyCacheStub{userSeq: []bool{true}}
	helper := NewConcurrencyHelper(service.NewConcurrencyService(cache), SSEPingFormatNone, time.Second)

	release, err := helper.AcquireUserSlotForAPIKeyWithWait(context.Background(), 7, 3, 42, time.Second)
	require.NoError(t, err)
	require.NotNil(t, release)
	release()

	require.Equal(t, 1, cache.userAcquireCalls)
	require.Zero(t, cache.waitIncrementCalls)
	require.Zero(t, cache.waitDecrementCalls)
	require.Equal(t, 1, cache.userReleaseCalls)
	require.Equal(t, []int64{42}, cache.apiKeyTrackIDs)
	require.Equal(t, 1, cache.apiKeyReleaseCalls)
}

func TestAcquireUserSlotForAPIKeyWithWait_WaitsForFreedSlot(t *testing.T) {
	cache := &helperConcurrencyCacheStub{
		userSeq:     []bool{false, false, true},
		waitAllowed: true,
	}
	helper := NewConcurrencyHelper(service.NewConcurrencyService(cache), SSEPingFormatNone, time.Second)

	release, err := helper.AcquireUserSlotForAPIKeyWithWait(context.Background(), 7, 3, 42, 2*time.Second)
	require.NoError(t, err)
	require.NotNil(t, release)

	require.Equal(t, 3, cache.userAcquireCalls)
	require.Equal(t, 1, cache.waitIncrementCalls)
	require.Equal(t, 1, cache.waitDecrementCalls, "the queue entry is released once the slot is acquired")
	require.Equal(t, service.CalculateMaxWait(3)-3, cache.waitMaxWait)

	release()
	require.Equal(t, 1, cache.userReleaseCalls)
	require.Equal(t, []int64{42}, cache.apiKeyTrackIDs)
	require.Equal(t, 1, cache.apiKeyReleaseCalls)
}

func TestAcquireUserSlotForAPIKeyWithWait_TimesOut(t *testing.T) {
	cache := &helperConcurrencyCacheStub{waitAllowed: true}
	helper := NewConcurrencyHelper(service.NewConcurrencyService(cache), SSEPingFormatNone, time.Second)

	start := time.Now()
	release, err := helper.AcquireUserSlotForAPIKeyWithWait(context.Background(), 7, 3, 42, 250*time.Millisecond)
	require.Nil(t, release)
	var concurrencyErr *ConcurrencyError
	require.ErrorAs(t, err, &concurrencyErr)
	require.True(t, concurrencyErr.IsTimeout)
	require.Equal(t, "user", concurrencyErr.SlotType)
	require.Less(t, time.Since(start), 2*time.Second)

	require.GreaterOrEqual(t, cache.userAcquireCalls, 2, "the slot is retried while waiting")
	require.Equal(t, 1, cache.waitDecrementCalls)
	require.Zero(t, cache.userReleaseCalls)
	require.Empty(t, cache.apiKeyTrackIDs)
}

func TestAcquireUserSlotForAPIKeyWithWait_QueueFull(t *testing.T) {
	cache := &helperConcurrencyCacheStub{waitAllowed: false}
	helper := NewConcurrencyHelper(service.NewConcurrencyService(cache), SSEPingFormatNone, time.Second)

	release, err := helper.AcquireUserSlotForAPIKeyWithWait(context.Background(), 7, 3, 42, time.Second)
	require.Nil(t, release)
	var queueFullErr *WaitQueueFullError
	require.ErrorAs(t, err, &queueFullErr)
	require.Equal(t, "user", queueFullErr.SlotType)

	require.Equal(t, 1, cache.userAcquireCalls, "a full queue fails without polling")
	require.Equal(t, 1, cache.waitIncrementCalls)
	require.Zero(t, cache.waitDecrementCalls)
}

func TestAcquireUserSlotForAPIKeyWithWait_StopsWhenContextEnds(t *testing.T) {
	cache := &helperConcurrencyCacheStub{waitAllowed: true}
	helper := NewConcurrencyHelper(service.NewConcurrencyService(cache), SSEPingFormatNone, time.Second)

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(150*time.Millisecond, cancel)

	start := time.Now()
	release, err := helper.AcquireUserSlotForAPIKeyWithWait(ctx, 7, 3, 42, 10*time.Second)
	require.Nil(t, release)
	require.True(t, errors.Is(err, context.Canceled), "got %v", err)
	require.Less(t, time.Since(start), 2*time.Second)
	require.Equal(t, 1, cache.waitDecrementCalls)
}

// Exercise the existing Redis error policy through the new no-SSE wait path.
type wsWaitFaultCache struct {
	helperConcurrencyCacheStub
	acquireFailureAt    int
	queueFailure        bool
	releaseQueueFailure bool
}

func (c *wsWaitFaultCache) AcquireUserSlot(ctx context.Context, userID int64, concurrency int, requestID string) (bool, error) {
	acquired, err := c.helperConcurrencyCacheStub.AcquireUserSlot(ctx, userID, concurrency, requestID)
	if c.acquireFailureAt == c.userAcquireCalls {
		return false, errors.New("synthetic acquire failure")
	}
	return acquired, err
}
func (c *wsWaitFaultCache) IncrementWaitCount(ctx context.Context, userID int64, maxWait int) (bool, error) {
	allowed, err := c.helperConcurrencyCacheStub.IncrementWaitCount(ctx, userID, maxWait)
	if c.queueFailure {
		return false, errors.New("synthetic queue failure")
	}
	return allowed, err
}
func (c *wsWaitFaultCache) DecrementWaitCount(ctx context.Context, userID int64) error {
	err := c.helperConcurrencyCacheStub.DecrementWaitCount(ctx, userID)
	if c.releaseQueueFailure {
		return errors.New("synthetic dequeue failure")
	}
	return err
}
func TestWSUserSlotWaitPreservesRedisFailurePolicy(t *testing.T) {
	for _, at := range []int{1, 2} {
		t.Run(string(rune('0'+at)), func(t *testing.T) {
			cache := &wsWaitFaultCache{helperConcurrencyCacheStub: helperConcurrencyCacheStub{waitAllowed: true}, acquireFailureAt: at}
			h := NewConcurrencyHelper(service.NewConcurrencyService(cache), SSEPingFormatNone, time.Second)
			release, err := h.AcquireUserSlotForAPIKeyWithWait(context.Background(), 1, 1, 7, time.Second)
			require.ErrorContains(t, err, "synthetic acquire failure")
			require.Nil(t, release)
			require.Empty(t, cache.apiKeyTrackIDs)
			require.Equal(t, at-1, cache.waitDecrementCalls)
		})
	}
	cache := &wsWaitFaultCache{helperConcurrencyCacheStub: helperConcurrencyCacheStub{waitAllowed: true, userSeq: []bool{false, true}}, queueFailure: true, releaseQueueFailure: true}
	h := NewConcurrencyHelper(service.NewConcurrencyService(cache), SSEPingFormatNone, time.Second)
	release, err := h.AcquireUserSlotForAPIKeyWithWait(context.Background(), 1, 1, 7, time.Second)
	require.NoError(t, err)
	require.NotNil(t, release)
	release()
	require.Equal(t, 1, cache.waitDecrementCalls)
	require.Equal(t, 1, cache.userReleaseCalls)
	require.Equal(t, 1, cache.apiKeyReleaseCalls)
}
