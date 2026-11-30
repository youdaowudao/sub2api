//go:build unit

package handler

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	alphaSearchClientModel   = "public-search"
	alphaSearchChannelModel  = "channel-search"
	alphaSearchUpstreamModel = "provider-search"
)

type alphaSearchRoutingCall struct {
	accountID int64
	model     string
	path      string
}

type alphaSearchRoutingUpstream struct {
	service.HTTPUpstream
	statuses map[int64]int
	calls    []alphaSearchRoutingCall
}

func (u *alphaSearchRoutingUpstream) Do(req *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	u.calls = append(u.calls, alphaSearchRoutingCall{accountID, gjson.GetBytes(body, "model").String(), req.URL.Path})
	status := u.statuses[accountID]
	if status == 0 {
		status = http.StatusOK
	}
	response := `{"encrypted_output":"fixture-ciphertext","output":"fixture search result"}`
	if status != http.StatusOK {
		response = `{"error":{"message":"fixture endpoint unavailable"}}`
	}
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {"application/json"}, "X-Request-Id": {"fixture-search"}},
		Body:       io.NopCloser(strings.NewReader(response)),
	}, nil
}

func alphaSearchRoutingAccount(id int64, mapping map[string]any, passthrough bool) service.Account {
	return service.Account{
		ID:          id,
		Platform:    service.PlatformOpenAI,
		Type:        service.AccountTypeAPIKey,
		Status:      service.StatusActive,
		Schedulable: true,
		Priority:    int(id),
		Credentials: map[string]any{
			"api_key":       "fixture-key",
			"base_url":      "https://example.com/v1",
			"model_mapping": mapping,
		},
		Extra: map[string]any{"openai_passthrough": passthrough},
	}
}

func alphaSearchRoutingChannel(billingSource string, pricedModels ...string) *service.Channel {
	channel := &service.Channel{
		ID:                 1,
		Status:             service.StatusActive,
		BillingModelSource: billingSource,
		RestrictModels:     len(pricedModels) > 0,
		ModelMapping: map[string]map[string]string{
			service.PlatformOpenAI: {alphaSearchClientModel: alphaSearchChannelModel},
		},
	}
	if len(pricedModels) > 0 {
		price := 1.0
		channel.ModelPricing = []service.ChannelModelPricing{{
			Platform:   service.PlatformOpenAI,
			Models:     pricedModels,
			InputPrice: &price,
		}}
	}
	return channel
}

func runAlphaSearchRoutingCase(t *testing.T, channel *service.Channel, accounts []service.Account, statuses map[int64]int) (*httptest.ResponseRecorder, []alphaSearchRoutingCall, []*service.UsageLog) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	groupID := int64(43001)
	price := 0.025
	group := &service.Group{ID: groupID, Platform: service.PlatformOpenAI, RateMultiplier: 2, WebSearchPricePerCall: &price}
	cfg := &config.Config{RunMode: config.RunModeSimple}
	cfg.Default.RateMultiplier = 1
	accountRepo := openAIImagesSizeRoutingAccountRepo{openAIImagesFailoverAccountRepo{accounts: accounts}}
	upstream := &alphaSearchRoutingUpstream{statuses: statuses}
	usageRepo := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 4)}
	var channelService *service.ChannelService
	if channel != nil {
		channel.GroupIDs = []int64{groupID}
		channelService = service.NewChannelService(&openAIWSUsageHandlerChannelRepoStub{
			channels:       []service.Channel{*channel},
			groupPlatforms: map[int64]string{groupID: service.PlatformOpenAI},
		}, nil, nil, nil, nil)
	}
	billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	gateway := service.NewOpenAIGatewayService(
		accountRepo, usageRepo, nil, nil, nil, nil, nil,
		cfg, nil, nil, service.NewBillingService(cfg, nil), nil, billing,
		upstream, &service.DeferredService{}, nil, nil, nil, channelService, nil, nil, nil,
	)
	h := NewOpenAIGatewayHandler(gateway, service.NewConcurrencyService(nil), billing, &service.APIKeyService{}, nil, nil, nil, nil, cfg)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/alpha/search", bytes.NewBufferString(
		`{"id":"fixture-session","model":"`+alphaSearchClientModel+`","commands":{"search_query":[{"q":"fixture"}]}}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{ID: 99, GroupID: &groupID, Group: group, User: &service.User{ID: 100}})
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 100, Concurrency: 0})
	h.AlphaSearch(c)
	// No worker pool: mandatory usage recording executes synchronously.
	logs := make([]*service.UsageLog, 0, len(usageRepo.created))
	for len(usageRepo.created) > 0 {
		logs = append(logs, <-usageRepo.created)
	}
	return rec, upstream.calls, logs
}

func TestOpenAIAlphaSearch_ChannelMappedAccountSelection(t *testing.T) {
	account := alphaSearchRoutingAccount(1, map[string]any{alphaSearchChannelModel: alphaSearchUpstreamModel}, false)
	rec, calls, logs := runAlphaSearchRoutingCase(t, alphaSearchRoutingChannel(service.BillingModelSourceChannelMapped), []service.Account{account}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, []alphaSearchRoutingCall{{1, alphaSearchUpstreamModel, "/v1/alpha/search"}}, calls)
	require.Equal(t, "fixture search result", gjson.Get(rec.Body.String(), "output").String())
	require.Len(t, logs, 1)
	require.Equal(t, alphaSearchClientModel, logs[0].RequestedModel)
	require.NotNil(t, logs[0].UpstreamModel)
	require.Equal(t, alphaSearchUpstreamModel, *logs[0].UpstreamModel)
	require.NotNil(t, logs[0].ModelMappingChain)
	require.Equal(t, alphaSearchClientModel+"→"+alphaSearchChannelModel+"→"+alphaSearchUpstreamModel, *logs[0].ModelMappingChain)
	require.InDelta(t, 0.025, logs[0].TotalCost, 1e-12)
	require.InDelta(t, 0.05, logs[0].ActualCost, 1e-12)
}

func TestOpenAIAlphaSearch_MappedModelFiltersAndFailover(t *testing.T) {
	accounts := []service.Account{
		alphaSearchRoutingAccount(1, map[string]any{alphaSearchClientModel: alphaSearchClientModel}, false),
		alphaSearchRoutingAccount(2, map[string]any{alphaSearchChannelModel: alphaSearchUpstreamModel}, false),
		alphaSearchRoutingAccount(3, map[string]any{alphaSearchChannelModel: alphaSearchUpstreamModel}, false),
	}
	rec, calls, logs := runAlphaSearchRoutingCase(t, alphaSearchRoutingChannel(service.BillingModelSourceChannelMapped), accounts, map[int64]int{2: http.StatusNotFound})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, []alphaSearchRoutingCall{{2, alphaSearchUpstreamModel, "/v1/alpha/search"}, {3, alphaSearchUpstreamModel, "/v1/alpha/search"}}, calls)
	require.Len(t, logs, 1)
	require.EqualValues(t, 3, logs[0].AccountID)
}

func TestOpenAIAlphaSearch_NoMappingKeepsOriginalAccountSelection(t *testing.T) {
	account := alphaSearchRoutingAccount(1, map[string]any{alphaSearchClientModel: alphaSearchUpstreamModel}, false)
	rec, calls, logs := runAlphaSearchRoutingCase(t, nil, []service.Account{account}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, []alphaSearchRoutingCall{{1, alphaSearchUpstreamModel, "/v1/alpha/search"}}, calls)
	require.Len(t, logs, 1)
	require.Equal(t, alphaSearchClientModel, logs[0].RequestedModel)
}

func TestOpenAIAlphaSearch_MappedModelUnavailableShowsClientModel(t *testing.T) {
	account := alphaSearchRoutingAccount(1, map[string]any{alphaSearchClientModel: alphaSearchClientModel}, false)
	rec, calls, logs := runAlphaSearchRoutingCase(t, alphaSearchRoutingChannel(service.BillingModelSourceChannelMapped), []service.Account{account}, nil)
	require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
	require.Equal(t, "model_not_found", gjson.Get(rec.Body.String(), "error.type").String())
	message := gjson.Get(rec.Body.String(), "error.message").String()
	require.Contains(t, message, alphaSearchClientModel)
	require.NotContains(t, message, alphaSearchChannelModel)
	require.Empty(t, calls)
	require.Empty(t, logs)
}

func TestOpenAIAlphaSearch_ChannelRestrictionPreservesPricingSource(t *testing.T) {
	for _, tc := range []struct {
		name        string
		source      string
		pricedModel string
		passthrough bool
		allowed     bool
	}{
		{"requested_allowed", service.BillingModelSourceRequested, alphaSearchClientModel, false, true},
		{"requested_denied", service.BillingModelSourceRequested, alphaSearchChannelModel, false, false},
		{"channel_mapped_allowed", service.BillingModelSourceChannelMapped, alphaSearchChannelModel, false, true},
		{"channel_mapped_denied", service.BillingModelSourceChannelMapped, "second-channel-target", false, false},
		{"response_model_allowed", service.BillingModelSourceResponse, alphaSearchChannelModel, false, true},
		{"response_model_denied", service.BillingModelSourceResponse, "second-channel-target", false, false},
		{"upstream_allowed", service.BillingModelSourceUpstream, alphaSearchUpstreamModel, false, true},
		{"upstream_denied", service.BillingModelSourceUpstream, alphaSearchChannelModel, false, false},
		{"upstream_passthrough_allowed", service.BillingModelSourceUpstream, alphaSearchUpstreamModel, true, true},
		{"upstream_passthrough_denied", service.BillingModelSourceUpstream, alphaSearchChannelModel, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			channel := alphaSearchRoutingChannel(tc.source, tc.pricedModel)
			// A second independent mapping B→D must not change the A→B precheck.
			channel.ModelMapping[service.PlatformOpenAI][alphaSearchChannelModel] = "second-channel-target"
			account := alphaSearchRoutingAccount(1, map[string]any{
				alphaSearchClientModel:  alphaSearchClientModel,
				alphaSearchChannelModel: alphaSearchUpstreamModel,
			}, tc.passthrough)
			rec, calls, logs := runAlphaSearchRoutingCase(t, channel, []service.Account{account}, nil)
			if tc.allowed {
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				require.Equal(t, []alphaSearchRoutingCall{{1, alphaSearchUpstreamModel, "/v1/alpha/search"}}, calls)
				require.Len(t, logs, 1)
			} else {
				require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
				require.Empty(t, calls)
				require.Empty(t, logs)
			}
		})
	}
}

func TestOpenAIAlphaSearch_EmptyAccountMappingTargetChecksSentModel(t *testing.T) {
	for _, tc := range []struct {
		name        string
		pricedModel string
		allowed     bool
	}{
		{"allowed", alphaSearchChannelModel, true},
		{"denied", alphaSearchUpstreamModel, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			channel := alphaSearchRoutingChannel(service.BillingModelSourceUpstream, tc.pricedModel)
			account := alphaSearchRoutingAccount(1, map[string]any{
				alphaSearchClientModel:  alphaSearchClientModel,
				alphaSearchChannelModel: "  ",
			}, false)
			rec, calls, logs := runAlphaSearchRoutingCase(t, channel, []service.Account{account}, nil)
			if tc.allowed {
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				require.Equal(t, []alphaSearchRoutingCall{{1, alphaSearchChannelModel, "/v1/alpha/search"}}, calls)
				require.Len(t, logs, 1)
			} else {
				require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
				require.Empty(t, calls)
				require.Empty(t, logs)
			}
		})
	}
}
