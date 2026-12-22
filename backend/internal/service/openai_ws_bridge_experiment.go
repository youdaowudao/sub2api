package service

// 实验代码（ws-bridge-measure 测试分支）：桥接续轮去副本。默认全部关闭，
// 关闭时不改变现有路径。开关在进程启动时读一次环境变量，同包测试可覆盖。

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"
	"unsafe"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/tidwall/gjson"
)

const (
	wsBridgeCopyModeOff     = "off"
	wsBridgeCopyModeDrop2   = "drop2"
	wsBridgeCopyModeStream3 = "stream3"
)

type wsBridgeExperimentFlags struct {
	copyMode         string
	quotaHint        bool
	stagePassthrough bool
}

var wsBridgeExperiment = wsBridgeExperimentFlags{
	copyMode:         parseWSBridgeCopyMode(os.Getenv("SUB2API_WS_BRIDGE_COPY_MODE")),
	quotaHint:        os.Getenv("SUB2API_WS_TOTAL_QUOTA_HINT") == "1",
	stagePassthrough: os.Getenv("SUB2API_WS_STAGE_PASSTHROUGH") == "1",
}

func parseWSBridgeCopyMode(value string) string {
	switch value {
	case wsBridgeCopyModeDrop2, wsBridgeCopyModeStream3:
		return value
	}
	return wsBridgeCopyModeOff
}

// ShouldHintWSQuotaFallback reports whether a local quota rejection should
// publish the existing one-shot 426 transport hint.
func ShouldHintWSQuotaFallback(err error) bool {
	if IsWSConnectionOrUserBudgetExceeded(err) {
		return true
	}
	if !wsBridgeExperiment.quotaHint {
		return false
	}
	var rejection *pkghttputil.BodyMemoryBudgetRejection
	return errors.As(err, &rejection) && rejection.WS && (rejection.TotalExceeded || rejection.WSExceeded)
}

// Experiment-only counters, unbounded and never reset.
var wsBridgeStats sync.Map

func noteWSBridgeStat(name string) {
	counter, _ := wsBridgeStats.LoadOrStore(name, new(atomic.Int64))
	if value, ok := counter.(*atomic.Int64); ok {
		value.Add(1)
	}
}

// WSBridgeExperimentStats reports how often each experiment path was taken.
func WSBridgeExperimentStats() map[string]int64 {
	out := map[string]int64{}
	wsBridgeStats.Range(func(key, value any) bool {
		name, nameOK := key.(string)
		counter, counterOK := value.(*atomic.Int64)
		if nameOK && counterOK {
			out[name] = counter.Load()
		}
		return true
	})
	return out
}

type wsBridgeAttemptKey struct{}

// wsBridgeAttempt is the per-turn handoff from the ingress loop to the proxy.
type wsBridgeAttempt struct {
	// releasePayload drops the caller's intermediate full body (copy 2). The
	// proxy must have cleared its own reference before calling it.
	releasePayload func()
	segmented      *wsSegmentedBody
}

func wsBridgeAttemptFrom(ctx context.Context) wsBridgeAttempt {
	attempt, _ := ctx.Value(wsBridgeAttemptKey{}).(wsBridgeAttempt)
	return attempt
}

// wsSegmentedBody is a request body described as an envelope whose "input" is
// [] plus immutable item fragments. History fragments are never modified.
type wsSegmentedBody struct {
	mu      sync.Mutex
	refs    int
	history wsMemoryReplay
	owners  []*pkghttputil.WSBodyMemoryOwner
	items   [][]byte
	splices []openAIRawInputSplice
}

func (s *wsSegmentedBody) hold() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refs++
}

func (s *wsSegmentedBody) drop() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refs--
	if s.refs != 0 {
		return
	}
	s.items, s.splices = nil, nil
	for _, owner := range s.owners {
		owner.Drop()
	}
	s.owners = nil
	s.history.drop()
}

// wsSegmentedBridgeEligible limits stream3 to OpenAI API-key continuation
// turns whose whole request path only reads top-level fields.
func wsSegmentedBridgeEligible(account *Account, hooks *OpenAIWSIngressHooks) bool {
	if account == nil || account.Platform != PlatformOpenAI || account.Type != AccountTypeAPIKey {
		return false
	}
	// These account kinds rewrite or inspect input while building the request.
	if account.UsesNativeCNResponses() || targetsDeepSeekAPIHost(account) ||
		account.IsOpenCodeGoPlan() || isOfficialOpenCodeHost(account.GetOpenAIBaseURL()) {
		return false
	}
	return hooks == nil || hooks.BeforeForward == nil || hooks.BeforeForwardSized != nil
}

func wsSegmentedHasConflict(ctx context.Context, body []byte) bool {
	scope, release := pkghttputil.WithRequestBodyMemoryScope(ctx)
	defer release()
	_, conflict, err := requestmodel.ConflictingFieldWithMemory("application/json", body, func(n int64) error {
		return pkghttputil.ReserveRequestBodyMemory(scope, n)
	})
	return err != nil || conflict
}

// newWSSegmentedBody returns a nil body when the input needs any behaviour that
// only the full-body path implements; the caller then uses that path.
func newWSSegmentedBody(ctx context.Context, account *Account, payload []byte, replay wsMemoryReplay, mergedHistory bool) (*wsSegmentedBody, []byte, error) {
	mem := newWSMaterializer(ctx)
	if mem == nil {
		noteWSBridgeStat("full:no_memory_budget")
		return nil, nil, nil
	}
	defer mem.close()
	input := mem.get(payload, "input")
	if mem.err != nil {
		return nil, nil, mem.err
	}
	if !input.IsArray() || !json.Valid(payload) || !utf8.Valid(payload) || jsonHasUnpairedSurrogate(payload) {
		noteWSBridgeStat("full:payload_not_plain_array")
		return nil, nil, nil
	}
	// A Lite request that still needs parallel_tool_calls=false re-encodes the
	// whole body, items included.
	if isOpenAIResponsesLiteWebSocketPayload(payload) && gjson.GetBytes(payload, "parallel_tool_calls").Type != gjson.False {
		noteWSBridgeStat("full:lite_parallel_rewrite")
		return nil, nil, nil
	}
	triggers, lastIsTrigger := 0, false
	for _, item := range replay.items {
		if !json.Valid(item) || !utf8.Valid(item) || jsonHasUnpairedSurrogate(item) || wsSegmentedHasConflict(ctx, item) {
			noteWSBridgeStat("full:history_item_invalid_or_conflicting")
			return nil, nil, nil
		}
		lastIsTrigger = gjson.Get(openAIWSPayloadStringView(item), "type").String() == "compaction_trigger"
		if lastIsTrigger {
			triggers++
		}
	}
	// Moving compaction triggers is a whole-array transform.
	if mergedHistory && (triggers > 1 || (triggers == 1 && !lastIsTrigger)) {
		noteWSBridgeStat("full:compaction_reorder")
		return nil, nil, nil
	}
	envelope := replaceOpenAIRawInput(payload, input, nil, mem)
	if mem.err != nil {
		return nil, nil, mem.err
	}
	if wsSegmentedHasConflict(ctx, envelope) {
		noteWSBridgeStat("full:envelope_conflict")
		return nil, nil, nil
	}
	headers, err := pkghttputil.ReserveWSBodyMemoryOwner(ctx, int64(len(replay.items))*int64(unsafe.Sizeof([]byte(nil))))
	if err != nil {
		return nil, nil, err
	}
	s := &wsSegmentedBody{refs: 1, history: replay.hold(), items: make([][]byte, 0, len(replay.items))}
	s.owners = append(s.owners, headers, mem.take(envelope))
	for _, item := range replay.items {
		s.items = append(s.items, item)
	}
	if mergedHistory && account.IsOpenAI() {
		if err := s.normalizeReplayItems(ctx, account, envelope); err != nil {
			s.drop()
			return nil, nil, err
		}
	}
	return s, envelope, nil
}

// wsReplayItemMayChange is a superset of the items any per-item replay
// compatibility pass edits or removes.
func wsReplayItemMayChange(item []byte) bool {
	if len(item) == 0 || item[0] != '{' {
		return false
	}
	view := openAIWSPayloadStringView(item)
	itemType := strings.TrimSpace(gjson.Get(view, "type").String())
	if itemType == "reasoning" {
		return true
	}
	id := gjson.Get(view, "id")
	if itemType == "item_reference" && strings.HasPrefix(strings.TrimSpace(id.String()), "rs_") {
		return true
	}
	if id.Type == gjson.String && shouldStripOpenAIResponsesInputItemID(itemType, id.String()) {
		return true
	}
	return shouldStripOpenAIResponsesNonPairCallID(itemType) && gjson.Get(view, "call_id").Exists()
}

// normalizeReplayItems runs the existing replay passes on one-item bodies, so
// only items that actually change get new memory.
func (s *wsSegmentedBody) normalizeReplayItems(ctx context.Context, account *Account, envelope []byte) error {
	prefix := `{"input":[`
	if store := rawWSPath(envelope, "store"); len(store) > 0 {
		prefix = `{"store":` + string(store) + `,"input":[`
	}
	kept := s.items[:0]
	for _, item := range s.items {
		if !wsReplayItemMayChange(item) {
			kept = append(kept, item)
			continue
		}
		size := len(prefix) + len(item) + 2
		miniOwner, err := pkghttputil.ReserveWSBodyMemoryOwner(ctx, int64(size))
		if err != nil {
			return err
		}
		mini := append(append(append(make([]byte, 0, size), prefix...), item...), ']', '}')
		out, outOwner, err := transformWSBody(ctx, mini, func(mem *wsMaterializer) ([]byte, error) {
			return normalizeOpenAIWSBridgeReplayItems(mini, account, mem)
		})
		if err != nil {
			miniOwner.Drop()
			return err
		}
		array := rawWSPath(out, "input")
		var next []byte
		if len(array) > 0 {
			visitWSRawArray(array, func(part json.RawMessage) bool {
				next = part
				return false
			})
		}
		switch {
		case next == nil:
		case bytes.Equal(next, item):
			kept = append(kept, item)
		default:
			clone, owner, err := pkghttputil.CloneWSBody(ctx, next)
			if err != nil {
				outOwner.Drop()
				miniOwner.Drop()
				return err
			}
			s.owners = append(s.owners, owner)
			kept = append(kept, clone)
		}
		outOwner.Drop()
		miniOwner.Drop()
	}
	clear(s.items[len(kept):])
	s.items = kept
	return nil
}

// replaceItems adopts the items produced by a shared transformation. Fragments
// that are still the same allocation stay borrowed; new ones become owned.
func (s *wsSegmentedBody) replaceItems(ctx context.Context, raw []string, mem *wsMaterializer) error {
	old := make(map[*byte]int, len(s.items))
	for _, item := range s.items {
		old[unsafe.SliceData(item)] = len(item)
	}
	next := make([][]byte, len(raw))
	for i, text := range raw {
		view := unsafe.Slice(unsafe.StringData(text), len(text))
		if n, ok := old[unsafe.SliceData(view)]; ok && n == len(view) {
			next[i] = view
			continue
		}
		if owner := mem.take(view); owner != nil {
			s.owners = append(s.owners, owner)
			next[i] = view
			continue
		}
		clone, owner, err := pkghttputil.CloneWSBody(ctx, view)
		if err != nil {
			return err
		}
		s.owners = append(s.owners, owner)
		next[i] = clone
	}
	s.items = next
	return nil
}

// size is the length of the serialized body for the given envelope.
func (s *wsSegmentedBody) size(envelope []byte) int {
	n := len(envelope)
	for i, item := range s.items {
		n += len(item)
		if i > 0 {
			n++
		}
	}
	for _, splice := range s.splices {
		for i, part := range splice.parts {
			n += len(part)
			if i > 0 {
				n++
			}
		}
	}
	return n
}

var wsSegmentComma = []byte{','}

// pieces mirrors replaceOpenAIRawInputWithSplices without copying.
func (s *wsSegmentedBody) pieces(envelope []byte) [][]byte {
	input := gjson.Get(openAIWSPayloadStringView(envelope), "input")
	offset := input.Index + 1
	out := make([][]byte, 0, 2*len(s.items)+2)
	out = append(out, envelope[:offset])
	splices := s.splices
	for i, item := range s.items {
		if i > 0 {
			out = append(out, wsSegmentComma)
		}
		if len(splices) > 0 && splices[0].index == i {
			splice := splices[0]
			splices = splices[1:]
			out = append(out, item[:splice.offset])
			for j, part := range splice.parts {
				if j > 0 {
					out = append(out, wsSegmentComma)
				}
				out = append(out, unsafe.Slice(unsafe.StringData(part), len(part)))
			}
			out = append(out, item[splice.offset:])
		} else {
			out = append(out, item)
		}
	}
	return append(out, envelope[offset:])
}

// materialize builds a temporary or retry full body and charges it.
func (s *wsSegmentedBody) materialize(ctx context.Context, envelope []byte) ([]byte, *pkghttputil.WSBodyMemoryOwner, error) {
	noteWSBridgeStat("materialize")
	size := s.size(envelope)
	owner, err := pkghttputil.ReserveWSBodyMemoryOwner(ctx, int64(size))
	if err != nil {
		return nil, nil, err
	}
	out := make([]byte, 0, size)
	for _, piece := range s.pieces(envelope) {
		out = append(out, piece...)
	}
	return out, owner, nil
}

// reasoningEffortBody keeps only the items the effort lookup reads.
func (s *wsSegmentedBody) reasoningEffortBody(ctx context.Context, envelope []byte) ([]byte, *pkghttputil.WSBodyMemoryOwner, error) {
	var updates []string
	for _, item := range s.items {
		if gjson.Get(openAIWSPayloadStringView(item), "type").String() == responsesConfigurationUpdate {
			updates = append(updates, openAIWSPayloadStringView(item))
		}
	}
	if len(updates) == 0 {
		return envelope, nil, nil
	}
	mem := newWSMaterializer(ctx)
	defer mem.close()
	out := replaceOpenAIRawInput(envelope, mem.get(envelope, "input"), updates, mem)
	if mem.err != nil {
		return nil, nil, mem.err
	}
	return out, mem.take(out), nil
}

// wsSegmentedUpstreamBody follows httputil.UpstreamBody: the factory and every
// opened reader hold a reference, since the transport may still be reading
// after the round trip returns.
type wsSegmentedUpstreamBody struct {
	mu       sync.Mutex
	pieces   [][]byte
	length   int64
	refs     int
	finished bool
	release  func()
}

func newWSSegmentedUpstreamBody(ctx context.Context, s *wsSegmentedBody, envelope []byte, envelopeOwner *pkghttputil.WSBodyMemoryOwner) (*wsSegmentedUpstreamBody, error) {
	headers, err := pkghttputil.ReserveWSBodyMemoryOwner(ctx, int64(2*len(s.items)+2)*int64(unsafe.Sizeof([]byte(nil))))
	if err != nil {
		return nil, err
	}
	s.hold()
	held := envelopeOwner.Hold()
	b := &wsSegmentedUpstreamBody{pieces: s.pieces(envelope), length: int64(s.size(envelope)), refs: 1}
	b.release = func() {
		headers.Drop()
		held.Drop()
		s.drop()
	}
	return b, nil
}

func (b *wsSegmentedUpstreamBody) open() (io.ReadCloser, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.finished {
		return nil, errors.New("segmented upstream body factory is closed")
	}
	b.refs++
	return &wsSegmentedReader{owner: b, pieces: b.pieces}, nil
}

func (b *wsSegmentedUpstreamBody) attach(req *http.Request) error {
	body, err := b.open()
	if err != nil {
		return err
	}
	req.Body = body
	req.GetBody = b.open
	req.ContentLength = b.length
	return nil
}

func (b *wsSegmentedUpstreamBody) finish() {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.finished {
		return
	}
	b.finished = true
	b.dropLocked()
}

func (b *wsSegmentedUpstreamBody) dropLocked() {
	b.refs--
	if b.refs == 0 {
		b.pieces = nil
		b.release()
		b.release = nil
	}
}

type wsSegmentedReader struct {
	mu     sync.Mutex
	owner  *wsSegmentedUpstreamBody
	pieces [][]byte
	index  int
	offset int
}

func (r *wsSegmentedReader) Read(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.owner == nil {
		return 0, io.ErrClosedPipe
	}
	n := 0
	for n < len(p) && r.index < len(r.pieces) {
		copied := copy(p[n:], r.pieces[r.index][r.offset:])
		n += copied
		r.offset += copied
		if r.offset == len(r.pieces[r.index]) {
			r.index++
			r.offset = 0
		}
	}
	if n == 0 && r.index >= len(r.pieces) {
		return 0, io.EOF
	}
	return n, nil
}

func (r *wsSegmentedReader) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.owner == nil {
		return nil
	}
	r.pieces = nil
	r.owner.mu.Lock()
	r.owner.dropLocked()
	r.owner.mu.Unlock()
	r.owner = nil
	return nil
}
