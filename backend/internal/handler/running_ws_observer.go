package handler

import (
	"context"
	"sync"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Metadata may be resolved before or after BeforeTurn depending on the WS
// transport. Keep it tagged with the logical turn; never use an idle connection
// as the execution or substitute its initial key for a reauthenticated turn.
type runningWSModel struct {
	requested, upstream service.RunningModelMetadata
	requestedKnown      bool
}
type runningWSObserver struct {
	mu      sync.Mutex
	current context.Context
	turn    int
	models  map[int]runningWSModel
}

func (o *runningWSObserver) observe(turn int, requested, upstream string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.models == nil {
		o.models = make(map[int]runningWSModel, 2)
	}
	m := o.models[turn]
	if requested != "" {
		m.requested = service.RunningModelMetadataFromString(requested)
		m.requestedKnown = true
	}
	if upstream != "" {
		m.upstream = service.RunningModelMetadataFromString(upstream)
	}
	o.models[turn] = m
	if o.current != nil && o.turn == turn {
		if requested != "" {
			service.ObserveRunningRequestedModel(o.current, m.requested)
		}
		if upstream != "" {
			service.ObserveRunningUpstreamMetadata(o.current, m.upstream)
		}
	}
}
func (o *runningWSObserver) begin(parent context.Context, turn int, key *service.APIKey, requested service.RunningModelMetadata, reuseModel bool) context.Context {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.current != nil {
		service.EndRunningScope(o.current)
	}
	m := o.models[turn]
	if m.requestedKnown {
		requested = m.requested
	}
	o.current = service.BindRunningRequest(parent, key, requested.Name, service.RunningWSTurn)
	service.ObserveRunningRequestedModel(o.current, requested)
	o.turn = turn
	if reuseModel {
		service.ObserveRunningUpstreamMetadata(o.current, m.upstream)
	} else if o.models != nil {
		m.upstream = service.RunningModelMetadata{}
		o.models[turn] = m
	}
	for n := range o.models {
		if n < turn {
			delete(o.models, n)
		}
	}
	return o.current
}

// retryModel uses the current execution's already parsed metadata rather
// than the connection's first model when a later turn is retried.
func (o *runningWSObserver) retryModel(fallback string) service.RunningModelMetadata {
	o.mu.Lock()
	defer o.mu.Unlock()
	if m := o.models[o.turn]; m.requestedKnown {
		return m.requested
	}
	return service.RunningModelMetadataFromString(fallback)
}
func (o *runningWSObserver) context(parent context.Context) context.Context {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.current == nil {
		return parent
	}
	return service.CarryRunningScope(parent, o.current)
}

// A locally completed turn cannot be retried against the provider. Its
// metadata can be discarded even when no real generation begins afterward.
func (o *runningWSObserver) forget(turn int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	delete(o.models, turn)
}

func (o *runningWSObserver) end() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.current != nil {
		service.EndRunningScope(o.current)
		o.current = nil
	}
}
