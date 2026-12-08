//go:build unit && !red_old

package handler

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
)

func TestBatch4WSRetryWaitFailureStopsBeforeResend(t *testing.T) {
	previousWait := openAIWSUserSlotWait
	openAIWSUserSlotWait = 250 * time.Millisecond
	t.Cleanup(func() { openAIWSUserSlotWait = previousWait })
	for _, kind := range []string{"queue_full", "timeout", "cancelled", "acquire_error"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cache := &batch4WSWaitCache{queueFull: kind == "queue_full", queued: make(chan struct{}, 1)}
			if kind == "acquire_error" {
				cache.acquireErrorAt = 2
			}
			done := make(chan struct{})
			url, sent := batch4NewOpenAIWSUserSlotTestServer(t, func(attempt int32) bool { return attempt == 1 }, batch4WSOptions{capacityFirst: true, waitCache: cache, ctx: ctx, done: done})
			conn := batch4DialOpenAIWSUserSlotTestClient(t, url)
			batch4WriteOpenAIWSUserSlotTestMessage(t, conn, `{"type":"response.create","model":"gpt-5.1","input":[{"role":"user","content":"retry must wait"}]}`)
			if kind == "cancelled" {
				select {
				case <-cache.queued:
					cancel()
				case <-time.After(3 * time.Second):
					t.Fatal("retry did not enter wait queue")
				}
			}
			_, err := batch4ReadOpenAIWSUserSlotTestEvent(conn)
			want := coderws.StatusTryAgainLater
			if kind == "acquire_error" {
				want = coderws.StatusInternalError
			}
			require.Equal(t, want, coderws.CloseStatus(err), "%v", err)
			require.Equal(t, int32(1), sent.Load(), "failed reacquire must not resend upstream")
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("handler did not finish")
			}
			require.Equal(t, int32(1), atomic.LoadInt32(&cache.releaseUserCalled))
			expectedDequeues := int32(1)
			if kind == "queue_full" || kind == "acquire_error" {
				expectedDequeues = 0
			}
			require.Equal(t, expectedDequeues, cache.dequeueCalls.Load())
		})
	}
}
