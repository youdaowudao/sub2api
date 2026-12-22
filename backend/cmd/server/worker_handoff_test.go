//go:build unit && !red_old

package main

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestWorkerHandoffRetriesOnlyFailedSteps(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := [3]int{}
		notice := make(chan struct{})
		start := time.Now()
		stop := startWorkerHandoff(notice, func(ctx context.Context) {
			reloadHandoff(ctx, []func(context.Context) error{
				func(context.Context) error {
					calls[0]++
					return nil
				},
				func(context.Context) error {
					calls[1]++
					if calls[1] < 3 {
						return errors.New("temporary settings failure")
					}
					return nil
				},
				func(context.Context) error {
					calls[2]++
					return nil
				},
			})
		})
		defer stop()
		synctest.Wait()
		require.Equal(t, [3]int{}, calls)
		close(notice)
		time.Sleep(4 * time.Second)
		synctest.Wait()
		require.Equal(t, [3]int{1, 3, 1}, calls)
		require.Equal(t, 4*time.Second, time.Since(start))
		time.Sleep(time.Hour)
		synctest.Wait()
		require.Equal(t, [3]int{1, 3, 1}, calls)
	})
}

func TestWorkerHandoffColdStartAndDrainDoNotRefresh(t *testing.T) {
	ctx := make(chan struct{})
	calls := 0
	handler := func(context.Context) { calls++ }
	startWorkerHandoff(nil, handler)()
	stop := startWorkerHandoff(ctx, handler)
	stop()
	close(ctx)
	require.Zero(t, calls)
}
