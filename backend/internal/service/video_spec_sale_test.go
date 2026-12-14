//go:build unit && !red_old

package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVideoCostEditPreservesSpecAndRejectsStaleVersion(t *testing.T) {
	a := videoSettingsTestAccount()
	base := "video-upstream"
	rev, explicit := videoCostRevision(a, base)
	require.False(t, explicit)
	price := .56
	patch := VideoSettingsPatch{GroupID: 7, ExpectedGroupIDs: []int64{7}, Target: "cost_override", BaseModel: base, ExpectedRevision: videoSettingsSource(a, nil).ExpectedRevision, ExpectedCostRevision: rev, CostRules: []VideoRelayPriceRule{{Resolution: "720p", MinSeconds: 5, MaxSeconds: 15, Price: &price, Unit: VideoRelayPricePerSecond}}}
	a.GroupIDs = append(a.GroupIDs, 8)
	_, _, err := applyVideoSettingsPatch(a, patch, nil)
	require.ErrorIs(t, err, errVideoSettingsConflict)
	a.GroupIDs = a.GroupIDs[:1]
	_, changed, err := applyVideoSettingsPatch(a, patch, nil)
	require.NoError(t, err)
	require.True(t, changed)
	newRev, explicit := videoCostRevision(a, base)
	require.True(t, explicit)
	require.NotEqual(t, rev, newRev)
	settings, ok := a.VideoRelaySettingsForModel(base)
	require.True(t, ok)
	require.Equal(t, 5, settings.DefaultSeconds)
	rules, err := a.videoRelayCostRules(base)
	require.NoError(t, err)
	require.Len(t, rules, 1)
	require.Equal(t, price, *rules[0].Price)
	_, _, err = applyVideoSettingsPatch(a, patch, nil)
	require.ErrorIs(t, err, errVideoSettingsConflict)
	patch.ExpectedRevision = videoSettingsSource(a, nil).ExpectedRevision
	patch.ExpectedCostRevision = newRev
	patch.Spec = map[string]any{"default_seconds": 10}
	_, _, err = applyVideoSettingsPatch(a, patch, nil)
	require.ErrorIs(t, err, errVideoSettingsInvalid)
}

func TestSpecSalePatchPersistsAcrossPricingChanges(t *testing.T) {
	row := videoOperationsRow()
	row["model_pricing"] = json.RawMessage(`[{"models":["video-a","video-b"],"billing_mode":"video","video_rules":[{"resolution":"","min_seconds":5,"max_seconds":30,"unit":"per_second","price":1.06,"has_reference_video":true}]}]`)
	fields := ScopedGroupPriceRow{"expected_updated_at": row["updated_at"]}
	with := true
	p := VideoSpecPause{"480p", 5, 30, &with}
	fields.Set("video_sale_patch", saleRequest{Model: "video-a", Action: "pause", Spec: &p})
	changes, err := ApplyScopedGroupPricePatch(row, fields, nil, 1)
	require.NoError(t, err)
	require.Len(t, changes, 1)
	row["video_presentation"] = changes["video_presentation"]
	entries := DecodeVideoPresentation(row["video_presentation"])
	g := Group{Platform: PlatformOpenAI, VideoPresentation: VideoPresentationForAuth(entries)}
	require.True(t, g.specPauses("VIDEO-A").contains("480p", 5, true))
	require.False(t, g.specPauses("video-a").contains("480p", 5, false))
	require.False(t, g.specPauses("video-a").contains("720p", 5, true))
	require.False(t, g.specPauses("video-b").contains("480p", 5, true))
	_, err = ApplyScopedGroupPricePatch(row, fields, nil, 1)
	require.Error(t, err)
	row["model_pricing"] = json.RawMessage(`[]`)
	fields.Set("video_sale_patch", saleRequest{Model: "video-a", Action: "resume", Spec: &p})
	_, err = ApplyScopedGroupPricePatch(row, fields, nil, 1)
	require.NoError(t, err)
}

func TestSpecPauseSplitsRangesAndKeepsOriginalSlots(t *testing.T) {
	with := true
	pauses := videoPauses{{"480p", 6, 9, &with}, {"720p", 60, 60, &with}}
	rows := []VideoModelCombination{
		{Resolution: "480p", Seconds: VideoModelSeconds{Min: 5, Max: 12}, References: VideoModelReferences{MinVideos: 1}, Price: VideoModelPrice{Unit: "per_output_second", Amount: 1}},
		{Resolution: "720p", Seconds: VideoModelSeconds{Values: []int{10, 20, 30, 40, 50, 60}}, References: VideoModelReferences{MinVideos: 1}},
	}
	visible := pauses.filter(rows)
	require.Len(t, visible, 3)
	require.Equal(t, 5, visible[0].Seconds.Max)
	require.Equal(t, 10, visible[1].Seconds.Min)
	require.Equal(t, []int{10, 20, 30, 40, 50}, visible[2].Seconds.Values)
	require.Len(t, rows[1].Seconds.Values, 6)
	require.Len(t, pauses.notices(rows), 2)
	key := videoOfficialKey(rows[0], 0)
	require.Equal(t, key, videoOfficialKey(visible[1], 0))
	cost, ref := 2., .5
	saved := map[string]VideoOfficialComparison{key: {Amount: 2, Examples: []VideoOfficialExample{{Output: 5, Reference: 5, OutputUnit: "per_second", OutputPrice: &cost, ReferencePrice: &ref}, {Output: 8, Reference: 5, Amount: 16}}}}
	require.Len(t, videoOfficialOffers(visible, saved), 2)
	contexts := videoOfficialContexts(visible, saved)
	require.Len(t, contexts, 1)
	require.Len(t, contexts[0].Examples, 1)
	require.Equal(t, 12.5, contexts[0].Examples[0].Amount)
	require.Equal(t, 4., contexts[0].Examples[0].Discount)
}

func TestVideoDisplayPatchPreservesPausedSpecAndFullID(t *testing.T) {
	row := videoOperationsRow()
	row["video_presentation"] = json.RawMessage(`{"video-a":{"paused_specs":[{"resolution":"480p","min_seconds":5,"max_seconds":10,"with_video":true}]}}`)
	fields := ScopedGroupPriceRow{"expected_updated_at": row["updated_at"]}
	fields["video_presentation_patch"] = json.RawMessage(`{"categories":{"video-a":{"family":"Seedance","variant":"Pro"}},"slot_notes":{"video-a":{"720p/5/10/false/per_item/":"note"}}}`)
	changes, err := ApplyScopedGroupPricePatch(row, fields, nil, 1)
	require.NoError(t, err)
	require.Len(t, changes, 1)
	saved := DecodeVideoPresentation(changes["video_presentation"])
	require.Equal(t, "Pro", saved["video-a"].Variant)
	require.Equal(t, "note", saved["video-a"].SlotNotes["720p/5/10/false/per_item/"])
	auth := VideoPresentationForAuth(saved)
	require.Empty(t, auth["video-a"].Family)
	require.Empty(t, auth["video-a"].SlotNotes)
	require.Len(t, auth["video-a"].PausedSpecs, 1)
	require.Empty(t, projectVideoPresentation(saved, false))
	row["video_presentation"] = json.RawMessage(`{"video-a":{"note":42,"paused_specs":[{"resolution":"480p","min_seconds":5,"max_seconds":10,"with_video":true}]}}`)
	decoded, bad := DecodeVideoPresentationChecked(row["video_presentation"])
	require.True(t, bad)
	require.Len(t, decoded["video-a"].PausedSpecs, 1)
}

func TestOfficialReferenceUsesKnownLimitsAndRetainsZero(t *testing.T) {
	n, sec := 1, 4.
	c := VideoModelCombination{References: VideoModelReferences{MinVideos: 1, MaxVideos: &n, UpstreamDurationLimits: &videoModelDurationLimits{VideoMinSeconds: &sec}}}
	require.True(t, exampleReferenceAllowed(c, VideoOfficialExample{Output: 5, Reference: 5}))
	require.True(t, exampleReferenceAllowed(c, VideoOfficialExample{Output: 5}))
	require.False(t, exampleReferenceAllowed(c, VideoOfficialExample{Output: 5, Reference: 3}))
	c.Price.ReferenceBillingMode = VideoRelayReferenceSecondsMode
	c.Price.ReferencePricePerSecond = &sec
	require.False(t, exampleReferenceAllowed(c, VideoOfficialExample{Output: 5, Reference: 5}))
}

func TestVideoProRuleRemovalRetainsImagePriceAndSibling(t *testing.T) {
	row := videoOperationsRow()
	row["model_pricing"] = json.RawMessage(`[{"platform":"openai","models":["video-a","video-b"],"billing_mode":"video","video_rules":[{"resolution":"720p","min_seconds":4,"max_seconds":30,"unit":"per_second","price":1.06,"has_reference_video":false},{"resolution":"720p","min_seconds":4,"max_seconds":30,"unit":"per_second","price":1.06,"has_reference_video":true}]}]`)
	fields := ScopedGroupPriceRow{"expected_updated_at": row["updated_at"], "model_pricing_patch": json.RawMessage(`{"upsert":[{"platform":"openai","models":["video-a"],"billing_mode":"video","video_rules":[{"resolution":"720p","min_seconds":4,"max_seconds":30,"unit":"per_second","price":1.06,"has_reference_video":false}]}]}`)}
	changes, err := ApplyScopedGroupPricePatch(row, fields, nil, 1)
	require.NoError(t, err)
	require.Len(t, changes, 1)
	row["model_pricing"] = changes["model_pricing"]
	g, err := videoGroupFromRow(row, 1)
	require.NoError(t, err)
	card := matchGroupModelPricingForRelay(g, "video-a", true)
	require.NotNil(t, card)
	require.Len(t, card.VideoRules, 1)
	rule := MatchVideoRelayPriceRule(card.VideoRules, "720p", 5, false)
	require.NotNil(t, rule)
	require.Equal(t, 1.06, *rule.Price)
	require.Nil(t, MatchVideoRelayPriceRule(card.VideoRules, "720p", 5, true))
	require.Len(t, matchGroupModelPricingForRelay(g, "video-b", true).VideoRules, 2)
}

func TestLegacyTierPauseAndCategoryPatch(t *testing.T) {
	row := videoOperationsRow()
	fields := ScopedGroupPriceRow{"expected_updated_at": row["updated_at"]}
	with := true
	fields.Set("video_sale_patch", saleRequest{Model: "video-a", Action: "pause", Spec: &VideoSpecPause{"720p", 10, 10, &with}})
	_, err := ApplyScopedGroupPricePatch(row, fields, nil, 1)
	require.ErrorIs(t, err, errSalePrice)
	with = false
	fields.Set("video_sale_patch", saleRequest{Model: "video-a", Action: "pause", Spec: &VideoSpecPause{"720p", 10, 10, &with}})
	row["video_presentation"] = json.RawMessage(`{"video-a":{"note":"keep","rank":7,"variant":"Pro"}}`)
	changes, err := ApplyScopedGroupPricePatch(row, fields, nil, 1)
	require.NoError(t, err)
	row["video_presentation"] = changes["video_presentation"]
	delete(fields, "video_sale_patch")
	for _, tc := range []struct{ input, family, variant string }{
		{`{"categories":{"video-a":{"family":"S"}},"order":["video-b"]}`, "S", "Pro"},
		{`{"categories":{"video-a":{"variant":"Mini"}}}`, "S", "Mini"},
		{`{"categories":{"video-a":null}}`, "", ""},
	} {
		fields["video_presentation_patch"] = json.RawMessage(tc.input)
		changes, err = ApplyScopedGroupPricePatch(row, fields, nil, 1)
		require.NoError(t, err)
		row["video_presentation"] = changes["video_presentation"]
		v := DecodeVideoPresentation(row["video_presentation"])["video-a"]
		require.Equal(t, tc.family, v.Family)
		require.Equal(t, tc.variant, v.Variant)
		require.Equal(t, 7, v.Rank)
		require.Equal(t, "keep", v.Note)
		require.Len(t, v.PausedSpecs, 1)
	}
}
