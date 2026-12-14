//go:build unit

package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOfficialIncludedReferenceRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		res                   string
		maxSec                int
		price, official, fold float64
	}{
		{"1080p", 30, 2.62, 22.36, 5.9}, {"480p", 12, .208, 1.41, 7.4},
	} {
		combo := VideoModelCombination{Resolution: tc.res, Seconds: VideoModelSeconds{Min: 5, Max: tc.maxSec}, Price: VideoModelPrice{Unit: "per_output_second", Amount: tc.price}, References: VideoModelReferences{MinVideos: 1}}
		key := videoOfficialKey(combo, 0)
		raw, err := json.Marshal(map[string]any{"video-a": map[string]any{key: map[string]any{"examples": []map[string]any{{"output_seconds": 5, "reference_seconds": 5, "aspect_ratio": "16:9", "amount": tc.official}}}}})
		require.NoError(t, err)
		row := videoOperationsRow()
		fields := ScopedGroupPriceRow{"expected_updated_at": row["updated_at"]}
		fields.Set("video_presentation_patch", map[string]json.RawMessage{"official_comparisons": raw})
		changes, err := ApplyScopedGroupPricePatch(row, fields, nil, 1)
		require.NoError(t, err)
		require.Len(t, changes, 1)
		saved := DecodeVideoPresentation(changes["video_presentation"])["video-a"].OfficialComparisons
		offers := videoOfficialContexts([]VideoModelCombination{combo}, saved)
		require.Len(t, offers, 1)
		require.Len(t, offers[0].Examples, 1)
		require.Equal(t, 5., offers[0].Examples[0].Reference)
		require.Equal(t, tc.fold, offers[0].Examples[0].Discount)
	}
}
