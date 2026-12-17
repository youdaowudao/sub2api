//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service/videostats"
	"github.com/stretchr/testify/require"
)

type videoCatalogTestRepo struct {
	AccountRepository
	accounts []Account
	calls    int
	err      error
}

func (r *videoCatalogTestRepo) ListModelAvailabilityCandidates(_ context.Context, group *int64, platforms []string, includeGrouped bool) ([]Account, error) {
	r.calls++
	if group == nil || !slices.Equal(platforms, []string{PlatformOpenAI}) || includeGrouped {
		return nil, errors.New("expected one grouped, platform scoped read")
	}
	return r.accounts, r.err
}

type videoCatalogTestCache struct {
	SchedulerCache
	accounts []Account
	hit      bool
	calls    int
}

func (c *videoCatalogTestCache) GetConfiguredSnapshotValues(_ context.Context, _ SchedulerBucket) ([]Account, bool, error) {
	c.calls++
	return c.accounts, c.hit, nil
}

func videoCatalogTestAccount(groupID int64, names []string, settings map[string]any) Account {
	mapping := make(map[string]any, len(names))
	for _, name := range names {
		mapping[name] = "private-upstream"
	}
	return Account{
		ID: 1, GroupIDs: []int64{groupID}, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{
			"api_key": "synthetic", "base_url": "https://video.example/v1", "model_mapping": mapping,
			"openai_capabilities": []string{"videos"}, "openai_videos": settings,
		},
	}
}

func videoCatalogTestRule(resolution string, start, end int, video bool, unit string, amount float64) VideoRelayPriceRule {
	return VideoRelayPriceRule{Resolution: resolution, MinSeconds: start, MaxSeconds: end,
		HasReferenceVideo: video, Unit: unit, Price: &amount}
}

func TestVideoCatalogBuildsConfiguredTenantCombinations(t *testing.T) {
	ctx := context.Background()
	group := &Group{ID: 8, Platform: PlatformOpenAI, AllowImageGeneration: true, RateMultiplier: 7,
		VideoRateIndependent: true, VideoRateMultiplier: 1,
		ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{"fast/720p", "fast/480p", "multi"}},
	}
	group.ModelPricing = []ChannelModelPricing{
		{Models: []string{"Fast/720p", "multi"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{
			videoCatalogTestRule("", 4, 15, false, VideoRelayPricePerSecond, 0.53),
		}},
		{Models: []string{"fast/*"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{
			videoCatalogTestRule("480p", 4, 15, false, VideoRelayPricePerSecond, 0.3),
			videoCatalogTestRule("480p", 4, 15, true, VideoRelayPricePerSecond, 0.4),
		}},
	}
	fast720 := videoCatalogTestAccount(group.ID, []string{"Fast/720p"}, map[string]any{
		"resolutions": []string{"720p"}, "min_seconds": 4, "max_seconds": 15, "default_seconds": 5,
		"reference_limits": map[string]any{
			"max_images": 9, "max_audios": 3, "max_videos": 3, "max_total": 12,
			"allow_audio_only": true, "reference_resolutions": []string{"720p"},
		},
	})
	fast480 := videoCatalogTestAccount(group.ID, []string{"fast/480p"}, map[string]any{
		"resolutions": []string{"480p"}, "min_seconds": 4, "max_seconds": 15, "default_seconds": 5,
		"reference_limits": map[string]any{
			"max_images": 9, "max_audios": 3, "max_videos": 3, "max_total": 8,
			"reference_resolutions": []string{"480p"},
		},
		"reference_upstream_limits": map[string]any{"audio_total_max_seconds": 7.5, "video_total_le_output": true},
	})
	multi720 := videoCatalogTestAccount(group.ID, []string{"multi"}, map[string]any{
		"resolutions": []string{"720p"}, "min_seconds": 4, "max_seconds": 15, "default_seconds": 5,
		"reference_limits": map[string]any{
			"max_images": 30, "max_total": 30, "reference_resolutions": []string{"720p"},
		},
	})
	multi1080 := videoCatalogTestAccount(group.ID, []string{"multi"}, map[string]any{
		"resolutions": []string{"1080p"}, "min_seconds": 5, "max_seconds": 10, "default_seconds": 5,
		"reference_limits": map[string]any{"max_images": 0, "max_videos": 0, "max_total": 0},
	})
	cache := &videoCatalogTestCache{hit: true, accounts: []Account{fast720, fast480, multi720, multi1080, multi720}}
	repo := &videoCatalogTestRepo{accounts: cache.accounts}
	cfg := &config.Config{}
	cfg.Server.MaxRequestBodySize = 16 << 20
	cfg.Gateway.Scheduling.DbFallbackEnabled = true
	gateway := &OpenAIGatewayService{
		cfg: cfg, accountRepo: repo, schedulerSnapshot: &SchedulerSnapshotService{cfg: cfg, cache: cache, accountRepo: repo},
	}

	got, err := gateway.VideoCatalogForKey(ctx, &APIKey{Group: group})
	require.NoError(t, err)
	require.Len(t, got, 3)
	require.NotContains(t, got, "fast/720p")
	require.Equal(t, 1, cache.calls)
	require.Zero(t, repo.calls)
	require.EqualValues(t, 16<<20, got["Fast/720p"].MaxCreateBodyBytes)
	row := got["Fast/720p"].Combinations[0]
	require.Equal(t, "not_open_for_group", row.ReferenceVideoStatus)
	require.Equal(t, VideoModelSeconds{Min: 4, Max: 15}, row.Seconds)
	require.Equal(t, 9, *row.References.MaxImages)
	require.Equal(t, 3, *row.References.MaxAudios)
	require.Zero(t, *row.References.MaxVideos)
	require.Equal(t, 12, *row.References.MaxTotal)
	require.Equal(t, VideoModelPrice{Unit: "per_output_second", Amount: 0.53}, row.Price)
	refRows := got["fast/480p"].Combinations
	require.Len(t, refRows, 2)
	require.Empty(t, refRows[0].ReferenceVideoStatus)
	require.Equal(t, 1, refRows[1].References.MinVideos)
	require.Equal(t, 7, *refRows[1].References.MaxImages, "one reference slot is reserved for video")
	require.Equal(t, 0.4, refRows[1].Price.Amount)
	require.Nil(t, refRows[0].References.UpstreamDurationLimits.VideoTotalLEOutput)
	require.True(t, *refRows[1].References.UpstreamDurationLimits.VideoTotalLEOutput)
	require.Len(t, got["multi"].Combinations, 2, "only exact duplicates are removed")
	for _, combination := range got["multi"].Combinations {
		if combination.Resolution == "720p" {
			require.Equal(t, 30, *combination.References.MaxImages)
		} else {
			require.Equal(t, "1080p", combination.Resolution)
			require.Zero(t, *combination.References.MaxImages)
		}
	}

	cache.hit = false
	fallback, err := gateway.VideoCatalogForKey(ctx, &APIKey{Group: group})
	require.NoError(t, err)
	require.Equal(t, got, fallback)
	require.Equal(t, 2, cache.calls)
	require.Equal(t, 1, repo.calls)

	group.RequirePrivacySet = true
	repo.accounts = append([]Account(nil), repo.accounts...)
	repo.accounts[1].Extra = map[string]any{"privacy_mode": PrivacyModeTrainingOff}
	private, err := gateway.VideoCatalogForKey(ctx, &APIKey{Group: group})
	require.NoError(t, err)
	require.Len(t, private, 1)
	require.NotNil(t, private["fast/480p"])

	group.AllowImageGeneration = false
	groupModels, err := gateway.VideoCatalogForKey(ctx, &APIKey{Group: group})
	require.NoError(t, err)
	require.Empty(t, groupModels)
	require.Equal(t, 3, cache.calls, "groups without video permission never read a snapshot")
	require.Equal(t, 2, repo.calls)
}

func TestVideoCatalogLegacyPriceAndUnknownLimits(t *testing.T) {
	group := &Group{ID: 12, Platform: PlatformOpenAI, AllowImageGeneration: true, RateMultiplier: 0}
	unitPrice := 1.25
	group.ModelPricing = []ChannelModelPricing{{
		Models: []string{"legacy"}, BillingMode: BillingModeVideo, PerRequestPrice: &unitPrice,
	}}
	account := videoCatalogTestAccount(group.ID, []string{"legacy"}, map[string]any{
		"resolutions": []string{"720p"}, "default_seconds": 10, "allowed_seconds": []int{5, 10, 15},
	})
	gateway := &OpenAIGatewayService{accountRepo: &videoCatalogTestRepo{accounts: []Account{account}}}
	got, err := gateway.VideoCatalogForKey(context.Background(), &APIKey{Group: group})
	require.NoError(t, err)
	require.Len(t, got["legacy"].Combinations, 1)
	row := got["legacy"].Combinations[0]
	require.Equal(t, []int{5, 10, 15}, row.Seconds.Values)
	require.Equal(t, "unknown", row.ReferenceVideoStatus)
	require.Nil(t, row.References.MaxVideos)
	require.Equal(t, 1, *row.References.MaxImages)
	require.Equal(t, VideoModelPrice{Unit: "per_output_second", Amount: 0}, row.Price)
	raw, err := json.Marshal(row)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "max_videos")
	require.Contains(t, string(raw), `"amount":0`)
}

func TestVideoCatalogTreatsColdChannelErrorAndItsCachedResultAsUnavailable(t *testing.T) {
	group := &Group{ID: 27, Platform: PlatformOpenAI, AllowImageGeneration: true, RateMultiplier: 1,
		ModelPricing: []ChannelModelPricing{{Models: []string{"video"}, BillingMode: BillingModeVideo,
			VideoRules: []VideoRelayPriceRule{videoCatalogTestRule("720p", 4, 10, false, VideoRelayPricePerItem, 1)}}},
	}
	account := videoCatalogTestAccount(group.ID, []string{"video"}, map[string]any{
		"resolutions": []string{"720p"}, "min_seconds": 4, "max_seconds": 10, "default_seconds": 5,
	})
	reads := 0
	repo := &mockChannelRepository{listAllFn: func(context.Context) ([]Channel, error) {
		reads++
		return nil, errors.New("unavailable")
	}}
	gateway := &OpenAIGatewayService{
		accountRepo:    &videoCatalogTestRepo{accounts: []Account{account}},
		channelService: NewChannelService(repo, nil, nil, nil, nil),
	}
	for i := 0; i < 2; i++ {
		models, err := gateway.VideoCatalogForKey(context.Background(), &APIKey{Group: group})
		require.Error(t, err)
		require.Empty(t, models)
	}
	require.Equal(t, 1, reads, "the second failure uses the existing short-lived error cache")
	lookup, err := gateway.channelService.lookupGroupChannel(context.Background(), group.ID)
	require.NoError(t, err, "ordinary channel callers keep their existing fallback")
	require.Nil(t, lookup)
}

func TestVideoCatalogKeepsExactChannelAliasAndLegacyStoredAmounts(t *testing.T) {
	group := &Group{ID: 27, Platform: PlatformOpenAI, AllowImageGeneration: true, RateMultiplier: 1}
	price := 1e9
	group.ModelPricing = []ChannelModelPricing{{Models: []string{"video-*"}, BillingMode: BillingModeVideo, PerRequestPrice: &price}}
	account := videoCatalogTestAccount(group.ID, []string{"base"}, map[string]any{
		"resolutions": []string{"720p"}, "min_seconds": 4, "max_seconds": 15, "default_seconds": 5,
	})
	channels := populateChannelCache([]Channel{{
		ID: 12, Status: StatusActive, GroupIDs: []int64{group.ID},
		ModelMapping: map[string]map[string]string{PlatformOpenAI: {"Video-Fast": "base"}},
		ModelPricing: []ChannelModelPricing{{Platform: PlatformOpenAI, Models: []string{"video-fast"}}},
	}}, map[int64]string{group.ID: PlatformOpenAI})
	gateway := &OpenAIGatewayService{accountRepo: &videoCatalogTestRepo{accounts: []Account{account}}}
	got, err := gateway.videoCatalogForGroup(context.Background(), group, func() (*channelLookup, error) {
		return channels.lookupGroupChannel(context.Background(), group.ID), nil
	}, func() float64 { return 1 })
	require.NoError(t, err)
	require.NotNil(t, got["Video-Fast"])
	require.Equal(t, VideoModelSeconds{Min: 4, Max: 9}, got["Video-Fast"].Combinations[0].Seconds)

	adjusted, err := gateway.videoCatalogForGroup(context.Background(), group, func() (*channelLookup, error) {
		return channels.lookupGroupChannel(context.Background(), group.ID), nil
	}, func() float64 { return 2 })
	require.NoError(t, err)
	require.NotNil(t, adjusted["Video-Fast"])
	require.Equal(t, VideoModelSeconds{Min: 4, Max: 4}, adjusted["Video-Fast"].Combinations[0].Seconds,
		"the effective charge can reach the usage limit before the base cost")
}

func TestVideoCatalogPlazaDoesNotAttachChannelVideoPriceToTokenRow(t *testing.T) {
	cost := 9.9
	channel := Channel{
		ID: 4, Status: StatusActive, GroupIDs: []int64{10},
		ModelMapping: map[string]map[string]string{PlatformOpenAI: {"gpt-5.4": "video-target"}},
		ModelPricing: []ChannelModelPricing{{
			Platform: PlatformOpenAI, Models: []string{"video-target"},
			BillingMode: BillingModeVideo, PerRequestPrice: &cost,
		}},
	}
	group := Group{ID: 10, Platform: PlatformOpenAI, AllowImageGeneration: true, RateMultiplier: 1,
		ModelPricing: []ChannelModelPricing{{
			Models: []string{"gpt-5.4"}, BillingMode: BillingModeVideo,
			VideoRules: []VideoRelayPriceRule{videoCatalogTestRule("720p", 4, 15, false, VideoRelayPricePerSecond, 0.53)},
		}},
	}
	plaza := newPlazaServiceWithBilling([]Channel{channel}, []Group{group}, map[int64]string{10: PlatformOpenAI},
		newStubPricingServiceFromJSON(t, openAILadderCatalogJSON))
	plaza.videoGateway = &OpenAIGatewayService{accountRepo: &videoCatalogTestRepo{err: errors.New("configuration temporarily unavailable")}}
	result, err := plaza.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, result, 1)
	require.Equal(t, VideoCatalogTemporarilyUnavailable, result[0].VideoCatalog)
	model := plazaModelsByName(result[0].Models)["gpt-5.4"]
	require.Nil(t, model.Video)
	require.NotNil(t, model.Pricing)
	require.Equal(t, BillingModeToken, model.Pricing.BillingMode)
	require.NotNil(t, model.Pricing.InputPrice)
	require.NotNil(t, model.OfficialPricing)
	require.Nil(t, model.Pricing.PerRequestPrice)
	group.VideoPresentation = map[string]VideoModelPresentation{"gpt-5.4": {Paused: true}}
	plaza = newPlazaServiceWithBilling([]Channel{channel}, []Group{group}, map[int64]string{10: PlatformOpenAI}, newStubPricingServiceFromJSON(t, openAILadderCatalogJSON))
	plaza.videoGateway = &OpenAIGatewayService{accountRepo: &videoCatalogTestRepo{}}
	result, err = plaza.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, result, 1)
	model = plazaModelsByName(result[0].Models)["gpt-5.4"]
	require.Nil(t, model.Video)
	require.NotNil(t, model.Pricing)
	require.Equal(t, BillingModeToken, model.Pricing.BillingMode)
	require.Nil(t, model.Pricing.PerRequestPrice)
}

type panelVideoGroupRepo struct {
	GroupRepository
	groups []Group
	calls  int
}

func (r *panelVideoGroupRepo) ListVideoCatalogGroups(context.Context, bool) ([]Group, error) {
	r.calls++
	return r.groups, nil
}

type panelVideoSubscriptionRepo struct {
	UserSubscriptionRepository
	calls int
}

func (r *panelVideoSubscriptionRepo) ListActiveByUserID(context.Context, int64) ([]UserSubscription, error) {
	r.calls++
	return nil, nil
}

type panelVideoRateRepo struct {
	UserGroupRateRepository
	calls int
}

func (r *panelVideoRateRepo) GetByUserID(context.Context, int64) (map[int64]float64, error) {
	r.calls++
	return map[int64]float64{8: 2}, nil
}
func TestVideoPanelCatalogSharesCombinationsAndVisibleGroups(t *testing.T) {
	ctx := context.Background()
	group := Group{ID: 8, Name: "video-group", Platform: PlatformOpenAI, Status: StatusActive, SubscriptionType: SubscriptionTypeStandard, AllowImageGeneration: true, RateMultiplier: 1,
		VideoPresentation: map[string]VideoModelPresentation{"video-a": {Note: "Recommended", Rank: 1}},
		ModelPricing:      []ChannelModelPricing{{Platform: PlatformOpenAI, Models: []string{"video-a"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{videoCatalogTestRule("720p", 5, 10, false, VideoRelayPricePerSecond, 0.5)}}}}
	hidden := group
	hidden.ID = 9
	hidden.IsExclusive = true
	account := videoCatalogTestAccount(group.ID, []string{"video-a"}, map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 10, "default_seconds": 5})
	account.Credentials[VideoSuccessRouteKey] = VideoSuccessRoute(&account)
	cache := &videoCatalogTestCache{hit: true, accounts: []Account{account}}
	accounts := &videoCatalogTestRepo{accounts: cache.accounts}
	cfg := &config.Config{}
	settings := NewSettingService(newMockSettingRepo(), cfg)
	gateway := &OpenAIGatewayService{cfg: cfg, settingService: settings, schedulerSnapshot: &SchedulerSnapshotService{cfg: cfg, cache: cache, accountRepo: accounts}, accountRepo: accounts}
	groups := &panelVideoGroupRepo{groups: []Group{group, hidden}}
	service := &ModelPlazaService{videoGateway: gateway, groupRepo: groups}
	sub := &panelVideoSubscriptionRepo{}
	rates := &panelVideoRateRepo{}
	keyService := &APIKeyService{userSubRepo: sub, userGroupRateRepo: rates}
	user, err := service.UserVideoCatalog(ctx, keyService, 1, nil, false)
	require.NoError(t, err)
	require.Len(t, user, 1)
	require.Len(t, user[0].Models, 1)
	require.Equal(t, 1, groups.calls)
	require.Equal(t, 1, sub.calls)
	require.Equal(t, 1, rates.calls)
	require.Equal(t, 1, cache.calls)
	require.Zero(t, accounts.calls)
	require.Nil(t, user[0].Models[0].Source)
	require.Equal(t, 1.0, user[0].Models[0].Video.Combinations[0].Price.Amount)
	require.Equal(t, "Recommended", user[0].Models[0].Video.Presentation.Note)
	admin, err := service.AdminVideoCatalog(ctx, 8)
	require.NoError(t, err)
	require.NotNil(t, admin.Selected)
	require.Len(t, admin.Selected.Models, 1)
	require.Equal(t, 0.5, admin.Selected.Models[0].Video.Combinations[0].Price.Amount)
	require.Equal(t, 0, admin.Selected.Models[0].Source.PriceCardIndex)
	require.Equal(t, "private-upstream", admin.Selected.Models[0].Source.Accounts[0].BaseModel)
	require.Equal(t, 2, cache.calls)
	supply := admin.Selected.Models[0].Supply
	require.Len(t, supply, 64)
	now := time.Now().UTC().Truncate(time.Second)
	n, total := 0, 12
	record := VideoSuccessRecord{Scope: "720p", Kind: "output", Start: now.Add(-time.Hour), End: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour), RealOnly: true, Successes: &n, Requests: &total}
	group.VideoPresentation["video-a"] = VideoModelPresentation{Success: &VideoSuccessManual{Supply: supply, Manual: []VideoSuccessRecord{record}}}
	user, err = service.UserVideoCatalog(ctx, keyService, 1, nil, false)
	require.NoError(t, err)
	require.Equal(t, 3, cache.calls)
	group.VideoRateIndependent = true
	group.VideoRateMultiplier = 2
	catalog, err := gateway.VideoCatalogForKey(ctx, &APIKey{Group: &group})
	require.NoError(t, err)
	require.Equal(t, 4, cache.calls)
	stat := catalog["video-a"].Combinations[0].UpstreamSuccess
	require.NotNil(t, stat)
	require.Zero(t, stat.Percent)
	require.Nil(t, stat.Successes)
	require.Nil(t, stat.Requests)
	require.Equal(t, stat, user[0].Models[0].Video.Combinations[0].UpstreamSuccess)
	raw, err := json.Marshal(user)
	require.NoError(t, err)
	require.Equal(t, "manual", stat.Source)
	for _, private := range []string{supply, `"manual":`, "private-upstream", "synthetic", "video.example"} {
		require.NotContains(t, string(raw), private)
	}
	require.NotContains(t, string(raw), `"requests":`)
	admin, err = service.AdminVideoCatalog(ctx, 8)
	require.NoError(t, err)
	require.Equal(t, &total, admin.Selected.Models[0].Video.Combinations[0].UpstreamSuccess.Requests)
	require.NoError(t, settings.SaveVideoSuccessSource(ctx, VideoSuccessSource{ShowCounts: true}))
	catalog, err = gateway.VideoCatalogForKey(ctx, &APIKey{Group: &group})
	require.NoError(t, err)
	require.Equal(t, &total, catalog["video-a"].Combinations[0].UpstreamSuccess.Requests)
	require.NoError(t, settings.SaveVideoSuccessSource(ctx, VideoSuccessSource{Sites: []VideoStatsSiteInput{{Host: "video.example", Metric: "output"}}}))
	builtIn := settings.videoSuccessSnapshot()
	successes, requests := 891, 1086
	builtIn.sites = map[string]videoStatsResult{"video.example": {
		at: now, expires: now.Add(time.Hour),
		models: map[string]videostats.Result{"private-upstream": {Successes: &successes, Requests: &requests}},
	}}
	settings.videoSuccess.current.Store(&builtIn)
	catalog, err = gateway.VideoCatalogForKey(ctx, &APIKey{Group: &group})
	require.NoError(t, err)
	display := catalog["video-a"].Combinations[0].UpstreamSuccess
	require.NotNil(t, display)
	require.Equal(t, 82.04, display.Percent)
	require.Equal(t, "feed", display.Source)
	require.Nil(t, display.Requests)
	cache.accounts[0].Credentials["base_url"] = "https://other.example/v1"
	cache.accounts[0].Credentials[VideoSuccessRouteKey] = VideoSuccessRoute(&cache.accounts[0])
	catalog, err = gateway.VideoCatalogForKey(ctx, &APIKey{Group: &group})
	require.NoError(t, err)
	require.Nil(t, catalog["video-a"].Combinations[0].UpstreamSuccess)
	with := false
	group.VideoPresentation["video-a"] = VideoModelPresentation{Note: "keep", PausedSpecs: []VideoSpecPause{{"720p", 5, 10, &with}}}
	admin, err = service.AdminVideoCatalog(ctx, 8)
	require.NoError(t, err)
	require.Empty(t, admin.Selected.Models)
	require.Len(t, admin.Selected.PausedModels, 1)
	require.Equal(t, "video-a", admin.Selected.PausedModels[0].ID)
	require.NotEmpty(t, admin.Selected.PausedModels[0].Source.Accounts)
	catalog, err = gateway.VideoCatalogForKey(ctx, &APIKey{Group: &group})
	require.NoError(t, err)
	require.Empty(t, catalog)
}

func TestOperationsCatalogAndPausedViews(t *testing.T) {
	ctx := context.Background()
	p := &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{GroupIDs: []int64{8}, Permissions: []string{"groups.full"}}}}}
	scoped := adminaccess.WithPrincipal(ctx, p)
	group := Group{ID: 8, Platform: PlatformOpenAI, Status: StatusActive, SubscriptionType: SubscriptionTypeStandard, AllowImageGeneration: true, RateMultiplier: 1,
		ModelPricing: []ChannelModelPricing{{Platform: PlatformOpenAI, Models: []string{"video-a"}, BillingMode: BillingModeVideo, VideoRules: []VideoRelayPriceRule{videoCatalogTestRule("720p", 5, 10, false, VideoRelayPricePerSecond, 0.5)}}}}
	other := group
	other.ID = 9
	a := videoCatalogTestAccount(8, []string{"video-a"}, map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 10, "default_seconds": 5})
	a.Credentials[VideoSuccessRouteKey] = VideoSuccessRoute(&a)
	repo := &videoCatalogTestRepo{accounts: []Account{a}}
	plaza := &ModelPlazaService{videoGateway: &OpenAIGatewayService{cfg: &config.Config{}, accountRepo: repo}, groupRepo: &panelVideoGroupRepo{groups: []Group{group, other}}}
	catalog, err := plaza.AdminVideoCatalog(scoped, 0)
	require.NoError(t, err)
	require.Len(t, catalog.Groups, 1)
	require.NotNil(t, catalog.Selected)
	require.Len(t, catalog.Selected.Models, 1)
	require.NotEmpty(t, catalog.Selected.Models[0].OfficialSlots)
	require.NotEmpty(t, catalog.Selected.Models[0].Supply)
	_, err = plaza.AdminVideoCatalog(scoped, 9)
	require.ErrorIs(t, err, ErrGroupNotFound)
	_, err = plaza.WithVideoView(ctx, "official")
	require.ErrorIs(t, err, ErrGroupNotFound)
	row := videoOperationsRow()
	row.Set("model_pricing", group.ModelPricing)
	fields := ScopedGroupPriceRow{"expected_updated_at": row["updated_at"]}
	fields.Set("video_sale_patch", map[string]string{"action": "pause", "model": "video-a"})
	changes, err := ApplyScopedGroupPricePatch(row, fields, &p.Policy, 8)
	require.NoError(t, err)
	row["video_presentation"] = changes["video_presentation"]
	repo.accounts = nil
	for _, view := range []string{"sale", "official"} {
		vctx, err := plaza.WithVideoView(scoped, view)
		require.NoError(t, err)
		projection, err := VideoViewFromContext(vctx).Project(vctx, 8, row)
		require.NoError(t, err)
		require.Contains(t, string(projection["video_models"]), "video-a")
		if view == "sale" {
			require.Contains(t, string(projection["video_models"]), "paused")
		}
		_, err = VideoViewFromContext(vctx).Project(vctx, 9, row)
		require.ErrorIs(t, err, ErrGroupNotFound)
	}
	fields.Set("video_sale_patch", map[string]string{"action": "resume", "model": "video-a"})
	_, err = applyVideoSale(row, fields, &p.Policy, 8, &videoResumeSource{})
	require.Error(t, err)
	require.True(t, DecodeVideoPresentation(row["video_presentation"])["video-a"].Paused)
	changes, err = applyVideoSale(row, fields, &p.Policy, 8, &videoResumeSource{lanes: []*Account{&a}})
	require.NoError(t, err)
	require.False(t, DecodeVideoPresentation(changes["video_presentation"])["video-a"].Paused)
	p.Policy.GlobalPermissions = []string{"video.full"}
	p.Policy.Rules = append(p.Policy.Rules, adminaccess.Rule{Permissions: []string{"accounts.full"}, GroupIDs: []int64{8}, AccountTypes: []string{"apikey"}})
	both := adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(scoped))
	a.GroupIDs = []int64{9}
	repo.accounts = []Account{a}
	plaza.groupRepo = &panelVideoGroupRepo{groups: []Group{group, other}}
	catalog, err = plaza.AdminVideoCatalog(both, 9)
	require.NoError(t, err)
	require.Len(t, catalog.Groups, 2)
	require.Len(t, catalog.Selected.Models, 1)
	require.NotEmpty(t, catalog.Selected.Models[0].OfficialSlots)
}

func TestCompositeVideoCatalogIncludesOnlyRuleGroupsAndPreservesSpecs(t *testing.T) {
	ctx := context.Background()
	group := Group{ID: 8, Name: "fixture video", Platform: PlatformOpenAI, Status: StatusActive,
		SubscriptionType: SubscriptionTypeStandard, AllowImageGeneration: true, RateMultiplier: 1,
		ModelPricing: []ChannelModelPricing{{Platform: PlatformOpenAI, Models: []string{"video-a"}, BillingMode: BillingModeVideo,
			VideoRules: []VideoRelayPriceRule{videoCatalogTestRule("720p", 5, 10, false, VideoRelayPricePerSecond, 0.5)}}},
	}
	account := videoCatalogTestAccount(group.ID, []string{"video-a"}, map[string]any{
		"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 10, "default_seconds": 5,
		"reference_limits": map[string]any{"max_images": 2, "max_total": 2, "reference_resolutions": []string{"720p"}},
	})
	accounts := &videoCatalogTestRepo{accounts: []Account{account}}
	cfg := &config.Config{}
	gateway := &OpenAIGatewayService{cfg: cfg, settingService: NewSettingService(newMockSettingRepo(), cfg), accountRepo: accounts}
	groups := &panelVideoGroupRepo{groups: []Group{group}}
	plaza := &ModelPlazaService{videoGateway: gateway, groupRepo: groups}
	before, err := plaza.AdminVideoCatalog(ctx, group.ID)
	require.NoError(t, err)
	require.NotNil(t, before.Selected)
	require.Len(t, before.Selected.Models, 1)

	group.Platform = PlatformComposite
	plainComposite := Group{ID: 9, Platform: PlatformComposite, Status: StatusActive, SubscriptionType: SubscriptionTypeStandard}
	noPriceOpenAI := Group{ID: 10, Platform: PlatformOpenAI, Status: StatusActive, SubscriptionType: SubscriptionTypeStandard}
	groups.groups = []Group{group, plainComposite, noPriceOpenAI}
	after, err := plaza.AdminVideoCatalog(ctx, group.ID)
	require.NoError(t, err)
	require.NotNil(t, after.Selected)
	require.Len(t, after.Selected.Models, 1)
	require.Equal(t, before.Selected.Models[0].Video.Combinations, after.Selected.Models[0].Video.Combinations)
	require.Len(t, after.Groups, 2)
	require.Equal(t, int64(8), after.Groups[0].ID)
	require.Equal(t, int64(10), after.Groups[1].ID)

	groups.groups = []Group{group, plainComposite}
	keyService := &APIKeyService{userSubRepo: &panelVideoSubscriptionRepo{}, userGroupRateRepo: &panelVideoRateRepo{}}
	user, err := plaza.UserVideoCatalog(ctx, keyService, 1, nil, false)
	require.NoError(t, err)
	require.Len(t, user, 1)
	require.Equal(t, group.ID, user[0].ID)
}
