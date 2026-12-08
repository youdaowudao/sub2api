//go:build !red_old

package service

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestCollectSelectionFailureStats_ModelRateLimitReasons(t *testing.T) {
	svc := &GatewayService{}
	model := "gpt-5.4"
	resetAt := time.Now().Add(2 * time.Minute).UTC().Format(time.RFC3339)

	accounts := []Account{
		{
			ID:          21,
			Platform:    PlatformOpenAI,
			Status:      StatusActive,
			Schedulable: true,
			Extra:       modelRateLimitExtra(model, resetAt, upstreamModelNotFoundReason),
		},
		{
			ID:          22,
			Platform:    PlatformOpenAI,
			Status:      StatusActive,
			Schedulable: true,
			Extra:       modelRateLimitExtra(model, resetAt, openAIImageRateLimitReason),
		},
		{
			ID:          23,
			Platform:    PlatformOpenAI,
			Status:      StatusActive,
			Schedulable: true,
			Extra:       modelRateLimitExtra(model, resetAt, ""),
		},
		{
			ID:          24,
			Platform:    PlatformOpenAI,
			Status:      StatusActive,
			Schedulable: true,
			Extra:       modelRateLimitExtra(model, resetAt, BuildAccountSchedulingThresholdReason("weekly cap")),
		},
		{
			ID:          25,
			Platform:    PlatformOpenAI,
			Status:      StatusActive,
			Schedulable: true,
			Extra:       modelRateLimitExtra(model, resetAt, BuildTempUnschedReasonPayload("custom_rule", "temporary block")),
		},
	}

	stats := svc.collectSelectionFailureStats(context.Background(), accounts, model, PlatformOpenAI, map[int64]struct{}{}, false)

	if stats.ModelRateLimited != 5 {
		t.Fatalf("model_rate_limited=%d want=5", stats.ModelRateLimited)
	}
	want := map[string]int{
		upstreamModelNotFoundReason:               1,
		openAIImageRateLimitReason:                1,
		modelRateLimitDiagnosticOtherReason:       1,
		modelRateLimitDiagnosticThresholdReason:   1,
		modelRateLimitDiagnosticTempUnschedReason: 1,
	}
	if len(stats.ModelRateLimitedReasons) != len(want) {
		t.Fatalf("reasons=%v want=%v", stats.ModelRateLimitedReasons, want)
	}
	for reason, count := range want {
		if got := stats.ModelRateLimitedReasons[reason]; got != count {
			t.Fatalf("reason %s=%d want=%d (all=%v)", reason, got, count, stats.ModelRateLimitedReasons)
		}
	}
}

func TestNormalizeModelRateLimitDiagnosticReason(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "empty", raw: "", want: modelRateLimitDiagnosticOtherReason},
		{name: "known", raw: upstreamModelNotFoundReason, want: upstreamModelNotFoundReason},
		{name: "known suffix", raw: clinePassLimitReason + ": 7d window used up", want: clinePassLimitReason},
		{name: "threshold json", raw: BuildAccountSchedulingThresholdReason("cap"), want: modelRateLimitDiagnosticThresholdReason},
		{name: "temp unsched json", raw: BuildTempUnschedReasonPayload("custom", "blocked"), want: modelRateLimitDiagnosticTempUnschedReason},
		{name: "unknown", raw: "legacy-free-text", want: modelRateLimitDiagnosticOtherReason},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := normalizeModelRateLimitDiagnosticReason(tc.raw); got != tc.want {
				t.Fatalf("normalize(%q)=%q want=%q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestSummarizeSelectionFailureStats_ReasonBreakdownIsAppended(t *testing.T) {
	stats := selectionFailureStats{
		Total:            3,
		ModelRateLimited: 3,
		ModelRateLimitedReasons: map[string]int{
			upstreamModelNotFoundReason:         2,
			modelRateLimitDiagnosticOtherReason: 1,
		},
	}

	got := summarizeSelectionFailureStats(stats)
	wantPrefix := "total=3 eligible=0 excluded=0 unschedulable=0 platform_filtered=0 model_unsupported=0 model_rate_limited=3 profit_threshold=0 profit_invalid_account_rate=0"
	if !strings.HasPrefix(got, wantPrefix) {
		t.Fatalf("summary=%q want prefix=%q", got, wantPrefix)
	}
	// Deterministic, sorted breakdown appended after the legacy fields.
	wantSuffix := " model_rate_limited_reasons=" + modelRateLimitDiagnosticOtherReason + ":1," + upstreamModelNotFoundReason + ":2"
	if !strings.HasSuffix(got, wantSuffix) {
		t.Fatalf("summary=%q want suffix=%q", got, wantSuffix)
	}
	// The legacy aggregate token is still present for the handler regex.
	if !strings.Contains(got, "model_rate_limited=3") {
		t.Fatalf("summary=%q must keep model_rate_limited=3", got)
	}
}
