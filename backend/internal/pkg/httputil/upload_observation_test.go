package httputil

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/requestobservation"
)

func TestUploadObservationRecordsFirstRead(t *testing.T) {
	for _, encoding := range []string{"identity", "gzip"} {
		t.Run(encoding, func(t *testing.T) {
			payload := []byte(strings.Repeat("hello", 100))
			raw := payload
			if encoding == "gzip" {
				var buf bytes.Buffer
				writer := gzip.NewWriter(&buf)
				if _, err := writer.Write(payload); err != nil {
					t.Fatal(err)
				}
				if err := writer.Close(); err != nil {
					t.Fatal(err)
				}
				raw = buf.Bytes()
			}
			o := requestobservation.New("http")
			req := httptest.NewRequest(http.MethodPost, "/responses", bytes.NewReader(raw))
			req.Header.Set("Content-Encoding", encoding)
			req = req.WithContext(requestobservation.With(req.Context(), o))
			body, err := ReadRequestBodyWithPrealloc(req)
			if err != nil || !bytes.Equal(body, payload) {
				t.Fatalf("body read failed: %v", err)
			}
			snapshot := o.Freeze()
			if snapshot.UploadMS == nil || *snapshot.UploadMS < 0 {
				t.Fatal("missing upload time")
			}
			if encoding == "gzip" && (snapshot.InboundEncodedBytes != int64(len(raw)) || snapshot.InboundDecodedBytes != int64(len(payload))) {
				t.Fatal("incorrect compressed body sizes")
			}
			req.Body = NewPrereadBody(body)
			if _, err := ReadRequestBodyWithPrealloc(req); err != nil {
				t.Fatal(err)
			}
			if o.Freeze().UploadMS != snapshot.UploadMS {
				t.Fatal("rereading the preread body replaced upload time")
			}
		})
	}
}

// Cancel precisely when the compressed network upload has completed, before
// the decompression read starts. The error carries decoded, not wire, progress.
type cancelAfterUploadContext struct {
	context.Context
	observation *requestobservation.Observation
	cancel      context.CancelFunc
}

func (c cancelAfterUploadContext) Err() error {
	if c.observation.Freeze().UploadMS != nil {
		c.cancel()
	}
	return c.Context.Err()
}

func TestUploadObservationPreservesCompressedUploadOnDecodeCancellation(t *testing.T) {
	var raw bytes.Buffer
	writer := gzip.NewWriter(&raw)
	if _, err := writer.Write([]byte(strings.Repeat("hello", 100))); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	o := requestobservation.New("http")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodPost, "/responses", bytes.NewReader(raw.Bytes()))
	req.Header.Set("Content-Encoding", "gzip")
	req = req.WithContext(requestobservation.With(cancelAfterUploadContext{ctx, o, cancel}, o))
	_, err := ReadRequestBodyWithPrealloc(req)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected decompression cancellation, got %v", err)
	}
	before := o.Freeze()
	failure := DescribeRequestBodyReadFailure(req, err)
	after := o.Freeze()
	if failure.Kind != RequestBodyReadErrorDecodeContentEncoding || failure.Status != http.StatusBadRequest {
		t.Fatalf("decode failure changed classification: %+v", failure)
	}
	if before.UploadMS == nil || after.UploadMS != before.UploadMS || after.BytesRead != nil || after.InboundEncodedBytes != int64(raw.Len()) {
		t.Fatalf("decode failure changed upload evidence: %+v", after)
	}
}

func TestHTTPUploadObservation(t *testing.T) {
	for _, slow := range []bool{true, false} {
		name := "stalled"
		if slow {
			name = "slow_continuous"
		}
		t.Run(name, func(t *testing.T) {
			const deadline = 400 * time.Millisecond
			type result struct {
				status      int
				elapsedMS   int64
				observation *requestobservation.Snapshot
			}
			done := make(chan result, 1)
			started := make(chan struct{})
			server := httptest.NewServer(WithBodyReadTimeout(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				o := requestobservation.New("http")
				r = r.WithContext(requestobservation.With(r.Context(), o))
				startedAt := time.Now()
				close(started)
				body, err := ReadRequestBodyWithPrealloc(r)
				elapsedMS := time.Since(startedAt).Milliseconds()
				status := http.StatusNoContent
				if err != nil {
					status = DescribeRequestBodyReadFailure(r, err).Status
				} else {
					o.Receive(int64(len(body)), nil)
				}
				w.WriteHeader(status)
				encoded, _ := requestobservation.Encode(o.Freeze()).(string)
				done <- result{status, elapsedMS, requestobservation.Decode(encoded)}
			}), deadline))
			defer server.Close()
			conn, err := net.DialTimeout("tcp", server.Listener.Addr().String(), 2*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			if _, err := io.WriteString(conn, "POST /responses HTTP/1.1\r\nHost: test\r\nContent-Length: 6\r\n\r\nx"); err != nil {
				t.Fatal(err)
			}
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("server did not start reading")
			}
			if slow {
				for range 5 {
					time.Sleep(120 * time.Millisecond)
					if _, err := io.WriteString(conn, "x"); err != nil {
						t.Fatal(err)
					}
				}
			}
			select {
			case got := <-done:
				if got.observation == nil || got.observation.UploadMS == nil {
					t.Fatalf("missing upload time: %+v", got.observation)
				}
				uploadMS := *got.observation.UploadMS
				if uploadMS < got.elapsedMS-100 || uploadMS > got.elapsedMS {
					t.Fatalf("upload_ms=%d, observed read wall time=%dms", uploadMS, got.elapsedMS)
				}
				if slow {
					if uploadMS < 500 {
						t.Fatalf("continuous upload took %dms, expected the complete slow upload to exceed the per-read deadline", uploadMS)
					}
					if got.status != http.StatusNoContent || got.observation.BodyBytes == nil || *got.observation.BodyBytes != 6 {
						t.Fatalf("continuous upload did not succeed: %+v", got)
					}
				} else if uploadMS < deadline.Milliseconds()-20 || got.status != http.StatusRequestTimeout || got.observation.BytesRead == nil || *got.observation.BytesRead != 1 {
					t.Fatalf("stalled upload lost timeout/progress: %+v", got)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("upload handler did not finish")
			}
		})
	}
}
