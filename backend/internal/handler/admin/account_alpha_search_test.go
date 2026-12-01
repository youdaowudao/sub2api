//go:build unit && !red_old

package admin

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type accountAlphaSearchHandlerRepo struct {
	service.AccountRepository
	account       *service.Account
	reads, clears int
}

func (r *accountAlphaSearchHandlerRepo) GetByID(_ context.Context, id int64) (*service.Account, error) {
	r.reads++
	if id != r.account.ID {
		return nil, service.ErrAccountNotFound
	}
	return r.account, nil
}

func (r *accountAlphaSearchHandlerRepo) ClearError(_ context.Context, _ int64) error {
	r.clears++
	return nil
}

type accountAlphaSearchHandlerTransport struct {
	service.HTTPUpstream
	calls int
}

func (u *accountAlphaSearchHandlerTransport) Do(_ *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	u.calls++
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"output":"fixture search result"}`))}, nil
}

func TestAccountHandlerAlphaSearchTestDoesNotRecoverAccount(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{}
	account := &service.Account{ID: 1, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusError,
		Credentials: map[string]any{"api_key": "fixture-only", "base_url": "https://example.com"},
	}
	repo := &accountAlphaSearchHandlerRepo{account: account}
	upstream := &accountAlphaSearchHandlerTransport{}
	svc := service.NewAccountTestService(repo, nil, nil, nil, nil, upstream, cfg, nil)
	svc.SetOpenAIGatewayService(service.NewOpenAIGatewayService(repo, nil, nil, nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil, upstream, nil, nil, nil, nil, nil, nil, nil, nil))
	h := &AccountHandler{accountTestService: svc, rateLimitService: service.NewRateLimitService(repo, nil, cfg, nil, nil)}
	router := gin.New()
	router.POST("/api/v1/admin/accounts/:id/test", h.Test)
	call := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/accounts/1/test", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)
		return rec
	}
	for _, invalid := range []string{
		`{"mode":"alpha_search","model_id":"m","prompt":"q","mapping_target":null}`,
		`{"mode":" ALPHA_SEARCH ","model_id":"m","prompt":"q","mapping_target":"t"}`,
		`{"mode":"alpha_search","model_id":"m","prompt":"q","image_data_url":"fixture"}`,
	} {
		require.Equal(t, http.StatusBadRequest, call(invalid).Code)
	}
	require.Zero(t, repo.reads)
	require.Zero(t, upstream.calls)

	rec := call(`{"mode":" ALPHA_SEARCH ","model_id":"m","prompt":"q"}`)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"success":true`)
	require.Equal(t, 1, repo.reads)
	require.Equal(t, 1, upstream.calls)
	require.Zero(t, repo.clears, "search test must not clear the existing account error")

	// The old successful-test recovery remains active for other test modes.
	account.Extra = map[string]any{"synthetic_ui_test": true}
	rec = call(`{"mode":"default","model_id":"m"}`)
	require.Contains(t, rec.Body.String(), `"success":true`)
	require.Equal(t, 3, repo.reads)
	require.Equal(t, 1, repo.clears)
	require.Equal(t, 1, upstream.calls)
}
