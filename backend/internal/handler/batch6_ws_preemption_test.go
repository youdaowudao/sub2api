//go:build unit && !red_old

package handler

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func TestBatch6OAuthWSFailoverReusesInboundSessionRegistration(t *testing.T) {
	// Both attempts use one declared client session. The first OAuth account
	// returns a usage-limit event; the second must complete on the same socket.
	runOpenAIResponsesWebSocketUsageLimitCase(t, service.OpenAIWSIngressModeCtxPool, nil, false, true)
}
