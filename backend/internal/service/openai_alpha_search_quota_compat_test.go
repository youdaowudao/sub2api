package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAlphaSearchWalletPreservesOriginalQuotaHeaderConditions(t *testing.T) {
	// The actual old OpenAI status rule already fails over 402. For a pure
	// wallet 402 the old path did not look at quota headers; ordinary non-
	// failover responses still use the old throttled observation. A newly
	// switchable generic 400 must keep that same observation before switching.
	for _, enabled := range []bool{false, true} {
		for _, withHeaders := range []bool{false, true} {
			for _, tc := range []struct {
				status   int
				body     string
				rejected bool
			}{
				{402, `{"error":{"message":"Account balance is exhausted"}}`, false},
				{400, `{"error":{"code":"context_length_exceeded","message":"Your input exceeds the context window of this model"}}`, false},
				{400, `{"error":{"message":"Invalid search request"}}`, true},
			} {
				pauseRepo := &balanceHTTPRegressionRepo{}
				svc, c, account := newBalanceHTTPRegressionService(t, tc.status, io.NopCloser(strings.NewReader(tc.body)), enabled, pauseRepo)
				account.ID = 31201
				observation := &snapshotUpdateAccountRepo{updateExtraCalls: make(chan map[string]any, 2)}
				svc.accountRepo = observation
				svc.codexSnapshotThrottle = newAccountWriteThrottle(time.Minute)
				if withHeaders {
					upstream, ok := svc.httpUpstream.(*httpUpstreamRecorder)
					require.True(t, ok)
					upstream.resp.Header.Set("x-codex-primary-used-percent", "12")
				}
				req := []byte(`{"id":"search-session","model":"gpt-5.4","commands":{}}`)
				c.Request = httptest.NewRequest(http.MethodPost, "/alpha/search", strings.NewReader(string(req)))
				result, err := svc.ForwardAlphaSearch(context.Background(), c, account, req)
				require.Nil(t, result, "errors do not count as successful searches")
				if tc.status == 402 {
					var fo *UpstreamFailoverError
					require.ErrorAs(t, err, &fo)
					require.Equal(t, 402, fo.StatusCode)
					if enabled {
						require.Equal(t, 1, pauseRepo.pauses)
					} else {
						require.Zero(t, pauseRepo.pauses)
					}
					require.Empty(t, svc.codexSnapshotThrottle.lastByID)
				} else {
					if tc.rejected {
						var fo *UpstreamFailoverError
						require.ErrorAs(t, err, &fo)
						require.Equal(t, http.StatusBadRequest, fo.StatusCode)
						require.Equal(t, GatewayFailureReason("openai_alpha_search_rejected"), fo.Reason)
						require.Equal(t, tc.body, string(fo.ResponseBody))
						require.False(t, fo.RetryableOnSameAccount)
						require.False(t, c.Writer.Written(), "switchable error must not commit the response")
					} else {
						require.NoError(t, err) // request-scoped terminal error was written
						require.True(t, c.Writer.Written())
					}
					require.Zero(t, pauseRepo.pauses)
					if withHeaders {
						require.Contains(t, svc.codexSnapshotThrottle.lastByID, account.ID)
						select {
						case <-observation.updateExtraCalls:
						case <-time.After(2 * time.Second):
							t.Fatal("legacy quota observation was not persisted")
						}
					} else {
						require.Empty(t, svc.codexSnapshotThrottle.lastByID)
					}
				}
				// No newly scheduled header writes outside the original path.
				select {
				case <-observation.updateExtraCalls:
					t.Fatal("unexpected additional quota observation")
				default:
				}
			}
		}
	}
}
