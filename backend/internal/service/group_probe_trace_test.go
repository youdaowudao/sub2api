//go:build !red_old

package service

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGroupProbeTraceTracksWireModelAndPhysicalAttempts(t *testing.T) {
	trace := NewGroupProbeTrace(&Group{ID: 1, Name: "group"}, "admin-test-session", nil)
	ctx := WithGroupProbeTrace(context.Background(), trace)
	trace.BeginForward(&Account{ID: 1, Name: "first", Platform: PlatformOpenAI})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/v1/responses", bytes.NewBufferString(`{"model":"upstream-a","input":"hi"}`))
	require.NoError(t, err)
	finish, err := BeginGroupProbeHTTPAttempt(req, "")
	require.NoError(t, err)
	finish(&http.Response{StatusCode: http.StatusTooManyRequests}, nil)
	trace.CompleteForward(1, "upstream-a", errors.New("failed"))
	trace.BeginForward(&Account{ID: 2, Name: "second", Platform: PlatformOpenAI})
	req, err = http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/v1/responses", bytes.NewBufferString(`{"model":"upstream-b","input":"hi"}`))
	require.NoError(t, err)
	finish, err = BeginGroupProbeHTTPAttempt(req, "")
	require.NoError(t, err)
	finish(&http.Response{StatusCode: http.StatusOK}, nil)
	trace.CompleteForward(2, "upstream-b", nil)
	pending, complete := trace.Snapshot()
	require.True(t, complete)
	require.Equal(t, "forward_complete", pending[1].Status)
	trace.ConfirmTerminal(true, "")
	rows, complete := trace.Snapshot()
	require.True(t, complete)
	require.Len(t, rows, 2)
	require.Equal(t, "failed", rows[0].Status)
	require.Equal(t, "upstream-a", rows[0].UpstreamModel)
	require.Equal(t, "success", rows[1].Status)
	require.Equal(t, "upstream-b", rows[1].UpstreamModel)
	require.Equal(t, "switch", rows[1].Action)
}

func TestGroupProbeTraceRejectsMappedMediaBeforeDispatch(t *testing.T) {
	trace := NewGroupProbeTrace(&Group{ID: 1}, "admin-test-session", nil)
	trace.BeginForward(&Account{ID: 1, Platform: PlatformOpenAI})
	ctx := WithGroupProbeTrace(context.Background(), trace)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/v1/responses", bytes.NewBufferString(`{"model":"gpt-image-1","input":"hi"}`))
	require.NoError(t, err)
	_, err = BeginGroupProbeHTTPAttempt(req, "")
	require.ErrorIs(t, err, ErrGroupProbeLocalGuard)
	require.NotEmpty(t, trace.BlockedReason())
	rows, _ := trace.Snapshot()
	require.Empty(t, rows)
}

func TestGroupProbeTraceUnconfirmedTransportNeverComplete(t *testing.T) {
	trace := NewGroupProbeTrace(&Group{ID: 1}, "admin-session", nil)
	trace.BeginForward(&Account{ID: 1, Platform: PlatformGemini})
	ctx := WithGroupProbeTrace(context.Background(), trace)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/v1beta/models/gemini-text:generateContent", bytes.NewBufferString(`{"contents":[{"parts":[{"text":"hi"}]}]}`))
	require.NoError(t, err)
	finish, err := BeginGroupProbeHTTPAttempt(req, "")
	require.NoError(t, err)
	finish(nil, errors.New("connection closed"))
	trace.CompleteForward(1, "gemini-text", errors.New("connection closed"))
	rows, complete := trace.Snapshot()
	require.False(t, complete)
	require.Len(t, rows, 1)
	require.Equal(t, "transport_unconfirmed", rows[0].Status)
}

func TestGroupProbeTraceVertexNativePathModel(t *testing.T) {
	for _, action := range []string{"rawPredict", "streamRawPredict"} {
		t.Run(action, func(t *testing.T) {
			trace := NewGroupProbeTrace(&Group{ID: 1}, "admin-session", nil)
			trace.BeginForward(&Account{ID: 1, Platform: PlatformAnthropic})
			ctx := WithGroupProbeTrace(context.Background(), trace)
			model := "claude-sonnet-4-5@20250929"
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/v1/projects/test/locations/global/publishers/anthropic/models/"+model+":"+action, bytes.NewBufferString(`{"anthropic_version":"vertex-2023-10-16","messages":[{"role":"user","content":"hi"}]}`))
			require.NoError(t, err)
			finish, err := BeginGroupProbeHTTPAttempt(req, "")
			require.NoError(t, err)
			finish(&http.Response{StatusCode: http.StatusOK}, nil)
			trace.CompleteForward(1, model, nil)
			trace.ConfirmTerminal(true, "")
			rows, complete := trace.Snapshot()
			require.True(t, complete)
			require.Len(t, rows, 1)
			require.Equal(t, model, rows[0].UpstreamModel)
		})
	}
}

func TestGroupProbeNeverBindsCustomerResponseAffinity(t *testing.T) {
	ctx := WithGroupProbeTrace(context.Background(), NewGroupProbeTrace(&Group{ID: 10}, "admin-only", nil))
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil).WithContext(ctx)
	svc := &OpenAIGatewayService{}
	account := &Account{ID: 11, Platform: PlatformOpenAI}
	svc.bindHTTPResponseAccount(ctx, c, account, "resp_probe")
	got, err := svc.getOpenAIWSStateStore().GetResponseAccount(context.Background(), 0, "resp_probe")
	require.NoError(t, err)
	require.Zero(t, got)
	// Control: real customer response still binds to its own group, and
	// the same response ID cannot have been installed in group zero.
	groupID := int64(10)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Set("api_key", &APIKey{ID: 4, GroupID: &groupID})
	SetOpenAIHTTPResponseOwner(c, 5, 4)
	svc.bindHTTPResponseAccount(context.Background(), c, account, "resp_customer")
	got, err = svc.getOpenAIWSStateStore().GetResponseAccount(context.Background(), 10, "resp_customer")
	require.NoError(t, err)
	require.Equal(t, account.ID, got)
}

type groupProbeLiteGroupRepo struct {
	GroupRepository
	liteReads int
}

func (r *groupProbeLiteGroupRepo) GetByIDLite(_ context.Context, id int64) (*Group, error) {
	r.liteReads++
	return &Group{ID: id, Platform: PlatformOpenAI, Status: StatusActive}, nil
}
func (r *groupProbeLiteGroupRepo) GetByID(context.Context, int64) (*Group, error) {
	panic("group probe must not read count-aggregated group detail")
}

func TestGroupProbeReadsGroupPolicyOnlyOnce(t *testing.T) {
	repo := &groupProbeLiteGroupRepo{}
	admin := &adminServiceImpl{groupRepo: repo}
	group, err := admin.GetGroupForTest(context.Background(), 5)
	require.NoError(t, err)
	require.EqualValues(t, 5, group.ID)
	require.Equal(t, 1, repo.liteReads)
}

func TestGroupProbeTraceDoesNotEmitSuccessForIncompleteProtocol(t *testing.T) {
	var events []GroupProbeAttempt
	trace := NewGroupProbeTrace(&Group{ID: 1}, "admin-session", func(row GroupProbeAttempt) { events = append(events, row) })
	trace.BeginForward(&Account{ID: 1, Platform: PlatformOpenAI})
	ctx := WithGroupProbeTrace(context.Background(), trace)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/v1/responses", bytes.NewBufferString(`{"model":"gpt-5.1","input":"hi"}`))
	require.NoError(t, err)
	finish, err := BeginGroupProbeHTTPAttempt(req, "")
	require.NoError(t, err)
	finish(&http.Response{StatusCode: http.StatusOK}, nil)
	trace.CompleteForward(1, "gpt-5.1", nil)
	trace.ConfirmTerminal(false, "The response was incomplete")
	rows, complete := trace.Snapshot()
	require.False(t, complete)
	require.Len(t, rows, 1)
	require.Equal(t, "incomplete", rows[0].Status)
	for _, event := range events {
		require.NotEqual(t, "success", event.Status)
	}
}

func TestGroupProbeRejectsKnownVoiceAndTranscriptionModels(t *testing.T) {
	for _, model := range []string{"grok-voice-latest", "xai/grok-voice-latest", "whisper-1", "openai/whisper-large-v3"} {
		require.NotEmpty(t, GroupProbeModelReason(PlatformOpenAI, model), model)
	}
}

func TestGroupProbeOpsUsesActuallyReturnedResponseRatherThanLastFallback(t *testing.T) {
	trace := NewGroupProbeTrace(&Group{ID: 1}, "admin-test", nil)
	trace.BeginForward(&Account{ID: 2, Platform: PlatformOpenAI})
	ctx := WithGroupProbeTrace(context.Background(), trace)
	dispatch := func(action string) int {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/v1/responses", bytes.NewBufferString(`{"model":"grok-4","input":"hi"}`))
		require.NoError(t, err)
		finish, sequence, err := BeginGroupProbeHTTPAttemptTracked(req, action)
		require.NoError(t, err)
		finish(&http.Response{StatusCode: http.StatusForbidden}, nil)
		return sequence
	}
	first := dispatch("")
	second := dispatch("transport_retry")
	trace.RecordTransportAttemptReason(first, "CLI compatibility denial")
	trace.RecordTransportAttemptReason(second, "Official API fallback denied")
	trace.AttributeReturnedResponse(first)
	trace.RecordOpsError(OpsUpstreamErrorEvent{AccountID: 2, UpstreamStatusCode: http.StatusForbidden, Message: "Upstream error"})
	rows, _ := trace.Snapshot()
	require.Len(t, rows, 2)
	require.Equal(t, "CLI compatibility denial", rows[0].Error)
	require.Equal(t, "Official API fallback denied", rows[1].Error)
	// A new dispatch must not inherit the earlier returned-response pointer.
	third := dispatch("retry")
	require.Equal(t, 3, third)
	trace.RecordOpsError(OpsUpstreamErrorEvent{AccountID: 2, UpstreamStatusCode: http.StatusForbidden, Message: "New dispatch denial"})
	rows, _ = trace.Snapshot()
	require.Equal(t, "CLI compatibility denial", rows[0].Error)
	require.Equal(t, "Official API fallback denied", rows[1].Error)
	require.Equal(t, "New dispatch denial", rows[2].Error)
}

func TestGroupProbeUnavailablePluginIsLocalNotUpstreamFailure(t *testing.T) {
	manager := &PluginManager{}
	manager.route.Store(&pluginRoute{pluginID: 1, rolloutPercent: 100, unavailable: "synthetic unavailable"})
	account := &Account{ID: 2, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	trace := NewGroupProbeTrace(&Group{ID: 1}, "admin-test", nil)
	trace.BeginForward(account)
	ctx := WithGroupProbeTrace(context.Background(), trace)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/v1/responses", bytes.NewBufferString(`{"model":"gpt-5.1","input":"hi"}`))
	require.NoError(t, err)
	resp, handled, err := manager.RoundTripOpenAIOAuth(ctx, req, "", account)
	require.True(t, handled)
	require.Nil(t, resp)
	require.ErrorIs(t, err, ErrGroupProbeLocalGuard)
	rows, _ := trace.Snapshot()
	require.Empty(t, rows)
	require.Contains(t, trace.BlockedReason(), "request not sent")
	resp, handled, err = manager.RoundTripOpenAIOAuth(context.Background(), req.WithContext(context.Background()), "", account)
	require.True(t, handled)
	require.Nil(t, resp)
	require.Error(t, err)
	require.False(t, IsGroupProbeLocalGuard(err))
}

func TestGroupProbeRetainsPostOutputFailureReason(t *testing.T) {
	trace := NewGroupProbeTrace(&Group{ID: 1}, "probe-post-output", nil)
	trace.BeginForward(&Account{ID: 1, Platform: PlatformOpenAI})
	ctx := WithGroupProbeTrace(context.Background(), trace)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/v1/responses", bytes.NewBufferString(`{"model":"gpt-5.1","input":"hi"}`))
	require.NoError(t, err)
	finish, err := BeginGroupProbeHTTPAttempt(req, "")
	require.NoError(t, err)
	finish(&http.Response{StatusCode: http.StatusOK}, nil)
	trace.RecordOpsError(OpsUpstreamErrorEvent{AccountID: 1, Kind: "stream_failed_after_output", Message: "Selected model is at capacity", UpstreamStatusCode: http.StatusBadGateway})
	trace.CompleteForward(1, "gpt-5.1", errors.New("upstream response incomplete"))
	rows, _ := trace.Snapshot()
	require.Len(t, rows, 1)
	require.Equal(t, "failed", rows[0].Status)
	require.Equal(t, "Selected model is at capacity", rows[0].Error)
}
