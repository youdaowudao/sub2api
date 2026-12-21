//go:build unit && !red_old

package service

import (
	"context"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestWSMixedToolOutputProbeDoesNotSpendDecodeBudget(t *testing.T) {
	// The shared adapter accepts mixed arrays and serializes their full
	// original content. A late non-object must not charge abandoned views.
	raw := `{"type":"custom_tool_call_output","call_id":"c","output":[` + strings.Repeat(`{"type":"input_text","text":"a"},`, 10000) + `"tail"]}`
	body := []byte(`{"model":"gpt-5","tools":[{"type":"custom","name":"fixture"}],"input":[` + raw + `]}`)
	budget := pkghttputil.NewBodyMemoryBudget(12 << 20)
	root, releaseRoot := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
	defer releaseRoot()
	ctx, release, err := pkghttputil.BeginWSRequestBodyMemory(root, 1<<20)
	require.NoError(t, err)
	defer release()
	owner, err := pkghttputil.ReserveWSBodyMemoryOwner(ctx, int64(len(body)))
	require.NoError(t, err)
	defer owner.Drop()
	mem := newWSMaterializer(ctx)
	defer mem.close()
	before := budget.Snapshot()
	item := gjson.Get(openAIWSPayloadStringView(body), "input.0")
	_, _, eligible, err := wsDecodeRawToolOutput(mem.rawView(item.Raw), mem)
	require.NoError(t, err)
	require.False(t, eligible)
	require.Equal(t, before, budget.Snapshot(), "mixed arrays must not retain speculative content views or deny an application")
	want, wantMapping, err := adaptResponsesClientToolsForFunctionUpstreamWithMapping(body, "OpenAI", apicompat.ResponsesClientToolMapping{})
	require.NoError(t, err)
	got, gotMapping, err := adaptResponsesClientToolsForFunctionUpstreamWithMemory(body, "OpenAI", apicompat.ResponsesClientToolMapping{}, mem)
	require.NoError(t, err)
	require.JSONEq(t, string(want), string(got))
	require.Equal(t, wantMapping, gotMapping)
	require.Equal(t, before.WSDenied, budget.Snapshot().WSDenied)
}
