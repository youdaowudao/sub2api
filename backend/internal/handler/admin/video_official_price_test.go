package admin

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Keep the actual PATCH decoder and locked-row transformation. Only the
// database and clock are replaced by a deterministic in-memory group.
type videoPriceRouteFixture struct {
	service.AdminService
	row service.ScopedGroupPriceRow
}

func (f *videoPriceRouteFixture) ScopedAdminReadGroupPricing(context.Context, int64, bool, bool) (service.ScopedGroupPriceRow, *service.Group, error) {
	return f.row, nil, nil
}
func (f *videoPriceRouteFixture) ScopedAdminPatchGroupPricing(_ context.Context, id int64, fields service.ScopedGroupPriceRow) (service.ScopedGroupPricingResult, error) {
	changes, err := service.ApplyScopedGroupPricePatch(f.row, fields, nil, id)
	if err != nil {
		return service.ScopedGroupPricingResult{}, err
	}
	for k, v := range changes {
		f.row[k] = v
	}
	return service.ScopedGroupPricingResult{ID: id}, nil
}
func TestVideoOfficialPerItemReferencePriceRoute(t *testing.T) {
	row := service.ScopedGroupPriceRow{}
	row.Set("updated_at", "2026-12-12T00:00:00Z")
	row.Set("platform", "openai")
	row.Set("subscription_type", "standard")
	row["model_pricing"] = json.RawMessage(`[{"billing_mode":"video","models":["example"],"per_request_price":3}]`)
	handler := NewGroupHandlerWithConfig(&videoPriceRouteFixture{row: row}, nil, nil, nil)
	r := gin.New()
	r.PATCH("/groups/:id", handler.PatchScopedGroupPricing)
	const key = "720p/5/15/true/per_item/reference_seconds"
	for _, v := range []string{`{"amount":4,"discount":7.5}`, "null"} {
		body := `{"expected_updated_at":"2026-12-12T00:00:00Z","video_presentation_patch":{"official_comparisons":{"example":{"` + key + `":` + v + `}}}}`
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("PATCH", "/groups/1", strings.NewReader(body)))
		require.Equal(t, 200, w.Code, w.Body.String())
		require.Equal(t, v != "null", strings.Contains(string(row["video_presentation"]), key))
	}
}
