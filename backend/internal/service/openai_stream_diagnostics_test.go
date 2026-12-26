//go:build !red_old

package service

import (
	"context"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestStreamDiagnosticsRuntime(t *testing.T) {
	previous := streamDiagnosticsRuntime.Swap(nil)
	t.Cleanup(func() { streamDiagnosticsRuntime.Store(previous) })
	now := time.Now()
	const key = SettingKeyOpenAIStreamDiagnosticsUntil
	require.False(t, streamDiagnosticsActive(now.UnixMilli(), now))
	require.True(t, streamDiagnosticsActive(now.Add(168*time.Hour).UnixMilli(), now))
	for _, raw := range []string{"", "0", "true", "-1", "bad", strconv.FormatInt(now.Add(-time.Hour).UnixMilli(), 10), strconv.FormatInt(now.Add(169*time.Hour).UnixMilli(), 10)} {
		require.Zero(t, parseStreamDiagnosticsUntil(raw))
	}
	ctx := context.Background()
	repo := &upstreamBalanceSettingTestRepo{gatewayTTLSettingRepo: gatewayTTLSettingRepo{data: map[string]string{}}}
	ops := &OpsService{settingRepo: repo, openAIGatewayService: &OpenAIGatewayService{}}
	require.Nil(t, newStreamOutputTrace())
	repo.data[key] = strconv.FormatInt(now.Add(24*time.Hour).UnixMilli(), 10)
	require.NoError(t, ops.RefreshRuntimeSettings(ctx))
	require.Contains(t, repo.selectedKeys, key)
	require.NotNil(t, newStreamOutputTrace())
	require.Equal(t, 1, repo.getMultipleCalls)
	// A save wins over an in-flight refresh; an expired cache is not a new window.
	before := streamDiagnosticsRuntime.Load()
	publishStreamDiagnosticsWrite(map[string]string{key: "0"})
	require.False(t, streamDiagnosticsRuntime.CompareAndSwap(before, &streamDiagnosticsConfig{until: now.Add(time.Hour).UnixMilli()}))
	require.Nil(t, newStreamOutputTrace())
	require.NoError(t, ops.RefreshRuntimeSettings(ctx))
	require.NotNil(t, newStreamOutputTrace())
	publishStreamDiagnosticsWrite(map[string]string{SettingKeyOpsMonitoringEnabled: "false"})
	require.Nil(t, newStreamOutputTrace())
	publishStreamDiagnosticsWrite(map[string]string{SettingKeyOpsMonitoringEnabled: "true"})
	require.NotNil(t, newStreamOutputTrace())
	repo.data[key] = strconv.FormatInt(now.Add(-time.Millisecond).UnixMilli(), 10)
	require.NoError(t, ops.RefreshRuntimeSettings(ctx))
	require.Nil(t, newStreamOutputTrace())
}

func TestStreamDiagnosticsFailureBoundary(t *testing.T) {
	previous := streamDiagnosticsRuntime.Swap(nil)
	t.Cleanup(func() { streamDiagnosticsRuntime.Store(previous) })
	const relayWithSequence = `data: {"type":"response.relay_ready","sequence_number":0}` + "\n\n"
	const unknown = `data: {"type":"private-extension","private":"placeholder"}` + "\n\n"
	const reasoning = `data: {"type":"response.output_item.added","item":{"type":"reasoning","encrypted_content":"placeholder"}}` + "\n\n"
	const tool = `data: {"type":"response.function_call_arguments.delta","delta":"placeholder"}` + "\n\n"
	until := strconv.FormatInt(time.Now().Add(time.Hour).UnixMilli(), 10)
	for _, tc := range []struct {
		name, deadline, prefix, failure, first     string
		passthrough, text, reasoningSeen, toolSeen bool
	}{
		{"disabled", "0", recoveryTextFrame, recoveryFailedFrame, "", false, false, false, false},
		{"expired", "1", recoveryTextFrame, recoveryFailedFrame, "", false, false, false, false},
		{"passthrough", until, recoveryTextFrame, recoveryFailedFrame, "", true, false, false, false},
		{"only_preamble", until, relayReadyFrame + recoveryCreatedFrame, recoveryFailedFrame, "", false, false, false, false},
		{"relay_extra", until, recoveryCreatedFrame + relayWithSequence + recoveryTextFrame, recoveryFailedFrame, "relay_ready", false, true, false, false},
		{"encrypted", until, reasoning + recoveryTextFrame, recoveryFailedFrame, "output_item_added", false, true, true, false},
		{"unknown_tool", until, unknown + tool + recoveryTextFrame, recoveryFailedFrame, "unknown", false, true, false, true},
		{"bare_error", until, recoveryTextFrame, recoveryBareErrorFrame, "text_delta", false, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			publishStreamDiagnosticsWrite(map[string]string{SettingKeyOpenAIStreamDiagnosticsUntil: tc.deadline})
			svc := newKeepaliveForwardService(0)
			svc.cfg.Ops.Enabled = true
			c, rec := newKeepaliveForwardContext()
			writeRecoveryQueueHeartbeat(t, c)
			account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
			_, err := runRecoveryHTTPStream(svc, c, account, io.NopCloser(strings.NewReader(tc.prefix+tc.failure)), tc.passthrough)
			require.Error(t, err)
			raw, _ := c.Get(OpsUpstreamErrorsKey)
			events, _ := raw.([]*OpsUpstreamErrorEvent)
			if tc.name == "only_preamble" {
				var failover *UpstreamFailoverError
				require.ErrorAs(t, err, &failover)
				require.Equal(t, queueHeartbeatFrame, rec.Body.String())
				for _, event := range events {
					require.Nil(t, event.StreamOutput)
				}
				return
			}
			require.Contains(t, rec.Body.String(), "hello")
			require.Len(t, events, 1)
			require.Equal(t, openAIStreamFailedAfterOutputKind, events[0].Kind)
			entry := &OpsInsertErrorLogInput{UpstreamErrors: events}
			require.NoError(t, SanitizeOpsUpstreamErrorsForQueue(entry))
			require.NotNil(t, entry.UpstreamErrorsJSON)
			parsed, err := ParseOpsUpstreamErrors(*entry.UpstreamErrorsJSON)
			require.NoError(t, err)
			require.Len(t, parsed, 1)
			summary := parsed[0].StreamOutput
			if tc.first == "" {
				require.Nil(t, summary)
				require.NotContains(t, *entry.UpstreamErrorsJSON, "stream_output")
				return
			}
			require.NotNil(t, summary)
			require.Equal(t, tc.first, summary.FirstEvent)
			require.Equal(t, "written", summary.Write)
			require.Equal(t, tc.text, summary.Written.Text)
			require.Equal(t, tc.reasoningSeen, summary.Written.Reasoning)
			require.Equal(t, tc.toolSeen, summary.Written.Tool)
			require.True(t, summary.QueueHeartbeat)
			if tc.name == "relay_extra" {
				require.Equal(t, 2, summary.DataIndex)
				require.NotNil(t, summary.Sequence)
				require.Zero(t, *summary.Sequence)
			}
			serialized, err := json.Marshal(summary)
			require.NoError(t, err)
			for _, raw := range []string{"placeholder", "private-extension", "hello", "resp_attempt"} {
				require.NotContains(t, string(serialized), raw)
			}
		})
	}
}

func TestStreamDiagnosticsBeforeFailureOnly(t *testing.T) {
	c, _ := newKeepaliveForwardContext()
	trace := &streamOutputTrace{}
	trace.observe(`{"type":"response.created"}`, "response.created", false)
	trace.observe(`{"type":"response.output_item.done","item":{"type":"message","content":[]}}`, "response.output_item.done", true)
	before := trace.failure(c, false, false)
	require.Equal(t, "buffered", before.Write)
	require.False(t, before.Written.Text)
	trace.flushed()
	trace.observe(`{"delta":"a"}`, "response.output_text.delta", true)
	trace.observe(`{"type":"error"}`, "error", true)
	failed := trace.failure(c, true, true)
	require.Equal(t, "write_failed", failed.Write)
	require.False(t, failed.Written.Text)
	require.True(t, failed.Written.Unknown)
	require.Equal(t, "buffered", before.Write)
	trace.flushed()
	require.True(t, trace.failure(c, true, false).Written.Text)
	require.False(t, failed.Written.Text)
	fallback := (&streamOutputTrace{}).failure(c, false, false)
	require.Equal(t, "writer_size", fallback.Reason)
	require.True(t, fallback.Written.Unknown)
}
