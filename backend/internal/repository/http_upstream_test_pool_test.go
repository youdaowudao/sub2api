//go:build !red_old

package repository

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAccountTestPoolSeparatesBudgetAccountAndFullTLSIdentity(t *testing.T) {
	u, ok := NewHTTPUpstream(nil).(*httpUpstreamService)
	require.True(t, ok)
	plain, err := u.getClientEntry("", 17, 3, service.HTTPUpstreamProfileDefault, false, true)
	require.NoError(t, err)
	settings := u.resolvePoolSettings(u.getIsolationMode(), 3)
	require.Same(t, plain, u.clients[buildCacheKey(u.getIsolationMode(), directProxyKey, 17, upstreamProtocolModeDefault)])
	require.Equal(t, buildPoolKey(settings, upstreamProtocolModeDefault), plain.poolKey, "unmarked production identity is unchanged")
	marked, err := u.getClientEntry("", 17, 3, service.HTTPUpstreamProfileDefault, false, true, 10)
	require.NoError(t, err)
	require.NotSame(t, plain, marked)
	transport, ok := marked.client.Transport.(*http.Transport)
	require.True(t, ok)
	require.Equal(t, 10, transport.MaxConnsPerHost)
	otherBudget, err := u.getClientEntry("", 17, 3, service.HTTPUpstreamProfileDefault, false, true, 2)
	require.NoError(t, err)
	require.NotSame(t, marked, otherBudget)
	otherAccount, err := u.getClientEntry("", 18, 3, service.HTTPUpstreamProfileDefault, false, true, 10)
	require.NoError(t, err)
	require.NotSame(t, marked, otherAccount)
	profile1 := &tlsfingerprint.Profile{Name: "same", CipherSuites: []uint16{0x1301}, ALPNProtocols: []string{"http/1.1"}}
	profile2 := &tlsfingerprint.Profile{Name: "same", CipherSuites: []uint16{0x1302}, ALPNProtocols: []string{"http/1.1"}}
	left, err := u.getClientEntryWithTLS("", 17, 3, profile1, service.HTTPUpstreamProfileDefault, false, true, 10)
	require.NoError(t, err)
	right, err := u.getClientEntryWithTLS("", 17, 3, profile2, service.HTTPUpstreamProfileDefault, false, true, 10)
	require.NoError(t, err)
	require.NotSame(t, left, right, "same profile name is not sufficient for transport reuse")
}

func TestAccountTestPoolCannotEvictLiveNamespaceAndReportsUnsent(t *testing.T) {
	u, ok := NewHTTPUpstream(&config.Config{Gateway: config.GatewayConfig{MaxUpstreamClients: 1}}).(*httpUpstreamService)
	require.True(t, ok)
	production, err := u.getClientEntry("", 17, 3, service.HTTPUpstreamProfileDefault, false, true)
	require.NoError(t, err)
	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { requests.Add(1); _, _ = io.WriteString(w, "ok") }))
	t.Cleanup(upstream.Close)
	req, err := http.NewRequestWithContext(service.WithAccountTestPool(t.Context(), 10), http.MethodPost, upstream.URL, nil)
	require.NoError(t, err)
	_, err = u.Do(req, "", 17, 3)
	require.ErrorIs(t, err, service.ErrAccountTestPoolUnavailable)
	tlsRequest := req.Clone(req.Context())
	tlsRequest.URL = &url.URL{Scheme: "https", Host: "fixture.invalid", Path: "/"}
	_, err = u.DoWithTLS(tlsRequest, "", 17, 3, &tlsfingerprint.Profile{Name: "fixture", CipherSuites: []uint16{0x1301}, ALPNProtocols: []string{"http/1.1"}})
	require.ErrorIs(t, err, service.ErrAccountTestPoolUnavailable, "TLS capacity rejection must keep the same unsent machine classification")
	require.Zero(t, requests.Load())
	require.Len(t, u.clients, 1)
	reused, err := u.getClientEntry("", 17, 3, service.HTTPUpstreamProfileDefault, false, true)
	require.NoError(t, err)
	require.Same(t, production, reused)
	// TTL recovery still works for both namespaces; this is not capacity eviction.
	atomic.StoreInt64(&production.lastUsed, time.Now().Add(-u.clientIdleTTL()-time.Second).UnixNano())
	testEntry, err := u.getClientEntry("", 17, 3, service.HTTPUpstreamProfileDefault, false, true, 10)
	require.NoError(t, err)
	require.NotSame(t, production, testEntry)
}
