package service

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	RunningRequest        = "request"
	RunningWSTurn         = "ws_turn"
	RunningLive           = "live"
	RunningVideo          = "video_operation"
	RunningTokenCount     = "token_count"
	RunningCacheOperation = "cache_operation"

	// Matches the existing Live slot lease, not a new business timeout.
	runningLiveTTL = 60 * time.Second
)

type runningTrackerKey struct{}
type runningScopeKey struct{}
type runningAccountKey struct{}

type RunningRequestRow struct {
	ExecutionID           uint64    `json:"execution_id,string"`
	UserID                int64     `json:"user_id"`
	UserName              string    `json:"user_name"`
	APIKeyID              int64     `json:"api_key_id"`
	APIKeyName            string    `json:"api_key_name"`
	GroupID               *int64    `json:"group_id"`
	GroupName             string    `json:"group_name"`
	AccountID             int64     `json:"account_id"`
	AccountName           string    `json:"account_name"`
	Platform              string    `json:"platform"`
	RequestedModel        string    `json:"requested_model"`
	RequestedModelTooLong bool      `json:"requested_model_too_long,omitempty"`
	UpstreamModel         string    `json:"upstream_model"`
	UpstreamModelTooLong  bool      `json:"upstream_model_too_long,omitempty"`
	StartedAt             time.Time `json:"started_at"`
	StartedAtApproximate  bool      `json:"started_at_approximate,omitempty"`
	Kind                  string    `json:"kind"`
}

type runningAccount struct {
	id             int64
	name, platform string
}

type runningScope struct {
	tracker         *RunningRequestTracker
	identity        RunningRequestRow
	account         runningAccount
	upstream        string
	upstreamTooLong bool
	active          map[uint64]struct{}
	ended           bool
}

type runningLiveHandle struct {
	row           RunningRequestRow
	validUntil    time.Time
	terminalUntil time.Time
	refreshes     int
}

type RunningRequestTracker struct {
	mu        sync.Mutex
	rows      map[uint64]RunningRequestRow
	live      map[string]*runningLiveHandle
	sequence  uint64
	startedAt time.Time
}

func newRunningRequestTracker() *RunningRequestTracker {
	return &RunningRequestTracker{rows: make(map[uint64]RunningRequestRow), live: make(map[string]*runningLiveHandle)}
}

// RunningTracker is observation only; never consult it for admission or billing.
func (s *ConcurrencyService) RunningTracker() *RunningRequestTracker {
	if s == nil {
		return nil
	}
	return s.running
}
func (s *OpenAIGatewayService) RunningTracker() *RunningRequestTracker {
	if s == nil {
		return nil
	}
	return s.concurrencyService.RunningTracker()
}
func (s *OpsService) RunningTracker() *RunningRequestTracker {
	if s == nil {
		return nil
	}
	return s.concurrencyService.RunningTracker()
}
func WithRunningTracker(ctx context.Context, t *RunningRequestTracker) context.Context {
	if t == nil || ctx == nil {
		return ctx
	}
	return context.WithValue(ctx, runningTrackerKey{}, t)
}
func runningTrackerFrom(ctx context.Context) *RunningRequestTracker {
	if ctx == nil {
		return nil
	}
	t, _ := ctx.Value(runningTrackerKey{}).(*RunningRequestTracker)
	return t
}
func runningScopeFrom(ctx context.Context) *runningScope {
	if ctx == nil {
		return nil
	}
	s, _ := ctx.Value(runningScopeKey{}).(*runningScope)
	return s
}

// RunningModelMetadata retains only bounded display data, including the
// reason why a model cannot be displayed.
type RunningModelMetadata struct {
	Name    string
	TooLong bool
}

func RunningModelMetadataFromString(s string) RunningModelMetadata {
	label := runningText(s, true)
	return RunningModelMetadata{Name: label, TooLong: runningModelTooLong(s, label)}
}

func runningText(s string, model bool) string {
	s = strings.TrimSpace(s)
	if !utf8.ValidString(s) {
		return ""
	}
	n := 0
	for i := range s {
		if n == 100 {
			if model {
				return ""
			}
			s = s[:i]
			break
		}
		n++
	}
	return strings.Clone(s)
}
func runningModelTooLong(raw, label string) bool {
	if label != "" {
		return false
	}
	raw = strings.TrimSpace(raw)
	return utf8.ValidString(raw) && utf8.RuneCountInString(raw) > 100
}
func runningGroupID(id *int64) *int64 {
	if id == nil || *id <= 0 {
		return nil
	}
	v := *id
	return &v
}
func runningIdentity(key *APIKey, model, kind string) RunningRequestRow {
	row := RunningRequestRow{Kind: kind, RequestedModel: runningText(model, true)}
	row.RequestedModelTooLong = runningModelTooLong(model, row.RequestedModel)
	if key == nil {
		return row
	}
	row.UserID = key.UserID
	row.APIKeyID = key.ID
	row.APIKeyName = runningText(key.Name, false)
	row.GroupID = runningGroupID(key.GroupID)
	if key.User != nil {
		row.UserID = key.User.ID
		row.UserName = runningText(key.User.Username, false)
		if row.UserName == "" {
			row.UserName = runningText(key.User.Email, false)
		}
	}
	if key.Group != nil {
		row.GroupName = runningText(key.Group.Name, false)
	}
	return row
}

// BindRunningRequest starts a new logical scope. Its identity is copied, not a
// pointer to auth data or the request body.
func BindRunningRequest(ctx context.Context, key *APIKey, model, kind string) context.Context {
	t := runningTrackerFrom(ctx)
	if t == nil || key == nil || key.ID <= 0 {
		return ctx
	}
	return t.bind(ctx, runningIdentity(key, model, kind))
}
func EnsureRunningRequest(ctx context.Context, key *APIKey, model, kind string) context.Context {
	if existing := runningScopeFrom(ctx); existing != nil {
		existing.tracker.mu.Lock()
		if existing.identity.RequestedModel == "" && model != "" && len(existing.active) == 0 {
			existing.identity.RequestedModel = runningText(model, true)
			existing.identity.RequestedModelTooLong = runningModelTooLong(model, existing.identity.RequestedModel)
		}
		existing.tracker.mu.Unlock()
		return ctx
	}
	return BindRunningRequest(ctx, key, model, kind)
}
func (t *RunningRequestTracker) bind(ctx context.Context, row RunningRequestRow) context.Context {
	if t == nil || ctx == nil {
		return ctx
	}
	s := &runningScope{tracker: t, identity: row}
	return context.WithValue(WithRunningTracker(ctx, t), runningScopeKey{}, s)
}

// CarryRunningScope adds only the observation value to the original context.
// It does not replace its deadline, cancellation, or billing context.
func CarryRunningScope(ctx, observed context.Context) context.Context {
	s := runningScopeFrom(observed)
	if s == nil {
		return ctx
	}
	return context.WithValue(WithRunningTracker(ctx, s.tracker), runningScopeKey{}, s)
}

// UpdateRunningIdentity affects the next execution (e.g. real fallback group).
// Existing rows preserve the identity with which their execution began.
func UpdateRunningIdentity(ctx context.Context, key *APIKey) {
	s := runningScopeFrom(ctx)
	if s == nil || key == nil {
		return
	}
	s.tracker.mu.Lock()
	defer s.tracker.mu.Unlock()
	row := runningIdentity(key, s.identity.RequestedModel, s.identity.Kind)
	row.RequestedModelTooLong = s.identity.RequestedModelTooLong
	s.identity = row
	s.upstream = ""
	s.upstreamTooLong = false
}

func WithRunningAccount(ctx context.Context, account *Account) context.Context {
	if runningScopeFrom(ctx) == nil || account == nil {
		return ctx
	}
	return context.WithValue(ctx, runningAccountKey{}, runningAccount{id: account.ID, name: runningText(account.Name, false), platform: account.Platform})
}
func ObserveRunningAccount(ctx context.Context, account *Account) {
	s := runningScopeFrom(ctx)
	if s == nil || account == nil {
		return
	}
	t := s.tracker
	t.mu.Lock()
	defer t.mu.Unlock()
	s.account = runningAccount{id: account.ID, name: runningText(account.Name, false), platform: account.Platform}
	for id := range s.active {
		row, ok := t.rows[id]
		if ok && row.AccountID == account.ID {
			row.AccountName, row.Platform = s.account.name, s.account.platform
			t.rows[id] = row
		}
	}
}

// ObserveRunningRequestedModel reconciles WS turn metadata from the actual
// parser with the provisional model held while its slot was acquired.
func ObserveRunningRequestedModel(ctx context.Context, model RunningModelMetadata) {
	s := runningScopeFrom(ctx)
	if s == nil {
		return
	}
	t := s.tracker
	t.mu.Lock()
	defer t.mu.Unlock()
	s.identity.RequestedModel = model.Name
	s.identity.RequestedModelTooLong = model.TooLong
	for id := range s.active {
		if row, ok := t.rows[id]; ok {
			row.RequestedModel = s.identity.RequestedModel
			row.RequestedModelTooLong = s.identity.RequestedModelTooLong
			t.rows[id] = row
		}
	}
}
func ObserveRunningUpstreamModel(ctx context.Context, model string) {
	if runningScopeFrom(ctx) == nil {
		return
	}
	ObserveRunningUpstreamMetadata(ctx, RunningModelMetadataFromString(model))
}
func ObserveRunningUpstreamMetadata(ctx context.Context, model RunningModelMetadata) {
	s := runningScopeFrom(ctx)
	if s == nil {
		return
	}
	t := s.tracker
	t.mu.Lock()
	defer t.mu.Unlock()
	s.upstream = model.Name
	s.upstreamTooLong = model.TooLong
	for id := range s.active {
		row, ok := t.rows[id]
		if ok && (s.account.id == 0 || s.account.id == row.AccountID) {
			row.UpstreamModel = s.upstream
			row.UpstreamModelTooLong = s.upstreamTooLong
			t.rows[id] = row
		}
	}
}
func (t *RunningRequestTracker) begin(ctx context.Context, accountID int64) func() {
	s := runningScopeFrom(ctx)
	if t == nil || s == nil || s.tracker != t || accountID <= 0 {
		return func() {}
	}
	t.mu.Lock()
	if s.ended {
		t.mu.Unlock()
		return func() {}
	}
	account := s.account
	if selected, ok := ctx.Value(runningAccountKey{}).(runningAccount); ok && selected.id == accountID {
		account = selected
	}
	row := s.identity
	t.sequence++
	row.ExecutionID = t.sequence
	row.AccountID = accountID
	row.StartedAt = time.Now()
	if account.id == accountID {
		row.AccountName, row.Platform = account.name, account.platform
	}
	row.UpstreamModel = s.upstream
	row.UpstreamModelTooLong = s.upstreamTooLong
	t.rows[row.ExecutionID] = row
	if s.active == nil {
		s.active = make(map[uint64]struct{}, 1)
	}
	s.active[row.ExecutionID] = struct{}{}
	t.mu.Unlock()
	return func() {
		t.mu.Lock()
		delete(t.rows, row.ExecutionID)
		delete(s.active, row.ExecutionID)
		if len(s.active) == 0 && s.identity.Kind == RunningRequest {
			s.upstream = ""
			s.upstreamTooLong = false
		}
		t.mu.Unlock()
	}
}

// BeginRunningRemoteOperation observes existing user operations without a
// concurrency slot. Call immediately before their real transport, not for
// local estimators / cache reads.
func BeginRunningRemoteOperation(ctx context.Context, account *Account, upstreamModel, kind string) func() {
	s := runningScopeFrom(ctx)
	if s == nil || account == nil {
		return func() {}
	}
	s.tracker.mu.Lock()
	s.identity.Kind = kind
	s.tracker.mu.Unlock()
	ObserveRunningAccount(ctx, account)
	ObserveRunningUpstreamModel(ctx, upstreamModel)
	return s.tracker.begin(ctx, account.ID)
}
func IsRunningOperation(ctx context.Context, kind string) bool {
	s := runningScopeFrom(ctx)
	if s == nil {
		return false
	}
	s.tracker.mu.Lock()
	defer s.tracker.mu.Unlock()
	return s.identity.Kind == kind
}
func EndRunningScope(ctx context.Context) {
	s := runningScopeFrom(ctx)
	if s == nil {
		return
	}
	t := s.tracker
	t.mu.Lock()
	defer t.mu.Unlock()
	s.ended = true
	for id := range s.active {
		delete(t.rows, id)
	}
	s.active = nil
}

// Video workers already have the actual task identity. Do not look up names.
func WithoutRunningScope(ctx context.Context) context.Context {
	if runningScopeFrom(ctx) == nil {
		return ctx
	}
	return context.WithValue(ctx, runningScopeKey{}, (*runningScope)(nil))
}
func endObservedOperation(ctx context.Context, release func()) func() {
	if runningScopeFrom(ctx) == nil {
		return release
	}
	return func() {
		defer EndRunningScope(ctx)
		if release != nil {
			release()
		}
	}
}

func (t *RunningRequestTracker) BindVideoOperation(ctx context.Context, task *VideoRelayTask, account *Account, sources ...*VideoRelayQueueSources) context.Context {
	if t == nil || task == nil {
		return ctx
	}
	gid := task.GroupID
	row := RunningRequestRow{UserID: task.UserID, APIKeyID: task.APIKeyID, GroupID: runningGroupID(&gid),
		RequestedModel: runningText(task.Model, true), Kind: RunningVideo}
	row.RequestedModelTooLong = runningModelTooLong(task.Model, row.RequestedModel)
	if len(sources) > 0 && sources[0] != nil {
		src := sources[0]
		if src.User != nil && src.User.ID == task.UserID {
			row.UserName = runningText(src.User.Username, false)
			if row.UserName == "" {
				row.UserName = runningText(src.User.Email, false)
			}
		}
		if src.Key != nil && src.Key.ID == task.APIKeyID {
			row.APIKeyName = runningText(src.Key.Name, false)
		}
		if src.Group != nil && src.Group.ID == task.GroupID {
			row.GroupName = runningText(src.Group.Name, false)
		}
	}
	ctx = t.bind(ctx, row)
	ObserveRunningAccount(ctx, account)
	ObserveRunningUpstreamModel(ctx, task.UpstreamModel)
	return ctx
}

func (t *RunningRequestTracker) markStarted(now time.Time) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.startedAt = now
	t.mu.Unlock()
}
func (t *RunningRequestTracker) pruneLiveLocked(now time.Time) {
	for key, h := range t.live {
		if !h.terminalUntil.IsZero() {
			if h.refreshes == 0 && !now.Before(h.terminalUntil) {
				delete(t.live, key)
			}
			continue
		}
		if h.validUntil.IsZero() || !now.Before(h.validUntil) {
			delete(t.rows, h.row.ExecutionID)
			if h.refreshes == 0 {
				delete(t.live, key)
			}
		}
	}
}
func (t *RunningRequestTracker) pruneLive() {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.pruneLiveLocked(time.Now())
	t.mu.Unlock()
}

// acquireLive replaces the temporary account execution atomically. Its old
// release callback still owns only its old ID.
func (t *RunningRequestTracker) acquireLive(ctx context.Context, account *Account, lease string, began time.Time) {
	s := runningScopeFrom(ctx)
	if t == nil || s == nil || s.tracker != t || account == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pruneLiveLocked(began)
	if s.ended {
		return
	}
	for id := range s.active {
		delete(t.rows, id)
		delete(s.active, id)
	}
	row := s.identity
	t.sequence++
	row.ExecutionID = t.sequence
	row.AccountID, row.AccountName, row.Platform = account.ID, runningText(account.Name, false), account.Platform
	row.UpstreamModel = s.upstream
	row.UpstreamModelTooLong = s.upstreamTooLong
	row.Kind = RunningLive
	row.StartedAt = began
	h := &runningLiveHandle{row: row, validUntil: began.Add(runningLiveTTL)}
	t.live[lease] = h
	t.rows[row.ExecutionID] = row
}
func (t *RunningRequestTracker) beginLiveRefresh(record *LiveCallRecord, began time.Time) *runningLiveHandle {
	if t == nil || record == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pruneLiveLocked(began)
	h := t.live[record.LeaseID]
	if h == nil {
		if t.startedAt.IsZero() || !record.CreatedAt.Before(t.startedAt) {
			return nil
		}
		gid := record.GroupID
		t.sequence++
		h = &runningLiveHandle{row: RunningRequestRow{ExecutionID: t.sequence, UserID: record.UserID, APIKeyID: record.APIKeyID, GroupID: runningGroupID(&gid),
			AccountID: record.AccountID, Platform: PlatformOpenAI, Kind: RunningLive, StartedAt: record.CreatedAt, StartedAtApproximate: true}}
		t.live[record.LeaseID] = h
	}
	if !h.terminalUntil.IsZero() {
		return nil
	}
	h.refreshes++
	return h
}
func (t *RunningRequestTracker) finishLiveRefresh(record *LiveCallRecord, h *runningLiveHandle, began time.Time, success bool) {
	if t == nil || h == nil || record == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	h.refreshes--
	if t.live[record.LeaseID] != h || !h.terminalUntil.IsZero() {
		return
	}
	if success {
		until := began.Add(runningLiveTTL)
		if record.ExpiresAt.Before(until) {
			until = record.ExpiresAt
		}
		if until.After(h.validUntil) {
			h.validUntil = until
		}
		if time.Now().Before(h.validUntil) {
			t.rows[h.row.ExecutionID] = h.row
		}
	}
	t.pruneLiveLocked(time.Now())
}
func (t *RunningRequestTracker) endLive(lease string) {
	if t == nil || lease == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	t.pruneLiveLocked(now)
	h := t.live[lease]
	if h == nil {
		h = &runningLiveHandle{}
		t.live[lease] = h
	}
	delete(t.rows, h.row.ExecutionID)
	h.terminalUntil = now.Add(runningLiveTTL)
}

type RunningSnapshot struct {
	Available   bool
	Reason      string
	CollectedAt time.Time
	Rows        []RunningRequestRow
}

func (t *RunningRequestTracker) Snapshot() RunningSnapshot {
	now := time.Now()
	out := RunningSnapshot{CollectedAt: now}
	if t == nil {
		out.Reason = "unavailable"
		return out
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pruneLiveLocked(now)
	if !t.startedAt.IsZero() && now.Before(t.startedAt.Add(runningLiveTTL)) {
		out.Reason = "preparing"
		return out
	}
	out.Available = true
	out.Rows = make([]RunningRequestRow, 0, len(t.rows))
	for _, row := range t.rows {
		out.Rows = append(out.Rows, row)
	}
	return out
}

type RunningFilter struct {
	GroupID, AccountID, UserID, APIKeyID int64
	Platform, Model, Query               string
}

func (f RunningFilter) Matches(r RunningRequestRow) bool {
	if f.GroupID > 0 && (r.GroupID == nil || *r.GroupID != f.GroupID) || f.AccountID > 0 && r.AccountID != f.AccountID ||
		f.UserID > 0 && r.UserID != f.UserID || f.APIKeyID > 0 && r.APIKeyID != f.APIKeyID ||
		f.Platform != "" && r.Platform != f.Platform || f.Model != "" && r.RequestedModel != f.Model {
		return false
	}
	q := strings.ToLower(strings.TrimSpace(f.Query))
	if q == "" {
		return true
	}
	for _, s := range []string{r.UserName, r.APIKeyName, r.GroupName, r.AccountName, r.RequestedModel} {
		if strings.Contains(strings.ToLower(s), q) {
			return true
		}
	}
	if strings.HasPrefix(q, "#") {
		id, err := strconv.ParseInt(q[1:], 10, 64)
		if err == nil && id > 0 && (id == r.UserID || id == r.APIKeyID || id == r.AccountID || r.GroupID != nil && id == *r.GroupID) {
			return true
		}
	}
	return false
}
func (s RunningSnapshot) Filter(f RunningFilter) []RunningRequestRow {
	out := make([]RunningRequestRow, 0)
	for _, r := range s.Rows {
		if f.Matches(r) {
			out = append(out, r)
		}
	}
	return out
}
func (s RunningSnapshot) GroupCounts() map[int64]int {
	out := make(map[int64]int)
	for _, r := range s.Rows {
		if r.GroupID != nil {
			out[*r.GroupID]++
		}
	}
	return out
}

type RunningModelCount struct {
	Model string `json:"model"`
	Count int    `json:"count"`
}
type RunningAccountSummary struct {
	Count                      int                 `json:"count"`
	Models                     []RunningModelCount `json:"models"`
	OtherModelCount            int                 `json:"other_model_count"`
	OldestStartedAt            *time.Time          `json:"oldest_started_at"`
	OldestStartedAtApproximate bool                `json:"oldest_started_at_approximate,omitempty"`
}

func (s RunningSnapshot) AccountSummaries(ids []int64, groupID int64) map[int64]*RunningAccountSummary {
	if !s.Available {
		return nil
	}
	out := make(map[int64]*RunningAccountSummary, len(ids))
	models := make(map[int64]map[string]int)
	for _, id := range ids {
		out[id] = &RunningAccountSummary{Models: []RunningModelCount{}}
	}
	for _, r := range s.Rows {
		if groupID > 0 && (r.GroupID == nil || *r.GroupID != groupID) {
			continue
		}
		item, ok := out[r.AccountID]
		if !ok {
			continue
		}
		item.Count++
		if item.OldestStartedAt == nil || r.StartedAt.Before(*item.OldestStartedAt) {
			v := r.StartedAt
			item.OldestStartedAt = &v
			item.OldestStartedAtApproximate = r.StartedAtApproximate
		}
		if models[r.AccountID] == nil {
			models[r.AccountID] = make(map[string]int)
		}
		models[r.AccountID][r.RequestedModel]++
	}
	for id, item := range out {
		for model, count := range models[id] {
			item.Models = append(item.Models, RunningModelCount{model, count})
		}
		sort.Slice(item.Models, func(i, j int) bool {
			a, b := item.Models[i], item.Models[j]
			if a.Count != b.Count {
				return a.Count > b.Count
			}
			return a.Model < b.Model
		})
		if len(item.Models) > 2 {
			item.OtherModelCount = len(item.Models) - 2
			item.Models = item.Models[:2]
		}
	}
	return out
}
func SortRunningRequests(rows []RunningRequestRow) {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].StartedAt.Equal(rows[j].StartedAt) {
			return rows[i].ExecutionID < rows[j].ExecutionID
		}
		return rows[i].StartedAt.Before(rows[j].StartedAt)
	})
}
