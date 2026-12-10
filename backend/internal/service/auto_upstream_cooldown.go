package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/tidwall/gjson"
)

const AutoHTTPCooldownsExtraKey = "auto_http_cooldowns"

type autoCooldownContextKey struct{}
type autoCooldownHTTPTimeKey struct{}

type autoCooldownRuntime struct {
	policy atomic.Pointer[AutoCooldownPolicy]
	queue  atomic.Pointer[chan autoCooldownBatch]
}

type autoCooldownRequest struct {
	service          *RateLimitService
	group            int64
	route            string
	model            string
	failed           []AutoCooldownFailure
	backup           *AutoCooldownAccount
	forwardStarted   bool
	selectionBound   bool
	skipObservations bool
	requestedModel   string
}

type AutoCooldownAccount struct {
	ID              int64
	ProxyID         *int64
	Platform        string
	Type            string
	Scope           string
	Model           string
	Endpoint        string
	BaseFingerprint string
	RoutingFields   json.RawMessage
}

type AutoCooldownFailure struct {
	Account  AutoCooldownAccount
	Policy   AutoCooldownPolicy
	EventID  string
	At       time.Time
	HTTPCode int
}

type autoCooldownHTTPProof struct {
	policy *AutoCooldownPolicy
	at     time.Time
}

type AutoCooldownWrite struct {
	Failure AutoCooldownFailure
	Backup  AutoCooldownAccount
	Oldest  time.Time
	GroupID int64
	Route   string
}

type autoCooldownBatch struct {
	group  int64
	route  string
	failed []AutoCooldownFailure
	backup *AutoCooldownAccount
}

type autoCooldownCounter interface {
	RecordAutoCooldownFailure(context.Context, AutoCooldownFailure, bool) (time.Time, error)
}

type autoCooldownUsageReader interface {
	HasAutoCooldownOutput(context.Context, int64, string, time.Time, time.Time) (bool, error)
}

type autoCooldownAccountWriter interface {
	ApplyAutoCooldown(context.Context, AutoCooldownWrite) (bool, error)
}

func (s *RateLimitService) publishAutoCooldownPolicy(policy AutoCooldownPolicy) {
	for {
		current := s.autoCooldown.policy.Load()
		if current != nil && current.Revision >= policy.Revision {
			return
		}
		if s.autoCooldown.policy.CompareAndSwap(current, &policy) {
			return
		}
	}
}

func (s *RateLimitService) startAutoCooldown(ctx context.Context) <-chan struct{} {
	queue := make(chan autoCooldownBatch, 256)
	done := make(chan struct{})
	if !s.autoCooldown.queue.CompareAndSwap(nil, &queue) {
		close(done)
		return done
	}
	go func() {
		defer close(done)
		defer s.autoCooldown.queue.CompareAndSwap(&queue, nil)
		for ctx.Err() == nil {
			select {
			case <-ctx.Done():
				return
			case batch := <-queue:
				taskCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
				s.runAutoCooldown(taskCtx, batch)
				cancel()
			}
		}
	}()
	return done
}

func (s *GatewayService) WithAutoCooldown(ctx context.Context, groupID *int64, route, requestedModel, model string) context.Context {
	return beginAutoCooldown(ctx, s.rateLimitService, groupID, route, requestedModel, model)
}

func (s *OpenAIGatewayService) WithAutoCooldown(ctx context.Context, groupID *int64, route, requestedModel, model string) context.Context {
	return beginAutoCooldown(ctx, s.rateLimitService, groupID, route, requestedModel, model)
}

func beginAutoCooldown(ctx context.Context, service *RateLimitService, groupID *int64, route, requestedModel, model string) context.Context {
	if groupID == nil || *groupID <= 0 || service == nil || model == "" || requestedModel == "" {
		return ctx
	}
	return context.WithValue(ctx, autoCooldownContextKey{}, &autoCooldownRequest{service: service, group: *groupID, route: route, model: model, requestedModel: requestedModel})
}

func autoCooldownFrom(ctx context.Context) *autoCooldownRequest {
	if ctx == nil {
		return nil
	}
	request, _ := ctx.Value(autoCooldownContextKey{}).(*autoCooldownRequest)
	return request
}

func withoutAutoCooldown(ctx context.Context) context.Context {
	if autoCooldownFrom(ctx) == nil {
		return ctx
	}
	return context.WithValue(ctx, autoCooldownContextKey{}, (*autoCooldownRequest)(nil))
}

func autoCooldownSelectionContext(ctx context.Context, boundOrUnknown bool) context.Context {
	request := autoCooldownFrom(ctx)
	if request == nil {
		return ctx
	}
	if boundOrUnknown {
		request.selectionBound = true
		if !request.forwardStarted {
			request.skipObservations = true
		}
		return withoutAutoCooldown(ctx)
	}
	return ctx
}

func autoCooldownStickyContext(ctx context.Context, accountID int64, err error, excludedIDs map[int64]struct{}) context.Context {
	_, excluded := excludedIDs[accountID]
	return autoCooldownSelectionContext(ctx, (accountID > 0 && !excluded) || (err != nil && !errors.Is(err, ErrStickySessionNotFound)))
}

func resetAutoCooldownSelection(ctx context.Context) {
	if request := autoCooldownFrom(ctx); request != nil {
		request.selectionBound = request.skipObservations
	}
}

func MarkAutoCooldownForwardStarted(ctx context.Context) {
	if request := autoCooldownFrom(ctx); request != nil {
		request.forwardStarted = true
	}
}

func captureAutoCooldownHTTPProof(ctx context.Context) autoCooldownHTTPProof {
	if request := autoCooldownFrom(ctx); request != nil && !request.skipObservations {
		if policy := request.service.autoCooldown.policy.Load(); policy != nil && policy.Enabled {
			return autoCooldownHTTPProof{policy: policy, at: time.Now()}
		}
	}
	return autoCooldownHTTPProof{}
}

func withAutoCooldownHTTPTime(ctx context.Context) context.Context {
	proof := captureAutoCooldownHTTPProof(ctx)
	if proof.policy == nil {
		return ctx
	}
	return context.WithValue(ctx, autoCooldownHTTPTimeKey{}, proof)
}

func autoCooldownHTTPTime(ctx context.Context) autoCooldownHTTPProof {
	proof, _ := ctx.Value(autoCooldownHTTPTimeKey{}).(autoCooldownHTTPProof)
	return proof
}

func autoCooldownCompletedResponsesJSON(body []byte) bool {
	if !gjson.ValidBytes(body) {
		return false
	}
	response := gjson.ParseBytes(body)
	return response.IsObject() && autoCooldownUniqueJSONKeys(response) &&
		response.Get("status").String() == "completed" && response.Get("error").Type == gjson.Null
}

func autoCooldownCompletedChatJSON(body []byte) bool {
	if !gjson.ValidBytes(body) {
		return false
	}
	response := gjson.ParseBytes(body)
	if !response.IsObject() || !autoCooldownUniqueJSONKeys(response) || response.Get("error").Type != gjson.Null {
		return false
	}
	rawChoices := response.Get("choices")
	if !rawChoices.IsArray() {
		return false
	}
	choices := rawChoices.Array()
	indexes := make(map[int64]struct{}, len(choices))
	for _, choice := range choices {
		index, ok := autoCooldownChatChoiceIndex(choice)
		if _, duplicate := indexes[index]; !ok || duplicate || !autoCooldownSuccessfulChatFinish(choice.Get("finish_reason").String()) {
			return false
		}
		indexes[index] = struct{}{}
	}
	return len(choices) > 0
}

// A standby proof must have the same meaning for both the forwarding JSON
// decoder and the fast reader here. Duplicate keys can make them disagree.
func autoCooldownUniqueJSONKeys(value gjson.Result) bool {
	valid := true
	switch {
	case value.IsObject():
		seen := make(map[string]struct{})
		value.ForEach(func(key, child gjson.Result) bool {
			name := strings.Map(autoCooldownFoldJSONRune, key.String())
			if _, duplicate := seen[name]; duplicate {
				valid = false
				return false
			}
			seen[name] = struct{}{}
			valid = autoCooldownUniqueJSONKeys(child)
			return valid
		})
	case value.IsArray():
		value.ForEach(func(_, child gjson.Result) bool {
			valid = autoCooldownUniqueJSONKeys(child)
			return valid
		})
	}
	return valid
}

func autoCooldownFoldJSONRune(value rune) rune {
	for {
		next := unicode.SimpleFold(value)
		if next <= value {
			return next
		}
		value = next
	}
}

func autoCooldownChatChoiceIndex(choice gjson.Result) (int64, bool) {
	raw := choice.Get("index")
	if !choice.IsObject() || raw.Type != gjson.Number {
		return 0, false
	}
	index, err := strconv.ParseUint(raw.Raw, 10, 31)
	return int64(index), err == nil
}

func autoCooldownSuccessfulChatFinish(reason string) bool {
	switch reason {
	case "stop", "tool_calls", "function_call":
		return true
	default:
		return false
	}
}

type autoCooldownChatTermination struct {
	choices map[int64]bool
	failed  bool
}

func (t *autoCooldownChatTermination) observeEvent(line string) {
	if event, ok := extractOpenAISSEEventLine(line); ok && event == "error" {
		t.failed = true
	}
}

func (t *autoCooldownChatTermination) observe(payload string) {
	if strings.TrimSpace(payload) == "" {
		return
	}
	if !gjson.Valid(payload) {
		t.failed = true
		return
	}
	response := gjson.Parse(payload)
	if !response.IsObject() || !autoCooldownUniqueJSONKeys(response) || response.Get("error").Type != gjson.Null || response.Get("type").String() == "error" {
		t.failed = true
		return
	}
	rawChoices := response.Get("choices")
	if !rawChoices.Exists() {
		return
	}
	if !rawChoices.IsArray() {
		t.failed = true
		return
	}
	choices := rawChoices.Array()
	indexes := make(map[int64]struct{}, len(choices))
	for _, choice := range choices {
		index, ok := autoCooldownChatChoiceIndex(choice)
		if _, duplicate := indexes[index]; !ok || duplicate || t.choices[index] {
			t.failed = true
			return
		}
		indexes[index] = struct{}{}
		if t.choices == nil {
			t.choices = make(map[int64]bool)
		}
		if reason := choice.Get("finish_reason").String(); reason != "" {
			if autoCooldownSuccessfulChatFinish(reason) {
				t.choices[index] = true
			} else {
				t.failed = true
			}
		} else if _, exists := t.choices[index]; !exists {
			t.choices[index] = false
		}
	}
}

func (t autoCooldownChatTermination) completed() bool {
	if t.failed || len(t.choices) == 0 {
		return false
	}
	for _, finished := range t.choices {
		if !finished {
			return false
		}
	}
	return true
}

func autoCooldownNeedsBackup(ctx context.Context) bool {
	request := autoCooldownFrom(ctx)
	return request != nil && len(request.failed) > 0
}

func autoCooldownScope(group int64, route, model, mapped string) string {
	digest := sha256.Sum256([]byte(strconv.FormatInt(group, 10) + "\x00" + route + "\x00" + model + "\x00" + mapped))
	return hex.EncodeToString(digest[:16])
}

func (r *autoCooldownRequest) accountEvidence(account *Account, mappedModel string) (AutoCooldownAccount, bool) {
	if !r.acceptsAccount(account) || mappedModel == "" || account.GetMappedModel(r.model) != mappedModel {
		return AutoCooldownAccount{}, false
	}
	digest := sha256.Sum256([]byte(account.GetCredential("base_url")))
	fields := map[string]any{
		"model_mapping":                   account.Credentials["model_mapping"],
		"openai_capabilities":             account.Credentials["openai_capabilities"],
		"api_protocol":                    account.Credentials["api_protocol"],
		"openai_responses_mode":           account.Extra["openai_responses_mode"],
		"openai_responses_supported":      account.Extra["openai_responses_supported"],
		"openai_passthrough":              account.Extra["openai_passthrough"],
		"openai_oauth_passthrough":        account.Extra["openai_oauth_passthrough"],
		"openai_passthrough_model_filter": account.Extra["openai_passthrough_model_filter"],
	}
	routing, err := json.Marshal(fields)
	if err != nil || len(routing) > 16*1024 {
		return AutoCooldownAccount{}, false
	}
	return AutoCooldownAccount{
		ID: account.ID, Platform: account.Platform, Type: account.Type, ProxyID: account.ProxyID,
		Scope: autoCooldownScope(r.group, r.route, r.requestedModel, mappedModel), Model: mappedModel,
		BaseFingerprint: hex.EncodeToString(digest[:]), RoutingFields: routing,
	}, true
}

func (r *autoCooldownRequest) acceptsAccount(account *Account) bool {
	if r == nil || account == nil || !slices.Contains(account.GroupIDs, r.group) {
		return false
	}
	if _, exists := account.Credentials["api_base_urls"]; exists {
		return false
	}
	if account.Platform == PlatformGemini {
		return account.Type == AccountTypeAPIKey &&
			strings.HasPrefix(r.route, "gemini:") &&
			!HasGeminiModelFallbacks(account.Credentials)
	}
	return account.Platform == PlatformOpenAI &&
		(account.Type == AccountTypeAPIKey || account.Type == AccountTypeOAuth) &&
		!account.IsShadow() && !account.IsMultiProtocolAPIKey() && !account.RoutesProtocolByInbound() && !account.IsAnthropicProtocol()
}

func autoCooldownBlocksAccount(ctx context.Context, account *Account, model string) bool {
	request := autoCooldownFrom(ctx)
	if !request.acceptsAccount(account) || request.selectionBound || request.model != model {
		return false
	}
	entries, _ := account.Extra[AutoHTTPCooldownsExtraKey].(map[string]any)
	if len(entries) == 0 {
		return false
	}
	entry, _ := entries[autoCooldownScope(request.group, request.route, request.requestedModel, account.GetMappedModel(model))].(map[string]any)
	until, _ := entry["until"].(string)
	expiresAt, err := time.Parse(time.RFC3339Nano, until)
	return err == nil && time.Now().Before(expiresAt)
}

func tagAutoCooldownHTTPFailure(ctx context.Context, account *Account, mappedModel, endpoint string, proof autoCooldownHTTPProof, e *UpstreamFailoverError) *UpstreamFailoverError {
	request := autoCooldownFrom(ctx)
	if request == nil || request.skipObservations || e == nil || endpoint == "" || proof.policy == nil || e.RequestScopedTransient || e.Reason != "" || !e.ShouldRetryNextAccount() ||
		e.BoundUpstreamPassthrough || e.Scope == GatewayFailureScopeProvider || e.Scope == GatewayFailureScopeRequest {
		return e
	}
	switch e.StatusCode {
	case 502, 503, 504:
	default:
		return e
	}
	if proof.at.Before(proof.policy.EffectiveAt) {
		return e
	}
	if evidence, ok := request.accountEvidence(account, mappedModel); ok {
		evidence.Endpoint = endpoint
		e.autoCooldown = &AutoCooldownFailure{Account: evidence, Policy: *proof.policy, At: proof.at, HTTPCode: e.StatusCode}
	}
	return e
}

func RecordAutoCooldownAbandoned(ctx context.Context, e *UpstreamFailoverError) {
	request := autoCooldownFrom(ctx)
	if request == nil || request.skipObservations || e == nil || e.autoCooldown == nil || ctx.Err() != nil {
		return
	}
	for _, failure := range request.failed {
		if failure.Account.ID == e.autoCooldown.Account.ID && failure.Account.Scope == e.autoCooldown.Account.Scope {
			return
		}
	}
	failure := *e.autoCooldown
	failure.EventID = uuid.NewString()
	request.failed = append(request.failed, failure)
}

func RecordAutoCooldownBackup(ctx context.Context, account *Account, mappedModel, endpoint string, output int, completed bool) {
	request := autoCooldownFrom(ctx)
	if request == nil || request.skipObservations || len(request.failed) == 0 || endpoint == "" || !completed || output <= 0 || ctx.Err() != nil ||
		account == nil || !account.IsSchedulableForModelWithContext(context.Background(), request.model) {
		return
	}
	if mappedModel == "" {
		mappedModel = request.model
	}
	if evidence, ok := request.accountEvidence(account, mappedModel); ok {
		evidence.Endpoint = endpoint
		request.backup = &evidence
	}
}

func RecordOpenAIAutoCooldownBackup(ctx context.Context, account *Account, result *OpenAIForwardResult, endpoint string) {
	if result == nil || result.OpenAIWSMode || result.UpstreamHeaders == nil {
		return
	}
	if result.UpstreamEndpoint != "" {
		endpoint = result.UpstreamEndpoint
	}
	RecordAutoCooldownBackup(ctx, account, result.UpstreamModel, endpoint, result.Usage.OutputTokens, !result.ClientDisconnect && result.AutoCooldownCompleted)
}

func FinishAutoCooldown(ctx context.Context) {
	request := autoCooldownFrom(ctx)
	if request == nil || len(request.failed) == 0 || ctx.Err() != nil {
		return
	}
	if queue := request.service.autoCooldown.queue.Load(); queue != nil {
		select {
		case *queue <- autoCooldownBatch{group: request.group, route: request.route, failed: request.failed, backup: request.backup}:
		default:
			slog.Debug("gateway.auto_cooldown_queue_full")
		}
	}
}

func (s *RateLimitService) runAutoCooldown(ctx context.Context, batch autoCooldownBatch) {
	counter, canCount := s.tempUnschedCache.(autoCooldownCounter)
	usage, canCheckUsage := s.usageRepo.(autoCooldownUsageReader)
	writer, canWrite := s.accountRepo.(autoCooldownAccountWriter)
	if !canCount || !canCheckUsage || !canWrite {
		return
	}
	for _, failure := range batch.failed {
		if current := s.autoCooldown.policy.Load(); current == nil || !current.Enabled || current.Revision != failure.Policy.Revision {
			continue
		}
		backup := batch.backup
		canPause := backup != nil && backup.ID != failure.Account.ID && backup.Platform == failure.Account.Platform &&
			backup.Endpoint == failure.Account.Endpoint
		oldest, err := counter.RecordAutoCooldownFailure(ctx, failure, canPause)
		if err != nil || oldest.IsZero() {
			continue
		}
		now := time.Now()
		output, err := usage.HasAutoCooldownOutput(ctx, failure.Account.ID, failure.Account.Model, now.Add(-time.Duration(failure.Policy.WindowSeconds)*time.Second), now)
		if err != nil || output {
			continue
		}
		paused, err := writer.ApplyAutoCooldown(ctx, AutoCooldownWrite{Failure: failure, Backup: *backup, Oldest: oldest, GroupID: batch.group, Route: batch.route})
		if err != nil {
			slog.Warn("gateway.auto_cooldown_write_failed", "account_id", failure.Account.ID, "err", err)
		} else if paused {
			slog.Info("gateway.auto_upstream_cooldown", "account_id", failure.Account.ID, "group_id", batch.group, "model", failure.Account.Model, "status", failure.HTTPCode, "revision", failure.Policy.Revision)
		}
	}
}
