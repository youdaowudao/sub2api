package service

import (
	"errors"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/gin-gonic/gin"
)

const (
	wsQuotaFallbackTTL        = time.Minute
	wsQuotaFallbackMaxEntries = 4096
)

// A short, one-shot transport hint for a rejected thread. It is not a
// session pool or an admission limit. Missing/expired hints leave the
// original reconnect behavior in place.
type wsQuotaFallbackHints struct {
	mu    sync.Mutex
	until map[string]time.Time
}

func (h *wsQuotaFallbackHints) put(scope string, now time.Time) {
	if scope == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.until) >= wsQuotaFallbackMaxEntries {
		for key, expires := range h.until {
			if !now.Before(expires) {
				delete(h.until, key)
			}
		}
		if len(h.until) >= wsQuotaFallbackMaxEntries {
			return
		}
	}
	if h.until == nil {
		h.until = make(map[string]time.Time)
	}
	h.until[scope] = now.Add(wsQuotaFallbackTTL)
}

func (h *wsQuotaFallbackHints) take(scope string, now time.Time) bool {
	if scope == "" {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	expires, exists := h.until[scope]
	delete(h.until, scope)
	return exists && now.Before(expires)
}

func IsWSConnectionOrUserBudgetExceeded(err error) bool {
	var rejection *httputil.BodyMemoryBudgetRejection
	return errors.As(err, &rejection) && (rejection.ConnectionExceeded || rejection.UserExceeded)
}

// ShouldHintWSQuotaFallback covers every exhausted WS limit, including the WS
// and shared totals: without the hint Codex re-uploads its whole history on
// each reconnect before it falls back to HTTP by itself.
func ShouldHintWSQuotaFallback(err error) bool {
	var rejection *httputil.BodyMemoryBudgetRejection
	return errors.As(err, &rejection) && rejection.WS
}

// Require an explicit thread identity: multiple Codex child threads can
// share the same session ID. The existing scope also isolates the API key
// and execution lane.
func wsQuotaFallbackScope(c *gin.Context) string {
	scope, threadID := resolveOpenAIWSExecutionScope(c, nil, getAPIKeyIDFromContext(c))
	if threadID == "" {
		return ""
	}
	return scope
}

func (s *OpenAIGatewayService) MarkWSQuotaFallback(c *gin.Context) {
	if s != nil {
		s.wsQuotaFallback.put(wsQuotaFallbackScope(c), time.Now())
	}
}

func (s *OpenAIGatewayService) ConsumeWSQuotaFallback(c *gin.Context) bool {
	return s != nil && s.wsQuotaFallback.take(wsQuotaFallbackScope(c), time.Now())
}
