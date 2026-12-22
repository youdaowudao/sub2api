//go:build unit

package handler

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type alphaSearchUpstream struct {
	service.HTTPUpstream
	successAccount int64
	failureStatus  int
	onFailure      func()
	calls          []int64
}

const alphaSearchSuccess = `{"output":"search result"}`

func alphaSearchRejection(accountID int64) string {
	return fmt.Sprintf(`{ "error": {"message": "rejected by %d"} }`+"\n", accountID)
}

func (u *alphaSearchUpstream) Do(_ *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	u.calls = append(u.calls, accountID)
	status, contentType, body := http.StatusBadRequest, "application/problem+json", alphaSearchRejection(accountID)
	if accountID == u.successAccount {
		status, contentType, body = http.StatusOK, "application/json", alphaSearchSuccess
	} else {
		if u.failureStatus != 0 {
			status = u.failureStatus
		}
		if u.onFailure != nil {
			u.onFailure()
		}
	}
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {contentType}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}, nil
}

func TestAlphaSearchBadRequestFailover(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name           string
		accountCount   int
		successAccount int64
		maxSwitches    int
		firstType      string
		wantCalls      []int64
		wantStatus     int
		wantBody       string
	}{
		{"next account succeeds", 2, 2, 2, service.AccountTypeAPIKey, []int64{1, 2}, http.StatusOK, alphaSearchSuccess},
		{"single account", 1, 0, 2, service.AccountTypeAPIKey, []int64{1}, http.StatusBadRequest, alphaSearchRejection(1)},
		{"all accounts reject", 2, 0, 3, service.AccountTypeAPIKey, []int64{1, 2}, http.StatusBadRequest, alphaSearchRejection(2)},
		{"switch limit", 3, 3, 1, service.AccountTypeAPIKey, []int64{1, 2}, http.StatusBadRequest, alphaSearchRejection(2)},
		{"oauth passes through", 2, 2, 2, service.AccountTypeOAuth, []int64{1}, http.StatusBadRequest, alphaSearchRejection(1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &openAIWSFailoverHandlerAccountRepoStub{}
			for i := 1; i <= tc.accountCount; i++ {
				account := newPinnedCodexAccount(int64(i), service.StatusActive, true, false)
				account.Concurrency = 0
				account.Credentials["pool_mode"] = true
				account.Credentials["pool_mode_retry_status_codes"] = []any{400}
				repo.accounts = append(repo.accounts, account)
			}
			if tc.firstType == service.AccountTypeOAuth {
				repo.accounts[0].Type = tc.firstType
				repo.accounts[0].Credentials = map[string]any{"access_token": "oauth-token", "chatgpt_account_id": "chatgpt-account"}
			}
			cfg := &config.Config{RunMode: config.RunModeSimple}
			upstream := &alphaSearchUpstream{successAccount: tc.successAccount}
			usage := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 4)}
			billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(billing.Stop)
			gateway := service.NewOpenAIGatewayService(repo, usage, nil, nil, nil, nil, nil, cfg,
				nil, nil, service.NewBillingService(cfg, nil), service.NewRateLimitService(repo, nil, cfg, nil, nil), billing, upstream,
				&service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
			h := NewOpenAIGatewayHandler(gateway, service.NewConcurrencyService(nil), billing, &service.APIKeyService{}, nil, nil, nil, nil, cfg)
			h.maxAccountSwitches = tc.maxSwitches
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/alpha/search", strings.NewReader(`{"model":"gpt-5.6-sol","commands":{"search_query":[{"q":"news"}]}}`))
			group := &service.Group{ID: 42, Platform: service.PlatformOpenAI}
			c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 1, GroupID: &group.ID, Group: group, User: &service.User{ID: 2}})
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 2})

			h.AlphaSearch(c)

			require.Equal(t, tc.wantCalls, upstream.calls)
			require.Equal(t, tc.wantStatus, rec.Code)
			require.Equal(t, tc.wantBody, rec.Body.String())
			require.Empty(t, repo.rateLimitedIDs)
			if tc.wantStatus == http.StatusOK {
				require.Len(t, usage.created, 1)
				require.Equal(t, tc.successAccount, (<-usage.created).AccountID)
				require.Equal(t, "application/json", rec.Header().Get("Content-Type"))
			} else {
				require.Empty(t, usage.created)
				require.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
			}
		})
	}
}

func TestAlphaSearchFailoverRecoveredOpsRecord(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name           string
		successAccount int64
		accountCount   int
		cancel         bool
		wantStatus     int
		wantCalls      []int64
		wantEvent      bool
	}{
		{"500 then success", 2, 2, false, http.StatusOK, []int64{1, 2}, true},
		{"client leaves after 500", 2, 2, true, 499, []int64{1}, true},
		{"500 exhausted", 0, 1, false, http.StatusBadGateway, []int64{1}, true},
		{"direct success", 1, 1, false, http.StatusOK, []int64{1}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupOpsErrorLogTestQueue(t, 4)
			repo := &openAIWSFailoverHandlerAccountRepoStub{}
			for i := 1; i <= tc.accountCount; i++ {
				account := newPinnedCodexAccount(int64(i), service.StatusActive, true, false)
				account.Concurrency = 0
				repo.accounts = append(repo.accounts, account)
			}
			cfg := &config.Config{RunMode: config.RunModeSimple}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			upstream := &alphaSearchUpstream{successAccount: tc.successAccount, failureStatus: http.StatusInternalServerError}
			if tc.cancel {
				upstream.onFailure = cancel
			}
			usage := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 4)}
			billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(billing.Stop)
			gateway := service.NewOpenAIGatewayService(repo, usage, nil, nil, nil, nil, nil, cfg,
				nil, nil, service.NewBillingService(cfg, nil), service.NewRateLimitService(repo, nil, cfg, nil, nil), billing, upstream,
				&service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
			h := NewOpenAIGatewayHandler(gateway, service.NewConcurrencyService(nil), billing, &service.APIKeyService{}, nil, nil, nil, nil, cfg)
			h.maxAccountSwitches = 2
			ops := service.NewOpsService(&ingressRejectOpsRepo{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			router := gin.New()
			router.Use(OpsErrorLoggerMiddleware(ops))
			router.POST("/v1/alpha/search", func(c *gin.Context) {
				group := &service.Group{ID: 42, Platform: service.PlatformOpenAI}
				c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 1, GroupID: &group.ID, Group: group, User: &service.User{ID: 2}})
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 2})
				h.AlphaSearch(c)
			})
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/alpha/search", strings.NewReader(`{"model":"gpt-5.6-sol","commands":{"search_query":[{"q":"news"}]}}`)).WithContext(ctx))
			require.Equal(t, tc.wantCalls, upstream.calls)
			require.Equal(t, tc.wantStatus, rec.Code)
			if tc.wantStatus == http.StatusOK {
				require.Len(t, usage.created, 1)
				require.Equal(t, tc.successAccount, (<-usage.created).AccountID)
			} else {
				require.Empty(t, usage.created)
			}
			if !tc.wantEvent {
				require.Zero(t, OpsErrorLogQueueLength())
				return
			}
			require.Equal(t, int64(1), OpsErrorLogQueueLength())
			job := <-opsErrorLogQueue
			require.Equal(t, tc.wantStatus, job.entry.StatusCode)
			require.NotNil(t, job.entry.UpstreamErrorsJSON)
			events, err := service.ParseOpsUpstreamErrors(*job.entry.UpstreamErrorsJSON)
			require.NoError(t, err)
			require.Len(t, events, 1)
			require.Equal(t, int64(1), events[0].AccountID)
			require.Equal(t, http.StatusInternalServerError, events[0].UpstreamStatusCode)
			require.Equal(t, "failover", events[0].Kind)
			require.NotNil(t, job.entry.AccountID)
			require.Equal(t, int64(1), *job.entry.AccountID)
		})
	}
}

// The real search handler enters its normal upstream transport and sees the
// inbound HTTP connection close while waiting. No upstream response is produced.
type canceledAlphaSearchTransport struct {
	service.HTTPUpstream
	started chan struct{}
	calls   []int64
}

func (u *canceledAlphaSearchTransport) Do(req *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	u.calls = append(u.calls, accountID)
	if len(u.calls) == 1 {
		close(u.started)
	}
	select {
	case <-req.Context().Done():
		return nil, req.Context().Err()
	case <-time.After(5 * time.Second):
		return nil, context.DeadlineExceeded
	}
}

func TestAlphaSearchHTTPClientClosedAwaitingResponse(t *testing.T) {
	setupOpsErrorLogTestQueue(t, 2)
	repo := &openAIWSFailoverHandlerAccountRepoStub{}
	for i := int64(1); i <= 2; i++ {
		account := newPinnedCodexAccount(i, service.StatusActive, true, false)
		account.Concurrency = 0
		repo.accounts = append(repo.accounts, account)
	}
	cfg := &config.Config{RunMode: config.RunModeSimple}
	upstream := &canceledAlphaSearchTransport{started: make(chan struct{})}
	usage := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 4)}
	billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	gateway := service.NewOpenAIGatewayService(repo, usage, nil, nil, nil, nil, nil, cfg,
		nil, nil, service.NewBillingService(cfg, nil), service.NewRateLimitService(repo, nil, cfg, nil, nil), billing, upstream,
		&service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
	h := NewOpenAIGatewayHandler(gateway, service.NewConcurrencyService(nil), billing, &service.APIKeyService{}, nil, nil, nil, nil, cfg)
	h.maxAccountSwitches = 2
	ops := service.NewOpsService(nil, &opsAdvancedSettingsRepoStub{advanced: `{"ignore_context_canceled":false}`}, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	finished := make(chan int, 1)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Next()
		finished <- c.Writer.Status()
	}, OpsErrorLoggerMiddleware(ops))
	router.POST("/v1/alpha/search", middleware.RequestBodyLimit(4096), middleware.RejectConflictingRequestFields(), func(c *gin.Context) {
		group := &service.Group{ID: 42, Platform: service.PlatformOpenAI}
		c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 1, GroupID: &group.ID, Group: group, User: &service.User{ID: 2}})
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 2})
		h.AlphaSearch(c)
	})
	server := httptest.NewServer(router)
	defer server.Close()
	conn, err := net.DialTimeout("tcp", server.Listener.Addr().String(), 2*time.Second)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	body := `{"model":"gpt-5.6-sol","commands":{"search_query":[{"q":"news"}]}}`
	_, err = fmt.Fprintf(conn, "POST /v1/alpha/search HTTP/1.1\r\nHost: test\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
	require.NoError(t, err)
	select {
	case <-upstream.started:
	case <-time.After(5 * time.Second):
		t.Fatal("search did not enter upstream transport")
	}
	require.NoError(t, conn.Close())
	select {
	case status := <-finished:
		require.Equal(t, 499, status)
	case <-time.After(6 * time.Second):
		t.Fatal("search did not finish after disconnect")
	}
	require.Len(t, upstream.calls, 1)
	require.Empty(t, usage.created)
	require.Empty(t, repo.rateLimitedIDs)
	require.Len(t, opsErrorLogQueue, 1)
	entry := (<-opsErrorLogQueue).entry
	require.Equal(t, awaitingResponseMessage, entry.ErrorMessage)
	require.Equal(t, "client", entry.ErrorOwner)
	require.Equal(t, "P3", entry.Severity)
	require.NotNil(t, entry.UpstreamLatencyMs)
	require.Empty(t, entry.UpstreamErrors)
	require.Empty(t, entry.ErrorBody)
}
