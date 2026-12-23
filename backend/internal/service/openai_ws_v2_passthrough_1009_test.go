package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestPassthroughLifecyclePreservesRealUpstream1009(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		later, text bool
	}{
		{},
		{later: true},
		{text: true},
		{later: true, text: true},
	} {
		t.Run(fmt.Sprintf("later=%v_text=%v", tc.later, tc.text), func(t *testing.T) {
			controlCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			var upstreamRequests atomic.Int32
			upstreamDone := make(chan error, 1)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := coderws.Accept(w, r, nil)
				if err != nil {
					upstreamDone <- err
					return
				}
				defer func() { _ = conn.CloseNow() }()
				read := func() error {
					_, frame, err := conn.Read(controlCtx)
					if err == nil {
						if gjson.GetBytes(frame, "type").String() != "response.create" {
							return errors.New("unexpected upstream frame")
						}
						upstreamRequests.Add(1)
					}
					return err
				}
				if err = read(); err != nil {
					upstreamDone <- err
					return
				}
				if tc.later {
					err = conn.Write(controlCtx, coderws.MessageText, []byte(`{"type":"response.completed","response":{"id":"first","model":"gpt-5.1","usage":{"input_tokens":3,"output_tokens":2}}}`))
					if err == nil {
						err = read()
					}
					if err != nil {
						upstreamDone <- err
						return
					}
				}
				if tc.text {
					err = conn.Write(controlCtx, coderws.MessageText, []byte(`{"type":"response.output_text.delta","response_id":"partial","delta":"hello"}`))
					if err != nil {
						upstreamDone <- err
						return
					}
				}
				upstreamDone <- conn.Close(coderws.StatusMessageTooBig, "fixture peer size rejection")
			}))
			defer upstream.Close()

			cfg := passthroughLifecycleConfig()
			cfg.Gateway.OpenAIFirstOutputTimeoutSeconds = 3
			cfg.Gateway.OpenAIWS.IngressInterTurnIdleTimeoutSeconds = 3
			cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 3
			account := passthroughLifecycleAccount()
			account.Credentials["base_url"] = upstream.URL
			svc := newPassthroughLifecycleService(cfg, nil)
			svc.openaiWSPassthroughDialer = newDefaultOpenAIWSClientDialer()
			type settledTurn struct {
				result *OpenAIForwardResult
				err    error
			}
			var turns []settledTurn
			gateway, gatewayDone := startPassthroughLifecycleServerWithHooks(t, controlCtx, svc, account, func(*gin.Context) *OpenAIWSIngressHooks {
				return &OpenAIWSIngressHooks{AfterTurn: func(_ int, result *OpenAIForwardResult, err error) {
					turns = append(turns, settledTurn{result: result, err: err})
				}}
			})
			defer gateway.Close()
			client := dialPassthroughLifecycleClient(t, gateway)
			defer func() { _ = client.CloseNow() }()
			if tc.later {
				completed, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
				require.NoError(t, err)
				require.Equal(t, "response.completed", gjson.GetBytes(completed, "type").String())
				require.NoError(t, client.Write(controlCtx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","stream":false}`)))
			}
			if tc.text {
				payload, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
				require.NoError(t, err)
				require.Equal(t, "hello", gjson.GetBytes(payload, "delta").String())
			}
			_, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
			require.Equal(t, coderws.StatusMessageTooBig, coderws.CloseStatus(err), "client must receive a real 1009 close")
			select {
			case err := <-gatewayDone:
				var closeErr *OpenAIWSClientCloseError
				require.ErrorAs(t, err, &closeErr)
				require.Equal(t, coderws.StatusMessageTooBig, closeErr.StatusCode())
			case <-controlCtx.Done():
				t.Fatal("gateway did not settle peer close")
			}
			select {
			case err := <-upstreamDone:
				require.NoError(t, err)
			case <-controlCtx.Done():
				t.Fatal("peer did not finish close handshake")
			}
			wantTurns := 1
			if tc.later {
				wantTurns++
			}
			require.Equal(t, int32(wantTurns), upstreamRequests.Load())
			require.Len(t, turns, wantTurns)
			if tc.later {
				require.NoError(t, turns[0].err)
				require.Equal(t, 3, turns[0].result.Usage.InputTokens)
				require.Equal(t, 2, turns[0].result.Usage.OutputTokens)
			}
			last := turns[wantTurns-1]
			require.Error(t, last.err)
			require.Nil(t, last.result, "partial text without terminal usage must not invent a billable result")
		})
	}
}

// A slow first upload must still finish before the first-output timer can
// cancel the upstream reader. A canceled read closes a real coder/websocket
// connection, so simulate that transport coupling explicitly.
type slowFirstUploadConn struct {
	*stagedPassthroughConn
	readCanceled chan struct{}
	cancelOnce   sync.Once
	writeDone    atomic.Bool
}

func (c *slowFirstUploadConn) ReadFrame(ctx context.Context) (coderws.MessageType, []byte, error) {
	<-ctx.Done()
	c.cancelOnce.Do(func() { close(c.readCanceled) })
	return 0, nil, ctx.Err()
}

func (c *slowFirstUploadConn) WriteFrame(ctx context.Context, _ coderws.MessageType, _ []byte) error {
	timer := time.NewTimer(1200 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-c.readCanceled:
		return errors.New("upstream reader canceled during first upload")
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		c.writeDone.Store(true)
		return nil
	}
}

func TestPassthroughLifecycleFirstUploadKeepsWriteTimeoutContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	upstream := &slowFirstUploadConn{stagedPassthroughConn: newStagedPassthroughConn(), readCanceled: make(chan struct{})}
	cfg := passthroughLifecycleConfig() // First-output 1s; write timeout 3s.
	svc := newPassthroughLifecycleService(cfg, nil)
	svc.openaiWSPassthroughDialer = &stagedPassthroughDialer{conn: upstream}
	server, serverErr := startPassthroughLifecycleServer(t, ctx, svc, passthroughLifecycleAccount())
	defer server.Close()
	client := dialPassthroughLifecycleClient(t, server)
	defer func() { _ = client.CloseNow() }()
	select {
	case err := <-serverErr:
		require.True(t, upstream.writeDone.Load(), "first-output timer canceled an in-progress upload")
		var failover *UpstreamFailoverError
		require.ErrorAs(t, err, &failover)
	case <-ctx.Done():
		t.Fatal("first-output failure did not settle")
	}
}

type auxiliaryWriteRejectConn struct {
	*stagedPassthroughConn
	rejected            chan struct{}
	writeErr            error
	terminalAfterReject bool
	terminalSent        atomic.Bool
}

func (c *auxiliaryWriteRejectConn) WriteFrame(ctx context.Context, msgType coderws.MessageType, payload []byte) error {
	if gjson.GetBytes(payload, "type").String() == "session.update" {
		close(c.rejected)
		return c.writeErr
	}
	return c.stagedPassthroughConn.WriteFrame(ctx, msgType, payload)
}

func (c *auxiliaryWriteRejectConn) ReadFrame(ctx context.Context) (coderws.MessageType, []byte, error) {
	select {
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	case frame := <-c.frames:
		return frame.messageType, frame.payload, frame.err
	case <-c.rejected:
		timer := time.NewTimer(20 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return 0, nil, ctx.Err()
		case <-timer.C:
			if c.terminalAfterReject && c.terminalSent.CompareAndSwap(false, true) {
				return coderws.MessageText, []byte(`{"type":"response.completed","response":{"id":"active","model":"gpt-5.1","usage":{"input_tokens":3,"output_tokens":2}}}`), nil
			}
			return 0, nil, coderws.CloseError{Code: coderws.StatusMessageTooBig}
		}
	}
}

func TestPassthroughLifecycleAuxiliaryWritePreservesPeer1009(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, writeErr := range []error{errors.New("broken pipe"), coderws.CloseError{Code: coderws.StatusMessageTooBig}} {
		t.Run(writeErr.Error(), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			upstream := &auxiliaryWriteRejectConn{stagedPassthroughConn: newStagedPassthroughConn(), rejected: make(chan struct{}), writeErr: writeErr}
			svc := newPassthroughLifecycleService(passthroughLifecycleConfig(), nil)
			svc.openaiWSPassthroughDialer = &stagedPassthroughDialer{conn: upstream}
			server, serverErr := startPassthroughLifecycleServer(t, ctx, svc, passthroughLifecycleAccount())
			defer server.Close()
			client := dialPassthroughLifecycleClient(t, server)
			defer func() { _ = client.CloseNow() }()
			requirePassthroughUpstreamWrite(t, upstream.stagedPassthroughConn, time.Second)
			upstream.Send(`{"type":"response.completed","response":{"id":"first","model":"gpt-5.1","usage":{"input_tokens":3,"output_tokens":2}}}`)
			_, err := readPassthroughLifecycleFrame(t, client, time.Second)
			require.NoError(t, err)
			require.NoError(t, client.Write(ctx, coderws.MessageText, []byte(`{"type":"session.update","session":{"model":"gpt-5.1"}}`)))
			_, err = readPassthroughLifecycleFrame(t, client, 3*time.Second)
			require.Equal(t, coderws.StatusMessageTooBig, coderws.CloseStatus(err))
			select {
			case err := <-serverErr:
				var closeErr *OpenAIWSClientCloseError
				require.ErrorAs(t, err, &closeErr)
				require.Equal(t, coderws.StatusMessageTooBig, closeErr.StatusCode())
			case <-ctx.Done():
				t.Fatal("auxiliary peer close did not settle")
			}
		})
	}
}

type firstWriteRejectConn struct {
	*stagedPassthroughConn
	err    error
	cancel context.CancelFunc
}

func (c *firstWriteRejectConn) WriteFrame(context.Context, coderws.MessageType, []byte) error {
	if c.cancel != nil {
		c.cancel()
	}
	return c.err
}

func TestPassthroughLifecycleOrdinaryFirstWriteFailureDoesNotSettleTurn(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	upstream := &firstWriteRejectConn{stagedPassthroughConn: newStagedPassthroughConn(), err: errors.New("fixture ordinary write error")}
	upstream.Send(`{"type":"response.completed","response":{"id":"not_forwarded","usage":{"input_tokens":3,"output_tokens":2}}}`)
	svc := newPassthroughLifecycleService(passthroughLifecycleConfig(), nil)
	svc.openaiWSPassthroughDialer = &stagedPassthroughDialer{conn: upstream}
	var settled int
	server, serverErr := startPassthroughLifecycleServerWithHooks(t, ctx, svc, passthroughLifecycleAccount(), func(*gin.Context) *OpenAIWSIngressHooks {
		return &OpenAIWSIngressHooks{AfterTurn: func(int, *OpenAIForwardResult, error) { settled++ }}
	})
	defer server.Close()
	client := dialPassthroughLifecycleClient(t, server)
	defer func() { _ = client.CloseNow() }()
	_, err := readPassthroughLifecycleFrame(t, client, 4*time.Second)
	require.Error(t, err)
	select {
	case err := <-serverErr:
		require.ErrorIs(t, err, upstream.err)
		require.ErrorContains(t, err, "write first upstream websocket request")
		require.Zero(t, settled)
	case <-ctx.Done():
		t.Fatal("ordinary first-write failure did not return")
	}
}

type deadlinePeerCloseConn struct{ *stagedPassthroughConn }

func (c *deadlinePeerCloseConn) ReadFrame(ctx context.Context) (coderws.MessageType, []byte, error) {
	// Model the underlying reader joining with a peer close that was received
	// when the timer fired. Cancellation must not replace that actual close.
	<-ctx.Done()
	return 0, nil, coderws.CloseError{Code: coderws.StatusMessageTooBig}
}

func TestPassthroughDeadlineRetainsPeer1009(t *testing.T) {
	for _, phase := range []openAIWSPassthroughDeadlinePhase{
		openAIWSPassthroughDeadlinePhaseFirstSemantic, openAIWSPassthroughDeadlinePhaseActiveRead,
	} {
		t.Run(fmt.Sprint(phase), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			conn := &openAIWSPassthroughFirstOutputFrameConn{
				inner: &deadlinePeerCloseConn{stagedPassthroughConn: newStagedPassthroughConn()},
				state: openAIWSPassthroughFirstOutputDeadlineState{armed: true, deadline: openAIWSPassthroughFirstOutputDeadline{
					startedAt: time.Now(), timeout: 20 * time.Millisecond, phase: phase,
				}},
			}
			_, _, err := conn.ReadFrame(ctx)
			require.Equal(t, coderws.StatusMessageTooBig, coderws.CloseStatus(err))
		})
	}
}

func TestPassthroughAuxiliaryWriteDrainsTerminalBeforePeer1009(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	upstream := &auxiliaryWriteRejectConn{
		stagedPassthroughConn: newStagedPassthroughConn(), rejected: make(chan struct{}),
		writeErr: errors.New("broken pipe"), terminalAfterReject: true,
	}
	svc := newPassthroughLifecycleService(passthroughLifecycleConfig(), nil)
	svc.openaiWSPassthroughDialer = &stagedPassthroughDialer{conn: upstream}
	var settled []*OpenAIForwardResult
	server, serverErr := startPassthroughLifecycleServerWithHooks(t, ctx, svc, passthroughLifecycleAccount(), func(*gin.Context) *OpenAIWSIngressHooks {
		return &OpenAIWSIngressHooks{AfterTurn: func(_ int, result *OpenAIForwardResult, err error) {
			if result != nil && err == nil {
				settled = append(settled, result)
			}
		}}
	})
	defer server.Close()
	client := dialPassthroughLifecycleClient(t, server)
	defer func() { _ = client.CloseNow() }()
	requirePassthroughUpstreamWrite(t, upstream.stagedPassthroughConn, time.Second)
	upstream.Send(`{"type":"response.output_text.delta","response_id":"active","delta":"hello"}`)
	payload, err := readPassthroughLifecycleFrame(t, client, time.Second)
	require.NoError(t, err)
	require.Equal(t, "hello", gjson.GetBytes(payload, "delta").String())
	require.NoError(t, client.Write(ctx, coderws.MessageText, []byte(`{"type":"session.update","session":{"model":"gpt-5.1"}}`)))
	_, err = readPassthroughLifecycleFrame(t, client, 3*time.Second)
	require.Equal(t, coderws.StatusMessageTooBig, coderws.CloseStatus(err))
	select {
	case err := <-serverErr:
		var closeErr *OpenAIWSClientCloseError
		require.ErrorAs(t, err, &closeErr)
		require.Equal(t, coderws.StatusMessageTooBig, closeErr.StatusCode())
		require.Len(t, settled, 1)
		require.Equal(t, 3, settled[0].Usage.InputTokens)
		require.Equal(t, 2, settled[0].Usage.OutputTokens)
	case <-ctx.Done():
		t.Fatal("terminal drain and peer close did not settle")
	}
}

func TestPassthroughFirstPeer1009RespectsIngressCancellation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	upstream := &firstWriteRejectConn{
		stagedPassthroughConn: newStagedPassthroughConn(),
		err:                   coderws.CloseError{Code: coderws.StatusMessageTooBig}, cancel: cancel,
	}
	svc := newPassthroughLifecycleService(passthroughLifecycleConfig(), nil)
	svc.openaiWSPassthroughDialer = &stagedPassthroughDialer{conn: upstream}
	server, serverErr := startPassthroughLifecycleServer(t, ctx, svc, passthroughLifecycleAccount())
	defer server.Close()
	client := dialPassthroughLifecycleClient(t, server)
	defer func() { _ = client.CloseNow() }()
	_, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
	require.Equal(t, coderws.StatusGoingAway, coderws.CloseStatus(err))
	select {
	case err := <-serverErr:
		var closeErr *OpenAIWSClientCloseError
		require.ErrorAs(t, err, &closeErr)
		require.Equal(t, coderws.StatusGoingAway, closeErr.StatusCode())
	case <-time.After(3 * time.Second):
		t.Fatal("canceled ingress did not settle")
	}
}
