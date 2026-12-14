//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"testing"

	"github.com/stretchr/testify/require"
)

// Keep the pre-H3 JSON shape independent of the current limits structs. Reissuing
// a fresh proof alone would hide changes to the binding of existing accounts.
func TestVideoRelayLegacyEvidenceBeforeFitH3(t *testing.T) {
	a := fixtureVideoRelayReferenceAccount(13, map[string]any{
		"reference_format":          "arrays",
		"reference_upstream_limits": map[string]any{"video_total_le_output": true},
		"model_overrides": map[string]any{"base-video": map[string]any{
			"reference_limits": map[string]any{"max_videos": 1, "max_total": 1, "reference_resolutions": []string{"720p"}},
		}},
	})
	const legacy = `{
		"default_seconds":5,"max_seconds":10,"min_seconds":5,
		"model_overrides":{"base-video":{"reference_limits":{
			"max_images":0,"max_videos":1,"max_audios":0,"max_total":1,
			"allow_first_frame":false,"allow_last_frame":false,"allow_image_base64":false,
			"image_base64_max_bytes":0,"base64_total_max_bytes":0,"allow_audio_only":false,
			"require_image_or_video":false,"reference_resolutions":["720p"]}}},
		"reference_format":"arrays","reference_upstream_limits":{
			"video_min_seconds":null,"video_max_seconds":null,"video_total_max_seconds":null,
			"video_total_le_output":true,"audio_total_max_seconds":null},
		"resolutions":["720p","1440p"]}`
	attachVideoRelayProfileFixture(t, &a, map[string][]string{"base-video": {"720p"}})
	p, ok := verifiedVideoRelayEvidenceProfile(&a)
	require.True(t, ok)
	draft := p.draft()
	draft.ProofNote = ""
	caps, _ := a.openAIEndpointCapabilitySet()
	bound, err := json.Marshal([]any{draft, a.ID, p.VerifiedRouteFingerprint, a.Platform, a.Type, a.GetModelMapping(), caps, json.RawMessage(legacy)})
	require.NoError(t, err)
	require.Equal(t, videoRelayFingerprint("video-evidence-binding-v1", string(bound)), p.VerifiedConfigHash)
	contract, _, ready := a.videoRelayEvidenceReady("base-video", "720p", true)
	require.True(t, ready)
	snap := &VideoRelayBillingSnapshot{EvidenceProfile: contract}
	require.True(t, videoRelayQueuedEvidenceReady(&a, snap, "base-video", "720p"))
	settings, ok := a.VideoRelaySettingsForModel("base-video")
	require.True(t, ok)
	body, err := BuildVideoRelaySubmitBody(VideoRelayRequest{Prompt: "fixture", Videos: []string{"https://example.invalid/v"}}, &VideoRelayTask{UpstreamModel: "base-video", Seconds: 5, Resolution: "720p"}, settings.referenceFormat())
	require.NoError(t, err)
	require.Equal(t, `{"model":"base-video","prompt":"fixture","seconds":"5","resolution":"720p","videos":["https://example.invalid/v"]}`, string(body))

	// An actual change to an already verified account must still revoke the proof.
	a.Groups = []*Group{{ID: 10, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard}}
	_, changed, err := applyVideoSettingsPatch(&a, VideoSettingsPatch{GroupID: 10, Target: "override", BaseModel: "another", ExpectedRevision: videoSettingsSource(&a, nil).ExpectedRevision, Spec: fitH3FixtureRow()}, nil)
	require.NoError(t, err)
	require.True(t, changed)
	require.False(t, videoRelayQueuedEvidenceReady(&a, snap, "base-video", "720p"))
	require.NotContains(t, a.Credentials[VideoRelayEvidenceProfileKey], "verified_config_hash")
	require.True(t, contract.Valid("base-video", "720p"))
}

func fitH3FixtureRow() map[string]any {
	return map[string]any{
		"reference_format": "fit_h3", "min_seconds": 5, "max_seconds": 15, "default_seconds": 5, "resolutions": []string{"480p", "768p"},
		"reference_limits": map[string]any{"max_images": 9, "max_total": 9, "reference_resolutions": []string{"480p", "768p"}},
	}
}

func TestVideoRelayFitH3Settings(t *testing.T) {
	a := singleSourceFixtureAccount()
	const name = "minimax H3-self"
	a.Credentials["model_mapping"].(map[string]any)["public-h3"] = name
	root := a.Credentials[OpenAIVideoRelayCredentialsKey].(map[string]any)
	root["model_overrides"].(map[string]any)[name] = map[string]any{"cost_rules": []VideoRelayPriceRule{relayRule("480p", VideoRelayPricePerSecond, 5, 15, 0.2)}}
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials))
	original := videoSettingsSource(a, nil)
	patch := VideoSettingsPatch{GroupID: 7, Target: "override", BaseModel: name, ExpectedRevision: original.ExpectedRevision}
	for _, tc := range []struct {
		field string
		value any
		cause error
	}{
		{"max_seconds", 16, errFitH3Seconds}, {"allowed_seconds", []int{5, 16}, errFitH3Seconds}, {"resolutions", []string{"720p"}, errFitH3Resolution},
		{"reference_limits", nil, errFitH3Limits},
	} {
		patch.Spec = fitH3FixtureRow()
		if tc.value == nil {
			delete(patch.Spec, tc.field)
		} else {
			patch.Spec[tc.field] = tc.value
		}
		_, changed, err := applyVideoSettingsPatch(a, patch, nil)
		require.ErrorContains(t, err, tc.cause.Error())
		require.False(t, changed)
		require.Equal(t, original.ExpectedRevision, videoSettingsSource(a, nil).ExpectedRevision)
	}
	for field, value := range map[string]any{"max_images": 10, "max_total": 10, "max_videos": 1, "max_audios": 1, "allow_image_base64": true, "image_base64_max_bytes": 1, "base64_total_max_bytes": 1, "allow_audio_only": true, "require_image_or_video": true, "allow_first_frame": true, "allow_last_frame": true} {
		row := fitH3FixtureRow()
		row["reference_limits"].(map[string]any)[field] = value
		_, err := parseVideoRelaySpec(row)
		require.ErrorIs(t, err, errFitH3Limits, "field %s", field)
	}
	_, err := effectiveVideoRelaySpec(fitH3FixtureRow(), nil)
	require.Error(t, err)
	patch.Spec = fitH3FixtureRow()
	_, changed, err := applyVideoSettingsPatch(a, patch, nil)
	require.NoError(t, err)
	require.True(t, changed)
	_, _, err = applyVideoSettingsPatch(a, patch, nil)
	require.ErrorIs(t, err, errVideoSettingsConflict)
	saved := videoSettingsSource(a, nil)
	require.Equal(t, original.Defaults, saved.Defaults)
	require.Equal(t, original.Overrides["arbitrary-source-model"], saved.Overrides["arbitrary-source-model"])
	cost, err := a.EstimateVideoRelayAccountCost(name, "480p", 5, false)
	require.NoError(t, err)
	require.NotNil(t, cost)
	require.Equal(t, 1.0, *cost)
	projected := *a
	projected.Credentials = maps.Clone(a.Credentials)
	projected.Credentials[OpenAIVideoRelayCredentialsKey] = VideoRelaySchedulerProjection(a.Credentials[OpenAIVideoRelayCredentialsKey])
	spec, ok := projected.VideoRelaySettingsForModel(name)
	require.True(t, ok)
	require.Equal(t, "fit_h3", spec.referenceFormat())
	// An unsupported orientation excludes only this format, not another compatible candidate.
	legacy, valid := a.VideoRelaySettingsForModel("legacy-muse")
	require.True(t, valid)
	require.Nil(t, validateVideoRelaySubmission(VideoRelayReferenceSummary{}, legacy, "720p", "1:1"))
	require.NotNil(t, validateVideoRelaySubmission(VideoRelayReferenceSummary{}, spec, "480p", "1:1"))
	require.Equal(t, 9, spec.referenceLimits().MaxImages)
	require.False(t, videoRelayReferenceConditionPossible(spec, "480p", true))
	require.True(t, videoRelayReferenceConditionPossible(spec, "768p", false))
}

func TestVideoRelayFitH3ScopedOverride(t *testing.T) {
	a := singleSourceFixtureAccount()
	row := fitH3FixtureRow()
	row["cost_rules"] = []VideoRelayPriceRule{relayRule("480p", VideoRelayPricePerSecond, 5, 15, 0.2)}
	raw, err := json.Marshal(map[string]any{"overrides": map[string]any{"upsert": map[string]any{"other model": row}}})
	require.NoError(t, err)
	fields := map[string]json.RawMessage{"video_settings_patch": raw}
	_, _, err = applyScopedAccountConfigMode(a, a.Credentials, fields, false)
	require.Error(t, err)
	a.Credentials["openai_capabilities"] = []any{"videos"}
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials))
	_, _, err = applyScopedAccountConfigMode(a, a.Credentials, fields, true)
	require.Error(t, err)
	merged, selection, err := applyScopedAccountConfigMode(a, a.Credentials, fields, false)
	require.NoError(t, err)
	require.NoError(t, normalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, merged, selection))
	a.Credentials = merged
	_, safe := ScopedVideoConfig(a)
	require.True(t, safe)
	spec, ok := a.VideoRelaySettingsForModel("other model")
	require.True(t, ok)
	require.Equal(t, "fit_h3", spec.referenceFormat())
	cost, err := a.EstimateVideoRelayAccountCost("other model", "480p", 5, false)
	require.NoError(t, err)
	require.NotNil(t, cost)
	require.Equal(t, 1.0, *cost)
}

func TestVideoRelayFitH3QueuedWire(t *testing.T) {
	row := fitH3FixtureRow()
	row["models_by_seconds"] = map[string]string{"15": "special-final"}
	settings, err := parseVideoRelaySpec(row)
	require.NoError(t, err)
	for _, res := range []string{"480p", "768p"} {
		for ratio, direction := range map[string]string{"16:9": "横", "9:16": "竖"} {
			for _, count := range []int{0, 1, 9} {
				t.Run(fmt.Sprintf("%s%s/%d", res, direction, count), func(t *testing.T) {
					input := map[string]any{"model": "public", "prompt": "sunrise", "seconds": "15", "resolution": res, "aspect_ratio": ratio}
					want := map[string]any{"model": "special-final", "prompt": "sunrise", "duration": float64(15), "resolution": res + direction}
					var images []string
					for i := 0; i < count; i++ {
						link := fmt.Sprintf("https://example.invalid/%d?a=1&b=%%2F", i)
						images = append(images, link)
						want[fmt.Sprintf("ref_image_%d", i)] = link
					}
					if count == 1 {
						input["input_reference"] = images[0]
					} else if count > 0 {
						input["images"] = images
					}
					encoded, err := json.Marshal(input)
					require.NoError(t, err)
					req, failure := ParseVideoRelayRequest("application/json", encoded)
					require.Nil(t, failure)
					seconds, resolution, ok := settings.resolve(req)
					require.True(t, ok)
					require.Nil(t, validateVideoRelaySubmission(req.References, settings, resolution, req.AspectRatio))
					prepared, failure := PrepareVideoRelayAdmission(context.Background(), &APIKey{}, req, 1, nil)
					require.Nil(t, failure)
					manifest, failure := prepared.Value(videoRelayAdmissionKey{}).(videoRelayAdmission).manifest.encode(settings.referenceFormat())
					require.Nil(t, failure)
					task := &VideoRelayTask{UpstreamModel: VideoRelayModelForSeconds("base", settings.ModelsBySeconds, seconds), Seconds: seconds, Resolution: resolution}
					for range 2 {
						payload, err := decodeVideoRelayQueuePayload(manifest, 0)
						require.NoError(t, err)
						require.Equal(t, "fit_h3", payload.Format)
						restored, err := payload.request("")
						require.NoError(t, err)
						body, err := BuildVideoRelaySubmitBody(restored, task, payload.Format)
						require.NoError(t, err)
						var wire map[string]any
						require.NoError(t, json.Unmarshal(body, &wire))
						require.Equal(t, want, wire)
						require.Equal(t, res, task.Resolution)
					}
				})
			}
		}
	}
}

func TestVideoRelayFitH3RefusesUnsupportedInputs(t *testing.T) {
	spec, err := parseVideoRelaySpec(fitH3FixtureRow())
	require.NoError(t, err)
	seconds, res, ok := spec.resolve(VideoRelayRequest{})
	require.True(t, ok)
	require.Equal(t, 5, seconds)
	require.Equal(t, "480p", res)
	for _, n := range []int{1, 4, 16} {
		_, _, ok = spec.resolve(VideoRelayRequest{Seconds: n})
		require.False(t, ok)
	}
	row := fitH3FixtureRow()
	row["min_seconds"] = 1
	extended, err := parseVideoRelaySpec(row)
	require.NoError(t, err)
	_, _, ok = extended.resolve(VideoRelayRequest{Seconds: 1})
	require.True(t, ok)
	task := &VideoRelayTask{UpstreamModel: "any", Seconds: 1, Resolution: "480p"}
	_, err = BuildVideoRelaySubmitBody(VideoRelayRequest{Prompt: "text", AspectRatio: "9:16"}, task, extended.referenceFormat())
	require.NoError(t, err)
	link := "https://example.invalid/image"
	for _, req := range []VideoRelayRequest{
		{}, {AspectRatio: "1:1"}, {AspectRatio: "4:3"}, {AspectRatio: "16:9", Images: []string{link, link, link, link, link, link, link, link, link, link}},
		{AspectRatio: "16:9", Images: []string{link, ""}}, {AspectRatio: "16:9", Images: []string{"data:image/png;base64,YQ=="}},
		{AspectRatio: "16:9", Videos: []string{link}}, {AspectRatio: "16:9", Audios: []string{link}}, {AspectRatio: "16:9", FirstFrame: link, LastFrame: link},
	} {
		req.Prompt = "text"
		refs, failure := SummarizeVideoRelayReferences(req)
		if failure == nil {
			require.NotNil(t, validateVideoRelaySubmission(refs, spec, "480p", req.AspectRatio))
		}
		_, err := BuildVideoRelaySubmitBody(req, task, spec.referenceFormat())
		require.Error(t, err)
	}
}
