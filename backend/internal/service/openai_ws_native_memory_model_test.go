//go:build unit && !red_old

package service

import (
	"bytes"
	"context"
	"strings"
	"testing"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestWSNativeMappedModelSameTokenBorrowsSource(t *testing.T) {
	for _, tc := range []struct {
		name, before, after, target string
		unchanged                   bool
	}{
		{"identical token", `"model":"gpt-5.1",`, "", "gpt-5.1", true},
		{"identical token after input", "", `,"model":"gpt-5.1"`, "gpt-5.1", true},
		{"escaped key", "", `,"\u006dodel":"gpt-5.1"`, "gpt-5.1", true},
		{"escaped token", "", `,"model":"gpt-\u0035.1"`, "gpt-5.1", false},
		{"missing field", "", "", "gpt-5.1", false},
		{"model changed", "", `,"model":"gpt-4o"`, "gpt-5.1", false},
		{"whitespace in model", "", `,"model":" gpt-5.1 "`, "gpt-5.1", false},
		{"html encoding changes", `"model":"model<test>",`, "", "model<test>", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"type":"response.create",` + tc.before + `"input":"` + strings.Repeat("A", 1<<20) + `"` + tc.after + `}`)
			budget := pkghttputil.NewBodyMemoryBudgetWithLimits(16<<20, 12<<20, 8<<20, 8<<20)
			root, releaseRoot := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
			defer releaseRoot()
			ctx, releaseWS, err := pkghttputil.BeginWSRequestBodyMemory(root, 4096, 1)
			require.NoError(t, err)
			defer releaseWS()
			raw, owner, err := pkghttputil.ReadWSBody(ctx, bytes.NewReader(body), int64(len(body)))
			require.NoError(t, err)
			defer owner.Drop()
			baseline := budget.Snapshot().WSUsed
			mem := newWSMaterializer(ctx)
			defer mem.close()
			out, err := mem.setMappedModel(raw, tc.target, gjson.GetBytes(raw, "model"))
			require.NoError(t, err)
			require.NoError(t, mem.err)
			if tc.unchanged {
				require.Same(t, &raw[0], &out[0])
				require.Equal(t, baseline, budget.Snapshot().WSUsed, "no retained output allocation")
			} else {
				// Exercise the original setter as an independent exact-wire
				// reference for escaped, missing, or genuinely changed values.
				want, wantOwner, err := setWSBodyField(ctx, raw, "model", tc.target)
				require.NoError(t, err)
				defer func() { wantOwner.Drop() }()
				require.Equal(t, want, out)
				require.NotSame(t, &raw[0], &out[0])
				wantOwner.Drop()
				wantOwner = nil
			}
			require.Equal(t, body, raw)
			mem.close()
			require.Equal(t, baseline, budget.Snapshot().WSUsed)
		})
	}
}

func TestWSNativeMaterializerBorrowsTheIntermediateOwner(t *testing.T) {
	budget := pkghttputil.NewBodyMemoryBudgetWithLimits(8<<20, 6<<20, 4<<20, 4<<20)
	root, releaseRoot := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
	defer releaseRoot()
	ctx, releaseWS, err := pkghttputil.BeginWSRequestBodyMemory(root, 4096, 1)
	require.NoError(t, err)
	defer releaseWS()
	baseline := budget.Snapshot().WSUsed
	body, sourceOwner, err := pkghttputil.CloneWSBody(ctx, []byte(`{"model":"gpt-5.1","input":"fixture"}`))
	require.NoError(t, err)
	defer func() { sourceOwner.Drop() }()
	mem := newWSMaterializer(ctx)
	defer mem.close()
	first, err := mem.set(body, "input", strings.Repeat("a", 4096))
	require.NoError(t, err)
	last, err := mem.set(first, "input", "short")
	require.NoError(t, err)
	require.Nil(t, mem.outputOwner(body), "the original source is not a materializer output")
	borrowed := mem.outputOwner(first)
	require.NotNil(t, borrowed)
	require.NotSame(t, borrowed, mem.outputOwner(last))
	held := borrowed.Hold()
	defer func() { held.Drop() }()
	lastOwner := mem.take(last)
	require.NotNil(t, lastOwner)
	defer func() { lastOwner.Drop() }()
	mem.close()
	lastOwner.Drop()
	lastOwner = nil
	sourceOwner.Drop()
	sourceOwner = nil
	require.Equal(t, baseline+int64(len(first)), budget.Snapshot().WSUsed, "the consumer still owns precisely the intermediate bytes")
	require.Contains(t, string(first), strings.Repeat("a", 4096))
	held.Drop()
	held = nil
	require.Equal(t, baseline, budget.Snapshot().WSUsed)
}
