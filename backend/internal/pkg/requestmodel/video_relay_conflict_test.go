package requestmodel

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVideoRelayConflictScannerSharesMemoryReservation(t *testing.T) {
	body := []byte(`{"model":"fixture","prompt":"test","images":["https://fixture.test/ref.png"]}`)
	exhausted := errors.New("capacity")
	_, _, err := ConflictingFieldWithMemory("application/json", body, func(int64) error { return exhausted })
	require.ErrorIs(t, err, exhausted)
	var bytes int64
	field, conflict, err := ConflictingFieldWithMemory("application/json", body, func(n int64) error { bytes += n; return nil })
	require.NoError(t, err)
	require.False(t, conflict)
	require.Empty(t, field)
	require.Positive(t, bytes)
}
