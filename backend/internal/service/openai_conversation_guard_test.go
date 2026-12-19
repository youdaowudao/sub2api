//go:build !red_old

package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestConversationGuardRateLimitProgressionAndExpiry(t *testing.T) {
	now := time.Now()
	state := &openAIConversationGuardState{}
	key := openAIConversationKey{userID: 1, model: "gpt-5.4"}
	settings := DefaultUpstreamChargedFailureSettings()
	g := &OpenAIConversationGuard{key: key, settings: settings}
	for count, seconds := range []int{15, 30, 0} {
		at := now.Add(time.Duration(count) * time.Minute)
		state.record(key, 1, "rate_limit_exceeded", settings, at)
		g.failures = state.snapshot(key, at)
		id, until := g.initialWait(at)
		if seconds > 0 {
			require.EqualValues(t, 1, id)
			require.Equal(t, at.Add(time.Duration(seconds)*time.Second), until)
			avoided, _, _ := g.avoidedAccounts(at, nil)
			require.Empty(t, avoided)
		} else {
			require.Zero(t, id)
			require.True(t, until.IsZero())
			avoided, accountID, wait := g.avoidedAccounts(at, nil)
			require.Contains(t, avoided, int64(1))
			require.EqualValues(t, 1, accountID)
			require.Equal(t, at.Add(45*time.Second), wait)
			g.continuation = true
			avoided, _, _ = g.avoidedAccounts(at, nil)
			require.Empty(t, avoided)
			id, until = g.initialWait(at)
			require.EqualValues(t, 1, id)
			require.Equal(t, at.Add(45*time.Second), until)
			g.continuation = false
		}
	}
	require.Empty(t, state.snapshot(key, now.Add(12*time.Minute)))
	state.record(key, 1, "rate_limit_exceeded", settings, now.Add(13*time.Minute))
	require.Equal(t, 1, state.snapshot(key, now.Add(13*time.Minute))[1].rateCount)
	state.complete(key, 1)
	require.Empty(t, state.snapshot(key, now.Add(13*time.Minute)))
}

func TestConversationGuardUnclearAndOldConversation(t *testing.T) {
	now := time.Now()
	settings := DefaultUpstreamChargedFailureSettings()
	state := &openAIConversationGuardState{}
	key := openAIConversationKey{userID: 1, model: "gpt-5.4"}
	g := &OpenAIConversationGuard{settings: settings, key: key}
	for count := 1; count <= 2; count++ {
		state.record(key, 1, "upstream_error", settings, now)
		g.failures = state.snapshot(key, now)
		avoided, _, wait := g.avoidedAccounts(now, nil)
		require.Equal(t, count == 2, len(avoided) == 1)
		require.True(t, wait.IsZero())
	}
	for _, code := range []string{"invalid_compaction_state", "invalid_encrypted_content", "codex_response_context_unavailable"} {
		state.record(key, 2, code, settings, now)
		g.failures = state.snapshot(key, now)
		avoided, _, wait := g.avoidedAccounts(now, nil)
		require.Contains(t, avoided, int64(2))
		require.True(t, wait.IsZero())
		state.complete(key, 2)
	}
	require.Empty(t, state.snapshot(key, now.Add(time.Hour)))
}

func TestConversationGuardIsolationAndCapacity(t *testing.T) {
	s := &OpenAIGatewayService{}
	newGuard := func(user int64, session, model string) *OpenAIConversationGuard {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		body := []byte(fmt.Sprintf(`{"prompt_cache_key":%q}`, session))
		return s.BeginOpenAIConversationGuard(c, user, body, model, false)
	}
	require.Nil(t, newGuard(1, "", "gpt-5.4"))
	g := newGuard(1, "window", "gpt-5.4")
	require.NotNil(t, g)
	now := time.Now()
	settings := DefaultUpstreamChargedFailureSettings()
	s.conversationGuardState.record(g.key, 1, "rate_limit_exceeded", settings, now)
	for _, guard := range []*OpenAIConversationGuard{newGuard(2, "window", "gpt-5.4"), newGuard(1, "other", "gpt-5.4"), newGuard(1, "window", "gpt-5.3")} {
		require.Empty(t, s.conversationGuardState.snapshot(guard.key, now))
	}
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.conversationGuardState.record(g.key, 1, "rate_limit_exceeded", settings, now)
			_ = s.conversationGuardState.snapshot(g.key, now)
		}()
	}
	wg.Wait()
	require.Equal(t, 11, s.conversationGuardState.snapshot(g.key, now)[1].rateCount)
	for i := 0; i < openAIModelTransientDefaultMax; i++ {
		key := openAIConversationKey{userID: int64(i) + 100, model: "gpt-5.4"}
		s.conversationGuardState.record(key, 1, "upstream_error", settings, now.Add(time.Second))
	}
	require.Len(t, s.conversationGuardState.conversations, openAIModelTransientDefaultMax)
	require.Empty(t, s.conversationGuardState.snapshot(g.key, now.Add(time.Second)))
}

func TestConversationGuardCancellationAndSelectionFallback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.False(t, waitConversationGuard(ctx, 1, time.Now().Add(time.Minute)))

	resetOpenAIAdvancedSchedulerSettingCacheForTest()
	now := time.Now()
	settings := DefaultUpstreamChargedFailureSettings()
	settings.RateLimitNoAlternativeWaitSeconds = 0
	for _, code := range []string{"rate_limit_exceeded", "upstream_error", "invalid_compaction_state"} {
		t.Run(code, func(t *testing.T) {
			state := &openAIConversationGuardState{}
			key := openAIConversationKey{userID: 1}
			for range 3 {
				state.record(key, 1, code, settings, now)
			}
			g := &OpenAIConversationGuard{key: key, settings: settings, failures: state.snapshot(key, now)}
			ctx := context.WithValue(context.Background(), openAIConversationGuardContextKey{}, g)
			accounts := []Account{
				{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Priority: 0},
				{ID: 2, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Priority: 1},
			}
			svc := &OpenAIGatewayService{accountRepo: schedulerTestOpenAIAccountRepo{accounts: accounts}, cfg: &config.Config{}}
			selectAccount := func(ctx context.Context, excluded map[int64]struct{}) (*AccountSelectionResult, error) {
				result, _, err := svc.SelectAccountWithScheduler(ctx, nil, "", "", "gpt-5.4", excluded, OpenAIUpstreamTransportAny, false)
				if result != nil && result.ReleaseFunc != nil {
					result.ReleaseFunc()
				}
				return result, err
			}
			plain, err := selectAccount(context.Background(), nil)
			require.NoError(t, err)
			require.EqualValues(t, 1, plain.Account.ID)
			g.continuation = true
			same, err := selectAccount(ctx, nil)
			require.NoError(t, err)
			require.EqualValues(t, 1, same.Account.ID)
			g.continuation = false
			other, err := selectAccount(ctx, nil)
			require.NoError(t, err)
			require.EqualValues(t, 2, other.Account.ID)
			require.False(t, g.fallbackUsed)
			excluded := map[int64]struct{}{2: {}}
			fallback, err := selectAccount(ctx, excluded)
			require.NoError(t, err)
			require.EqualValues(t, 1, fallback.Account.ID)
			require.Equal(t, map[int64]struct{}{2: {}}, excluded)
			require.True(t, g.fallbackUsed)
			_, err = selectAccount(ctx, map[int64]struct{}{1: {}, 2: {}})
			require.Error(t, err)
		})
	}
}

func TestConversationGuardRecognizesOnlyExplicitCodes(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	g := &OpenAIConversationGuard{}
	c.Set(openAIConversationGuardGinKey, g)
	for _, code := range []string{"", "server_error", "upstream_http_502"} {
		noteAfterOutputFailure(c, []byte(fmt.Sprintf(`{"type":"upstream_error","response":{"error":{"code":%q}}}`, code)))
		require.Empty(t, g.failureCode)
	}
	noteAfterOutputFailure(c, []byte(`{"response":{"error":{"code":"upstream_error"}}}`))
	require.Equal(t, "upstream_error", g.failureCode)
}

func TestConversationGuardFallbackPreservesUserBlocks(t *testing.T) {
	resetOpenAIAdvancedSchedulerSettingCacheForTest()
	now := time.Now()
	guard := &OpenAIConversationGuard{settings: DefaultUpstreamChargedFailureSettings(), failures: map[int64]openAIConversationFailure{1: {otherAvoidUntil: now.Add(time.Hour)}}}
	accounts := []Account{
		{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Priority: 0},
		{ID: 2, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Priority: 1},
		{ID: 3, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Priority: 2},
	}
	blocks := NewUserAccountBlockService(nil, nil)
	blocks.blocksByUser[1] = map[int64]UserAccountBlockRecord{2: {UserID: 1, AccountID: 2, ExpiresAt: now.Add(time.Hour).Unix()}}
	svc := &OpenAIGatewayService{accountRepo: schedulerTestOpenAIAccountRepo{accounts: accounts}, cfg: &config.Config{}, userAccountBlocks: blocks}
	ctx := WithUserAccountBlockUserID(context.WithValue(context.Background(), openAIConversationGuardContextKey{}, guard), 1)
	excluded := map[int64]struct{}{3: {}}
	result, _, err := svc.SelectAccountWithScheduler(ctx, nil, "", "", "gpt-5.4", excluded, OpenAIUpstreamTransportAny, false)
	require.NoError(t, err)
	require.EqualValues(t, 1, result.Account.ID)
	if result.ReleaseFunc != nil {
		result.ReleaseFunc()
	}
	require.True(t, guard.fallbackUsed)
	require.Equal(t, map[int64]struct{}{3: {}}, excluded)
	_, _, err = svc.SelectAccountWithScheduler(ctx, nil, "", "", "gpt-5.4", map[int64]struct{}{1: {}, 3: {}}, OpenAIUpstreamTransportAny, false)
	require.ErrorIs(t, err, ErrNoAvailableAccounts)
}
