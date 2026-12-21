//go:build unit && !red_old

package service

import (
	"context"
	"errors"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAsyncSessionEventsAndTerminationEvidence(t *testing.T) {
	evidence := &SessionEventEvidence{}
	evidence.Observe([]byte(`{"type":"error","error":{"code":"invalid_request_error","message":"bad event"}}`))
	evidence.Observe([]byte(`{"type":"response.created"}`))
	evidence.Observe([]byte(`{"type":"error","error":{"code":"server_error","message":"provider disconnected"}}`))
	eventMsg, eventCode, lastMsg, lastCode := evidence.Snapshot()
	require.Equal(t, "bad event", eventMsg)
	require.Equal(t, "invalid_request_error", eventCode)
	require.Equal(t, "provider disconnected", lastMsg)
	require.Equal(t, "server_error", lastCode)
	require.False(t, IsUpstreamSessionFailure(&SessionDirectionError{Direction: "client_read", Err: errors.New("client gone")}))
	require.False(t, IsUpstreamSessionFailure(&SessionDirectionError{Direction: "upstream_read", Err: coderws.CloseError{Code: coderws.StatusNormalClosure}}))
	require.True(t, IsUpstreamSessionFailure(&SessionDirectionError{Direction: "upstream_read", Err: errors.New("transport disconnected")}))
	require.Equal(t, "internal", liveFailureFromError(&SessionDirectionError{Direction: "local_setup", Err: ErrLiveUnavailable}).phase)
	require.Equal(t, 503, liveFailureFromError(&SessionDirectionError{Direction: "upstream_dial", HTTPStatus: 503, Err: errors.New("unavailable")}).httpStatus)
}

func TestLiveFailureUsesExistingFinalizationGuard(t *testing.T) {
	store := &liveTestStore{}
	now := time.Now()
	record := &LiveCallRecord{CallHash: "fixture-hash", AccountID: 11, APIKeyID: 22, UserID: 33, GroupID: 44, LeaseID: "fixture-lease", Model: "fixture", RequestedModel: "fixture-alias", CreatedAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Hour), Controller: LiveControllerPending}
	require.NoError(t, store.SaveLiveCall(context.Background(), record, time.Hour))
	cache := &liveTestConcurrencyCache{}
	usage := &liveTestUsageRepo{}
	svc := &OpenAIGatewayService{cache: store, concurrencyService: NewConcurrencyService(cache), usageLogRepo: usage}
	var entries []*OpsInsertErrorLogInput
	svc.SetAsyncTaskErrorRecorder(&AsyncTaskErrorRecorder{RecordFunc: func(_ context.Context, _ *gin.Context, e *OpsInsertErrorLogInput) { entries = append(entries, e) }})
	failure := liveFailureFromError(ErrLiveUnavailable)
	svc.finalizeLiveCall(record, failure)
	svc.finalizeLiveCall(record, failure)
	require.Len(t, entries, 1)
	require.Equal(t, "session_terminal", entries[0].AsyncTask.Fact)
	require.Equal(t, "internal", entries[0].ErrorPhase)
	require.Equal(t, "fixture-alias", entries[0].RequestedModel)
	require.Equal(t, "fixture", entries[0].UpstreamModel)
	require.Len(t, usage.logs, 1)
	require.Equal(t, 1, cache.releases)
	record.CallHash = "fixture-normal"
	require.NoError(t, store.SaveLiveCall(context.Background(), record, time.Hour))
	svc.finalizeLiveCall(record)
	require.Len(t, entries, 1)
}

func TestGrokRealtimeDialFailureRecordsTheActualAttempt(t *testing.T) {
	c, _ := gin.CreateTestContext(nil)
	first := &Account{ID: 636, Platform: PlatformGrok}
	require.True(t, RecordGrokRealtimeDialFailure(c, first, &GrokRealtimeDialError{StatusCode: 503, Err: errors.New("handshake failed")}))
	require.False(t, RecordGrokRealtimeDialFailure(c, &Account{ID: 637, Platform: PlatformGrok}, errors.New("local request build failed")))
	raw, ok := c.Get(OpsUpstreamErrorsKey)
	require.True(t, ok)
	events := raw.([]*OpsUpstreamErrorEvent)
	require.Len(t, events, 1)
	require.Equal(t, first.ID, events[0].AccountID)
	require.Equal(t, 503, events[0].UpstreamStatusCode)
}

func TestGrokVoiceReadFailureHasActualUpstreamStatus(t *testing.T) {
	upstream := &grokMediaContentUpstreamStub{response: &http.Response{StatusCode: http.StatusAccepted, Header: http.Header{"X-Request-Id": []string{"fixture-voice"}}, Body: errReadCloser{err: errors.New("read failed")}}}
	svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
	account := &Account{ID: 636, Platform: PlatformGrok, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "fixture-key"}}
	c, _ := grokMediaContentTestContext(http.MethodPost, "/v1/tts", nil)
	_, err := svc.ForwardGrokVoice(context.Background(), c, account, "tts", []byte(`{"text":"fixture"}`), "application/json")
	require.Error(t, err)
	raw, ok := c.Get(OpsUpstreamErrorsKey)
	require.True(t, ok)
	events := raw.([]*OpsUpstreamErrorEvent)
	require.Len(t, events, 1)
	require.Equal(t, 202, events[0].UpstreamStatusCode)
	require.EqualValues(t, 636, events[0].AccountID)
	require.Len(t, upstream.requests, 1)
}
