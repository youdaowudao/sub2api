//go:build unit

package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

type snapshotHydrationCache struct {
	snapshot []*Account
	accounts map[int64]*Account
}

func (c *snapshotHydrationCache) GetSnapshot(ctx context.Context, bucket SchedulerBucket) ([]*Account, bool, error) {
	return c.snapshot, true, nil
}

func (c *snapshotHydrationCache) CaptureBucketWriteToken(ctx context.Context, bucket SchedulerBucket) (SchedulerBucketWriteToken, error) {
	return SchedulerBucketWriteToken{Bucket: bucket, Epoch: 1}, nil
}

func (c *snapshotHydrationCache) SetSnapshot(ctx context.Context, bucket SchedulerBucket, token SchedulerBucketWriteToken, accounts []Account) error {
	return nil
}

func (c *snapshotHydrationCache) RetireBucket(ctx context.Context, bucket SchedulerBucket) error {
	return nil
}

func (c *snapshotHydrationCache) ReopenBucket(ctx context.Context, bucket SchedulerBucket) (SchedulerBucketWriteToken, error) {
	return SchedulerBucketWriteToken{Bucket: bucket, Epoch: 1}, nil
}

func (c *snapshotHydrationCache) TryAcquireGroupLifecycleLease(context.Context, int64, time.Duration) (SchedulerGroupLifecycleLease, bool, error) {
	return SchedulerGroupLifecycleLease{}, false, nil
}

func (c *snapshotHydrationCache) ReleaseGroupLifecycleLease(context.Context, SchedulerGroupLifecycleLease) error {
	return nil
}

func (c *snapshotHydrationCache) GetAccount(ctx context.Context, accountID int64) (*Account, error) {
	if c.accounts == nil {
		return nil, nil
	}
	return c.accounts[accountID], nil
}

func (c *snapshotHydrationCache) SetAccount(ctx context.Context, account *Account) error {
	return nil
}

func (c *snapshotHydrationCache) DeleteAccount(ctx context.Context, accountID int64) error {
	return nil
}

func (c *snapshotHydrationCache) UpdateLastUsed(ctx context.Context, updates map[int64]time.Time) error {
	return nil
}

func (c *snapshotHydrationCache) TryLockBucket(ctx context.Context, bucket SchedulerBucket, ttl time.Duration) (bool, error) {
	return true, nil
}

func (c *snapshotHydrationCache) UnlockBucket(ctx context.Context, bucket SchedulerBucket) error {
	return nil
}

func (c *snapshotHydrationCache) ListBuckets(ctx context.Context) ([]SchedulerBucket, error) {
	return nil, nil
}

func (c *snapshotHydrationCache) GetOutboxWatermark(ctx context.Context) (int64, error) {
	return 0, nil
}

func (c *snapshotHydrationCache) SetOutboxWatermark(ctx context.Context, id int64) error {
	return nil
}

func TestOpenAISelectAccountWithLoadAwareness_HydratesSelectedAccountFromSchedulerSnapshot(t *testing.T) {
	cache := &snapshotHydrationCache{
		snapshot: []*Account{
			{
				ID:          1,
				Platform:    PlatformOpenAI,
				Type:        AccountTypeAPIKey,
				Status:      StatusActive,
				Schedulable: true,
				Concurrency: 1,
				Priority:    1,
				Credentials: map[string]any{
					"model_mapping": map[string]any{
						"gpt-4": "gpt-4",
					},
				},
			},
		},
		accounts: map[int64]*Account{
			1: {
				ID:          1,
				Platform:    PlatformOpenAI,
				Type:        AccountTypeAPIKey,
				Status:      StatusActive,
				Schedulable: true,
				Concurrency: 1,
				Priority:    1,
				Credentials: map[string]any{
					"api_key":       "sk-live",
					"model_mapping": map[string]any{"gpt-4": "gpt-4"},
				},
			},
		},
	}

	schedulerSnapshot := NewSchedulerSnapshotService(cache, nil, nil, nil, nil)
	groupID := int64(2)
	svc := &OpenAIGatewayService{
		schedulerSnapshot: schedulerSnapshot,
		cache:             &stubGatewayCache{},
	}

	selection, err := svc.SelectAccountWithLoadAwareness(context.Background(), &groupID, "", "gpt-4", nil)
	if err != nil {
		t.Fatalf("SelectAccountWithLoadAwareness error: %v", err)
	}
	if selection == nil || selection.Account == nil {
		t.Fatalf("expected selected account")
	}
	if got := selection.Account.GetOpenAIApiKey(); got != "sk-live" {
		t.Fatalf("expected hydrated api key, got %q", got)
	}
}

func TestOpenAINewAcquiredSelectionResult_ReleasesSlotWhenHydrationFails(t *testing.T) {
	cache := &snapshotHydrationCache{
		accounts: map[int64]*Account{},
	}
	schedulerSnapshot := NewSchedulerSnapshotService(cache, nil, stubOpenAIAccountRepo{}, nil, nil)
	svc := &OpenAIGatewayService{
		schedulerSnapshot: schedulerSnapshot,
	}
	releaseCalls := 0

	selection, err := svc.newAcquiredSelectionResult(context.Background(), &Account{ID: 1001}, "", func() {
		releaseCalls++
	})

	if err == nil {
		t.Fatalf("expected hydration error")
	}
	if selection != nil {
		t.Fatalf("expected nil selection on hydration error")
	}
	if releaseCalls != 1 {
		t.Fatalf("expected release to be called once, got %d", releaseCalls)
	}
}

func TestGatewaySelectAccountWithLoadAwareness_HydratesSelectedAccountFromSchedulerSnapshot(t *testing.T) {
	cache := &snapshotHydrationCache{
		snapshot: []*Account{
			{
				ID:          9,
				Platform:    PlatformAnthropic,
				Type:        AccountTypeAPIKey,
				Status:      StatusActive,
				Schedulable: true,
				Concurrency: 1,
				Priority:    1,
			},
		},
		accounts: map[int64]*Account{
			9: {
				ID:          9,
				Platform:    PlatformAnthropic,
				Type:        AccountTypeAPIKey,
				Status:      StatusActive,
				Schedulable: true,
				Concurrency: 1,
				Priority:    1,
				Credentials: map[string]any{
					"api_key": "anthropic-live-key",
				},
			},
		},
	}

	schedulerSnapshot := NewSchedulerSnapshotService(cache, nil, nil, nil, nil)
	svc := &GatewayService{
		schedulerSnapshot: schedulerSnapshot,
		cache:             &mockGatewayCacheForPlatform{},
		cfg:               testConfig(),
	}

	result, err := svc.SelectAccountWithLoadAwareness(context.Background(), nil, "", "claude-3-5-sonnet-20241022", nil, "", 0)
	if err != nil {
		t.Fatalf("SelectAccountWithLoadAwareness error: %v", err)
	}
	if result == nil || result.Account == nil {
		t.Fatalf("expected selected account")
	}
	if got := result.Account.GetCredential("api_key"); got != "anthropic-live-key" {
		t.Fatalf("expected hydrated api key, got %q", got)
	}
}

func TestGatewaySelectAccountWithLoadAwareness_SkipsAntigravityGeminiFamilyRateLimitedSnapshot(t *testing.T) {
	resetAt := time.Now().Add(10 * time.Minute).Format(time.RFC3339)
	cache := &snapshotHydrationCache{
		snapshot: []*Account{
			{
				ID:          1,
				Platform:    PlatformAntigravity,
				Type:        AccountTypeOAuth,
				Status:      StatusActive,
				Schedulable: true,
				Concurrency: 1,
				Priority:    1,
				AccountGroups: []AccountGroup{
					{AccountID: 1, GroupID: 22},
				},
				GroupIDs: []int64{22},
				Extra: map[string]any{
					"mixed_scheduling": true,
					modelRateLimitsKey: map[string]any{
						antigravityGeminiModelRateLimitKey: map[string]any{
							"rate_limit_reset_at": resetAt,
						},
					},
				},
			},
			{
				ID:          2,
				Platform:    PlatformAntigravity,
				Type:        AccountTypeOAuth,
				Status:      StatusActive,
				Schedulable: true,
				Concurrency: 1,
				Priority:    2,
				AccountGroups: []AccountGroup{
					{AccountID: 2, GroupID: 22},
				},
				GroupIDs: []int64{22},
				Extra: map[string]any{
					"mixed_scheduling": true,
				},
			},
		},
		accounts: map[int64]*Account{
			1: {ID: 1, Platform: PlatformAntigravity, Type: AccountTypeOAuth},
			2: {ID: 2, Platform: PlatformAntigravity, Type: AccountTypeOAuth},
		},
	}
	groupID := int64(22)
	svc := &GatewayService{
		schedulerSnapshot: NewSchedulerSnapshotService(cache, nil, nil, nil, nil),
		groupRepo: &mockGroupRepoForGateway{
			groups: map[int64]*Group{
				groupID: {
					ID:       groupID,
					Platform: PlatformGemini,
					Status:   StatusActive,
					Hydrated: true,
				},
			},
		},
		concurrencyService: NewConcurrencyService(&mockConcurrencyCache{}),
		cfg: &config.Config{
			Gateway: config.GatewayConfig{
				Scheduling: config.GatewaySchedulingConfig{
					LoadBatchEnabled:         true,
					StickySessionMaxWaiting:  3,
					StickySessionWaitTimeout: time.Second,
					FallbackWaitTimeout:      time.Second,
					FallbackMaxWaiting:       10,
				},
			},
		},
	}

	result, err := svc.SelectAccountWithLoadAwareness(context.Background(), &groupID, "", "gemini-3-flash-preview", nil, "", 0)
	if err != nil {
		t.Fatalf("SelectAccountWithLoadAwareness error: %v", err)
	}
	if result == nil || result.Account == nil {
		t.Fatalf("expected selected account")
	}
	if result.Account.ID != 2 {
		t.Fatalf("expected scheduler to skip Gemini-family limited antigravity account 1, got %d", result.Account.ID)
	}
}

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

	// The pause applies only to the same-name saved entry, not aliases or
	// model-less public directory selection.
	account, err = svc.SelectAccountForModel(context.Background(), nil, "", "alias")
	if err != nil || account != paused || cache.reads != 2 {
		t.Fatalf("non-identity selection changed: selected=%t err=%v reads=%d", account != nil, err, cache.reads)
	}
	account, err = svc.SelectAccountForModelsEndpoints(context.Background(), nil)
	if err != nil || account != paused || cache.reads != 3 {
		t.Fatalf("model-less directory selection changed: selected=%t err=%v reads=%d", account != nil, err, cache.reads)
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
