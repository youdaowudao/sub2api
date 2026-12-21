//go:build !red_old

package service

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestImageTaskServiceConfiguredResultTTLIsUsedForTerminalRetention(t *testing.T) {
	store := &imageTaskMemoryStore{}
	processingTTL := 2 * time.Hour
	resultTTL := 7 * time.Minute
	svc := NewImageTaskServiceWithResultTTL(store, processingTTL, 10*time.Minute, resultTTL)
	created, err := svc.Create(context.Background(), ImageTaskOwner{UserID: 1, APIKeyID: 2})
	require.NoError(t, err)
	require.Equal(t, processingTTL, store.ttl)

	require.NoError(t, svc.Complete(context.Background(), created.ID, http.StatusOK, json.RawMessage(`{"data":[]}`)))
	require.Equal(t, resultTTL, store.ttl)
	require.InDelta(t, time.Now().Add(resultTTL).Unix(), store.task.ExpiresAt, 2)
}

func TestImageTaskServiceInvalidResultTTLFallsBackWithoutChangingExecutionTimeout(t *testing.T) {
	svc := NewImageTaskServiceWithResultTTL(&imageTaskMemoryStore{}, time.Hour, 10*time.Minute, 0)
	require.Equal(t, defaultImageTaskTTL, svc.resultTTL)
	require.Equal(t, 10*time.Minute, svc.ExecutionTimeout())

	svc = NewImageTaskServiceWithResultTTL(&imageTaskMemoryStore{}, time.Hour, 10*time.Minute, -time.Second)
	require.Equal(t, defaultImageTaskTTL, svc.resultTTL)
}
