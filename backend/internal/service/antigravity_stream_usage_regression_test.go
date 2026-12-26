//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestAntigravityStreamCumulativeUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stream := strings.Join([]string{
		`data: {"response":{"candidates":[{"content":{"parts":[{"text":"hi"}]}}],"usageMetadata":{"promptTokenCount":100,"cachedContentTokenCount":20}}}`,
		`data: {"response":{"candidates":[{"content":{"parts":[{"text":"!"}]},"finishReason":"STOP"}],"usageMetadata":{"candidatesTokenCount":45}}}`,
		"",
	}, "\n\n")

	t.Run("streamGeminiSSEAsClaude syncs returned usage and message_delta", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader(stream)),
		}
		res, err := streamGeminiSSEAsClaude(c, resp, time.Now(), "gemini-2.5-flash", &config.Config{}, func(string) {}, antigravity.ResponseTransformOptions{})
		require.NoError(t, err)
		require.NotNil(t, res)
		require.Equal(t, 80, res.usage.InputTokens)
		require.Equal(t, 20, res.usage.CacheReadInputTokens)
		require.Equal(t, 45, res.usage.OutputTokens)

		var sawDelta bool
		for _, line := range strings.Split(rec.Body.String(), "\n") {
			if data, ok := extractAnthropicSSEDataLine(line); ok {
				parsed := gjson.Parse(data)
				if parsed.Get("type").String() == "message_delta" {
					sawDelta = true
					require.Equal(t, int64(80), parsed.Get("usage.input_tokens").Int())
					require.Equal(t, int64(20), parsed.Get("usage.cache_read_input_tokens").Int())
					require.Equal(t, int64(45), parsed.Get("usage.output_tokens").Int())
				}
			}
		}
		require.True(t, sawDelta, rec.Body.String())
	})

	t.Run("collectClaudeStreamResponse preserves cumulative usage across partial frames", func(t *testing.T) {
		svc := &AntigravityGatewayService{settingService: &SettingService{cfg: &config.Config{}}}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader(stream)),
		}
		body, res, err := svc.collectClaudeStreamResponse(c, resp, time.Now(), "gemini-2.5-flash")
		require.NoError(t, err)
		require.NotNil(t, res)
		require.Equal(t, 80, res.usage.InputTokens)
		require.Equal(t, 20, res.usage.CacheReadInputTokens)
		require.Equal(t, 45, res.usage.OutputTokens)
		require.JSONEq(t, `{"input_tokens":80,"cache_read_input_tokens":20,"output_tokens":45}`, gjson.GetBytes(body, "usage").Raw)
	})
}

func TestAntigravityStreamUsageAfterStop(t *testing.T) {
	const first = `data: {"response":{"candidates":[{"content":{"parts":[{"text":"hello"}]}}],"usageMetadata":{"promptTokenCount":100,"cachedContentTokenCount":20}}}` + "\n\n"
	const stop = `data: {"response":{"candidates":[{"finishReason":"STOP"}]}}` + "\n\n"
	const tail = `data: {"response":{"usageMetadata":{"candidatesTokenCount":45}}}` + "\n\n"
	const done = "data: [DONE]\n\n"
	const tool = `data: {"response":{"candidates":[{"content":{"parts":[{"functionCall":{"name":"lookup","args":{"n":3}}}]},"finishReason":"STOP"}]}}` + "\n\n"

	t.Run("messages", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			body   string
			output int
			reason string
		}{
			{"late output", first + stop + tail + done, 45, "end_turn"},
			{"no trailer", first + stop, 0, "end_turn"},
			{"implicit finish at EOF", first + tail, 45, "end_turn"},
			{"duplicate stop", first + stop + stop + tail, 45, "end_turn"},
			{"live tool on stop", first + tool + tail, 45, "tool_use"},
			{"preserve original reason", first + strings.Replace(stop, "STOP", "MAX_TOKENS", 1) + tail, 45, "max_tokens"},
			{"explicit zero", first + tail + stop + `data: {"usageMetadata":{"candidatesTokenCount":0}}` + "\n\n", 0, "end_turn"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				c, rec := newAntigravityCompatContext(http.MethodPost, "/v1/messages", nil)
				resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(tc.body))}
				// observeLine runs on the writer goroutine before processing each frame.
				observe := func(line string) {
					if strings.Contains(line, "candidatesTokenCount") {
						require.Contains(t, rec.Body.String(), "hello")
						if tc.reason == "tool_use" {
							require.Contains(t, rec.Body.String(), "lookup")
							require.Contains(t, rec.Body.String(), "input_json_delta")
						}
						require.NotContains(t, rec.Body.String(), "event: message_delta")
						require.NotContains(t, rec.Body.String(), "event: message_stop")
					}
				}
				res, err := streamGeminiSSEAsClaude(c, resp, time.Now(), "claude-sonnet-4-5", &config.Config{}, observe, antigravity.ResponseTransformOptions{})
				require.NoError(t, err)
				require.NotNil(t, res)
				require.NotNil(t, res.usage)
				require.Equal(t, 80, res.usage.InputTokens)
				require.Equal(t, 20, res.usage.CacheReadInputTokens)
				require.Equal(t, tc.output, res.usage.OutputTokens)
				wire := rec.Body.String()
				require.Equal(t, 1, strings.Count(wire, "event: message_delta\n"))
				require.Equal(t, 1, strings.Count(wire, "event: message_stop\n"))
				require.Less(t, strings.Index(wire, "event: message_delta"), strings.Index(wire, "event: message_stop"))
				for _, line := range strings.Split(wire, "\n") {
					if data, ok := extractAnthropicSSEDataLine(line); ok && gjson.Get(data, "type").String() == "message_delta" {
						require.Equal(t, tc.reason, gjson.Get(data, "delta.stop_reason").String())
						require.Equal(t, int64(res.usage.InputTokens), gjson.Get(data, "usage.input_tokens").Int())
						require.Equal(t, int64(res.usage.CacheReadInputTokens), gjson.Get(data, "usage.cache_read_input_tokens").Int())
						require.True(t, gjson.Get(data, "usage.output_tokens").Exists())
						require.Equal(t, int64(res.usage.OutputTokens), gjson.Get(data, "usage.output_tokens").Int())
					}
				}
			})
		}
	})

	for _, tc := range []struct {
		protocol string
		cache    int
	}{
		{"responses", 20}, {"chat", 20}, {"responses", 0}, {"chat", 0},
	} {
		t.Run(tc.protocol+"/cache="+strconv.Itoa(tc.cache), func(t *testing.T) {
			protocol := tc.protocol
			path := "/v1/responses"
			if protocol == "chat" {
				path = "/v1/chat/completions"
			}
			svc := newAntigravityCompatService(config.GatewayConfig{MaxLineSize: defaultMaxLineSize}, nil)
			c, rec := newAntigravityCompatContext(http.MethodPost, path, nil)
			// A terminal frame is followed by metadata only, including a repeated count.
			late := tail
			if tc.cache == 0 {
				late = strings.Replace(tail, `"candidatesTokenCount":45`, `"candidatesTokenCount":45,"cachedContentTokenCount":0`, 1)
			}
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(first + tool + late + tail + done))}
			var res *antigravityStreamResult
			var err error
			if protocol == "chat" {
				res, err = svc.handleChatCompletionsStreamingFromAntigravity(c, resp, time.Now(), "gemini-2.5-flash", true)
			} else {
				res, err = svc.handleResponsesStreamingFromAntigravity(c, resp, time.Now(), "gemini-2.5-flash")
			}
			require.NoError(t, err)
			require.NotNil(t, res)
			require.Equal(t, 100-tc.cache, res.usage.InputTokens)
			require.Equal(t, tc.cache, res.usage.CacheReadInputTokens)
			require.Equal(t, 45, res.usage.OutputTokens)
			wire := rec.Body.String()
			require.Contains(t, wire, "lookup")
			var usageFrames int
			for _, line := range strings.Split(wire, "\n") {
				payload, ok := extractOpenAISSEDataLine(line)
				if !ok || payload == "[DONE]" {
					continue
				}
				data := gjson.Parse(payload)
				if protocol == "chat" {
					if usage := data.Get("usage"); usage.IsObject() {
						usageFrames++
						require.Equal(t, int64(100), usage.Get("prompt_tokens").Int())
						require.Equal(t, int64(tc.cache), usage.Get("prompt_tokens_details.cached_tokens").Int())
						require.Equal(t, int64(45), usage.Get("completion_tokens").Int())
						require.Equal(t, int64(145), usage.Get("total_tokens").Int())
					}
				} else if data.Get("type").String() == "response.completed" {
					usageFrames++
					require.Equal(t, int64(100), data.Get("response.usage.input_tokens").Int())
					require.Equal(t, int64(tc.cache), data.Get("response.usage.input_tokens_details.cached_tokens").Int())
					require.Equal(t, int64(45), data.Get("response.usage.output_tokens").Int())
					require.Equal(t, int64(145), data.Get("response.usage.total_tokens").Int())
				}
			}
			require.Equal(t, 1, usageFrames)
			if protocol == "chat" {
				require.Equal(t, 1, strings.Count(wire, "data: [DONE]"))
				require.Equal(t, 1, strings.Count(wire, `"finish_reason":"tool_calls"`))
			} else {
				require.Equal(t, 1, strings.Count(wire, "event: response.completed"))
			}
		})
	}

	for _, tc := range []struct {
		name       string
		downstream bool
		err        error
	}{
		{"disconnected writer drains late usage", true, nil},
		{"canceled after stop", false, context.Canceled},
		{"deadline after stop", false, context.DeadlineExceeded},
		{"read failure after stop", false, io.ErrUnexpectedEOF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, rec := newAntigravityCompatContext(http.MethodPost, "/v1/messages", nil)
			if tc.downstream {
				c.Writer = &antigravityFailingWriter{ResponseWriter: c.Writer}
			}
			body := first + stop + tail
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
			if tc.err != nil {
				resp.Body = &antigravityCompatErrorReader{data: []byte(body), err: tc.err}
			}
			svc := newAntigravityCompatService(config.GatewayConfig{MaxLineSize: defaultMaxLineSize}, nil)
			res, err := svc.handleClaudeStreamingResponse(c, resp, time.Now(), "claude-sonnet-4-5")
			wire := rec.Body.String()
			if tc.err == io.ErrUnexpectedEOF {
				require.ErrorIs(t, err, tc.err)
				require.Contains(t, wire, "stream_read_error")
			} else {
				require.NoError(t, err)
				require.NotContains(t, wire, "event: error")
			}
			require.NotNil(t, res)
			require.Equal(t, tc.err != io.ErrUnexpectedEOF, res.clientDisconnect)
			require.Equal(t, 80, res.usage.InputTokens)
			require.Equal(t, 20, res.usage.CacheReadInputTokens)
			require.Equal(t, 45, res.usage.OutputTokens)
			require.NotContains(t, wire, "event: message_delta")
			require.NotContains(t, wire, "event: message_stop")
		})
	}

	t.Run("compat read error retains usage and never completes", func(t *testing.T) {
		svc := newAntigravityCompatService(config.GatewayConfig{MaxLineSize: defaultMaxLineSize}, nil)
		c, rec := newAntigravityCompatContext(http.MethodPost, "/v1/responses", nil)
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{},
			Body:       &antigravityCompatErrorReader{data: []byte(first + stop + tail), err: io.ErrUnexpectedEOF},
		}
		res, err := svc.handleResponsesStreamingFromAntigravity(c, resp, time.Now(), "gemini-2.5-flash")
		require.ErrorIs(t, err, io.ErrUnexpectedEOF)
		require.NotNil(t, res)
		require.Equal(t, 80, res.usage.InputTokens)
		require.Equal(t, 20, res.usage.CacheReadInputTokens)
		require.Equal(t, 45, res.usage.OutputTokens)
		require.Contains(t, rec.Body.String(), "stream_read_error")
		require.NotContains(t, rec.Body.String(), "response.completed")
	})
}

func TestAntigravityCacheReadCorrectionOnMessagesWire(t *testing.T) {
	const start = `data: {"response":{"candidates":[{"content":{"parts":[{"text":"hello"}]}}],"usageMetadata":{"promptTokenCount":100,"cachedContentTokenCount":20}}}` + "\n\n"
	const stop = `data: {"response":{"candidates":[{"finishReason":"STOP"}]}}` + "\n\n"
	for _, tc := range []struct {
		name        string
		startCached bool
		cache       string
		wantCached  int
		wantPresent bool
	}{
		{"explicit zero", true, `,"cachedContentTokenCount":0`, 0, true},
		{"absent", true, "", 20, true},
		{"null", true, `,"cachedContentTokenCount":null`, 20, true},
		{"ordinary uncached", false, "", 0, false},
		{"corrected positive", true, `,"cachedContentTokenCount":12`, 12, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := start
			if !tc.startCached {
				first = strings.Replace(first, `,"cachedContentTokenCount":20`, "", 1)
			}
			late := `data: {"response":{"usageMetadata":{"candidatesTokenCount":45` + tc.cache + `}}}`
			c, rec := newAntigravityCompatContext(http.MethodPost, "/v1/messages", nil)
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(first + stop + late))}
			svc := newAntigravityCompatService(config.GatewayConfig{MaxLineSize: defaultMaxLineSize}, nil)
			res, err := svc.handleClaudeStreamingResponse(c, resp, time.Now(), "claude-sonnet-4-5")
			require.NoError(t, err)
			require.NotNil(t, res)
			require.Equal(t, 100-tc.wantCached, res.usage.InputTokens)
			require.Equal(t, tc.wantCached, res.usage.CacheReadInputTokens)
			require.Equal(t, 45, res.usage.OutputTokens)

			// Apply each field only when it occurs, just as an SSE client would.
			var merged ClaudeUsage
			var starts, deltas, stops int
			for _, line := range strings.Split(rec.Body.String(), "\n") {
				data, ok := extractAnthropicSSEDataLine(line)
				if !ok {
					continue
				}
				event := gjson.Parse(data)
				var usage gjson.Result
				switch event.Get("type").String() {
				case "message_start":
					starts++
					usage = event.Get("message.usage")
					if tc.startCached {
						require.Equal(t, int64(20), usage.Get("cache_read_input_tokens").Int())
					}
				case "message_delta":
					deltas++
					usage = event.Get("usage")
					cached := usage.Get("cache_read_input_tokens")
					require.Equal(t, tc.wantPresent, cached.Exists())
					if tc.wantPresent {
						require.Equal(t, gjson.Number, cached.Type)
					}
				case "message_stop":
					stops++
				default:
					continue
				}
				if n := usage.Get("input_tokens"); n.Exists() {
					merged.InputTokens = int(n.Int())
				}
				if n := usage.Get("cache_read_input_tokens"); n.Exists() {
					merged.CacheReadInputTokens = int(n.Int())
				}
				if n := usage.Get("output_tokens"); n.Exists() {
					merged.OutputTokens = int(n.Int())
				}
			}
			require.Equal(t, []int{1, 1, 1}, []int{starts, deltas, stops})
			require.Equal(t, *res.usage, merged)
		})
	}
}

func TestAntigravityDeferredRefusalSurvivesInterruptedStream(t *testing.T) {
	const text = `data: {"response":{"candidates":[{"content":{"parts":[{"text":"hello"}]}}],"usageMetadata":{"promptTokenCount":100,"cachedContentTokenCount":20}}}` + "\n\n"
	const refusal = `data: {"response":{"candidates":[{"finishReason":"SAFETY"}]}}` + "\n\n"
	const trailer = `data: {"response":{"usageMetadata":{"candidatesTokenCount":45}}}` + "\n\n"
	const claude = "claude-sonnet-4-5"
	for _, tc := range []struct {
		name   string
		path   string
		model  string
		body   string
		err    error
		marked bool
	}{
		{"chat cancellation", "/v1/chat/completions", claude, text + refusal + trailer, context.Canceled, true},
		{"responses cancellation", "/v1/responses", claude, text + refusal + trailer, context.Canceled, true},
		{"messages deadline", "/v1/messages", claude, text + refusal + trailer, context.DeadlineExceeded, true},
		{"responses read failure", "/v1/responses", claude, text + refusal + trailer, io.ErrUnexpectedEOF, true},
		{"messages normal EOF", "/v1/messages", claude, text + refusal + trailer, nil, true},
		{"other family", "/v1/chat/completions", "gemini-2.5-flash", text + refusal + trailer, context.Canceled, false},
		{"ordinary stop", "/v1/responses", claude, text + strings.Replace(refusal, "SAFETY", "STOP", 1) + trailer, context.Canceled, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := newAntigravityCompatService(config.GatewayConfig{MaxLineSize: defaultMaxLineSize}, nil)
			c, rec := newAntigravityCompatContext(http.MethodPost, tc.path, nil)
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(tc.body))}
			if tc.err != nil {
				resp.Body = &antigravityCompatErrorReader{data: []byte(tc.body), err: tc.err}
			}
			var result *antigravityStreamResult
			var err error
			switch tc.path {
			case "/v1/messages":
				result, err = svc.handleClaudeStreamingResponse(c, resp, time.Now(), tc.model)
			case "/v1/chat/completions":
				result, err = svc.handleChatCompletionsStreamingFromAntigravity(c, resp, time.Now(), tc.model, true)
			case "/v1/responses":
				result, err = svc.handleResponsesStreamingFromAntigravity(c, resp, time.Now(), tc.model)
			}
			wire := rec.Body.String()
			require.Contains(t, wire, "hello")
			if tc.err == io.ErrUnexpectedEOF {
				require.ErrorIs(t, err, tc.err)
				require.Contains(t, wire, "stream_read_error")
			} else {
				require.NoError(t, err)
			}
			require.NotNil(t, result)
			require.Equal(t, tc.err == context.Canceled || tc.err == context.DeadlineExceeded, result.clientDisconnect)
			require.Equal(t, 45, result.usage.OutputTokens)
			if tc.err != nil {
				for _, event := range []string{"event: message_stop", "event: message_delta", "response.completed", "response.incomplete", "data: [DONE]", `"finish_reason":"`} {
					require.NotContains(t, wire, event)
				}
			} else {
				require.Equal(t, 1, strings.Count(wire, "event: message_stop"))
				require.Equal(t, 1, strings.Count(wire, `"stop_reason":"refusal"`))
			}
			mark := GetOpsCyberPolicy(c)
			if !tc.marked {
				require.Nil(t, mark)
				return
			}
			require.NotNil(t, mark)
			require.Equal(t, ContentModerationActionClaudeSafeguard, mark.Action)
			require.Equal(t, "refusal", mark.Code)
			require.Equal(t, PlatformAntigravity, mark.Provider)
			require.Equal(t, 100, mark.UpstreamInTok)
			require.Equal(t, 45, mark.UpstreamOutTok)
		})
	}
}

func readCompatRefusalStream(path, stream string) (*gin.Context, string, *antigravityStreamResult, error) {
	svc := newAntigravityCompatService(config.GatewayConfig{}, nil)
	c, rec := newAntigravityCompatContext(http.MethodPost, path, nil)
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(stream))}
	var result *antigravityStreamResult
	var err error
	if path == "/v1/responses" {
		result, err = svc.handleResponsesStreamingFromAntigravity(c, resp, time.Now(), "claude-sonnet-4-5")
	} else {
		result, err = svc.handleChatCompletionsStreamingFromAntigravity(c, resp, time.Now(), "claude-sonnet-4-5", true)
	}
	return c, rec.Body.String(), result, err
}

func TestAntigravityCompatRefusalUsageMatchesFinalCounters(t *testing.T) {
	const start = `data: {"response":{"candidates":[{"content":{"parts":[{"text":"partial"}]}}],"usageMetadata":{"promptTokenCount":100,"cachedContentTokenCount":20}}}` + "\n\n"
	const refusal = `data: {"response":{"candidates":[{"finishReason":"SAFETY"}]}}` + "\n\n"
	for _, path := range []string{"/v1/chat/completions", "/v1/responses"} {
		for _, tc := range []struct {
			name  string
			last  string
			cache int
		}{
			{"explicit zero", `,"cachedContentTokenCount":0`, 0},
			{"omitted", "", 20},
		} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				stream := start + refusal + `data: {"response":{"usageMetadata":{"candidatesTokenCount":45` + tc.last + `}}}` + "\n\n"
				c, wire, result, err := readCompatRefusalStream(path, stream)
				require.NoError(t, err)
				require.NotNil(t, result)
				require.Contains(t, wire, "partial")
				require.Equal(t, 100-tc.cache, result.usage.InputTokens)
				require.Equal(t, tc.cache, result.usage.CacheReadInputTokens)
				require.Equal(t, 45, result.usage.OutputTokens)
				mark := GetOpsCyberPolicy(c)
				require.NotNil(t, mark)
				require.Equal(t, 100, mark.UpstreamInTok)
				require.Equal(t, 45, mark.UpstreamOutTok)
			})
		}
	}
}

func TestAntigravityCompatEmptyStreamWithoutUsage(t *testing.T) {
	for _, path := range []string{"/v1/chat/completions", "/v1/responses"} {
		for _, tc := range []struct {
			name  string
			frame string
		}{
			{"ordinary empty", ""},
			{"refusal without counters", `data: {"response":{"candidates":[{"finishReason":"SAFETY"}]}}` + "\n\n"},
		} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				c, wire, result, err := readCompatRefusalStream(path, tc.frame+"data: [DONE]\n\n")
				var retry *UpstreamFailoverError
				require.ErrorAs(t, err, &retry)
				require.True(t, retry.RetryableOnSameAccount)
				require.Equal(t, http.StatusBadGateway, retry.StatusCode)
				require.Nil(t, result)
				require.Empty(t, wire)
				mark := GetOpsCyberPolicy(c)
				if tc.frame == "" {
					require.Nil(t, mark)
					return
				}
				require.NotNil(t, mark)
				require.Equal(t, "refusal", mark.Code)
				require.Zero(t, mark.UpstreamInTok)
				require.Zero(t, mark.UpstreamOutTok)
			})
		}
	}
}
