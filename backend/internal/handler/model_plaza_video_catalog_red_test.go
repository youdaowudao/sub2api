//go:build unit && red_old

package handler

import (
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func newPlazaVideoFixtureService(channels plazaVideoChannelRepo, groups plazaVideoFixtureRepo, _ *config.Config) *service.ModelPlazaService {
	return service.NewModelPlazaService(channels, groups, nil, nil, nil)
}
