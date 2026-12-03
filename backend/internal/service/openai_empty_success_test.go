//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

const emptySuccessTestReason = GatewayFailureReason("openai_responses_empty_success")

// Drive the actual old HTTP streaming consumers, not a new predicate.
func runEmptySuccessTestStream(t *testing.T, lane string, body io.ReadCloser, account *Account, path string, nativeCompaction ...bool) (OpenAIUsage, error, *httptest.ResponseRecorder) {
	t.Helper()
	return runEmptySuccessTestStreamWithContext(t, context.Background(), lane, body, account, path, nativeCompaction...)
}

func runEmptySuccessTestStreamWithContext(t *testing.T, ctx context.Context, lane string, body io.ReadCloser, account *Account, path string, nativeCompaction ...bool) (OpenAIUsage, error, *httptest.ResponseRecorder) {
	t.Helper()
	cfg := &config.Config{}
	if lane == "native_async" {
		cfg.Gateway.StreamDataIntervalTimeout = 5
		cfg.Gateway.OpenAIFirstOutputTimeoutSeconds = 5
	}
	svc := &OpenAIGatewayService{cfg: cfg, toolCorrector: NewCodexToolCorrector()}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, path, nil).WithContext(ctx)
	if lane == "native_ws" {
		SetOpenAIClientTransport(c, OpenAIClientTransportWS)
	}
	if len(nativeCompaction) > 0 && nativeCompaction[0] {
		MarkOpenAINativeCompactionV2(c)
	}
	defer body.Close()
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: body}
	if lane == "passthrough" {
		result, err := svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, account, time.Now(), "gpt-5.1", "gpt-5.1")
		if result != nil && result.usage != nil {
			return *result.usage, err, rec
		}
		return OpenAIUsage{}, err, rec
	}
	result, err := svc.handleStreamingResponse(c.Request.Context(), resp, c, account, time.Now(), "gpt-5.1", "gpt-5.1")
	if result != nil && result.usage != nil {
		return *result.usage, err, rec
	}
	return OpenAIUsage{}, err, rec
}

func TestOpenAIResponsesEmptySuccessIsFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, lane := range []string{"native_sync", "native_async", "passthrough"} {
		t.Run(lane, func(t *testing.T) {
			for _, tc := range []struct{ name, wire string }{
				{"done", "data: [DONE]\n\n"},
				{"metadata_then_done", "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"status\":\"in_progress\"}}\n\ndata: [DONE]\n\n"},
				{"zero_completed_crlf", "event: response.completed\r\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"status\":\"completed\",\"output\":[],\"usage\":{\"input_tokens\":0,\"output_tokens\":0,\"total_tokens\":0}}}\r\n\r\n"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					a := newOpenAIImageGenerationControlTestAccount()
					usage, err, rec := runEmptySuccessTestStream(t, lane, io.NopCloser(strings.NewReader(tc.wire)), a, "/v1/responses")
					var failure *UpstreamFailoverError
					require.ErrorAs(t, err, &failure)
					require.Equal(t, emptySuccessTestReason, failure.Reason)
					require.Equal(t, http.StatusBadGateway, failure.StatusCode)
					require.Equal(t, NextAccountStop, failure.NextAccountAction)
					require.False(t, failure.RetryableOnSameAccount)
					require.False(t, failure.SafeToFailoverAfterWrite)
					require.False(t, openAIUsageHasTokens(&usage))
					require.Empty(t, rec.Body.String())
				})
			}
		})
	}
}

type emptySuccessChunkReader struct {
	chunks []string
	reads  int
}

func (r *emptySuccessChunkReader) Read(p []byte) (int, error) {
	r.reads++
	if len(r.chunks) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.chunks[0])
	r.chunks[0] = r.chunks[0][n:]
	if r.chunks[0] == "" {
		r.chunks = r.chunks[1:]
	}
	return n, nil
}

func TestOpenAIResponsesEmptySuccessPreservesUncertainAndRegularEvents(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const done = "data: [DONE]\n\n"
	const zeroCompleted = "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[],\"usage\":{\"input_tokens\":0,\"output_tokens\":0}}}\n\n"
	const realOutput = "data: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\n"
	const realUsage = "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":11,\"output_tokens\":3}}}\n\n"
	for _, lane := range []string{"native_sync", "native_async", "passthrough"} {
		for _, tc := range []struct {
			name             string
			wire             string
			chunks           []string
			wrapped          bool
			path             string
			accountType      string
			wantText         string
			wantInput        int
			legacyFailover   bool
			nativeCompaction bool
		}{
			{name: "actual_text", wire: realOutput + zeroCompleted, wantText: "hello"},
			{name: "tool_arguments", wire: "data: {\"type\":\"response.function_call_arguments.delta\",\"delta\":\"{}\"}\n\n" + zeroCompleted},
			{name: "reasoning", wire: "data: {\"type\":\"response.reasoning_summary_text.delta\",\"delta\":\"reason\"}\n\n" + zeroCompleted},
			{name: "refusal", wire: "data: {\"type\":\"response.refusal.delta\",\"delta\":\"declined\"}\n\n" + zeroCompleted},
			{name: "nonzero_detail", wire: "data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":0,\"output_tokens\":0,\"output_tokens_details\":{\"image_tokens\":4}}}}\n\n"},
			{name: "actual_usage", wire: realUsage + done, wantInput: 11},
			{name: "progressive_usage", wire: "data: {\"type\":\"response.in_progress\",\"response\":{\"status\":\"in_progress\",\"usage\":{\"input_tokens\":7,\"output_tokens\":1}}}\n\n" + done, wantInput: 7},
			{name: "unknown_marker", wire: "data: {\"type\":\"unknown\"}\n\n" + done},
			{name: "upstream_keepalive", wire: "event: keepalive\ndata: {\"type\":\"keepalive\",\"content\":\"unknown\"}\n\n" + done},
			{name: "conflicting_event", wire: "event: response.created\n" + zeroCompleted},
			{name: "duplicate_key", wire: "data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":3,\"input_tokens\":0,\"output_tokens\":0}}}\n\n"},
			{name: "unknown_usage", wire: "data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":0,\"output_tokens\":0,\"vendor_count\":20}}}\n\n"},
			{name: "nonzero_nested", wire: "data: {\"type\":\"response.completed\",\"usage\":{\"input_tokens\":0,\"output_tokens\":0},\"response\":{\"usage\":{\"input_tokens\":5,\"output_tokens\":0}}}\n\n"},
			{name: "multi_data", wire: "data: [DONE]\n" + realOutput},
			{name: "multi_event", wire: "event: response.completed\nevent: response.completed\n" + zeroCompleted},
			{name: "concatenated_json", wire: "data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":0,\"output_tokens\":0}}}{\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\n"},
			{name: "missing_blank", wire: "data: [DONE]"},
			{name: "fragmented_blank", chunks: []string{"data: [DONE]\n", "\n"}},
			{name: "fragmented_crlf", chunks: []string{"data: [DONE]\r\n\r", "\n"}},
			{name: "wrapped_eof", wire: "data: [DONE]", wrapped: true},
			{name: "wrapped_concat", wire: "data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":0,\"output_tokens\":0}}}{\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\n", wrapped: true},
			{name: "compact", wire: done, path: "/v1/responses/compact"},
			{name: "native_compaction_v2", wire: done, nativeCompaction: true},
			{name: "oauth", wire: done, accountType: AccountTypeOAuth},
			{name: "old_empty_completed", wire: "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n", legacyFailover: true},
		} {
			t.Run(lane+"/"+tc.name, func(t *testing.T) {
				var reader io.Reader = strings.NewReader(tc.wire)
				if tc.chunks != nil {
					reader = &emptySuccessChunkReader{chunks: append([]string(nil), tc.chunks...)}
				}
				var body io.ReadCloser = io.NopCloser(reader)
				if tc.wrapped {
					body = newResponsesClientToolStreamBody(body, apicompat.ResponsesClientToolMapping{}, defaultMaxLineSize, &config.Config{})
				}
				a := newOpenAIImageGenerationControlTestAccount()
				if tc.accountType != "" {
					a.Type = tc.accountType
				}
				path := tc.path
				if path == "" {
					path = "/v1/responses"
				}
				usage, err, rec := runEmptySuccessTestStream(t, lane, body, a, path, tc.nativeCompaction)
				var failure *UpstreamFailoverError
				if tc.legacyFailover {
					require.ErrorAs(t, err, &failure)
					require.True(t, failure.ShouldRetryNextAccount(), "old empty-completion protection unchanged")
				} else {
					require.NoError(t, err, "uncertain responses retain the original success behavior")
				}
				if tc.wantText != "" {
					require.Contains(t, rec.Body.String(), tc.wantText)
				}
				if tc.wantInput != 0 {
					require.Equal(t, tc.wantInput, usage.InputTokens)
				}
			})
		}
	}
}

func TestForwardedChatUsageRetainsPositiveMeterAndBillsOnce(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name, early, terminal string
		want                  OpenAIUsage
	}{
		{"progressive_then_zero", "data: {\"type\":\"response.in_progress\",\"usage\":{\"input_tokens\":17,\"output_tokens\":5,\"input_tokens_details\":{\"cached_tokens\":3}}}\n\n", `{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":0,"output_tokens":0}}}`, OpenAIUsage{InputTokens: 17, OutputTokens: 5, CacheReadInputTokens: 3}},
		{"top_positive_nested_zero", "", `{"type":"response.completed","usage":{"prompt_tokens":30,"completion_tokens":7},"response":{"status":"completed","usage":{"input_tokens":0,"output_tokens":0}}}`, OpenAIUsage{InputTokens: 30, OutputTokens: 7}},
		{"terminal_missing", "data: {\"type\":\"response.in_progress\",\"usage\":{\"input_tokens\":17,\"output_tokens\":5,\"input_tokens_details\":{\"cached_tokens\":3}}}\n\n", `{"type":"response.completed","response":{"status":"completed"}}`, OpenAIUsage{InputTokens: 17, OutputTokens: 5, CacheReadInputTokens: 3}},
		{"terminal_normal", "data: {\"type\":\"response.in_progress\",\"usage\":{\"input_tokens\":17,\"output_tokens\":5}}\n\n", `{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":20,"output_tokens":8,"input_tokens_details":{"cached_tokens":4}}}}`, OpenAIUsage{InputTokens: 20, OutputTokens: 8, CacheReadInputTokens: 4}},
		{"nothing_reported", "", `{"type":"response.completed","response":{"status":"completed"}}`, OpenAIUsage{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logRepo := &openAIRecordUsageLogRepoStub{inserted: true}
			billingRepo := &openAIRecordUsageBillingRepoStub{result: &UsageBillingApplyResult{Applied: true}}
			svc := newOpenAIRecordUsageServiceWithBillingRepoForTest(logRepo, billingRepo, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{}, nil)
			svc.cfg.Default.RateMultiplier = 1
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			account := newOpenAIImageGenerationControlTestAccount()
			wire := "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_usage\",\"status\":\"in_progress\"}}\n\n" + tc.early + "data: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\ndata: " + tc.terminal + "\n\n"
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}, "X-Request-Id": {"usage-replay"}}, Body: io.NopCloser(strings.NewReader(wire))}
			result, err := svc.handleChatStreamingResponse(resp, c, account, "gpt-5.1", "gpt-5.1", "gpt-5.1", time.Now(), 0)
			require.NoError(t, err)
			require.NotNil(t, result)
			require.Equal(t, tc.want, result.Usage)
			require.Contains(t, rec.Body.String(), "ok")
			require.Contains(t, rec.Body.String(), "[DONE]")
			err = svc.RecordUsage(context.Background(), &OpenAIRecordUsageInput{
				Result: result, APIKey: &APIKey{ID: 1000}, User: &User{ID: 2000}, Account: account,
			})
			require.NoError(t, err)
			require.Equal(t, 1, billingRepo.calls)
			require.Equal(t, 1, logRepo.calls)
			cost := expectedOpenAICost(t, svc, "gpt-5.1", tc.want, 1)
			require.InDelta(t, cost.ActualCost, billingRepo.lastCmd.BalanceCost, 1e-12)
			require.InDelta(t, cost.TotalCost, logRepo.lastLog.TotalCost, 1e-12)
			require.Equal(t, tc.want.OutputTokens, logRepo.lastLog.OutputTokens)
			require.Equal(t, tc.want.CacheReadInputTokens, logRepo.lastLog.CacheReadTokens)
			if openAIUsageHasTokens(&tc.want) {
				require.Positive(t, billingRepo.lastCmd.BalanceCost)
			}
		})
	}
}

func TestEmptySuccessScannerNeverReadsAhead(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name        string
		chunks      []string
		wantFailure bool
		maxReads    int
	}{
		{"complete_lf", []string{"data: [DONE]\n\n", "unexpected later line\n"}, true, 1},
		{"complete_crlf", []string{"data: [DONE]\r\n\r\n", "unexpected later line\n"}, true, 1},
		{"split_lf", []string{"data: [DONE]\n", "\n"}, false, 2},
		{"split_crlf", []string{"data: [DONE]\r\n\r", "\n"}, false, 2},
		{"next_data", []string{"data: [DONE]\ndata: surprise\n\n"}, false, 1},
		{"next_event", []string{"data: [DONE]\nevent: response.output_text.delta\n\n"}, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rd := &emptySuccessChunkReader{chunks: append([]string(nil), tc.chunks...)}
			_, err, rec := runEmptySuccessTestStream(t, "native_sync", io.NopCloser(rd), newOpenAIImageGenerationControlTestAccount(), "/v1/responses")
			if tc.wantFailure {
				var failure *UpstreamFailoverError
				require.ErrorAs(t, err, &failure)
				require.Equal(t, emptySuccessTestReason, failure.Reason)
				require.Empty(t, rec.Body.String())
			} else {
				require.NoError(t, err)
				require.Contains(t, rec.Body.String(), "[DONE]")
			}
			require.LessOrEqual(t, rd.reads, tc.maxReads, "classification must not consume later upstream tokens")
		})
	}
}

func TestChatMissingUsageObservationOnlyForExistingSample(t *testing.T) {
	gin.SetMode(gin.TestMode)
	// Sequential test: do not copy the active atomic sampler. Bypass its
	// previous minute for each independent sample, then restore its timestamp.
	last := openAIMissingUsageSampler.lastLog.Load()
	t.Cleanup(func() { openAIMissingUsageSampler.lastLog.Store(last) })
	for _, tc := range []struct {
		name, extra, terminal            string
		marker, object, decode, positive bool
	}{
		{"missing", "", `{"type":"response.completed","response":{"status":"completed"}}`, false, false, false, false},
		{"zero", "", `{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":0,"output_tokens":0}}}`, true, true, false, false},
		{"unknown_object_fields", "", `{"type":"response.completed","response":{"status":"completed","usage":{"vendor_tokens":42}}}`, true, true, false, false},
		{"unknown_path", "", `{"type":"response.completed","response":{"status":"completed"},"other":{"usage":{"input_tokens":42}}}`, true, false, false, false},
		{"decode_failed", "data: {invalid\n\n", `{"type":"response.completed","response":{"status":"completed"}}`, false, false, true, false},
		{"positive", "", `{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":3,"output_tokens":2}}}`, true, true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			openAIMissingUsageSampler.lastLog.Store(0)
			core, logs := observer.New(zap.WarnLevel)
			ctx := logger.IntoContext(context.Background(), zap.New(core))
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil).WithContext(ctx)
			svc := &OpenAIGatewayService{cfg: &config.Config{}}
			wire := "data: {\"type\":\"response.output_text.delta\",\"delta\":\"synthetic-content\"}\n\n" + tc.extra + "data: " + tc.terminal + "\n\n"
			resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(wire))}
			result, err := svc.handleChatStreamingResponse(resp, c, newOpenAIImageGenerationControlTestAccount(), "gpt-5.1", "gpt-5.1", "gpt-5.1", time.Now(), 0)
			require.NoError(t, err)
			require.NotNil(t, result)
			matches := logs.FilterMessage("openai_usage.success_missing_usage").All()
			if tc.positive {
				require.Empty(t, matches)
				return
			}
			require.Len(t, matches, 1)
			fields := matches[0].ContextMap()
			require.Equal(t, tc.marker, fields["usage_marker_seen"])
			require.Equal(t, tc.object, fields["usage_object_seen"])
			require.Equal(t, false, fields["usage_positive_seen"])
			require.Equal(t, tc.decode, fields["event_decode_failed"])
			keys := make([]string, 0, len(fields))
			for key := range fields {
				keys = append(keys, key)
			}
			require.ElementsMatch(t, []string{
				"component", "account_id", "account_type", "inbound_endpoint", "upstream_request_id",
				"upstream_status_code", "terminal_event", "client_disconnected", "missing_usage_total", "suppressed_since_last",
				"usage_marker_seen", "usage_object_seen", "usage_positive_seen", "event_decode_failed",
			}, keys)
			for _, field := range fields {
				require.NotEqual(t, "synthetic-content", field)
			}
		})
	}
}

// Exercise the existing native stream consumer and its sampled warning. Only
// synthetic output is used; no upstream requests or billing writes are needed.
func TestNativeResponsesMissingUsageObservation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	last := openAIMissingUsageSampler.lastLog.Load()
	total := openAIMissingUsageSampler.total.Load()
	suppressed := openAIMissingUsageSampler.suppressed.Load()
	t.Cleanup(func() {
		openAIMissingUsageSampler.lastLog.Store(last)
		openAIMissingUsageSampler.total.Store(total)
		openAIMissingUsageSampler.suppressed.Store(suppressed)
	})
	const text = "data: {\"type\":\"response.output_text.delta\",\"delta\":\"synthetic-content\"}\n\n"
	const prefix = "data: {\"type\":\"response.created\",\"response\":{\"created_at\":1,\"usage\":null}}\n\n"
	const structure = "data: {\"type\":\"unknown\"}\n\n"
	const done = "data: [DONE]\n\n"
	const invalidUsageLine = "data: {\"usage\":\n"
	const invalidWithoutMarker = "data: {incomplete\n\n"
	completed := func(usage string) string {
		// Already carries a timestamp and complete output, so the existing
		// terminal reconstruction/stamping does not change the wire.
		return "data: {\"type\":\"response.completed\",\"response\":{\"created_at\":1,\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"synthetic-content\"}]}]" + usage + "}}\n"
	}
	const zero = ",\"usage\":{\"input_tokens\":0,\"output_tokens\":0}"
	const actual = ",\"usage\":{\"input_tokens\":11,\"output_tokens\":3}"
	unknownPath := strings.TrimSuffix(completed(""), "}\n") + ",\"extra\":{\"usage\":{\"vendor_tokens\":42}}}\n"
	for _, tc := range []struct {
		name, wire, terminal                                              string
		marker, object, invalid                                           bool
		completedSeen, completedMarker, completedObject, completedInvalid bool
		semantic, visible                                                 bool
		wantInput, wantOutput                                             int
		wantWire                                                          string
	}{
		{name: "prefix_only", semantic: true, wire: prefix + text + completed("") + "\n", terminal: "response.completed", marker: true, completedSeen: true, visible: true},
		{name: "no_usage", semantic: true, wire: text + completed("") + "\n", terminal: "response.completed", completedSeen: true, visible: true},
		{name: "zero", semantic: true, wire: text + completed(zero) + "\n", terminal: "response.completed", marker: true, object: true, completedSeen: true, completedMarker: true, completedObject: true, visible: true},
		{name: "empty_object", semantic: true, wire: text + completed(",\"usage\":{}") + "\n", terminal: "response.completed", marker: true, object: true, completedSeen: true, completedMarker: true, completedObject: true, visible: true},
		{name: "unknown_fields", semantic: true, wire: text + completed(",\"usage\":{\"vendor_tokens\":42}") + "\n", terminal: "response.completed", marker: true, object: true, completedSeen: true, completedMarker: true, completedObject: true, visible: true},
		{name: "unknown_path", semantic: true, wire: text + unknownPath + "\n", terminal: "response.completed", marker: true, completedSeen: true, completedMarker: true, visible: true},
		{name: "invalid_with_event_type", semantic: true, wire: text + "event: response.completed\n" + invalidUsageLine + completed("") + "\n", terminal: "response.completed", marker: true, invalid: true, completedSeen: true, completedMarker: true, completedInvalid: true, visible: true},
		{name: "invalid_without_event_type", semantic: true, wire: text + invalidUsageLine + completed("") + "\n", terminal: "response.completed", marker: true, invalid: true, completedSeen: true, visible: true},
		{name: "invalid_without_marker", semantic: true, wire: text + invalidWithoutMarker + completed("") + "\n", terminal: "response.completed", completedSeen: true, visible: true},
		{name: "only_done", semantic: true, wire: text + done, terminal: "[DONE]", visible: true},
		{name: "structure_without_visible_content", semantic: true, wire: structure + done, terminal: "[DONE]"},
		{name: "processed_done_keeps_completed", semantic: true, wire: text + completed(zero) + done, terminal: "[DONE]", marker: true, object: true, completedSeen: true, completedMarker: true, completedObject: true, visible: true, wantWire: text + completed(zero) + done},
		{name: "full_completed_ends_as_before", semantic: true, wire: text + completed(zero) + "\n" + done, terminal: "response.completed", marker: true, object: true, completedSeen: true, completedMarker: true, completedObject: true, visible: true, wantWire: text + completed(zero) + "\n"},
		{name: "terminal_only_done_type", wire: strings.Replace(completed(zero), "response.completed", "response.done", 1) + "\n", terminal: "response.done", marker: true, object: true, completedSeen: true, completedMarker: true, completedObject: true, semantic: false, visible: true},
		{name: "positive", semantic: true, wire: text + completed(actual) + "\n", visible: true, wantInput: 11, wantOutput: 3, wantWire: text + completed(actual) + "\n"},
		{name: "retain_progressive_usage", semantic: true, wire: text + "data: {\"type\":\"response.in_progress\",\"response\":{\"created_at\":1,\"usage\":{\"input_tokens\":11,\"output_tokens\":3}}}\n\n" + completed(zero) + "\n", visible: true, wantInput: 11, wantOutput: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			openAIMissingUsageSampler.lastLog.Store(0)
			core, logs := observer.New(zap.WarnLevel)
			ctx := logger.IntoContext(context.Background(), zap.New(core))
			usage, err, rec := runEmptySuccessTestStreamWithContext(t, ctx, "native_sync", io.NopCloser(strings.NewReader(tc.wire)), newOpenAIImageGenerationControlTestAccount(), "/responses")
			require.NoError(t, err)
			require.Equal(t, tc.wantInput, usage.InputTokens)
			require.Equal(t, tc.wantOutput, usage.OutputTokens)
			if tc.wantWire != "" {
				require.Equal(t, tc.wantWire, rec.Body.String())
			}
			matches := logs.FilterMessage("openai_usage.success_missing_usage").All()
			if tc.wantInput > 0 || tc.wantOutput > 0 {
				require.Empty(t, matches)
				return
			}
			require.False(t, openAIUsageHasTokens(&usage))
			require.Len(t, matches, 1)
			fields := matches[0].ContextMap()
			require.Equal(t, tc.terminal, fields["terminal_event"])
			for key, want := range map[string]bool{
				"parsed_usage_marker_seen":                  tc.marker,
				"parsed_usage_object_seen":                  tc.object,
				"parsed_usage_positive_seen":                false,
				"parsed_usage_frame_json_invalid":           tc.invalid,
				"parsed_completed_frame_seen":               tc.completedSeen,
				"parsed_completed_usage_marker_seen":        tc.completedMarker,
				"parsed_completed_usage_object_seen":        tc.completedObject,
				"parsed_completed_usage_frame_json_invalid": tc.completedInvalid,
				"parsed_semantic_output_seen":               tc.semantic,
				"parsed_visible_output_seen":                tc.visible,
			} {
				require.Equal(t, want, fields[key], key)
			}
			require.NotContains(t, fields, "event_decode_failed")
			require.NotContains(t, fields, "usage_marker_seen")
			require.NotContains(t, fields, "parsed_completed_usage_positive_seen")
			for _, field := range fields {
				require.NotEqual(t, "synthetic-content", field)
			}
		})
	}
	t.Run("failure_retains_usage_without_success_log", func(t *testing.T) {
		openAIMissingUsageSampler.lastLog.Store(0)
		core, logs := observer.New(zap.WarnLevel)
		ctx := logger.IntoContext(context.Background(), zap.New(core))
		const failure = "data: {\"type\":\"response.failed\",\"response\":{\"created_at\":1,\"error\":{\"code\":\"invalid_request_error\",\"message\":\"synthetic failed response\"},\"usage\":{\"input_tokens\":7,\"output_tokens\":0}}}\n\n"
		usage, err, _ := runEmptySuccessTestStreamWithContext(t, ctx, "native_sync", io.NopCloser(strings.NewReader(text+failure)), newOpenAIImageGenerationControlTestAccount(), "/v1/responses")
		require.Error(t, err)
		require.Equal(t, 7, usage.InputTokens)
		require.Empty(t, logs.FilterMessage("openai_usage.success_missing_usage").All())
	})
	t.Run("existing_sampling", func(t *testing.T) {
		openAIMissingUsageSampler.lastLog.Store(0)
		core, logs := observer.New(zap.WarnLevel)
		ctx := logger.IntoContext(context.Background(), zap.New(core))
		for i := 0; i < 2; i++ {
			_, err, _ := runEmptySuccessTestStreamWithContext(t, ctx, "native_sync", io.NopCloser(strings.NewReader(text+completed(zero)+"\n")), newOpenAIImageGenerationControlTestAccount(), "/v1/responses")
			require.NoError(t, err)
		}
		require.Len(t, logs.FilterMessage("openai_usage.success_missing_usage").All(), 1)
	})
	t.Run("other_paths_keep_old_log", func(t *testing.T) {
		for _, tc := range []struct {
			lane, path, accountType string
			compact                 bool
		}{
			{lane: "passthrough", path: "/v1/responses"},
			{lane: "native_sync", path: "/v1/responses/compact"},
			{lane: "native_sync", path: "/v1/responses", compact: true},
			{lane: "native_ws", path: "/v1/responses"},
			{lane: "native_sync", path: "/v1/responses", accountType: AccountTypeOAuth},
		} {
			openAIMissingUsageSampler.lastLog.Store(0)
			core, logs := observer.New(zap.WarnLevel)
			ctx := logger.IntoContext(context.Background(), zap.New(core))
			a := newOpenAIImageGenerationControlTestAccount()
			if tc.accountType != "" {
				a.Type = tc.accountType
			}
			_, err, _ := runEmptySuccessTestStreamWithContext(t, ctx, tc.lane, io.NopCloser(strings.NewReader(text+completed(zero)+"\n")), a, tc.path, tc.compact)
			require.NoError(t, err)
			matches := logs.FilterMessage("openai_usage.success_missing_usage").All()
			require.Len(t, matches, 1)
			for key := range matches[0].ContextMap() {
				require.False(t, strings.HasPrefix(key, "parsed_"), key)
			}
		}
	})
}

func TestConfirmedEmptySuccessExcludesOnlyNewHealthFailure(t *testing.T) {
	a := newOpenAIImageGenerationControlTestAccount()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	_, _, newEligible := classifyOpenAIAPIKeyHealthFailure(&UpstreamFailoverError{StatusCode: http.StatusBadGateway, Reason: emptySuccessTestReason, NextAccountAction: NextAccountStop})
	require.False(t, newEligible)
	_, _, oldEligible := classifyOpenAIAPIKeyHealthFailure(newOpenAIResponsesEmptyCompletedFailoverError(c, a, "rid"))
	require.True(t, oldEligible)
}

func TestEmptySuccessOpsEventDoesNotLoadErrorRules(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	// No repo/cache installed: attempting to refresh the cold rule service
	// would be invalid. The new dedicated gateway error must not use it.
	BindErrorPassthroughService(c, &ErrorPassthroughService{})
	require.NotPanics(t, func() {
		appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
			Platform: PlatformOpenAI, UpstreamStatusCode: http.StatusOK,
			Reason: string(emptySuccessTestReason), Kind: "stream_failed", Message: "upstream HTTP 200; empty terminal",
		})
	})
	raw, ok := c.Get(OpsUpstreamErrorsKey)
	require.True(t, ok)
	events, ok := raw.([]*OpsUpstreamErrorEvent)
	require.True(t, ok)
	require.Len(t, events, 1)
	require.Equal(t, http.StatusOK, events[0].UpstreamStatusCode)
	require.False(t, events[0].SkipMonitoring)
}
