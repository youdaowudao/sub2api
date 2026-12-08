//go:build integration && !red_old

package repository

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	entaccount "github.com/Wei-Shaw/sub2api/ent/account"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Cover the existing real account save, simple-mode four-field form, and
// explicit administrator account export/import route on the same valid B9 row.
func TestVideoRelayReferenceAdministratorSettingsRoundTrip(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 1)
	client := testEntClient(t)
	repo := NewAdminAccountRepository(client, integrationDB, nil)
	cfg := &config.Config{RunMode: config.RunModeStandard}
	svc := service.NewAdminService(cfg, nil, NewAdminGroupRepository(client, integrationDB), repo, NewProxyRepository(client, integrationDB), nil,
		nil, nil, nil, nil, nil, nil, nil, client, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	h := admin.ProvideAccountHandler(cfg, svc, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	router := gin.New()
	router.PUT("/api/v1/admin/accounts/:id", h.Update)
	router.GET("/api/v1/admin/accounts/:id", h.GetByID)
	router.GET("/api/v1/admin/accounts/data", h.ExportData)
	router.POST("/api/v1/admin/accounts/data", h.ImportData)
	path := "/api/v1/admin/accounts/" + strconv.FormatInt(task.AccountID, 10)

	credentials := func(settings map[string]any) map[string]any {
		return map[string]any{
			"base_url": "https://example.invalid", "api_key": "fixture-only", "openai_capabilities": []string{"videos"},
			"model_mapping":                        map[string]any{"public": "base"},
			service.OpenAIVideoRelayCredentialsKey: settings,
		}
	}
	oldForm := func(seconds int) map[string]any {
		return map[string]any{"resolutions": []string{"720p", "1440p"}, "min_seconds": 5, "max_seconds": 10, "default_seconds": seconds}
	}
	settings := oldForm(5)
	settings["reference_format"] = "arrays"
	settings["reference_limits"] = map[string]any{
		"max_images": 2, "max_videos": 1, "max_audios": 1, "max_total": 4,
		"allow_image_base64": true, "image_base64_max_bytes": 1_000_000, "base64_total_max_bytes": 2_000_000,
		"reference_resolutions": []string{"720p", "1440p"},
	}
	settings["reference_upstream_limits"] = map[string]any{
		"video_min_seconds": 0.5, "video_max_seconds": 8, "video_total_max_seconds": 10,
		"video_total_le_output": true, "audio_total_max_seconds": 20,
	}
	settings["model_overrides"] = map[string]any{"base": map[string]any{
		"default_seconds":           10,
		"reference_limits":          map[string]any{"max_images": 1, "max_videos": 1, "max_total": 2, "reference_resolutions": []string{"720p"}},
		"reference_upstream_limits": map[string]any{"video_min_seconds": 1, "video_total_le_output": false},
	}}
	update := func(settings map[string]any) (int, []byte) {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"credentials": credentials(settings), "confirm_mixed_channel_risk": true})
		require.NoError(t, err)
		w := videoRelayAuditRequest(router, "fixture", http.MethodPut, path, string(raw))
		return w.Code, w.Body.Bytes()
	}
	storedRow := func(id int64) (*service.Account, map[string]any) {
		t.Helper()
		a, err := repo.GetByID(ctx, id)
		require.NoError(t, err)
		row, ok := a.Credentials[service.OpenAIVideoRelayCredentialsKey].(map[string]any)
		require.True(t, ok)
		return a, row
	}
	visibleRow := func() map[string]any {
		t.Helper()
		w := videoRelayAuditRequest(router, "fixture", http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var body struct {
			Data struct{ Credentials map[string]any }
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		row, ok := body.Data.Credentials[service.OpenAIVideoRelayCredentialsKey].(map[string]any)
		require.True(t, ok)
		return row
	}

	// Standard complete-admin save and subsequent repository + GET readback.
	status, body := update(settings)
	require.Equal(t, http.StatusOK, status, string(body))
	saved, before := storedRow(task.AccountID)
	require.Equal(t, "arrays", before["reference_format"])
	require.Contains(t, before, "reference_limits")
	require.Contains(t, before, "reference_upstream_limits")
	require.Equal(t, before, visibleRow())
	def, ok := saved.OpenAIVideoRelaySettings()
	require.True(t, ok)
	require.Equal(t, 2, def.ReferenceLimits.MaxImages)
	require.True(t, def.ReferenceLimits.AllowImageBase64)
	require.Equal(t, 2_000_000, def.ReferenceLimits.Base64TotalMaxBytes)
	base, ok := saved.VideoRelaySettingsForModel("base")
	require.True(t, ok)
	require.Equal(t, 10, base.DefaultSeconds)
	require.Equal(t, 1, base.ReferenceLimits.MaxImages)
	require.False(t, base.ReferenceLimits.AllowImageBase64)
	require.Equal(t, []string{"720p"}, base.ReferenceLimits.ReferenceResolutions)
	baseRow := before["model_overrides"].(map[string]any)["base"].(map[string]any)
	observed := baseRow["reference_upstream_limits"].(map[string]any)
	require.Equal(t, false, observed["video_total_le_output"], "explicit false must survive normalization")
	require.Nil(t, observed["video_max_seconds"], "missing metadata is unknown, not inherited field-by-field")

	// The old form still receives only its four fields. Supplying any one
	// of the advanced fields must fail without changing the persisted row.
	cfg.RunMode = config.RunModeSimple
	simple := visibleRow()
	require.Len(t, simple, 4)
	for _, field := range []string{"reference_format", "reference_limits", "reference_upstream_limits"} {
		require.NotContains(t, simple, field)
		bad := oldForm(5)
		bad[field] = before[field]
		status, body = update(bad)
		require.Equal(t, http.StatusBadRequest, status, string(body))
		_, unchanged := storedRow(task.AccountID)
		require.Equal(t, before, unchanged)
	}
	status, body = update(oldForm(6))
	require.Equal(t, http.StatusOK, status, string(body))
	_, after := storedRow(task.AccountID)
	require.EqualValues(t, 6, after["default_seconds"])
	for _, field := range []string{"reference_format", "reference_limits", "reference_upstream_limits", "model_overrides"} {
		require.Equal(t, before[field], after[field], field)
	}
	require.Len(t, visibleRow(), 4)

	// Explicit backup export is different from the simple form: it preserves
	// all authorized account data. Restore this actual returned bundle into a
	// distinct fixture account, through the existing import/normalizer path.
	w := videoRelayAuditRequest(router, "fixture", http.MethodGet, "/api/v1/admin/accounts/data?ids="+strconv.FormatInt(task.AccountID, 10)+"&include_proxies=false", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var exported struct{ Data admin.DataPayload }
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &exported))
	require.Len(t, exported.Data.Accounts, 1)
	require.Equal(t, after, exported.Data.Accounts[0].Credentials[service.OpenAIVideoRelayCredentialsKey])
	restoredName := saved.Name + "-reference-restored"
	exported.Data.Accounts[0].Name = restoredName
	raw, err := json.Marshal(admin.DataImportRequest{Data: exported.Data})
	require.NoError(t, err)
	w = videoRelayAuditRequest(router, "fixture", http.MethodPost, "/api/v1/admin/accounts/data", string(raw))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var imported struct{ Data admin.DataImportResult }
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &imported))
	require.Equal(t, 1, imported.Data.AccountCreated)
	require.Zero(t, imported.Data.AccountFailed)
	id, err := client.Account.Query().Where(entaccount.NameEQ(restoredName)).OnlyID(ctx)
	require.NoError(t, err)
	restored, restoredRow := storedRow(id)
	require.Equal(t, after, restoredRow)
	restoredDefault, ok := restored.OpenAIVideoRelaySettings()
	require.True(t, ok)
	require.Equal(t, 6, restoredDefault.DefaultSeconds)
	require.Equal(t, def.ReferenceLimits, restoredDefault.ReferenceLimits)
	restoredBase, ok := restored.VideoRelaySettingsForModel("base")
	require.True(t, ok)
	require.Equal(t, base, restoredBase)

	cfg.RunMode = config.RunModeStandard
	require.Equal(t, after, visibleRow(), "ordinary complete-admin GET still shows the extended settings")
}
