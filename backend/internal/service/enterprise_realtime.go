package service

import (
	"context"
	"errors"
	"time"
)

// Share the existing invalidation subscriber. Idle connections never poll.
func (s *APIKeyService) WatchEnterpriseKey(key *APIKey) (<-chan struct{}, func()) {
	if s == nil || key.User == nil || key.User.EnterpriseID == 0 {
		return nil, func() {}
	}
	hash := s.authCacheKey(key.Key)
	changed := make(chan struct{}, 1)
	s.realtimeMu.Lock()
	if s.realtimeWatchers == nil {
		s.realtimeWatchers = make(map[string]map[chan struct{}]struct{})
	}
	if s.realtimeWatchers[hash] == nil {
		s.realtimeWatchers[hash] = make(map[chan struct{}]struct{})
	}
	s.realtimeWatchers[hash][changed] = struct{}{}
	s.realtimeMu.Unlock()
	return changed, func() {
		s.realtimeMu.Lock()
		delete(s.realtimeWatchers[hash], changed)
		if len(s.realtimeWatchers[hash]) == 0 {
			delete(s.realtimeWatchers, hash)
		}
		s.realtimeMu.Unlock()
	}
}

func (s *APIKeyService) WatchEnterpriseRealtime(ctx context.Context, key *APIKey, stop context.CancelCauseFunc) func() {
	changed, unwatch := s.WatchEnterpriseKey(key)
	if changed == nil {
		return unwatch
	}
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-changed:
				check, done := context.WithTimeout(ctx, 3*time.Second)
				latest, err := s.GetByKey(check, key.Key)
				done()
				if errors.Is(err, ErrAPIKeyNotFound) || (err == nil && (!latest.User.IsActive() || latest.User.EnterpriseAPIRestricted)) {
					stop(ErrEnterpriseAPIRestricted)
					return
				}
			}
		}
	}()
	return func() {
		cancel()
		unwatch()
	}
}
