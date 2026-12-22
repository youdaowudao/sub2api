//go:build integration && !red_old

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestVideoSuccessCacheSharesNormalizedResultsAndFencesCopies(t *testing.T) {
	ctx := context.Background()
	rdb := testRedis(t)
	blue, green := NewVideoSuccessCache(rdb), NewVideoSuccessCache(rdb)
	require.NoError(t, blue.WriteVideoSuccessResult(ctx, "1", "site:0", `{"status":200}`, time.Hour, false))
	got, err := green.ReadVideoSuccessResults(ctx, "1")
	require.NoError(t, err)
	require.Equal(t, `{"status":200}`, got["site:0"])
	require.NoError(t, green.WriteVideoSuccessResult(ctx, "2", "site:0", `{"status":503}`, time.Hour, false))
	require.NoError(t, blue.WriteVideoSuccessResult(ctx, "2", "site:0", `{"status":200}`, time.Hour, true))
	got, err = blue.ReadVideoSuccessResults(ctx, "2")
	require.NoError(t, err)
	require.Equal(t, `{"status":503}`, got["site:0"], "a retained prior result cannot overwrite a fresh result")
	require.NoError(t, blue.WriteVideoSuccessResult(ctx, "2", "site:1", `{"status":200}`, time.Hour, true))
	got, err = green.ReadVideoSuccessResults(ctx, "2")
	require.NoError(t, err)
	require.Len(t, got, 2)
	got, err = green.ReadVideoSuccessResults(ctx, "1")
	require.NoError(t, err)
	require.Len(t, got, 1)
	ttl, err := rdb.PTTL(ctx, "video_success:results:2").Result()
	require.NoError(t, err)
	require.Positive(t, ttl)
}
