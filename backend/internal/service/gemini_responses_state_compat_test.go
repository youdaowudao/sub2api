//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type geminiStateWriteFailureCache struct {
	geminiResponsesStateMemoryCache
}

func (c *geminiStateWriteFailureCache) SetGeminiResponsesState(context.Context, string, []byte, time.Duration) error {
	c.setCalls++
	return errors.New("synthetic cache unavailable")
}

func TestGeminiResponsesPrepareProbeAndMissingOwnerNeverReadHistory(t *testing.T) {
	for _, probe := range []bool{false, true} {
		t.Run(fmt.Sprint(probe), func(t *testing.T) {
			cache := &geminiResponsesStateMemoryCache{}
			svc := newGemini5MDTestService(nil, cache)
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			ctx := context.Background()
			if probe {
				ctx = WithGroupProbeTrace(ctx, NewGroupProbeTrace(&Group{ID: 5, Platform: PlatformGemini}, "synthetic-probe", nil))
				SetOpenAIHTTPResponseOwner(c, 9, 90) // Probe identity cannot become a customer owner.
			}
			c.Request = httptest.NewRequest("POST", "/v1/responses", nil).WithContext(ctx)
			prepared, err := svc.PrepareResponses(ctx, c, []byte(`{"model":"gemini-4-hydrogen","input":"hello"}`))
			require.NoError(t, err)
			require.False(t, prepared.StoreResponseState)
			_, err = svc.PrepareResponses(ctx, c, []byte(`{"model":"gemini-4-hydrogen","previous_response_id":"known","input":"hello"}`))
			var typed *GeminiResponsesError
			require.ErrorAs(t, err, &typed)
			require.Equal(t, http.StatusBadRequest, typed.Status)
			if probe {
				require.Equal(t, "previous_response_not_supported", typed.Code)
			} else {
				require.Equal(t, "previous_response_not_found", typed.Code)
			}
			require.Zero(t, cache.getCalls)
			require.Zero(t, cache.setCalls)
			require.Empty(t, rec.Body.String())
		})
	}
}

func TestGeminiResponsesStateProjectionAndPayloadLimit(t *testing.T) {
	cache := &geminiResponsesStateMemoryCache{}
	svc := newGemini5MDTestService(nil, cache)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	SetOpenAIHTTPResponseOwner(c, 9, 90)
	groupID := int64(5)
	c.Set("api_key", &APIKey{ID: 90, UserID: 9, GroupID: &groupID})
	var outputs []apicompat.ResponsesOutput
	require.NoError(t, json.Unmarshal([]byte(`[
 {"type":"message","role":"assistant","content":[{"type":"output_text","text":"answer","annotations":[{"type":"url_citation","url":"https://example.invalid","start_index":0,"end_index":6}]}]},
 {"type":"web_search_call","id":"search","action":{"type":"search","query":"q"}},
 {"type":"reasoning","id":"reason","summary":[{"type":"summary_text","text":"private"}]},
 {"type":"function_call","id":"f","call_id":"call","namespace":"functions","name":"read","arguments":"{}"},
 {"type":"tool_search_call","id":"ts","call_id":"find","arguments":"{}"}
 ]`), &outputs))
	input := []json.RawMessage{json.RawMessage(`{"type":"message","role":"user","content":"question"}`)}
	svc.saveGeminiResponsesState(context.Background(), c, "resp_projection", input, outputs)
	require.Equal(t, 1, cache.setCalls)
	payload := cache.entries["5:resp_projection"]
	require.NotEmpty(t, payload)
	require.NotContains(t, string(payload), "annotations")
	require.NotContains(t, string(payload), "web_search_call")
	require.NotContains(t, string(payload), "reasoning")
	require.Contains(t, string(payload), `"namespace":"functions"`)
	require.Contains(t, string(payload), `"type":"tool_search_call"`)
	require.Contains(t, string(payload), `"content":"question"`)
	huge, _ := json.Marshal(map[string]any{"type": "message", "role": "user", "content": strings.Repeat("x", geminiResponsesStateMaxPayloadBytes)})
	svc.saveGeminiResponsesState(context.Background(), c, "resp_large", []json.RawMessage{huge}, outputs)
	require.Equal(t, 1, cache.setCalls, "oversize states must not reach Redis")
}

func TestGeminiResponsesWriteFailureDoesNotChangeSuccessfulGeneration(t *testing.T) {
	cache := &geminiStateWriteFailureCache{}
	upstream := &gemini5MDFixUpstreamStub{respond: func(_ int, _ *http.Request, _ []byte) *http.Response {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"candidates":[{"content":{"role":"model","parts":[{"text":"answer"}]},"finishReason":"STOP"}]}`))}
	}}
	svc := newGemini5MDTestService(upstream, cache)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	SetOpenAIHTTPResponseOwner(c, 9, 90)
	_, err := svc.ForwardAsResponses(context.Background(), c, newGemini5MDTestAccount(), []byte(`{"model":"gemini-4-hydrogen","input":"question"}`))
	require.NoError(t, err)
	require.Equal(t, 200, rec.Code)
	require.Contains(t, rec.Body.String(), "answer")
	require.Equal(t, 1, cache.setCalls)
	require.Len(t, upstream.capturedBody, 1)
	require.Zero(t, cache.getCalls)
}

func TestGeminiResponsesLocalStateExpirationAndCapacity(t *testing.T) {
	var cache geminiResponsesLocalStateStore
	cache.Set("expired", []byte("old"), time.Hour)
	cache.entries["expired"] = geminiResponsesLocalStateEntry{payload: []byte("old"), expiresAt: time.Now().Add(-time.Second)}
	_, found := cache.Get("expired")
	require.False(t, found)
	for i := 0; i < geminiResponsesLocalCacheMaxEntries+1; i++ {
		cache.Set(fmt.Sprint(i), []byte("payload"), time.Hour)
	}
	require.Len(t, cache.entries, geminiResponsesLocalCacheMaxEntries)
	_, found = cache.Get(fmt.Sprint(geminiResponsesLocalCacheMaxEntries))
	require.True(t, found)
}
