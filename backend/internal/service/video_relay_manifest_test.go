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
