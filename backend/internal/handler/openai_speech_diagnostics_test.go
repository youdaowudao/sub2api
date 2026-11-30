//go:build unit && !red_old

package handler

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestSpeechOpsDiagnosticsNeverPersistInputOrRawUpstream(t *testing.T) {
	for _, path := range []string{"/v1/audio/speech", "/audio/speech"} {
		secret := "raw spoken text and upstream body"
		entry := &service.OpsInsertErrorLogInput{
			RequestPath: path, StatusCode: 429,
			ErrorMessage: secret, ErrorBody: secret, UpstreamErrorMessage: &secret, UpstreamErrorDetail: &secret,
			UpstreamErrorsJSON: &secret,
			UpstreamErrors: []*service.OpsUpstreamErrorEvent{{
				AccountID: 12, UpstreamStatusCode: 429, Message: secret, Detail: secret, UpstreamResponseBody: secret,
				ReportedHeaders: map[string]string{"authorization": secret},
			}},
		}
		redactSpeechOpsDiagnostics(entry)
		require.NotContains(t, entry.ErrorMessage, secret)
		require.Empty(t, entry.ErrorBody)
		require.Nil(t, entry.UpstreamErrorDetail)
		require.Nil(t, entry.UpstreamErrorsJSON)
		require.NotContains(t, *entry.UpstreamErrorMessage, secret)
		require.EqualValues(t, 12, entry.UpstreamErrors[0].AccountID)
		require.Equal(t, 429, entry.UpstreamErrors[0].UpstreamStatusCode)
		require.NotContains(t, entry.UpstreamErrors[0].Message, secret)
		require.Empty(t, entry.UpstreamErrors[0].Detail)
		require.Empty(t, entry.UpstreamErrors[0].UpstreamResponseBody)
		require.Empty(t, entry.UpstreamErrors[0].ReportedHeaders)
	}
	other := &service.OpsInsertErrorLogInput{RequestPath: "/v1/tts", ErrorMessage: "old", ErrorBody: "old"}
	redactSpeechOpsDiagnostics(other)
	require.Equal(t, "old", other.ErrorMessage)
	require.Equal(t, "old", other.ErrorBody)
}

func TestSpeechEndpointsNormalizeOnlyTheTwoRoutes(t *testing.T) {
	for _, path := range []string{"/audio/speech", "/v1/audio/speech"} {
		require.True(t, IsOpenAISpeechPath(path))
		require.Equal(t, EndpointAudioSpeech, NormalizeInboundEndpoint(path))
		require.Equal(t, EndpointAudioSpeech, DeriveUpstreamEndpoint(EndpointAudioSpeech, path, service.PlatformOpenAI))
	}
	for _, path := range []string{"/v1/tts", "/foo/audio/speech", "/v1/audio/speech/other"} {
		require.False(t, IsOpenAISpeechPath(path))
	}
}

func TestSpeechAudioIsNotScannedAsSSEError(t *testing.T) {
	state := &opsCaptureWriterState{limit: opsCaptureWriterLimit, speechBinary: true}
	audio := []byte("ID3audio\ndata: {\"type\":\"error\",\"error\":{\"message\":\"private binary\"}}\n\n")
	state.captureResponseChunk(audio, 200)
	require.Zero(t, state.buf.Len())
	require.Empty(t, state.probe)
	require.Empty(t, state.lineProbe)
	require.False(t, state.terminalFound)
	state.captureResponseChunk([]byte(`{"error":{"message":"fixed failure"}}`), 429)
	require.NotZero(t, state.buf.Len(), "the existing error classification still receives fixed errors")
}
