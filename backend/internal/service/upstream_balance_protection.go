package service

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"math/big"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

const (
	upstreamBalanceExhaustedKeyword = "upstream_balance_exhausted"
	upstreamBalancePauseDuration    = 10 * time.Minute
)

var (
	// Remove only the known, terminal request-id suffix; a third suffix or any
	// leftover prose prevents the subsequent whole-message match.
	balanceRequestIDSuffix = regexp.MustCompile(`(?: \(request id: [A-Za-z0-9_-]{1,128}\)){1,2}$`)
	balanceQuotaMessage    = regexp.MustCompile(`^(?:insufficient user quota, *remaining quota|用户额度不足, *剩余额度) *[:：] *[$＄¥￥]? *([+-]?(?:[0-9]+(?:\.[0-9]+)?|\.[0-9]+))$`)
)

// Match only the observed pre-consume rejection, never the general balance
// exhaustion messages. Bound both decimal components before exact comparison.
var upstreamPreConsumeMessage = regexp.MustCompile(`^Not enough quota to pre-consume for this request: ＄([0-9]{1,20}(?:\.[0-9]{1,20})?) remaining, ＄([0-9]{1,20}(?:\.[0-9]{1,20})?) required \(request id: [A-Za-z0-9_-]{1,128}\)$`)

// balanceErrorFields contains only fields at one evidence level. A JSON null,
// number, object or array is never interpreted as a string error category.
type balanceErrorFields struct {
	code, typ, message string
	nested             json.RawMessage
}

func parseBalanceErrorFields(body []byte) (balanceErrorFields, bool) {
	var fields balanceErrorFields
	decoder := json.NewDecoder(bytes.NewReader(body))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return fields, false
	}
	seen := make(map[string]bool, 4)
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return fields, false
		}
		key, ok := keyToken.(string)
		if !ok {
			return fields, false
		}
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			return fields, false
		}
		var target *string
		switch key {
		case "code":
			target = &fields.code
		case "type":
			target = &fields.typ
		case "message":
			target = &fields.message
		case "error":
			// Duplicate evidence fields are ambiguous, not last-value-wins.
			fields.nested = raw
		default:
			continue
		}
		if seen[key] {
			return fields, false
		}
		seen[key] = true
		if target != nil && (len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, target) != nil) {
			return fields, false
		}
	}
	fields.code = strings.ToLower(strings.TrimSpace(fields.code))
	fields.typ = strings.ToLower(strings.TrimSpace(fields.typ))
	return fields, true
}

type balanceErrorEvidence struct {
	balanceErrorFields
	wrapped      bool
	envelopeType string
	envelopeCode string
}

// readBalanceErrorEvidence accepts either a single top-level error or an error
// object in a generic envelope. It never assembles missing fields across levels.
func readBalanceErrorEvidence(body []byte) (balanceErrorEvidence, bool) {
	if !utf8.Valid(body) || !json.Valid(body) {
		return balanceErrorEvidence{}, false
	}
	// Other error representations are ambiguous alongside the permitted
	// root/error message. The existing gateway may give detail or response.error
	// precedence (including explicit credential/request rejection).
	if gjson.GetBytes(body, "response.error").Exists() || gjson.GetBytes(body, "detail").Exists() {
		return balanceErrorEvidence{}, false
	}
	root, ok := parseBalanceErrorFields(body)
	if !ok {
		return balanceErrorEvidence{}, false
	}
	if root.nested == nil {
		return balanceErrorEvidence{balanceErrorFields: root}, true
	}
	if root.typ != "" && root.typ != "error" || strings.TrimSpace(root.message) != "" {
		return balanceErrorEvidence{}, false
	}
	inner, ok := parseBalanceErrorFields(root.nested)
	if !ok || inner.nested != nil {
		return balanceErrorEvidence{}, false
	}
	return balanceErrorEvidence{
		balanceErrorFields: inner,
		wrapped:            true,
		envelopeType:       root.typ,
		envelopeCode:       root.code,
	}, true
}

func balanceCodeCompatible(outer, inner string) bool {
	return outer == "" || outer == inner
}

func balanceBillingErrorType(typ string) bool {
	return typ == "" || typ == "error" || typ == "billing_error"
}

func balanceMessageEquals(message, expected string) bool {
	return message == expected || message == expected+"（账户余额不足，请及时充值）" || message == expected+" （账户余额不足，请及时充值）"
}

// classifyUpstreamBalanceExhaustion is deliberately a closed set, not a
// keyword search. A positive amount cannot be rounded down to zero: all
// accepted nonnegative decimal strings must contain only zero digits.
func classifyUpstreamBalanceExhaustion(status int, body []byte, complete bool) (string, bool) {
	if !complete || (status != http.StatusPaymentRequired && status != http.StatusForbidden && status != http.StatusTooManyRequests) {
		return "", false
	}
	evidence, ok := readBalanceErrorEvidence(body)
	if !ok {
		return "", false
	}
	// A relay may put one complete JSON error inside error.message. The
	// outer category may only be a generic envelope with a compatible code.
	message := strings.TrimSpace(evidence.message)
	if evidence.wrapped && strings.HasPrefix(message, "{") {
		if evidence.typ != "" && evidence.typ != "error" {
			return "", false
		}
		inner, ok := readBalanceErrorEvidence([]byte(message))
		if !ok || !balanceCodeCompatible(evidence.code, inner.code) || !balanceCodeCompatible(evidence.envelopeCode, inner.code) {
			return "", false
		}
		evidence = inner
	}
	if !balanceCodeCompatible(evidence.envelopeCode, evidence.code) {
		return "", false
	}
	// Keep the original accepted message (rather than the whole body), with
	// request IDs removed. Arbitrary fields and echoed user text never enter
	// persistent state.
	message = balanceRequestIDSuffix.ReplaceAllString(strings.TrimSpace(evidence.message), "")
	message = strings.Join(strings.Fields(message), " ")
	normalized := strings.ToLower(message)
	code, typ := evidence.code, evidence.typ

	matched := false
	switch status {
	case http.StatusForbidden:
		switch {
		case code == "insufficient_balance" && balanceBillingErrorType(typ) &&
			balanceMessageEquals(normalized, "insufficient account balance"):
			matched = true
		case typ == "billing_error" && (code == "" || code == "insufficient_balance") &&
			balanceMessageEquals(normalized, "insufficient balance"):
			matched = true
		case code == "insufficient_user_quota" && (typ == "" || typ == "error" || typ == "new_api_error"),
			code == "" && evidence.wrapped && evidence.envelopeType == "error" && typ == "<nil>":
			parts := balanceQuotaMessage.FindStringSubmatch(normalized)
			if len(parts) == 2 {
				amount := parts[1]
				matched = strings.HasPrefix(amount, "-") || strings.Trim(amount, "+0.") == ""
			}
		}
	case http.StatusPaymentRequired:
		matched = (code == "" || code == "insufficient_balance") && balanceBillingErrorType(typ) &&
			(normalized == "account balance is exhausted" ||
				normalized == "account balance is exhausted. please recharge or redeem a card before retrying.")
	case http.StatusTooManyRequests:
		matched = (code == "insufficient_quota" || typ == "insufficient_quota") &&
			(code == "" || code == "insufficient_quota") &&
			(typ == "" || typ == "error" || typ == "insufficient_quota") &&
			(balanceMessageEquals(normalized, "insufficient account balance") ||
				balanceMessageEquals(normalized, "insufficient balance"))
	}
	if !matched {
		return "", false
	}
	return sanitizeUpstreamErrorMessage(message), true
}

// isUpstreamPreConsumeRejection only changes retry eligibility for this
// request. A positive balance insufficient for this request is not evidence
// that the account should be paused for other requests.
func isUpstreamPreConsumeRejection(account *Account, status int, body []byte, complete bool) bool {
	if !complete || status != http.StatusForbidden {
		return false
	}
	evidence, ok := readBalanceErrorEvidence(body)
	if !ok || !evidence.wrapped || evidence.envelopeCode != "" || evidence.envelopeType != "" ||
		evidence.code != "insufficient_user_quota" || evidence.typ != "new_api_error" {
		return false
	}
	parts := upstreamPreConsumeMessage.FindStringSubmatch(evidence.message)
	if len(parts) != 3 {
		return false
	}
	remaining, ok := new(big.Rat).SetString(parts[1])
	if !ok || remaining.Sign() <= 0 {
		return false
	}
	required, ok := new(big.Rat).SetString(parts[2])
	if !ok || required.Cmp(remaining) <= 0 {
		return false
	}
	return isUpstreamBalancePauseAccount(account) &&
		!account.IsCustomErrorCodesEnabled() && len(matchTempUnschedulableRules(account, status, body)) == 0
}

// balanceTempUnschedRepository is separate from the unconditional/extend-only
// pause operation. A stale selected account must not override a current pause
// or an administrator's account/credential changes.
type balanceTempUnschedRepository interface {
	SetBalanceTempUnschedulableIfEligible(ctx context.Context, account *Account, until time.Time, reason string) (bool, error)
}

func isUpstreamBalancePauseAccount(account *Account) bool {
	if account == nil || !account.IsActive() || !account.Schedulable ||
		account.Type != AccountTypeAPIKey || !account.IsPoolMode() || account.IsShadow() {
		return false
	}
	switch account.Platform {
	case PlatformOpenAI, PlatformAnthropic, PlatformGemini, PlatformGrok:
		return true
	default:
		return false
	}
}

// TryPauseUpstreamBalance returns true when this HTTP error was adjudicated by
// automatic balance protection. It is not a promise that persistence succeeded:
// the current request must still avoid retrying the known-exhausted account.
func (s *RateLimitService) TryPauseUpstreamBalance(ctx context.Context, account *Account, status int, body []byte, complete bool) bool {
	if s == nil || !isUpstreamBalancePauseAccount(account) ||
		account.IsCustomErrorCodesEnabled() || len(matchTempUnschedulableRules(account, status, body)) != 0 {
		return false
	}
	message, matched := classifyUpstreamBalanceExhaustion(status, body, complete)
	if !matched {
		return false
	}
	// Preserve existing explicit request-level denials before doing any account
	// state mutation. The legacy HTTP caller still owns its response handling.
	upstreamMsg := sanitizeUpstreamErrorMessage(strings.TrimSpace(extractUpstreamErrorMessage(body)))
	if hit, _, _ := detectOpenAICyberPolicy(body); hit || isOpenAIContextWindowError(upstreamMsg, body) ||
		(account.Platform == PlatformOpenAI && isOpenAIHTTPUpstreamAccessStateError(status, upstreamMsg, body)) ||
		(account.Platform == PlatformGrok && isGrokContentPolicyRejection(status, body)) {
		return false
	}
	if s.settingService == nil || !s.settingService.IsUpstreamBalanceAutoPauseEnabled(ctx) {
		return false
	}
	now := time.Now()
	if account.TempUnschedulableUntil != nil && now.Before(*account.TempUnschedulableUntil) {
		return true
	}
	until := now.Add(upstreamBalancePauseDuration)
	state := &TempUnschedState{
		UntilUnix:       until.Unix(),
		TriggeredAtUnix: now.Unix(),
		StatusCode:      status,
		MatchedKeyword:  upstreamBalanceExhaustedKeyword,
		RuleIndex:       -1,
		ErrorMessage:    truncateTempUnschedMessage([]byte(message), tempUnschedMessageMaxBytes),
		Scope:           TempUnschedScopeAccount,
	}
	reason, err := json.Marshal(state)
	if err != nil {
		slog.Warn("upstream_balance_pause_reason_failed", "account_id", account.ID)
		return true
	}
	repo, ok := s.accountRepo.(balanceTempUnschedRepository)
	if !ok {
		slog.Warn("upstream_balance_pause_repository_unavailable", "account_id", account.ID)
		return true
	}
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	updated, err := repo.SetBalanceTempUnschedulableIfEligible(persistCtx, account, until, string(reason))
	if err != nil {
		// SQL/driver errors may include credential parameters. Never put them
		// or the upstream body in the new policy's logs.
		slog.Warn("upstream_balance_pause_persist_failed", "account_id", account.ID, "status_code", status)
		return true
	}
	if !updated {
		return true
	}
	s.notifyAccountSchedulingBlocked(account, until, upstreamBalanceExhaustedKeyword)
	if s.tempUnschedCache != nil {
		if err := s.tempUnschedCache.SetTempUnsched(persistCtx, account.ID, state); err != nil {
			slog.Warn("upstream_balance_pause_cache_failed", "account_id", account.ID)
		}
	}
	slog.Info("upstream_balance_account_paused", "account_id", account.ID, "status_code", status, "until", until)
	return true
}
