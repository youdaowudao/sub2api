//go:build !red_old

package service

import (
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/stretchr/testify/require"
)

func TestImageRequestAuditMemoryFollowsObserveQueue(t *testing.T) {
	cfg := defaultContentModerationConfig()
	cfg.Enabled = true
	cfg.Mode = ContentModerationModeObserve
	cfg.APIKeys = []string{"synthetic-fixture"}
	cfg.QueueSize = 1
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	svc := &ContentModerationService{
		settingRepo: &contentModerationTestSettingRepo{values: map[string]string{
			SettingKeyRiskControlEnabled:      "true",
			SettingKeyContentModerationConfig: string(raw),
		}},
		repo:       &contentModerationTestRepo{},
		asyncQueue: make(chan contentModerationTask, 1),
		stopCh:     make(chan struct{}),
	}
	t.Cleanup(svc.Stop)
	input := ContentModerationCheckInput{Protocol: ContentModerationProtocolOpenAIImages,
		Body: []byte(`{"prompt":"edit the leaf","images":[{"image_url":"data:image/png;base64,aW1hZ2U="}]}`)}
	budget := httputil.NewBodyMemoryBudget(1 << 20)
	ctx, release := httputil.WithRequestBodyMemoryBudget(context.Background(), budget)
	defer release()
	ctx, memory := httputil.WithImageRequestAuditMemory(ctx)
	decision, err := svc.Check(ctx, input)
	require.NoError(t, err)
	require.True(t, decision.Allowed)
	require.False(t, memory.Exhausted())
	require.Equal(t, int64(1), svc.asyncEnqueued.Load())
	reserved := budget.Snapshot().Used
	require.Positive(t, reserved, "the job still retains extracted image data")
	queued := <-svc.asyncQueue
	svc.asyncQueue <- queued
	require.Empty(t, queued.input.Body)
	require.Equal(t, []string{"data:image/png;base64,aW1hZ2U="}, queued.content.Images)

	_, err = svc.Check(ctx, input)
	require.NoError(t, err)
	require.Equal(t, int64(1), svc.asyncDropped.Load())
	require.Equal(t, reserved, budget.Snapshot().Used, "the dropped job must release its workspace")
	release()
	require.Equal(t, reserved, budget.Snapshot().Used, "the submission may return before observation")
	svc.Stop()
	require.Zero(t, budget.Snapshot().Used)
}

func TestModerationTextNormalizationKeepsSemanticsWithoutFieldSlices(t *testing.T) {
	for _, text := range []string{"", " A  B ", "ascii then unicode\u3000词", "a\tb\u00a0c\vZ", "a\xff  b"} {
		require.Equal(t, strings.Join(strings.Fields(text), " "), normalizeContentModerationText(text))
	}
	text := strings.Repeat("a ", 120000) + "词"
	var actual string
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	actual = normalizeContentModerationText(text)
	runtime.ReadMemStats(&after)
	require.Equal(t, text, actual)
	require.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(len(text)), "normalization must not allocate per word")
}
