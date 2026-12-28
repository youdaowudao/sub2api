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
	baseline := budget.Snapshot()
	normalize := func(payload []byte) ([]byte, *pkghttputil.WSBodyMemoryOwner, error) {
		return transformWSBody(ctx, payload, func(mem *wsMaterializer) ([]byte, error) {
			out, _, err := normalizeOpenAIResponsesWebSocketCompatibilityBodyWithConfig(nil, payload, account, false, mem)
			return out, err
		})
	}

	out, owner, err := normalize(body)
	require.NoError(t, err)
	require.NotNil(t, owner)
	// The encoder trims the wire newline, but the owner retains the entire backing array.
	held := budget.Snapshot()
	require.Equal(t, int64(cap(out)), held.Used-baseline.Used)
	require.Equal(t, int64(cap(out)), held.WSUsed-baseline.WSUsed)
	require.Equal(t, image+large, gjson.GetBytes(out, "input.0.content.1.image_url").String())
	require.Equal(t, "function_call", gjson.GetBytes(out, "input.1.type").String())
	require.Equal(t, "call_1", gjson.GetBytes(out, "input.2.call_id").String())
	require.Equal(t, "result", gjson.GetBytes(out, "input.2.output").String())
	owner.Drop()
	require.Equal(t, baseline, budget.Snapshot())

	// Leave less than a single content copy. Reject before retaining the result,
	// and return every temporary reservation, including the initial JSON scope.
	filler, err := pkghttputil.ReserveWSBodyMemoryOwner(ctx, baseline.WSLimit-baseline.WSUsed-int64(len(large))/2)
	require.NoError(t, err)
	full := budget.Snapshot()
	require.Equal(t, int64(len(large))/2, full.WSLimit-full.WSUsed)
	out, owner, err = normalize(body)
	require.ErrorIs(t, err, pkghttputil.ErrRequestBodyMemoryBudget)
	require.Nil(t, owner)
	require.Nil(t, out)
	afterRejection := budget.Snapshot()
	require.Equal(t, full.Used, afterRejection.Used)
	require.Equal(t, full.WSUsed, afterRejection.WSUsed)
	require.Equal(t, full.WSDenied+1, afterRejection.WSDenied)

	// The hidden type still has to be rejected even though normal struct
	// decoding sees only text. The ordinary request fully fits this budget.
	control := []byte(`{"model":"gpt-5.4","messages":[{"role":"user","content":[{"TYPE":"text","text":"masked"}]}]}`)
	out, owner, err = normalize(control)
	require.NoError(t, err)
	require.NotNil(t, owner)
	require.Equal(t, "masked", gjson.GetBytes(out, "input.0.content.0.text").String())
	owner.Drop()
	require.Equal(t, afterRejection, budget.Snapshot())

	hidden := []byte(`{"model":"gpt-5.4","messages":[{"role":"user","content":[{"ty\u0070e":"input_\u0061udio","TYPE":"text","text":"masked"}]}]}`)
	out, owner, err = normalize(hidden)
	require.ErrorContains(t, err, "input_audio")
	require.Nil(t, out)
	require.Nil(t, owner)
	require.Equal(t, afterRejection, budget.Snapshot())
	filler.Drop()
	require.Equal(t, baseline.Used, budget.Snapshot().Used)
	require.Equal(t, baseline.WSUsed, budget.Snapshot().WSUsed)
}
