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
	require.NoError(t, err)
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
	require.Equal(t, 5., *offers[0].Discount)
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

func videoOperationsRow() ScopedGroupPriceRow {
	row := ScopedGroupPriceRow{}
	row.Set("platform", PlatformOpenAI)
	row.Set("subscription_type", "standard")
	row.Set("updated_at", "2026-12-02T01:00:00Z")
	row.Set("status", "active")
	row.Set("allow_image_generation", true)
	row["model_pricing"] = json.RawMessage(`[{"models":["video-a","video-b"],"billing_mode":"video","per_request_price":3}]`)
	row["model_allowlist"] = json.RawMessage(`{"enabled":true,"models":["video-a","video-b"]}`)
	return row
}

func TestVideoOfficialPerItemWithReferenceFee(t *testing.T) {
	row := videoOperationsRow()
	const key = "720p/5/15/true/per_item/reference_seconds"
	for _, v := range []any{map[string]any{"amount": 4, "discount": 7.5}, nil} {
		fields := ScopedGroupPriceRow{"expected_updated_at": row["updated_at"]}
		fields.Set("video_presentation_patch", map[string]any{"official_comparisons": map[string]any{"video-a": map[string]any{key: v}}})
		changes, err := ApplyScopedGroupPricePatch(row, fields, nil, 1)
		require.NoError(t, err)
		row["video_presentation"] = changes["video_presentation"]
		_, saved := DecodeVideoPresentation(row["video_presentation"])["video-a"].OfficialComparisons[key]
		require.Equal(t, v != nil, saved)
	}
}

func TestVideoSalesKeepOtherMemberAndRequireCurrentVersion(t *testing.T) {
	row := videoOperationsRow()
	row["video_presentation"] = json.RawMessage(`{"video-a":{"note":"A"},"video-b":{"note":"B"}}`)
	fields := ScopedGroupPriceRow{"expected_updated_at": row["updated_at"]}
	fields.Set("video_sale_patch", map[string]string{"model": "video-a", "action": "pause"})
	changes, err := ApplyScopedGroupPricePatch(row, fields, nil, 1)
	require.NoError(t, err)
	require.Len(t, changes, 1)
	require.Contains(t, string(changes["video_presentation"]), `"paused":true`)
	row["video_presentation"] = changes["video_presentation"]
	fields.Set("video_sale_patch", map[string]string{"model": "video-a", "action": "delist"})
	changes, err = ApplyScopedGroupPricePatch(row, fields, nil, 1)
	require.NoError(t, err)
	require.JSONEq(t, `{"video-b":{"note":"B"}}`, string(changes["video_presentation"]))
	require.JSONEq(t, `{"enabled":true,"models":["video-b"]}`, string(changes["model_allowlist"]))
	require.JSONEq(t, `[{"models":["video-b"],"billing_mode":"video","per_request_price":3}]`, string(changes["model_pricing"]))
	for _, blocked := range []string{`{"enabled":true,"models":["video-a"]}`, `{"enabled":true,"models":["video-*"]}`, `{"enabled":false}`} {
		row["model_allowlist"] = json.RawMessage(blocked)
		_, err = ApplyScopedGroupPricePatch(row, fields, nil, 1)
		require.Error(t, err)
	}
	fields.Set("expected_updated_at", "2026-10-02T01:00:00Z")
	_, err = ApplyScopedGroupPricePatch(row, fields, nil, 1)
	require.ErrorIs(t, err, ErrVideoPresentationConflict)
}

func TestVideoScopedChangesNeverCombineRules(t *testing.T) {
	row := videoOperationsRow()
	policy := &adminaccess.Policy{Rules: []adminaccess.Rule{
		{Permissions: []string{adminaccess.VideoSaleWrite, adminaccess.VideoOfficialRead}, GroupIDs: []int64{1}, VideoSaleModels: []string{"video-a"}, VideoOfficialModels: []string{"video-a"}},
		{Permissions: []string{adminaccess.VideoSaleDelist, adminaccess.VideoOfficialWrite}, GroupIDs: []int64{1}, VideoSaleModels: []string{"video-b"}, VideoOfficialModels: []string{"video-b"}},
		{Permissions: []string{adminaccess.VideoSaleDelist}, GroupIDs: []int64{2}, VideoSaleModels: []string{"video-a"}},
	}}
	fields := ScopedGroupPriceRow{"expected_updated_at": row["updated_at"]}
	fields.Set("video_sale_patch", map[string]string{"action": "delist", "model": "video-a"})
	_, err := ApplyScopedGroupPricePatch(row, fields, policy, 1)
	require.Error(t, err)
	fields.Set("video_sale_patch", map[string]string{"action": "pause", "model": "video-a"})
	changes, err := ApplyScopedGroupPricePatch(row, fields, policy, 1)
	require.NoError(t, err)
	row["video_presentation"] = changes["video_presentation"]
	fields.Set("video_sale_patch", map[string]string{"action": "resume", "model": "video-a"})
	_, err = applyVideoSale(row, fields, policy, 1, &videoResumeSource{})
	require.Error(t, err)
	require.True(t, DecodeVideoPresentation(row["video_presentation"])["video-a"].Paused)
	delete(fields, "video_sale_patch")
	const key = "720p/5/15/false/per_item/"
	v := map[string]any{key: map[string]any{"unavailable": true}}
	for _, names := range []map[string]any{{"video-b": v}, {"video-a": v, "video-b": v}} {
		fields.Set("video_presentation_patch", map[string]any{"official_comparisons": names})
		_, err = ApplyScopedGroupPricePatch(row, fields, policy, 1)
		if len(names) == 1 {
			require.NoError(t, err)
		} else {
			require.Error(t, err)
		}
	}
}

func TestVideoExamplesAreConditional(t *testing.T) {
	c := VideoModelCombination{Resolution: "720p", Seconds: VideoModelSeconds{Min: 5, Max: 15}, Price: VideoModelPrice{Amount: 7.2, Unit: "per_item"}}
	key := videoOfficialKey(c, 0)
	examples := []VideoOfficialExample{{Output: 5, Amount: 4}, {Output: 15, Amount: 12}}
	saved := map[string]VideoOfficialComparison{key: {Examples: examples}}
	offers := videoOfficialContexts([]VideoModelCombination{c}, saved)
	require.Len(t, offers, 1)
	require.Len(t, offers[0].Examples, 2)
	require.Equal(t, 18., offers[0].Examples[0].Discount)
	require.Equal(t, 6., offers[0].Examples[1].Discount)
	require.Empty(t, videoOfficialOffers([]VideoModelCombination{c}, saved))
	c.RequiredAspectRatios = []string{"16:9", "9:16"}
	mismatch := videoOfficialContexts([]VideoModelCombination{c}, saved)
	require.Len(t, mismatch, 1)
	require.Empty(t, mismatch[0].Examples)
	result, err := json.Marshal(mismatch[0])
	require.NoError(t, err)
	require.JSONEq(t, `{"combination_index":0,"mismatch":true}`, string(result))
	for _, bad := range []VideoOfficialExample{{Output: 16, Amount: 12}, {Output: 5, Amount: 1}, {Output: 8, Amount: 4, Reference: 2}} {
		require.False(t, (VideoOfficialComparison{Examples: []VideoOfficialExample{examples[0], bad}}).validFor(key))
	}
}

func TestVideoExampleCannotExceedReferenceCap(t *testing.T) {
	n, le, price := 1, true, .45
	c := VideoModelCombination{Resolution: "720p", Seconds: VideoModelSeconds{Min: 5, Max: 15}, Price: VideoModelPrice{Amount: 3, Unit: "per_item", ReferencePricePerSecond: &price, ReferenceBillingMode: VideoRelayReferenceSecondsMode},
		References: VideoModelReferences{MinVideos: 1, MaxVideos: &n, UpstreamDurationLimits: &videoModelDurationLimits{VideoTotalLEOutput: &le}}}
	saved := map[string]VideoOfficialComparison{videoOfficialKey(c, 0): {Examples: []VideoOfficialExample{{Output: 5, Reference: 5, Amount: 10}, {Output: 5, Reference: 10, Amount: 10}}}}
	offers := videoOfficialContexts([]VideoModelCombination{c}, saved)
	require.Len(t, offers, 1)
	require.Len(t, offers[0].Examples, 1)
	require.Equal(t, 5., offers[0].Examples[0].Reference)
	require.Equal(t, 5.3, offers[0].Examples[0].Discount)
}

func TestOperationsFullVideoWrites(t *testing.T) {
	group := &adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"groups.full"}, GroupIDs: []int64{8}}}}
	video := &adminaccess.Policy{GlobalPermissions: []string{"video.full"}}
	for _, p := range []*adminaccess.Policy{group, video} {
		row := videoOperationsRow()
		fields := ScopedGroupPriceRow{"expected_updated_at": row["updated_at"]}
		for _, patch := range []string{`{"official_comparisons":{"video-a":{"720p/5/10/false/per_output_second/":{"amount":2.5,"discount":0}}}}`, `{"notes":{"video-a":"new","video-b":"future"}}`} {
			fields["video_presentation_patch"] = json.RawMessage(patch)
			changes, err := ApplyScopedGroupPricePatch(row, fields, p, 8)
			require.NoError(t, err)
			row["video_presentation"] = changes["video_presentation"]
		}
		entries := DecodeVideoPresentation(row["video_presentation"])
		require.Equal(t, 2.5, entries["video-a"].OfficialComparisons["720p/5/10/false/per_output_second/"].Amount)
		require.Equal(t, "future", entries["video-b"].Note)
		_, err := ApplyScopedGroupPricePatch(row, fields, group, 9)
		require.Error(t, err)
		delete(fields, "video_presentation_patch")
		for _, action := range []string{"pause", "delist"} {
			fields.Set("video_sale_patch", map[string]string{"model": "video-a", "action": action})
			changes, err := ApplyScopedGroupPricePatch(row, fields, p, 8)
			require.NoError(t, err)
			row["video_presentation"] = changes["video_presentation"]
			if action == "pause" {
				require.True(t, DecodeVideoPresentation(row["video_presentation"])["video-a"].Paused)
			} else {
				require.NotContains(t, DecodeVideoPresentation(row["video_presentation"]), "video-a")
			}
		}
	}
}

func TestVideoFullCannotAddTextPricing(t *testing.T) {
	row := videoOperationsRow()
	row["model_pricing"] = json.RawMessage(`[{"platform":"openai","models":["gpt-5.4"],"billing_mode":"video","video_rules":[{"resolution":"720p","min_seconds":5,"max_seconds":10,"unit":"per_item","price":1,"has_reference_video":false}]}]`)
	policy := &adminaccess.Policy{GlobalPermissions: []string{"video.full"}}
	var group Group
	require.NoError(t, json.Unmarshal(row["model_pricing"], &group.ModelPricing))
	require.Nil(t, matchGroupModelPricingOnce(&group, "gpt-5.4", false))
	require.NotNil(t, matchGroupModelPricingOnce(&group, "gpt-5.4", true))
	for _, name := range []string{"gpt-5.4", "gpt-5.5"} {
		fields := ScopedGroupPriceRow{"expected_updated_at": row["updated_at"]}
		fields.Set("model_pricing_patch", map[string]any{"upsert": []any{map[string]any{"platform": "openai", "models": []string{name}, "billing_mode": "video", "per_request_price": 2}}})
		changes, err := ApplyScopedGroupPricePatch(row, fields, policy, 9)
		require.Error(t, err)
		require.Nil(t, changes)
	}
	require.NoError(t, json.Unmarshal(row["model_pricing"], &group.ModelPricing))
	require.Nil(t, matchGroupModelPricingOnce(&group, "gpt-5.4", false))
}

func TestVideoFullCannotChangeOtherPricing(t *testing.T) {
	row := videoOperationsRow()
	row["model_pricing"] = json.RawMessage(`[{"models":["image-only"],"billing_mode":"per_request","per_request_price":2},{"models":["video-a"],"billing_mode":"video","per_request_price":1}]`)
	policy := &adminaccess.Policy{GlobalPermissions: []string{"video.full"}}
	for _, patch := range []string{
		`{"upsert":[{"platform":"openai","models":["image-only"],"billing_mode":"video","per_request_price":1}]}`,
		`{"remove":[{"models":["image-only"]}]}`,
		`{"upsert":[{"platform":"openai","models":["video-a"],"billing_mode":"per_request","per_request_price":2}]}`,
	} {
		_, err := ApplyScopedGroupPricePatch(row, ScopedGroupPriceRow{"expected_updated_at": row["updated_at"], "model_pricing_patch": json.RawMessage(patch)}, policy, 9)
		require.Error(t, err)
	}
	fields := ScopedGroupPriceRow{"expected_updated_at": row["updated_at"], "model_pricing_patch": json.RawMessage(`{"create_only":true,"upsert":[{"platform":"openai","models":["future-video"],"billing_mode":"video","video_rules":[{"resolution":"720p","min_seconds":5,"max_seconds":10,"unit":"per_item","price":2,"has_reference_video":false}]}]}`)}
	changes, err := ApplyScopedGroupPricePatch(row, fields, policy, 9)
	require.NoError(t, err)
	require.Contains(t, string(changes["model_pricing"]), "future-video")
	row["model_pricing"] = changes["model_pricing"]
	fields = ScopedGroupPriceRow{"expected_updated_at": row["updated_at"], "video_presentation_patch": json.RawMessage(`{"notes":{"future-video":"available"}}`)}
	changes, err = ApplyScopedGroupPricePatch(row, fields, policy, 9)
	require.NoError(t, err)
	require.Equal(t, "available", DecodeVideoPresentation(changes["video_presentation"])["future-video"].Note)
	fields.Set("image_price_1k", 2)
	_, err = ApplyScopedGroupPricePatch(row, fields, policy, 9)
	require.Error(t, err)
}

func TestCompositeGroupVideoPriceCreationAndScopedOperations(t *testing.T) {
	row := videoOperationsRow()
	row.Set("platform", PlatformComposite)
	row["model_pricing"] = json.RawMessage(`[{"platform":"openai","models":["video-a"],"billing_mode":"video","video_rules":[{"resolution":"720p","min_seconds":5,"max_seconds":10,"unit":"per_item","price":1}]}]`)
	full := &adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{adminaccess.GroupFullPermission}, GroupIDs: []int64{8}}}}
	notes := &adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{adminaccess.VideoNotesPermission}, GroupIDs: []int64{8}, VideoNoteModels: []string{"video-a"}}}}
	official := &adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{adminaccess.VideoOfficialWrite}, GroupIDs: []int64{8}, VideoOfficialModels: []string{"video-a"}}}}
	sale := &adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{adminaccess.VideoSaleWrite}, GroupIDs: []int64{8}, VideoSaleModels: []string{"video-a"}}}}

	for _, platform := range []string{"", PlatformComposite, PlatformOpenAI, PlatformGemini} {
		price := ScopedGroupPriceRow{"expected_updated_at": row["updated_at"], "model_pricing_patch": json.RawMessage(
			`{"create_only":true,"upsert":[{"platform":"` + platform + `","models":["video-new"],"billing_mode":"video","video_rules":[{"resolution":"720p","min_seconds":5,"max_seconds":10,"unit":"per_item","price":1}]}]}`,
		)}
		changed, err := ApplyScopedGroupPricePatch(row, price, full, 8)
		if platform == PlatformGemini {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
		_, cards, err := decodeScopedPriceCards(changed["model_pricing"], PlatformComposite)
		require.NoError(t, err)
		require.Len(t, cards, 2)
		require.Equal(t, PlatformOpenAI, cards[1].Platform)
		require.Equal(t, []string{"video-new"}, cards[1].Models)
	}
	fields := ScopedGroupPriceRow{"expected_updated_at": row["updated_at"], "video_presentation_patch": json.RawMessage(`{"notes":{"video-a":"fixture note"}}`)}
	changed, err := ApplyScopedGroupPricePatch(row, fields, notes, 8)
	require.NoError(t, err)
	require.Equal(t, "fixture note", DecodeVideoPresentation(changed["video_presentation"])["video-a"].Note)
	_, err = ApplyScopedGroupPricePatch(row, fields, notes, 9)
	require.Error(t, err)

	fields["video_presentation_patch"] = json.RawMessage(`{"official_comparisons":{"video-a":{"720p/5/10/false/per_item/":{"amount":2}}}}`)
	_, err = ApplyScopedGroupPricePatch(row, fields, official, 8)
	require.Error(t, err)
	_, err = ApplyScopedGroupPricePatch(row, fields, notes, 8)
	require.Error(t, err)
	_, err = ApplyScopedGroupPricePatch(row, fields, full, 8)
	require.NoError(t, err)

	delete(fields, "video_presentation_patch")
	fields.Set("video_sale_patch", saleRequest{Model: "video-a", Action: "pause"})
	fields.Set("expected_updated_at", "2026-12-01T01:00:00Z")
	_, err = ApplyScopedGroupPricePatch(row, fields, sale, 8)
	require.ErrorContains(t, err, "销售操作未授权")
	_, err = ApplyScopedGroupPricePatch(row, fields, full, 8)
	require.ErrorIs(t, err, ErrVideoPresentationConflict)
	fields["expected_updated_at"] = row["updated_at"]
	changed, err = ApplyScopedGroupPricePatch(row, fields, full, 8)
	require.NoError(t, err)
	row["video_presentation"] = changed["video_presentation"]
	group, err := videoGroupFromRow(row, 8)
	require.NoError(t, err)
	require.True(t, group.HasPausedVideo())
	require.True(t, group.VideoPaused("video-a"))
	require.False(t, canCheckMissingVideoPrice(group))
}
