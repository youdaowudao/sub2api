//go:build unit && !red_old

package service

import (
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

// The capability gate and the actual dispatch must see the same saved target,
// even if that target is also a public mapping key for another model.
func TestQuickMixedVideoAccountUsesExactTargetCapability(t *testing.T) {
	for _, tc := range []struct {
		name       string
		capability string
		allowed    bool
	}{
		{"image enabled", "images", true},
		{"image disabled", "chat_completions", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := videoMultiCapabilityFixture([]string{"media_multi_endpoint", "videos", tc.capability})
			a.Credentials["model_mapping"] = map[string]any{"public-image": "gpt-image-2", "gpt-image-2": "gpt-5.4"}
			upstream := &httpUpstreamRecorder{resp: newJSONResponse(http.StatusOK, `{"data":[{"b64_json":"aGVsbG8="}]}`)}
			svc := &AccountTestService{accountRepo: &videoRelayAccountAdminRepo{saved: *a}, httpUpstream: upstream, cfg: &config.Config{}}
			c, rec := newTestContext()
			err := svc.TestAccountConnection(c, a.ID, "public-image", "draw", AccountTestModeDefault, AccountTestOptions{MappingTarget: "gpt-image-2"})
			if tc.allowed {
				require.NoError(t, err)
				require.Len(t, upstream.requests, 1)
				require.Equal(t, "/v1/images/generations", upstream.lastReq.URL.Path)
				require.Contains(t, rec.Body.String(), `"success":true`)
			} else {
				require.Error(t, err)
				require.Empty(t, upstream.requests)
				require.Contains(t, rec.Body.String(), "图片接口能力")
			}
		})
	}
}

func TestQuickOpenAISpeechTargetDoesNotUseTextTest(t *testing.T) {
	a := videoMultiCapabilityFixture([]string{"media_multi_endpoint", "videos", "chat_completions", "audio_speech"})
	a.Credentials["model_mapping"] = map[string]any{"public-voice": "muse-tts"}
	upstream := &httpUpstreamRecorder{}
	svc := &AccountTestService{accountRepo: &videoRelayAccountAdminRepo{saved: *a}, httpUpstream: upstream, cfg: &config.Config{}}
	c, rec := newTestContext()
	require.Error(t, svc.TestAccountConnection(c, a.ID, "public-voice", "", AccountTestModeDefault, AccountTestOptions{MappingTarget: "muse-tts"}))
	require.Empty(t, upstream.requests)
	require.Contains(t, rec.Body.String(), "当前测试方式不支持指定该模型")
}
