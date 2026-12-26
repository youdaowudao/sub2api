//go:build unit

package service

import (
	"context"
	"strings"
	"testing"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestWSLegacyMessagesAudioValidationMemory(t *testing.T) {
	const image = "data:image/png;base64,"
	large := strings.Repeat("A", 128<<10)
	body := []byte(`{"model":"gpt-5.4","messages":[{"role":"user","content":[{"type":"text","text":"caption"},{"type":"image_url","image_url":{"url":"` + image + large + `"}}]},{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{}"}}]},{"role":"tool","tool_call_id":"call_1","content":"result"}]}`)
	account := &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	budget := pkghttputil.NewBodyMemoryBudget(32 << 20)
	ctx, done := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
	defer done()
	ctx, wsDone, err := pkghttputil.BeginWSRequestBodyMemory(ctx, 16)
	require.NoError(t, err)
	defer wsDone()
	baseline := budget.Snapshot().Used
	normalize := func(payload []byte) ([]byte, *pkghttputil.WSBodyMemoryOwner, error) {
		return transformWSBody(ctx, payload, func(mem *wsMaterializer) ([]byte, error) {
			out, _, err := normalizeOpenAIResponsesWebSocketCompatibilityBodyWithConfig(nil, payload, account, false, mem)
			return out, err
		})
	}

	out, owner, err := normalize(body)
	require.NoError(t, err)
	require.NotNil(t, owner)
	require.Equal(t, baseline+int64(len(out)), budget.Snapshot().Used)
	require.Equal(t, image+large, gjson.GetBytes(out, "input.0.content.1.image_url").String())
	require.Equal(t, "function_call", gjson.GetBytes(out, "input.1.type").String())
	require.Equal(t, "call_1", gjson.GetBytes(out, "input.2.call_id").String())
	require.Equal(t, "result", gjson.GetBytes(out, "input.2.output").String())
	owner.Drop()
	require.Equal(t, baseline, budget.Snapshot().Used)

	// Leave less than a single content copy. Reject before retaining the result,
	// and return every temporary reservation, including the initial JSON scope.
	snapshot := budget.Snapshot()
	filler, err := pkghttputil.ReserveWSBodyMemoryOwner(ctx, snapshot.WSLimit-snapshot.WSUsed-int64(len(large))/2)
	require.NoError(t, err)
	full := budget.Snapshot().Used
	out, owner, err = normalize(body)
	require.ErrorIs(t, err, pkghttputil.ErrRequestBodyMemoryBudget)
	require.Nil(t, owner)
	require.Nil(t, out)
	require.Equal(t, full, budget.Snapshot().Used)

	// The hidden type still has to be rejected even though normal struct
	// decoding sees only text. The ordinary request fully fits this budget.
	hidden := []byte(`{"model":"gpt-5.4","messages":[{"role":"user","content":[{"ty\u0070e":"input_\u0061udio","TYPE":"text","text":"masked"}]}]}`)
	out, owner, err = normalize(hidden)
	require.ErrorContains(t, err, "input_audio")
	require.Nil(t, out)
	require.Nil(t, owner)
	require.Equal(t, full, budget.Snapshot().Used)
	filler.Drop()
	require.Equal(t, baseline, budget.Snapshot().Used)
}
