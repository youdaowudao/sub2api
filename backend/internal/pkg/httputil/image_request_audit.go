package httputil

import (
	"context"
	"math"
	"sync/atomic"
)

type imageRequestAuditMemoryKey struct{}

type ImageRequestAuditMemory struct {
	exhausted atomic.Bool
}

// WithImageRequestAuditMemory lets each active audit stage charge its own
// workspace for a restored body and report overload back to submission.
func WithImageRequestAuditMemory(ctx context.Context) (context.Context, *ImageRequestAuditMemory) {
	state := &ImageRequestAuditMemory{}
	return context.WithValue(ctx, imageRequestAuditMemoryKey{}, state), state
}

func (m *ImageRequestAuditMemory) Exhausted() bool { return m != nil && m.exhausted.Load() }

func ImageRequestAuditMemoryEnabled(ctx context.Context) bool {
	return ctx.Value(imageRequestAuditMemoryKey{}) != nil
}

// ReserveImageRequestAuditMemory runs after the stage checks its scope, before
// allocating an audit representation. The caller can hand release to a worker.
func ReserveImageRequestAuditMemory(ctx context.Context, body []byte) (func(), error) {
	state, _ := ctx.Value(imageRequestAuditMemoryKey{}).(*ImageRequestAuditMemory)
	if state == nil {
		return nil, nil
	}
	size, err := imageRequestAuditMemorySize(body)
	if err != nil {
		state.exhausted.Store(true)
		return nil, err
	}
	scope, release := WithRequestBodyMemoryScope(ctx)
	if err := ReserveRequestBodyMemory(scope, size); err != nil {
		state.exhausted.Store(true)
		release()
		return nil, err
	}
	return release, nil
}

func imageRequestAuditMemorySize(body []byte) (int64, error) {
	// Text and media copies, including async Clone, legacy moderation, JSON
	// strings and snapshot text. Structural costs are additional: each JSON
	// object can need a map bucket and several audit segment and slice entries.
	const copies, base, container, member = 8, 64 << 10, 1024, 96
	if int64(len(body)) > (math.MaxInt64-base)/copies {
		return 0, ErrRequestBodyMemoryBudget
	}
	size := copies*int64(len(body)) + base
	var containers, members int64
	inString, escaped := false, false
	for _, ch := range body {
		if inString {
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inString = false
			}
			continue
		}
		switch ch {
		case '"':
			inString = true
		case '{', '[':
			containers++
		case ':', ',':
			members++
		}
	}
	if containers > (math.MaxInt64-size)/container {
		return 0, ErrRequestBodyMemoryBudget
	}
	size += container * containers
	if members > (math.MaxInt64-size)/member {
		return 0, ErrRequestBodyMemoryBudget
	}
	return size + member*members, nil
}
