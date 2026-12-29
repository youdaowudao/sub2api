//go:build unit && !red_old

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type plazaCompanyUserRepo struct {
	service.UserRepository
	service.EnterpriseRepository
}

func (plazaCompanyUserRepo) GetByID(_ context.Context, id int64) (*service.User, error) {
	return &service.User{ID: id, AllowedGroups: []int64{2, 4}}, nil
}

func (plazaCompanyUserRepo) EnterpriseMemberGroups(_ context.Context, memberID, _ int64) ([]service.EnterpriseGroup, error) {
	groups := []service.EnterpriseGroup{{ID: 2, Rate: testPtr(0.8)}}
	if memberID == 8 {
		groups = append(groups, service.EnterpriseGroup{ID: 1})
	}
	return groups, nil
}

type plazaCompanySubscriptions struct {
	service.UserSubscriptionRepository
}

func (plazaCompanySubscriptions) ListActiveByUserID(context.Context, int64) ([]service.UserSubscription, error) {
	return []service.UserSubscription{{GroupID: 5, Status: service.SubscriptionStatusActive, ExpiresAt: time.Now().Add(time.Hour)}}, nil
}

type plazaCompanyGroups struct{ service.GroupRepository }

func (plazaCompanyGroups) ListActive(context.Context) ([]service.Group, error) {
	groups, _ := (plazaDisplayGroupRepo{}).ListActive(context.Background())
	for id := int64(2); id <= 5; id++ {
		group := groups[0]
		group.ID = id
		group.IsExclusive = id == 2 || id == 4 || id == 5
		if id >= 3 {
			group.SubscriptionType = service.SubscriptionTypeSubscription
		}
		groups = append(groups, group)
	}
	return groups, nil
}

type plazaCompanyChannels struct{ service.ChannelRepository }

func (plazaCompanyChannels) ListAll(ctx context.Context) ([]service.Channel, error) {
	channels, err := (plazaDisplayChannelRepo{}).ListAll(ctx)
	channels[0].GroupIDs = []int64{1, 2, 3, 4, 5}
	return channels, err
}

func TestModelPlazaEnterpriseVisibility(t *testing.T) {
	gin.SetMode(gin.TestMode)
	keys := service.NewAPIKeyService(nil, plazaCompanyUserRepo{}, plazaCompanyGroups{}, plazaCompanySubscriptions{}, nil, nil, &config.Config{})
	handler := NewModelPlazaHandler(
		service.NewModelPlazaService(plazaCompanyChannels{}, plazaCompanyGroups{}, nil, nil, nil),
		keys, service.NewSettingService(plazaVarySettingRepo{}, &config.Config{}),
	)
	for _, tc := range []struct {
		name        string
		id, company int64
		ids         []int64
	}{
		{"anonymous", 0, 0, []int64{1, 3}},
		{"personal", 6, 0, []int64{1, 2, 3, 4, 5}},
		{"owner", 7, 7, []int64{1, 2, 5}},
		{"admin", 8, 7, []int64{1, 2}},
		{"member", 9, 7, []int64{2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/model-plaza", nil)
			if tc.id != 0 {
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: tc.id, EnterpriseID: tc.company})
			}
			handler.Get(c)
			require.Equal(t, http.StatusOK, recorder.Code)
			var result struct {
				Data modelPlazaResponse `json:"data"`
			}
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &result))
			var ids []int64
			for _, group := range result.Data.Groups {
				ids = append(ids, group.ID)
				if group.ID == 2 && tc.company != 0 && tc.id != tc.company {
					require.NotNil(t, group.UserRateMultiplier)
					require.Equal(t, 0.8, *group.UserRateMultiplier)
				}
			}
			require.ElementsMatch(t, tc.ids, ids)
		})
	}
}
