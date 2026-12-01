package admin

import (
	"encoding/json"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func beginVideoComparison(c *gin.Context, simple, relevant, group, read bool) *service.VideoRelayComparison {
	if simple || !relevant || adminaccess.AccountRestrictedFromContext(c.Request.Context()) != nil {
		return nil
	}
	ctx, state := service.WithVideoRelayComparison(c.Request.Context(), group, read)
	c.Request = c.Request.WithContext(ctx)
	return state
}

func videoWarningsResponse(c *gin.Context, admin service.AdminService, state *service.VideoRelayComparison, data any) any {
	if state == nil || state.Recovered || c.Writer.Header().Get("X-Idempotency-Replayed") == "true" || c.Writer.Header().Get("X-Idempotency-Recovered") == "true" {
		return data
	}
	api, ok := admin.(service.VideoRelayComparisonService)
	if !ok {
		return data
	}
	summary := api.FinishVideoRelayComparison(c.Request.Context(), state)
	if summary.Total == 0 {
		return data
	}
	payload, err := json.Marshal(data)
	if err != nil {
		return data
	}
	var projected map[string]json.RawMessage
	if json.Unmarshal(payload, &projected) != nil || projected == nil {
		return data
	}
	warnings, err := json.Marshal(summary.Warnings)
	if err != nil {
		return data
	}
	projected["video_price_warnings"] = warnings
	projected["video_price_warning_total"], _ = json.Marshal(summary.Total)
	projected["video_price_warning_truncated"], _ = json.Marshal(summary.Truncated)
	return projected
}

func videoAccountChanges(credentials, extra map[string]any, groups *[]int64) bool {
	if groups != nil || service.VideoRelayAdmissionExtraProvided(extra) {
		return true
	}
	for _, key := range []string{"model_mapping", "openai_videos", "openai_capabilities", "base_url"} {
		if _, ok := credentials[key]; ok {
			return true
		}
	}
	return false
}
