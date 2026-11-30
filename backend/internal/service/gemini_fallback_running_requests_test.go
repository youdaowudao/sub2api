//go:build unit && !red_old

package service

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type geminiRunningFallbackUpstream struct {
	geminiSequenceUpstreamStub
	tracker *RunningRequestTracker
	models  []string
}

func (s *geminiRunningFallbackUpstream) Do(req *http.Request, proxy string, accountID int64, concurrency int) (*http.Response, error) {
	for _, row := range s.tracker.Snapshot().Rows {
		if row.AccountID == accountID {
			s.models = append(s.models, row.UpstreamModel)
		}
	}
	return s.geminiSequenceUpstreamStub.Do(req, proxy, accountID, concurrency)
}

func TestGeminiFallbackRunningRequestShowsEachActualTarget(t *testing.T) {
	concurrency := NewConcurrencyService(&runningSlotCache{})
	account := geminiFallbackTestAccount()
	account.Credentials["api_key"] = "test"
	account.Credentials["pool_mode"] = true
	ctx := WithGeminiModelFallback(WithRunningAccount(runningTestScope(concurrency, 1, 2, 10, "flash", RunningRequest), account), true)
	defer EndRunningScope(ctx)
	slot, err := concurrency.AcquireAccountSlot(ctx, account.ID, 2)
	require.NoError(t, err)
	require.True(t, slot.Acquired)
	defer slot.ReleaseFunc()
	rows := concurrency.RunningTracker().Snapshot().Rows
	require.Len(t, rows, 1)
	upstream := &geminiRunningFallbackUpstream{tracker: concurrency.RunningTracker(), geminiSequenceUpstreamStub: geminiSequenceUpstreamStub{responses: []geminiSequenceUpstreamResponse{
		{http.StatusServiceUnavailable, fallback503}, {http.StatusOK, fallbackOK},
	}}}
	repo := &errorPolicyRepoStub{}
	cfg := &config.Config{}
	svc := &GeminiMessagesCompatService{accountRepo: repo, rateLimitService: NewRateLimitService(repo, nil, cfg, nil, nil), httpUpstream: upstream, cfg: cfg}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/flash:generateContent", nil).WithContext(ctx)
	result, err := svc.ForwardNative(ctx, c, account, "flash", "generateContent", false, []byte(geminiTransportTestNativeBody))
	require.NoError(t, err)
	require.Equal(t, "B", result.UpstreamModel)
	require.Equal(t, []string{"A", "B"}, upstream.models)
	current := concurrency.RunningTracker().Snapshot().Rows
	require.Len(t, current, 1)
	require.Equal(t, rows[0].ExecutionID, current[0].ExecutionID)
	require.Equal(t, "B", current[0].UpstreamModel)
}
