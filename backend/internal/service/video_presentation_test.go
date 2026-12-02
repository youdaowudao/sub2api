package service

import (
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/stretchr/testify/require"
)

func TestVideoPresentationPatchPreservesPricesAndRank(t *testing.T) {
	row := ScopedGroupPriceRow{}
	row.Set("platform", PlatformOpenAI)
	row.Set("subscription_type", "standard")
	row.Set("updated_at", "2026-12-02T01:00:00Z")
	row.Set("model_pricing", []ChannelModelPricing{{Platform: PlatformOpenAI, BillingMode: BillingModeVideo, Models: []string{"video-a", "video-b"}, PerRequestPrice: func() *float64 { p := 1.0; return &p }()}})
	row.Set("video_presentation", map[string]VideoModelPresentation{"video-a": {Note: "old", Rank: 2}, "video-b": {Rank: 1}})
	fields := ScopedGroupPriceRow{}
	fields.Set("expected_updated_at", "2026-12-02T01:00:00Z")
	fields["video_presentation_patch"] = json.RawMessage(`{"notes":{"video-a":" new "},"order":["video-a","video-b"]}`)
	changes, err := ApplyScopedGroupPricePatch(row, fields, nil, 1)
	require.NoError(t, err)
	require.Len(t, changes, 1)
	var result map[string]VideoModelPresentation
	require.NoError(t, json.Unmarshal(changes["video_presentation"], &result))
	require.Equal(t, VideoModelPresentation{Note: "new", Rank: 1}, result["video-a"])
	require.Equal(t, 2, result["video-b"].Rank)
	_, err = ApplyScopedGroupPricePatch(row, fields, &adminaccess.Policy{}, 1)
	require.Error(t, err)
	fields.Set("expected_updated_at", "2026-12-02T00:00:00Z")
	_, err = ApplyScopedGroupPricePatch(row, fields, nil, 1)
	require.Error(t, err)
}

func TestVideoCreateOnlyRejectsExistingAnyPlatform(t *testing.T) {
	for _, pattern := range []string{"VIDEO-A", "video-*"} {
		t.Run(pattern, func(t *testing.T) {
			row := ScopedGroupPriceRow{}
			row.Set("platform", PlatformOpenAI)
			row.Set("subscription_type", "standard")
			row.Set("updated_at", "2026-12-02T01:00:00Z")
			row["model_pricing"] = json.RawMessage(`[{"platform":"anthropic","models":["` + pattern + `"],"billing_mode":"video","per_request_price":1}]`)
			fields := ScopedGroupPriceRow{}
			fields.Set("expected_updated_at", "2026-12-02T01:00:00Z")
			fields["model_pricing_patch"] = json.RawMessage(`{"create_only":true,"upsert":[{"platform":"openai","models":["video-a"],"billing_mode":"video","per_request_price":2}]}`)
			_, err := ApplyScopedGroupPricePatch(row, fields, nil, 1)
			require.ErrorIs(t, err, ErrVideoPriceAlreadyExists)
		})
	}
}
