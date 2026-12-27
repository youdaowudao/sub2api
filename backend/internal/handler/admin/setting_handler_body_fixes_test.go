//go:build unit && !red_old

package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type bodyFixesRepo struct {
	*settingHandlerRepoStub
	writes int
	fail   bool
}

func (r *bodyFixesRepo) GetValue(ctx context.Context, key string) (string, error) {
	if key == service.SettingKeyOpsRuntimeLogConfig {
		return "", errors.New("skip global log setup")
	}
	return r.settingHandlerRepoStub.GetValue(ctx, key)
}

func (r *bodyFixesRepo) CompareAndSetRequestBodyFixes(ctx context.Context, base int64, field string, enabled bool) (service.RequestBodyFixes, error) {
	r.writes++
	var current service.RequestBodyFixes
	if r.fail {
		return current, errors.New("test storage unavailable")
	}
	if prev, ok := r.values[service.SettingKeyRequestBodyFixes]; ok {
		if err := json.Unmarshal([]byte(prev), &current); err != nil {
			return current, err
		}
	}
	if current.Revision != base {
		return current, service.ErrRequestBodyFixConflict
	}
	switch field {
	case "ws_bridge_tool_detection":
		current.WSBridge = enabled
	case "http_tool_rewrite":
		current.HTTPTools = enabled
	default:
		panic("unknown switch reached storage")
	}
	current.Revision++
	data, err := json.Marshal(current)
	if err == nil {
		r.values[service.SettingKeyRequestBodyFixes] = string(data)
	}
	return current, err
}

func TestRequestBodyFixAdminSaveConflictAndRestart(t *testing.T) {
	repo := &bodyFixesRepo{settingHandlerRepoStub: &settingHandlerRepoStub{values: map[string]string{}}}
	cfg := &config.Config{}
	restart := func() *service.OpsService {
		return service.NewOpsService(nil, repo, cfg, nil, nil, nil, nil, &service.OpenAIGatewayService{}, nil, nil, nil)
	}
	h := &SettingHandler{settingService: service.NewSettingService(repo, cfg), opsService: restart()}
	put := func(body string) int {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings/request-body-fixes", strings.NewReader(body))
		h.UpdateRequestBodyFix(c)
		return rec.Code
	}
	require.Equal(t, &service.RequestBodyFixes{}, h.opsService.EffectiveRequestBodyFixes())
	for _, bad := range []string{
		`{}`, `{"field":"ws_bridge_tool_detection","base_revision":0,"enabled":null}`,
		`{"field":"unknown","base_revision":0,"enabled":true}`,
		`{"field":"http_tool_rewrite","base_revision":-1,"enabled":true}`,
		`{"field":"http_tool_rewrite","base_revision":0,"enabled":true,"extra":true}`,
		`{"field":"http_tool_rewrite","base_revision":0,"enabled":true} {}`,
	} {
		require.Equal(t, 400, put(bad))
	}
	require.Zero(t, repo.writes)
	const first = `{"field":"ws_bridge_tool_detection","base_revision":0,"enabled":true}`
	require.Equal(t, 200, put(first))
	require.Equal(t, 409, put(first))
	require.Equal(t, 200, put(`{"field":"http_tool_rewrite","base_revision":1,"enabled":true}`))
	const rollback = `{"field":"ws_bridge_tool_detection","base_revision":2,"enabled":false}`
	repo.fail = true
	require.Equal(t, 500, put(rollback))
	require.Equal(t, &service.RequestBodyFixes{WSBridge: true, HTTPTools: true, Revision: 2}, h.opsService.EffectiveRequestBodyFixes())
	repo.fail = false
	require.Equal(t, 200, put(rollback))
	want := &service.RequestBodyFixes{HTTPTools: true, Revision: 3}
	require.Equal(t, want, h.opsService.EffectiveRequestBodyFixes())
	h.opsService = restart()
	require.Equal(t, want, h.opsService.EffectiveRequestBodyFixes())
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
	h.GetSettings(c)
	require.Equal(t, http.StatusOK, rec.Code)
	var page struct {
		Data struct {
			Body struct {
				Saved     *service.RequestBodyFixes `json:"saved"`
				Effective *service.RequestBodyFixes `json:"effective"`
			} `json:"request_body_fixes"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &page))
	require.Equal(t, want, page.Data.Body.Saved)
	require.Equal(t, want, page.Data.Body.Effective)
}
