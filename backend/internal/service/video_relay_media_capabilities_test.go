//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/stretchr/testify/require"
)

func videoMultiCapabilityFixture(values any) *Account {
	return &Account{ID: 70, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Credentials: map[string]any{
			"base_url": "https://fixture.test", "api_key": "fixture-only",
			"openai_capabilities": values,
			"openai_videos": map[string]any{
				"resolutions": []string{"480p"}, "min_seconds": 5, "max_seconds": 30, "default_seconds": 5,
			},
		},
	}
}

func TestVideoRelayMixedConnectionTestUsesResolvedDefaultModelCapability(t *testing.T) {
	for _, images := range []bool{false, true} {
		t.Run(fmt.Sprintf("images_%t", images), func(t *testing.T) {
			enabled := []string{"media_multi_endpoint", "videos", "chat_completions"}
			if images {
				enabled = []string{"media_multi_endpoint", "videos", "images"}
			}
			a := videoMultiCapabilityFixture(enabled)
			a.Credentials["model_mapping"] = map[string]any{openai.DefaultTestModel: "gpt-image-2"}
			upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"data":[{"b64_json":"aGVsbG8="}]}`))}}
			svc := &AccountTestService{accountRepo: &videoRelayAccountAdminRepo{saved: *a}, httpUpstream: upstream, cfg: &config.Config{}}
			c, rec := newTestContext()
			err := svc.TestAccountConnection(c, a.ID, "", "draw", AccountTestModeDefault)
			if images {
				require.NoError(t, err)
				require.NotNil(t, upstream.lastReq)
				require.Equal(t, "/v1/images/generations", upstream.lastReq.URL.Path)
				require.Contains(t, rec.Body.String(), `"success":true`)
			} else {
				require.Error(t, err)
				require.Nil(t, upstream.lastReq)
				require.Contains(t, rec.Body.String(), "图片接口能力")
			}
		})
	}
}

func TestVideoRelayEnablingCapabilityRevalidatesHistoricalInvalidSpecs(t *testing.T) {
	a := videoMultiCapabilityFixture(nil)
	raw := a.Credentials[OpenAIVideoRelayCredentialsKey].(map[string]any)
	raw["allowed_seconds"] = []int{10, 15} // default 5 no longer valid
	repo := &videoRelayAccountAdminRepo{saved: *a}
	admin := &adminServiceImpl{accountRepo: repo}
	_, err := admin.UpdateAccount(context.Background(), a.ID, &UpdateAccountInput{Name: "renamed"})
	require.NoError(t, err, "unrelated edits retain historical settings")
	require.Equal(t, raw, repo.saved.Credentials[OpenAIVideoRelayCredentialsKey])
	writes := repo.writes
	for _, capabilities := range [][]string{{"videos"}, {"media_multi_endpoint", "chat_completions"}} {
		_, err := admin.UpdateAccount(context.Background(), a.ID, &UpdateAccountInput{Credentials: map[string]any{"base_url": "https://fixture.test", "openai_capabilities": capabilities}})
		require.Error(t, err, "explicit opt-in must validate historical specifications")
		require.Equal(t, writes, repo.writes)
	}
}

func TestVideoRelayMixedEndpointCapabilityOptIn(t *testing.T) {
	a := videoMultiCapabilityFixture([]string{"videos", "chat_completions", "embeddings", "images", "seedance"})
	require.True(t, a.IsOpenAIVideoRelayDedicated())
	require.True(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityVideos))
	require.False(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatCompletions))
	require.False(t, a.SupportsOpenAIImageCapability(OpenAIImagesCapabilityBasic))

	a.Credentials["openai_capabilities"] = []string{"media_multi_endpoint", "chat_completions", "videos", "embeddings", "seedance"}
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials))
	require.False(t, a.IsOpenAIVideoRelayDedicated())
	for _, capability := range []OpenAIEndpointCapability{OpenAIEndpointCapabilityVideos, OpenAIEndpointCapabilityChatCompletions, OpenAIEndpointCapabilityResponses, OpenAIEndpointCapabilityAlphaSearch, OpenAIEndpointCapabilityEmbeddings, OpenAIEndpointCapabilitySeedance} {
		require.True(t, a.SupportsOpenAIEndpointCapability(capability), capability)
	}
	require.False(t, a.SupportsOpenAIImageCapability(OpenAIImagesCapabilityBasic))
	require.False(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapability("responses_with_images")))
	a.Credentials["openai_capabilities"] = []any{"media_multi_endpoint", "chat_completions", "images"}
	require.True(t, a.SupportsOpenAIImageCapability(OpenAIImagesCapabilityBasic))
	require.True(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapability("responses_with_images")))
	require.False(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityVideos))
	a.Credentials["openai_capabilities"] = []string{"media_multi_endpoint"}
	require.False(t, a.SupportsOpenAIEndpointCapability(""))
	require.False(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatCompletions))
	require.False(t, a.SupportsOpenAIImageCapability(OpenAIImagesCapabilityBasic))
}

func TestVideoRelayMixedEndpointValidation(t *testing.T) {
	for _, values := range []any{
		[]string{"media_multi_endpoint", "unknown"},
		map[string]bool{"media_multi_endpoint": true, "chat_completions": true},
		[]any{"media_multi_endpoint", true},
	} {
		a := videoMultiCapabilityFixture(values)
		require.Error(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials))
	}
	a := videoMultiCapabilityFixture([]string{"media_multi_endpoint", "chat_completions", "chat_completions"})
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials))
	require.Equal(t, []string{"media_multi_endpoint", "chat_completions"}, a.Credentials["openai_capabilities"])
	delete(a.Credentials, "openai_videos")
	require.Error(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials))
}

func TestVideoRelayBulkAppendPreservesEffectiveOldCapabilities(t *testing.T) {
	active := videoMultiCapabilityFixture([]string{"videos", "chat_completions", "images"})
	disabled := videoMultiCapabilityFixture(map[string]bool{"videos": false, "seedance": true})
	disabled.ID++
	repo := &accountRepoStubForBulkUpdate{getByIDsAccounts: []*Account{active, disabled}}
	admin := &adminServiceImpl{accountRepo: repo}
	var input BulkUpdateAccountsInput
	require.NoError(t, json.Unmarshal([]byte(`{"AccountIDs":[70,71],"AddOpenAICapabilities":["embeddings"]}`), &input))
	result, err := admin.BulkUpdateAccounts(context.Background(), &input)
	require.NoError(t, err)
	require.Equal(t, 2, result.Success)
	require.Equal(t, 1, repo.bulkUpdateCalls)
	var got struct {
		CapabilityUpdates []struct {
			ID   int64
			Next []string
		}
	}
	raw, err := json.Marshal(repo.lastBulkUpdate)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &got))
	require.Len(t, got.CapabilityUpdates, 2)
	require.ElementsMatch(t, []string{"media_multi_endpoint", "videos", "embeddings"}, got.CapabilityUpdates[0].Next)
	require.ElementsMatch(t, []string{"media_multi_endpoint", "embeddings"}, got.CapabilityUpdates[1].Next)
	require.False(t, active.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityEmbeddings))
}

func TestVideoRelayBulkOverwriteRejectsAnyVideoRoot(t *testing.T) {
	active := videoMultiCapabilityFixture([]string{"videos"})
	active.Credentials["openai_videos"] = nil
	repo := &accountRepoStubForBulkUpdate{getByIDsAccounts: []*Account{active}}
	admin := &adminServiceImpl{accountRepo: repo}
	_, err := admin.BulkUpdateAccounts(context.Background(), &BulkUpdateAccountsInput{
		AccountIDs:  []int64{active.ID},
		Credentials: map[string]any{"openai_capabilities": nil},
	})
	require.Error(t, err)
	require.Zero(t, repo.bulkUpdateCalls)
}

func TestVideoRelayMixedCapabilitiesSimpleAndScopedProtection(t *testing.T) {
	ctx := context.Background()
	a := videoMultiCapabilityFixture([]string{"media_multi_endpoint", "chat_completions", "videos"})
	repo := &videoRelayAccountAdminRepo{saved: *a}
	admin := &adminServiceImpl{accountRepo: repo, cfg: &config.Config{RunMode: config.RunModeSimple}}
	_, safe := ScopedVideoConfig(a)
	require.False(t, safe)
	// Existing full-admin form did not provide capability or video settings.
	// Preserve them without re-enabling previously disallowed endpoints.
	updated, err := admin.UpdateAccount(ctx, a.ID, &UpdateAccountInput{
		OrdinaryVideoForm: true,
		Credentials:       map[string]any{"base_url": "https://fixture.test"},
	})
	require.NoError(t, err)
	require.True(t, updated.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityVideos))
	require.True(t, updated.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatCompletions))
	writes := repo.writes
	_, err = admin.UpdateAccount(ctx, a.ID, &UpdateAccountInput{
		OrdinaryVideoForm: true,
		Credentials:       map[string]any{"base_url": "https://fixture.test", "openai_capabilities": []string{"videos"}},
	})
	require.Error(t, err)
	require.Equal(t, writes, repo.writes)
	var appendRequest BulkUpdateAccountsInput
	require.NoError(t, json.Unmarshal([]byte(`{"AccountIDs":[70],"AddOpenAICapabilities":["images"]}`), &appendRequest))
	_, err = admin.BulkUpdateAccounts(ctx, &appendRequest)
	require.Error(t, err)

	// A trusted full-data normalization uses the same credentials contract
	// independent of the ordinary simple admin form.
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials))
	require.True(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatCompletions))
}

func TestVideoRelayMixedCapabilitiesBothSchedulers(t *testing.T) {
	for _, advanced := range []bool{false, true} {
		t.Run(fmt.Sprintf("advanced_%t", advanced), func(t *testing.T) {
			group := &Group{ID: 10, Platform: PlatformOpenAI, RateMultiplier: 1}
			a := videoMultiCapabilityFixture([]string{"media_multi_endpoint", "videos", "chat_completions", "embeddings"})
			a.Status, a.Schedulable, a.Concurrency, a.Priority = StatusActive, true, 1, 1
			a.GroupIDs = []int64{group.ID}
			a.Credentials["model_mapping"] = map[string]any{"fixture": "fixture", "draw": "gpt-image-2"}
			accounts := &videoRelaySchedulingFixture{stubOpenAIAccountRepo: stubOpenAIAccountRepo{accounts: []Account{*a}}}
			svc := &OpenAIGatewayService{cfg: &config.Config{}, accountRepo: accounts}
			if advanced {
				svc.rateLimitService = newOpenAIAdvancedSchedulerRateLimitService("true")
				t.Cleanup(resetOpenAIAdvancedSchedulerSettingCacheForTest)
			}
			selectFor := func(capability OpenAIEndpointCapability, allowed bool) {
				t.Helper()
				selection, _, err := svc.SelectAccountWithSchedulerForCapability(context.Background(), &group.ID, "", "", "fixture", nil,
					OpenAIUpstreamTransportAny, capability, false, false, true)
				if allowed {
					require.NoError(t, err)
					require.NotNil(t, selection)
					require.NotNil(t, selection.Account)
					require.Equal(t, a.ID, selection.Account.ID)
					releaseVideoRelaySlot(selection.ReleaseFunc)
				} else {
					require.Error(t, err)
					if selection != nil {
						releaseVideoRelaySlot(selection.ReleaseFunc)
					}
				}
			}
			selectFor(OpenAIEndpointCapabilityChatCompletions, true)
			selectFor(OpenAIEndpointCapabilityResponses, true)
			selectFor(OpenAIEndpointCapabilityEmbeddings, true)
			selectFor(OpenAIEndpointCapability("responses_with_images"), false)
			mappedImage, _, err := svc.SelectAccountWithSchedulerForCapability(context.Background(), &group.ID, "", "", "draw", nil,
				OpenAIUpstreamTransportAny, OpenAIEndpointCapabilityChatCompletions, false, false, true)
			require.Error(t, err)
			if mappedImage != nil {
				releaseVideoRelaySlot(mappedImage.ReleaseFunc)
			}
			selection, _, err := svc.SelectAccountWithSchedulerForImages(context.Background(), &group.ID, "", "fixture", nil, OpenAIImagesCapabilityBasic)
			require.Error(t, err)
			if selection != nil {
				releaseVideoRelaySlot(selection.ReleaseFunc)
			}
		})
	}
}

func TestVideoRelayMixedUnavailableCandidateStillRecordsPricedRoute(t *testing.T) {
	a := videoMultiCapabilityFixture([]string{"media_multi_endpoint", "videos", "chat_completions"})
	specs := &videoRelaySelectionSpecs{seconds: 5, resolution: "480p", groupID: 10,
		prices: map[videoRelayPriceKey]bool{{5, "480p"}: true}}
	ctx := context.WithValue(context.Background(), videoRelayChannelModelKey{},
		videoRelayChannelModel{requested: "fixture", mapping: ChannelMappingResult{MappedModel: "fixture"}, specs: specs})
	videoRelayRecordUnavailableCandidate(ctx, a, OpenAIEndpointCapabilityVideos, "fixture")
	require.True(t, specs.availabilityUncertain.Load(), "a healthy-spec temporarily unavailable mixed account remains a capacity failure rather than invalid specifications")
}

func TestVideoRelayMixedResponsesHTTPForwardingImagePermission(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, tc := range []struct {
			name, body             string
			imageAllowed, expected bool
		}{
			{"text_without_images", `{"model":"gpt-5.4","input":"text","stream":false}`, false, true},
			{"tool_without_images", `{"model":"gpt-5.4","input":"draw","tools":[{"type":"image_generation"}],"stream":false}`, false, false},
			{"tool_with_images", `{"model":"gpt-5.4","input":"draw","tools":[{"type":"image_generation"}],"stream":false}`, true, true},
		} {
			t.Run(fmt.Sprintf("passthrough_%t_%s", passthrough, tc.name), func(t *testing.T) {
				upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"id":"resp_text","model":"gpt-5.4","usage":{"input_tokens":3,"output_tokens":2}}`))}}
				svc := newOpenAIImageGenerationControlTestService(upstream)
				c, rec := newOpenAIImageGenerationControlTestContext(true, "unit-test-agent/1.0")
				enabled := []string{"media_multi_endpoint", "chat_completions", "videos"}
				if tc.imageAllowed {
					enabled = append(enabled, "images")
				}
				a := videoMultiCapabilityFixture(enabled)
				a.Status, a.Schedulable, a.Concurrency = StatusActive, true, 1
				a.Extra = map[string]any{"openai_passthrough": passthrough}
				result, err := svc.Forward(context.Background(), c, a, []byte(tc.body))
				if tc.expected {
					require.NoError(t, err)
					require.NotNil(t, result)
					require.NotNil(t, upstream.lastReq)
					require.Equal(t, http.StatusOK, rec.Code)
				} else {
					require.Error(t, err)
					require.Nil(t, result)
					require.Nil(t, upstream.lastReq)
					require.Equal(t, http.StatusForbidden, rec.Code)
					require.Contains(t, rec.Body.String(), "does not have image generation enabled")
				}
			})
		}
	}
}

func TestVideoRelayMixedPricedButUnavailableRouteRemains503(t *testing.T) {
	for _, advanced := range []bool{false, true} {
		t.Run(fmt.Sprintf("advanced_%t", advanced), func(t *testing.T) {
			price := 0.25
			group := &Group{ID: 10, Platform: PlatformOpenAI, RateMultiplier: 1, ModelPricing: []ChannelModelPricing{{Models: []string{"fixture"}, BillingMode: BillingModeVideo, PerRequestPrice: &price}}}
			a := videoMultiCapabilityFixture([]string{"media_multi_endpoint", "chat_completions", "videos"})
			a.GroupIDs = []int64{group.ID}
			a.Status, a.Schedulable, a.Concurrency, a.Priority = StatusActive, true, 1, 1
			// This repository returns both rows, including the temporary health
			// exclusion. Neither is eligible to send a 480p request right now.
			a.TempUnschedulableUntil = func() *time.Time { v := time.Now().Add(time.Hour); return &v }()
			mismatch := videoMultiCapabilityFixture([]string{"media_multi_endpoint", "chat_completions", "videos"})
			mismatch.ID++
			mismatch.GroupIDs = []int64{group.ID}
			mismatch.Status, mismatch.Schedulable, mismatch.Concurrency, mismatch.Priority = StatusActive, true, 1, 2
			mismatch.Credentials["openai_videos"] = map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 30, "default_seconds": 5}
			repo := &videoRelaySchedulingFixture{stubOpenAIAccountRepo: stubOpenAIAccountRepo{accounts: []Account{*a, *mismatch}}}
			billing := &BillingService{}
			svc := &VideoRelayService{gateway: &OpenAIGatewayService{cfg: &config.Config{}, accountRepo: repo, billingService: billing, resolver: NewModelPricingResolver(nil, billing)}}
			if advanced {
				svc.gateway.rateLimitService = newOpenAIAdvancedSchedulerRateLimitService("true")
				t.Cleanup(resetOpenAIAdvancedSchedulerSettingCacheForTest)
			}
			key := &APIKey{ID: 3, UserID: 4, Group: group, GroupID: &group.ID}
			req := VideoRelayRequest{Model: "fixture", Seconds: 5, Resolution: "480p"}
			_, task, release, failure := svc.selectRoute(context.Background(), key, req)
			defer releaseVideoRelaySlot(release)
			require.Nil(t, task)
			require.NotNil(t, failure)
			require.Equal(t, http.StatusServiceUnavailable, failure.Status)
			// With only the actually incompatible resolution left, return 400.
			repo.accounts = []Account{*mismatch}
			_, task, release, failure = svc.selectRoute(context.Background(), key, req)
			defer releaseVideoRelaySlot(release)
			require.Nil(t, task)
			require.NotNil(t, failure)
			require.Equal(t, http.StatusBadRequest, failure.Status)
		})
	}
}
