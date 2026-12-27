package main

import (
	"context"
	"log"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type workerHandoff func(context.Context)

func newWorkerHandoff(settings *service.SettingService, blocks *service.UserAccountBlockService, images *service.ImageStorageSettingService) workerHandoff {
	return func(ctx context.Context) {
		// Storage first so local admissions can resume without waiting for
		// unrelated policy reads. Each successful step is removed from retries.
		reloadHandoff(ctx, []func(context.Context) error{
			images.ReloadAfterPredecessors,
			settings.ReloadPartnerDomains,
			settings.ReloadAfterPredecessors,
			blocks.ReloadAfterPredecessors,
		})
	}
}

func reloadHandoff(ctx context.Context, steps []func(context.Context) error) {
	delay := time.Second
	for len(steps) != 0 && ctx.Err() == nil {
		pending := steps[:0]
		for _, step := range steps {
			if ctx.Err() != nil {
				return
			}
			readCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := step(readCtx)
			cancel()
			if err != nil {
				pending = append(pending, step)
				log.Println("[Server] Worker handoff refresh failed; will retry")
			}
		}
		steps = pending
		if len(steps) == 0 {
			return
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		delay = min(delay*2, 30*time.Second)
	}
}

func startWorkerHandoff(notice <-chan struct{}, handoff workerHandoff) func() {
	if notice == nil || handoff == nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-notice:
			if ctx.Err() == nil {
				handoff(ctx)
			}
		case <-ctx.Done():
		}
	}()
	return func() {
		cancel()
		<-done
	}
}
