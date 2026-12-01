//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	httppool "github.com/Wei-Shaw/sub2api/internal/pkg/httpclient"
	"github.com/stretchr/testify/require"
)

func accountFullAccessTestContext() context.Context {
	ctx := adminaccess.WithPrincipal(context.Background(), &adminaccess.Principal{
		KeyID: "fixture", Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"accounts.full"}, AllGroups: true, IncludeUngrouped: true, AccountTypes: []string{"oauth", "setup-token", "apikey", "upstream", "bedrock", "service_account"}}}},
	})
	return adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(ctx))
}

func TestAccountFullAccessOrdinaryVideoEditPreservesOtherCapabilitiesAndSecret(t *testing.T) {
	a := videoMultiCapabilityFixture([]string{"media_multi_endpoint", "videos", "chat_completions", "images"})
	a.Credentials["model_mapping"] = map[string]any{"model": "upstream"}
	a.Credentials["compact_model_mapping"] = map[string]any{"compact": "compact-upstream"}
	repo := &videoRelayAccountAdminRepo{saved: *a}
	admin := &adminServiceImpl{accountRepo: repo}
	credentials := maps.Clone(a.Credentials)
	delete(credentials, "api_key")
	credentials[OpenAIVideoRelayCredentialsKey] = map[string]any{
		"resolutions": []string{"480p"}, "min_seconds": 5, "max_seconds": 40, "default_seconds": 5,
	}
	updated, err := admin.UpdateAccount(accountFullAccessTestContext(), a.ID, &UpdateAccountInput{OrdinaryVideoForm: true, Credentials: credentials})
	require.NoError(t, err)
	require.Equal(t, 1, repo.writes)
	require.Equal(t, "fixture-only", repo.saved.Credentials["api_key"])
	require.Equal(t, a.Credentials["model_mapping"], repo.saved.Credentials["model_mapping"])
	require.Equal(t, a.Credentials["compact_model_mapping"], repo.saved.Credentials["compact_model_mapping"])
	require.True(t, updated.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityVideos))
	require.True(t, updated.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatCompletions))
	require.True(t, updated.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityImages))
	video, valid := updated.OpenAIVideoRelaySettings()
	require.True(t, valid)
	require.Equal(t, 40, video.MaxSeconds)
	credentials[OpenAIVideoRelayCredentialsKey] = map[string]any{"min_seconds": -1}
	_, err = admin.UpdateAccount(accountFullAccessTestContext(), a.ID, &UpdateAccountInput{OrdinaryVideoForm: true, Credentials: credentials})
	require.Error(t, err)
	require.Equal(t, 1, repo.writes)
}

func TestAccountFullAccessUsageRetainsNormalRecoveryAndSnapshotNotification(t *testing.T) {
	ctx := accountFullAccessTestContext()
	a := &Account{ID: 1, Platform: PlatformGemini, Type: AccountTypeOAuth, Status: StatusError, ErrorMessage: "unauthenticated"}
	repo := &scopedUsageRecoveryRepo{stubQuotaAccountRepo: stubQuotaAccountRepo{accounts: map[int64]*Account{1: a}}}
	svc := &AccountUsageService{accountRepo: repo}
	svc.tryClearRecoverableAccountError(ctx, a)
	require.Equal(t, 1, repo.clears)
	require.Equal(t, StatusActive, a.Status)
	svc.tryClearRecoverableAccountError(ctx, a)
	require.Equal(t, 1, repo.clears)

	synctest.Test(t, func(t *testing.T) {
		repo := &stubQuotaAccountRepo{accounts: map[int64]*Account{1: {ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth}}}
		svc := &AccountUsageService{accountRepo: repo}
		notifier := NewOpenAIQuotaAutoResetService(nil, nil, nil, nil, nil, nil, nil)
		openAIAutoResetNotifierRegistry.Lock()
		previous := openAIAutoResetNotifierRegistry.service
		openAIAutoResetNotifierRegistry.service = notifier
		openAIAutoResetNotifierRegistry.Unlock()
		defer func() {
			openAIAutoResetNotifierRegistry.Lock()
			openAIAutoResetNotifierRegistry.service = previous
			openAIAutoResetNotifierRegistry.Unlock()
			notifier.cancel()
		}()
		svc.persistOpenAICodexProbeSnapshotContext(ctx, 1, map[string]any{"codex_5h_used_percent": 25.0})
		synctest.Wait()
		require.Equal(t, 1, repo.extraUpdateCalls)
		require.Len(t, notifier.queue, 1)
		require.Equal(t, int64(1), <-notifier.queue)
	})
}

func TestAccountFullAccessUsageUsesNormalProbeAndCache(t *testing.T) {
	a := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth,
		Credentials: map[string]any{"access_token": "synthetic-only", "chatgpt_account_id": "fixture"}}
	updates := make(chan map[string]any, 2)
	repo := &sparkShadowUsageTestRepo{accounts: map[int64]*Account{1: a}, updateExtraCh: updates}
	client, err := httppool.GetClient(httppool.Options{Timeout: 15 * time.Second, ResponseHeaderTimeout: 10 * time.Second})
	require.NoError(t, err)
	previous := client.Transport
	defer func() { client.Transport = previous }()
	probes := 0
	client.Transport = scopedUsageRoundTripper(func(r *http.Request) (*http.Response, error) {
		probes++
		headers := make(http.Header)
		headers.Set("x-codex-primary-used-percent", "98")
		headers.Set("x-codex-primary-window-minutes", "300")
		headers.Set("x-codex-primary-reset-after-seconds", "3600")
		return &http.Response{StatusCode: 200, Header: headers, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	svc := &AccountUsageService{accountRepo: repo, cache: NewUsageCache()}
	ctx := accountFullAccessTestContext()
	u, err := svc.GetUsageForAccount(ctx, a, true)
	require.NoError(t, err)
	require.Equal(t, 1, probes)
	require.NotNil(t, u.FiveHour)
	require.Equal(t, float64(98), u.FiveHour.Utilization)
	select {
	case <-updates:
	case <-time.After(time.Second):
		t.Fatal("ordinary probe must persist its snapshot")
	}
	u, err = svc.GetUsageForAccount(ctx, a, false)
	require.NoError(t, err)
	require.Equal(t, 1, probes, "normal cached read must not trigger another probe")
	require.NotNil(t, u.FiveHour)
}

func TestAccountFullAccessConfirmationAndRestore(t *testing.T) {
	repo := &scopedKeyMemoryRepo{}
	s := &SettingService{scopedAdminKeyRepo: repo}
	ctx := context.Background()
	readRule := adminaccess.Rule{Permissions: []string{"accounts.read"}, GroupIDs: []int64{7}, AccountTypes: []string{"apikey"}}
	fullRule := readRule
	fullRule.Permissions = []string{"accounts.read", "accounts.full"}
	in := ScopedAdminKeyInput{Name: "fixture", Enabled: true, Policy: adminaccess.Policy{
		AccountFullAccess: true,
		Rules:             []adminaccess.Rule{readRule},
		GlobalPermissions: []string{"models.defaults.read"},
	}}
	_, _, err := s.CreateScopedAdminKey(ctx, in, 9)
	require.Error(t, err)
	require.Nil(t, repo.item)
	in.Policy.AccountFullAccess = false
	in.Policy.Rules = []adminaccess.Rule{fullRule}
	key, item, err := s.CreateScopedAdminKey(ctx, in, 9)
	require.NoError(t, err)
	require.True(t, item.Policy.HasAccountFullScope())
	raw, err := json.Marshal(item)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "confirm_account_full_access")
	require.NotContains(t, string(raw), `"account_full_access":true`)
	in.Policy.FullAccess, in.ConfirmFullAccess = true, true
	item, err = s.UpdateScopedAdminKey(ctx, item.ID, in)
	require.NoError(t, err)
	require.True(t, item.Policy.HasAccountFullScope())
	in.Policy.FullAccess, in.ConfirmFullAccess = false, false
	item, err = s.UpdateScopedAdminKey(ctx, item.ID, in)
	require.NoError(t, err)
	require.True(t, item.PreviousAccountFullAccess)
	in.Policy.Rules = []adminaccess.Rule{readRule}
	item, err = s.UpdateScopedAdminKey(ctx, item.ID, in)
	require.NoError(t, err)
	require.True(t, item.PreviousAccountFullAccess)
	authenticated, err := s.AuthenticateScopedAdminKey(ctx, key, "192.0.2.1")
	require.NoError(t, err)
	require.False(t, authenticated.Policy.HasAccountFullScope())
	in.Policy.AccountFullAccess = true
	_, err = s.UpdateScopedAdminKey(ctx, item.ID, in)
	require.Error(t, err)
	require.False(t, repo.item.Policy.AccountFullAccess)
	in.Policy.AccountFullAccess = false
	in.Policy.Rules = []adminaccess.Rule{fullRule}
	old := item.UpdatedAt.Add(-time.Second)
	in.ClientExpectedUpdatedAt = &old
	_, err = s.UpdateScopedAdminKey(ctx, item.ID, in)
	require.ErrorIs(t, err, ErrScopedAdminKeyConflict)
	in.ClientExpectedUpdatedAt = &item.UpdatedAt
	item, err = s.UpdateScopedAdminKey(ctx, item.ID, in)
	require.NoError(t, err)
	require.False(t, item.PreviousAccountFullAccess)
	require.True(t, item.Policy.HasAccountFullScope())
}

func TestAccountFullAccessWriteWarningsKeepOnlyAuthorizedGroup(t *testing.T) {
	account := fullRelayAccount(1)
	account.GroupIDs = []int64{7, 8}
	raw := account.Credentials[OpenAIVideoRelayCredentialsKey].(map[string]any)
	raw["model_overrides"] = map[string]any{}
	raw["allowed_seconds"] = []int{5, 10, 15}
	raw["cost_rules"] = []VideoRelayPriceRule{relayRule("", VideoRelayPricePerItem, 15, 15, 10)}
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(account.Platform, account.Type, account.Credentials))
	price := []ChannelModelPricing{{
		Models: []string{"channel-video"}, BillingMode: BillingModeVideo,
		VideoRules: []VideoRelayPriceRule{relayRule("720p", VideoRelayPricePerItem, 15, 15, 1)},
	}}
	granted := VideoRelayQuoteGroup{ID: 7, Name: "granted", Platform: PlatformOpenAI, RateMultiplier: 1, ModelPricing: price}
	outside := VideoRelayQuoteGroup{ID: 8, Name: "outside", Platform: PlatformOpenAI, RateMultiplier: 1, ModelPricing: price}
	quote := VideoRelayQuoteFromAccount(&account)
	require.NotEmpty(t, CompareVideoRelayPrices(quote, granted))
	require.NotEmpty(t, CompareVideoRelayPrices(quote, outside))

	ctx := adminaccess.WithPrincipal(context.Background(), &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{
		Permissions: []string{"accounts.full"}, GroupIDs: []int64{granted.ID}, AccountTypes: []string{AccountTypeAPIKey},
	}}}})
	ctx = adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(ctx))
	ctx, state := WithVideoRelayComparison(ctx, false, false)
	state.RecordAccount(&account)
	state.Groups[granted.ID], state.Groups[outside.ID] = granted, outside
	out := (&adminServiceImpl{}).FinishVideoRelayComparison(ctx, state)
	require.NotEmpty(t, out.Warnings)
	for _, warning := range out.Warnings {
		require.Equal(t, granted.ID, warning.GroupID)
	}
}
