//go:build unit

package service

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"testing"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

const singleSourceFixtureFormat = "single_video_url"
const singleSourceFixtureURL = "https://example.invalid/source.mp4?X-Amz-Signature=synthetic%2Fvalue&part=1"

func singleSourceFixtureLimits() map[string]any {
	return map[string]any{
		"max_videos": 1, "max_total": 1, "require_image_or_video": true,
		"reference_resolutions": []string{"720p"},
	}
}

func singleSourceFixtureAccount() *Account {
	return &Account{ID: 42, Name: "fixture", Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive,
		GroupIDs: []int64{7}, Groups: []*Group{{ID: 7, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard}},
		Credentials: map[string]any{
			"api_key": "synthetic-key", "base_url": "https://example.com",
			"openai_capabilities": []any{"videos", "chat_completions", "media_multi_endpoint"},
			"model_mapping":       map[string]any{"public-edit": "arbitrary-source-model", "public-muse": "legacy-muse", "public-normal": "normal-video"},
			OpenAIVideoRelayCredentialsKey: map[string]any{
				"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 5, "default_seconds": 5,
				"reference_format": VideoRelayReferenceFrames, "status_identity": VideoRelayStatusIdentityPathBound,
				"reference_limits": map[string]any{"max_images": 1, "max_total": 2, "allow_first_frame": true, "allow_last_frame": true, "reference_resolutions": []string{"720p"}},
				"model_overrides": map[string]any{
					"arbitrary-source-model": map[string]any{"reference_format": singleSourceFixtureFormat, "reference_limits": singleSourceFixtureLimits()},
					"normal-video":           map[string]any{"reference_limits": map[string]any{}},
				},
			},
		},
	}
}

func TestVideoRelaySingleSourceURLModelAndWire(t *testing.T) {
	a := singleSourceFixtureAccount()
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials))
	model, ok := a.VideoRelaySettingsForModel("arbitrary-source-model")
	require.True(t, ok)
	require.Equal(t, singleSourceFixtureFormat, model.referenceFormat())
	require.Equal(t, VideoRelayStatusIdentityPathBound, a.VideoRelayStatusIdentity())
	muse, ok := a.VideoRelaySettingsForModel("legacy-muse")
	require.True(t, ok)
	require.Equal(t, VideoRelayReferenceFrames, muse.referenceFormat())
	require.Nil(t, ValidateVideoRelayReferences(VideoRelayReferenceSummary{FirstFrame: true, LastFrame: true}, muse, "720p"))
	normal, ok := a.VideoRelaySettingsForModel("normal-video")
	require.True(t, ok)
	require.Equal(t, VideoRelayReferenceFrames, normal.referenceFormat())
	require.Nil(t, ValidateVideoRelayReferences(VideoRelayReferenceSummary{}, normal, "720p"))

	projected := *a
	projected.Credentials = maps.Clone(a.Credentials)
	projected.Credentials[OpenAIVideoRelayCredentialsKey] = VideoRelaySchedulerProjection(a.Credentials[OpenAIVideoRelayCredentialsKey])
	got, ok := projected.VideoRelaySettingsForModel("arbitrary-source-model")
	require.True(t, ok)
	require.Equal(t, model, got)
	require.True(t, videoRelayReferenceConditionPossible(got, "720p", true))
	require.False(t, videoRelayReferenceConditionPossible(got, "720p", false))
	refs := videoCatalogReferenceSpec(got, "720p", true, nil)
	require.Equal(t, 1, refs.MinVideos)
	require.Equal(t, 1, *refs.MaxVideos)

	req, failure := ParseVideoRelayRequest("application/json", []byte(`{"model":"public-edit","prompt":"edit","seconds":5,"resolution":"720p","aspect_ratio":"16:9","videos":["`+singleSourceFixtureURL+`"]}`))
	require.Nil(t, failure)
	require.Nil(t, ValidateVideoRelayReferences(req.References, model, "720p"))
	task := &VideoRelayTask{UpstreamModel: "arbitrary-source-model", Seconds: 5, Resolution: "720p"}
	raw, err := BuildVideoRelaySubmitBody(req, task, model.referenceFormat())
	require.NoError(t, err)
	var body map[string]any
	require.NoError(t, json.Unmarshal(raw, &body))
	require.Equal(t, map[string]any{"model": task.UpstreamModel, "prompt": "edit", "seconds": "5", "resolution": "720p", "aspect_ratio": "16:9", "video_url": singleSourceFixtureURL}, body)

	for _, invalid := range []VideoRelayRequest{
		{Prompt: "edit"}, {Prompt: "edit", Videos: []string{singleSourceFixtureURL, singleSourceFixtureURL}},
		{Prompt: "edit", Videos: []string{singleSourceFixtureURL}, Images: []string{"https://example.invalid/a"}},
		{Prompt: "edit", Videos: []string{singleSourceFixtureURL}, Audios: []string{"https://example.invalid/a"}},
		{Prompt: "edit", FirstFrame: "https://example.invalid/a"},
		{Prompt: "edit", Videos: []string{"data:video/mp4;base64,YQ=="}},
	} {
		summary, failed := SummarizeVideoRelayReferences(invalid)
		if failed == nil {
			require.NotNil(t, ValidateVideoRelayReferences(summary, model, "720p"))
		}
		_, err := BuildVideoRelaySubmitBody(invalid, task, model.referenceFormat())
		require.Error(t, err)
	}
	require.NotNil(t, ValidateVideoRelayReferences(req.References, model, "1080p"))
	for _, raw := range []string{
		`{"model":"public-edit","prompt":"edit","video_url":"https://example.invalid/a"}`,
		`{"model":"public-edit","prompt":"edit","videos":["data:video/mp4;base64,YQ=="]}`,
	} {
		_, failure := ParseVideoRelayRequest("application/json", []byte(raw))
		require.NotNil(t, failure)
		require.Equal(t, http.StatusBadRequest, failure.Status)
	}
}

func TestVideoRelaySingleSourceURLScopes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(root, row map[string]any)
	}{
		{"root", func(root, _ map[string]any) { root["reference_format"] = singleSourceFixtureFormat }},
		{"root-null", func(root, _ map[string]any) { root["reference_format"] = nil }},
		{"override-null", func(_, row map[string]any) { row["reference_format"] = nil }},
		{"arrays-override", func(_, row map[string]any) { row["reference_format"] = VideoRelayReferenceArrays }},
		{"frames-override", func(_, row map[string]any) { row["reference_format"] = VideoRelayReferenceFrames }},
		{"unknown", func(_, row map[string]any) { row["reference_format"] = "unknown" }},
		{"missing-limits", func(_, row map[string]any) { delete(row, "reference_limits") }},
		{"null-limits", func(_, row map[string]any) { row["reference_limits"] = nil }},
		{"optional-video", func(_, row map[string]any) {
			row["reference_limits"].(map[string]any)["require_image_or_video"] = false
		}},
		{"two-videos", func(_, row map[string]any) { row["reference_limits"].(map[string]any)["max_videos"] = 2 }},
		{"extra-images", func(_, row map[string]any) { row["reference_limits"].(map[string]any)["max_images"] = 1 }},
		{"extra-total", func(_, row map[string]any) { row["reference_limits"].(map[string]any)["max_total"] = 2 }},
		{"bad-resolution", func(_, row map[string]any) {
			row["reference_limits"].(map[string]any)["reference_resolutions"] = []string{"1080p"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := singleSourceFixtureAccount()
			root := a.Credentials[OpenAIVideoRelayCredentialsKey].(map[string]any)
			row := root["model_overrides"].(map[string]any)["arbitrary-source-model"].(map[string]any)
			tc.change(root, row)
			_, ok := a.VideoRelaySettingsForModel("arbitrary-source-model")
			require.False(t, ok)
			require.Error(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials))
		})
	}
}

func TestVideoRelaySingleSourceURLManifest(t *testing.T) {
	req, failure := ParseVideoRelayRequest("application/json", []byte(`{"model":"public-edit","prompt":"edit","videos":["`+singleSourceFixtureURL+`"]}`))
	require.Nil(t, failure)
	prepared, failure := PrepareVideoRelayAdmission(context.Background(), &APIKey{}, req, 1, nil)
	require.Nil(t, failure)
	a := prepared.Value(videoRelayAdmissionKey{}).(videoRelayAdmission)
	require.Empty(t, a.inline)
	raw, failure := a.manifest.encode(singleSourceFixtureFormat)
	require.Nil(t, failure)
	p, err := decodeVideoRelayQueuePayload(raw, 0)
	require.NoError(t, err)
	require.Equal(t, singleSourceFixtureFormat, p.Format)
	restored, err := p.request("")
	require.NoError(t, err)
	require.Equal(t, req.Videos, restored.Videos)
	require.Equal(t, req.References, restored.References)
	require.Equal(t, req.Prompt, restored.Prompt)
}

func TestVideoRelaySingleSourceURLManagementPreservesScope(t *testing.T) {
	a := singleSourceFixtureAccount()
	root := a.Credentials[OpenAIVideoRelayCredentialsKey].(map[string]any)
	overrides := root["model_overrides"].(map[string]any)
	delete(overrides, "arbitrary-source-model")
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials))
	source := videoSettingsSource(a, nil)
	require.True(t, source.HasValidRoute)
	require.Equal(t, "valid", source.SpecState)
	patch := VideoSettingsPatch{GroupID: 7, Target: "override", BaseModel: "arbitrary-source-model", ExpectedRevision: source.ExpectedRevision, Spec: map[string]any{
		"reference_format": singleSourceFixtureFormat, "reference_limits": singleSourceFixtureLimits(),
	}}
	current, changed, err := applyVideoSettingsPatch(a, patch, nil)
	require.NoError(t, err)
	require.True(t, changed)
	currentFormat, err := json.Marshal(current["reference_format"])
	require.NoError(t, err)
	require.JSONEq(t, `"single_video_url"`, string(currentFormat))
	readback := videoSettingsSource(a, nil)
	format, err := json.Marshal(readback.Overrides["arbitrary-source-model"]["reference_format"])
	require.NoError(t, err)
	require.JSONEq(t, `"single_video_url"`, string(format))
	rootFormat, err := json.Marshal(readback.Defaults["reference_format"])
	require.NoError(t, err)
	require.JSONEq(t, `"frame_and_references"`, string(rootFormat))
	require.NotEqual(t, source.ExpectedRevision, readback.ExpectedRevision)
	_, _, err = applyVideoSettingsPatch(a, patch, nil)
	require.ErrorIs(t, err, errVideoSettingsConflict)

	projected := *a
	projected.Credentials = maps.Clone(a.Credentials)
	projected.Credentials[OpenAIVideoRelayCredentialsKey] = VideoRelaySchedulerProjection(a.Credentials[OpenAIVideoRelayCredentialsKey])
	require.Equal(t, readback.ExpectedRevision, videoSettingsSource(&projected, nil).ExpectedRevision)
	require.Equal(t, source.Overrides["normal-video"], readback.Overrides["normal-video"])

	// Mixed endpoint protection is unchanged; the authorized non-mixed scoped path can edit the enum.
	_, mixedSafe := ScopedVideoConfig(a)
	require.False(t, mixedSafe)
	payload := map[string]json.RawMessage{"video_settings_patch": json.RawMessage(`{"overrides":{"upsert":{"arbitrary-source-model":{"reference_format":"single_video_url","reference_limits":{"max_videos":1,"max_total":1,"require_image_or_video":true,"reference_resolutions":["720p"]}}}}}`)}
	_, _, err = applyScopedAccountConfigMode(a, a.Credentials, payload, false)
	require.Error(t, err)
	dedicated := singleSourceFixtureAccount()
	dedicated.Credentials["openai_capabilities"] = []any{"videos"}
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(dedicated.Platform, dedicated.Type, dedicated.Credentials))
	_, ok := ScopedVideoConfig(dedicated)
	require.True(t, ok)
	_, _, err = applyScopedAccountConfigMode(dedicated, dedicated.Credentials, payload, true)
	require.Error(t, err)
	merged, selection, err := applyScopedAccountConfigMode(dedicated, dedicated.Credentials, payload, false)
	require.NoError(t, err)
	require.NoError(t, normalizeOpenAIVideoRelayCredentials(dedicated.Platform, dedicated.Type, merged, selection))
	dedicated.Credentials = merged
	_, ok = ScopedVideoConfig(dedicated)
	require.True(t, ok)
	got, ok := dedicated.VideoRelaySettingsForModel("arbitrary-source-model")
	require.True(t, ok)
	require.Equal(t, singleSourceFixtureFormat, got.referenceFormat())

	patch.ExpectedRevision = readback.ExpectedRevision
	patch.Spec = map[string]any{"reference_format": singleSourceFixtureFormat}
	_, _, err = applyVideoSettingsPatch(a, patch, nil)
	require.Error(t, err)
	require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
	require.Contains(t, err.Error(), "单段源视频必须恰好允许一段视频且不能混用其他素材")
	require.Equal(t, readback.ExpectedRevision, videoSettingsSource(a, nil).ExpectedRevision)
	patch.Spec = map[string]any{}
	_, changed, err = applyVideoSettingsPatch(a, patch, nil)
	require.NoError(t, err)
	require.True(t, changed)
	inherited, ok := a.VideoRelaySettingsForModel("arbitrary-source-model")
	require.True(t, ok)
	require.Equal(t, VideoRelayReferenceFrames, inherited.referenceFormat())
}
