package service

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// A wrong current parent makes current replay incomplete even when the prior
// turn was complete. The store:false rewrite must use the prior completeness.
func TestOpenAIWSStrictRewriteUsesPreviousTurnCompleteness(t *testing.T) {
	for _, memory := range []bool{false, true} {
		for _, complete := range []bool{false, true} {
			t.Run(fmt.Sprintf("memory=%t/last_complete=%t", memory, complete), func(t *testing.T) {
				cfg := newWSFailLoudTestConfig()
				output := `[{"id":"msg_prior","type":"message","role":"assistant","content":[{"type":"output_text","text":"not retained in tools-only replay"}]}]`
				if complete {
					output = `[]`
				}
				upstream := &openAIWSCaptureConn{events: [][]byte{
					[]byte(`{"type":"response.completed","response":{"id":"resp_previous","model":"gpt-5.1","output":` + output + `,"usage":{"input_tokens":1,"output_tokens":1}}}`),
					[]byte(`{"type":"response.completed","response":{"id":"resp_current","model":"gpt-5.1","output":[],"usage":{"input_tokens":2,"output_tokens":1}}}`),
				}}
				pool := newOpenAIWSConnPool(cfg)
				pool.setClientDialerForTest(&openAIWSCaptureDialer{conn: upstream})
				svc := &OpenAIGatewayService{cfg: cfg, cache: &stubGatewayCache{}, httpUpstream: &httpUpstreamRecorder{}, openaiWSResolver: NewOpenAIWSProtocolResolver(cfg), toolCorrector: NewCodexToolCorrector(), openaiWSPool: pool}
				account := &Account{ID: 991, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1, Credentials: map[string]any{"api_key": "synthetic"}, Extra: map[string]any{"responses_websockets_v2_enabled": true}}
				var budget *pkghttputil.BodyMemoryBudget
				if memory {
					budget = pkghttputil.NewBodyMemoryBudget(64 << 20)
				}
				server, done := startWSIngressTestServer(t, svc, account, budget)
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				client, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
				require.NoError(t, err)
				defer func() { _ = client.CloseNow() }()
				for _, frame := range []string{
					`{"type":"response.create","model":"gpt-5.1","store":false,"input":[{"type":"input_text","text":"alpha"}]}`,
					`{"type":"response.create","model":"gpt-5.1","store":false,"previous_response_id":"resp_wrong_parent","input":[{"type":"input_text","text":"beta"}]}`,
				} {
					require.NoError(t, client.Write(ctx, coderws.MessageText, []byte(frame)))
					_, reply, err := client.Read(ctx)
					require.NoError(t, err)
					require.Equal(t, "response.completed", gjson.GetBytes(reply, "type").String())
				}
				require.NoError(t, client.Close(coderws.StatusNormalClosure, "done"))
				select {
				case err := <-done:
					require.NoError(t, err)
				case <-ctx.Done():
					t.Fatal("WebSocket did not release")
				}
				upstream.mu.Lock()
				defer upstream.mu.Unlock()
				require.Len(t, upstream.writes, 2)
				body := requestToJSONString(upstream.writes[1])
				if complete {
					require.False(t, gjson.Get(body, "previous_response_id").Exists())
					require.Equal(t, int64(2), gjson.Get(body, "input.#").Int())
					require.Equal(t, "alpha", gjson.Get(body, "input.0.text").String())
				} else {
					require.Equal(t, "resp_wrong_parent", gjson.Get(body, "previous_response_id").String())
					require.Equal(t, int64(1), gjson.Get(body, "input.#").Int())
				}
				if budget != nil {
					require.Zero(t, budget.Snapshot().Used)
					require.Zero(t, budget.Snapshot().WSUsed)
				}
			})
		}
	}
}
