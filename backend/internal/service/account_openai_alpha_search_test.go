//go:build unit && !red_old

package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestOpenAIAlphaSearchModeRespectsOriginalEndpointConfiguration(t *testing.T) {
	capabilities := []OpenAIEndpointCapability{
		OpenAIEndpointCapabilityAlphaSearch, OpenAIEndpointCapabilityChatCompletions,
		OpenAIEndpointCapabilityResponses, OpenAIEndpointCapabilityResponsesWithImages,
		OpenAIEndpointCapabilityEmbeddings, OpenAIEndpointCapabilityImages,
		OpenAIEndpointCapabilityAudioSpeech, OpenAIEndpointCapabilitySeedance,
		OpenAIEndpointCapabilityLive, OpenAIEndpointCapabilityVideos, "",
	}
	for _, tc := range []struct {
		name string
		raw  any
	}{
		{"default", nil},
		{"empty", []any{}},
		{"configured", []string{"chat_completions", "embeddings", "seedance", "audio_speech"}},
		{"legacy_search_only", []string{"alpha_search"}},
		{"embeddings_only", map[string]any{"chat_completions": false, "embeddings": true}},
		{"malformed", "chat_completions"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{
				"base_url": "https://fixture.example", "openai_capabilities": tc.raw,
			}}
			original := make(map[OpenAIEndpointCapability]bool)
			for _, capability := range capabilities {
				original[capability] = account.SupportsOpenAIEndpointCapability(capability)
			}
			if tc.name == "legacy_search_only" {
				require.True(t, original[OpenAIEndpointCapabilityImages], "legacy implicit images remain available")
				require.True(t, original[""], "legacy unclassified routing remains available")
				require.False(t, original[OpenAIEndpointCapabilityResponses])
			}
			for _, mode := range []any{OpenAIAlphaSearchModeDefault, OpenAIAlphaSearchModeDisabled, OpenAIAlphaSearchModeOnly, nil, true, []string{"only"}, "invalid"} {
				account.Extra = map[string]any{OpenAIAlphaSearchModeExtraKey: mode}
				for _, capability := range capabilities {
					want := original[capability]
					if mode == OpenAIAlphaSearchModeOnly {
						want = capability == OpenAIEndpointCapabilityAlphaSearch
					} else if mode == OpenAIAlphaSearchModeDisabled && capability == OpenAIEndpointCapabilityAlphaSearch {
						want = false
					}
					require.Equal(t, want, account.SupportsOpenAIEndpointCapability(capability), "mode=%v, capability=%s", mode, capability)
				}
			}
			account.Extra = nil
			require.Equal(t, tc.raw, account.Credentials["openai_capabilities"])
			for _, capability := range capabilities {
				require.Equal(t, original[capability], account.SupportsOpenAIEndpointCapability(capability))
			}
		})
	}
}

func TestOpenAIAlphaSearchModeIgnoresOtherAccountTypes(t *testing.T) {
	parent := int64(2)
	accounts := []*Account{
		{Platform: PlatformOpenAI, Type: AccountTypeOAuth},
		{Platform: PlatformOpenAI, Type: AccountTypeSetupToken},
		{Platform: PlatformGrok, Type: AccountTypeAPIKey},
		{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, ParentAccountID: &parent},
		{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"openai_videos": nil}},
		videoMultiCapabilityFixture([]string{"media_multi_endpoint", "videos", "chat_completions", "images"}),
	}
	for _, a := range accounts {
		for _, capability := range []OpenAIEndpointCapability{OpenAIEndpointCapabilityAlphaSearch, OpenAIEndpointCapabilityChatCompletions, OpenAIEndpointCapabilityImages, OpenAIEndpointCapabilityVideos, ""} {
			original := a.SupportsOpenAIEndpointCapability(capability)
			for _, mode := range []string{OpenAIAlphaSearchModeDisabled, OpenAIAlphaSearchModeOnly} {
				a.Extra = map[string]any{OpenAIAlphaSearchModeExtraKey: mode}
				require.Equal(t, original, a.SupportsOpenAIEndpointCapability(capability))
			}
			a.Extra = nil
		}
	}
}

func TestOpenAIAlphaSearchAdminModeValidationAndSave(t *testing.T) {
	ctx := context.Background()
	repo := &accountRepoStubForBulkUpdate{}
	svc := &adminServiceImpl{accountRepo: repo}
	for _, bad := range []any{nil, true, 12, []any{"only"}, map[string]any{}, "unknown", ""} {
		extra := map[string]any{OpenAIAlphaSearchModeExtraKey: bad}
		_, err := svc.CreateAccount(ctx, &CreateAccountInput{Extra: extra})
		requireApplicationErrorReason(t, err, "OPENAI_ALPHA_SEARCH_MODE_INVALID")
		_, err = svc.UpdateAccount(ctx, 1, &UpdateAccountInput{Extra: extra})
		requireApplicationErrorReason(t, err, "OPENAI_ALPHA_SEARCH_MODE_INVALID")
		_, err = svc.BulkUpdateAccounts(ctx, &BulkUpdateAccountsInput{AccountIDs: []int64{1}, Extra: extra})
		requireApplicationErrorReason(t, err, "OPENAI_ALPHA_SEARCH_MODE_INVALID")
	}
	require.Nil(t, repo.createAccount)
	require.Empty(t, repo.getByIDCalled)
	require.Zero(t, repo.bulkUpdateCalls)

	a, err := svc.CreateAccount(ctx, &CreateAccountInput{
		Name: "search", Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "fixture-only", "openai_capabilities": []string{"chat_completions"}},
		Extra:       map[string]any{OpenAIAlphaSearchModeExtraKey: OpenAIAlphaSearchModeOnly}, SkipDefaultGroupBind: true,
	})
	require.NoError(t, err)
	require.Equal(t, OpenAIAlphaSearchModeOnly, repo.createAccount.Extra[OpenAIAlphaSearchModeExtraKey])
	require.False(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatCompletions))
	a.ID = 1
	repo.getByIDAccounts = map[int64]*Account{1: a}
	for _, mode := range []string{OpenAIAlphaSearchModeDisabled, OpenAIAlphaSearchModeOnly} {
		updated, err := svc.UpdateAccount(ctx, 1, &UpdateAccountInput{Extra: map[string]any{OpenAIAlphaSearchModeExtraKey: mode}})
		require.NoError(t, err)
		require.Equal(t, mode, updated.Extra[OpenAIAlphaSearchModeExtraKey])
	}
	updated, err := svc.UpdateAccount(ctx, 1, &UpdateAccountInput{Extra: map[string]any{}})
	require.NoError(t, err)
	require.NotContains(t, updated.Extra, OpenAIAlphaSearchModeExtraKey)
	require.True(t, updated.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatCompletions))
	require.True(t, updated.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityAlphaSearch))
	require.False(t, updated.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityEmbeddings))

	for _, mode := range []string{OpenAIAlphaSearchModeDisabled, OpenAIAlphaSearchModeOnly, OpenAIAlphaSearchModeDefault} {
		result, err := svc.BulkUpdateAccounts(ctx, &BulkUpdateAccountsInput{AccountIDs: []int64{1}, Extra: map[string]any{OpenAIAlphaSearchModeExtraKey: mode}})
		require.NoError(t, err)
		require.Equal(t, 1, result.Success)
		require.Equal(t, mode, repo.lastBulkUpdate.Extra[OpenAIAlphaSearchModeExtraKey])
	}
	require.False(t, repo.getByIDsCalled, "no extra target loading for a mode-only bulk edit")
}

func TestOpenAIAlphaSearchOnlyPreservesBulkConfiguredCapabilities(t *testing.T) {
	a := speechCapabilityFixture(1, []string{"chat_completions", "embeddings", "alpha_search", "seedance"}, true)
	a.Extra = map[string]any{OpenAIAlphaSearchModeExtraKey: OpenAIAlphaSearchModeOnly}
	repo := &accountRepoStubForBulkUpdate{getByIDsAccounts: []*Account{a}}
	svc := &adminServiceImpl{accountRepo: repo}
	_, err := svc.BulkUpdateAccounts(context.Background(), &BulkUpdateAccountsInput{AccountIDs: []int64{1}, AddOpenAICapabilities: []string{"audio_speech"}})
	require.NoError(t, err)
	require.Len(t, repo.lastBulkUpdate.CapabilityUpdates, 1)
	require.ElementsMatch(t, []string{"chat_completions", "embeddings", "alpha_search", "seedance", "audio_speech"}, repo.lastBulkUpdate.CapabilityUpdates[0].Next)
	a.Credentials["openai_capabilities"] = repo.lastBulkUpdate.CapabilityUpdates[0].Next
	require.False(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatCompletions))
	_, err = svc.BulkUpdateAccounts(context.Background(), &BulkUpdateAccountsInput{AccountIDs: []int64{1}, Extra: map[string]any{"openai_responses_mode": "force_responses"}})
	require.NoError(t, err)
	a.Extra = nil
	require.True(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatCompletions))
	require.True(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityAudioSpeech))
	require.True(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilitySeedance))
}

func TestOpenAIAlphaSearchSchedulerRoutesDisjointAccounts(t *testing.T) {
	resetOpenAIAdvancedSchedulerSettingCacheForTest()
	ctx := context.Background()
	groupID := int64(10125)
	accounts := []Account{
		{ID: 38001, GroupIDs: []int64{groupID}, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1, Extra: map[string]any{OpenAIAlphaSearchModeExtraKey: OpenAIAlphaSearchModeDisabled}},
		{ID: 38002, GroupIDs: []int64{groupID}, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1, Extra: map[string]any{OpenAIAlphaSearchModeExtraKey: OpenAIAlphaSearchModeOnly}},
	}
	cfg := &config.Config{}
	cfg.Gateway.Scheduling.LoadBatchEnabled = false
	cache := &schedulerTestGatewayCache{sessionBindings: map[string]int64{"search": 38001, "chat": 38002, "image": 38002}}
	svc := &OpenAIGatewayService{accountRepo: schedulerTestOpenAIAccountRepo{accounts: accounts}, cache: cache, cfg: cfg, concurrencyService: NewConcurrencyService(schedulerTestConcurrencyCache{})}
	for _, tc := range []struct {
		session    string
		capability OpenAIEndpointCapability
		want       int64
	}{
		{"search", OpenAIEndpointCapabilityAlphaSearch, 38002},
		{"chat", OpenAIEndpointCapabilityChatCompletions, 38001},
		{"image", OpenAIEndpointCapabilityImages, 38001},
		{"models", "", 38001},
	} {
		selection, _, err := svc.SelectAccountWithSchedulerForCapability(ctx, &groupID, "", tc.session, "gpt-5.6-sol", nil, OpenAIUpstreamTransportHTTPSSE, tc.capability, false, false, false)
		require.NoError(t, err)
		require.NotNil(t, selection)
		require.NotNil(t, selection.Account)
		require.Equal(t, tc.want, selection.Account.ID)
		if selection.ReleaseFunc != nil {
			selection.ReleaseFunc()
		}
	}
	_, _, err := svc.SelectAccountWithSchedulerForCapability(ctx, &groupID, "", "", "gpt-5.6-sol", map[int64]struct{}{38002: {}}, OpenAIUpstreamTransportHTTPSSE, OpenAIEndpointCapabilityAlphaSearch, false, false, false)
	require.Error(t, err, "disabled account must not be picked if no search-enabled account remains")
	accounts[1].Credentials = map[string]any{"model_mapping": map[string]any{"other-model": "other-model"}}
	_, _, err = svc.SelectAccountWithSchedulerForCapability(ctx, &groupID, "", "", "gpt-5.6-sol", nil, OpenAIUpstreamTransportHTTPSSE, OpenAIEndpointCapabilityAlphaSearch, false, false, false)
	require.Error(t, err, "search-only cannot bypass model eligibility")
}
