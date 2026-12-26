//go:build !red_old

package service

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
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
			require.Equal(t, "invalid_encrypted_content", gjson.GetBytes(err.ResponseBody, "error.code").Str)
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
	require.NoError(t, ops.RefreshRuntimeSettings(ctx))
	require.False(t, enabled())
	require.Contains(t, repo.selectedKeys, key)
	require.Equal(t, 1, repo.getMultipleCalls)
	repo.data[key] = "true"
	require.NoError(t, ops.RefreshRuntimeSettings(ctx))
	require.True(t, enabled())
	require.Equal(t, 2, repo.getMultipleCalls)
	repo.readErr = errors.New("setting refresh failed")
	require.Error(t, ops.RefreshRuntimeSettings(ctx))
	require.True(t, enabled())
	_, _ = settings.GetOpenAINativeHTTPStreamSettings(ctx)
	require.True(t, enabled())
	require.Equal(t, 4, repo.getMultipleCalls)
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
	require.Equal(t, 4, repo.getMultipleCalls)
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
