//go:build unit

package handler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/model"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const nativeHTTP2FailureFrame = "event: error\ndata: " + `{"type":"error","sequence_number":0,"code":"upstream_http2_stream_error","message":"Upstream HTTP/2 stream failed","param":null}` + "\n\n"

func TestOpenAIResponsesHTTP2StreamErrorBeforeOutputFailover(t *testing.T) {
	gin.SetMode(gin.TestMode)
	first := "event: response.created\ndata: " + `{"type":"response.created","response":{"id":"resp_failed","object":"response","model":"gpt-5.4","status":"in_progress","output":[]}}` + "\n\n" +
		"event: response.in_progress\ndata: " + `{"type":"response.in_progress","response":{"id":"resp_failed","model":"gpt-5.4","status":"in_progress"}}` + "\n\n" + nativeHTTP2FailureFrame
	slots := &helperConcurrencyCacheStub{accountSeq: []bool{true, true}}
	concurrency := service.NewConcurrencyService(slots)
	upstream := &preContentFailoverUpstream{respond: func(call int) (*http.Response, error) {
		require.LessOrEqual(t, call, 2, "unexpected extra upstream call")
		payload := first
		if call == 2 {
			slots.mu.Lock()
			released := slots.accountReleaseCalls
			slots.mu.Unlock()
			require.Equal(t, 1, released, "failed account slot released before retry")
			payload = preContentHandlerSuccess
		}
		resp := preContentSSEResponse(io.NopCloser(strings.NewReader(payload)))
		resp.Header.Set("X-Request-Id", fmt.Sprintf("native-http2-recovery-%d", call))
		return resp, nil
	}}

	accounts := routeCapabilityTestAccounts(2)
	for i := range accounts {
		accounts[i].Concurrency = 1
	}
	cfg := &config.Config{RunMode: config.RunModeStandard}
	cfg.Default.RateMultiplier = 1
	cfg.Gateway.MaxAccountSwitches = 1
	usageRepo := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 2)}
	billingRepo := &compatStreamUsageBillingRepo{}
	cache := &preOutputRecoveryBillingCache{newHandlerInflightCache(100)}
	billingCache := service.NewBillingCacheService(cache, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)

	gateway := service.NewOpenAIGatewayService(
		openAIImagesFailoverAccountRepo{accounts: accounts},
		usageRepo, billingRepo, nil, nil, nil, nil, cfg, nil, concurrency,
		service.NewBillingService(cfg, nil), nil, billingCache, upstream,
		&service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil,
	)
	h := NewOpenAIGatewayHandler(gateway, concurrency, billingCache,
		service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg), nil, nil, nil, nil, cfg)
	c, rec := newOpenAIResponsesFailoverTestContext(t, nil)
	c.Request.Body = io.NopCloser(strings.NewReader(`{"model":"gpt-5.4","stream":true,"input":"hello"}`))
	key, ok := middleware.GetAPIKeyFromContext(c)
	require.True(t, ok)
	key.UserID = key.User.ID
	key.User.Balance = 100
	key.User.Status = service.StatusActive
	key.Group.Hydrated = true
	key.Group.Status = service.StatusActive
	key.Group.RateMultiplier = 1

	h.Responses(c)

	require.Equal(t, []int64{1, 2}, upstream.hits)
	require.Equal(t, http.StatusOK, rec.Code)
	out := rec.Body.String()
	require.Contains(t, out, "resp_pc")
	require.Contains(t, out, "answer from second account")
	require.Contains(t, out, "response.completed")
	require.NotContains(t, out, "resp_failed")
	require.NotContains(t, out, "upstream_http2_stream_error")
	require.NotContains(t, out, "response.failed")
	require.NotContains(t, out, "event: error")

	slots.mu.Lock()
	acquired, released := slots.accountAcquireCalls, slots.accountReleaseCalls
	slots.mu.Unlock()
	require.Equal(t, 2, acquired)
	require.Equal(t, 2, released)

	rawEvents, ok := c.Get(service.OpsUpstreamErrorsKey)
	require.True(t, ok)
	events, ok := rawEvents.([]*service.OpsUpstreamErrorEvent)
	require.True(t, ok)
	require.Len(t, events, 1)
	require.NotNil(t, events[0])
	require.EqualValues(t, 1, events[0].AccountID)
	require.Equal(t, "failover", events[0].Kind)
	require.Equal(t, http.StatusBadGateway, events[0].UpstreamStatusCode)
	require.Equal(t, "Upstream HTTP/2 stream failed", events[0].Message)
	require.Equal(t, "upstream_http2_stream_error_before_output", events[0].Reason)

	billingRepo.mu.Lock()
	defer billingRepo.mu.Unlock()
	require.Len(t, billingRepo.commands, 1)
	cmd := billingRepo.commands[0]
	require.EqualValues(t, 2, cmd.AccountID)
	require.Equal(t, 3, cmd.InputTokens)
	require.Equal(t, 4, cmd.OutputTokens)
	require.Positive(t, cmd.BalanceCost)
	require.Len(t, usageRepo.created, 1)
	log := <-usageRepo.created
	require.EqualValues(t, 2, log.AccountID)
	require.Equal(t, 3, log.InputTokens)
	require.Equal(t, 4, log.OutputTokens)
	require.Positive(t, log.ActualCost)
}

const nativeHTTP2OutputFrame = preContentHandlerCreated +
	`data: {"type":"response.output_text.delta","delta":"committed text"}` + "\n\n"

type nativeHTTP2SelectionRepo struct {
	openAIImagesFailoverAccountRepo
	listErr error
}

func (r *nativeHTTP2SelectionRepo) ListSchedulableByGroupIDAndPlatform(ctx context.Context, groupID int64, platform string) ([]service.Account, error) {
	if r.listErr != nil {
		return nil, r.listErr
	}
	return r.openAIImagesFailoverAccountRepo.ListSchedulableByGroupIDAndPlatform(ctx, groupID, platform)
}

func newNativeHTTP2RecoveryHandler(t *testing.T, repo service.AccountRepository, upstream service.HTTPUpstream, maxSwitches int, rule *model.ErrorPassthroughRule) (*OpenAIGatewayHandler, *compatStreamUsageBillingRepo, *openAIWSUsageHandlerUsageLogRepoStub) {
	return newResponsesRecoveryHandler(t, repo, upstream, maxSwitches, rule, nil)
}

func newResponsesRecoveryHandler(t *testing.T, repo service.AccountRepository, upstream service.HTTPUpstream, maxSwitches int, rule *model.ErrorPassthroughRule, concurrency *service.ConcurrencyService) (*OpenAIGatewayHandler, *compatStreamUsageBillingRepo, *openAIWSUsageHandlerUsageLogRepoStub) {
	t.Helper()
	cfg := &config.Config{RunMode: config.RunModeStandard}
	cfg.Default.RateMultiplier = 1
	cfg.Gateway.MaxAccountSwitches = maxSwitches
	usageRepo := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 4)}
	billingRepo := &compatStreamUsageBillingRepo{}
	billingCache := service.NewBillingCacheService(&preOutputRecoveryBillingCache{newHandlerInflightCache(100)}, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)
	gateway := service.NewOpenAIGatewayService(
		repo, usageRepo, billingRepo, nil, nil, nil, nil, cfg, nil, concurrency,
		service.NewBillingService(cfg, nil), nil, billingCache, upstream,
		&service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil,
	)
	var rules *service.ErrorPassthroughService
	if rule != nil {
		rules = service.NewErrorPassthroughService(&errorPassthroughRepoStub{rules: []*model.ErrorPassthroughRule{rule}}, nil)
	}
	if concurrency == nil {
		concurrency = service.NewConcurrencyService(nil)
	}
	return NewOpenAIGatewayHandler(gateway, concurrency, billingCache,
		service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg), nil, rules, nil, nil, cfg), billingRepo, usageRepo
}

func prepareNativeHTTP2RecoveryAuth(c *gin.Context) {
	groupID := int64(3131)
	key := &service.APIKey{
		ID: 99, UserID: 100, GroupID: &groupID,
		User: &service.User{ID: 100, Balance: 100, Status: service.StatusActive},
		Group: &service.Group{
			ID: groupID, Platform: service.PlatformOpenAI, Hydrated: true,
			Status: service.StatusActive, RateMultiplier: 1,
		},
	}
	c.Set(string(middleware.ContextKeyAPIKey), key)
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: key.UserID, Concurrency: 0})
}

func nativeHTTP2RecoveryEvents(t *testing.T, c *gin.Context) []*service.OpsUpstreamErrorEvent {
	t.Helper()
	raw, ok := c.Get(service.OpsUpstreamErrorsKey)
	require.True(t, ok)
	events, ok := raw.([]*service.OpsUpstreamErrorEvent)
	require.True(t, ok)
	return events
}

func nativeHTTP2RecoveryRule(skip bool) *model.ErrorPassthroughRule {
	rule := newBodyLimitPassthroughRule(http.StatusServiceUnavailable, "configured upstream recovery message")
	rule.ErrorCodes = []int{http.StatusBadGateway}
	rule.SkipMonitoring = skip
	return rule
}

// In the synchronous stream path, the reader for the failure frame is not
// entered until the complete previous event has been processed and flushed.
type nativeHTTP2AfterFlushReader struct {
	io.Reader
	beforeRead func()
}

func (r *nativeHTTP2AfterFlushReader) Read(p []byte) (int, error) {
	if r.beforeRead != nil {
		r.beforeRead()
		r.beforeRead = nil
	}
	return r.Reader.Read(p)
}

func TestOpenAIResponsesHTTP2StreamErrorRecoveryLimits(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const before = "upstream_http2_stream_error_before_output"
	const after = "upstream_http2_stream_error_after_output"
	for _, tc := range []struct {
		name                  string
		accounts              int
		selectionErr          bool
		output, cancel, same  bool
		relayHeartbeatSuccess bool
		rule                  *model.ErrorPassthroughRule
		hits                  []int64
		reasons               []string
		status                int
	}{
		{name: "after_output", accounts: 2, output: true, hits: []int64{1}, reasons: []string{after}, status: 200},
		{name: "no_backup", accounts: 1, hits: []int64{1}, reasons: []string{before + "_selection_failed"}, status: 502},
		{name: "selection_error", accounts: 3, selectionErr: true, hits: []int64{1}, reasons: []string{before + "_selection_failed"}, status: 502},
		{name: "switch_limit", accounts: 3, hits: []int64{1, 2}, reasons: []string{before, before + "_limit"}, status: 502},
		{name: "canceled", accounts: 2, cancel: true, hits: []int64{1}, status: statusClientClosedRequest},
		{name: "configured_same_account_retry", accounts: 3, same: true, hits: []int64{1, 1, 2}, reasons: []string{before, before, before + "_limit"}, status: 502},
		{name: "existing_rule", accounts: 1, rule: nativeHTTP2RecoveryRule(false), hits: []int64{1}, reasons: []string{before + "_selection_failed"}, status: 503},
		{name: "relay_and_heartbeat_recover", accounts: 2, relayHeartbeatSuccess: true, hits: []int64{1, 2}, reasons: []string{before}, status: 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			c, rec := newOpenAIResponsesFailoverTestContext(t, ctx)
			prepareNativeHTTP2RecoveryAuth(c)
			c.Request.Body = io.NopCloser(strings.NewReader(`{"model":"gpt-5.4","stream":true,"input":"hello"}`))
			accounts := routeCapabilityTestAccounts(tc.accounts)
			if tc.same {
				accounts[0].Credentials["pool_mode_retry_status_codes"] = []any{float64(http.StatusBadGateway)}
				accounts[0].Credentials["pool_mode_retry_count"] = float64(1)
			}
			repo := &nativeHTTP2SelectionRepo{openAIImagesFailoverAccountRepo: openAIImagesFailoverAccountRepo{accounts: accounts}}
			upstream := &preContentFailoverUpstream{respond: func(call int) (*http.Response, error) {
				require.LessOrEqual(t, call, len(tc.hits), "unexpected replay")
				if tc.selectionErr {
					repo.listErr = errors.New("test account repository selection failure")
				}
				if tc.output {
					return preContentSSEResponse(io.NopCloser(io.MultiReader(
						strings.NewReader(nativeHTTP2OutputFrame),
						&nativeHTTP2AfterFlushReader{Reader: strings.NewReader(nativeHTTP2FailureFrame), beforeRead: func() {
							require.True(t, rec.Flushed)
							require.Contains(t, rec.Body.String(), "committed text")
						}},
					))), nil
				}
				if tc.cancel {
					cancel()
				}
				payload := preContentHandlerCreated + nativeHTTP2FailureFrame
				if tc.relayHeartbeatSuccess {
					if call == 1 {
						// Keep only metadata before the error; heartbeat is committed below.
						payload = `data: {"type":"response.relay_ready"}` + "\n\n" + payload
					} else {
						payload = preContentHandlerSuccess
					}
				}
				return preContentSSEResponse(io.NopCloser(strings.NewReader(payload))), nil
			}}
			h, billingRepo, usageRepo := newNativeHTTP2RecoveryHandler(t, repo, upstream, 1, tc.rule)
			if tc.relayHeartbeatSuccess {
				c.Writer.Header().Set("Content-Type", "text/event-stream")
				n, err := c.Writer.WriteString(":\n\n")
				require.NoError(t, err)
				recordGatewayStreamHeartbeat(c, n)
			}

			h.Responses(c)

			require.Equal(t, tc.hits, upstream.hits)
			require.Equal(t, tc.status, c.Writer.Status())
			if !tc.cancel {
				events := nativeHTTP2RecoveryEvents(t, c)
				require.Len(t, events, len(tc.reasons))
				for i, reason := range tc.reasons {
					require.Equal(t, tc.hits[i], events[i].AccountID)
					require.Equal(t, reason, events[i].Reason)
					require.Equal(t, http.StatusBadGateway, events[i].UpstreamStatusCode)
					require.Equal(t, "Upstream HTTP/2 stream failed", events[i].Message)
				}
			}
			if tc.output {
				require.Equal(t, http.StatusOK, rec.Code)
				require.Equal(t, 1, strings.Count(rec.Body.String(), "committed text"))
				require.Equal(t, 1, strings.Count(rec.Body.String(), "upstream_http2_stream_error"))
				require.Contains(t, rec.Body.String(), nativeHTTP2FailureFrame)
				require.NotContains(t, rec.Body.String(), "response.failed")
				require.NotContains(t, rec.Body.String(), "Upstream service temporarily unavailable")
			} else if tc.cancel {
				require.Empty(t, rec.Body.String())
			} else if tc.relayHeartbeatSuccess {
				require.True(t, strings.HasPrefix(rec.Body.String(), ":\n\n"))
				require.Equal(t, 1, strings.Count(rec.Body.String(), ":\n\n"))
				require.Contains(t, rec.Body.String(), "answer from second account")
				require.NotContains(t, rec.Body.String(), "response.relay_ready")
				require.NotContains(t, rec.Body.String(), "upstream_http2_stream_error")
			} else {
				require.Equal(t, tc.status, rec.Code)
				require.NotContains(t, rec.Body.String(), "resp_pc")
				require.NotContains(t, rec.Body.String(), "upstream_http2_stream_error")
				if tc.rule != nil {
					require.Contains(t, rec.Body.String(), "configured upstream recovery message")
				} else {
					require.Contains(t, rec.Body.String(), "Upstream service temporarily unavailable")
				}
			}
			billingRepo.mu.Lock()
			defer billingRepo.mu.Unlock()
			if tc.relayHeartbeatSuccess {
				require.Len(t, billingRepo.commands, 1)
				require.EqualValues(t, 2, billingRepo.commands[0].AccountID)
				require.Len(t, usageRepo.created, 1)
			} else {
				require.Empty(t, billingRepo.commands)
				require.Empty(t, usageRepo.created)
			}
		})
	}
}

func TestOpsErrorLoggerMiddleware_HTTP2StreamErrorAttribution(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const before = "upstream_http2_stream_error_before_output"
	const after = "upstream_http2_stream_error_after_output"
	const message = "Upstream HTTP/2 stream failed"
	hiddenRule := nativeHTTP2RecoveryRule(true)
	hiddenRule.MatchMode = model.MatchModeAll
	hiddenRule.Keywords = []string{"hidden attempt"}
	for _, tc := range []struct {
		name            string
		frames          []string
		rule            *model.ErrorPassthroughRule
		heartbeat       bool
		unrelatedError  bool
		wantWireStatus  int
		wantOpsStatus   int
		attemptReasons  []string
		visibleAccounts []int64
	}{
		{
			name: "recovered", frames: []string{nativeHTTP2FailureFrame, preContentHandlerSuccess},
			wantWireStatus: 200, wantOpsStatus: 200, attemptReasons: []string{before}, visibleAccounts: []int64{1},
		},
		{
			name: "after_output", frames: []string{nativeHTTP2OutputFrame + nativeHTTP2FailureFrame},
			wantWireStatus: 200, wantOpsStatus: 502, attemptReasons: []string{after}, visibleAccounts: []int64{1},
		},
		{
			name:           "unrelated_bare_error_is_not_http2",
			frames:         []string{nativeHTTP2OutputFrame + strings.ReplaceAll(nativeHTTP2FailureFrame, "upstream_http2_stream_error", "other_stream_error")},
			unrelatedError: true, wantWireStatus: 200, wantOpsStatus: 502,
			attemptReasons: []string{""}, visibleAccounts: []int64{1},
		},
		{
			name: "no_backup", frames: []string{nativeHTTP2FailureFrame},
			wantWireStatus: 502, wantOpsStatus: 502, attemptReasons: []string{before + "_selection_failed"}, visibleAccounts: []int64{1},
		},
		{
			name: "heartbeat_limit", frames: []string{nativeHTTP2FailureFrame, nativeHTTP2FailureFrame},
			heartbeat: true, wantWireStatus: 200, wantOpsStatus: 502,
			attemptReasons: []string{before, before + "_limit"}, visibleAccounts: []int64{1, 2},
		},
		{
			name: "skip_final", frames: []string{nativeHTTP2FailureFrame}, rule: nativeHTTP2RecoveryRule(true),
			wantWireStatus: 503, attemptReasons: []string{before + "_selection_failed"},
		},
		{
			name: "recovered_skip_all", frames: []string{nativeHTTP2FailureFrame, preContentHandlerSuccess}, rule: nativeHTTP2RecoveryRule(true),
			wantWireStatus: 200, attemptReasons: []string{before},
		},
		{
			name:   "recovered_filter_hidden_attempt",
			frames: []string{strings.ReplaceAll(nativeHTTP2FailureFrame, message, message+" (hidden attempt)"), nativeHTTP2FailureFrame, preContentHandlerSuccess},
			rule:   hiddenRule, wantWireStatus: 200, wantOpsStatus: 200, attemptReasons: []string{before, before}, visibleAccounts: []int64{2},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupOpsErrorLogTestQueue(t, 4)
			repo := &ingressRejectOpsRepo{}
			ops := service.NewOpsService(repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			upstream := &preContentFailoverUpstream{respond: func(call int) (*http.Response, error) {
				require.LessOrEqual(t, call, len(tc.frames))
				return preContentSSEResponse(io.NopCloser(strings.NewReader(tc.frames[call-1]))), nil
			}}
			// The heartbeat exhaustion case has a third candidate that must not be
			// attempted. The other scenarios can consume all configured candidates.
			count, limit := len(tc.frames), 2
			if tc.heartbeat {
				count, limit = 3, 1
			}
			h, _, _ := newNativeHTTP2RecoveryHandler(t, openAIImagesFailoverAccountRepo{accounts: routeCapabilityTestAccounts(count)}, upstream, limit, tc.rule)
			router := gin.New()
			router.Use(OpsErrorLoggerMiddleware(ops))
			router.POST("/v1/responses", func(c *gin.Context) {
				prepareNativeHTTP2RecoveryAuth(c)
				if tc.heartbeat {
					c.Writer.Header().Set("Content-Type", "text/event-stream")
					n, err := c.Writer.WriteString(":\n\n")
					require.NoError(t, err)
					recordGatewayStreamHeartbeat(c, n)
				}
				h.Responses(c)
				events := nativeHTTP2RecoveryEvents(t, c)
				require.Len(t, events, len(tc.attemptReasons))
				for i, reason := range tc.attemptReasons {
					require.EqualValues(t, i+1, events[i].AccountID)
					require.Equal(t, reason, events[i].Reason)
					if tc.unrelatedError {
						require.Equal(t, "stream_failed_after_output", events[i].Kind)
						require.Equal(t, message, events[i].Message)
					}
				}
				if tc.heartbeat {
					// The original in-band failure marker copies the attempts before
					// terminal write; the copy must already contain the stop reason.
					streamErrors := service.GetOpsStreamErrors(c)
					require.Len(t, streamErrors, 1)
					snapshot := streamErrors[0].UpstreamErrors
					require.Len(t, snapshot, 2)
					require.Equal(t, before+"_limit", snapshot[1].Reason)
				}
			})
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-5.4","stream":true,"input":"hello"}`))
			req.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(rec, req)
			require.Equal(t, tc.wantWireStatus, rec.Code)
			require.Equal(t, len(tc.frames), upstream.calls())
			if tc.heartbeat {
				require.True(t, strings.HasPrefix(rec.Body.String(), ":\n\n"))
				require.Equal(t, 1, strings.Count(rec.Body.String(), "event: response.failed"))
				require.NotContains(t, rec.Body.String(), "upstream_http2_stream_error")
				for _, line := range strings.Split(rec.Body.String(), "\n") {
					require.False(t, strings.HasPrefix(line, "{"), "bare JSON line in SSE stream")
				}
			}
			if len(tc.visibleAccounts) == 0 {
				require.Zero(t, OpsErrorLogQueueLength(), "existing monitoring filter still applies")
				return
			}
			require.EqualValues(t, 1, OpsErrorLogQueueLength(), "exactly one request-level record")
			job := <-opsErrorLogQueue
			flushOpsErrorLogBatch([]opsErrorLogJob{job})
			require.Equal(t, 1, repo.insertCalls)
			require.Len(t, repo.entries, 1)
			entry := repo.entries[0]
			require.Equal(t, tc.wantOpsStatus, entry.StatusCode)
			require.Equal(t, "upstream", entry.ErrorPhase)
			require.Equal(t, "provider", entry.ErrorOwner)
			require.Equal(t, "upstream_http", entry.ErrorSource)
			require.NotNil(t, entry.UpstreamStatusCode)
			require.Equal(t, http.StatusBadGateway, *entry.UpstreamStatusCode)
			// For an exhausted already-committed SSE response the legacy logger
			// takes the final client-facing message from the terminal error frame.
			// The upstream attempt below must still contain the original message.
			require.NotNil(t, entry.UpstreamErrorMessage)
			if tc.heartbeat {
				require.Equal(t, "Upstream service temporarily unavailable", *entry.UpstreamErrorMessage)
			} else {
				require.Equal(t, message, *entry.UpstreamErrorMessage)
			}
			require.NotNil(t, entry.UpstreamErrorsJSON)
			persisted, err := service.ParseOpsUpstreamErrors(*entry.UpstreamErrorsJSON)
			require.NoError(t, err)
			require.Len(t, persisted, len(tc.visibleAccounts))
			for i, id := range tc.visibleAccounts {
				require.Equal(t, id, persisted[i].AccountID)
				require.Equal(t, tc.attemptReasons[id-1], persisted[i].Reason)
				if tc.unrelatedError {
					require.Equal(t, "stream_failed_after_output", persisted[i].Kind)
				}
				require.Equal(t, message, persisted[i].Message)
				require.Empty(t, persisted[i].Detail)
			}
			if tc.wantOpsStatus == http.StatusOK {
				require.Equal(t, "Recovered upstream error 502: "+message, entry.ErrorMessage)
			}
		})
	}
}
