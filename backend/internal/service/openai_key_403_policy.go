package service

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

const (
	SettingKeyOpenAIKey403Policy = "openai_apikey_403_policy"
	key403Escalate               = "escalate"
	key403TempOnly               = "temp_only"
	maxKey403Revision            = 1<<53 - 1
)

var (
	ErrInvalidKey403Policy = errors.New("invalid OpenAI API key 403 policy")
	ErrKey403Conflict      = errors.New("403 policy has changed. Reload before saving")
)

type Key403Policy struct {
	Mode     string `json:"mode"`
	Revision int64  `json:"revision"`
}

func validKey403Mode(mode string) bool {
	return mode == key403Escalate || mode == key403TempOnly
}

// Missing after a successful read is the original default. A failed read
// must never switch a running instance back to escalation.
func readKey403Policy(values map[string]string) *Key403Policy {
	raw, exists := values[SettingKeyOpenAIKey403Policy]
	if !exists {
		return &Key403Policy{Mode: key403Escalate}
	}
	var policy Key403Policy
	if json.Unmarshal([]byte(raw), &policy) != nil || !validKey403Mode(policy.Mode) ||
		policy.Revision < 1 || policy.Revision > maxKey403Revision {
		return nil
	}
	return &policy
}

type key403Writer interface {
	CompareAndSetKey403Policy(ctx context.Context, base int64, mode string) (Key403Policy, error)
}

func (s *SettingService) UpdateKey403Policy(ctx context.Context, base int64, mode string) (Key403Policy, error) {
	if base < 0 || base >= maxKey403Revision || !validKey403Mode(mode) {
		return Key403Policy{}, ErrInvalidKey403Policy
	}
	writer, ok := s.settingRepo.(key403Writer)
	if !ok {
		return Key403Policy{}, errors.New("403 policy storage unavailable")
	}
	return writer.CompareAndSetKey403Policy(ctx, base, mode)
}

func (s *OpsService) PublishKey403Policy(policy Key403Policy) {
	limiter := s.autoCooldownRateLimiter()
	if limiter == nil {
		return
	}
	for {
		old := limiter.key403Policy.Load()
		if old != nil && old.Revision >= policy.Revision {
			return
		}
		if limiter.key403Policy.CompareAndSwap(old, &policy) {
			return
		}
	}
}

// Redact before truncating. A response can echo this account's credential.
// The original body is still available for policy classification.
func key403Summary(account *Account, summary string) string {
	if key := strings.TrimSpace(account.GetOpenAIProtocolAPIKey()); key != "" {
		summary = strings.ReplaceAll(summary, key, "[redacted]")
	}
	if summary == "" || strings.HasPrefix(summary, "{") || strings.HasPrefix(summary, "[") {
		summary = "上游拒绝了请求"
	}
	return SanitizeGroupProbeError(summary)
}

// Only ordinary API key refusals reach here. The caller has already excluded
// explicit credential and account failures, HTML and provider-specific errors.
func (s *RateLimitService) handleKey403(ctx context.Context, account *Account, summary, msg string) bool {
	policy := s.key403Policy.Load()
	state := TempUnschedState{StatusCode: http.StatusForbidden, RuleIndex: -1}
	switch {
	case policy == nil:
		state.MatchedKeyword = "openai_403_policy_unavailable"
	case policy.Mode == key403TempOnly:
		state.MatchedKeyword = "openai_403_temp_only"
	case s.openAI403CounterCache == nil:
		state.MatchedKeyword = "openai_403_count_unavailable"
	default:
		count, err := s.openAI403CounterCache.IncrementOpenAI403Count(ctx, account.ID, openAI403CounterWindowMinutes)
		switch {
		case err != nil || count <= 0:
			slog.Warn("openai_403_increment_failed", "account_id", account.ID, "error", err)
			state.MatchedKeyword = "openai_403_count_unavailable"
		case count >= openAI403DisableThreshold:
			s.disableAfterOpenAI403(ctx, account, msg, count)
			return true
		default:
			state.MatchedKeyword = "openai_403_temp"
			state.TriggerCount = count
			state.TriggerWindowMinutes = openAI403CounterWindowMinutes
			state.TriggerThreshold = openAI403DisableThreshold
		}
	}

	now := time.Now()
	until := now.Add(openAI403CooldownMinutesDefault * time.Minute)
	state.TriggeredAtUnix, state.UntilUnix = now.Unix(), until.Unix()
	state.ErrorMessage = videoRelayDiagnosticText(ctx, summary)
	raw, err := json.Marshal(state)
	reason := string(raw)
	if err != nil {
		reason = "OpenAI 403 temporary cooldown (details unavailable)"
	}
	s.notifyAccountSchedulingBlocked(account, until, "openai_403_temp")
	if err := s.accountRepo.SetTempUnschedulable(ctx, account.ID, until, reason); err != nil {
		slog.Warn("openai_403_set_temp_unschedulable_failed", "account_id", account.ID, "error", err)
		return true
	}
	slog.Warn("openai_403_temp_unschedulable", "account_id", account.ID, "until", until,
		"source", state.MatchedKeyword, "count", state.TriggerCount, "threshold", state.TriggerThreshold)
	return true
}
