//go:build !red_old

package service

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	pluginv1 "github.com/Wei-Shaw/sub2api/pkg/pluginapi/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

// The real runtime handles the plugin protocol over this synthetic first-frame
// stream. The body sender still runs and completes as in production.
type groupProbeFirstFramePluginClient struct {
	pluginv1.TransportPluginClient
	stream *groupProbeFirstFramePluginStream
}

func (c *groupProbeFirstFramePluginClient) Forward(context.Context, ...grpc.CallOption) (pluginv1.TransportPlugin_ForwardClient, error) {
	return c.stream, nil
}

type groupProbeFirstFramePluginStream struct {
	pluginv1.TransportPlugin_ForwardClient
	done        chan struct{}
	started     bool
	requestSent bool
	recvErr     error
}

func (s *groupProbeFirstFramePluginStream) Send(frame *pluginv1.ForwardRequest) error {
	if frame.GetStart() != nil {
		s.started = true
	}
	return nil
}

func (s *groupProbeFirstFramePluginStream) CloseSend() error {
	close(s.done)
	return nil
}

func (s *groupProbeFirstFramePluginStream) Recv() (*pluginv1.ForwardResponse, error) {
	<-s.done
	if s.recvErr != nil {
		return nil, s.recvErr
	}
	return &pluginv1.ForwardResponse{Frame: &pluginv1.ForwardResponse_Error{
		Error: &pluginv1.ForwardResponseError{Code: "SYNTHETIC_PLUGIN_FAILURE", Message: "synthetic first frame", RequestSent: s.requestSent},
	}}, nil
}

func TestGroupProbePluginFirstErrorFrameOnlyRetractsConfirmedUnsentDispatch(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		requestSent, history bool
		recvErr              error
	}{
		{name: "unsent"},
		{name: "unsent-after-real-attempt", history: true},
		{name: "sent", requestSent: true},
		{name: "unknown-recv", recvErr: errors.New("synthetic interrupted receive")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var events []GroupProbeAttempt
			trace := NewGroupProbeTrace(&Group{ID: 1}, "admin-test", func(row GroupProbeAttempt) { events = append(events, row) })
			ctx := WithGroupProbeTrace(context.Background(), trace)
			account := &Account{ID: 2, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
			if tc.history {
				trace.BeginForward(&Account{ID: 1, Platform: PlatformOpenAI})
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/v1/responses", strings.NewReader(`{"model":"gpt-4o","input":"hi"}`))
				require.NoError(t, err)
				finish, err := BeginGroupProbeHTTPAttempt(req, "")
				require.NoError(t, err)
				finish(&http.Response{StatusCode: http.StatusTooManyRequests}, nil)
				trace.CompleteForward(1, "gpt-4o", errors.New("busy"))
			}
			trace.BeginForward(account)
			run := func(ctx context.Context) error {
				stream := &groupProbeFirstFramePluginStream{done: make(chan struct{}), requestSent: tc.requestSent, recvErr: tc.recvErr}
				runtime := &pluginRuntime{api: &groupProbeFirstFramePluginClient{stream: stream}}
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/v1/responses", strings.NewReader(`{"model":"gpt-5.1","input":"hi"}`))
				require.NoError(t, err)
				resp, err := runtime.roundTrip(ctx, req, "", account)
				require.Nil(t, resp)
				require.True(t, stream.started)
				return err
			}
			err := run(ctx)
			rows, _ := trace.Snapshot()
			if !tc.requestSent && tc.recvErr == nil {
				require.ErrorIs(t, err, ErrGroupProbeLocalGuard)
				require.Contains(t, trace.BlockedReason(), "no upstream request was sent")
				if tc.history {
					require.Len(t, rows, 1)
					require.Equal(t, int64(1), rows[0].AccountID)
					require.Equal(t, "failed", rows[0].Status)
				} else {
					require.Empty(t, rows)
				}
				require.Equal(t, "not_sent", events[len(events)-1].Status, "the provisional SSE row must be removed")
			} else {
				require.Error(t, err)
				require.False(t, IsGroupProbeLocalGuard(err))
				require.Empty(t, trace.BlockedReason())
				require.Len(t, rows, 1)
				require.Equal(t, "transport_unconfirmed", rows[0].Status)
			}
			// Ordinary customers still receive the original typed plugin error,
			// even when that error reports a proven unsent upstream request.
			err = run(context.Background())
			require.False(t, IsGroupProbeLocalGuard(err))
			if tc.recvErr == nil {
				var transportErr *PluginTransportError
				require.ErrorAs(t, err, &transportErr)
				require.Equal(t, tc.requestSent, transportErr.RequestSent)
				require.Equal(t, "SYNTHETIC_PLUGIN_FAILURE", transportErr.Code)
			} else {
				require.Error(t, err)
			}
		})
	}
}
