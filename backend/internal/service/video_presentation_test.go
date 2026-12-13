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

func TestVideoOfficialComparisonPatchKeepsOtherPresentation(t *testing.T) {
	row := ScopedGroupPriceRow{}
	row.Set("platform", PlatformOpenAI)
	row.Set("subscription_type", "standard")
	row.Set("updated_at", "2026-12-02T01:00:00Z")
	row["model_pricing"] = json.RawMessage(`[{"models":["video-a","video-b"],"billing_mode":"video","per_request_price":1}]`)
	row["video_presentation"] = json.RawMessage(`{"video-b":{"note":"Existing note","rank":2}}`)
	fields := ScopedGroupPriceRow{"expected_updated_at": row["updated_at"], "video_presentation_patch": json.RawMessage(
		`{"official_comparisons":{"video-a":{"720p/5/10/false/per_output_second/":{"amount":2.5,"discount":0}}}}`,
	)}
	changes, err := ApplyScopedGroupPricePatch(row, fields, nil, 1)
	require.NoError(t, err)
	require.Len(t, changes, 1)
	row["video_presentation"] = changes["video_presentation"]
	entries := DecodeVideoPresentation(row["video_presentation"])
	key := "720p/5/10/false/per_output_second/"
	require.Equal(t, 2.5, entries["video-a"].OfficialComparisons[key].Amount)
	require.NotNil(t, entries["video-a"].OfficialComparisons[key].Discount)
	require.Zero(t, *entries["video-a"].OfficialComparisons[key].Discount)
	group := &Group{VideoPresentation: entries}
	require.Nil(t, videoCatalogPresentation(group, "video-a"))
	require.Equal(t, map[string]VideoModelPresentation{"video-b": {Note: "Existing note", Rank: 2}}, VideoPresentationForAuth(entries))

	fields["video_presentation_patch"] = json.RawMessage(`{"notes":{"video-b":"Updated"},"order":["video-b"]}`)
	changes, err = ApplyScopedGroupPricePatch(row, fields, nil, 1)
	require.NoError(t, err)
	row["video_presentation"] = changes["video_presentation"]
	require.Equal(t, entries["video-a"], DecodeVideoPresentation(row["video_presentation"])["video-a"])

	fields["video_presentation_patch"] = json.RawMessage(`{"official_comparisons":{"video-a":{"720p/5/10/false/per_output_second/":{"amount":2}}}}`)
	_, err = ApplyScopedGroupPricePatch(row, fields, nil, 1)
	require.ErrorIs(t, err, ErrVideoOfficialComparisonInvalid)
	fields["video_presentation_patch"] = json.RawMessage(`{"official_comparisons":{"video-a":{"720p/5/10/false/per_output_second/":{"amount":"2","discount":1}}}}`)
	_, err = ApplyScopedGroupPricePatch(row, fields, nil, 1)
	require.ErrorIs(t, err, ErrVideoOfficialComparisonInvalid)
	fields["video_presentation_patch"] = json.RawMessage(`{"official_comparisons":{"video-a":{"720p/5/10/false/per_output_second/":null}}}`)
	_, err = ApplyScopedGroupPricePatch(row, fields, &adminaccess.Policy{}, 1)
	require.Error(t, err)
	changes, err = ApplyScopedGroupPricePatch(row, fields, nil, 1)
	require.NoError(t, err)
	require.JSONEq(t, `{"video-b":{"note":"Updated","rank":1}}`, string(changes["video_presentation"]))
}

func TestVideoOfficialOffersUseMatchingTierAndCurrentAmount(t *testing.T) {
	wide := VideoModelCombination{Resolution: "720p", Seconds: VideoModelSeconds{Min: 5, Max: 15}, Price: VideoModelPrice{Unit: "per_output_second", Amount: .4}}
	narrow := wide
	narrow.Seconds.Max = 10
	discrete := wide
	discrete.Seconds = VideoModelSeconds{Values: []int{5, 10}}
	discrete.Price = VideoModelPrice{Unit: "per_item", Amount: 0}
	single := discrete
	single.Seconds = VideoModelSeconds{Min: 5, Max: 5}
	require.Equal(t, videoOfficialKey(single, 0), videoOfficialKey(discrete, 5))
	four, zero := 4.0, 0.0
	configured := map[string]VideoOfficialComparison{
		videoOfficialKey(wide, 0):     {Amount: 1, Discount: &four},
		videoOfficialKey(discrete, 5): {Amount: 2, Discount: &zero},
	}
	offers := videoOfficialOffers([]VideoModelCombination{wide, narrow, discrete}, configured)
	require.Len(t, offers, 2)
	require.Equal(t, VideoOfficialPosition{CombinationIndex: 0}, offers[0].VideoOfficialPosition)
	require.Equal(t, &four, offers[0].Discount)
	require.Equal(t, VideoOfficialPosition{CombinationIndex: 2, Seconds: 5}, offers[1].VideoOfficialPosition)
	require.Equal(t, &zero, offers[1].Discount)
	wide.Price.Amount = .5
	offers = videoOfficialOffers([]VideoModelCombination{wide}, configured)
	require.Len(t, offers, 1)
	require.Equal(t, 1.0, offers[0].Amount)
	require.Nil(t, offers[0].Discount)
}

func TestRestrictedVideoNotes(t *testing.T) {
	var policy adminaccess.Policy
	require.NoError(t, json.Unmarshal([]byte(`{"rules":[{"permissions":["groups.video_notes.write"],"group_ids":[8],"platforms":["openai"],"video_note_models":["a"]},{"permissions":["groups.video_notes.write"],"group_ids":[9],"video_note_models":["b"]}]}`), &policy))
	require.NoError(t, adminaccess.ValidatePolicy(policy))
	row := ScopedGroupPriceRow{}
	row.Set("platform", PlatformOpenAI)
	row.Set("subscription_type", "standard")
	row.Set("updated_at", "2026-12-02T01:00:00Z")
	row["model_pricing"] = json.RawMessage(`[{"models":["a","b"],"billing_mode":"video","per_request_price":1}]`)
	row["video_presentation"] = json.RawMessage(`{"a":{"rank":2,"other":123},"b":{"note":"keep"}}`)
	fields := ScopedGroupPriceRow{"expected_updated_at": row["updated_at"], "video_presentation_patch": json.RawMessage(`{"notes":{"a":" new "}}`)}
	apply := func() error { _, err := ApplyScopedGroupPricePatch(row, fields, &policy, 8); return err }
	changes, err := ApplyScopedGroupPricePatch(row, fields, &policy, 8)
	require.NoError(t, err)
	require.Len(t, changes, 1)
	require.JSONEq(t, `{"a":{"rank":2,"other":123,"note":"new"},"b":{"note":"keep"}}`, string(changes["video_presentation"]))
	_, err = ApplyScopedGroupPricePatch(row, fields, &policy, 9)
	require.Error(t, err)
	fields.Set("status", "active")
	require.Error(t, apply())
	delete(fields, "status")
	fields.Set("expected_updated_at", "2026-12-02T00:00:00Z")
	require.ErrorIs(t, apply(), ErrVideoPresentationConflict)
	fields["expected_updated_at"] = row["updated_at"]
	for _, patch := range []string{`{"notes":{"a":"","b":"no"}}`, `{"notes":{"a":""},"order":null}`, `{"notes":{"a":""},"official_comparisons":{}}`, `{"notes":{"a":""},"success":null}`} {
		fields["video_presentation_patch"] = json.RawMessage(patch)
		require.Error(t, apply())
	}
}
