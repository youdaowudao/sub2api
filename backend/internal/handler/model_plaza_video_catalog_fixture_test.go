//go:build unit && !red_old

package handler

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

type plazaVideoAccountRepo struct {
	service.AccountRepository
	account service.Account
}

func (r plazaVideoAccountRepo) ListModelAvailabilityCandidates(context.Context, *int64, []string, bool) ([]service.Account, error) {
	return []service.Account{r.account}, nil
}

func newPlazaVideoFixtureService(channels plazaVideoChannelRepo, groups plazaVideoFixtureRepo, cfg *config.Config) *service.ModelPlazaService {
	repo := plazaVideoAccountRepo{account: service.Account{
		ID: 81, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true, GroupIDs: []int64{groups.group.ID},
		Credentials: map[string]any{
			"api_key": "fixture", "base_url": "https://video.example/v1",
			"model_mapping":       map[string]any{plazaVideoID: "private-upstream-id"},
			"openai_capabilities": []string{"videos"},
			"openai_videos": map[string]any{
				"resolutions": []string{"720p"}, "default_seconds": 10,
				"allowed_seconds": []int{5, 10, 15},
				"cost_rules":      []service.VideoRelayPriceRule{{MinSeconds: 5, MaxSeconds: 15, Unit: service.VideoRelayPricePerItem, Price: func() *float64 { v := 0.1; return &v }()}},
			},
		},
	}}
	gateway := service.NewOpenAIGatewayService(repo, nil, nil, nil, nil, nil, nil, cfg,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	return service.ProvideModelPlazaService(channels, groups, nil, nil, nil, gateway)
}
