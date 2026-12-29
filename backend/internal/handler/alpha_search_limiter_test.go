//go:build !red_old

package handler

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestAlphaSearchLimiterPerUser(t *testing.T) {
	require.Nil(t, newAlphaSearchLimiter(config.AlphaSearchConfig{}))
	synctest.Test(t, func(t *testing.T) {
		l := newAlphaSearchLimiter(config.AlphaSearchConfig{MaxConcurrentPerUser: 3, WaitTimeoutSeconds: 15})
		ctx := t.Context()
		var releases []func()
		for range 3 {
			release := l.acquire(ctx, 1)
			require.NotNil(t, release)
			releases = append(releases, release)
		}
		next := make(chan func(), 1)
		go func() { next <- l.acquire(ctx, 1) }()
		synctest.Wait()
		require.Empty(t, next)
		other := l.acquire(ctx, 2)
		require.NotNil(t, other)
		other()
		releases[0]()
		releases[0]() // repeated cleanup must not free another slot
		synctest.Wait()
		require.Len(t, next, 1)
		fourth := <-next
		require.NotNil(t, fourth)
		fourth()
		releases[1]()
		releases[2]()
		require.Empty(t, l.users)
	})
}

// A full burst can drain in waves without dropping the last 14 searches
// just because the old 3*12 boundary was crossed.
func TestAlphaSearchLimiterSeparateCapacity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newAlphaSearchLimiter(config.AlphaSearchConfig{
			MaxConcurrentPerUser: 12, MaxInflightPerUser: 50, WaitTimeoutSeconds: 15,
		})
		ctx := t.Context()
		done := make(chan func(), 50)
		for range 50 {
			go func() { done <- l.acquire(ctx, 1) }()
		}
		synctest.Wait()
		require.Len(t, done, 12)
		require.Nil(t, l.acquire(ctx, 1))
		for remaining := 50; remaining > 0; remaining-- {
			release := <-done
			require.NotNil(t, release)
			release()
			synctest.Wait()
			require.Len(t, done, min(remaining-1, 12))
		}
		require.Empty(t, l.users)
	})
}

func TestAlphaSearchLimiterBoundsAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newAlphaSearchLimiter(config.AlphaSearchConfig{MaxConcurrentPerUser: 1, WaitTimeoutSeconds: 15})
		ctx := t.Context()
		release := l.acquire(ctx, 1)
		require.NotNil(t, release)
		cancelCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		done := make(chan func(), 2)
		go func() { done <- l.acquire(cancelCtx, 1) }()
		go func() { done <- l.acquire(ctx, 1) }()
		synctest.Wait()
		start := time.Now()
		require.Nil(t, l.acquire(ctx, 1)) // full queue rejects immediately
		require.Zero(t, time.Since(start))
		cancel()
		synctest.Wait()
		require.Len(t, done, 1)
		require.Nil(t, <-done)
		require.Nil(t, <-done)
		require.Equal(t, 15*time.Second, time.Since(start))
		release()
		require.Empty(t, l.users)
	})
}
