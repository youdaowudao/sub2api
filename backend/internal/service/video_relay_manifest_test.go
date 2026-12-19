//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/stretchr/testify/require"
)

func TestVideoRelayV2QueueManifestAndLegacyDecode(t *testing.T) {
	input, failure := ParseVideoRelayRequest("application/json", []byte(`{"model":"fixture","prompt":" @图片1 ","images":["https://fixture.test/ref.png","aW1hZ2U="],"videos":["https://fixture.test/v.mp4"],"audios":["https://fixture.test/a.mp3"]}`))
	require.Nil(t, failure)
	ctx, release := httputil.WithRequestBodyMemoryBudget(context.Background(), httputil.NewBodyMemoryBudget(1<<20))
	defer release()
	prepared, failure := PrepareVideoRelayAdmission(ctx, &APIKey{}, input, 1, nil)
	require.Nil(t, failure)
	admission := prepared.Value(videoRelayAdmissionKey{}).(videoRelayAdmission)
	raw, failure := admission.manifest.encode(VideoRelayReferenceArrays)
	require.Nil(t, failure)
	require.NotContains(t, string(raw), "aW1hZ2U=")
	require.Equal(t, "aW1hZ2U=", admission.inline)
	var old videoRelayQueuePayload
	require.NoError(t, json.Unmarshal(raw, &old))
	require.Empty(t, old.Prompt)
	require.Empty(t, old.IPPolicy)
	decoded, err := decodeVideoRelayQueuePayload(raw, int64(len(admission.inline)))
	require.NoError(t, err)
	restored, err := decoded.request(admission.inline)
	require.NoError(t, err)
	require.Equal(t, input.Images, restored.Images)
	require.Equal(t, input.Videos, restored.Videos)
	require.Equal(t, input.Audios, restored.Audios)
	require.Equal(t, input.Prompt, restored.Prompt)
	require.Equal(t, input.References, restored.References)
	_, err = decoded.request("")
	require.Error(t, err)
	_, err = decodeVideoRelayQueuePayload(raw, 0)
	require.Error(t, err)
}

func TestVideoRelayManifestEncodingUsesAcceptedFormat(t *testing.T) {
	input, failure := ParseVideoRelayRequest("application/json", []byte(`{"model":"fixture","prompt":"text","images":["https://fixture.test/image.png"]}`))
	require.Nil(t, failure)
	ctx, failure := PrepareVideoRelayAdmission(context.Background(), &APIKey{}, input, 1, nil)
	require.Nil(t, failure)
	admission := ctx.Value(videoRelayAdmissionKey{}).(videoRelayAdmission)
	old, failure := admission.manifest.encode(VideoRelayReferenceArrays)
	require.Nil(t, failure)
	require.NotContains(t, string(old), `"format"`)
	frames, failure := admission.manifest.encode(VideoRelayReferenceFrames)
	require.Nil(t, failure)
	decoded, err := decodeVideoRelayQueuePayload(frames, 0)
	require.NoError(t, err)
	require.Equal(t, VideoRelayReferenceFrames, decoded.Format)
	request, err := decoded.request("")
	require.NoError(t, err)
	require.Equal(t, input.Images, request.Images)
}

func TestVideoRelayLegacyManifestStrictAndHistoricalPrompt(t *testing.T) {
	raw := []byte(`{"prompt":"historical @图片9","images":["https://fixture.test/reference.png"],"ip_policy":"no-ip-rules-v1"}`)
	payload, err := decodeVideoRelayQueuePayload(raw, 0)
	require.NoError(t, err)
	input, err := payload.request("")
	require.NoError(t, err)
	require.Equal(t, "historical @图片9", input.Prompt)
	for _, raw := range []string{
		`{"prompt":"fixture","ip_policy":"no-ip-rules-v1","unknown":true}`,
		`{"Prompt":"fixture","ip_policy":"no-ip-rules-v1"}`,
		`{"prompt":"fixture","prompt":"another","ip_policy":"no-ip-rules-v1"}`,
	} {
		_, err := decodeVideoRelayQueuePayload([]byte(raw), 0)
		require.Error(t, err)
	}
}

func TestVideoRelayExtendedArraysModelAndQueue(t *testing.T) {
	account := singleSourceFixtureAccount()
	root := account.Credentials[OpenAIVideoRelayCredentialsKey].(map[string]any)
	root["model_overrides"].(map[string]any)["extended"] = map[string]any{
		"reference_format": VideoRelayReferenceArrays,
		"reference_limits": map[string]any{
			"max_images": 3, "max_videos": 1, "max_audios": 1, "max_total": 6,
			"allow_first_frame": true, "allow_last_frame": true, "allow_frames_with_references": true,
			"allow_last_frame_without_first": true, "count_frames_as_images": true,
			"allow_previous_video": true, "allow_mute_voice": true, "allow_image_base64": true,
			"image_base64_max_bytes": 100, "base64_total_max_bytes": 100,
			"allow_audio_only": true, "reference_resolutions": []string{"720p"},
		},
	}
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(account.Platform, account.Type, account.Credentials))
	settings, ok := account.VideoRelaySettingsForModel("extended")
	require.True(t, ok)
	legacy, ok := account.VideoRelaySettingsForModel("legacy-muse")
	require.True(t, ok)
	require.Equal(t, VideoRelayReferenceFrames, legacy.referenceFormat())
	input, failure := ParseVideoRelayRequest("application/json", []byte(`{"model":"extended","prompt":"fixture","first_frame":"YQ==","last_frame":"https://fixture.test/end.png","images":["https://fixture.test/image.png"],"videos":["https://fixture.test/ref.mp4"],"audios":["https://fixture.test/audio.mp3"],"previous_video":{"video_url":"https://fixture.test/prev.mp4"},"mute_voice":false}`))
	require.Nil(t, failure)
	require.Nil(t, ValidateVideoRelayReferences(input.References, settings, "720p"))
	require.NotNil(t, ValidateVideoRelayReferences(input.References, legacy, "720p"))
	require.Equal(t, 6, input.References.TotalCount())
	require.True(t, input.References.HasReferenceVideo())
	tooMany := input.References
	tooMany.Images++
	require.NotNil(t, ValidateVideoRelayReferences(tooMany, settings, "720p"))
	ctx, release := httputil.WithRequestBodyMemoryBudget(context.Background(), httputil.NewBodyMemoryBudget(1<<20))
	defer release()
	prepared, failure := PrepareVideoRelayAdmission(ctx, &APIKey{}, input, 1, nil)
	require.Nil(t, failure)
	admission := prepared.Value(videoRelayAdmissionKey{}).(videoRelayAdmission)
	manifest, failure := admission.manifest.encode(settings.referenceFormat())
	require.Nil(t, failure)
	require.Contains(t, string(manifest), `"mute_voice":false`)
	decoded, err := decodeVideoRelayQueuePayload(manifest, int64(len(admission.inline)))
	require.NoError(t, err)
	restored, err := decoded.request(admission.inline)
	require.NoError(t, err)
	require.Equal(t, input.References, restored.References)
	wire, err := BuildVideoRelaySubmitBody(restored, &VideoRelayTask{UpstreamModel: "mapped", Seconds: 4, Resolution: "720p"}, decoded.Format)
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"mapped","prompt":"fixture","seconds":"4","resolution":"720p","image":"YQ==","last_frame":"https://fixture.test/end.png","images":["https://fixture.test/image.png"],"videos":["https://fixture.test/ref.mp4"],"audios":["https://fixture.test/audio.mp3"],"previous_video":{"video_url":"https://fixture.test/prev.mp4"},"mute_voice":false}`, string(wire))
	alone, failure := ParseVideoRelayRequest("application/json", []byte(`{"model":"extended","prompt":"fixture","last_frame":"https://fixture.test/end.png","previous_video":{"video_url":"https://fixture.test/prev.mp4"}}`))
	require.Nil(t, failure)
	require.False(t, alone.References.HasReferenceVideo())
	require.Nil(t, ValidateVideoRelayReferences(alone.References, settings, "720p"))
	require.NotNil(t, ValidateVideoRelayReferences(alone.References, legacy, "720p"))
	refs := videoCatalogReferenceSpec(settings, "720p", false, nil)
	require.True(t, refs.AllowPreviousVideo)
	require.True(t, refs.AllowMuteVoice)
	require.True(t, refs.AllowLastFrameWithoutFirst)
	require.Zero(t, refs.MinVideos)
	for _, fields := range []string{`,"previous_video":{"video_id":"task"}`, `,"previous_video":{"video_url":"file:///tmp/a"}`, `,"previous_video":{"video_url":"https://fixture.test/a","video_url":"https://fixture.test/b"}`, `,"mute_voice":"false"`, `,"mute_voice":null`} {
		_, invalid := ParseVideoRelayRequest("application/json", []byte(`{"model":"extended","prompt":"fixture"`+fields+`}`))
		require.NotNil(t, invalid)
	}
}

func TestVideoRelayExtendedCatalogAndMuteOnlyManifest(t *testing.T) {
	settings := OpenAIVideoRelaySettings{Resolutions: []string{"720p"}, ReferenceFormat: VideoRelayReferenceArrays, ReferenceLimits: &VideoRelayReferenceLimits{MaxImages: 1, MaxTotal: 1, AllowFirstFrame: true, AllowFramesWithReferences: true, AllowMuteVoice: true, ReferenceResolutions: []string{"720p"}}}
	refs := videoCatalogReferenceSpec(settings, "720p", false, nil)
	require.True(t, *refs.AllowFirstFrame)
	require.False(t, refs.AllowFramesWithReferences, "a one-slot model cannot actually mix two inputs")
	req, failure := ParseVideoRelayRequest("application/json", []byte(`{"model":"extended","prompt":"fixture","mute_voice":false}`))
	require.Nil(t, failure)
	require.Zero(t, req.References.TotalCount())
	require.Nil(t, ValidateVideoRelayReferences(req.References, settings, "720p"))
	ctx, failure := PrepareVideoRelayAdmission(context.Background(), &APIKey{}, req, 1, nil)
	require.Nil(t, failure)
	raw := ctx.Value(videoRelayAdmissionKey{}).(videoRelayAdmission).payload
	require.Contains(t, string(raw), `"format":2`)
	decoded, err := decodeVideoRelayQueuePayload(raw, 0)
	require.NoError(t, err)
	restored, err := decoded.request("")
	require.NoError(t, err)
	require.NotNil(t, restored.MuteVoice)
	require.False(t, *restored.MuteVoice)
	settings.ReferenceLimits.AllowMuteVoice = false
	require.NotNil(t, ValidateVideoRelayReferences(restored.References, settings, "720p"))
}

func TestVideoRelayExtendedCatalogRespectsSharedAndGlobalImageCapacity(t *testing.T) {
	for _, tc := range []struct {
		name      string
		limits    VideoRelayReferenceLimits
		wantTotal int
	}{
		{"individual frames only", VideoRelayReferenceLimits{MaxImages: 1, MaxTotal: 2, AllowFirstFrame: true, AllowLastFrame: true, AllowLastFrameWithoutFirst: true, CountFramesAsImages: true}, 1},
		{"global image limit", VideoRelayReferenceLimits{MaxImages: 30, MaxTotal: 50, AllowFirstFrame: true, AllowLastFrame: true, AllowFramesWithReferences: true}, 30},
		{"shared images and ordinary video", VideoRelayReferenceLimits{MaxImages: 20, MaxVideos: 5, MaxAudios: 5, MaxTotal: 30, AllowFirstFrame: true, AllowLastFrame: true, AllowFramesWithReferences: true, CountFramesAsImages: true, AllowPreviousVideo: true}, 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.limits.ReferenceResolutions = []string{"720p"}
			settings := OpenAIVideoRelaySettings{Resolutions: []string{"720p"}, ReferenceFormat: VideoRelayReferenceArrays, ReferenceLimits: &tc.limits}
			refs := videoCatalogReferenceSpec(settings, "720p", tc.limits.MaxVideos > 0, nil)
			require.Equal(t, tc.wantTotal, *refs.MaxTotal)
		})
	}
}
