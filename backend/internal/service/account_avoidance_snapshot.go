package service

import (
	"cmp"
	"maps"
	"slices"
	"time"
	"unicode/utf8"
)

const (
	avoidanceRowLimit  = 10
	avoidancePageLimit = 1000
	avoidanceWhitelist = "whitelist_pause"
	avoidanceTransient = "model_transient"
	avoidanceProxy     = "proxy_stream"
)

// AccountAvoidanceSnapshot is only for the authorized admin list. It is never
// fed back into scheduling, persisted, or attached to an Account.
type AccountAvoidanceSnapshot struct {
	Scope       string                             `json:"scope"`
	Available   bool                               `json:"available"`
	Reason      string                             `json:"reason,omitempty"`
	CollectedAt time.Time                          `json:"collected_at,omitzero"`
	Coverage    []AccountAvoidanceCoverage         `json:"coverage,omitempty"`
	ByAccount   map[int64]*AccountAvoidanceSummary `json:"by_account,omitzero"`
}

type AccountAvoidanceCoverage struct {
	Kind          string `json:"kind"`
	Platform      string `json:"platform"`
	AccountType   string `json:"account_type"`
	RequiresProxy bool   `json:"requires_proxy"`
	Mode          string `json:"mode"`
}

type AccountAvoidanceSummary struct {
	WhitelistCount int                    `json:"whitelist_count"`
	ActiveCount    *int                   `json:"active_count,omitempty"`
	ObserveCount   *int                   `json:"observe_count,omitempty"`
	TotalCount     int                    `json:"total_count"`
	NextChangeAt   time.Time              `json:"next_change_at,omitzero"`
	Items          []AccountAvoidanceItem `json:"items"`
}

type AccountAvoidanceItem struct {
	Kind          string    `json:"kind"`
	State         string    `json:"state"`
	Model         string    `json:"model,omitempty"`
	ProxyID       int64     `json:"proxy_id,omitempty"`
	Until         time.Time `json:"until,omitzero"`
	LastFailureAt time.Time `json:"last_failure_at,omitzero"`
	ObserveUntil  time.Time `json:"observe_until,omitzero"`
	FailureCount  int       `json:"failure_count,omitempty"`
}

// Strings and times are copied by value. Neither buffer retains a reference
// to a mutable entry in a scheduler map.
type avoidanceSample struct {
	id          int64
	model       string
	count       int
	last, until time.Time
}
type avoidanceProxySample struct {
	key         openAIProxyStreamCircuitKey
	count       int
	last, until time.Time
}

func (s *openAIAccountModelTransientState) copyForAvoidance(ids map[int64]struct{}) []avoidanceSample {
	return s.copyAvoidanceInto(ids, make([]avoidanceSample, 0, openAIModelTransientDefaultMax))
}

func (s *openAIAccountModelTransientState) copyAvoidanceInto(ids map[int64]struct{}, out []avoidanceSample) []avoidanceSample {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for k, e := range s.entries {
		if _, ok := ids[k.AccountID]; ok {
			out = append(out, avoidanceSample{k.AccountID, k.Model, e.failureStreak, e.lastFailure, e.blockUntil})
		}
	}
	return out
}

func (c *openAIProxyStreamCircuit) copyForAvoidance(keys []openAIProxyStreamCircuitKey) []avoidanceProxySample {
	return c.copyAvoidanceInto(keys, make([]avoidanceProxySample, 0, len(keys)))
}

func (c *openAIProxyStreamCircuit) copyAvoidanceInto(keys []openAIProxyStreamCircuitKey, out []avoidanceProxySample) []avoidanceProxySample {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, k := range keys {
		if e, ok := c.entries[k]; ok {
			out = append(out, avoidanceProxySample{k, e.failureCount, e.lastFailureAt, e.blockedUntil})
		}
	}
	return out
}

type accountAvoidanceReader interface {
	SnapshotAccountAvoidance(ids map[int64]struct{}, keys []openAIProxyStreamCircuitKey, snapshot *AccountAvoidanceSnapshot)
}

// SnapshotAccountAvoidance reads each applicable table once, under its own
// mutex. isBlocked would update lastTouched or evict expired records.
func (s *OpenAIGatewayService) SnapshotAccountAvoidance(ids map[int64]struct{}, keys []openAIProxyStreamCircuitKey, snapshot *AccountAvoidanceSnapshot) {
	if s == nil {
		return
	}
	models := s.getOpenAIAccountModelTransientState().copyForAvoidance(ids)
	var proxies []avoidanceProxySample
	if len(keys) > 0 {
		c := s.getOpenAIProxyStreamCircuit()
		mode := "disabled"
		if !c.settings.disabled {
			mode = "active"
			proxies = c.copyForAvoidance(keys)
		}
		for i := range snapshot.Coverage {
			if snapshot.Coverage[i].Kind == avoidanceProxy {
				snapshot.Coverage[i].Mode = mode
			}
		}
	}
	now := snapshot.CollectedAt
	for _, m := range models {
		if m.count < 1 || m.last.IsZero() || now.Sub(m.last) > openAIModelTransientStreakTTL {
			continue
		}
		item := AccountAvoidanceItem{Kind: avoidanceTransient, Model: m.model, LastFailureAt: m.last.UTC(), ObserveUntil: m.last.Add(openAIModelTransientStreakTTL).UTC(), FailureCount: m.count}
		switch {
		case m.until.After(now):
			item.State = "active"
			item.Until = m.until.UTC()
		case m.count >= 2:
			item.State = "observe"
		default:
			item.State = "single"
		}
		snapshot.add(m.id, item)
	}
	for _, p := range proxies {
		if p.until.After(now) {
			snapshot.add(p.key.accountID, AccountAvoidanceItem{Kind: avoidanceProxy, State: "active", ProxyID: p.key.proxyID, LastFailureAt: p.last.UTC(), Until: p.until.UTC(), FailureCount: p.count})
		}
	}
	snapshot.Available = true
}

func (s *AccountAvoidanceSnapshot) add(id int64, item AccountAvoidanceItem) {
	row := s.ByAccount[id]
	if row == nil {
		row = &AccountAvoidanceSummary{ActiveCount: new(int), ObserveCount: new(int)}
		s.ByAccount[id] = row
	}
	row.TotalCount++
	deadline := item.ObserveUntil
	switch item.State {
	case "paused":
		row.WhitelistCount++
	case "active":
		(*row.ActiveCount)++
		deadline = item.Until
	case "observe":
		(*row.ObserveCount)++
	}
	if !deadline.IsZero() && (row.NextChangeAt.IsZero() || deadline.Before(row.NextChangeAt)) {
		row.NextChangeAt = deadline
	}
	// Count all matches, but retain only the ten highest ranked items.
	i, _ := slices.BinarySearchFunc(row.Items, item, compareAvoidanceItems)
	if i < avoidanceRowLimit {
		if len(row.Items) == avoidanceRowLimit {
			row.Items = row.Items[:avoidanceRowLimit-1]
		}
		row.Items = slices.Insert(row.Items, i, item)
	}
}

func compareAvoidanceItems(a, b AccountAvoidanceItem) int {
	rank := func(v string) int {
		switch v {
		case "paused":
			return 0
		case "active":
			return 1
		case "observe":
			return 2
		default:
			return 3
		}
	}
	return cmp.Or(cmp.Compare(rank(a.State), rank(b.State)), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Model, b.Model), cmp.Compare(a.ProxyID, b.ProxyID))
}

func (s *AccountAvoidanceSnapshot) addWhitelist(a Account) {
	raw := a.Extra[ScheduledWhitelistExtraKey]
	if raw == nil {
		return
	}
	state, ok := raw.(map[string]any)
	if !ok {
		state = map[string]any{"paused": a.ScheduledWhitelistState().Paused}
		a.Extra = maps.Clone(a.Extra)
		a.Extra[ScheduledWhitelistExtraKey] = state
	}
	add := func(model string) {
		if a.IsScheduledWhitelistPaused(model) {
			s.add(a.ID, AccountAvoidanceItem{Kind: avoidanceWhitelist, State: "paused", Model: model})
		}
	}
	switch paused := state["paused"].(type) {
	case map[string]any:
		for k := range paused {
			add(k)
		}
	case map[string]WhitelistTestPause:
		for k := range paused {
			add(k)
		}
	}
}

func (s *AccountAvoidanceSnapshot) limitPage(accounts []Account) {
	remaining := avoidancePageLimit
	for round := 0; round < avoidanceRowLimit; round++ {
		for i := range accounts {
			row := s.ByAccount[accounts[i].ID]
			if row == nil || len(row.Items) <= round {
				continue
			}
			if remaining == 0 {
				row.Items = row.Items[:round]
				continue
			}
			remaining--
			item := &row.Items[round]
			if len(item.Model) > 512 {
				end := 512 - len("…")
				for !utf8.RuneStart(item.Model[end]) {
					end--
				}
				item.Model = item.Model[:end] + "…"
			}
		}
	}
}

// BuildAccountAvoidanceSnapshot only consumes the current authorized page.
func BuildAccountAvoidanceSnapshot(accounts []Account, limits *RateLimitService, now time.Time) *AccountAvoidanceSnapshot {
	snapshot := &AccountAvoidanceSnapshot{Scope: "instance", CollectedAt: now.UTC(), ByAccount: make(map[int64]*AccountAvoidanceSummary),
		Coverage: []AccountAvoidanceCoverage{
			{avoidanceWhitelist, "*", AccountTypeAPIKey, false, "saved"},
			{avoidanceTransient, PlatformOpenAI, AccountTypeAPIKey, false, "active"},
			{avoidanceProxy, PlatformOpenAI, AccountTypeAPIKey, true, "unknown"},
		}}
	ids := make(map[int64]struct{})
	var keys []openAIProxyStreamCircuitKey
	for i := range accounts {
		a := &accounts[i]
		if a.Type != AccountTypeAPIKey || a.ID <= 0 {
			continue
		}
		snapshot.addWhitelist(*a)
		if a.Platform != PlatformOpenAI {
			continue
		}
		ids[a.ID] = struct{}{}
		if k, ok := openAIProxyStreamCircuitKeyForAccount(a); ok {
			keys = append(keys, k)
		}
	}
	if len(ids) == 0 {
		snapshot.Available = true
	} else if limits != nil {
		if reader, ok := limits.runtimeBlocker.(accountAvoidanceReader); ok {
			reader.SnapshotAccountAvoidance(ids, keys, snapshot)
		}
	}
	if !snapshot.Available {
		snapshot.Reason = "unavailable"
		for _, row := range snapshot.ByAccount {
			row.ActiveCount = nil
			row.ObserveCount = nil
		}
	}
	snapshot.limitPage(accounts)
	return snapshot
}
