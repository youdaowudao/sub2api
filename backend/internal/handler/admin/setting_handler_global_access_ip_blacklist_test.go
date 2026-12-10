package admin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type globalAccessSettingRepo struct {
	*registrationIPSettingRepo
	readErr error
}

func (r *globalAccessSettingRepo) GetValue(ctx context.Context, key string) (string, error) {
	// Avoid changing process-global logger settings when constructing OpsService.
	if key == service.SettingKeyOpsRuntimeLogConfig {
		return "", errors.New("unrelated runtime log unavailable")
	}
	if r.readErr != nil {
		return "", r.readErr
	}
	return r.registrationIPSettingRepo.GetValue(ctx, key)
}

func TestGlobalAccessIPBlacklistSettings(t *testing.T) {
	const path = "/api/v1/admin/settings/global-access-ip-blacklist"
	const key = service.SettingKeyGlobalAccessIPBlacklist
	repo := &globalAccessSettingRepo{registrationIPSettingRepo: &registrationIPSettingRepo{
		settingHandlerRepoStub: &settingHandlerRepoStub{values: map[string]string{
			service.SettingKeyRegistrationIPBlacklist: `["192.0.2.8"]`,
		}},
	}}
	ops := service.NewOpsService(nil, repo, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	h := NewSettingHandler(nil, nil, nil, ops, nil, nil, nil)
	r := gin.New()
	require.NoError(t, r.SetTrustedProxies([]string{"203.0.113.10/32"}))
	r.GET(path, h.GetGlobalAccessIPBlacklist)
	r.PUT(path, h.UpdateGlobalAccessIPBlacklist)
	request := func(method, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "203.0.113.10:10000"
		req.Header.Set("X-Forwarded-For", "192.0.2.1")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}
	rec := request(http.MethodGet, "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"ips":[]`)
	require.Contains(t, rec.Body.String(), `"client_ip":"192.0.2.1"`)
	for _, tc := range []struct{ body, code string }{
		{`{}`, "GLOBAL_ACCESS_IP_BLACKLIST_INVALID"},
		{`{"ips":null}`, "GLOBAL_ACCESS_IP_BLACKLIST_INVALID"},
		{`{"ips":1}`, "GLOBAL_ACCESS_IP_BLACKLIST_INVALID"},
		{`{"ips":["192.0.2.2",null]}`, "GLOBAL_ACCESS_IP_BLACKLIST_INVALID"},
		{`{"ips":["192.0.2.2",5]}`, "GLOBAL_ACCESS_IP_BLACKLIST_INVALID"},
		{`{"ips":["192.0.2.0/24"]}`, "GLOBAL_ACCESS_IP_BLACKLIST_SELF_LOCK"},
		{`{"ips":["127.0.0.0/8"]}`, "GLOBAL_ACCESS_IP_BLACKLIST_HEALTHCHECK"},
	} {
		rec = request(http.MethodPut, tc.body)
		require.Equal(t, http.StatusBadRequest, rec.Code, tc.body)
		require.Contains(t, rec.Body.String(), tc.code)
		require.Zero(t, repo.writes)
	}
	rec = request(http.MethodPut, `{"ips":[" 198.51.100.7/24 ","2001:0db8::1","198.51.100.0/24",""]}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"ips":["198.51.100.0/24","2001:db8::1"]`)
	require.Equal(t, 1, repo.writes)
	require.Equal(t, 1, repo.reads)
	require.Equal(t, 2, ops.GlobalAccessIPBlacklistRules().PatternCount)
	require.Equal(t, `["192.0.2.8"]`, repo.values[service.SettingKeyRegistrationIPBlacklist])

	repo.writeErr = errors.New("write unavailable")
	rec = request(http.MethodPut, `{"ips":[]}`)
	require.Equal(t, http.StatusInternalServerError, rec.Code)
	require.Equal(t, 2, ops.GlobalAccessIPBlacklistRules().PatternCount)
	repo.writeErr = nil
	repo.readErr = errors.New("read unavailable")
	rec = request(http.MethodGet, "")
	require.Equal(t, http.StatusInternalServerError, rec.Code)
	repo.readErr = nil
	repo.values[key] = `[null]`
	rec = request(http.MethodGet, "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"ips":null`)
	rec = request(http.MethodPut, `{"ips":[]}`)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "[]", repo.values[key])
	require.Zero(t, ops.GlobalAccessIPBlacklistRules().PatternCount)
}

func TestGlobalAccessIPBlacklistSettingsMissingOpsService(t *testing.T) {
	h := NewSettingHandler(nil, nil, nil, nil, nil, nil, nil)
	r := gin.New()
	r.GET("/", h.GetGlobalAccessIPBlacklist)
	r.PUT("/", h.UpdateGlobalAccessIPBlacklist)
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		rec := serveEmailBlacklistJSON(t, r, method, "/", `{"ips":[]}`)
		require.Equal(t, http.StatusInternalServerError, rec.Code)
		require.Contains(t, rec.Body.String(), "GLOBAL_ACCESS_IP_BLACKLIST_UNAVAILABLE")
	}
}

func TestGlobalAccessIPBlacklistNotWrittenByWholePageSettings(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeyGlobalAccessIPBlacklist: `["192.0.2.1"]`,
		service.SettingKeySiteName:                "Original",
	})
	rec := doUpdateSettings(t, h, map[string]any{"site_name": "Renamed", "global_access_ip_blacklist": []string{}}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, `["192.0.2.1"]`, repo.values[service.SettingKeyGlobalAccessIPBlacklist])
	require.NotContains(t, rec.Body.String(), "global_access_ip_blacklist")
}
