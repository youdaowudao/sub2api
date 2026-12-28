//go:build !red_old

package service

import (
	"context"
	"strings"
	"testing"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/stretchr/testify/require"
)

func TestOpenAIWSHTTPBridgeCompactionMemoryOwners(t *testing.T) {
	for _, compacted := range []bool{false, true} {
		name := "missing_result"
		if compacted {
			name = "compaction_after_message"
		}
		t.Run(name, func(t *testing.T) {
			budget := pkghttputil.NewBodyMemoryBudget(16 << 20)
			ctx, release := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
			defer release()
			ctx, end, err := pkghttputil.BeginWSRequestBodyMemory(ctx, 1<<20)
			require.NoError(t, err)
			defer end()
			base := budget.Snapshot().WSUsed
			source, err := newWSMemoryReplay(ctx, 2, true)
			require.NoError(t, err)
			defer source.drop()
			large := strings.Repeat("x", 128<<10)
			first, last := "retained", large
			keep, start := 1, 0
			if compacted {
				first, last = large, "retained"
				keep, start = 0, 1
			}
			for _, raw := range []string{first, last} {
				body, owner, cloneErr := pkghttputil.CloneWSBody(ctx, []byte(raw))
				require.NoError(t, cloneErr)
				source.appendView(body, owner)
				owner.Drop()
			}
			combine := func() (wsMemoryReplay, error) {
				if compacted {
					return bridgeMemoryReplayWindow(ctx, wsMemoryReplay{}, &source, keep, start)
				}
				return bridgeMemoryReplayWindow(ctx, source, nil, keep, start)
			}
			used := budget.Snapshot().WSUsed
			require.True(t, budget.SetLimit(2*used))
			_, err = combine()
			require.ErrorIs(t, err, pkghttputil.ErrRequestBodyMemoryBudget)
			require.Equal(t, used, budget.Snapshot().WSUsed)
			require.True(t, budget.SetLimit(16<<20))
			next, err := combine()
			require.NoError(t, err)
			defer next.drop()
			require.Len(t, next.items, 1)
			require.NotSame(t, source.headers, next.headers)
			require.Same(t, source.owners[start], next.owners[0])
			require.NotSame(t, &source.items[start], &next.items[0])
			require.NotSame(t, &source.owners[start], &next.owners[0])
			source.drop()
			require.Equal(t, "retained", string(next.items[0]))
			require.Less(t, budget.Snapshot().WSUsed-base, int64(len(large)))
			require.Greater(t, budget.Snapshot().WSUsed, base)
			next.drop()
			require.Equal(t, base, budget.Snapshot().WSUsed)
		})
	}
}
