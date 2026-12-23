package openai_ws_v2

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
)

type closeRaceUpstream struct {
	rejectAt        int32
	writes          atomic.Int32
	reads           atomic.Int32
	rejected        chan struct{}
	allowClose      chan struct{}
	readClose       chan struct{}
	readBeforeWrite bool
	readErr         error
	writeErr        error
}

func (c *closeRaceUpstream) ReadFrame(ctx context.Context) (coderws.MessageType, []byte, error) {
	if c.reads.Add(1) == 1 && c.rejectAt == 2 {
		// The second request must wait for the first terminal on the client.
		select {
		case <-ctx.Done():
			return 0, nil, ctx.Err()
		default:
		}
		return coderws.MessageText, []byte(`{"type":"response.completed","response":{"id":"first","usage":{"input_tokens":3,"output_tokens":2}}}`), nil
	}
	select {
	case <-c.rejected:
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	}
	if !c.readBeforeWrite {
		select {
		case <-c.allowClose:
		case <-ctx.Done():
			return 0, nil, ctx.Err()
		}
		// Let the write failure be consumed before allowing the read to return.
		timer := time.NewTimer(20 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return 0, nil, ctx.Err()
		}
	}
	close(c.readClose)
	return 0, nil, c.readErr
}

func (c *closeRaceUpstream) WriteFrame(ctx context.Context, _ coderws.MessageType, _ []byte) error {
	if c.writes.Add(1) != c.rejectAt {
		return nil
	}
	close(c.rejected)
	if c.readBeforeWrite {
		select {
		case <-c.readClose:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return c.writeErr
}

func (*closeRaceUpstream) Close() error { return nil }

func TestRelayPreservesPeer1009AcrossWriteFailure(t *testing.T) {
	for _, round := range []int32{1, 2} {
		for _, readFirst := range []bool{true, false} {
			name := "first"
			if round == 2 {
				name = "later"
			}
			if readFirst {
				name += "_read_first"
			} else {
				name += "_write_first"
			}
			t.Run(name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				payload := []byte(`{"type":"response.create","model":"gpt-5.1","input":[]}`)
				var frames []passthroughTestFrame
				if round == 2 {
					frames = []passthroughTestFrame{{msgType: coderws.MessageText, payload: payload}}
				}
				client := newPassthroughTestFrameConn(frames, false)
				upstream := &closeRaceUpstream{
					rejectAt: round, rejected: make(chan struct{}), allowClose: make(chan struct{}),
					readClose: make(chan struct{}), readBeforeWrite: readFirst,
					readErr:  coderws.CloseError{Code: coderws.StatusMessageTooBig, Reason: "broken pipe while rejecting request"},
					writeErr: net.ErrClosed,
				}
				var releaseOnce sync.Once
				var completed []RelayTurnResult
				var beforeCancel RelayExit
				_, exit := Relay(ctx, client, upstream, payload, RelayOptions{
					StartClientAfterFirstDownstream: true,
					WriteTimeout:                    150 * time.Millisecond,
					OnTrace: func(trace RelayTraceEvent) {
						if trace.Stage == "write_first_message_failed" || trace.Stage == "write_upstream_failed" {
							releaseOnce.Do(func() { close(upstream.allowClose) })
						}
					},
					BeforeRelayCancel: func(exit RelayExit) { beforeCancel = exit },
					OnTurnComplete:    func(turn RelayTurnResult) { completed = append(completed, turn) },
				})
				require.NotNil(t, exit)
				require.Equal(t, coderws.StatusMessageTooBig, coderws.CloseStatus(exit.Err))
				require.Equal(t, coderws.StatusMessageTooBig, coderws.CloseStatus(beforeCancel.Err), "the client must receive 1009 before relay cancellation")
				require.Equal(t, "read_upstream", exit.Stage)
				require.Equal(t, round, upstream.writes.Load())
				require.Equal(t, round == 2, exit.WroteDownstream)
				require.Len(t, completed, int(round-1))
				if round == 2 {
					require.Equal(t, 2, completed[0].Usage.OutputTokens)
				}
			})
		}
	}
}

func TestRelayWriteFailureKeepsOriginalErrorWithoutPeer1009(t *testing.T) {
	for _, readErr := range []error{net.ErrClosed, coderws.CloseError{Code: coderws.StatusPolicyViolation}} {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		upstream := &closeRaceUpstream{
			rejectAt: 1, rejected: make(chan struct{}), allowClose: make(chan struct{}), readClose: make(chan struct{}),
			readErr: readErr, writeErr: errors.New("fixture write failure"),
		}
		close(upstream.allowClose)
		client := newPassthroughTestFrameConn(nil, false)
		_, exit := Relay(ctx, client, upstream,
			[]byte(`{"type":"response.create","model":"gpt-5.1"}`),
			RelayOptions{UpstreamDrainTimeout: 100 * time.Millisecond})
		cancel()
		require.NotNil(t, exit)
		require.Equal(t, "write_upstream", exit.Stage)
		require.ErrorIs(t, exit.Err, upstream.writeErr)
	}
}

type prefilledWriteFailedConn struct {
	FrameConn
	err          error
	closeStarted chan struct{}
	closeOnce    sync.Once
}

func (c *prefilledWriteFailedConn) WriteFrame(context.Context, coderws.MessageType, []byte) error {
	return c.err
}

func (c *prefilledWriteFailedConn) Close() error {
	if c.closeStarted != nil {
		c.closeOnce.Do(func() { close(c.closeStarted) })
	}
	return c.FrameConn.Close()
}

func TestRelayFirstWriteFailureDoesNotConsumeRegularData(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	upstream := &prefilledWriteFailedConn{
		FrameConn: newPassthroughTestFrameConn([]passthroughTestFrame{
			{msgType: coderws.MessageText, payload: []byte(`{"type":"response.completed","response":{"id":"not_forwarded","usage":{"input_tokens":3,"output_tokens":2}}}`)},
		}, true),
		err: errors.New("ordinary first write failed"),
	}
	client := newPassthroughTestFrameConn(nil, false)
	var completed, beforeWrite int
	_, exit := Relay(ctx, client, upstream, []byte(`{"type":"response.create","model":"gpt-5.1"}`), RelayOptions{
		OnTurnComplete: func(RelayTurnResult) { completed++ },
		BeforeWriteClient: func(coderws.MessageType, []byte, bool) error {
			beforeWrite++
			return nil
		},
	})
	require.NotNil(t, exit)
	require.ErrorIs(t, exit.Err, upstream.err)
	require.Zero(t, completed)
	require.Zero(t, beforeWrite)
	require.Empty(t, client.Writes())
}

func TestRelayWriteFailureWithoutPeerReadIsBounded(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	client := newPassthroughTestFrameConn(nil, false)
	started := time.Now()
	_, exit := Relay(ctx, client, &errorOnWriteFrameConn{}, []byte(`{"type":"response.create","model":"gpt-5.1"}`), RelayOptions{
		UpstreamDrainTimeout: 50 * time.Millisecond,
	})
	require.NotNil(t, exit)
	require.Equal(t, "write_upstream", exit.Stage)
	require.ErrorContains(t, exit.Err, "write failed: connection refused")
	require.Less(t, time.Since(started), time.Second)
}

func TestRelayWriteFailureWaitHonorsIngressCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reader := newCancelJoinProbeFrameConn()
	var releaseOnce sync.Once
	releaseReader := func() { releaseOnce.Do(func() { close(reader.allowReturn) }) }
	defer releaseReader()
	upstream := &prefilledWriteFailedConn{
		FrameConn: reader, err: errors.New("ordinary write failure"), closeStarted: make(chan struct{}),
	}
	client := newPassthroughTestFrameConn(nil, false)
	writeFailed := make(chan struct{})
	beforeCancel := make(chan RelayExit, 1)
	resultCh := make(chan *RelayExit, 1)
	go func() {
		_, exit := Relay(ctx, client, upstream, []byte(`{"type":"response.create","model":"gpt-5.1"}`), RelayOptions{
			UpstreamDrainTimeout: 1200 * time.Millisecond,
			OnTrace: func(trace RelayTraceEvent) {
				if trace.Stage == "write_first_message_failed" {
					close(writeFailed)
				}
			},
			BeforeRelayCancel: func(exit RelayExit) { beforeCancel <- exit },
		})
		resultCh <- exit
	}()
	select {
	case <-reader.readStarted:
	case <-time.After(time.Second):
		t.Fatal("upstream reader did not start")
	}
	select {
	case <-writeFailed:
	case <-time.After(time.Second):
		t.Fatal("upstream write did not fail")
	}
	// The reader cannot report its exit until allowReturn is released. Keep
	// the peer-close search in progress before canceling the outer ingress.
	select {
	case <-beforeCancel:
		t.Fatal("peer close search ended before cancellation")
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	select {
	case exit := <-beforeCancel:
		require.ErrorIs(t, exit.Err, upstream.err)
	case <-time.After(300 * time.Millisecond):
		t.Fatal("peer close wait ignored ingress cancellation while reader was still settling")
	}
	select {
	case <-upstream.closeStarted:
	case <-time.After(300 * time.Millisecond):
		t.Fatal("upstream transport close did not start after ingress cancellation")
	}
	// Cancellation ends the new wait, but the original ownership rules still
	// join the upstream reader before the relay itself can return.
	select {
	case <-resultCh:
		t.Fatal("relay returned before the upstream reader exited")
	default:
	}
	releaseReader()
	select {
	case exit := <-resultCh:
		require.NotNil(t, exit)
		require.ErrorIs(t, exit.Err, upstream.err)
	case <-time.After(time.Second):
		t.Fatal("relay failed to finish after its reader exited")
	}
}
