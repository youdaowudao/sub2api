//go:build unit

package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/stretchr/testify/require"
)

// Saving settings is a whole-document PUT. A client that sends only the field it
// cares about must not reset everything else: a payload as small as
// `{"risk_control_enabled":true}` used to clear site_name, after which
// getStringOrDefault rendered the empty value as the built-in default and the
// login page silently changed name.

func TestUpdateSettingsPartialPayloadKeepsUnsentKeys(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeySiteName:         "Example Gateway",
		service.SettingKeySiteSubtitle:     "Example Gateway Platform",
		service.SettingKeySMTPHost:         "smtp.example.com",
		service.SettingKeySMTPFrom:         "noreply@example.com",
		service.SettingKeyTurnstileEnabled: "true",
	})

	rec := doUpdateSettings(t, h, map[string]any{"risk_control_enabled": true}, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	require.Equal(t, "true", repo.values[service.SettingKeyRiskControlEnabled],
		"the field the caller actually sent must be written")

	require.Equal(t, "Example Gateway", repo.values[service.SettingKeySiteName])
	require.Equal(t, "Example Gateway Platform", repo.values[service.SettingKeySiteSubtitle])
	require.Equal(t, "smtp.example.com", repo.values[service.SettingKeySMTPHost])
	require.Equal(t, "noreply@example.com", repo.values[service.SettingKeySMTPFrom])
	require.Equal(t, "true", repo.values[service.SettingKeyTurnstileEnabled])
}

// A full payload keeps whole-document semantics: fields explicitly set to their
// zero value are still cleared.
func TestUpdateSettingsFullPayloadStillClearsSentEmptyFields(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeySiteName: "Example Gateway",
	})

	rec := doUpdateSettings(t, h, map[string]any{"site_name": ""}, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	require.Equal(t, "", repo.values[service.SettingKeySiteName],
		"an explicitly sent empty value is a deliberate clear, not an omission")
}

// smtp_from_email is the one request field whose JSON name differs from its
// setting key; the alias keeps it from being treated as always-omitted.
func TestUpdateSettingsSMTPFromAliasIsWritable(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeySMTPFrom: "old@example.com",
	})

	rec := doUpdateSettings(t, h, map[string]any{"smtp_from_email": "new@example.com"}, nil)
	require.Equal(t, http.StatusOK, rec.Code)

	require.Equal(t, "new@example.com", repo.values[service.SettingKeySMTPFrom])
}

func TestUpdateSettingsGrokDefaultBaseURLModeIsWritable(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeyGrokDefaultBaseURLMode: service.GrokDefaultBaseURLModeCLI,
	})

	rec := doUpdateSettings(t, h, map[string]any{
		"grok_default_base_url_mode": service.GrokDefaultBaseURLModeEUWest1,
	}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, service.GrokDefaultBaseURLModeEUWest1, repo.values[service.SettingKeyGrokDefaultBaseURLMode])
}

func TestUpdateSettingsRejectsTwoCaptchaProviders(t *testing.T) {
	h, _ := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeyTurnstileEnabled:   "true",
		service.SettingKeyTurnstileSiteKey:   "site-key",
		service.SettingKeyTurnstileSecretKey: "turnstile-secret",
	})

	rec := doUpdateSettings(t, h, map[string]any{
		"turnstile_enabled":                true,
		"turnstile_site_key":               "site-key",
		"turnstile_secret_key":             "turnstile-secret",
		"tencent_captcha_enabled":          true,
		"tencent_captcha_app_id":           "123456789",
		"tencent_captcha_app_secret_key":   "app-secret",
		"tencent_captcha_cloud_secret_id":  "cloud-secret-id",
		"tencent_captcha_cloud_secret_key": "cloud-secret-key",
	}, nil)

	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "cannot be enabled at the same time")
}

func TestUpdateSettingsRequiresFourTencentCaptchaCredentialsWhenEnabled(t *testing.T) {
	h, _ := newStepUpSwitchTestHandler(t, map[string]string{})

	rec := doUpdateSettings(t, h, map[string]any{
		"tencent_captcha_enabled": true,
		"tencent_captcha_app_id":  "123456789",
	}, nil)

	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "AppSecretKey")
}

func TestUpdateSettingsRetainsStoredTencentCaptchaCredentialsWhenInputsEmpty(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeyTencentCaptchaAppSecretKey:   "stored-app-secret",
		service.SettingKeyTencentCaptchaCloudSecretID:  "stored-cloud-secret-id",
		service.SettingKeyTencentCaptchaCloudSecretKey: "stored-cloud-secret-key",
	})

	rec := doUpdateSettings(t, h, map[string]any{
		"tencent_captcha_enabled":          true,
		"tencent_captcha_app_id":           "123456789",
		"tencent_captcha_app_secret_key":   "",
		"tencent_captcha_cloud_secret_id":  "",
		"tencent_captcha_cloud_secret_key": "",
	}, nil)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "stored-app-secret", repo.values[service.SettingKeyTencentCaptchaAppSecretKey])
	require.Equal(t, "stored-cloud-secret-id", repo.values[service.SettingKeyTencentCaptchaCloudSecretID])
	require.Equal(t, "stored-cloud-secret-key", repo.values[service.SettingKeyTencentCaptchaCloudSecretKey])
}

// 天御站点决定前端加载哪个 SDK 与服务端打哪个接入点，两端必须一致。
// 部分载荷把它重置回中国站，会让已配国际站的部署在下一次任意保存后整体失效。
func TestUpdateSettingsPartialPayloadKeepsTencentCaptchaRegion(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeyTencentCaptchaRegion: service.TencentCaptchaRegionINTL,
	})

	rec := doUpdateSettings(t, h, map[string]any{"risk_control_enabled": true}, nil)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, service.TencentCaptchaRegionINTL,
		repo.values[service.SettingKeyTencentCaptchaRegion])
}

func TestUpdateSettingsNormalizesUnknownTencentCaptchaRegion(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeyTencentCaptchaRegion: service.TencentCaptchaRegionINTL,
	})

	rec := doUpdateSettings(t, h, map[string]any{"tencent_captcha_region": "sgp"}, nil)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, service.TencentCaptchaRegionCN,
		repo.values[service.SettingKeyTencentCaptchaRegion],
		"未知站点必须落回中国站，不能写入无法识别的值")
}

func TestUpdateSettingsWritesTencentCaptchaRegionWhenSent(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{})

	rec := doUpdateSettings(t, h, map[string]any{"tencent_captcha_region": "intl"}, nil)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, service.TencentCaptchaRegionINTL,
		repo.values[service.SettingKeyTencentCaptchaRegion])
}

func TestUpdateSettingsValidatesTencentCaptchaAppIDWhenEnabledFlagIsOmitted(t *testing.T) {
	h, _ := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeyTencentCaptchaEnabled:        "true",
		service.SettingKeyTencentCaptchaAppID:          "123456789",
		service.SettingKeyTencentCaptchaAppSecretKey:   "stored-app-secret",
		service.SettingKeyTencentCaptchaCloudSecretID:  "stored-cloud-secret-id",
		service.SettingKeyTencentCaptchaCloudSecretKey: "stored-cloud-secret-key",
	})

	rec := doUpdateSettings(t, h, map[string]any{
		"tencent_captcha_app_id": "not-a-number",
	}, nil)

	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "positive integer")
}

// subscription_enabled is an opt-out switch: an explicit false is written as-is,
// and a later payload that omits the field keeps the stored value.
func TestUpdateSettingsSubscriptionEnabledIsWritableAndKeptWhenOmitted(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeySubscriptionEnabled: "true",
	})

	rec := doUpdateSettings(t, h, map[string]any{"subscription_enabled": false}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "false", repo.values[service.SettingKeySubscriptionEnabled])

	rec = doUpdateSettings(t, h, map[string]any{"site_name": "Example Gateway"}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "false", repo.values[service.SettingKeySubscriptionEnabled],
		"a payload without subscription_enabled must not flip the stored value back to true")
}

func TestUpdateSettingsRedeemPageEnabledIsWritableAndKeptWhenOmitted(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeySubscriptionEnabled: "true",
	})
	rec := doUpdateSettings(t, h, map[string]any{"site_name": "Example Gateway"}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "true", repo.values[service.SettingKeyRedeemPageEnabled])

	rec = doUpdateSettings(t, h, map[string]any{"redeem_page_enabled": false}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "false", repo.values[service.SettingKeyRedeemPageEnabled])
	require.Contains(t, rec.Body.String(), `"redeem_page_enabled":false`)
	require.Equal(t, "true", repo.values[service.SettingKeySubscriptionEnabled])

	rec = doUpdateSettings(t, h, map[string]any{"site_name": "Updated Gateway"}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "false", repo.values[service.SettingKeyRedeemPageEnabled])

	rec = doUpdateSettings(t, h, map[string]any{"redeem_page_enabled": true}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "true", repo.values[service.SettingKeyRedeemPageEnabled])
	require.Contains(t, rec.Body.String(), `"redeem_page_enabled":true`)
}

func TestUpdateSettingsQuickImportImageGroupExplicitStates(t *testing.T) {
	const setting = "quick_import_image_group_id"
	var auditLog bytes.Buffer
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&auditLog, nil)))
	t.Cleanup(func() { slog.SetDefault(previousLogger) })
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{setting: "-1"})
	for _, form := range []map[string]any{
		{"risk_control_enabled": true},
		{setting: nil},
	} {
		rec := doUpdateSettings(t, h, form, nil)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "-1", repo.values[setting])
		require.NotContains(t, auditLog.String(), setting)
	}
	rec := doUpdateSettings(t, h, map[string]any{setting: -2}, nil)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Equal(t, "-1", repo.values[setting])
	rec = doUpdateSettings(t, h, map[string]any{setting: 0}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "0", repo.values[setting])
	require.Contains(t, rec.Body.String(), `"quick_import_image_group_id":0`)
	require.Contains(t, auditLog.String(), setting)
}

type quickImportGroupReader map[int64]*service.Group

func (groups quickImportGroupReader) GetByID(_ context.Context, id int64) (*service.Group, error) {
	group, ok := groups[id]
	if !ok {
		return nil, service.ErrGroupNotFound
	}
	return group, nil
}

func (groups quickImportGroupReader) ListAutoConnectGroups(_ context.Context, ids []int64) (map[int64]service.GroupOption, error) {
	options := make(map[int64]service.GroupOption, len(ids))
	for _, id := range ids {
		if group := groups[id]; group != nil && group.IsActive() {
			options[id] = service.GroupOption{Platform: group.Platform, DisplayCategory: group.DisplayCategory}
		}
	}
	return options, nil
}

func TestUpdateSettingsAssistantGroupsAreIndependentAndPrivate(t *testing.T) {
	const dsh = service.SettingKeyAutoConnectDSHGroupID
	const codex = service.SettingKeyAutoConnectCodexGroupID
	const claude = service.SettingKeyAutoConnectClaudeGroupID
	const antigravity = service.SettingKeyAutoConnectAntigravityGroupID
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{claude: "5", service.SettingKeyQuickImportImageGroupID: "4"})
	h.settingService.SetDefaultSubscriptionGroupReader(quickImportGroupReader{
		4: {ID: 4, Platform: service.PlatformOpenAI, Status: service.StatusActive, AllowImageGeneration: true},
		5: {ID: 5, Platform: service.PlatformAnthropic, Status: service.StatusActive},
		7: {ID: 7, Platform: service.PlatformOpenAI, Status: service.StatusActive},
		8: {ID: 8, Platform: service.PlatformGemini, Status: service.StatusActive},
		9: {ID: 9, Platform: service.PlatformOpenAI, DisplayCategory: "domestic", Status: service.StatusActive},
	})
	rec := doUpdateSettings(t, h, map[string]any{codex: 7, claude: nil, antigravity: 8, dsh: 9}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "7", repo.values[codex])
	require.Equal(t, "5", repo.values[claude])
	require.Equal(t, "8", repo.values[antigravity])
	require.Contains(t, rec.Body.String(), `"auto_connect_codex_group_id":7`)
	require.Contains(t, rec.Body.String(), `"auto_connect_dsh_group_id":9`)
	require.Equal(t, "9", repo.values[dsh])
	rec = doUpdateSettings(t, h, map[string]any{dsh: 7}, nil)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Equal(t, "9", repo.values[dsh])
	rec = doUpdateSettings(t, h, map[string]any{codex: 5, antigravity: 0}, nil)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Equal(t, "8", repo.values[antigravity])
	require.Equal(t, "7", repo.values[codex])
	// Coding and image generation can share a group, but the settings remain independent.
	rec = doUpdateSettings(t, h, map[string]any{codex: 4, antigravity: 0}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "4", repo.values[codex])
	require.Equal(t, "4", repo.values[service.SettingKeyQuickImportImageGroupID])
	require.Equal(t, "0", repo.values[antigravity])

	require.Equal(t, "9", repo.values[dsh])
	rec = doUpdateSettings(t, h, map[string]any{dsh: 0}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "0", repo.values[dsh])

	public, err := h.settingService.GetPublicSettingsForInjection(context.Background())
	require.NoError(t, err)
	encoded, err := json.Marshal(public)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "auto_connect_")
}

func TestUpdateSettingsQuickImportImageGroupAcceptsActiveOpenAIOrComposite(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{})
	h.settingService.SetDefaultSubscriptionGroupReader(quickImportGroupReader{
		4: {ID: 4, Platform: service.PlatformOpenAI, Status: service.StatusActive},
		5: {ID: 5, Platform: service.PlatformOpenAI, Status: service.StatusDisabled},
		6: {ID: 6, Platform: service.PlatformAnthropic, Status: service.StatusActive},
		8: {ID: 8, Platform: service.PlatformComposite, Status: service.StatusActive},
		9: {ID: 9, Platform: service.PlatformComposite, Status: service.StatusDisabled},
	})
	key := service.SettingKeyQuickImportImageGroupID
	rec := doUpdateSettings(t, h, map[string]any{key: 4}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "4", repo.values[key])
	rec = doUpdateSettings(t, h, map[string]any{key: 8}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "8", repo.values[key])
	for _, id := range []int64{5, 6, 7, 9} {
		rec = doUpdateSettings(t, h, map[string]any{key: id}, nil)
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.Equal(t, "8", repo.values[key])
	}
}

func TestUpdateSettingsCanvasGPTGroupOrderRoundTrip(t *testing.T) {
	const groups = service.SettingKeyQuickImportGPTGroupIDs
	const image = service.SettingKeyQuickImportImageGroupID
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{groups: "[49,48]", image: "47"})
	h.settingService.SetDefaultSubscriptionGroupReader(quickImportGroupReader{
		48: {ID: 48, Platform: service.PlatformOpenAI, Status: service.StatusActive},
	})
	rec := doUpdateSettings(t, h, map[string]any{image: 48}, nil)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Equal(t, "47", repo.values[image])
	require.Equal(t, "[49,48]", repo.values[groups])

	for _, form := range []map[string]any{{"risk_control_enabled": true}, {groups: nil}} {
		rec := doUpdateSettings(t, h, form, nil)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "[49,48]", repo.values[groups])
	}
	for _, ids := range [][]int64{{47, 49}, {48, 48}, {-1}, {0}} {
		rec := doUpdateSettings(t, h, map[string]any{groups: ids}, nil)
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.Equal(t, "[49,48]", repo.values[groups])
	}
	for _, ids := range [][]int64{{50, 49, 48}, {}} {
		rec := doUpdateSettings(t, h, map[string]any{groups: ids}, nil)
		require.Equal(t, http.StatusOK, rec.Code)
		stored, err := h.settingService.GetPublicSettings(context.Background())
		require.NoError(t, err)
		require.Equal(t, ids, stored.QuickImportGPTGroupIDs)
		require.Equal(t, int64(47), stored.QuickImportImageGroupID)
	}
}

func TestUpdateSettingsCanvasTextModelRoundTrip(t *testing.T) {
	const name = service.SettingKeyQuickImportTextModelID
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{name: "model-a"})
	for _, form := range []map[string]any{{"risk_control_enabled": true}, {name: nil}} {
		rec := doUpdateSettings(t, h, form, nil)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "model-a", repo.values[name])
	}
	rec := doUpdateSettings(t, h, map[string]any{name: "model with spaces"}, nil)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	for _, id := range []string{"model-b", ""} {
		rec = doUpdateSettings(t, h, map[string]any{name: id}, nil)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, id, repo.values[name])
		settings, err := h.settingService.GetPublicSettings(context.Background())
		require.NoError(t, err)
		require.Equal(t, id, settings.QuickImportTextModelID)
	}
}

func TestUpdateSettingsMailSwitchesIndependent(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeyPasswordResetEnabled:            "false",
		service.SettingKeyBalanceRechargeNotifyEnabled:    "true",
		service.SettingKeySubscriptionExpiryNotifyEnabled: "true",
	})
	rec := doUpdateSettings(t, h, map[string]any{"subscription_purchase_notify_enabled": true}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "true", repo.values["subscription_purchase_notify_enabled"])
	require.Equal(t, "false", repo.values[service.SettingKeyPasswordResetEnabled])
	require.Equal(t, "true", repo.values[service.SettingKeyBalanceRechargeNotifyEnabled])
	require.Equal(t, "true", repo.values[service.SettingKeySubscriptionExpiryNotifyEnabled])
	rec = doUpdateSettings(t, h, map[string]any{"password_reset_enabled": true}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "true", repo.values[service.SettingKeyPasswordResetEnabled])
	require.Equal(t, "true", repo.values["subscription_purchase_notify_enabled"])
	rec = doUpdateSettings(t, h, map[string]any{"subscription_purchase_notify_enabled": false}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "false", repo.values["subscription_purchase_notify_enabled"])
	require.Equal(t, "true", repo.values[service.SettingKeyPasswordResetEnabled])
}

func TestUpdateSettingsPasswordResetOmissionDoesNotAuditFalseChange(t *testing.T) {
	for name, stored := range map[string]map[string]string{"missing": {}, "explicit_on": {service.SettingKeyPasswordResetEnabled: "true"}} {
		t.Run(name, func(t *testing.T) {
			var auditLog bytes.Buffer
			previousLogger := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&auditLog, nil)))
			t.Cleanup(func() { slog.SetDefault(previousLogger) })
			h, repo := newStepUpSwitchTestHandler(t, stored)
			rec := doUpdateSettings(t, h, map[string]any{"site_name": "Example Gateway"}, nil)
			require.Equal(t, http.StatusOK, rec.Code)
			if name == "missing" {
				require.NotContains(t, repo.values, service.SettingKeyPasswordResetEnabled)
			} else {
				require.Equal(t, "true", repo.values[service.SettingKeyPasswordResetEnabled])
			}
			require.NotContains(t, auditLog.String(), service.SettingKeyPasswordResetEnabled)
			rec = doUpdateSettings(t, h, map[string]any{"password_reset_enabled": false}, nil)
			require.Equal(t, http.StatusOK, rec.Code)
			require.Equal(t, "false", repo.values[service.SettingKeyPasswordResetEnabled])
			require.Contains(t, auditLog.String(), service.SettingKeyPasswordResetEnabled)
		})
	}
}

func TestPublishAndClearSiteBrandWithoutChangingExistingPrivateContact(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeyContactInfo:   "Support for signed-in users",
		service.SettingKeyPartnerPolicy: `{"enabled":false,"min_days":30,"min_recharge":45}`,
	})
	req := map[string]any{"site_brand": map[string]any{"kind": "wechat", "qr_url": "/images/qr.png", "welcome": "Demo site"}}
	rec := doUpdateSettings(t, h, req, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.JSONEq(t, `{"kind":"wechat","qr_url":"/images/qr.png","welcome":"Demo site"}`, repo.values[service.SettingKeySiteBrand])
	before := repo.values[service.SettingKeySiteBrand]
	rec = doUpdateSettings(t, h, map[string]any{"site_name": "Updated"}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, before, repo.values[service.SettingKeySiteBrand])
	require.JSONEq(t, `{"enabled":false,"min_days":30,"min_recharge":45}`, repo.values[service.SettingKeyPartnerPolicy])
	rec = doUpdateSettings(t, h, map[string]any{"site_brand": map[string]any{"kind": "wechat", "link": "javascript:alert(1)"}}, nil)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Equal(t, before, repo.values[service.SettingKeySiteBrand])
	rec = doUpdateSettings(t, h, map[string]any{"site_brand": map[string]any{}}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "null", repo.values[service.SettingKeySiteBrand])
	require.Equal(t, "Support for signed-in users", repo.values[service.SettingKeyContactInfo])
}

func TestPartnerPolicySavedIndependently(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{})
	rec := doUpdateSettings(t, h, map[string]any{"partner_policy": map[string]any{"enabled": true, "min_days": 7, "min_recharge": 30}}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.JSONEq(t, `{"enabled":true,"min_days":7,"min_recharge":30,"collection_enabled":false,"collection_rate":1.6}`, repo.values[service.SettingKeyPartnerPolicy])
	rec = doUpdateSettings(t, h, map[string]any{"partner_policy": map[string]any{"enabled": true, "min_days": 7, "min_recharge": 30, "collection_enabled": true, "collection_rate": 0}}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	rec = doUpdateSettings(t, h, map[string]any{"partner_policy": map[string]any{"enabled": true, "min_days": 8, "min_recharge": 30}}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.JSONEq(t, `{"enabled":true,"min_days":8,"min_recharge":30,"collection_enabled":true,"collection_rate":0}`, repo.values[service.SettingKeyPartnerPolicy])

	rec = doUpdateSettings(t, h, map[string]any{"partner_policy": map[string]any{"enabled": true, "min_days": -2}}, nil)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.JSONEq(t, `{"enabled":true,"min_days":8,"min_recharge":30,"collection_enabled":true,"collection_rate":0}`, repo.values[service.SettingKeyPartnerPolicy])
}

func TestUpdateRedeemShopsPartialAndInvalid(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{})
	shops := service.RedeemShops{
		Active: 2,
		First:  service.RedeemShop{URL: "https://first.example.org/shop/A", FeeRate: 1.8},
		Second: service.RedeemShop{URL: "https://second.example.org/shop/B", FeeRate: 3},
	}
	rec := doUpdateSettings(t, h, map[string]any{"redeem_shops": shops}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var saved service.RedeemShops
	require.NoError(t, json.Unmarshal([]byte(repo.values[service.SettingKeyRedeemShops]), &saved))
	require.Equal(t, shops, saved)
	rec = doUpdateSettings(t, h, map[string]any{"redeem_page_enabled": false}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), shops.Second.URL)
	for _, bad := range []service.RedeemShop{
		{URL: "javascript:alert(1)"},
		{URL: "https://first.example.org", FeeRate: -1},
		{},
	} {
		shops.Second = bad
		rec = doUpdateSettings(t, h, map[string]any{"redeem_shops": shops}, nil)
		require.Equal(t, http.StatusBadRequest, rec.Code)
	}
	var actual service.RedeemShops
	require.NoError(t, json.Unmarshal([]byte(repo.values[service.SettingKeyRedeemShops]), &actual))
	require.Equal(t, saved, actual)
}
