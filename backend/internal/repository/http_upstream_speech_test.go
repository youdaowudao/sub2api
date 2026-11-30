//go:build unit && !red_old

package repository

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestHTTPUpstreamRawResponseDisablesDecompressionOnlyForMarkedRequest(t *testing.T) {
	audio := []byte("ID3fixture-audio")
	var compressed bytes.Buffer
	zw := gzip.NewWriter(&compressed)
	_, err := zw.Write(audio)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	encoded := append([]byte(nil), compressed.Bytes()...)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(encoded)
	}))
	t.Cleanup(srv.Close)
	transport := NewHTTPUpstream(nil)

	// Speech explicitly requests identity and must see any unsolicited
	// encoding unchanged, before a decoder consumes memory.
	raw, err := http.NewRequestWithContext(service.WithHTTPUpstreamRawResponse(t.Context()), http.MethodPost, srv.URL, nil)
	require.NoError(t, err)
	raw.Header.Set("Accept-Encoding", "identity")
	resp, err := transport.Do(raw, "", 1, 1)
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, "gzip", resp.Header.Get("Content-Encoding"))
	require.False(t, resp.Uncompressed)
	require.Equal(t, encoded, body)

	// The prior behavior is preserved on a subsequent ordinary request,
	// using the same cached shared HTTP client.
	ordinary, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL, nil)
	require.NoError(t, err)
	ordinary.Header.Set("Accept-Encoding", "gzip")
	resp, err = transport.Do(ordinary, "", 1, 1)
	require.NoError(t, err)
	body, err = io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Empty(t, resp.Header.Get("Content-Encoding"))
	require.True(t, resp.Uncompressed)
	require.Equal(t, audio, body)
}
