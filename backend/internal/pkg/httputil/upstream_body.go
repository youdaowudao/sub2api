package httputil

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
)

// SetReplayableRequestBody retains the already-owned final JSON representation
// and exposes it to optional compression without another full-body copy.
func SetReplayableRequestBody(req *http.Request, data []byte) {
	open := func() io.ReadCloser {
		return &borrowedUpstreamBody{Reader: bytes.NewReader(data), data: data}
	}
	req.Body = open()
	req.GetBody = func() (io.ReadCloser, error) { return open(), nil }
	req.ContentLength = int64(len(data))
}

type borrowedUpstreamBody struct {
	*bytes.Reader
	data []byte
}

func (r *borrowedUpstreamBody) Bytes() []byte { return r.data }
func (r *borrowedUpstreamBody) Close() error  { return nil }

// HasRequestBodyMemoryBudget reports whether this request has body accounting.
// Optional compression must not read an unknown-length body without a bound.
func HasRequestBodyMemoryBudget(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	r, _ := ctx.Value(bodyMemoryReservationKey{}).(*bodyMemoryReservation)
	return r != nil
}

// UpstreamBody owns a body allocation for local transport attempts. The factory
// and each opened reader hold one reference. Finish prevents new readers but
// does not close readers still owned by the underlying RoundTripper.
type UpstreamBody struct {
	mu       sync.Mutex
	data     []byte
	release  func()
	refs     int
	finished bool
}

func NewUpstreamBody(data []byte, release func()) *UpstreamBody {
	return &UpstreamBody{data: data, release: release, refs: 1}
}

// AttachIfOriginal pins exactly this rewritten representation. A later policy
// patch owns a different array and must retain its own reservation.
func (b *UpstreamBody) AttachIfOriginal(req *http.Request) {
	// Builders can apply local policy and image rewrites. Only the actual
	// final request may decide whether it still borrows the charged array.
	original, ok := req.Body.(*borrowedUpstreamBody)
	if !ok {
		return
	}
	body := original.data
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.finished || len(body) == 0 || len(body) != len(b.data) || &body[0] != &b.data[0] {
		return
	}
	b.refs++
	req.Body = &upstreamBodyReader{reader: bytes.NewReader(b.data), owner: b}
	req.GetBody = b.Open
}

func (b *UpstreamBody) Open() (io.ReadCloser, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.finished {
		return nil, errors.New("compressed upstream body factory is closed")
	}
	b.refs++
	return &upstreamBodyReader{reader: bytes.NewReader(b.data), owner: b}, nil
}

func (b *UpstreamBody) Finish() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.finished {
		return
	}
	b.finished = true
	b.dropLocked()
}

func (b *UpstreamBody) dropLocked() {
	b.refs--
	if b.refs == 0 {
		b.data = nil
		if b.release != nil {
			b.release()
			b.release = nil
		}
	}
}

type upstreamBodyReader struct {
	mu     sync.Mutex
	reader *bytes.Reader
	owner  *UpstreamBody
}

// Bytes borrows the original input only until this reader closes. Request
// compression holds the forwarding factory open throughout its local reads.
func (r *upstreamBodyReader) Bytes() []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.owner == nil {
		return nil
	}
	return r.owner.data
}

// CloseUnsentUpstreamBody handles local preflight rejection, when there is
// no transport to close the first reader. Only close our own managed reader.
func CloseUnsentUpstreamBody(req *http.Request) {
	if req == nil {
		return
	}
	if reader, ok := req.Body.(*upstreamBodyReader); ok {
		_ = reader.Close()
	}
}

func (r *upstreamBodyReader) Read(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.reader == nil {
		return 0, io.ErrClosedPipe
	}
	return r.reader.Read(p)
}

func (r *upstreamBodyReader) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.owner == nil {
		return nil
	}
	// Clear the reader before releasing its last reservation. Retaining the
	// closed request or response must not retain the compressed backing array.
	r.reader = nil
	r.owner.mu.Lock()
	r.owner.dropLocked()
	r.owner.mu.Unlock()
	r.owner = nil
	return nil
}
