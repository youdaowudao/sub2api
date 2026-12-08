//go:build unit && !red_old

package repository

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

func compressionTestBody() []byte {
	return []byte(`{"model":"gpt-5.1","input":"` + strings.Repeat("repeat this text ", 4096) + `"}`)
}

func compressionRequest(t *testing.T, ctx context.Context, encoding string, body []byte) (*http.Request, *httpUpstreamService) {
	t.Helper()
	target := "https://compress.example/v1/responses"
	if encoding == "zstd" {
		target = "https://chatgpt.com/backend-api/codex/responses"
		ctx = service.WithCodexRequestCompression(ctx, true)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	svc := &httpUpstreamService{cfg: &config.Config{Gateway: config.GatewayConfig{UpstreamGzipRequestHosts: []string{"compress.example", "chatgpt.com"}}}}
	return req, svc
}

func decodeCompression(t *testing.T, encoding string, data []byte) []byte {
	t.Helper()
	if encoding == "zstd" {
		decoder, err := zstd.NewReader(nil)
		require.NoError(t, err)
		defer decoder.Close()
		result, err := decoder.DecodeAll(data, nil)
		require.NoError(t, err)
		return result
	}
	reader, err := gzip.NewReader(bytes.NewReader(data))
	require.NoError(t, err)
	defer func() { require.NoError(t, reader.Close()) }()
	result, err := io.ReadAll(reader)
	require.NoError(t, err)
	return result
}

func TestUpstreamCompressionTransportOwnsReplayAndDelayedClose(t *testing.T) {
	for _, encoding := range []string{"gzip", "zstd"} {
		for _, ws := range []bool{false, true} {
			name := encoding
			if ws {
				name += "/ws"
			}
			t.Run(name, func(t *testing.T) {
				budget := pkghttputil.NewBodyMemoryBudget(4 << 20)
				ctx, releaseRoot := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
				defer releaseRoot()
				if ws {
					var releaseWS func()
					var err error
					ctx, releaseWS, err = pkghttputil.BeginWSRequestBodyMemory(ctx, 64)
					require.NoError(t, err)
					defer releaseWS()
					_, owner, err := pkghttputil.ReadWSBody(ctx, strings.NewReader("x"), 64)
					require.NoError(t, err)
					owner.Drop()
				}
				body := compressionTestBody()
				req, svc := compressionRequest(t, ctx, encoding, body)
				var delayed []io.ReadCloser
				base := roundTripFunc(func(wire *http.Request) (*http.Response, error) {
					require.Equal(t, encoding, wire.Header.Get("Content-Encoding"))
					first, err := io.ReadAll(wire.Body)
					require.NoError(t, err)
					require.Equal(t, body, decodeCompression(t, encoding, first))
					charged := budget.Snapshot().Used
					replay, err := wire.GetBody()
					require.NoError(t, err)
					require.Equal(t, charged, budget.Snapshot().Used, "replay borrows the same compressed allocation")
					second, err := io.ReadAll(replay)
					require.NoError(t, err)
					require.Equal(t, first, second)
					delayed = []io.ReadCloser{wire.Body, replay}
					return &http.Response{StatusCode: 200, Body: http.NoBody, Request: wire}, nil
				})
				transport := &upstreamRequestCompressionTransport{base: base, upstream: svc}
				resp, err := transport.RoundTrip(req)
				require.NoError(t, err)
				require.Empty(t, req.Header.Get("Content-Encoding"))
				replayed, err := req.GetBody()
				require.NoError(t, err)
				raw, err := io.ReadAll(replayed)
				require.NoError(t, err)
				require.NoError(t, replayed.Close())
				require.Equal(t, body, raw)
				require.Positive(t, budget.Snapshot().Used)
				if ws {
					require.Equal(t, budget.Snapshot().Used, budget.Snapshot().WSUsed)
				}
				_, err = resp.Request.GetBody()
				require.Error(t, err, "factory must stop issuing readers after RoundTrip")
				require.NoError(t, delayed[0].Close())
				require.Positive(t, budget.Snapshot().Used)
				require.NoError(t, delayed[1].Close())
				require.Zero(t, budget.Snapshot().Used)
				require.Zero(t, budget.Snapshot().WSUsed)
			})
		}
	}
}

func TestUpstreamCompressionBorrowsAlreadyBudgetedBody(t *testing.T) {
	for _, encoding := range []string{"gzip", "zstd"} {
		t.Run(encoding, func(t *testing.T) {
			body := compressionTestBody()
			budget := pkghttputil.NewBodyMemoryBudget(int64(2*len(body) + 1024))
			ctx, release := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
			defer release()
			require.NoError(t, pkghttputil.ReserveRequestBodyMemory(ctx, int64(len(body))))
			req, svc := compressionRequest(t, ctx, encoding, body)
			pkghttputil.SetReplayableRequestBody(req, body)
			out, finish := svc.compressUpstreamRequest(req)
			require.NotSame(t, req, out, "an unnecessary raw copy would exhaust this budget")
			require.Equal(t, encoding, out.Header.Get("Content-Encoding"))
			require.NoError(t, out.Body.Close())
			finish()
			require.Equal(t, int64(len(body)), budget.Snapshot().Used, "only the original owner remains")
		})
	}
}

func TestUpstreamCompressionSkipBoundaries(t *testing.T) {
	for _, encoding := range []string{"gzip", "zstd"} {
		for _, scenario := range []string{"disabled", "encoded", "signed", "no_replay", "unknown_budget", "stale_length", "cancelled", "budget_full", "wrong_url"} {
			t.Run(encoding+"/"+scenario, func(t *testing.T) {
				budget := pkghttputil.NewBodyMemoryBudget(1024)
				ctx := context.Background()
				if scenario == "unknown_budget" || scenario == "budget_full" {
					var release func()
					ctx, release = pkghttputil.WithRequestBodyMemoryBudget(ctx, budget)
					defer release()
				}
				if scenario == "cancelled" {
					var cancel context.CancelFunc
					ctx, cancel = context.WithCancel(ctx)
					cancel()
				}
				body := compressionTestBody()
				req, svc := compressionRequest(t, ctx, encoding, body)
				switch scenario {
				case "disabled":
					req = req.WithContext(service.WithCodexRequestCompression(req.Context(), false))
					svc.cfg.Gateway.UpstreamGzipRequestHosts = nil
				case "encoded":
					req.Header.Set("Content-Encoding", "br")
				case "signed":
					req.Header.Set("Digest", "synthetic")
				case "no_replay":
					req.GetBody = nil
				case "unknown_budget":
					req.ContentLength = -1
				case "stale_length":
					req.ContentLength--
				case "wrong_url":
					req.URL.Path += "/compact"
					svc.cfg.Gateway.UpstreamGzipRequestHosts = nil
				}
				out, finish := svc.compressUpstreamRequest(req)
				defer finish()
				require.Same(t, req, out)
				raw, err := io.ReadAll(out.Body)
				require.NoError(t, err)
				require.NoError(t, out.Body.Close())
				require.Equal(t, body, raw)
				require.Zero(t, budget.Snapshot().Used)
			})
		}
	}
}

func TestUpstreamGzipThresholdAndBusySlot(t *testing.T) {
	body := make([]byte, 64<<10)
	_, err := rand.Read(body)
	require.NoError(t, err)
	req, svc := compressionRequest(t, context.Background(), "gzip", body)
	out, finish := svc.compressUpstreamRequest(req)
	finish()
	require.Same(t, req, out)
	require.NoError(t, out.Body.Close())
	for range upstreamGzipConcurrency {
		upstreamGzipSlots <- struct{}{}
	}
	defer func() {
		for range upstreamGzipConcurrency {
			<-upstreamGzipSlots
		}
	}()
	req, svc = compressionRequest(t, context.Background(), "gzip", compressionTestBody())
	out, finish = svc.compressUpstreamRequest(req)
	finish()
	require.Same(t, req, out, "a busy compressor never queues the request")
	require.NoError(t, req.Body.Close())
}

func TestUpstreamGzipHostAndJSONEligibility(t *testing.T) {
	for _, tc := range []struct {
		host string
		want bool
	}{
		{"opencode.ai", true}, {"OpenCode.AI", true}, {"api.example.com", true}, {"example.com", false}, {"badexample.com", false},
	} {
		require.Equal(t, tc.want, upstreamGzipHostAllowed(tc.host, []string{"opencode.ai", "*.example.com"}), tc.host)
	}
	for _, media := range []string{"text/plain", "application/octet-stream"} {
		req, svc := compressionRequest(t, context.Background(), "gzip", compressionTestBody())
		req.Header.Set("Content-Type", media)
		out, finish := svc.compressUpstreamRequest(req)
		finish()
		require.Same(t, req, out)
		require.NoError(t, req.Body.Close())
	}
	req, svc := compressionRequest(t, context.Background(), "gzip", []byte(`{"x":1}`))
	out, finish := svc.compressUpstreamRequest(req)
	finish()
	require.Same(t, req, out)
	require.NoError(t, req.Body.Close())
}

func TestHTTPUpstreamGzipRealWireRedirectAndProbe(t *testing.T) {
	body := compressionTestBody()
	var encodings []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		encoding := r.Header.Get("Content-Encoding")
		encodings = append(encodings, encoding)
		raw, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.NoError(t, r.Body.Close())
		if encoding != "" {
			raw = decodeCompression(t, encoding, raw)
		}
		require.Equal(t, body, raw)
		if r.URL.Path == "/v1/responses" {
			http.Redirect(w, r, "/v1/chat/completions", http.StatusTemporaryRedirect)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	host, _, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)
	svc := NewHTTPUpstream(&config.Config{Gateway: config.GatewayConfig{UpstreamGzipRequestHosts: []string{host}}})
	req, err := http.NewRequest(http.MethodPost, server.URL+"/v1/chat/completions", bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	trace := service.NewGroupProbeTrace(&service.Group{ID: 1}, "compress-probe", nil)
	trace.BeginForward(&service.Account{ID: 2, Platform: service.PlatformOpenAI})
	req = req.WithContext(service.WithGroupProbeTrace(context.Background(), trace))
	resp, err := svc.Do(req, "", 2, 1)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, []string{"gzip"}, encodings)
	trace.CompleteForward(2, "gpt-5.1", nil)
	trace.ConfirmTerminal(true, "")
	_, complete := trace.Snapshot()
	require.True(t, complete)

	// Redirects are transport behavior, not a successful direct probe. The
	// existing probe deliberately keeps a redirect classified as unconfirmed.
	redirect, err := http.NewRequest(http.MethodPost, server.URL+"/v1/responses", bytes.NewReader(body))
	require.NoError(t, err)
	redirect.Header.Set("Content-Type", "application/json")
	resp, err = svc.Do(redirect, "", 2, 1)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, []string{"gzip", "gzip", "gzip"}, encodings)
}

func TestUpstreamCompressionReleasesOnTransportError(t *testing.T) {
	budget := pkghttputil.NewBodyMemoryBudget(4 << 20)
	ctx, release := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
	defer release()
	req, svc := compressionRequest(t, ctx, "zstd", compressionTestBody())
	want := errors.New("synthetic transport failure")
	transport := &upstreamRequestCompressionTransport{upstream: svc, base: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		require.NoError(t, req.Body.Close())
		return nil, want
	})}
	_, err := transport.RoundTrip(req)
	require.ErrorIs(t, err, want)
	require.Zero(t, budget.Snapshot().Used)
}

func TestHTTPUpstreamZstdRealWireAndRedirectQualification(t *testing.T) {
	body := compressionTestBody()
	var encodings []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		encoding := r.Header.Get("Content-Encoding")
		encodings = append(encodings, encoding)
		data, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.NoError(t, r.Body.Close())
		if encoding != "" {
			data = decodeCompression(t, encoding, data)
		}
		require.Equal(t, body, data)
		if r.URL.Path == "/backend-api/codex/responses" {
			w.Header().Set("Location", "https://chatgpt.com/other")
			w.WriteHeader(http.StatusPermanentRedirect)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	base := &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, strings.TrimPrefix(server.URL, "http://"))
	}}
	defer base.CloseIdleConnections()
	// Keep the real transport and receiver, while routing the synthetic HTTPS
	// host to a local plaintext listener after compression qualification.
	toLocal := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		wire := req.Clone(req.Context())
		wire.URL.Scheme = "http"
		return base.RoundTrip(wire)
	})
	svc, ok := NewHTTPUpstream(nil).(*httpUpstreamService)
	require.True(t, ok)
	entry, err := svc.getOrCreateClient("", 1, 1)
	require.NoError(t, err)
	entry.client = &http.Client{Transport: toLocal}
	req, _ := compressionRequest(t, context.Background(), "zstd", body)
	resp, err := svc.Do(req, "", 1, 1)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, []string{"zstd", ""}, encodings, "redirect to non-Codex path must rebuild original JSON")
	requireNoUpstreamInFlight(t, svc)
}

func TestHTTPUpstreamCompressionSkipsBeforePreflight(t *testing.T) {
	for _, kind := range []string{"host", "client", "media"} {
		t.Run(kind, func(t *testing.T) {
			body := compressionTestBody()
			req, _ := compressionRequest(t, context.Background(), "zstd", body)
			reads := 0
			original := req.GetBody
			req.GetBody = func() (io.ReadCloser, error) { reads++; return original() }
			svc := NewHTTPUpstream(nil)
			proxy := ""
			switch kind {
			case "host":
				req.URL.Host = "127.0.0.1"
				req = req.WithContext(service.WithHTTPUpstreamPublicHostsOnly(req.Context()))
			case "client":
				proxy = "unsupported://proxy.invalid"
			case "media":
				trace := service.NewGroupProbeTrace(&service.Group{ID: 1}, "media", nil)
				trace.BeginForward(&service.Account{ID: 2, Platform: service.PlatformOpenAI})
				req, _ = compressionRequest(t, service.WithGroupProbeTrace(req.Context(), trace), "zstd", []byte(`{"model":"gpt-image-1","input":"hi"}`))
				original = req.GetBody
				req.GetBody = func() (io.ReadCloser, error) { reads++; return original() }
			}
			resp, err := svc.Do(req, proxy, 2, 1)
			require.Error(t, err)
			require.Nil(t, resp)
			if kind == "media" {
				require.Equal(t, 1, reads, "only original probe JSON inspection")
			} else {
				require.Zero(t, reads)
			}
		})
	}
}

type compressionProofAccountRepo struct {
	service.AccountRepository
	account *service.Account
}

func (r *compressionProofAccountRepo) GetByID(context.Context, int64) (*service.Account, error) {
	return r.account, nil
}

type compressionProofUpstream struct {
	service.HTTPUpstream
	t      *testing.T
	mutate string
	calls  int
	zstd   bool
}

func (u *compressionProofUpstream) DoWithTLS(req *http.Request, proxy string, id int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	// A large replayable, highly compressible final request is necessary to
	// prove that the strict proof context, not the size threshold, skips gzip.
	reader, err := req.GetBody()
	require.NoError(u.t, err)
	body, err := io.ReadAll(reader)
	require.NoError(u.t, err)
	require.NoError(u.t, reader.Close())
	body = append(body[:len(body)-1], []byte(`,"padding":"`+strings.Repeat("same ", 8000)+`"}`)...)
	pkghttputil.SetReplayableRequestBody(req, body)
	if u.zstd {
		req = req.WithContext(service.WithCodexRequestCompression(req.Context(), true))
	}
	if u.mutate == "model" {
		body = bytes.ReplaceAll(body, []byte(`"gpt-5.1"`), []byte(`"gpt-5.2"`))
		pkghttputil.SetReplayableRequestBody(req, body)
	}
	if u.mutate == "credential" {
		req.Header.Set("Authorization", "Bearer other-synthetic")
	}
	if u.mutate == "proxy" {
		proxy = "http://127.0.0.1:1"
	}
	resp, err := u.HTTPUpstream.Do(req, proxy, id, concurrency)
	if err == nil {
		u.calls++
	}
	return resp, err
}

func TestStrictWhitelistProofKeepsEligibleGzipRequestUncompressed(t *testing.T) {
	for _, mutate := range []string{"", "model", "credential", "proxy"} {
		t.Run(mutate, func(t *testing.T) {
			var received int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				received++
				require.Empty(t, r.Header.Get("Content-Encoding"))
				data, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				require.Greater(t, len(data), upstreamGzipMinBodyBytes)
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"proof\",\"status\":\"completed\"}}\n\ndata: [DONE]\n\n")
			}))
			defer server.Close()
			host, _, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
			require.NoError(t, err)
			cfg := &config.Config{}
			cfg.Security.URLAllowlist.AllowInsecureHTTP = true
			cfg.Gateway.UpstreamGzipRequestHosts = []string{host}
			account := &service.Account{ID: 9, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true,
				Credentials: map[string]any{"api_key": "synthetic", "base_url": server.URL, "model_mapping": map[string]any{"gpt-5.1": "gpt-5.1"}},
			}
			upstream := &compressionProofUpstream{HTTPUpstream: NewHTTPUpstream(cfg), t: t, mutate: mutate}
			svc := service.NewAccountTestService(&compressionProofAccountRepo{account: account}, nil, nil, nil, nil, upstream, cfg, nil)
			attempt := svc.RunWhitelistBackground(context.Background(), account.ID, "gpt-5.1", "", service.WhitelistConnectionProof(account))
			if mutate == "" {
				require.Equal(t, "success", attempt.Status, attempt.Error)
				require.Equal(t, 1, received)
				require.NotEmpty(t, attempt.WireProof)
			} else {
				require.Equal(t, "unknown", attempt.Status)
				require.Zero(t, received)
			}
		})
	}
}

func TestStrictWhitelistProofKeepsEligibleZstdRequestUncompressed(t *testing.T) {
	received := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received++
		require.Empty(t, r.Header.Get("Content-Encoding"))
		data, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.Greater(t, len(data), upstreamGzipMinBodyBytes)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"proof\",\"status\":\"completed\"}}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	base := &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, strings.TrimPrefix(server.URL, "http://"))
	}}
	defer base.CloseIdleConnections()
	underlying, ok := NewHTTPUpstream(&config.Config{Gateway: config.GatewayConfig{
		UpstreamGzipRequestHosts: []string{"chatgpt.com"},
	}}).(*httpUpstreamService)
	require.True(t, ok)
	entry, err := underlying.getClientEntry("", 9, 0, service.HTTPUpstreamProfileOpenAI, false, false)
	require.NoError(t, err)
	entry.client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		// Route a synthetic ChatGPT request to a real local receiver. Preserve
		// the logical request so response-side proof checks see its actual URL.
		wire := req.Clone(req.Context())
		wire.URL.Scheme = "http"
		resp, err := base.RoundTrip(wire)
		if resp != nil {
			resp.Request = req
		}
		return resp, err
	})}
	account := &service.Account{ID: 9, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
		Status: service.StatusActive, Schedulable: true, Credentials: map[string]any{
			"access_token": "synthetic", "model_mapping": map[string]any{"gpt-5.4": "gpt-5.4"},
		}}
	upstream := &compressionProofUpstream{HTTPUpstream: underlying, t: t, zstd: true}
	svc := service.NewAccountTestService(&compressionProofAccountRepo{account: account}, nil, nil, nil, nil, upstream, nil, nil)
	attempt := svc.RunWhitelistBackground(context.Background(), account.ID, "gpt-5.4", "", service.WhitelistConnectionProof(account))
	require.Equal(t, "success", attempt.Status, attempt.Error)
	require.Equal(t, 1, received)
	require.NotEmpty(t, attempt.WireProof)
}
