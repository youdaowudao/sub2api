//go:build unit && !red_old

package service

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
)

// The shared tests exercise the response, usage, accumulator, and model audit
// on both sides of RED. The terminal metadata and image counts are only exposed
// by the current implementation and are tested through its public callers.
func redCompatReadOpenAICompatBufferedTerminal(svc *OpenAIGatewayService, resp *http.Response, c *gin.Context, account *Account, logPrefix, requestID string) (*apicompat.ResponsesResponse, OpenAIUsage, *apicompat.BufferedResponseAccumulator, openAICompatPriorModelAudit, error) {
	response, usage, acc, prior, _, _, _, err := svc.readOpenAICompatBufferedTerminalWithImages(resp, c, account, logPrefix, requestID)
	return response, usage, acc, prior, err
}
