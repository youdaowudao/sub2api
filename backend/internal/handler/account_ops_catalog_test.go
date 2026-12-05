//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type accountOpsCatalogGroups struct{ service.GroupRepository }

func (*accountOpsCatalogGroups) ListVideoCatalogGroups(context.Context, bool) ([]service.Group, error) {
	return []service.Group{{ID: 8, Name: "Allowed", Platform: "openai", RateMultiplier: 999}, {ID: 99, Name: "PRIVATE_OTHER_GROUP", Platform: "openai"}}, nil
}

func TestAccountFullCatalogWithoutGroupPriceGrant(t *testing.T) {
	plaza := service.ProvideModelPlazaService(nil, &accountOpsCatalogGroups{}, nil, nil, nil, &service.OpenAIGatewayService{})
	h := NewModelPlazaHandler(plaza, nil, nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/api/v1/admin/video-models?group_id=8", nil)
	ctx := adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"accounts.full"}, GroupIDs: []int64{8}, AccountTypes: []string{"apikey"}}}}})
	c.Request = c.Request.WithContext(adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(ctx)))
	h.GetAdminVideoCatalog(c)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.NotContains(t, w.Body.String(), "PRIVATE_OTHER_GROUP")
	var response struct {
		Data struct {
			Selected map[string]any `json:"selected"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	require.Equal(t, "price_access_required", response.Data.Selected["video_catalog"])
	require.Empty(t, response.Data.Selected["models"])
	for _, field := range []string{"enabled", "rate_multiplier", "video_rate_independent", "price_cards", "presentation", "model_costs", "issues", "price_warning_margin_percent"} {
		require.NotContains(t, response.Data.Selected, field, "omit derived values rather than disguising them as zero")
	}
}
