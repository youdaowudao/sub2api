package httputil

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReadBoundedBodyWithMemoryBudgetRetainsFinalAudioAndReleasesScratch(t *testing.T) {
	ctx, done := WithRequestBodyMemoryBudget(context.Background(), NewBodyMemoryBudget(8192))
	defer done()
	require.NoError(t, ReserveRequestBodyMemory(ctx, 512)) // existing ingress body
	scope, release := WithRequestBodyMemoryScope(ctx)
	data := bytes.Repeat([]byte{0x80}, 2048)
	got, err := ReadBoundedBodyWithMemoryBudget(scope, bytes.NewReader(data), -1, 4096)
	require.NoError(t, err)
	require.Equal(t, data, got)
	probe, releaseProbe := WithRequestBodyMemoryScope(ctx)
	defer releaseProbe()
	require.NoError(t, ReserveRequestBodyMemory(probe, 8192-512-2048))
	require.ErrorIs(t, ReserveRequestBodyMemory(probe, 1), ErrRequestBodyMemoryBudget)
	release()
	release() // idempotent ownership
	require.NoError(t, ReserveRequestBodyMemory(probe, 2048))
}

func TestReadBoundedBodyWithMemoryBudgetRejectsSizeReadAndBudgetFailures(t *testing.T) {
	t.Run("chunked_overflow_refunds", func(t *testing.T) {
		ctx, done := WithRequestBodyMemoryBudget(context.Background(), NewBodyMemoryBudget(4096))
		defer done()
		scope, release := WithRequestBodyMemoryScope(ctx)
		defer release()
		_, err := ReadBoundedBodyWithMemoryBudget(scope, strings.NewReader(strings.Repeat("x", 1001)), -1, 1000)
		var exceeded *http.MaxBytesError
		require.ErrorAs(t, err, &exceeded)
		require.Equal(t, int64(1000), exceeded.Limit)
		require.NoError(t, ReserveRequestBodyMemory(scope, 4096))
	})
	t.Run("known_overflow_reads_nothing", func(t *testing.T) {
		reader := strings.NewReader("abc")
		_, err := ReadBoundedBodyWithMemoryBudget(context.Background(), reader, 10, 8)
		var exceeded *http.MaxBytesError
		require.ErrorAs(t, err, &exceeded)
		require.Equal(t, 3, reader.Len())
	})
	t.Run("budget_refunds_prior_chunks", func(t *testing.T) {
		ctx, done := WithRequestBodyMemoryBudget(context.Background(), NewBodyMemoryBudget(1400))
		defer done()
		_, err := ReadBoundedBodyWithMemoryBudget(ctx, strings.NewReader(strings.Repeat("x", 1000)), -1, 4096)
		require.ErrorIs(t, err, ErrRequestBodyMemoryBudget)
		require.NoError(t, ReserveRequestBodyMemory(ctx, 1400))
	})
	t.Run("incomplete_read_refunds", func(t *testing.T) {
		ctx, done := WithRequestBodyMemoryBudget(context.Background(), NewBodyMemoryBudget(4096))
		defer done()
		_, err := ReadBoundedBodyWithMemoryBudget(ctx, io.MultiReader(strings.NewReader("abc"), boundedReadFailure{}), -1, 1024)
		require.ErrorIs(t, err, io.ErrUnexpectedEOF)
		require.NoError(t, ReserveRequestBodyMemory(ctx, 4096))
	})
}

type boundedReadFailure struct{}

func (boundedReadFailure) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }
