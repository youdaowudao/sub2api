package httputil

import (
	"context"
	"errors"
	"sync"
)

// ErrRequestBodyMemoryBudget means this instance cannot buffer another request
// body yet. It is transient overload, not a malformed or oversized request.
var ErrRequestBodyMemoryBudget = errors.New("request body memory budget exhausted")

// BodyMemoryBudget bounds buffered ingress allocations across requests. It
// counts chunks, their contiguous copy, decoded output and the decoder window;
// it is not a bound on the application's total heap or protocol conversion.
type BodyMemoryBudget struct {
	mu              sync.Mutex
	enabled         bool // immutable: runtime updates cannot cross zero
	limit           int64
	wsLimit         int64
	connectionLimit int64
	userWSLimit     int64
	used            int64
	wsUsed          int64
	wsPeak          int64
	wsDenied        uint64
	userWSUsed      map[int64]int64
}

func NewBodyMemoryBudget(limit int64) *BodyMemoryBudget {
	return NewBodyMemoryBudgetWithLimits(limit, limit/2, limit/2, limit/2)
}

// NewBodyMemoryBudgetWithLimits takes resolved deployment limits. All four
// limits share the same pool; the smaller limits never reserve capacity ahead.
func NewBodyMemoryBudgetWithLimits(total, ws, connection, user int64) *BodyMemoryBudget {
	return &BodyMemoryBudget{enabled: total > 0, limit: total, wsLimit: ws, connectionLimit: connection, userWSLimit: user}
}

// SetLimit preserves the original half-budget contract for legacy callers.
func (b *BodyMemoryBudget) SetLimit(limit int64) bool {
	return b.SetLimits(limit, limit/2, limit/2, limit/2)
}

// SetLimits atomically updates the shared budget. Existing owners retain
// their charges; zero/positive transitions still require a restart.
func (b *BodyMemoryBudget) SetLimits(total, ws, connection, user int64) bool {
	if b == nil || total < 0 || (total > 0) != b.enabled ||
		ws < 0 || ws > total || connection < 0 || connection > user || user > ws {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.limit, b.wsLimit, b.connectionLimit, b.userWSLimit = total, ws, connection, user
	return true
}

type BodyMemoryBudgetSnapshot struct {
	Limit           int64
	Used            int64
	WSLimit         int64
	WSUsed          int64
	ConnectionLimit int64
	UserWSLimit     int64
	WSDenied        uint64
}

func (b *BodyMemoryBudget) Snapshot() BodyMemoryBudgetSnapshot {
	if b == nil {
		return BodyMemoryBudgetSnapshot{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return BodyMemoryBudgetSnapshot{
		Limit: b.limit, Used: b.used, WSLimit: b.wsLimit, WSUsed: b.wsUsed,
		ConnectionLimit: b.connectionLimit, UserWSLimit: b.userWSLimit, WSDenied: b.wsDenied,
	}
}

// ResetWSPeak restarts the WS high-water mark from the current use.
func (b *BodyMemoryBudget) ResetWSPeak() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.wsPeak = b.wsUsed
}

// WSPeak is the highest WS use since the last ResetWSPeak.
func (b *BodyMemoryBudget) WSPeak() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.wsPeak
}

// BodyMemoryBudgetRejection preserves the existing sentinel and carries the
// exact allocation failure's snapshot. HTTP does not have a WS connection.
type BodyMemoryBudgetRejection struct {
	Requested          int64
	TotalLimit         int64
	TotalUsed          int64
	WSLimit            int64
	WSUsed             int64
	ConnectionLimit    int64
	ConnectionUsed     int64
	UserWSLimit        int64
	UserWSUsed         int64
	WS                 bool
	HasUser            bool
	TotalExceeded      bool
	WSExceeded         bool
	ConnectionExceeded bool
	UserExceeded       bool
}

func (e *BodyMemoryBudgetRejection) Error() string { return ErrRequestBodyMemoryBudget.Error() }
func (e *BodyMemoryBudgetRejection) Unwrap() error { return ErrRequestBodyMemoryBudget }

// wsBodyMemoryConnection is shared by all reservations on one ingress
// socket, including detached and nested scopes and owners. Its user ID is
// immutable and its used count is protected by the shared budget's mutex.
type wsBodyMemoryConnection struct {
	userID int64
	used   int64
}

type bodyMemoryReservation struct {
	mu     sync.Mutex
	budget *BodyMemoryBudget
	bytes  int64
	closed bool
	conn   *wsBodyMemoryConnection
}

// changeUsed is called while budget.mu is held. Moves between reservations
// with the same connection intentionally do not call it.
func (r *bodyMemoryReservation) changeUsed(n int64) {
	b := r.budget
	b.used += n
	if r.conn == nil {
		return
	}
	b.wsUsed += n
	b.wsPeak = max(b.wsPeak, b.wsUsed)
	r.conn.used += n
	id := r.conn.userID
	if id <= 0 {
		return
	}
	used := b.userWSUsed[id] + n
	if used == 0 {
		delete(b.userWSUsed, id)
		return
	}
	if b.userWSUsed == nil {
		b.userWSUsed = make(map[int64]int64)
	}
	b.userWSUsed[id] = used
}

type bodyMemoryReservationKey struct{}

// WithRequestBodyMemoryBudget retains final body reservations until the HTTP
// handler returns, including while a buffered request waits for a user slot.
// Read/decode/normalize helpers release temporary allocations when no longer
// owned. No goroutines or wait queue are created on exhaustion.
func WithRequestBodyMemoryBudget(ctx context.Context, budget *BodyMemoryBudget) (context.Context, func()) {
	if budget == nil || !budget.enabled || ctx.Value(bodyMemoryReservationKey{}) != nil {
		return ctx, func() {}
	}
	r := &bodyMemoryReservation{budget: budget}
	return context.WithValue(ctx, bodyMemoryReservationKey{}, r), r.release
}

// WithRequestBodyMemoryScope opens a nested reservation on the request's budget
// for representations that die before the handler returns, such as one upstream
// attempt's rewritten body. Release returns only the scope's bytes and is
// idempotent. Without a request budget in ctx it is a no-op; a scope opened after
// the request released its budget rejects every reservation.
func WithRequestBodyMemoryScope(ctx context.Context) (context.Context, func()) {
	parent, _ := ctx.Value(bodyMemoryReservationKey{}).(*bodyMemoryReservation)
	if parent == nil {
		return ctx, func() {}
	}
	parent.mu.Lock()
	closed := parent.closed
	parent.mu.Unlock()
	r := &bodyMemoryReservation{budget: parent.budget, closed: closed, conn: parent.conn}
	return context.WithValue(ctx, bodyMemoryReservationKey{}, r), r.release
}

// DetachRequestBodyMemory opens a reservation on the request's budget for work
// that keeps request-derived buffers after the handler returns, such as an
// accepted asynchronous task. It takes over up to n bytes the request already
// holds for the retained body and reserves only the remainder, so the body is
// never charged twice; reservations made through the returned ctx accumulate on
// it. The handler's release does not affect it, so the caller owns release and
// must call it when the work ends. Without a request budget in ctx it is a no-op.
func DetachRequestBodyMemory(ctx context.Context, n int64) (context.Context, func(), error) {
	parent, _ := ctx.Value(bodyMemoryReservationKey{}).(*bodyMemoryReservation)
	if parent == nil {
		return ctx, func() {}, nil
	}
	detached, release := WithRequestBodyMemoryScope(ctx)
	r, _ := detached.Value(bodyMemoryReservationKey{}).(*bodyMemoryReservation)
	parent.mu.Lock()
	moved := int64(0)
	if !parent.closed && !r.closed {
		moved = min(max(n, 0), parent.bytes)
		parent.bytes -= moved
	}
	parent.mu.Unlock()
	r.mu.Lock()
	r.bytes += moved
	r.mu.Unlock()
	if err := reserveRequestBodyMemory(detached, n-moved); err != nil {
		// Hand the body back: the handler still owns it until it returns.
		r.mu.Lock()
		r.bytes -= moved
		r.mu.Unlock()
		parent.mu.Lock()
		if parent.closed {
			parent.budget.mu.Lock()
			parent.changeUsed(-moved)
			parent.budget.mu.Unlock()
		} else {
			parent.bytes += moved
		}
		parent.mu.Unlock()
		release()
		return ctx, func() {}, err
	}
	return detached, release, nil
}

func (r *bodyMemoryReservation) release() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.closed = true
	r.budget.mu.Lock()
	r.changeUsed(-r.bytes)
	r.budget.mu.Unlock()
	r.bytes = 0
}

// ReserveRequestBodyMemory reserves n bytes before allocating another buffered
// representation of the request body. The reservation shares the ingress budget
// and is retained until the release function of the handler, or of the innermost
// WithRequestBodyMemoryScope in ctx, runs. Without a budget in
// ctx it is a no-op. Callers must propagate exhaustion instead of allocating
// through an unbudgeted fallback. Unlike ingress reads, it ignores ctx
// cancellation: callers that keep working after a client disconnect own that
// policy.
func ReserveRequestBodyMemory(ctx context.Context, n int64) error {
	return reserveBodyMemory(ctx, n)
}

func reserveRequestBodyMemory(ctx context.Context, n int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return reserveBodyMemory(ctx, n)
}

func reserveBodyMemory(ctx context.Context, n int64) error {
	r, _ := ctx.Value(bodyMemoryReservationKey{}).(*bodyMemoryReservation)
	if r == nil || n <= 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return ErrRequestBodyMemoryBudget
	}
	r.budget.mu.Lock()
	defer r.budget.mu.Unlock()
	b := r.budget
	totalExceeded := n > b.limit-b.used
	wsExceeded, connectionExceeded, userExceeded := false, false, false
	var userUsed int64
	if r.conn != nil {
		wsExceeded = n > b.wsLimit-b.wsUsed
		connectionExceeded = n > b.connectionLimit-r.conn.used
		if r.conn.userID > 0 {
			userUsed = b.userWSUsed[r.conn.userID]
			userExceeded = n > b.userWSLimit-userUsed
		}
	}
	if totalExceeded || wsExceeded || connectionExceeded || userExceeded {
		rejection := &BodyMemoryBudgetRejection{
			Requested: n, TotalLimit: b.limit, TotalUsed: b.used, TotalExceeded: totalExceeded,
		}
		if r.conn != nil {
			b.wsDenied++
			rejection.WS, rejection.HasUser = true, r.conn.userID > 0
			rejection.WSLimit, rejection.WSUsed = b.wsLimit, b.wsUsed
			rejection.ConnectionLimit, rejection.ConnectionUsed = b.connectionLimit, r.conn.used
			rejection.UserWSLimit, rejection.UserWSUsed = b.userWSLimit, userUsed
			rejection.WSExceeded, rejection.ConnectionExceeded, rejection.UserExceeded = wsExceeded, connectionExceeded, userExceeded
		}
		return rejection
	}
	r.changeUsed(n)
	r.bytes += n
	return nil
}

// ReleaseRequestBodyMemory returns up to n bytes previously reserved through ctx,
// for a representation that was never allocated or came out smaller than its
// reservation. It never refunds another request's or scope's bytes.
func ReleaseRequestBodyMemory(ctx context.Context, n int64) {
	releaseRequestBodyMemory(ctx, n)
}

// releaseRequestBodyMemory refunds storage that a helper no longer owns. Each
// allocation must be released once, or left for the handler's final cleanup.
// Cleanup may race with a cancelled read, so a closed reservation is a no-op.
func releaseRequestBodyMemory(ctx context.Context, n int64) {
	r, _ := ctx.Value(bodyMemoryReservationKey{}).(*bodyMemoryReservation)
	if r == nil || n <= 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	n = min(n, r.bytes)
	r.budget.mu.Lock()
	r.changeUsed(-n)
	r.budget.mu.Unlock()
	r.bytes -= n
}
