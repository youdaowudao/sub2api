//go:build !red_old

package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/model"
	"github.com/Wei-Shaw/sub2api/internal/pkg/xai"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIResponsesHistoryFailoverSignal(t *testing.T) {
	const frame = `{"type":"response.failed","response":{"error":{"code":"invalid_encrypted_content","message":"cannot verify history"}}}`
	s := newNonStreamingFailoverService()
	resetGatewayForwardingSettingsCacheForTest(t)
	publishResponsesHistoryFailover(true, nil)
	for _, tc := range []struct {
		name    string
		status  int
		payload string
		want    bool
	}{
		{"structured", 200, frame, true},
		{"compaction", 200, `{"type":"response.failed","response":{"error":{"type":"invalid_request_error","code":"invalid_compaction_state","message":"bad history"}}}`, true},
		{"conflicting_history", 200, `{"type":"response.failed","response":{"error":{"code":"invalid_compaction_state"}},"error":{"code":"invalid_encrypted_content"}}`, false},
		{"flat_error", 200, `{"type":"response.failed","error":{"code":"invalid_encrypted_content","type":"invalid_request_error"}}`, true},
		{"other_http_status", 201, frame, false},
		{"no_code", 200, `{"type":"response.failed","error":{"type":"invalid_request_error","message":"invalid_encrypted_content"}}`, false},
		{"mixed_status", 200, `{"type":"response.failed","response":{"error":{"code":"invalid_encrypted_content","status":400}},"error":{"status":403}}`, false},
		{"permission", 200, `{"type":"response.failed","response":{"error":{"code":"invalid_encrypted_content","type":"invalid_request_error"}},"error":{"type":"permission_error"}}`, false},
		{"cyber", 200, `{"type":"response.failed","response":{"error":{"code":"invalid_encrypted_content"}},"error":{"code":"cyber_policy"}}`, false},
		{"safety", 200, `{"type":"response.failed","response":{"error":{"code":"invalid_encrypted_content","message":"blocked by content policy"}}}`, false},
		{"context", 200, `{"type":"response.failed","response":{"error":{"code":"invalid_encrypted_content","message":"maximum context length exceeded"}}}`, false},
		{"context_type", 200, `{"type":"response.failed","response":{"error":{"code":"invalid_encrypted_content","type":"context_length_exceeded"}}}`, false},
		{"different_code", 200, `{"type":"response.failed","response":{"error":{"code":"invalid_encrypted_content"}},"error":{"code":"invalid_value"}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, rec := newNonStreamingFailoverContext(t)
			ctx := s.WithOpenAIResponsesHistoryFailover(c.Request.Context(), []byte(`{"input":"hello"}`), c.Writer.Header())
			resp := newNonStreamingSSEResponse()
			resp.StatusCode = tc.status
			account := newNonStreamingFailoverAccount()
			account.Credentials["pool_mode_retry_status_codes"] = []any{float64(400)}
			payload := []byte(tc.payload)
			err := s.nonStreamingTerminalFailureFailover(ctx, c, resp, account, false, "response.failed", payload, extractOpenAISSEErrorMessage(payload), nil)
			if tc.name == "conflicting_history" {
				require.NotNil(t, err)
				require.Equal(t, http.StatusBadGateway, err.StatusCode)
				require.Empty(t, err.Reason)
				require.Nil(t, err.historyRule)
				return
			}
			if !tc.want {
				require.Nil(t, err)
				return
			}
			require.NotNil(t, err)
			require.Equal(t, http.StatusBadRequest, err.StatusCode)
			require.Equal(t, GatewayFailureStageRequestCompatibility, err.Stage)
			require.Equal(t, GatewayFailureScopeRequest, err.Scope)
			require.True(t, err.ShouldRetryNextAccount())
			require.False(t, err.RetryableOnSameAccount)
			require.False(t, err.SafeToFailoverAfterWrite)
			require.False(t, err.ConnectionResetBeforeOutput)
			require.False(t, err.ShouldReportAccountScheduleFailure())
			wantCode := "invalid_encrypted_content"
			if tc.name == "compaction" {
				wantCode = "invalid_compaction_state"
			}
			require.Equal(t, wantCode, string(err.Reason))
			require.Equal(t, wantCode, gjson.GetBytes(err.ResponseBody, "error.code").Str)
			require.Empty(t, rec.Body.String())
			require.False(t, c.Writer.Written())
		})
	}
}

func TestOpenAIResponsesHistoryFailoverHeartbeatBetweenChecks(t *testing.T) {
	c, rec := newNonStreamingFailoverContext(t)
	s := newNonStreamingFailoverService()
	resetGatewayForwardingSettingsCacheForTest(t)
	publishResponsesHistoryFailover(true, nil)
	ctx := s.WithOpenAIResponsesHistoryFailover(c.Request.Context(), []byte(`{"input":"hello"}`), c.Writer.Header())
	account := newNonStreamingFailoverAccount()
	resp := newNonStreamingSSEResponse()
	stop := startOpenAISSEKeepalive(c, time.Hour)
	defer stop()
	value, ok := c.Get(openAICompactSSEKeepaliveKey)
	require.True(t, ok)
	heartbeat := value.(*openAICompactSSEKeepalive)
	require.False(t, openAIHTTPStreamRecoveryOutputStarted(c, account, false))
	require.True(t, heartbeat.beat())
	payload := []byte(`{"type":"response.failed","response":{"error":{"code":"invalid_encrypted_content"}}}`)
	failure, committed := s.historyFailover(ctx, c, resp, account, true, payload, "bad history", nil)
	require.Nil(t, failure)
	require.True(t, committed)
	require.False(t, heartbeat.beat())
	require.Equal(t, ": keepalive\n\n", rec.Body.String())
	require.False(t, c.GetBool(OpsSkipPassthroughKey))
	_, recorded := c.Get(OpsUpstreamErrorsKey)
	require.False(t, recorded)
}

func TestOpenAIResponsesHistoryFailoverToolHistory(t *testing.T) {
	s := newNonStreamingFailoverService()
	for _, tc := range []struct {
		input string
		want  bool
	}{
		{`{"input":{"type":"item_reference","id":"remote"}}`, false},
		{`{"input":[{"type":"computer_call_output","call_id":"orphan","output":{"type":"computer_screenshot","image_url":"https://example.test/a.png"}}]}`, false},
		{`{"input":[{"type":"computer_call","call_id":"a"},{"type":"computer_call_output","call_id":"a"}]}`, true},
		{`{"input":[{"type":"function_call","call_id":"a"},{"role":"tool","tool_call_id":"a","content":"x"}]}`, true},
		{`{"input":[{"type":"function_call_output","name":"create_thread","output":"hello"}]}`, true},
	} {
		require.Equal(t, tc.want, s.openAIResponsesHistoryReplayable([]byte(tc.input)), tc.input)
	}
}

func TestOpenAIResponsesHistoryFailoverRuntimeSettings(t *testing.T) {
	resetGatewayForwardingSettingsCacheForTest(t)
	const key = SettingKeyOpenAIResponsesHistoryFailoverEnabled
	ctx := t.Context()
	repo := &upstreamBalanceSettingTestRepo{gatewayTTLSettingRepo: gatewayTTLSettingRepo{data: map[string]string{SettingKeyOpsMonitoringEnabled: "false"}}}
	settings := NewSettingService(repo, &config.Config{})
	s := &OpenAIGatewayService{settingService: settings}
	ops := &OpsService{settingRepo: repo, openAIGatewayService: s}
	enabled := func() bool {
		return s.WithOpenAIResponsesHistoryFailover(ctx, []byte(`{"input":"hello"}`), nil) != ctx
	}
	require.False(t, enabled())
	repo.readErr = errors.New("initial read failed")
	require.Error(t, ops.RefreshRuntimeSettings(ctx))
	require.False(t, enabled())
	repo.readErr = nil
	require.NoError(t, ops.RefreshRuntimeSettings(ctx))
	require.True(t, enabled())
	require.Contains(t, repo.selectedKeys, key)
	require.Equal(t, 2, repo.getMultipleCalls)
	defaults, err := settings.GetAllSettings(ctx)
	require.NoError(t, err)
	require.True(t, defaults.OpenAIResponsesHistoryFailoverEnabled)
	repo.data[key] = "true"
	require.NoError(t, ops.RefreshRuntimeSettings(ctx))
	require.True(t, enabled())
	require.Equal(t, 3, repo.getMultipleCalls)
	repo.readErr = errors.New("setting refresh failed")
	require.Error(t, ops.RefreshRuntimeSettings(ctx))
	require.True(t, enabled())
	_, _ = settings.GetOpenAINativeHTTPStreamSettings(ctx)
	require.True(t, enabled())
	require.Equal(t, 5, repo.getMultipleCalls)
	repo.readErr = nil
	stored, err := settings.GetAllSettings(ctx)
	require.NoError(t, err)
	require.True(t, stored.OpenAIResponsesHistoryFailoverEnabled)
	stored.OpenAIResponsesHistoryFailoverEnabled = false
	require.NoError(t, settings.UpdateSettingsOmitting(ctx, stored, OmittedSettingKeys{key: {}}))
	require.True(t, enabled())
	require.Equal(t, "true", repo.data[key])
	require.NoError(t, settings.UpdateSettings(ctx, stored))
	require.False(t, enabled())
	require.Equal(t, "false", repo.data[key])
	require.Equal(t, 5, repo.getMultipleCalls)
	repo.readErr = errors.New("refresh after disable failed")
	require.Error(t, ops.RefreshRuntimeSettings(ctx))
	require.False(t, enabled())
}

func TestOpenAIResponsesHistoryFailoverStaleReadCannotUndoSave(t *testing.T) {
	resetGatewayForwardingSettingsCacheForTest(t)
	ctx := context.Background()
	repo := &nativeTPMStaleSettingRepo{
		gatewayTTLSettingRepo: gatewayTTLSettingRepo{data: map[string]string{SettingKeyOpenAIResponsesHistoryFailoverEnabled: "true"}},
		started:               make(chan struct{}), release: make(chan struct{}),
	}
	settings := NewSettingService(repo, &config.Config{})
	s := &OpenAIGatewayService{settingService: settings}
	ops := &OpsService{settingRepo: repo, openAIGatewayService: s}
	stored, err := settings.GetAllSettings(ctx)
	require.NoError(t, err)
	require.NoError(t, settings.UpdateSettings(ctx, stored))
	require.NotEqual(t, ctx, s.WithOpenAIResponsesHistoryFailover(ctx, nil, nil))
	done := make(chan error, 1)
	go func() { done <- ops.RefreshRuntimeSettings(ctx) }()
	<-repo.started
	stored.OpenAIResponsesHistoryFailoverEnabled = false
	err = settings.UpdateSettings(ctx, stored)
	close(repo.release)
	require.NoError(t, err)
	require.NoError(t, <-done)
	require.Equal(t, ctx, s.WithOpenAIResponsesHistoryFailover(ctx, nil, nil))
}

func TestOpenAIResponsesHistoryFailoverCompactionScope(t *testing.T) {
	raw := []byte(`{"type":"response.failed","response":{"error":{"type":"invalid_request_error","code":"invalid_compaction_state","message":"bad history"}}}`)
	s := newNonStreamingFailoverService()
	resetGatewayForwardingSettingsCacheForTest(t)
	publishResponsesHistoryFailover(true, nil)
	c, _ := newNonStreamingFailoverContext(t)
	resp := newNonStreamingSSEResponse()
	require.False(t, openAIStreamFailedEventShouldFailover(raw, "bad history"))
	ctx := s.WithOpenAIResponsesHistoryFailover(c.Request.Context(), []byte(`{"input":"hello"}`), nil)
	resp.StatusCode = http.StatusCreated
	failure, committed := s.historyFailover(ctx, c, resp, newNonStreamingFailoverAccount(), false, raw, "bad history", nil)
	require.Nil(t, failure)
	require.False(t, committed)
	resp.StatusCode = http.StatusOK
	c.Writer.WriteHeaderNow()
	failure, committed = s.historyFailover(ctx, c, resp, newNonStreamingFailoverAccount(), false, raw, "bad history", nil)
	require.Nil(t, failure)
	require.True(t, committed)
}

func TestWSCompactionHistoryGuards(t *testing.T) {
	resetGatewayForwardingSettingsCacheForTest(t)
	publishResponsesHistoryFailover(true, nil)
	const body = `{"error":{"type":"invalid_request_error","code":"invalid_compaction_state","message":"bad history"}}`
	for _, tc := range []struct {
		name, field, body                      string
		later, disabled, grok, truncated, want bool
	}{
		{name: "first", want: true},
		{name: "before_normalization"},
		{name: "compact"},
		{name: "disabled", disabled: true},
		{name: "grok", grok: true},
		{name: "later", later: true},
		{name: "incomplete", truncated: true},
		{name: "previous", field: `"previous_response_id":"resp_old",`},
		{name: "conversation", field: `"conversation":"session",`},
		{name: "encrypted", body: strings.Replace(body, "invalid_compaction_state", "invalid_encrypted_content", 1)},
		{name: "safety_400", body: `{"error":{"code":"invalid_compaction_state"},"message":"rejected by the safety system"}`},
		{name: "safety", body: strings.Replace(body, "bad history", "blocked by content policy", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			respBody := tc.body
			if respBody == "" {
				respBody = body
			}
			var r io.Reader = strings.NewReader(respBody)
			if tc.truncated {
				r = io.MultiReader(r, iotest.ErrReader(io.ErrUnexpectedEOF))
			}
			upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 400, Header: make(http.Header), Body: io.NopCloser(r)}}
			s := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
			account := &Account{ID: 9, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1}
			if tc.grok {
				account.Platform = PlatformGrok
				account.Type = AccountTypeOAuth
				account.Credentials = map[string]any{"base_url": xai.DefaultCLIBaseURL}
			}
			ctx := c.Request.Context()
			if !tc.disabled {
				ctx = s.WithOpenAIWSHistoryFailover(ctx)
			}
			turn := 1
			if tc.later {
				turn = 2
			}
			payload := []byte(`{"type":"response.create",` + tc.field + `"model":"gpt-5","input":"hi"}`)
			frame := openAIWSBridgeFrame{original: payload}
			if tc.name == "before_normalization" {
				frame.original = []byte(`{"type":"response.create","model":"gpt-5","input":[{"type":"function_call_output","call_id":"lost","output":"value"}]}`)
			}
			if tc.name == "compact" {
				frame.original = []byte(`{"type":"response.create","model":"gpt-5","input":[{"type":"compaction_trigger"}]}`)
			}
			// A WS attempt must never try to refresh the cold policy cache.
			BindErrorPassthroughService(c, &ErrorPassthroughService{})
			writes := 0
			_, err := s.proxyOpenAIWSHTTPBridgeTurn(ctx, c, account, "fixture", payload, len(payload), "gpt-5", "", "", "", "", turn, func([]byte) error { writes++; return nil }, frame)
			var failure *UpstreamFailoverError
			if tc.grok {
				require.ErrorAs(t, err, &failure)
				require.Equal(t, http.StatusBadRequest, failure.StatusCode)
				require.Empty(t, failure.Reason)
				require.Nil(t, failure.historyRule)
				require.True(t, failure.ShouldRetryNextAccount())
				require.Zero(t, writes)
				return
			}
			if tc.want {
				require.ErrorAs(t, err, &failure)
				require.Equal(t, "invalid_compaction_state", string(failure.Reason))
				require.False(t, failure.ShouldReportAccountScheduleFailure())
				require.True(t, failure.ShouldRetryNextAccount())
				require.Zero(t, writes)
			} else {
				require.Error(t, err)
				require.False(t, errors.As(err, &failure))
				require.Equal(t, 1, writes)
			}
		})
	}
}

// A cache miss is observable independently of the HTTP response. A successful
// replacement must not cause a policy read or a cache refill.
type historyColdRuleStore struct {
	ErrorPassthroughCache
	ErrorPassthroughRepository
	rules               []*model.ErrorPassthroughRule
	listErr             error
	reads, lists, fills int
}

func (r *historyColdRuleStore) Get(context.Context) ([]*model.ErrorPassthroughRule, bool) {
	r.reads++
	return nil, false
}

func (r *historyColdRuleStore) List(context.Context) ([]*model.ErrorPassthroughRule, error) {
	r.lists++
	return r.rules, r.listErr
}

func (r *historyColdRuleStore) Set(context.Context, []*model.ErrorPassthroughRule) error {
	r.fills++
	return nil
}

func TestOpenAIResponsesHistoryFailoverHTTPAccountRule(t *testing.T) {
	resetGatewayForwardingSettingsCacheForTest(t)
	publishResponsesHistoryFailover(true, nil)
	const rejection = `{"error":{"type":"invalid_request_error","code":"invalid_compaction_state","message":"bad history"}}`
	for _, tc := range []struct {
		name, keyword string
		paused        bool
	}{
		{"matched", "invalid_compaction_state", true},
		{"unmatched", "other_error", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := newNonStreamingFailoverAccount()
			account.Concurrency = 1
			account.Extra = map[string]any{"openai_responses_supported": true}
			account.Credentials["api_key"] = "fixture"
			account.Credentials["temp_unschedulable_enabled"] = true
			account.Credentials["temp_unschedulable_rules"] = []any{map[string]any{
				"error_code": http.StatusBadRequest, "keywords": []any{tc.keyword},
				"duration_minutes": 10, "scope": TempUnschedScopeAccount,
			}}
			repo := &nonJSONTempUnschedAccountRepo{}
			upstream := &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusBadRequest, Header: http.Header{"Content-Type": {"application/json"}},
				Body: io.NopCloser(strings.NewReader(rejection)),
			}}
			s := newNonStreamingFailoverService()
			s.httpUpstream = upstream
			s.rateLimitService = NewRateLimitService(repo, nil, s.cfg, nil, nil)
			c, rec := newNonStreamingFailoverContext(t)
			SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)
			body := []byte(`{"model":"gpt-5.4","input":"hello","stream":false}`)
			ctx := s.WithOpenAIResponsesHistoryFailover(c.Request.Context(), body, c.Writer.Header())
			_, err := s.Forward(ctx, c, account, body)
			var failure *UpstreamFailoverError
			require.ErrorAs(t, err, &failure)
			require.True(t, failure.ShouldRetryNextAccount())
			require.Len(t, upstream.requests, 1)
			require.Empty(t, rec.Body.String())
			require.Zero(t, repo.modelRateLimitCalls)
			if tc.paused {
				require.Equal(t, 1, repo.tempUnschedCalls)
				require.Equal(t, tc.keyword, gjson.Get(repo.tempReason, "matched_keyword").Str)
				require.False(t, failure.Reason.IsResponsesHistoryFailure())
			} else {
				require.Zero(t, repo.tempUnschedCalls)
				require.Equal(t, OpenAICompactionHistoryFailoverReason, failure.Reason)
				require.False(t, failure.ShouldReportAccountScheduleFailure())
			}
		})
	}
}

func TestOpenAIResponsesHistoryFailoverEncryptedRuleRecovery(t *testing.T) {
	const frame = `{"type":"response.failed","response":{"error":{"type":"invalid_request_error","code":"invalid_encrypted_content","message":"bad history"}}}`
	resetGatewayForwardingSettingsCacheForTest(t)
	publishResponsesHistoryFailover(true, nil)
	s := newNonStreamingFailoverService()
	c, _ := newNonStreamingFailoverContext(t)
	ctx := s.WithOpenAIResponsesHistoryFailover(c.Request.Context(), []byte(`{"input":"hello"}`), nil)
	store := &historyColdRuleStore{listErr: errors.New("rule read failed")}
	BindErrorPassthroughService(c, &ErrorPassthroughService{repo: store, cache: store})
	failure := s.nonStreamingTerminalFailureFailover(ctx, c, newNonStreamingSSEResponse(), newNonStreamingFailoverAccount(), false, "response.failed", []byte(frame), "bad history", nil)
	require.NotNil(t, failure)
	require.Equal(t, 1, store.reads)
	require.Equal(t, 1, store.lists)
	require.Zero(t, store.fills)
	store.listErr = nil
	status := http.StatusUnprocessableEntity
	message := "configured history message"
	store.rules = []*model.ErrorPassthroughRule{{
		Enabled: true, ErrorCodes: []int{http.StatusBadRequest}, Keywords: []string{"invalid_encrypted_content"},
		MatchMode: model.MatchModeAll, ResponseCode: &status, CustomMessage: &message, SkipMonitoring: true,
	}}
	gotStatus, _, gotMessage, matched := failure.ApplyResponsesHistoryRule(c)
	require.True(t, matched)
	require.Equal(t, status, gotStatus)
	require.Equal(t, message, gotMessage)
	require.True(t, c.GetBool(OpsSkipPassthroughKey))
	require.True(t, failure.historyRule.event.SkipMonitoring)
	require.Equal(t, 2, store.reads)
	require.Equal(t, 2, store.lists)
	require.Equal(t, 1, store.fills)
}

func TestOpenAIResponsesHistoryFailoverRulePlatform(t *testing.T) {
	const body = `{"error":{"type":"invalid_request_error","code":"invalid_compaction_state","message":"bad history"}}`
	for _, tc := range []struct {
		name     string
		status   int
		platform string
	}{
		{"http", http.StatusBadRequest, PlatformOpenAI},
		{"sse", http.StatusOK, PlatformDeepseek},
	} {
		for _, cold := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/cold=%t", tc.name, cold), func(t *testing.T) {
				store := &historyColdRuleStore{}
				rules := &ErrorPassthroughService{repo: store, cache: store}
				rule := &model.ErrorPassthroughRule{
					Enabled: true, Platforms: []string{tc.platform}, ErrorCodes: []int{http.StatusBadRequest},
					MatchMode: model.MatchModeAll, PassthroughCode: true, PassthroughBody: true, SkipMonitoring: true,
				}
				store.rules = []*model.ErrorPassthroughRule{rule}
				if !cold {
					rules.setLocalCache(store.rules)
				}
				c, _ := newNonStreamingFailoverContext(t)
				BindErrorPassthroughService(c, rules)
				account := newNonStreamingFailoverAccount()
				account.Platform = PlatformDeepseek
				resp := newNonStreamingSSEResponse()
				resp.StatusCode = tc.status
				failure := newNonStreamingFailoverService().newHistoryFailover(c.Request.Context(), c, resp, account, false, []byte(body), "bad history")
				require.NotNil(t, failure)
				require.Zero(t, store.reads)
				status, _, message, matched := failure.ApplyResponsesHistoryRule(c)
				require.True(t, matched)
				require.Equal(t, http.StatusBadRequest, status)
				require.Equal(t, "bad history", message)
				require.Equal(t, PlatformDeepseek, failure.historyRule.event.Platform)
				require.True(t, failure.historyRule.event.SkipMonitoring)
				if cold {
					require.Equal(t, 1, store.reads)
				} else {
					require.Zero(t, store.reads)
				}
			})
		}
	}
}

func TestOpenAIResponsesHistoryFailoverColdExhaustion(t *testing.T) {
	resetGatewayForwardingSettingsCacheForTest(t)
	publishResponsesHistoryFailover(true, nil)
	const frame = `{"type":"response.failed","error":{"type":"bad_request_error","code":"invalid_compaction_state","message":"outer","extra":"rule-marker"},"response":{"error":{"type":"bad_request_error","code":"invalid_compaction_state","message":"inner"}}}`
	for _, pass := range []bool{false, true} {
		t.Run(fmt.Sprint(pass), func(t *testing.T) {
			store := &historyColdRuleStore{rules: []*model.ErrorPassthroughRule{{
				Enabled: true, ErrorCodes: []int{http.StatusBadGateway}, Keywords: []string{"rule-marker"},
				MatchMode: model.MatchModeAll, PassthroughCode: true, PassthroughBody: true, SkipMonitoring: true,
			}}}
			rules := &ErrorPassthroughService{repo: store, cache: store}
			s := newNonStreamingFailoverService()
			c, _ := newNonStreamingFailoverContext(t)
			BindErrorPassthroughService(c, rules)
			ctx := s.WithOpenAIResponsesHistoryFailover(c.Request.Context(), []byte(`{"input":"hello"}`), nil)
			var last *UpstreamFailoverError
			for _, id := range []int64{1, 2, 3} {
				a := newNonStreamingFailoverAccount()
				a.ID = id
				last = s.nonStreamingTerminalFailureFailover(ctx, c, newNonStreamingSSEResponse(), a, pass, "response.failed", []byte(frame), "inner", nil)
				require.NotNil(t, last)
				require.NotContains(t, string(last.ResponseBody), "rule-marker")
				require.Zero(t, store.reads)
				require.Zero(t, store.lists)
				require.Zero(t, store.fills)
				require.False(t, c.GetBool(OpsSkipPassthroughKey))
			}
			for range 2 {
				status, _, message, matched := last.ApplyResponsesHistoryRule(c)
				require.True(t, matched)
				require.Equal(t, http.StatusBadGateway, status)
				require.Equal(t, "outer", message)
			}
			require.True(t, c.GetBool(OpsSkipPassthroughKey))
			require.Equal(t, 1, store.reads)
			require.Equal(t, 1, store.lists)
			require.Equal(t, 1, store.fills)
		})
	}
}
