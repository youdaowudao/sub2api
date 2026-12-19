package service

import (
	"context"
	"crypto/sha256"
	"log/slog"
	"maps"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

type openAIConversationKey struct {
	userID  int64
	session [32]byte
	model   string
}

type openAIConversationFailure struct {
	rateCount, unclearCount         int
	lastRate                        time.Time
	rateExpires, unclearExpires     time.Time
	rateAvoidUntil, otherAvoidUntil time.Time
}

func (f openAIConversationFailure) expired(now time.Time) bool {
	return !now.Before(f.rateExpires) && !now.Before(f.unclearExpires) &&
		!now.Before(f.rateAvoidUntil) && !now.Before(f.otherAvoidUntil)
}

type openAIConversationFailures struct {
	accounts map[int64]openAIConversationFailure
	updated  time.Time
}

type openAIConversationGuardState struct {
	mu            sync.Mutex
	conversations map[openAIConversationKey]*openAIConversationFailures
}

func (s *openAIConversationGuardState) snapshot(key openAIConversationKey, now time.Time) map[int64]openAIConversationFailure {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.conversations[key]
	if entry == nil {
		return nil
	}
	for id, failure := range entry.accounts {
		if failure.expired(now) {
			delete(entry.accounts, id)
		}
	}
	if len(entry.accounts) == 0 {
		delete(s.conversations, key)
		return nil
	}
	return maps.Clone(entry.accounts)
}

func (s *openAIConversationGuardState) complete(key openAIConversationKey, id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry := s.conversations[key]; entry != nil {
		delete(entry.accounts, id)
		if len(entry.accounts) == 0 {
			delete(s.conversations, key)
		}
	}
}

func (s *openAIConversationGuardState) record(key openAIConversationKey, id int64, code string, settings UpstreamChargedFailureSettings, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conversations == nil {
		s.conversations = make(map[openAIConversationKey]*openAIConversationFailures)
	}
	entry := s.conversations[key]
	if entry == nil {
		if len(s.conversations) >= openAIModelTransientDefaultMax {
			var oldestKey openAIConversationKey
			var oldest time.Time
			for k, e := range s.conversations {
				for accountID, failure := range e.accounts {
					if failure.expired(now) {
						delete(e.accounts, accountID)
					}
				}
				if len(e.accounts) == 0 {
					delete(s.conversations, k)
					continue
				}
				if oldest.IsZero() || e.updated.Before(oldest) {
					oldest, oldestKey = e.updated, k
				}
			}
			if len(s.conversations) >= openAIModelTransientDefaultMax {
				delete(s.conversations, oldestKey)
			}
		}
		entry = &openAIConversationFailures{accounts: make(map[int64]openAIConversationFailure)}
		s.conversations[key] = entry
	}
	for accountID, failure := range entry.accounts {
		if failure.expired(now) {
			delete(entry.accounts, accountID)
		}
	}
	failure := entry.accounts[id]
	switch code {
	case "rate_limit_exceeded":
		if !now.Before(failure.rateExpires) {
			failure.rateCount = 0
		}
		failure.rateCount++
		failure.lastRate = now
		failure.rateExpires = now.Add(time.Duration(settings.RateLimitAvoidMinutes) * time.Minute)
		if failure.rateCount >= settings.RateLimitSwitchAfter {
			failure.rateAvoidUntil = failure.rateExpires
		}
	case "upstream_error":
		if !now.Before(failure.unclearExpires) {
			failure.unclearCount = 0
		}
		failure.unclearCount++
		failure.unclearExpires = now.Add(time.Duration(settings.AvoidMinutes) * time.Minute)
		if failure.unclearCount >= settings.UnclearSwitchAfter {
			failure.otherAvoidUntil = failure.unclearExpires
		}
	case "invalid_compaction_state", "invalid_encrypted_content", "codex_response_context_unavailable":
		failure.otherAvoidUntil = now.Add(time.Duration(settings.AvoidMinutes) * time.Minute)
	}
	entry.accounts[id] = failure
	entry.updated = now
}

type openAIConversationGuardContextKey struct{}

const openAIConversationGuardGinKey = "openai_conversation_guard"

type OpenAIConversationGuard struct {
	key          openAIConversationKey
	continuation bool
	failures     map[int64]openAIConversationFailure
	settings     UpstreamChargedFailureSettings
	fallbackUsed bool

	streamSettings UpstreamChargedFailureSettings
	newAPIHeader   bool
	completed      bool
	failureCode    string
}

func (s *OpenAIGatewayService) BeginOpenAIConversationGuard(c *gin.Context, userID int64, body []byte, model string, continuation bool) *OpenAIConversationGuard {
	session := s.ExtractSessionID(c, body)
	if session == "" {
		return nil
	}
	guard := &OpenAIConversationGuard{
		key:          openAIConversationKey{userID: userID, session: sha256.Sum256([]byte(session)), model: model},
		continuation: continuation,
	}
	c.Set(openAIConversationGuardGinKey, guard)
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), openAIConversationGuardContextKey{}, guard))
	return guard
}

func conversationGuardFromGin(c *gin.Context) *OpenAIConversationGuard {
	if c == nil {
		return nil
	}
	value, _ := c.Get(openAIConversationGuardGinKey)
	guard, _ := value.(*OpenAIConversationGuard)
	return guard
}

func conversationGuardFromContext(ctx context.Context) *OpenAIConversationGuard {
	guard, _ := ctx.Value(openAIConversationGuardContextKey{}).(*OpenAIConversationGuard)
	return guard
}

func (s *OpenAIGatewayService) WaitOpenAIConversationGuard(ctx context.Context, guard *OpenAIConversationGuard) bool {
	if guard == nil {
		return true
	}
	now := time.Now()
	guard.failures = s.conversationGuardState.snapshot(guard.key, now)
	if len(guard.failures) == 0 {
		return true
	}
	guard.settings = s.settingService.cachedUpstreamChargedFailureSettings()
	if !guard.settings.Enabled {
		return true
	}
	accountID, until := guard.initialWait(now)
	return waitConversationGuard(ctx, accountID, until)
}

func (g *OpenAIConversationGuard) initialWait(now time.Time) (int64, time.Time) {
	var latest openAIConversationFailure
	var accountID int64
	for id, failure := range g.failures {
		if now.Before(failure.rateExpires) && failure.lastRate.After(latest.lastRate) {
			latest, accountID = failure, id
		}
	}
	if accountID == 0 {
		return 0, time.Time{}
	}
	var seconds int
	switch {
	case now.Before(latest.rateAvoidUntil) || now.Before(latest.otherAvoidUntil):
		if !g.continuation {
			return 0, time.Time{}
		}
		seconds = g.settings.RateLimitNoAlternativeWaitSeconds
	case latest.rateCount == 1:
		seconds = g.settings.RateLimitFirstWaitSeconds
	default:
		seconds = g.settings.RateLimitNextWaitSeconds
	}
	return accountID, latest.lastRate.Add(time.Duration(seconds) * time.Second)
}

func waitConversationGuard(ctx context.Context, accountID int64, until time.Time) bool {
	if err := ctx.Err(); err != nil {
		return false
	}
	delay := time.Until(until)
	if delay <= 0 {
		return true
	}
	slog.Info("openai_conversation_failure_wait", "account_id", accountID, "wait_seconds", delay.Seconds())
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil
	}
}

// avoidedAccounts returns only additional exclusions, leaving caller and user
// exclusions intact. The longest remaining rate-limit wait covers every
// previously excluded account that could be selected on the fallback pass.
func (g *OpenAIConversationGuard) avoidedAccounts(now time.Time, excluded map[int64]struct{}) (map[int64]struct{}, int64, time.Time) {
	if g == nil || !g.settings.Enabled || g.continuation || g.fallbackUsed {
		return nil, 0, time.Time{}
	}
	var additional map[int64]struct{}
	var waitAccount int64
	var waitUntil time.Time
	for id, failure := range g.failures {
		if _, alreadyExcluded := excluded[id]; alreadyExcluded {
			continue
		}
		rateAvoided := now.Before(failure.rateAvoidUntil)
		if !rateAvoided && !now.Before(failure.otherAvoidUntil) {
			continue
		}
		if additional == nil {
			additional = make(map[int64]struct{})
		}
		additional[id] = struct{}{}
		if rateAvoided {
			until := failure.lastRate.Add(time.Duration(g.settings.RateLimitNoAlternativeWaitSeconds) * time.Second)
			if until.After(waitUntil) {
				waitUntil, waitAccount = until, id
			}
		}
	}
	return additional, waitAccount, waitUntil
}

func (s *OpenAIGatewayService) noteUpstreamHeader(c *gin.Context, header http.Header) {
	if guard := conversationGuardFromGin(c); guard != nil {
		guard.streamSettings = s.settingService.cachedUpstreamChargedFailureSettings()
		guard.newAPIHeader = hasNewAPIResponseHeader(header)
		guard.completed = false
		guard.failureCode = ""
	}
}

func noteUpstreamCompleted(c *gin.Context) {
	if guard := conversationGuardFromGin(c); guard != nil {
		guard.completed = true
	}
}

func noteAfterOutputFailure(c *gin.Context, payload []byte) {
	if guard := conversationGuardFromGin(c); guard != nil {
		switch code := openAIStreamFailedEventErrorCode(payload); code {
		case "rate_limit_exceeded", "upstream_error", "invalid_compaction_state", "invalid_encrypted_content", "codex_response_context_unavailable":
			guard.failureCode = code
		}
	}
}

func (s *OpenAIGatewayService) FinishOpenAIConversationGuard(ctx context.Context, guard *OpenAIConversationGuard, account *Account) {
	if guard == nil {
		return
	}
	settings, completed, code, header := guard.streamSettings, guard.completed, guard.failureCode, guard.newAPIHeader
	guard.streamSettings = UpstreamChargedFailureSettings{}
	guard.completed, guard.failureCode, guard.newAPIHeader = false, "", false
	if !settings.Enabled || account == nil {
		return
	}
	if completed {
		s.conversationGuardState.complete(guard.key, account.ID)
		return
	}
	if code == "" || account.Type != AccountTypeAPIKey {
		return
	}
	now := time.Now()
	if !account.IsNewAPIUpstream() {
		if _, manual := account.Extra[UpstreamNewAPIManualExtraKey].(bool); manual || !header {
			return
		}
		baseURL := account.GetCredential("base_url")
		writer, ok := s.accountRepo.(NewAPIUpstreamMarkerRepository)
		if !ok || baseURL == "" {
			return
		}
		writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		saved, err := writer.MarkNewAPIUpstreamDetected(writeCtx, account.ID, baseURL)
		if err != nil {
			slog.Warn("openai_newapi_detection_failed", "account_id", account.ID, "error", err)
		}
		if err != nil || !saved {
			return
		}
	}
	s.conversationGuardState.record(guard.key, account.ID, code, settings, now)
}
