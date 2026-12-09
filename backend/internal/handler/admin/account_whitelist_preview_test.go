//go:build unit

package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type whitelistPreviewRepo struct {
	service.AccountRepository
	account     *service.Account
	reads       int
	errorWrites int
}

func (r *whitelistPreviewRepo) GetByID(_ context.Context, id int64) (*service.Account, error) {
	r.reads++
	if id != r.account.ID {
		return nil, service.ErrAccountNotFound
	}
	return r.account, nil
}

func (r *whitelistPreviewRepo) SetError(context.Context, int64, string) error {
	r.errorWrites++
	return nil
}

func (r *whitelistPreviewRepo) UpdateExtra(context.Context, int64, map[string]any) error {
	return nil
}

type whitelistPreviewUpstream struct {
	service.HTTPUpstream
	requests []*http.Request
	status   int
	body     string
	catalog  string
}

type accountModelPreviewHandler interface {
	TestModelPreview(*gin.Context)
}

func (u *whitelistPreviewUpstream) DoWithTLS(req *http.Request, _ string, _ int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	u.requests = append(u.requests, req)
	if req.Method == http.MethodGet {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(u.catalog))}, nil
	}
	return &http.Response{StatusCode: u.status, Body: io.NopCloser(strings.NewReader(u.body))}, nil
}

func TestAccountWhitelistPreviewReusesSyncedCommandCodeProtocol(t *testing.T) {
	const candidate = "candidate-native-responses"
	const base = "https://upstream.example/provider/v1"
	repo := &whitelistPreviewRepo{account: &service.Account{
		ID: 123, Platform: service.PlatformCommandCode, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{
			"api_key": "test-key", "base_url": base,
			"api_base_urls": map[string]any{service.APIProtocolChatCompletions: base, service.APIProtocolResponses: base},
		},
	}}
	upstream := &whitelistPreviewUpstream{
		status:  http.StatusOK,
		catalog: `{"data":[{"id":"candidate-native-responses","supported_endpoints":["/responses"],"context_window":4096,"reasoning":false,"input_modalities":["text"]}]}`,
		body:    "data: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\ndata: {\"type\":\"response.completed\"}\n\n",
	}
	svc := service.NewAccountTestService(repo, nil, nil, nil, nil, upstream, &config.Config{}, nil)
	h := &AccountHandler{adminService: &availableModelsAdminService{account: *repo.account}, accountTestService: svc}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/accounts/:id/models/sync-upstream", h.SyncUpstreamModels)
	router.POST("/accounts/:id/test", func(c *gin.Context) { c.Set("auth_method", service.AuditAuthMethodJWT); h.Test(c) })
	// The RED baseline predates this dedicated route. Leave it absent on that side.
	if preview, ok := any(h).(accountModelPreviewHandler); ok {
		router.POST("/accounts/:id/test/model-preview", func(c *gin.Context) {
			c.Set("auth_method", service.AuditAuthMethodJWT)
			preview.TestModelPreview(c)
		})
	}

	synced := httptest.NewRecorder()
	router.ServeHTTP(synced, httptest.NewRequest(http.MethodPost, "/accounts/123/models/sync-upstream", nil))
	require.Equal(t, http.StatusOK, synced.Code, synced.Body.String())
	var response struct {
		Data struct {
			PreviewProtocols map[string]string `json:"preview_protocols"`
		} `json:"data"`
	}
	require.NoError(t, json.NewDecoder(synced.Body).Decode(&response))
	protocol := response.Data.PreviewProtocols[candidate]
	require.Equal(t, "responses", protocol)
	require.Len(t, upstream.requests, 1)
	require.Equal(t, base+"/models", upstream.requests[0].URL.String())

	withoutProtocol := httptest.NewRecorder()
	router.ServeHTTP(withoutProtocol, httptest.NewRequest(http.MethodPost, "/accounts/123/test", strings.NewReader(`{"preview_model":"candidate-native-responses"}`)))
	require.Contains(t, withoutProtocol.Body.String(), `"code":"test_not_started"`)
	require.Len(t, upstream.requests, 1)

	withProtocol := httptest.NewRecorder()
	body := fmt.Sprintf(`{"preview_model":%q,"preview_protocol":%q}`, candidate, protocol)
	router.ServeHTTP(withProtocol, httptest.NewRequest(http.MethodPost, "/accounts/123/test/model-preview", strings.NewReader(body)))
	require.Len(t, upstream.requests, 2)
	request := upstream.requests[1]
	require.Equal(t, http.MethodPost, request.Method)
	require.Equal(t, base+"/responses", request.URL.String())
	var payload struct{ Model string }
	require.NoError(t, json.NewDecoder(request.Body).Decode(&payload))
	require.Equal(t, candidate, payload.Model)
	require.Contains(t, withProtocol.Body.String(), `"success":true`)
}

func TestAccountBatchModelPreviewRequiresOnlyACandidateTarget(t *testing.T) {
	h, ok := any(&AccountHandler{}).(accountModelPreviewHandler)
	require.True(t, ok, "the dedicated preview handler must exist")
	for _, body := range []string{"", `{}`, `null`, `{"preview_model":null}`, `{"model_id":"claude-default"}`, `{"preview_model":"claude-candidate","test_concurrency":1}`} {
		c, rec := scheduledWhitelistRequest(http.MethodPost, service.AuditAuthMethodJWT, body, nil)
		h.TestModelPreview(c)
		require.Equal(t, http.StatusBadRequest, rec.Code, body)
	}
	c, rec := scheduledWhitelistRequest(http.MethodPost, service.AuditAuthMethodAdminAPIKey, `{"preview_model":"claude-candidate"}`, nil)
	h.TestModelPreview(c)
	require.Equal(t, http.StatusForbidden, rec.Code)
}

func TestDedicatedWhitelistPostsCannotReachLegacyRoutesAfterRollback(t *testing.T) {
	router := gin.New()
	var legacy int
	for _, route := range []string{"/accounts/:id/test", "/accounts/:id/whitelist-test-run"} {
		router.POST(route, func(c *gin.Context) { legacy++; c.Status(http.StatusNoContent) })
	}
	for path, body := range map[string]string{
		"/accounts/1/test/model-preview":       `{"preview_model":"candidate"}`,
		"/accounts/1/whitelist-test-run/draft": `{"concurrency":1,"models":[{"model":"candidate","preview_protocol":""}]}`,
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
		require.Equal(t, http.StatusNotFound, rec.Code)
		require.NotContains(t, rec.Body.String(), `"reason"`)
	}
	require.Zero(t, legacy)
}

func TestAccountWhitelistPreviewUsesExactModelWithoutUpdatingAccount(t *testing.T) {
	const candidate = "claude-candidate"
	const validStream = "data: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"hello\"}}\n\ndata: {\"type\":\"message_stop\"}\n\n"
	for _, tc := range []struct {
		name, auth, request, upstreamBody string
		upstreamStatus, httpStatus, sends int
		wantSuccess                       bool
	}{
		{"candidate_inference", service.AuditAuthMethodJWT, `{"preview_model":"claude-candidate"}`, validStream, 200, 200, 1, true},
		{"candidate_denied", service.AuditAuthMethodJWT, `{"preview_model":"claude-candidate"}`, "model unavailable", 403, 200, 1, false},
		{"empty_stream", service.AuditAuthMethodJWT, `{"preview_model":"claude-candidate"}`, "data: {\"type\":\"message_stop\"}\n\n", 200, 200, 1, false},
		{"saved_mapping_required", service.AuditAuthMethodJWT, `{"model_id":"claude-candidate","mapping_target":"claude-candidate"}`, "", 200, 200, 0, false},
		{"rejects_other_test_options", service.AuditAuthMethodJWT, `{"preview_model":"claude-candidate","mode":"compact"}`, "", 200, 400, 0, false},
		{"rejects_non_model", service.AuditAuthMethodJWT, `{"preview_model":"https://other.example/model"}`, "", 200, 200, 0, false},
		{"restricted_caller", "api_key", `{"preview_model":"claude-candidate"}`, "", 200, 403, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mapping := map[string]any{"claude-*": "claude-existing"}
			repo := &whitelistPreviewRepo{account: &service.Account{
				ID: 1, Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey,
				Credentials: map[string]any{"api_key": "test-key", "base_url": "https://upstream.example", "model_mapping": mapping},
			}}
			upstream := &whitelistPreviewUpstream{status: tc.upstreamStatus, body: tc.upstreamBody}
			svc := service.NewAccountTestService(repo, nil, nil, nil, nil, upstream, &config.Config{}, nil)
			h := &AccountHandler{accountTestService: svc}
			gin.SetMode(gin.TestMode)
			router := gin.New()
			router.POST("/accounts/:id/test", func(c *gin.Context) { c.Set("auth_method", tc.auth); h.Test(c) })
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/accounts/1/test", strings.NewReader(tc.request)))

			require.Equal(t, tc.httpStatus, rec.Code, rec.Body.String())
			require.Len(t, upstream.requests, tc.sends)
			if tc.httpStatus >= 400 {
				require.Zero(t, repo.reads)
			}
			if tc.sends > 0 {
				var payload struct{ Model string }
				require.NoError(t, json.NewDecoder(upstream.requests[0].Body).Decode(&payload))
				require.Equal(t, candidate, payload.Model)
				require.Equal(t, "upstream.example", upstream.requests[0].URL.Host)
				require.Equal(t, 1, repo.reads)
				require.Contains(t, rec.Body.String(), `"model":"claude-candidate"`)
			}
			require.Equal(t, tc.wantSuccess, strings.Contains(rec.Body.String(), `"success":true`), rec.Body.String())
			require.Zero(t, repo.errorWrites)
			require.Equal(t, map[string]any{"claude-*": "claude-existing"}, repo.account.Credentials["model_mapping"])
		})
	}
}
