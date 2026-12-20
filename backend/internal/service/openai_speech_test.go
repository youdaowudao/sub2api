//go:build unit && !red_old

package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestParseOpenAISpeechRequest(t *testing.T) {
	body := []byte(`{"model":"muse-tts","input":" hello\nworld ","voice":"fixture","custom_options":{"pitch":2},"stream":false}`)
	got, err := ParseOpenAISpeechRequest(body)
	require.NoError(t, err)
	require.Equal(t, OpenAISpeechRequest{Model: "muse-tts", Input: " hello\nworld ", Voice: "fixture", Format: "mp3"}, got)
	for _, format := range []string{"mp3", "wav", "opus", "aac", "flac", "pcm", "m4a"} {
		got, err := ParseOpenAISpeechRequest([]byte(fmt.Sprintf(`{"model":"gemini-fixture","input":"hi","voice":"v","response_format":%q}`, format)))
		require.NoError(t, err)
		require.Equal(t, format, got.Format)
	}
	for _, raw := range []string{
		`[]`, `null`, `{"model":"x","input":"hi","voice":"v"} {}`,
		`{"model":"","input":"hi","voice":"v"}`,
		fmt.Sprintf(`{"model":%q,"input":"hi","voice":"v"}`, strings.Repeat("界", 101)),
		`{"model":42,"input":"hi","voice":"v"}`, `{"model":"x","input":[],"voice":"v"}`,
		`{"model":"x","input":"hi","voice":true}`, `{"model":"x","input":"  ","voice":"v"}`,
		`{"model":"x","input":"hi","voice":" "}`,
		`{"model":"x","input":"hi","voice":"v","stream":true}`,
		`{"model":"x","input":"hi","voice":"v","STREAM":true}`,
		`{"model":"x","input":"hi","voice":"v","Response_Format":"wav"}`,
		`{"model":"x","input":"hi","voice":"v","stream":null}`,
		`{"model":"x","input":"hi","voice":"v","stream":"false"}`,
		`{"model":"x","input":"hi","voice":"v","response_format":null}`,
		`{"model":"x","Model":"x","input":"hi","voice":"v"}`,
		`{"model":"x","input":"hi","input":"hi","voice":"v"}`,
		`{"model":"x","input":"hi","voice":"v","vo\u0069ce":"other"}`,
	} {
		_, err := ParseOpenAISpeechRequest([]byte(raw))
		require.Error(t, err, raw)
	}
}

func speechFixtureAccount() *Account {
	return &Account{
		ID: 819, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive,
		Schedulable: true, Concurrency: 2,
		Credentials: map[string]any{
			"base_url":            "https://fixture.invalid",
			"api_key":             "fixture-bearer",
			"openai_capabilities": []string{"audio_speech"},
		},
	}
}

func speechFixtureService(upstream HTTPUpstream) *OpenAIGatewayService {
	return &OpenAIGatewayService{
		cfg:          &config.Config{RunMode: config.RunModeStandard},
		httpUpstream: upstream,
	}
}

func speechFixtureResponse(status int, mime string, data []byte) *http.Response {
	return &http.Response{
		StatusCode:    status,
		Header:        http.Header{"Content-Type": []string{mime}},
		Body:          io.NopCloser(bytes.NewReader(data)),
		ContentLength: int64(len(data)),
	}
}

func speechFixtureContext() (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/speech", nil)
	c.Request.Header.Set("Authorization", "Bearer client-key-not-upstream")
	return c, w
}

func requireSpeechFailure(t *testing.T, response *OpenAISpeechResponse, err error, wantStatus int, retryable bool) *OpenAISpeechForwardError {
	t.Helper()
	require.Nil(t, response)
	var failure *OpenAISpeechForwardError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, wantStatus, failure.StatusCode)
	require.Equal(t, retryable, failure.Retryable)
	return failure
}

func TestForwardOpenAISpeechSendsOnlyMappedJSONToOriginalTransport(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, base := range []struct{ base, path string }{
		{"https://fixture.invalid", "/v1/audio/speech"},
		{"https://fixture.invalid/prefix", "/prefix/v1/audio/speech"},
		{"https://fixture.invalid/prefix/v1/", "/prefix/v1/audio/speech"},
	} {
		t.Run(base.path+"_"+base.base, func(t *testing.T) {
			account := speechFixtureAccount()
			account.Credentials["base_url"] = base.base
			account.Credentials["model_mapping"] = map[string]any{"fixture-channel": "gemini-compatible-speaker"}
			account.Credentials[credKeyHeaderOverrideEnabled] = true
			account.Credentials[credKeyHeaderOverrides] = map[string]any{"x-fixture-setting": "forward-me", "idempotency-key": "must-not-replay"}
			account.Extra = map[string]any{AccountExtraUpstreamRequestIDHeader: "x-provider-request-id", "openai_passthrough": true}
			proxy := &Proxy{ID: 9, Protocol: "http", Host: "127.0.0.1", Port: 9999}
			account.ProxyID, account.Proxy = &proxy.ID, proxy
			data := []byte{'I', 'D', '3', 0, 1, 2, 3, 4}
			resp := speechFixtureResponse(http.StatusOK, "audio/mpeg", data)
			resp.Header.Set("X-Request-Id", "upstream-duplicate-id")
			resp.Header.Set("X-Provider-Request-Id", "provider-id")
			resp.Header.Set("Set-Cookie", "provider-private-cookie")
			resp.Header.Set("Authorization", "provider-private-header")
			upstream := &httpUpstreamRecorder{resp: resp}
			svc := speechFixtureService(upstream)
			c, w := speechFixtureContext()
			body := []byte(`{"input":"  sample\ntext ","voice":"fixture","model":"fixture-channel","provider_options":{"beta":true},"speed":1.1}`)
			out, err := svc.ForwardOpenAISpeech(c.Request.Context(), c, account, body, "mp3")
			require.NoError(t, err)
			defer out.Release()
			require.Equal(t, data, out.Audio)
			require.Equal(t, "audio/mpeg", out.ContentType)
			require.Equal(t, "gemini-compatible-speaker", out.Result.UpstreamModel)
			require.Equal(t, "fixture-channel", out.Result.Model)
			require.True(t, strings.HasPrefix(out.Result.RequestID, "openai_speech:"))
			require.LessOrEqual(t, len(out.Result.RequestID), 64)
			require.Nil(t, out.Result.AudioUsage, "speech fixed quote must not invoke Grok character billing")
			require.Equal(t, "provider-id", out.Result.UpstreamHeaders.Get("X-Provider-Request-Id"))
			require.Equal(t, "upstream-duplicate-id", out.Result.UpstreamHeaders.Get("X-Request-Id"))
			require.Empty(t, out.Result.UpstreamHeaders.Get("Set-Cookie"))
			require.Empty(t, out.Result.UpstreamHeaders.Get("Authorization"))
			require.Empty(t, w.Body.Bytes(), "service returns buffered audio only; handler schedules the usage before sending")
			require.Len(t, upstream.requests, 1)
			require.Equal(t, http.MethodPost, upstream.lastReq.Method)
			require.Equal(t, base.path, upstream.lastReq.URL.Path)
			require.Equal(t, "Bearer fixture-bearer", upstream.lastReq.Header.Get("Authorization"))
			require.Equal(t, "forward-me", getHeaderRaw(upstream.lastReq.Header, "x-fixture-setting"))
			require.Equal(t, "application/json", upstream.lastReq.Header.Get("Content-Type"))
			require.Equal(t, "identity", upstream.lastReq.Header.Get("Accept-Encoding"))
			require.Empty(t, upstream.lastReq.Header.Get("Idempotency-Key"))
			require.Nil(t, upstream.lastReq.GetBody, "no transparent replay")
			require.True(t, HTTPUpstreamRedirectsDisabled(upstream.lastReq.Context()))
			require.True(t, HTTPUpstreamRawResponse(upstream.lastReq.Context()))
			require.Equal(t, proxy.URL(), upstream.lastProxyURL)
			require.Equal(t, strings.Replace(string(body), "fixture-channel", "gemini-compatible-speaker", 1), string(upstream.lastBody))
		})
	}
}

func speechFixtureOpus() []byte {
	page := make([]byte, 28)
	copy(page, "OggS")
	page[5] = 2 // beginning-of-stream
	page[26], page[27] = 1, 19
	return append(page, append([]byte("OpusHead"), make([]byte, 11)...)...)
}

func TestForwardOpenAISpeechUsesActualAudioFormat(t *testing.T) {
	for _, tc := range []struct {
		name, format, mime string
		data               []byte
		valid              bool
	}{
		{"mp3_id3", "mp3", "audio/mpeg", []byte{'I', 'D', '3', 0, 0}, true},
		{"mp3_sync", "mp3", "audio/mp3", []byte{0xff, 0xfb, 0x80, 0}, true},
		{"wav", "wav", "audio/x-wav", []byte{'R', 'I', 'F', 'F', 8, 0, 0, 0, 'W', 'A', 'V', 'E'}, true},
		{"opus", "opus", "audio/ogg; codecs=opus", speechFixtureOpus(), true},
		{"aac", "aac", "audio/aac", []byte{0xff, 0xf1, 0x50, 0x80, 0, 0, 0}, true},
		{"flac", "flac", "audio/flac", []byte("fLaC_fixture"), true},
		{"pcm", "pcm", "application/octet-stream", []byte{0, 128, 0, 64}, true},
		{"pcm_explicit", "pcm", "audio/pcm", []byte{0, 1, 2, 3}, true},
		{"pcm_coincidental_id3", "pcm", "audio/pcm", []byte{'I', 'D', '3', 0, 0, 0}, true},
		{"pcm_generic_coincidental_id3", "pcm", "application/octet-stream", []byte{'I', 'D', '3', 0, 0, 0}, true},
		{"json", "mp3", "application/json", []byte(`{"error":"fixture-only"}`), false},
		{"json_bad_mime", "mp3", "audio/mpeg", []byte(`{"cached":"fixture-only"}`), false},
		{"wav_declared_mp3", "mp3", "audio/mpeg", []byte{'R', 'I', 'F', 'F', 8, 0, 0, 0, 'W', 'A', 'V', 'E'}, true},
		{"mp3_wrong_mime", "mp3", "application/octet-stream", []byte("ID3fixture"), true},
		{"mp3_wrong_signature", "mp3", "audio/mpeg", []byte{0xff, 0xf1, 0x50, 0x80}, false},
		{"ogg_not_opus", "opus", "audio/ogg", []byte("OggSfixture"), false},
		{"odd_pcm", "pcm", "audio/pcm", []byte{0, 1, 2}, false},
		{"json_pcm", "pcm", "application/octet-stream", []byte(`{"message":"no"}`), false},
		{"html_pcm", "pcm", "application/octet-stream", []byte("<html>error</html>"), false},
		{"empty", "mp3", "audio/mpeg", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := &httpUpstreamRecorder{resp: speechFixtureResponse(http.StatusOK, tc.mime, tc.data)}
			svc := speechFixtureService(upstream)
			c, _ := speechFixtureContext()
			body := []byte(fmt.Sprintf(`{"model":"fixture","input":"test","voice":"v","response_format":%q}`, tc.format))
			out, err := svc.ForwardOpenAISpeech(c.Request.Context(), c, speechFixtureAccount(), body, tc.format)
			if tc.valid {
				require.NoError(t, err)
				require.Equal(t, tc.data, out.Audio)
				if tc.name == "pcm_coincidental_id3" || tc.name == "pcm_generic_coincidental_id3" {
					require.Equal(t, "audio/pcm", out.ContentType)
				}
				if tc.name == "wav_declared_mp3" {
					require.Equal(t, "audio/wav", out.ContentType)
				}
				out.Release()
			} else {
				requireSpeechFailure(t, out, err, http.StatusBadGateway, false)
			}
			require.Len(t, upstream.requests, 1)
		})
	}
}

func TestForwardOpenAISpeechOnlyExplicitRejectionsAllowFailover(t *testing.T) {
	body := []byte(`{"model":"fixture","input":"prompt-sensitive-fixture","voice":"v"}`)
	for _, tc := range []struct {
		status, wantStatus int
		mime, body         string
		retry              bool
	}{
		{401, 502, "application/json", `{"error":{"message":"private-upstream-text","type":"auth_error"}}`, true},
		{402, 402, "application/json", `{"detail":"private-upstream-text"}`, true},
		{403, 502, "application/json", `{"error":{"message":"private-upstream-text"}}`, true},
		{405, 405, "application/json", `{"message":"private-upstream-text"}`, true},
		{429, 429, "application/json", `{"error":{"message":"private-upstream-text"}}`, true},
		{404, 404, "application/json", `{"error":{"message":"private-upstream-text"}}`, false},
		{500, 500, "application/json", `{"error":{"message":"private-upstream-text"}}`, false},
		{503, 503, "application/json", `{"error":{"message":"private-upstream-text"}}`, false},
		{302, 502, "text/html", "<html>private-upstream-text</html>", false},
		{429, 429, "text/plain", "private-upstream-text", false},
		{429, 429, "application/json", `{"error":{"message":"private-upstream-text"},"audio":"some-generated-data"}`, false},
		{429, 429, "application/json", `{"error":{"message":"private-upstream-text","usage":{"output":2}}}`, false},
		{429, 429, "application/json", `{"error":{"message":"private-upstream-text"},"status":"completed"}`, false},
		{429, 429, "application/json", `{"error":{"message":"private-upstream-text","code":"cyber_policy"}}`, false},
		{429, 429, "application/json", `{"error":{"message":"maximum context length exceeded"}}`, false},
		{429, 429, "application/json", `{"error":{"message":"private-upstream-text"}} garbage`, false},
		{429, 429, "application/json", `{"error":{"message":"private-upstream-text","message":"duplicate"}}`, false},
	} {
		t.Run(fmt.Sprintf("%d_%s", tc.status, tc.body), func(t *testing.T) {
			resp := speechFixtureResponse(tc.status, tc.mime, []byte(tc.body))
			resp.Header.Set("Retry-After", "15")
			upstream := &httpUpstreamRecorder{resp: resp}
			svc := speechFixtureService(upstream)
			// Any accidental call to the global health policy would use a
			// real RateLimitService against this incomplete test repo.
			repo := &errorPolicyRepoStub{}
			svc.accountRepo = repo
			svc.rateLimitService = NewRateLimitService(repo, nil, svc.cfg, nil, nil)
			c, w := speechFixtureContext()
			out, err := svc.ForwardOpenAISpeech(c.Request.Context(), c, speechFixtureAccount(), body, "mp3")
			failure := requireSpeechFailure(t, out, err, tc.wantStatus, tc.retry)
			require.Equal(t, "15", failure.RetryAfter)
			require.NotContains(t, failure.Error(), "private-upstream-text")
			require.NotContains(t, failure.Error(), "prompt-sensitive-fixture")
			events := upstreamErrorEventsFromContext(t, c)
			require.Len(t, events, 1)
			require.Equal(t, tc.status, events[0].UpstreamStatusCode)
			require.Empty(t, events[0].UpstreamResponseBody)
			require.Empty(t, events[0].Detail)
			require.NotContains(t, events[0].Message, "private-upstream-text")
			require.Empty(t, w.Body.Bytes())
			require.Zero(t, repo.tempCalls)
			require.Zero(t, repo.setErrCalls)
			require.Empty(t, repo.modelRateLimitCalls)
			require.Len(t, upstream.requests, 1)
		})
	}
}

type speechReadFailure struct{}

func (speechReadFailure) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

type speechWaitTransport struct {
	HTTPUpstream
	calls int
}

func (t *speechWaitTransport) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	t.calls++
	<-req.Context().Done()
	return nil, req.Context().Err()
}

func TestForwardOpenAISpeechIncompleteOrUnknownResultNeverRetries(t *testing.T) {
	body := []byte(`{"model":"fixture","input":"hi","voice":"v"}`)
	for _, test := range []struct {
		name         string
		resp         *http.Response
		transportErr error
	}{
		{"transport_failed", nil, errors.New("fake-secret-in-error")},
		{"incomplete_audio", &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"audio/mpeg"}}, Body: io.NopCloser(io.MultiReader(strings.NewReader("ID3"), speechReadFailure{})), ContentLength: -1}, nil},
		{"incomplete_rejection", &http.Response{StatusCode: 429, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(io.MultiReader(strings.NewReader(`{"error":{"message":"complete?"}}`), speechReadFailure{})), ContentLength: -1}, nil},
		{"content_length_mismatch", &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"audio/mpeg"}}, Body: io.NopCloser(strings.NewReader("ID3")), ContentLength: 10}, nil},
		{"partial_content", speechFixtureResponse(206, "audio/mpeg", []byte("ID3partial")), nil},
		{"encoded", &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"audio/mpeg"}, "Content-Encoding": []string{"gzip"}}, Body: io.NopCloser(strings.NewReader("ID3")), ContentLength: 3}, nil},
		{"oversized_rejection", speechFixtureResponse(429, "application/json", []byte(`{"error":{"message":"`+strings.Repeat("x", int(openAIUpstreamErrorBodyReadLimit))+`"}}`)), nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			upstream := &httpUpstreamRecorder{resp: test.resp, err: test.transportErr}
			svc := speechFixtureService(upstream)
			c, _ := speechFixtureContext()
			out, err := svc.ForwardOpenAISpeech(c.Request.Context(), c, speechFixtureAccount(), body, "mp3")
			failure := requireSpeechFailure(t, out, err, http.StatusBadGateway, false)
			require.NotContains(t, failure.Error(), "fake-secret-in-error")
			require.Len(t, upstream.requests, 1)
		})
	}
	t.Run("deadline", func(t *testing.T) {
		upstream := &speechWaitTransport{}
		svc := speechFixtureService(upstream)
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		c, _ := speechFixtureContext()
		out, err := svc.ForwardOpenAISpeech(ctx, c, speechFixtureAccount(), body, "mp3")
		requireSpeechFailure(t, out, err, http.StatusGatewayTimeout, false)
		require.Equal(t, 1, upstream.calls)
	})
	t.Run("pre_send_ineligible", func(t *testing.T) {
		upstream := &httpUpstreamRecorder{}
		account := speechFixtureAccount()
		delete(account.Credentials, "openai_capabilities")
		c, _ := speechFixtureContext()
		out, err := speechFixtureService(upstream).ForwardOpenAISpeech(c.Request.Context(), c, account, body, "mp3")
		requireSpeechFailure(t, out, err, http.StatusServiceUnavailable, true)
		require.Empty(t, upstream.requests)
	})
}

func TestForwardOpenAISpeechResponseBudgetOwnershipAndSizeCap(t *testing.T) {
	body := []byte(`{"model":"fixture","input":"hi","voice":"v"}`)
	// An audio response owns its shared reservation until the downstream
	// write concludes, and failure paths return every response allocation.
	t.Run("retained_audio", func(t *testing.T) {
		data := append([]byte("ID3"), make([]byte, 1021)...)
		upstream := &httpUpstreamRecorder{resp: speechFixtureResponse(200, "audio/mpeg", data)}
		svc := speechFixtureService(upstream)
		ctx, release := httputil.WithRequestBodyMemoryBudget(context.Background(), httputil.NewBodyMemoryBudget(8192))
		defer release()
		require.NoError(t, httputil.ReserveRequestBodyMemory(ctx, int64(len(body))))
		c, _ := speechFixtureContext()
		out, err := svc.ForwardOpenAISpeech(ctx, c, speechFixtureAccount(), body, "mp3")
		require.NoError(t, err)
		probe, releaseProbe := httputil.WithRequestBodyMemoryScope(ctx)
		defer releaseProbe()
		require.NoError(t, httputil.ReserveRequestBodyMemory(probe, 8192-int64(len(body))-int64(len(data))))
		require.ErrorIs(t, httputil.ReserveRequestBodyMemory(probe, 1), httputil.ErrRequestBodyMemoryBudget)
		out.Release()
		out.Release()
		require.NoError(t, httputil.ReserveRequestBodyMemory(probe, int64(len(data))))
	})
	t.Run("budget_exhaustion", func(t *testing.T) {
		data := append([]byte("ID3"), make([]byte, 1021)...)
		upstream := &httpUpstreamRecorder{resp: speechFixtureResponse(200, "audio/mpeg", data)}
		ctx, release := httputil.WithRequestBodyMemoryBudget(context.Background(), httputil.NewBodyMemoryBudget(800))
		defer release()
		require.NoError(t, httputil.ReserveRequestBodyMemory(ctx, int64(len(body))))
		c, _ := speechFixtureContext()
		out, err := speechFixtureService(upstream).ForwardOpenAISpeech(ctx, c, speechFixtureAccount(), body, "mp3")
		requireSpeechFailure(t, out, err, http.StatusServiceUnavailable, false)
		require.NoError(t, httputil.ReserveRequestBodyMemory(ctx, 800-int64(len(body))))
	})
	for _, tc := range []struct {
		name                 string
		configured, declared int64
		data                 string
	}{
		{"configured_smaller", 4, -1, "ID3oversize"},
		{"hard_16MiB", 32 << 20, (16 << 20) + 1, "ID3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := speechFixtureResponse(200, "audio/mpeg", []byte(tc.data))
			resp.ContentLength = tc.declared
			upstream := &httpUpstreamRecorder{resp: resp}
			svc := speechFixtureService(upstream)
			svc.cfg.Gateway.UpstreamResponseReadMaxBytes = tc.configured
			ctx, release := httputil.WithRequestBodyMemoryBudget(context.Background(), httputil.NewBodyMemoryBudget(4096))
			defer release()
			c, _ := speechFixtureContext()
			out, err := svc.ForwardOpenAISpeech(ctx, c, speechFixtureAccount(), body, "mp3")
			requireSpeechFailure(t, out, err, http.StatusBadGateway, false)
			require.NoError(t, httputil.ReserveRequestBodyMemory(ctx, 4096))
		})
	}
}
