//go:build unit && !red_old

package handler

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestResponsesWSUsageObservationTracksActualFrames(t *testing.T) {
	first := `{"type":"response.create","model":"gpt-5.4","input":[{"type":"message","role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,AAAA"}]}]}`
	second := `{"type":"response.create","model":"gpt-5.4","input":[{"type":"message","role":"user","content":"next"}]}`
	for _, mode := range []string{service.OpenAIWSIngressModePassthrough, service.OpenAIWSIngressModeCtxPool} {
		t.Run(mode, func(t *testing.T) {
			got := runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{firstPayload: first, secondPayload: second, ingressMode: mode})
			require.Len(t, got.logs, 2)
			a, b := got.logs[0].RequestObservation, got.logs[1].RequestObservation
			require.NotNil(t, a)
			require.NotNil(t, b)
			require.NotNil(t, a.Input)
			require.NotNil(t, b.Input)
			require.Equal(t, int64(1), a.InputImages)
			require.Equal(t, int64(0), b.InputImages)
			require.Equal(t, 1, a.WSTurn)
			require.Equal(t, 2, b.WSTurn)
			require.Equal(t, int64(len(first)), *a.BodyBytes)
			require.Equal(t, int64(len(second)), *b.BodyBytes)
			require.Equal(t, "ws", a.UpstreamTransport)
			require.Equal(t, "ws", b.UpstreamTransport)
		})
	}
}
