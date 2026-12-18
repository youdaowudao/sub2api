//go:build unit

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func newLegacySchedulerDecisionTestAccounts(groupID int64, secondWSEnabled bool) []Account {
	return []Account{
		{
			ID: 38101, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
			Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 0,
			GroupIDs: []int64{groupID},
			Extra:    map[string]any{"openai_apikey_responses_websockets_v2_enabled": true},
		},
		{
			ID: 38102, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
			Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 5,
			GroupIDs: []int64{groupID},
			Extra:    map[string]any{"openai_apikey_responses_websockets_v2_enabled": secondWSEnabled},
		},
	}
}

func newLegacySchedulerDecisionTestService(accounts []Account, loadBatch bool, concurrency ConcurrencyCache) *OpenAIGatewayService {
	cfg := newSchedulerTestOpenAIWSV2Config()
	cfg.Gateway.Scheduling.LoadBatchEnabled = loadBatch
	return &OpenAIGatewayService{
		accountRepo:        schedulerTestOpenAIAccountRepo{accounts: accounts},
		cache:              &schedulerTestGatewayCache{},
		cfg:                cfg,
		concurrencyService: NewConcurrencyService(concurrency),
	}
}

func releaseLegacySchedulerDecisionSelection(selection *AccountSelectionResult) {
	if selection != nil && selection.ReleaseFunc != nil {
		selection.ReleaseFunc()
	}
}

func TestLegacySchedulerDecision_StickySessionLayer(t *testing.T) {
	resetOpenAIAdvancedSchedulerSettingCacheForTest()
	ctx := context.Background()
	groupID := int64(38100)
	for _, loadBatch := range []bool{true, false} {
		name := "load_batch"
		if !loadBatch {
			name = "priority_lru"
		}
		t.Run(name, func(t *testing.T) {
			svc := newLegacySchedulerDecisionTestService(newLegacySchedulerDecisionTestAccounts(groupID, true), loadBatch, schedulerTestConcurrencyCache{})
			sessionHash := "legacy-sticky-session"
			require.NoError(t, svc.setStickySessionAccountID(ctx, &groupID, sessionHash, 38102, time.Hour))

			selection, decision, err := svc.SelectAccountWithSchedulerForCapability(
				ctx, &groupID, "", sessionHash, "gpt-5.1", nil,
				OpenAIUpstreamTransportAny, OpenAIEndpointCapabilityChatCompletions, false, false, true,
			)
			require.NoError(t, err)
			require.NotNil(t, selection)
			require.NotNil(t, selection.Account)
			releaseLegacySchedulerDecisionSelection(selection)
			require.Equal(t, int64(38102), selection.Account.ID, "sticky binding must win over priority order")
			require.Equal(t, openAIAccountScheduleLayerSessionSticky, decision.Layer)
			require.True(t, decision.StickySessionHit)
			require.False(t, decision.StickyPreviousHit)
			require.Equal(t, int64(38102), decision.SelectedAccountID)
			require.Equal(t, AccountTypeAPIKey, decision.SelectedAccountType)

			selection, decision, err = svc.SelectAccountWithSchedulerForCapability(
				ctx, &groupID, "", "", "gpt-5.1", nil,
				OpenAIUpstreamTransportAny, OpenAIEndpointCapabilityChatCompletions, false, false, true,
			)
			require.NoError(t, err)
			require.NotNil(t, selection)
			require.NotNil(t, selection.Account)
			releaseLegacySchedulerDecisionSelection(selection)
			require.Equal(t, int64(38101), selection.Account.ID)
			require.Equal(t, openAIAccountScheduleLayerLoadBalance, decision.Layer)
			require.False(t, decision.StickySessionHit)
			require.Equal(t, int64(38101), decision.SelectedAccountID)
		})
	}
}

func TestLegacySchedulerDecision_WebSocketProbePreservesHTTPBinding(t *testing.T) {
	resetOpenAIAdvancedSchedulerSettingCacheForTest()
	ctx := context.Background()
	groupID := int64(38100)
	const session = "codex-session"
	const mode = "openai_oauth_responses_websockets_v2_mode"
	for _, tc := range []struct {
		name    string
		batch   bool
		loadErr error
	}{
		{"load_batch", true, nil},
		{"load_fallback", true, errors.New("load unavailable")},
		{"priority_lru", false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			accounts := newLegacySchedulerDecisionTestAccounts(groupID, false)
			for i := range accounts {
				accounts[i].Type = AccountTypeOAuth
				accounts[i].Extra = map[string]any{mode: OpenAIWSIngressModeOff}
			}
			svc := newLegacySchedulerDecisionTestService(accounts, tc.batch, schedulerTestConcurrencyCache{loadBatchErr: tc.loadErr})
			svc.cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
			selectFor := func(transport OpenAIUpstreamTransport) (*AccountSelectionResult, error) {
				selection, _, err := svc.SelectAccountWithScheduler(ctx, &groupID, "", session, "gpt-6.3-astra", nil, transport, false)
				releaseLegacySchedulerDecisionSelection(selection)
				return selection, err
			}
			_, err := selectFor(OpenAIUpstreamTransportResponsesWebsocketV2Ingress)
			require.Error(t, err)
			require.Empty(t, svc.cache.(*schedulerTestGatewayCache).sessionBindings)

			require.NoError(t, svc.BindStickySession(ctx, &groupID, session, accounts[1].ID))
			for range 3 {
				_, err = selectFor(OpenAIUpstreamTransportResponsesWebsocketV2Ingress)
				require.Error(t, err)
				http, err := selectFor(OpenAIUpstreamTransportHTTPSSE)
				require.NoError(t, err)
				require.Equal(t, accounts[1].ID, http.Account.ID)
			}

			// A successful WS selection must still establish a new binding.
			accounts[0].Extra[mode] = OpenAIWSIngressModeHTTPBridge
			ws, err := selectFor(OpenAIUpstreamTransportResponsesWebsocketV2Ingress)
			require.NoError(t, err)
			require.Equal(t, accounts[0].ID, ws.Account.ID)
			bound, err := svc.getStickySessionAccountID(ctx, &groupID, session)
			require.NoError(t, err)
			require.Equal(t, accounts[0].ID, bound)
		})
	}
}

type legacySnapshotUpdateOnAcquire struct {
	schedulerTestConcurrencyCache
	snapshot *openAISnapshotCacheStub
	updated  *Account
}

func (c legacySnapshotUpdateOnAcquire) AcquireAccountSlot(ctx context.Context, id int64, maxConcurrency int, requestID string) (bool, error) {
	if id == c.updated.ID {
		c.snapshot.accountsByID[id] = c.updated
	}
	return c.schedulerTestConcurrencyCache.AcquireAccountSlot(ctx, id, maxConcurrency, requestID)
}

func TestLegacySchedulerDecision_WebSocketDisabledDuringSlotAcquisition(t *testing.T) {
	resetOpenAIAdvancedSchedulerSettingCacheForTest()
	ctx := context.Background()
	groupID := int64(38100)
	const session = "ws-snapshot-update"
	for _, tc := range []struct {
		name     string
		acquired bool
	}{
		{"acquired", true},
		{"wait_plan", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			accounts := newLegacySchedulerDecisionTestAccounts(groupID, false)
			candidate, sticky := &accounts[0], &accounts[1]
			snapshot := &openAISnapshotCacheStub{
				snapshotAccounts: []*Account{candidate, sticky},
				accountsByID:     map[int64]*Account{candidate.ID: candidate, sticky.ID: sticky},
			}
			updated := *candidate
			updated.Extra = map[string]any{"openai_apikey_responses_websockets_v2_enabled": false}
			var released []int64
			svc := newLegacySchedulerDecisionTestService(accounts, false, legacySnapshotUpdateOnAcquire{
				schedulerTestConcurrencyCache: schedulerTestConcurrencyCache{
					acquireResults: map[int64]bool{candidate.ID: tc.acquired},
					releasedIDs:    &released,
				},
				snapshot: snapshot,
				updated:  &updated,
			})
			svc.schedulerSnapshot = &SchedulerSnapshotService{cache: snapshot, cfg: svc.cfg}
			require.NoError(t, svc.BindStickySession(ctx, &groupID, session, sticky.ID))

			_, _, err := svc.SelectAccountWithScheduler(ctx, &groupID, "", session, "gpt-5.1", nil, OpenAIUpstreamTransportResponsesWebsocketV2Ingress, false)
			require.ErrorIs(t, err, ErrNoAvailableAccounts)
			require.Same(t, &updated, snapshot.accountsByID[candidate.ID])
			if tc.acquired {
				require.Contains(t, released, candidate.ID)
			}
			bound, err := svc.getStickySessionAccountID(ctx, &groupID, session)
			require.NoError(t, err)
			require.Equal(t, sticky.ID, bound)
		})
	}
}
