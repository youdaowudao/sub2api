//go:build unit

package handler

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/model"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// The first account sends payload and then loses its HTTP/2 stream after delay.
func serveStreamReadFailover(t *testing.T, path string, accountCount int, payload string, delay time.Duration) (*httptest.ResponseRecorder, *preContentFailoverUpstream) {
	t.Helper()
	return serveMessagesScenario(t, preContentFailoverScenario{
		path:     path,
		accounts: preContentAccounts(accountCount),
		requestBody: `{"model":"gpt-5.4","messages":[{"role":"user","content":"` +
			strings.Repeat("a", 70*1024) + `"}],"stream":true}`,
		respond: func(call int) (*http.Response, error) {
			if call > 1 {
				return preContentSSEResponse(io.NopCloser(strings.NewReader(preContentHandlerSuccess))), nil
			}
			return chatStreamReadReset(payload, delay), nil
		},
	})
}

func chatStreamReadReset(payload string, delay time.Duration) *http.Response {
	pr, pw := io.Pipe()
	go func() {
		_, _ = io.WriteString(pw, payload)
		time.Sleep(delay)
		_ = pw.CloseWithError(errors.New("stream error: stream ID 5; INTERNAL_ERROR; received from peer"))
	}()
	return preContentSSEResponse(pr)
}

const chatMeteredBeforeOutput = `data: {"type":"response.in_progress","response":{"usage":{"input_tokens":7,"output_tokens":2}}}` + "\n\n"

func TestOpenAIChatMeteredReadErrorRecordsOnceWithoutSwitch(t *testing.T) {
	for _, count := range []int{1, 2} {
		usage := &compositePoolUsageLogRepo{}
		rec, upstream := serveMessagesScenario(t, preContentFailoverScenario{
			path:        "/v1/chat/completions",
			accounts:    preContentAccounts(count),
			usageRepo:   usage,
			requestBody: `{"model":"gpt-5.4","messages":[{"role":"user","content":"hello"}],"stream":true}`,
			respond: func(call int) (*http.Response, error) {
				if call > 1 {
					return preContentSSEResponse(io.NopCloser(strings.NewReader(preContentHandlerSuccess))), nil
				}
				return chatStreamReadReset(chatMeteredBeforeOutput, 0), nil
			},
		})
		require.Equal(t, 1, upstream.calls())
		require.Equal(t, http.StatusBadGateway, rec.Code)
		require.Equal(t, service.OpenAIUpstreamHTTP2StreamErrorCode, gjson.Get(rec.Body.String(), "error.code").String())
		require.NotContains(t, rec.Body.String(), "[DONE]")
		logs := usage.snapshot()
		require.Len(t, logs, 1)
		require.Equal(t, upstream.hits[0], logs[0].AccountID)
		require.Equal(t, 7, logs[0].InputTokens)
		require.Equal(t, 2, logs[0].OutputTokens)
	}
}

func TestChatHeartbeatResetThenMappedModelRejection(t *testing.T) {
	setupOpsErrorLogTestQueue(t, 4)
	accounts := preContentAccounts(2)
	accounts[1].Credentials["model_mapping"] = map[string]any{"gpt-5.4": "gpt-6.1-sol"}
	rec, upstream := serveMessagesScenario(t, preContentFailoverScenario{
		path:     "/v1/chat/completions",
		accounts: accounts,
		ops:      service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil),
		requestBody: `{"model":"gpt-5.4","reasoning_effort":"none","stream":true,"messages":[{"role":"user","content":"` +
			strings.Repeat("a", 70*1024) + `"}]}`,
		respond: func(call int) (*http.Response, error) {
			if call > 1 {
				return preContentSSEResponse(io.NopCloser(strings.NewReader(preContentHandlerSuccess))), nil
			}
			return chatStreamReadReset(preContentHandlerCreated, 2300*time.Millisecond), nil
		},
	})

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, 1, upstream.calls())
	require.Equal(t, accounts[0].ID, upstream.hits[0])
	message := requireSingleChatErrorFrame(t, rec.Body.String(), "invalid_request_error")
	require.Contains(t, message, "gpt-6.1-sol")
	requireChatLocalOpsRows(t, http.StatusBadRequest, message, accounts[1].ID, accounts[0].ID, false)
}

func TestChatHeartbeatResetThenRawToolRejection(t *testing.T) {
	for _, tc := range []struct {
		model string
		want  string
	}{
		{"gpt-6.3-astra", "requires Responses for tool calls;"},
		{"gpt-6-sol", "requires Responses for tool calls with reasoning;"},
	} {
		for _, skip := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/skip=%t", tc.model, skip), func(t *testing.T) {
				setupOpsErrorLogTestQueue(t, 4)
				accounts := preContentAccounts(2)
				accounts[0].Extra = map[string]any{"openai_responses_supported": true}
				accounts[1].Extra = map[string]any{"openai_responses_supported": false}
				accounts[1].Credentials["model_mapping"] = map[string]any{"gpt-5.4": tc.model}
				rule := &model.ErrorPassthroughRule{
					ID: 1, Name: "stream reset", Enabled: true, MatchMode: model.MatchModeAny,
					ErrorCodes: []int{http.StatusBadGateway}, Platforms: []string{service.PlatformOpenAI},
					PassthroughCode: true, PassthroughBody: true, SkipMonitoring: skip,
				}
				rec, upstream := serveMessagesScenario(t, preContentFailoverScenario{
					path:     "/v1/chat/completions",
					accounts: accounts,
					ops:      service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil),
					passthrough: service.NewErrorPassthroughService(&errorPassthroughRepoStub{
						rules: []*model.ErrorPassthroughRule{rule},
					}, nil),
					requestBody: `{"model":"gpt-5.4","stream":true,"reasoning_effort":"medium","tools":[{"type":"function","function":{"name":"ping","parameters":{"type":"object","properties":{}}}}],"messages":[{"role":"user","content":"` +
						strings.Repeat("a", 70*1024) + `"}]}`,
					respond: func(call int) (*http.Response, error) {
						if call > 1 {
							return preContentSSEResponse(io.NopCloser(strings.NewReader(preContentHandlerSuccess))), nil
						}
						return chatStreamReadReset(preContentHandlerCreated, 2300*time.Millisecond), nil
					},
				})

				require.Equal(t, http.StatusOK, rec.Code)
				require.Equal(t, 1, upstream.calls())
				require.Equal(t, accounts[0].ID, upstream.hits[0])
				message := requireSingleChatErrorFrame(t, rec.Body.String(), "invalid_request_error")
				require.Contains(t, message, tc.want)
				requireChatLocalOpsRows(t, http.StatusBadRequest, message, accounts[1].ID, accounts[0].ID, skip)
			})
		}
	}
}

func TestOpenAIChatStreamReadErrorBeforeOutputSwitchesAccount(t *testing.T) {
	for name, delay := range map[string]time.Duration{"nothing written": 0, "keepalive only": 2300 * time.Millisecond} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rec, upstream := serveStreamReadFailover(t, "/v1/chat/completions", 2, preContentHandlerCreated, delay)

			body := rec.Body.String()
			require.Equal(t, 2, upstream.calls(), "body: %q", body)
			require.Equal(t, delay > 0, strings.HasPrefix(body, ":\n\n"), "body: %q", body)
			require.Contains(t, body, "answer from second account")
			require.NotContains(t, body, `"error"`)
			require.Equal(t, 1, strings.Count(body, "data: [DONE]"), "body: %q", body)
		})
	}
}

func TestOpenAIMessagesStreamReadErrorBeforeContentSwitchesAccount(t *testing.T) {
	for name, delay := range map[string]time.Duration{"nothing written": 0, "ping only": 2300 * time.Millisecond} {
		t.Run(name, func(t *testing.T) {
			rec, upstream := serveStreamReadFailover(t, "/v1/messages", 2, preContentHandlerCreated, delay)

			body := rec.Body.String()
			require.Equal(t, 2, upstream.calls(), "body: %q", body)
			require.Equal(t, delay > 0, strings.HasPrefix(body, "event: ping\n"), "body: %q", body)
			require.Equal(t, 1, strings.Count(body, "event: message_start"), "body: %q", body)
			require.Contains(t, body, "answer from second account")
			require.Contains(t, body, "event: message_stop")
			require.NotContains(t, body, "event: error")
		})
	}
}

func TestOpenAIChatStreamReadErrorExhaustedKeepsStableCode(t *testing.T) {
	for name, delay := range map[string]time.Duration{"nothing written": 0, "keepalive only": 2300 * time.Millisecond} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rec, upstream := serveStreamReadFailover(t, "/v1/chat/completions", 1, preContentHandlerCreated, delay)

			body := rec.Body.String()
			require.Equal(t, 1, upstream.calls(), "body: %q", body)
			payload := body
			if delay > 0 {
				_, after, found := strings.Cut(body, "event: error\ndata: ")
				require.True(t, found, "body: %q", body)
				payload = after
			} else {
				require.Equal(t, http.StatusBadGateway, rec.Code)
			}
			require.Equal(t, service.OpenAIUpstreamHTTP2StreamErrorCode, gjson.Get(payload, "error.code").String(), "body: %q", body)
			require.Equal(t, "Upstream HTTP/2 stream failed", gjson.Get(payload, "error.message").String())
			require.Equal(t, "upstream_error", gjson.Get(payload, "error.type").String())
		})
	}
}

func TestOpenAIChatStreamReadErrorAfterOutputDoesNotSwitchAccount(t *testing.T) {
	rec, upstream := serveStreamReadFailover(t, "/v1/chat/completions", 2,
		preContentHandlerCreated+`data: {"type":"response.output_text.delta","delta":"partial"}`+"\n\n", 0)

	body := rec.Body.String()
	require.Equal(t, 1, upstream.calls(), "body: %q", body)
	require.Contains(t, body, "partial")
	require.Contains(t, body, service.OpenAIUpstreamHTTP2StreamErrorCode)
	require.NotContains(t, body, "answer from second account")
}
