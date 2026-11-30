package httputil

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

func TestVideoRelayBodyLimitCompressedAndPreread(t *testing.T) {
	for _, encoding := range []string{"gzip", "deflate", "zstd"} {
		t.Run(encoding, func(t *testing.T) {
			var buf bytes.Buffer
			content := []byte(strings.Repeat("sample", 40))
			switch encoding {
			case "gzip":
				w := gzip.NewWriter(&buf)
				_, err := w.Write(content)
				require.NoError(t, err)
				require.NoError(t, w.Close())
			case "deflate":
				w := zlib.NewWriter(&buf)
				_, err := w.Write(content)
				require.NoError(t, err)
				require.NoError(t, w.Close())
			case "zstd":
				w, err := zstd.NewWriter(&buf)
				require.NoError(t, err)
				_, err = w.Write(content)
				require.NoError(t, err)
				require.NoError(t, w.Close())
			}
			req := httptest.NewRequest("POST", "/v1/videos", bytes.NewReader(buf.Bytes()))
			req.Header.Set("Content-Encoding", encoding)
			req = req.WithContext(WithVideoRelayBodyLimit(req.Context(), 128))
			_, err := ReadRequestBodyWithPrealloc(req)
			var max *http.MaxBytesError
			require.ErrorAs(t, err, &max)
			require.EqualValues(t, 128, max.Limit)
			ordinary := httptest.NewRequest("POST", "/v1/images/generations", bytes.NewReader(buf.Bytes()))
			ordinary.Header.Set("Content-Encoding", encoding)
			actual, err := ReadRequestBodyWithPrealloc(ordinary)
			require.NoError(t, err)
			require.Equal(t, content, actual)
		})
	}
	req := httptest.NewRequest("POST", "/videos", nil)
	req.Body = NewPrereadBody([]byte("ordinary fixture"))
	req = req.WithContext(WithVideoRelayBodyLimit(context.Background(), 8))
	_, err := ReadRequestBodyWithPrealloc(req)
	var max *http.MaxBytesError
	require.ErrorAs(t, err, &max)
}
