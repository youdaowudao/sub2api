package repository

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type groupProbeRoundTripper func(*http.Request) (*http.Response, error)

func (rt groupProbeRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return rt(req) }

func TestGroupProbeSharedHTTPDispatchObservesActualModelAndRejectsMedia(t *testing.T) {
	trace := service.NewGroupProbeTrace(&service.Group{ID: 1}, "test-session", nil)
	trace.BeginForward(&service.Account{ID: 2, Platform: service.PlatformOpenAI})
	ctx := service.WithGroupProbeTrace(context.Background(), trace)
	calls := 0
	transport := &grokAccessDeniedFallbackTransport{base: groupProbeRoundTripper(func(req *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: http.StatusOK}, nil
	})}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/v1/responses", bytes.NewBufferString(`{"model":"gpt-5.1","input":"hi"}`))
	require.NoError(t, err)
	_, err = transport.RoundTrip(req)
	require.NoError(t, err)
	trace.CompleteForward(2, "gpt-5.1", nil)
	trace.ConfirmTerminal(true, "")
	rows, complete := trace.Snapshot()
	require.True(t, complete)
	require.Len(t, rows, 1)
	require.Equal(t, "gpt-5.1", rows[0].UpstreamModel)
	require.Equal(t, "success", rows[0].Status)
	trace.BeginForward(&service.Account{ID: 2, Platform: service.PlatformOpenAI})
	req, err = http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/v1/responses", bytes.NewBufferString(`{"model":"gpt-image-1","input":"hi"}`))
	require.NoError(t, err)
	_, err = transport.RoundTrip(req)
	require.ErrorIs(t, err, service.ErrGroupProbeLocalGuard)
	require.Equal(t, 1, calls)
	rows, _ = trace.Snapshot()
	require.Len(t, rows, 1, "blocked before physical dispatch")
}

func TestGroupProbeGrokNativeFallbackObservesBothRoundTrips(t *testing.T) {
	trace := service.NewGroupProbeTrace(&service.Group{ID: 1}, "test-session", nil)
	trace.BeginForward(&service.Account{ID: 2, Platform: service.PlatformOpenAI})
	ctx := service.WithGroupProbeTrace(context.Background(), trace)
	var hosts []string
	transport := &grokAccessDeniedFallbackTransport{base: groupProbeRoundTripper(func(req *http.Request) (*http.Response, error) {
		hosts = append(hosts, req.URL.Hostname())
		if len(hosts) == 1 {
			return &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(strings.NewReader("Access denied"))}, nil
		}
		require.Empty(t, req.Header.Get("X-XAI-Token-Auth"))
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ok"))}, nil
	})}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+grokCLIProxyHost+"/v1/responses", bytes.NewBufferString(`{"model":"grok-4","input":"hi"}`))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer synthetic-test")
	req.Header.Set("X-XAI-Token-Auth", "xai-grok-cli")
	resp, err := transport.RoundTrip(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	_ = resp.Body.Close()
	require.Equal(t, []string{grokCLIProxyHost, grokOfficialAPIHost}, hosts)
	trace.CompleteForward(2, "grok-4", nil)
	trace.ConfirmTerminal(true, "")
	rows, complete := trace.Snapshot()
	require.True(t, complete)
	require.Len(t, rows, 2)
	require.Equal(t, "failed", rows[0].Status)
	require.Equal(t, "Grok CLI compatibility endpoint denied access", rows[0].Error)
	require.Equal(t, "transport_retry", rows[1].Action)
	require.Equal(t, "success", rows[1].Status)
}

func TestGroupProbeSharedHTTPPreDispatchFailuresAreLocalOnly(t *testing.T) {
	for _, tls := range []bool{false, true} {
		for _, preflight := range []string{"host", "client"} {
			name := preflight
			if tls {
				name += "/tls"
			}
			t.Run(name, func(t *testing.T) {
				upstream := NewHTTPUpstream(nil)
				trace := service.NewGroupProbeTrace(&service.Group{ID: 1}, "admin-test", nil)
				trace.BeginForward(&service.Account{ID: 2, Platform: service.PlatformOpenAI})
				ctx := context.Background()
				target, proxy := "https://example.invalid/v1/responses", "invalid-scheme://example.invalid"
				if preflight == "host" {
					ctx = service.WithHTTPUpstreamPublicHostsOnly(ctx)
					target, proxy = "https://127.0.0.1/v1/responses", ""
				}
				run := func(ctx context.Context) error {
					req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewBufferString(`{"model":"gpt-5.1","input":"hi"}`))
					require.NoError(t, err)
					var resp *http.Response
					if tls {
						resp, err = upstream.DoWithTLS(req, proxy, 2, 1, &tlsfingerprint.Profile{Name: "test"})
					} else {
						resp, err = upstream.Do(req, proxy, 2, 1)
					}
					require.Nil(t, resp)
					return err
				}
				customerErr := run(ctx)
				require.Error(t, customerErr)
				require.False(t, service.IsGroupProbeLocalGuard(customerErr), "customer failure remains on original path")
				probeErr := run(service.WithGroupProbeTrace(ctx, trace))
				require.ErrorIs(t, probeErr, service.ErrGroupProbeLocalGuard)
				require.Contains(t, trace.BlockedReason(), "request not sent")
				rows, _ := trace.Snapshot()
				require.Empty(t, rows, "no physical request was attempted")
			})
		}
	}
}

func TestGroupProbeGrokFailedFallbackKeepsBothPhysicalReasons(t *testing.T) {
	trace := service.NewGroupProbeTrace(&service.Group{ID: 1}, "test-session", nil)
	trace.BeginForward(&service.Account{ID: 2, Platform: service.PlatformOpenAI})
	ctx := service.WithGroupProbeTrace(context.Background(), trace)
	var calls int
	transport := &grokAccessDeniedFallbackTransport{base: groupProbeRoundTripper(func(req *http.Request) (*http.Response, error) {
		calls++
		body := "Access denied"
		if calls == 2 {
			body = "Different official API denial"
		}
		if calls > 2 {
			return &http.Response{StatusCode: http.StatusTooManyRequests, Body: io.NopCloser(strings.NewReader("busy"))}, nil
		}
		return &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+grokCLIProxyHost+"/v1/responses", bytes.NewBufferString(`{"model":"grok-4","input":"hi"}`))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer synthetic-test")
	req.Header.Set("X-XAI-Token-Auth", "xai-grok-cli")
	resp, err := transport.RoundTrip(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusForbidden, resp.StatusCode)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, "Access denied", string(body), "existing transport response selection stays unchanged")
	require.Equal(t, 2, calls)
	rows, complete := trace.Snapshot()
	require.True(t, complete)
	require.Len(t, rows, 2)
	require.Equal(t, "Grok CLI compatibility endpoint denied access", rows[0].Error)
	require.Equal(t, "transport_retry", rows[1].Action)
	require.Equal(t, "Grok official API fallback did not return a successful HTTP status", rows[1].Error)
	require.Equal(t, http.StatusForbidden, rows[1].HTTPStatus)

	// The ordinary parser sees only the first bare-text response and may
	// generate a generic Ops message. Neither actual cause may be erased.
	trace.RecordOpsError(service.OpsUpstreamErrorEvent{AccountID: 2, UpstreamStatusCode: http.StatusForbidden, Message: "Upstream error"})
	rows, _ = trace.Snapshot()
	require.Equal(t, "Grok CLI compatibility endpoint denied access", rows[0].Error)
	require.Equal(t, "Grok official API fallback did not return a successful HTTP status", rows[1].Error)

	// A subsequent real dispatch must still accept its own Ops detail.
	req, err = http.NewRequestWithContext(ctx, http.MethodPost, "https://"+grokOfficialAPIHost+"/v1/responses", bytes.NewBufferString(`{"model":"grok-4","input":"hi"}`))
	require.NoError(t, err)
	resp, err = transport.RoundTrip(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	trace.RecordOpsError(service.OpsUpstreamErrorEvent{AccountID: 2, UpstreamStatusCode: http.StatusTooManyRequests, Message: "New request busy"})
	rows, _ = trace.Snapshot()
	require.Len(t, rows, 3)
	require.Equal(t, "Grok CLI compatibility endpoint denied access", rows[0].Error)
	require.Equal(t, "Grok official API fallback did not return a successful HTTP status", rows[1].Error)
	require.Equal(t, "New request busy", rows[2].Error)
}
