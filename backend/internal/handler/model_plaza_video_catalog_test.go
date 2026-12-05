//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const plazaVideoID = "seedance-fast/clip"

type plazaVideoFixtureRepo struct {
	service.GroupRepository
	group service.Group
}

func (r plazaVideoFixtureRepo) ListActive(context.Context) ([]service.Group, error) {
	return []service.Group{r.group}, nil
}

type plazaVideoChannelRepo struct {
	service.ChannelRepository
	channels []service.Channel
}

func (r plazaVideoChannelRepo) ListAll(context.Context) ([]service.Channel, error) {
	return r.channels, nil
}

func TestModelPlazaVideoDiscoversAndPricesRelay(t *testing.T) {
	price := 3.9
	group := service.Group{ID: 12, Platform: service.PlatformOpenAI, Status: service.StatusActive,
		AllowImageGeneration: true, RateMultiplier: 1,
		ModelPricing: []service.ChannelModelPricing{{
			Models: []string{plazaVideoID}, BillingMode: service.BillingModeVideo,
			VideoRules: []service.VideoRelayPriceRule{{Resolution: "720p", MinSeconds: 5, MaxSeconds: 15, Unit: service.VideoRelayPricePerItem, Price: &price}},
		}},
	}
	for _, name := range []string{"account_mapping_only", "channel_price_is_not_the_selling_price"} {
		t.Run(name, func(t *testing.T) {
			channels := plazaVideoChannelRepo{}
			if name == "channel_price_is_not_the_selling_price" {
				incorrectPrice := 99.0
				channels.channels = []service.Channel{{
					ID: 23, Status: service.StatusActive, GroupIDs: []int64{group.ID},
					ModelPricing: []service.ChannelModelPricing{{
						Models: []string{plazaVideoID}, Platform: service.PlatformOpenAI,
						BillingMode: service.BillingModeVideo, PerRequestPrice: &incorrectPrice,
					}},
				}}
			}
			cfg := &config.Config{}
			h := NewModelPlazaHandler(newPlazaVideoFixtureService(channels, plazaVideoFixtureRepo{group: group}, cfg), nil,
				service.NewSettingService(plazaVarySettingRepo{}, cfg))
			router := gin.New()
			router.GET("/api/v1/model-plaza", h.Get)
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/model-plaza", nil))
			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

			var response struct {
				Data struct {
					Groups []struct {
						Models []struct {
							Name  string          `json:"name"`
							Video json.RawMessage `json:"video"`
						} `json:"models"`
					} `json:"groups"`
				} `json:"data"`
			}
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
			require.Len(t, response.Data.Groups, 1, "the group has a priced, mapped video model")
			require.Len(t, response.Data.Groups[0].Models, 1)
			model := response.Data.Groups[0].Models[0]
			require.Equal(t, plazaVideoID, model.Name)
			require.NotEmpty(t, model.Video, "a video row uses the group video price card")
			require.Contains(t, string(model.Video), `"values":[5,10,15]`)
			require.Contains(t, string(model.Video), `"price":{"unit":"per_item","amount":3.9}`)
			require.NotContains(t, recorder.Body.String(), "private-upstream-id")
			for _, field := range []string{`"cost":`, "model_costs", "cost_rules", "margin_percent", "reference_margin_percent", "reference_cost_per_second", "cost_reason", "cost_unavailable", "price_warning_margin_percent"} {
				require.NotContains(t, recorder.Body.String(), field)
			}

			if name == "account_mapping_only" {
				t.Logf("video_model_plaza_fixture=%s", recorder.Body.String())
			}
		})
	}
}
