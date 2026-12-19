//go:build !red_old

package handler

import (
	"context"
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// ForceCacheBillingFor — 最终服务账号与粘性绑定账号 (#9298)
// ---------------------------------------------------------------------------

func TestFailoverState_ForceCacheBillingFor(t *testing.T) {
	const boundID, otherID = int64(100), int64(200)

	t.Run("切换后回到原绑定账号时不强制缓存计费", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, true)
		fs.SetBoundAccountID(boundID)

		// 绑定 A 时先调度到 B，B 返回 429 → 切换回 A。
		err := newTestFailoverErr(http.StatusTooManyRequests, false, false)
		require.Equal(t, FailoverContinue, fs.HandleFailoverError(context.Background(), mock, otherID, "anthropic", maxSameAccountRetries, err))

		require.True(t, fs.ForceCacheBilling)
		require.False(t, fs.ForceCacheBillingFor(boundID), "原绑定账号的上游 usage 已反映真实缓存命中")
	})

	t.Run("原绑定账号失败后由其他账号完成时仍强制缓存计费", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, true)
		fs.SetBoundAccountID(boundID)

		err := newTestFailoverErr(500, false, false)
		require.Equal(t, FailoverContinue, fs.HandleFailoverError(context.Background(), mock, boundID, "anthropic", maxSameAccountRetries, err))

		require.True(t, fs.ForceCacheBillingFor(otherID))
	})

	t.Run("显式标记在回到原绑定账号时同样不强制", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, true)
		fs.SetBoundAccountID(boundID)

		err := newTestFailoverErr(503, false, true)
		fs.HandleFailoverError(context.Background(), mock, otherID, service.PlatformAntigravity, maxSameAccountRetries, err)

		require.False(t, fs.ForceCacheBillingFor(boundID))
		require.True(t, fs.ForceCacheBillingFor(otherID))
	})

	t.Run("无绑定会话时保持原行为", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, false)
		fs.SetBoundAccountID(boundID) // hasBoundSession=false 时忽略

		err := newTestFailoverErr(500, false, true)
		fs.HandleFailoverError(context.Background(), mock, otherID, "openai", maxSameAccountRetries, err)

		require.True(t, fs.ForceCacheBillingFor(boundID))
		require.True(t, fs.ForceCacheBillingFor(otherID))
	})

	t.Run("未记录绑定账号ID时保持原行为", func(t *testing.T) {
		mock := &mockTempUnscheduler{}
		fs := NewFailoverState(3, true)

		err := newTestFailoverErr(500, false, false)
		fs.HandleFailoverError(context.Background(), mock, otherID, "openai", maxSameAccountRetries, err)

		require.True(t, fs.ForceCacheBillingFor(boundID))
	})

	t.Run("未触发强制缓存计费时任何账号都不强制", func(t *testing.T) {
		fs := NewFailoverState(3, true)
		fs.SetBoundAccountID(boundID)

		require.False(t, fs.ForceCacheBillingFor(boundID))
		require.False(t, fs.ForceCacheBillingFor(otherID))
	})
}
