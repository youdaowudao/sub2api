//go:build unit && !red_old

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type videoCatalogHandlerRepo struct {
	*gatewayModelsAccountRepoStub
	err   error
	reads int
}

func (r *videoCatalogHandlerRepo) ListModelAvailabilityCandidates(ctx context.Context, group *int64, platforms []string, include bool) ([]service.Account, error) {
	r.reads++
	if r.err != nil {
		return nil, r.err
	}
	return r.gatewayModelsAccountRepoStub.ListModelAvailabilityCandidates(ctx, group, platforms, include)
}

func TestOpenAIModelCatalogVideoAndDegradation(t *testing.T) {
	const id = "seedance2.0-fast(9图3视频3音频/4-15秒/720P/按秒)"
	const textID = "text-model"
	amount := 0.53
	group := &service.Group{ID: 8, Platform: service.PlatformOpenAI, Status: service.StatusActive,
		AllowImageGeneration: true, RateMultiplier: 1,
		ModelPricing: []service.ChannelModelPricing{{
			Models: []string{id}, BillingMode: service.BillingModeVideo,
			VideoRules: []service.VideoRelayPriceRule{{
				Resolution: "720p", MinSeconds: 4, MaxSeconds: 15, Unit: service.VideoRelayPricePerSecond, Price: &amount,
			}},
		}},
	}
	account := service.Account{
		ID: 92, GroupIDs: []int64{group.ID}, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true,
		Credentials: map[string]any{
			"api_key": "synthetic", "base_url": "https://video.example/v1",
			"openai_capabilities": []string{"videos", "media_multi_endpoint", "chat_completions"},
			"model_mapping":       map[string]any{id: "private-upstream-model", textID: textID},
			"openai_videos": map[string]any{
				"resolutions": []string{"720p"}, "min_seconds": 4, "max_seconds": 15, "default_seconds": 5,
				"cost_rules": []service.VideoRelayPriceRule{{MinSeconds: 4, MaxSeconds: 15, Unit: service.VideoRelayPricePerSecond, Price: &amount}},
				"reference_limits": map[string]any{
					"max_images": 9, "max_audios": 3, "max_videos": 3, "max_total": 12,
					"reference_resolutions": []string{"720p"}, "allow_audio_only": true,
				},
			},
		},
	}
	repo := &videoCatalogHandlerRepo{gatewayModelsAccountRepoStub: &gatewayModelsAccountRepoStub{
		byGroup: map[int64][]service.Account{group.ID: {account}},
	}}
	handler := newGatewayModelsHandlerForTest(repo)
	handler.openAIGatewayService = service.NewOpenAIGatewayService(repo, nil, nil, nil, nil, nil, nil, &config.Config{},
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)

	request := func(model string, etag string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
		c.Request.Header.Set("If-None-Match", etag)
		if model != "" {
			c.Params = gin.Params{{Key: "model", Value: model}}
		}
		c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{GroupID: &group.ID, Group: group})
		handler.Models(c)
		return recorder
	}

	list := request("", "")
	require.Equal(t, http.StatusOK, list.Code, list.Body.String())
	require.Empty(t, list.Header().Get("ETag"))
	for _, field := range []string{`"cost":`, "model_costs", "cost_rules", "margin_percent", "reference_margin_percent", "reference_cost_per_second", "cost_reason", "cost_unavailable", "price_warning_margin_percent"} {
		require.NotContains(t, list.Body.String(), field)
	}

	var catalog struct {
		Data []struct {
			ID    string          `json:"id"`
			Video json.RawMessage `json:"video"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(list.Body.Bytes(), &catalog))
	require.Len(t, catalog.Data, 2)
	require.Equal(t, id, catalog.Data[0].ID)
	require.Contains(t, string(catalog.Data[0].Video), `"reference_video_status":"not_open_for_group"`)
	require.Contains(t, string(catalog.Data[0].Video), `"price":{"unit":"per_output_second","amount":0.53}`)
	require.Equal(t, textID, catalog.Data[1].ID)
	require.Empty(t, catalog.Data[1].Video)
	require.NotContains(t, list.Body.String(), "private-upstream-model")
	require.NotContains(t, list.Body.String(), "synthetic")
	t.Logf("video_models_fixture=%s", list.Body.String())

	single := request(id, "")
	require.Equal(t, http.StatusOK, single.Code, single.Body.String())
	var record struct {
		Video json.RawMessage `json:"video"`
	}
	require.NoError(t, json.Unmarshal(single.Body.Bytes(), &record))
	require.JSONEq(t, string(catalog.Data[0].Video), string(record.Video))

	repo.err = errors.New("snapshot unavailable")
	degraded := request("", "*")
	require.Equal(t, http.StatusOK, degraded.Code)
	require.Equal(t, "no-store", degraded.Header().Get("Cache-Control"))
	require.Empty(t, degraded.Header().Get("ETag"))
	require.Contains(t, degraded.Body.String(), `"video_catalog":"temporarily_unavailable"`)
	require.Contains(t, degraded.Body.String(), textID)
	require.NotContains(t, degraded.Body.String(), `"video":`)
	require.Equal(t, http.StatusServiceUnavailable, request(id, "").Code)
	require.Equal(t, http.StatusOK, request(textID, "").Code)
	require.Equal(t, 5, repo.reads)
	repo.err = nil
	group.VideoPresentation = map[string]service.VideoModelPresentation{id: {Paused: true}}
	paused := request("", "")
	require.Equal(t, http.StatusOK, paused.Code)
	require.NotContains(t, paused.Body.String(), strconv.Quote(id))
	require.Contains(t, paused.Body.String(), strconv.Quote(textID))
	require.Equal(t, http.StatusNotFound, request(id, "").Code)

	t.Run("in-place switch to composite", func(t *testing.T) {
		group.Platform = service.PlatformComposite
		group.VideoPresentation = nil
		switched := request("", "")
		require.Equal(t, http.StatusOK, switched.Code, switched.Body.String())
		require.JSONEq(t, list.Body.String(), switched.Body.String())

		group.VideoPresentation = map[string]service.VideoModelPresentation{id: {Paused: true}}
		switched = request("", "")
		require.Equal(t, http.StatusOK, switched.Code, switched.Body.String())
		require.JSONEq(t, paused.Body.String(), switched.Body.String())
	})
}

func TestOpenAIModelCatalogPinnedUsesFinishedVideoETag(t *testing.T) {
	const videoID = "video/fast"
	text := newPinnedCodexAccount(1, service.StatusActive, true, false)
	video := newPinnedCodexAccount(2, service.StatusActive, true, false)
	video.GroupIDs = []int64{14}
	video.Credentials["model_mapping"] = map[string]any{videoID: "private-video"}
	video.Credentials["openai_capabilities"] = []string{"videos"}
	video.Credentials["openai_videos"] = map[string]any{
		"resolutions": []string{"720p"}, "min_seconds": 4, "max_seconds": 15, "default_seconds": 5,
	}
	upstream := &codexModelsPinnedHTTPUpstream{
		bodies: map[int64]string{1: `{"data":[{"id":"text-model","metadata":{"keep":true},"video":{"invalid":true}}]}`},
	}
	gateway := service.NewOpenAIGatewayService(codexModelsFailoverAccountRepo{accounts: []service.Account{text, video}},
		nil, nil, nil, nil, nil, nil, &config.Config{}, nil, nil, nil, nil, nil,
		upstream, nil, nil, nil, nil, nil, nil, nil, nil)
	codex := &OpenAIGatewayHandler{gatewayService: gateway}
	amount := 0.53
	group := &service.Group{ID: 14, Platform: service.PlatformOpenAI, AllowImageGeneration: true, RateMultiplier: 1,
		CodexModelsManifestConfig: service.GroupCodexModelsManifestConfig{Enabled: true, AccountIDs: []int64{1}},
		ModelPricing: []service.ChannelModelPricing{{
			Models: []string{videoID}, BillingMode: service.BillingModeVideo,
			VideoRules: []service.VideoRelayPriceRule{{
				Resolution: "720p", MinSeconds: 4, MaxSeconds: 15, Unit: service.VideoRelayPricePerSecond, Price: &amount,
			}},
		}},
	}
	first := performOrdinaryPinnedModelsRequest(t, codex, group, "/v1/models", "")
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	require.Contains(t, first.Body.String(), `"metadata":{"keep":true}`)
	require.NotContains(t, first.Body.String(), `"invalid":true`)
	require.Contains(t, first.Body.String(), `"id":"video/fast"`)
	require.Contains(t, first.Body.String(), `"amount":0.53`)
	etag := first.Header().Get("ETag")
	require.Equal(t, service.CodexModelsManifestETag(first.Body.Bytes()), etag)
	reused := performOrdinaryPinnedModelsRequest(t, codex, group, "/v1/models", etag)
	require.Equal(t, http.StatusNotModified, reused.Code)

	otherRate := *group
	otherRate.RateMultiplier = 1.15
	adjusted := performOrdinaryPinnedModelsRequest(t, codex, &otherRate, "/v1/models", etag)
	require.Equal(t, http.StatusOK, adjusted.Code, adjusted.Body.String())
	require.Contains(t, adjusted.Body.String(), `"amount":0.6095`)
	require.NotEqual(t, etag, adjusted.Header().Get("ETag"))
	group.VideoPresentation = map[string]service.VideoModelPresentation{videoID: {Paused: true}}
	paused := performOrdinaryPinnedModelsRequest(t, codex, group, "/v1/models", etag)
	require.Equal(t, http.StatusOK, paused.Code)
	require.NotContains(t, paused.Body.String(), videoID)
	require.Contains(t, paused.Body.String(), "text-model")
	require.NotEqual(t, etag, paused.Header().Get("ETag"))
}

type videoCatalogPlazaGroupRepo struct {
	service.GroupRepository
	groups []service.Group
}

func (r videoCatalogPlazaGroupRepo) ListActive(context.Context) ([]service.Group, error) {
	return r.groups, nil
}

type videoCatalogPlazaAccountRepo struct {
	*gatewayModelsAccountRepoStub
	failGroup  int64
	readGroups []int64
}

func (r *videoCatalogPlazaAccountRepo) ListModelAvailabilityCandidates(ctx context.Context, group *int64, platforms []string, include bool) ([]service.Account, error) {
	if group != nil {
		r.readGroups = append(r.readGroups, *group)
		if *group == r.failGroup {
			return nil, errors.New("snapshot unavailable")
		}
	}
	return r.gatewayModelsAccountRepoStub.ListModelAvailabilityCandidates(ctx, group, platforms, include)
}

type videoCatalogPlazaUserRepo struct{ service.UserRepository }

func (videoCatalogPlazaUserRepo) GetByID(context.Context, int64) (*service.User, error) {
	return &service.User{AllowedGroups: []int64{1, 2}, RestrictPublicGroups: true}, nil
}

type videoCatalogPlazaSubscriptionRepo struct {
	service.UserSubscriptionRepository
}

func (videoCatalogPlazaSubscriptionRepo) ListActiveByUserID(context.Context, int64) ([]service.UserSubscription, error) {
	return nil, nil
}

type videoCatalogPlazaRateRepo struct {
	service.UserGroupRateRepository
}

func (videoCatalogPlazaRateRepo) GetByUserAndGroup(context.Context, int64, int64) (*float64, error) {
	rate := 1.15
	return &rate, nil
}

func (videoCatalogPlazaRateRepo) GetByUserID(context.Context, int64) (map[int64]float64, error) {
	return map[int64]float64{1: 1.15}, nil
}

func TestVideoCatalogPlazaVisibilityDegradationAndKeyParity(t *testing.T) {
	amount := 0.53
	group := service.Group{ID: 1, Platform: service.PlatformOpenAI, Status: service.StatusActive, IsExclusive: true,
		AllowImageGeneration: true, RateMultiplier: 1,
		ModelPricing: []service.ChannelModelPricing{{
			Models: []string{"*"}, BillingMode: service.BillingModeVideo,
			VideoRules: []service.VideoRelayPriceRule{{
				Resolution: "720p", MinSeconds: 4, MaxSeconds: 15, Unit: service.VideoRelayPricePerSecond, Price: &amount,
			}},
		}},
	}
	broken := group
	broken.ID, broken.IsExclusive = 2, false
	broken.ModelPricing = append(append([]service.ChannelModelPricing(nil), broken.ModelPricing...), service.ChannelModelPricing{
		Models: []string{"legacy/clip"}, BillingMode: service.BillingModeVideo, PerRequestPrice: &amount,
	})
	hidden := broken
	hidden.ID = 3
	groups := videoCatalogPlazaGroupRepo{groups: []service.Group{group, broken, hidden}}
	tokenPrice := 0.001
	channels := plazaVideoChannelRepo{channels: []service.Channel{{
		ID: 92, Status: service.StatusActive, GroupIDs: []int64{broken.ID},
		ModelMapping: map[string]map[string]string{service.PlatformOpenAI: {"legacy/clip": "legacy-private"}},
	}, {
		ID: 93, Status: service.StatusActive, GroupIDs: []int64{group.ID, broken.ID, hidden.ID},
		ModelPricing: []service.ChannelModelPricing{{
			Platform: service.PlatformOpenAI, Models: []string{"text-model"}, BillingMode: service.BillingModeToken, InputPrice: &tokenPrice,
		}},
	}}}
	const videoID = "video/clip"
	account := service.Account{
		ID: 1, GroupIDs: []int64{group.ID}, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true,
		Credentials: map[string]any{
			"api_key": "synthetic", "base_url": "https://video.example/v1",
			"model_mapping":       map[string]any{videoID: "private-upstream"},
			"openai_capabilities": []string{"videos"},
			"openai_videos":       map[string]any{"resolutions": []string{"720p"}, "min_seconds": 4, "max_seconds": 15, "default_seconds": 5},
		},
	}
	repo := &videoCatalogPlazaAccountRepo{failGroup: broken.ID, gatewayModelsAccountRepoStub: &gatewayModelsAccountRepoStub{
		byGroup: map[int64][]service.Account{group.ID: {account}},
	}}
	cfg := &config.Config{}
	rates := videoCatalogPlazaRateRepo{}
	gateway := service.NewOpenAIGatewayService(repo, nil, nil, nil, nil, rates, nil, cfg,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	keys := service.NewAPIKeyService(nil, videoCatalogPlazaUserRepo{}, groups, videoCatalogPlazaSubscriptionRepo{}, rates, nil, cfg)
	plaza := NewModelPlazaHandler(service.ProvideModelPlazaService(channels, groups, nil, nil, nil, gateway), keys,
		service.NewSettingService(plazaVarySettingRepo{}, cfg))
	router := gin.New()
	router.GET("/api/v1/model-plaza", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 45})
	}, plaza.Get)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/model-plaza", nil))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))
	var response struct {
		Data struct {
			Groups []modelPlazaGroup `json:"groups"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	require.Equal(t, []int64{1, 2}, repo.readGroups, "restricted public group is filtered before its video read")
	require.Len(t, response.Data.Groups, 2)
	healthy := response.Data.Groups[0]
	require.EqualValues(t, 1, healthy.ID)
	require.Empty(t, healthy.VideoCatalog)
	require.Len(t, healthy.Models, 2)
	require.Equal(t, "text-model", healthy.Models[0].Name)
	require.NotNil(t, healthy.Models[0].Pricing, "a wildcard video rule does not remove an ordinary price")
	require.Equal(t, videoID, healthy.Models[1].Name)
	require.NotNil(t, healthy.Models[1].Video)
	require.Equal(t, 0.6095, healthy.Models[1].Video.Combinations[0].Price.Amount)
	failed := response.Data.Groups[1]
	require.EqualValues(t, 2, failed.ID)
	require.Equal(t, service.VideoCatalogTemporarilyUnavailable, failed.VideoCatalog)
	require.Len(t, failed.Models, 2)
	require.Equal(t, "legacy/clip", failed.Models[0].Name)
	require.Nil(t, failed.Models[0].Pricing)
	require.Nil(t, failed.Models[0].OfficialPricing)
	require.NotNil(t, failed.Models[1].Pricing)

	keyHandler := newGatewayModelsHandlerForTest(repo)
	keyHandler.openAIGatewayService = gateway
	keyResponse := httptest.NewRecorder()
	keyContext, _ := gin.CreateTestContext(keyResponse)
	keyContext.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	keyContext.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{UserID: 45, GroupID: &group.ID, Group: &group})
	keyHandler.Models(keyContext)
	require.Equal(t, http.StatusOK, keyResponse.Code, keyResponse.Body.String())
	var catalog struct {
		Data []struct {
			ID    string                  `json:"id"`
			Video *service.VideoModelSpec `json:"video"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(keyResponse.Body.Bytes(), &catalog))
	require.Len(t, catalog.Data, 1)
	require.Equal(t, videoID, catalog.Data[0].ID)
	require.Equal(t, healthy.Models[1].Video, catalog.Data[0].Video)
}
