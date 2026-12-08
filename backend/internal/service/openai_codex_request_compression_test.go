//go:build unit && !red_old

package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/stretchr/testify/require"
)

type codexCompressionCaptureUpstream struct {
	enabled bool
	body    string
	request *http.Request
}

func (u *codexCompressionCaptureUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	u.enabled = CodexRequestCompressionEnabled(req.Context())
	u.request = req
	data, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	if err := req.Body.Close(); err != nil {
		return nil, err
	}
	u.body = string(data)
	req.GetBody = nil // A transport can make a consumed body non-replayable.
	return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
}
func (u *codexCompressionCaptureUpstream) DoWithTLS(req *http.Request, proxy string, id int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxy, id, concurrency)
}

func TestDoOpenAIUpstreamPassesOnlyAccountCompressionOptIn(t *testing.T) {
	for _, typ := range []string{AccountTypeOAuth, AccountTypeSetupToken, AccountTypeAPIKey} {
		for _, enabled := range []bool{false, true} {
			t.Run(typ+"/"+map[bool]string{true: "on", false: "off"}[enabled], func(t *testing.T) {
				account := &Account{ID: 1, Platform: PlatformOpenAI, Type: typ, Extra: map[string]any{"codex_request_compression": enabled}}
				upstream := &codexCompressionCaptureUpstream{}
				svc := &OpenAIGatewayService{httpUpstream: upstream}
				req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, chatgptCodexURL, strings.NewReader(`{"model":"gpt-5.1"}`))
				require.NoError(t, err)
				resp, err := svc.doOpenAIUpstream(req, "", account)
				require.NoError(t, err)
				require.NoError(t, resp.Body.Close())
				require.Equal(t, enabled && typ != AccountTypeAPIKey, upstream.enabled)
				require.Equal(t, `{"model":"gpt-5.1"}`, upstream.body)
				require.Same(t, req, upstream.request)
				require.Nil(t, req.GetBody, "transport replayability changes must reach the caller")
				require.Empty(t, req.Header.Get("Content-Encoding"), "pre-transport body remains JSON")
			})
		}
	}
}
