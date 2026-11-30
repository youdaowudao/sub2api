package httputil

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
)

// ReadBoundedBodyWithMemoryBudget reads at most limit+1 bytes, reserving each
// chunk and the final contiguous copy on the caller's request-body reservation
// before allocation. The caller owns that reservation's lifetime; use a nested
// WithRequestBodyMemoryScope when the response outlives its upstream attempt.
// contentLength is only a sizing hint, never a substitute for the actual limit.
func ReadBoundedBodyWithMemoryBudget(ctx context.Context, reader io.Reader, contentLength, limit int64) ([]byte, error) {
	if reader == nil || limit <= 0 || limit >= math.MaxInt64-1 {
		return nil, errors.New("invalid bounded body reader or limit")
	}
	if contentLength > limit {
		return nil, &http.MaxBytesError{Limit: limit}
	}
	initial := requestBodyReadInitCap
	if contentLength >= 0 && contentLength < int64(initial) {
		initial = int(contentLength) + 1
	}
	// Cap the final chunk as well as the bytes read. This also bounds the
	// temporary allocations for a chunked response with no Content-Length.
	result, err := readRequestBodyChunksWithBudget(ctx, io.LimitReader(reader, limit+1), initial, limit+1)
	if err != nil {
		return nil, err
	}
	if int64(len(result.data)) > limit {
		result.release(ctx)
		return nil, &http.MaxBytesError{Limit: limit}
	}
	return result.data, nil
}
