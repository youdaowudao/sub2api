//go:build !red_old

package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAPIKeyAuthSnapshotImage8KRoundtrip(t *testing.T) {
	svc := &APIKeyService{}
	paid, free := 0.3402, 0.0
	for _, price := range []*float64{nil, &free, &paid} {
		apiKey := profitAuthTestAPIKey()
		apiKey.Group.ImagePrice8K = price
		snapshot := svc.snapshotFromAPIKey(context.Background(), apiKey)
		require.NotNil(t, snapshot)
		payload, err := json.Marshal(&APIKeyAuthCacheEntry{Snapshot: snapshot})
		require.NoError(t, err)
		var restored APIKeyAuthCacheEntry
		require.NoError(t, json.Unmarshal(payload, &restored))
		materialized, used, err := svc.applyAuthCacheEntry(apiKey.Key, &restored)
		require.NoError(t, err)
		require.True(t, used)
		require.Equal(t, price, materialized.Group.ImagePrice8K)
	}
}
