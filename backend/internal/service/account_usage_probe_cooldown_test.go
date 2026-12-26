//go:build !red_old

package service

import (
	"testing"
	"time"
)

func TestShouldProbeOpenAICodexSnapshot_CooldownAndForceIsolation(t *testing.T) {
	t.Parallel()

	svc := &AccountUsageService{cache: NewUsageCache()}
	base := time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC)

	// 1. Initial passive probe is allowed, then throttled for openAIProbeCacheTTL.
	if !svc.shouldProbeOpenAICodexSnapshot(101, base, false) {
		t.Fatal("expected initial non-forced probe to be allowed")
	}
	if svc.shouldProbeOpenAICodexSnapshot(101, base.Add(openAIProbeCacheTTL-time.Second), false) {
		t.Fatal("expected non-forced probe within openAIProbeCacheTTL to be throttled")
	}

	// 2. An explicit manual force refresh right after a non-forced probe is still allowed.
	forceAt := base.Add(5 * time.Second)
	if !svc.shouldProbeOpenAICodexSnapshot(101, forceAt, true) {
		t.Fatal("expected manual force probe after non-forced probe to be allowed")
	}

	// 3. Rapid repeated force=true probes within openAIForceProbeCooldown are throttled
	//    (prevents stale/buggy clients from looping synthetic upstream probes every few seconds).
	if svc.shouldProbeOpenAICodexSnapshot(101, forceAt.Add(openAIForceProbeCooldown-time.Second), true) {
		t.Fatal("expected repeated force probe within cooldown to be throttled")
	}

	// 4. Non-forced probe stays throttled relative to the force probe timestamp.
	if svc.shouldProbeOpenAICodexSnapshot(101, forceAt.Add(openAIProbeCacheTTL-time.Second), false) {
		t.Fatal("expected non-forced probe within TTL after force probe to be throttled")
	}

	// 5. After openAIForceProbeCooldown elapses, another explicit force probe is allowed.
	if !svc.shouldProbeOpenAICodexSnapshot(101, forceAt.Add(openAIForceProbeCooldown), true) {
		t.Fatal("expected force probe after cooldown to be allowed")
	}

	// 6. After openAIProbeCacheTTL elapses from the last probe, non-forced probe is allowed again.
	if !svc.shouldProbeOpenAICodexSnapshot(101, forceAt.Add(openAIForceProbeCooldown+openAIProbeCacheTTL), false) {
		t.Fatal("expected non-forced probe after TTL to be allowed")
	}
}
