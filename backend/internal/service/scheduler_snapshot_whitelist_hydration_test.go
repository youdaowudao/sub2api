//go:build unit && !red_old

package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

// Candidate projection and the successive full-account reads intentionally
// diverge, reproducing a pause propagated during one request's selection.
type whitelistHydrationSequenceCache struct {
	snapshotHydrationCache
	reads     int
	fullReads []*Account
}

func (c *whitelistHydrationSequenceCache) GetAccount(_ context.Context, accountID int64) (*Account, error) {
	if len(c.fullReads) == 0 {
		return nil, nil
	}
	index := c.reads
	if index >= len(c.fullReads) {
		index = len(c.fullReads) - 1
	}
	c.reads++
	account := c.fullReads[index]
	if account.ID != accountID {
		return nil, nil
	}
	return account, nil
}

type whitelistHydrationSlots struct {
	mockConcurrencyCache
	releases int
}

func (s *whitelistHydrationSlots) ReleaseAccountSlot(context.Context, int64, string) error {
	s.releases++
	return nil
}

func whitelistHydrationAccounts(platform, model string) (candidate, paused *Account) {
	candidate = &Account{
		ID: 1, Platform: platform, Type: AccountTypeAPIKey,
		Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 1,
		Credentials: map[string]any{"model_mapping": map[string]any{model: model, "alias": model}},
	}
	fresh := *candidate
	fresh.Extra = map[string]any{
		"scheduled_whitelist_test": map[string]any{
			"paused": map[string]any{model: map[string]any{"plan_id": 1}},
		},
	}
	return candidate, &fresh
}

func TestGatewayScheduledWhitelistPauseAtHydration(t *testing.T) {
	const model = "claude-3-5-sonnet-20241022"
	candidate, paused := whitelistHydrationAccounts(PlatformAnthropic, model)

	t.Run("legacy direct selection", func(t *testing.T) {
		cache := &whitelistHydrationSequenceCache{
			snapshotHydrationCache: snapshotHydrationCache{snapshot: []*Account{candidate}},
			fullReads:              []*Account{paused},
		}
		svc := &GatewayService{
			schedulerSnapshot: NewSchedulerSnapshotService(cache, nil, nil, nil, nil),
			cache:             &mockGatewayCacheForPlatform{},
			cfg:               testConfig(),
		}
		account, err := svc.SelectAccountForModelWithExclusions(context.Background(), nil, "", model, nil)
		if !errors.Is(err, ErrNoAvailableAccounts) || account != nil || cache.reads != 1 {
			t.Fatalf("paused full account admitted or hydration repeated: selected=%t err=%v reads=%d", account != nil, err, cache.reads)
		}
	})

	for _, batch := range []bool{false, true} {
		t.Run(fmt.Sprintf("load_batch=%t", batch), func(t *testing.T) {
			reads := []*Account{candidate, paused} // legacy path has two existing hydrations
			if batch {
				reads = []*Account{paused} // load-aware path hydrates after acquire
			}
			cache := &whitelistHydrationSequenceCache{
				snapshotHydrationCache: snapshotHydrationCache{snapshot: []*Account{candidate}},
				fullReads:              reads,
			}
			slots := &whitelistHydrationSlots{}
			cfg := testConfig()
			cfg.Gateway.Scheduling.LoadBatchEnabled = batch
			svc := &GatewayService{
				schedulerSnapshot:  NewSchedulerSnapshotService(cache, nil, nil, nil, nil),
				cache:              &mockGatewayCacheForPlatform{},
				cfg:                cfg,
				concurrencyService: NewConcurrencyService(slots),
			}
			selection, err := svc.SelectAccountWithLoadAwareness(context.Background(), nil, "", model, nil, "", 0)
			if !errors.Is(err, ErrNoAvailableAccounts) || selection != nil {
				t.Fatalf("paused full account admitted: selected=%t err=%v", selection != nil, err)
			}
			if slots.acquireAccountCalls != 1 || slots.releases != 1 || cache.reads != len(reads) {
				t.Fatalf("expected existing slot lifecycle/hydration count: acquire=%d release=%d reads=%d", slots.acquireAccountCalls, slots.releases, cache.reads)
			}
		})
	}
}

func TestOpenAIScheduledWhitelistPauseAtHydrationWithoutProfitGate(t *testing.T) {
	const model = "gpt-4"
	candidate, paused := whitelistHydrationAccounts(PlatformOpenAI, model)
	t.Run("legacy direct selection", func(t *testing.T) {
		cache := &whitelistHydrationSequenceCache{
			snapshotHydrationCache: snapshotHydrationCache{snapshot: []*Account{candidate}},
			fullReads:              []*Account{candidate, paused}, // candidate recheck then hydration
		}
		svc := &OpenAIGatewayService{
			schedulerSnapshot: NewSchedulerSnapshotService(cache, nil, nil, nil, nil),
			cache:             &stubGatewayCache{},
			cfg:               testConfig(),
		}
		account, err := svc.SelectAccountForModelWithExclusions(context.Background(), nil, "", model, nil)
		if !errors.Is(err, ErrNoAvailableAccounts) || account != nil || cache.reads != 2 {
			t.Fatalf("paused full account admitted or hydration repeated: selected=%t err=%v reads=%d", account != nil, err, cache.reads)
		}
	})
	t.Run("last read after acquisition", func(t *testing.T) {
		cache := &whitelistHydrationSequenceCache{
			snapshotHydrationCache: snapshotHydrationCache{snapshot: []*Account{candidate}},
			fullReads:              []*Account{candidate, candidate, paused},
		}
		slots := &whitelistHydrationSlots{}
		svc := &OpenAIGatewayService{
			schedulerSnapshot:  NewSchedulerSnapshotService(cache, nil, nil, nil, nil),
			cache:              &stubGatewayCache{},
			cfg:                testConfig(),
			concurrencyService: NewConcurrencyService(slots),
		}
		selection, err := svc.SelectAccountWithLoadAwareness(context.Background(), nil, "", model, nil)
		if !errors.Is(err, ErrNoAvailableAccounts) || selection != nil {
			t.Fatalf("paused full account admitted: selected=%t err=%v", selection != nil, err)
		}
		if slots.acquireAccountCalls != 1 || slots.releases != 1 || cache.reads != 3 {
			t.Fatalf("expected existing slot lifecycle/hydration count: acquire=%d release=%d reads=%d", slots.acquireAccountCalls, slots.releases, cache.reads)
		}
	})
}

func TestGeminiScheduledWhitelistPauseAtHydration(t *testing.T) {
	const model = "gemini-2.5-pro"
	candidate, paused := whitelistHydrationAccounts(PlatformGemini, model)
	cache := &whitelistHydrationSequenceCache{
		snapshotHydrationCache: snapshotHydrationCache{snapshot: []*Account{candidate}},
		fullReads:              []*Account{paused},
	}
	svc := &GeminiMessagesCompatService{
		schedulerSnapshot: NewSchedulerSnapshotService(cache, nil, nil, nil, nil),
		cache:             &mockGatewayCacheForPlatform{},
		cfg:               testConfig(),
	}
	account, err := svc.SelectAccountForModelWithExclusions(context.Background(), nil, "", model, nil)
	if !errors.Is(err, ErrNoAvailableAccounts) || account != nil || cache.reads != 1 {
		t.Fatalf("paused full Gemini account admitted or hydration repeated: selected=%t err=%v reads=%d", account != nil, err, cache.reads)
	}

	// The pause applies to the same-name saved entry. The alias remains eligible.
	account, err = svc.SelectAccountForModel(context.Background(), nil, "", "alias")
	if err != nil || account != paused || cache.reads != 2 {
		t.Fatalf("non-identity selection changed: selected=%t err=%v reads=%d", account != nil, err, cache.reads)
	}
	account, err = svc.SelectAccountForModelsEndpoints(context.Background(), nil)
	if err == nil || account != nil || cache.reads != 2 {
		t.Fatalf("mapped Gemini account should be skipped before directory hydration: selected=%t err=%v reads=%d", account != nil, err, cache.reads)
	}

	directoryCandidate := &Account{
		ID: 2, Platform: PlatformGemini, Type: AccountTypeAPIKey,
		Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 1,
	}
	directoryAccount := *directoryCandidate
	directoryAccount.Credentials = map[string]any{"api_key": "test-api-key"}
	directoryCache := &whitelistHydrationSequenceCache{
		snapshotHydrationCache: snapshotHydrationCache{snapshot: []*Account{directoryCandidate}},
		fullReads:              []*Account{&directoryAccount},
	}
	directorySvc := &GeminiMessagesCompatService{
		schedulerSnapshot: NewSchedulerSnapshotService(directoryCache, nil, nil, nil, nil),
		cache:             &mockGatewayCacheForPlatform{},
		cfg:               testConfig(),
	}
	account, err = directorySvc.SelectAccountForModelsEndpoints(context.Background(), nil)
	if err != nil || account != &directoryAccount || directoryCache.reads != 1 {
		t.Fatalf("unmapped Gemini account should hydrate once for the directory: selected=%t err=%v reads=%d", account == &directoryAccount, err, directoryCache.reads)
	}
}

func TestGatewayScheduledWhitelistPauseAlreadyProjectedUsesAnotherAccount(t *testing.T) {
	const model = "claude-3-5-sonnet-20241022"
	candidate, paused := whitelistHydrationAccounts(PlatformAnthropic, model)
	healthy := *candidate
	healthy.ID = 2
	healthy.Priority = 2
	cache := &whitelistHydrationSequenceCache{
		snapshotHydrationCache: snapshotHydrationCache{snapshot: []*Account{paused, &healthy}},
		fullReads:              []*Account{&healthy},
	}
	svc := &GatewayService{
		schedulerSnapshot: NewSchedulerSnapshotService(cache, nil, nil, nil, nil),
		cache:             &mockGatewayCacheForPlatform{},
		cfg:               testConfig(),
	}
	account, err := svc.SelectAccountForModelWithExclusions(context.Background(), nil, "", model, nil)
	if err != nil || account == nil || account.ID != healthy.ID || cache.reads != 1 {
		t.Fatalf("already-paused candidate must be skipped by original selection: selected=%t err=%v reads=%d", account != nil, err, cache.reads)
	}
}
