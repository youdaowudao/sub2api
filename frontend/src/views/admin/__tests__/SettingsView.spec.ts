import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h } from "vue";
import { enableAutoUnmount, flushPromises, mount } from "@vue/test-utils";

import enCommon from "@/i18n/locales/en/common";
import enSettings from "@/i18n/locales/en/admin/settings";
import zhCommon from "@/i18n/locales/zh/common";
import zhSettings from "@/i18n/locales/zh/admin/settings";
import TotpStepUpDialog from "@/components/auth/TotpStepUpDialog.vue";
import SettingsView from "../SettingsView.vue";

enableAutoUnmount(afterEach);

const {
  getSettings,
  updateRequestBodyFix,
  updateWSIngressSettings,
  updateSettings,
  getWebSearchEmulationConfig,
  updateWebSearchEmulationConfig,
  getAdminApiKey,
  getOverloadCooldownSettings,
  getRateLimit429CooldownSettings,
  updateRateLimit429CooldownSettings,
  getPanelRateLimitSettings,
  updatePanelRateLimitSettings,
  getStreamTimeoutSettings,
  getRectifierSettings,
  getBetaPolicySettings,
  getUpstreamBillingProbeSettings,
  updateUpstreamBillingProbeSettings,
  getOllamaCloudUsageSettings,
  updateOllamaCloudUsageSettings,
  getGroups,
  listProxies,
  getProviders,
  updateProvider,
  createProvider,
  deleteProvider,
  fetchPublicSettings,
  setCacheHitRateDefaultRangeLocal,
  adminSettingsFetch,
  showError,
  showSuccess,
} = vi.hoisted(() => ({
  getSettings: vi.fn(),
  updateRequestBodyFix: vi.fn(),
  updateWSIngressSettings: vi.fn(),
  updateSettings: vi.fn(),
  getWebSearchEmulationConfig: vi.fn(),
  updateWebSearchEmulationConfig: vi.fn(),
  getAdminApiKey: vi.fn(),
  getOverloadCooldownSettings: vi.fn(),
  getRateLimit429CooldownSettings: vi.fn(),
  updateRateLimit429CooldownSettings: vi.fn(),
  getPanelRateLimitSettings: vi.fn().mockResolvedValue({
    enabled: true,
    user_rpm: 240,
    heavy_rpm: 60,
    exempt_admin: true,
    public_ip_rpm: 300,
  }),
  updatePanelRateLimitSettings: vi.fn().mockImplementation(async (payload) => payload),
  getStreamTimeoutSettings: vi.fn(),
  getRectifierSettings: vi.fn(),
  getBetaPolicySettings: vi.fn(),
  getUpstreamBillingProbeSettings: vi.fn().mockResolvedValue({
    enabled: true,
    interval_minutes: 30,
  }),
  updateUpstreamBillingProbeSettings: vi.fn().mockImplementation(async (payload) => payload),
  getOllamaCloudUsageSettings: vi.fn().mockResolvedValue({
    enabled: false,
    interval_minutes: 60,
    debounce_minutes: 1,
  }),
  updateOllamaCloudUsageSettings: vi.fn().mockImplementation(async (payload) => payload),
  getGroups: vi.fn(),
  listProxies: vi.fn(),
  getProviders: vi.fn(),
  updateProvider: vi.fn(),
  createProvider: vi.fn(),
  deleteProvider: vi.fn(),
  fetchPublicSettings: vi.fn(),
  setCacheHitRateDefaultRangeLocal: vi.fn(),
  adminSettingsFetch: vi.fn(),
  showError: vi.fn(),
  showSuccess: vi.fn(),
}));

const ipBlacklist = vi.hoisted(() => ({ get: vi.fn().mockResolvedValue({ ips: [] }), save: vi.fn().mockResolvedValue({ ips: ["192.0.2.1"] }) }));

const globalIPBlacklist = vi.hoisted(() => ({
  get: vi.fn().mockResolvedValue({ ips: [], client_ip: "203.0.113.1" }),
  save: vi.fn().mockResolvedValue({ ips: ["192.0.2.0/24"] }),
}));

const localeRef = vi.hoisted(() => ({ value: "zh-CN" }));

vi.mock("@/api", () => ({
  adminAPI: {
    settings: {
      updateRequestBodyFix,
      updateWSIngressSettings,
      getSettings,
      updateSettings,
      getWebSearchEmulationConfig,
      updateWebSearchEmulationConfig,
      getAdminApiKey,
      getOverloadCooldownSettings,
      getRateLimit429CooldownSettings,
      updateRateLimit429CooldownSettings,
      getPanelRateLimitSettings,
      updatePanelRateLimitSettings,
      getStreamTimeoutSettings,
      getRectifierSettings,
      getBetaPolicySettings,
      getGlobalAccessIPBlacklist: globalIPBlacklist.get,
      updateGlobalAccessIPBlacklist: globalIPBlacklist.save,
      getRegistrationIPBlacklist: ipBlacklist.get,
      updateRegistrationIPBlacklist: ipBlacklist.save,
      getRegistrationEmailBlacklist: vi.fn().mockResolvedValue({ emails: [], max: 20000 }),
    },
    accounts: {
      getUpstreamBillingProbeSettings,
      updateUpstreamBillingProbeSettings,
      getOllamaCloudUsageSettings,
      updateOllamaCloudUsageSettings,
    },
    groups: {
      getAllOptions: getGroups,
    },
    proxies: {
      list: listProxies,
    },
    payment: {
      getProviders,
      updateProvider,
      createProvider,
      deleteProvider,
    },
  },
}));

vi.mock("@/stores", () => ({
  useAppStore: () => ({
    showError,
    showSuccess,
    showWarning: vi.fn(),
    showInfo: vi.fn(),
    fetchPublicSettings,
  }),
}));

vi.mock("@/stores/adminSettings", () => ({
  useAdminSettingsStore: () => ({
    fetch: adminSettingsFetch,
    setCacheHitRateDefaultRangeLocal,
  }),
}));

vi.mock("@/composables/useClipboard", () => ({
  useClipboard: () => ({
    copyToClipboard: vi.fn(),
  }),
}));

vi.mock("@/utils/apiError", () => ({
  extractApiErrorMessage: () => "error",
}));

vi.mock("vue-i18n", async () => {
  const actual = await vi.importActual<typeof import("vue-i18n")>("vue-i18n");
  const translations: Record<string, string> = {
    "admin.settings.wechatConnect.title": "微信登录",
    "admin.settings.wechatConnect.description": "用于微信开放平台或公众号/小程序的第三方登录配置。",
    "admin.settings.wechatConnect.enabledLabel": "启用微信登录",
    "admin.settings.wechatConnect.enabledHint": "开启后可使用微信第三方登录回调与授权配置。",
    "admin.settings.wechatConnect.appIdLabel": "AppID",
    "admin.settings.wechatConnect.appIdPlaceholder": "微信开放平台 AppID",
    "admin.settings.wechatConnect.appSecretLabel": "AppSecret",
    "admin.settings.wechatConnect.appSecretConfiguredPlaceholder": "密钥已配置，留空以保留当前值。",
    "admin.settings.wechatConnect.appSecretPlaceholder": "微信开放平台 AppSecret",
    "admin.settings.wechatConnect.appSecretConfiguredHint": "密钥已配置，留空以保留当前值。",
    "admin.settings.wechatConnect.appSecretHint": "填写后会覆盖当前微信密钥。",
    "admin.settings.wechatConnect.modeLabel": "模式",
    "admin.settings.wechatConnect.openModeLabel": "非微信环境使用开放平台",
    "admin.settings.wechatConnect.openModeHint": "浏览器不在微信内时，自动走开放平台扫码授权。",
    "admin.settings.wechatConnect.mpModeLabel": "微信环境使用公众号",
    "admin.settings.wechatConnect.mpModeHint": "浏览器在微信内时，自动走公众号授权。",
    "admin.settings.wechatConnect.redirectUrlLabel": "回调地址",
    "admin.settings.wechatConnect.redirectUrlPlaceholder": "https://your-site.com/api/v1/auth/oauth/wechat/callback",
    "admin.settings.wechatConnect.generateAndCopy": "使用当前站点生成并复制",
    "admin.settings.wechatConnect.redirectUrlSetAndCopied": "已使用当前站点生成回调地址并复制到剪贴板",
    "admin.settings.wechatConnect.frontendRedirectUrlLabel": "前端回调地址",
    "admin.settings.wechatConnect.frontendRedirectUrlPlaceholder": "/auth/wechat/callback",
    "admin.settings.wechatConnect.frontendRedirectUrlHint": "通常用于前端路由回调地址，需与后端配置保持一致。",
    "admin.settings.authSourceDefaults.title": "认证来源默认值",
    "admin.settings.authSourceDefaults.description": "按注册来源配置新用户默认余额、并发、订阅与授权策略。",
    "admin.settings.authSourceDefaults.requireEmailLabel": "第三方注册强制补充邮箱",
    "admin.settings.authSourceDefaults.requireEmailHint": "启用后，Linux DO、OIDC、微信注册缺少邮箱时必须先补充邮箱地址。",
    "admin.settings.authSourceDefaults.enabledHint": "以下默认值会在该来源注册新用户时发放；首次绑定时授权仅作用于已有账号绑定该来源。",
    "admin.settings.authSourceDefaults.sources.email.title": "邮箱注册",
    "admin.settings.authSourceDefaults.sources.email.description": "适用于邮箱密码注册的新用户默认配额。",
    "admin.settings.authSourceDefaults.sources.linuxdo.title": "Linux DO 登录",
    "admin.settings.authSourceDefaults.sources.linuxdo.description": "适用于 Linux DO 第三方注册的新用户默认配额。",
    "admin.settings.authSourceDefaults.sources.oidc.title": "OIDC 登录",
    "admin.settings.authSourceDefaults.sources.oidc.description": "适用于 OIDC 第三方注册的新用户默认配额。",
    "admin.settings.authSourceDefaults.sources.wechat.title": "微信登录",
    "admin.settings.authSourceDefaults.sources.wechat.description": "适用于微信第三方注册的新用户默认配额。",
    "admin.settings.authSourceDefaults.grantOnFirstBindLabel": "首次绑定时授权",
    "admin.settings.authSourceDefaults.grantOnFirstBindHint": "已有账号首次绑定该来源时发放默认权益。",
    "admin.settings.authSourceDefaults.defaultSubscriptionsLabel": "默认订阅",
    "admin.settings.authSourceDefaults.defaultSubscriptionsHint": "仅对当前认证来源生效，未配置时不追加来源专属订阅。",
    "admin.settings.authSourceDefaults.noSourceSubscriptions": "当前来源未配置专属默认订阅。",
    "admin.settings.paymentVisibleMethods.methodLabel": "{title} 可见方式",
    "admin.settings.paymentVisibleMethods.methodHint": "控制前台结算页是否展示该方式，以及展示时使用的来源键。",
    "admin.settings.paymentVisibleMethods.sourceLabel": "支付来源",
    "admin.settings.paymentVisibleMethods.sourceHint": "启用后必须明确选择一个来源；未配置状态不会对外展示该支付方式。",
    "admin.settings.paymentVisibleMethods.sourceRequiredError": "{title} 已启用，请先选择支付来源。",
    "admin.settings.payment.configGuide": "查看支付配置说明",
    "admin.settings.payment.findProvider": "查看支持的支付方式",
    "admin.settings.openaiExperimentalScheduler.title": "OpenAI 实验调度策略",
    "admin.settings.openaiExperimentalScheduler.description": "默认关闭。开启后仅影响本网关在 OpenAI 账号间的实验性调度选择逻辑，不代表上游 OpenAI 官方能力。",
    "admin.settings.openaiExperimentalScheduler.lowRatePriorityTitle": "低倍率优先",
    "admin.settings.openaiExperimentalScheduler.lowRatePriorityDescription": "开启后优先选择计费倍率较低的账号；倍率相同时，再比较账号优先级和当前负载等。启用实验调度策略后，此开关不生效。",
    "admin.settings.openaiExperimentalScheduler.oauthRateTitle": "OAuth 调度参考倍率",
    "admin.settings.openaiExperimentalScheduler.oauthRatePriorityDescription": "OAuth 账号按此参考倍率参与低倍率优先排序；留空时使用各自的账号倍率。API Key 账号优先使用有效探测倍率，无有效探测时使用账号倍率。",
    "admin.settings.openaiExperimentalScheduler.oauthRateWeightedDescription": "计算“计费倍率”得分时，OAuth 账号使用此参考倍率；留空时使用各自的账号倍率。API Key 账号优先使用有效探测倍率，无有效探测时使用账号倍率。",
    "admin.settings.openaiExperimentalScheduler.oauthRateInvalid": "OAuth 调度参考倍率必须是非负数字，或留空以使用账号倍率。",
    "admin.settings.openaiExperimentalScheduler.stickyWeightedTitle": "粘性加权",
    "admin.settings.openaiExperimentalScheduler.stickyWeightedDescription": "开启后 previous_response_id 和 session_hash 粘性进入高级调度打分；关闭时仍按旧逻辑硬命中粘性账号。",
    "admin.settings.openaiExperimentalScheduler.subscriptionPriorityTitle": "订阅优先",
    "admin.settings.openaiExperimentalScheduler.subscriptionPriorityDescription": "开启后先在 ChatGPT 订阅账号池中按权值选取；订阅池拿不到席位时再回退到非订阅账号池。",
    "admin.settings.openaiExperimentalScheduler.weightsTitle": "调度权值覆盖",
    "admin.settings.openaiExperimentalScheduler.weightsDescription": "留空时使用配置/环境变量值；配置未设置时使用内置默认值。页面非空设置优先。",
    "admin.settings.openaiExperimentalScheduler.defaultPlaceholder": "配置/默认：{value}",
    "admin.settings.openaiExperimentalScheduler.topKLabel": "TopK",
    "admin.settings.openaiExperimentalScheduler.priorityWeight": "优先级",
    "admin.settings.openaiExperimentalScheduler.loadWeight": "负载",
    "admin.settings.openaiExperimentalScheduler.queueWeight": "排队",
    "admin.settings.openaiExperimentalScheduler.errorRateWeight": "错误率",
    "admin.settings.openaiExperimentalScheduler.ttftWeight": "首包延迟",
    "admin.settings.openaiExperimentalScheduler.resetWeight": "重置窗口",
    "admin.settings.openaiExperimentalScheduler.quotaHeadroomWeight": "额度余量",
    "admin.settings.openaiExperimentalScheduler.upstreamCostWeight": "计费倍率",
    "admin.settings.openaiExperimentalScheduler.previousResponseWeight": "previous_response 粘性",
    "admin.settings.openaiExperimentalScheduler.sessionStickyWeight": "session_hash 粘性",
    "admin.settings.upstreamBillingProbe.title": "上游倍率自动探测",
    "admin.settings.upstreamBillingProbe.description": "定期获取上游 Sub2API 声明的计费倍率和已登记 New API 固定分组的公开倍率。New API 仅供查看；Sub2API 只有另行开启同步时才更新账号倍率。",
    "admin.settings.upstreamBillingProbe.schedule": "探测时间",
    "admin.settings.upstreamBillingProbe.twiceDaily": "每天 06:00、18:00（按主站时区）",
    "admin.settings.upstreamBillingProbe.customInterval": "自定义间隔",
    "admin.settings.upstreamBillingProbe.enabled": "启用全局自动探测",
    "admin.settings.upstreamBillingProbe.enabledHint": "开启后，仅对账号自身已启用自动检测的账号执行定时探测。",
    "admin.settings.upstreamBillingProbe.intervalMinutes": "探测周期（分钟）",
    "admin.settings.upstreamBillingProbe.intervalHint": "范围 5–1440 分钟。",
    "admin.settings.upstreamBillingProbe.saved": "上游倍率自动探测设置已保存",
    "admin.settings.upstreamBillingProbe.saveFailed": "保存上游倍率自动探测设置失败",
    "admin.settings.openaiFastPolicy.summaryTargetModels": "目标模型",
    "admin.settings.openaiFastPolicy.summaryAllModels": "全部模型",
    "admin.settings.openaiFastPolicy.summaryOtherModels": "其他模型",
    "admin.settings.openaiFastPolicy.summaryAction.filter": "过滤",
    "admin.settings.openaiFastPolicy.summaryAction.pass": "透传",
    "admin.settings.security.passkeyDeploymentHint":
      "请由服务器运维在部署配置中将 webauthn.enabled 设为 true，填写 webauthn.rp_id（仅域名）与 webauthn.rp_origins（完整 HTTPS 来源），然后重启服务。",
    "admin.settings.site.uploadImage": "上传图片",
    "admin.settings.site.remove": "移除",
    "admin.settings.platformQuota.platform": "平台",
    "admin.settings.platformQuota.daily": "日限额 (USD)",
    "admin.settings.platformQuota.weekly": "周限额 (USD)",
    "admin.settings.platformQuota.monthly": "月限额 (USD, 30天滚动)",
    "admin.settings.platformQuota.placeholder": "不限",
    "admin.settings.defaults.defaultPlatformQuotas": "默认平台限额（注册时分配）",
    "admin.settings.defaults.defaultPlatformQuotasHint": "新用户注册时自动写入平台限额记录；已有用户不受影响。留空 = 该平台该窗口不限制。",
    "admin.settings.defaults.platformQuotaNotice": "月限额为 30 天滚动窗口，非自然月",
    "admin.settings.authSourceDefaults.platformQuotasOverride": "平台限额覆盖",
    "admin.settings.authSourceDefaults.platformQuotasOverrideHint": "留空的字段继承「系统默认平台限额」；填 0 表示禁止该窗口使用。",
  };
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, string>) =>
        (translations[key] ?? key).replace(/\{(\w+)\}/g, (_, token) => params?.[token] ?? `{${token}}`),
      locale: localeRef,
    }),
  };
});

const AppLayoutStub = { template: "<div><slot /></div>" };
const ToggleStub = defineComponent({
  props: {
    modelValue: {
      type: Boolean,
      default: false,
    },
  },
  emits: ["update:modelValue"],
  inheritAttrs: false,
  setup(props, { attrs, emit }) {
    return () =>
      h("input", {
        ...attrs,
        class: "toggle-stub",
        type: "checkbox",
        checked: props.modelValue,
        onChange: (event: Event) => {
          emit("update:modelValue", (event.target as HTMLInputElement).checked);
        },
      });
  },
});

const SelectStub = defineComponent({
  props: {
    modelValue: {
      type: [String, Number, Boolean, null],
      default: "",
    },
    options: {
      type: Array,
      default: () => [],
    },
    placeholder: {
      type: String,
      default: "",
    },
  },
  emits: ["update:modelValue", "change"],
  setup(props, { emit }) {
    const onChange = (event: Event) => {
      const target = event.target as HTMLSelectElement;
      emit("update:modelValue", target.value);
      const option =
        (props.options as Array<Record<string, unknown>>).find(
          (item) => String(item.value ?? "") === target.value,
        ) ?? null;
      emit("change", target.value, option);
    };

    return () =>
      h(
        "select",
        {
          class: "select-stub",
          value: props.modelValue ?? "",
          "data-placeholder": props.placeholder,
          onChange,
        },
        (props.options as Array<Record<string, unknown>>).map((option) =>
          h(
            "option",
            {
              key: `${String(option.value ?? "")}:${String(option.label ?? "")}`,
              value: option.value as string,
            },
            String(option.label ?? ""),
          ),
        ),
      );
  },
});

const ImageUploadStub = defineComponent({
  props: {
    modelValue: {
      type: String,
      default: "",
    },
    uploadLabel: {
      type: String,
      default: "",
    },
    removeLabel: {
      type: String,
      default: "",
    },
    placeholder: {
      type: String,
      default: "",
    },
  },
  setup(props) {
    return () =>
      h("div", {
        class: "image-upload-stub",
        "data-model-value": props.modelValue,
        "data-upload-label": props.uploadLabel,
        "data-remove-label": props.removeLabel,
        "data-placeholder": props.placeholder,
      });
  },
});

const { saveCheckinConfig, reloadCheckinConfig }=vi.hoisted(()=>({saveCheckinConfig:vi.fn(),reloadCheckinConfig:vi.fn()}));
vi.mock('@/api/admin/checkin',()=>({adminCheckinAPI:{saveWithRevision:saveCheckinConfig,config:reloadCheckinConfig}}));

const baseSettingsResponse = {
  registration_enabled: true,
  email_verify_enabled: false,
  registration_email_suffix_whitelist: [],
  promo_code_enabled: true,
  invitation_code_enabled: false,
  password_reset_enabled: false,
  totp_enabled: false,
  totp_encryption_key_configured: false,
  passkey_enabled: true,
  passkey_configured: true,
  passkey_rp_id: "sub3.nebula-spaces.com",
  passkey_rp_origins: ["https://sub3.nebula-spaces.com"],
  default_balance: 0,
  default_concurrency: 1,
  default_subscriptions: [],
  site_name: "Sub2API",
  site_logo: "",
  site_subtitle: "",
  api_base_url: "",
  contact_info: "",
  doc_url: "",
  home_content: "",
  compact_home_enabled: false,
  hide_ccs_import_button: false,
  table_default_page_size: 20,
  table_page_size_options: [10, 20, 50, 100],
  backend_mode_enabled: false,
  custom_menu_items: [],
  custom_endpoints: [],
  frontend_url: "",
  frontend_url_allowlist: [],
  smtp_host: "",
  smtp_port: 587,
  smtp_username: "",
  smtp_password_configured: false,
  smtp_from_email: "",
  smtp_from_name: "",
  smtp_use_tls: true,
  turnstile_enabled: false,
  turnstile_site_key: "",
  turnstile_secret_key_configured: false,
  tencent_captcha_enabled: false,
  tencent_captcha_app_id: "",
  tencent_captcha_app_secret_key_configured: false,
  tencent_captcha_cloud_secret_id_configured: false,
  tencent_captcha_cloud_secret_key_configured: false,
  api_key_acl_trust_forwarded_ip: true,
  forwarded_client_ip_headers: [],
  linuxdo_connect_enabled: false,
  linuxdo_connect_client_id: "",
  linuxdo_connect_client_secret_configured: false,
  linuxdo_connect_redirect_url: "",
  wechat_connect_enabled: true,
  wechat_connect_app_id: "wx-app-id-123",
  wechat_connect_app_secret_configured: true,
  wechat_connect_open_enabled: false,
  wechat_connect_mp_enabled: true,
  wechat_connect_mode: "mp",
  wechat_connect_scopes: "",
  wechat_connect_redirect_url:
    "https://admin.example.com/api/v1/auth/oauth/wechat/callback",
  wechat_connect_frontend_redirect_url: "/auth/wechat/callback",
  oidc_connect_enabled: false,
  oidc_connect_provider_name: "OIDC",
  oidc_connect_client_id: "",
  oidc_connect_client_secret_configured: false,
  oidc_connect_issuer_url: "",
  oidc_connect_discovery_url: "",
  oidc_connect_authorize_url: "",
  oidc_connect_token_url: "",
  oidc_connect_userinfo_url: "",
  oidc_connect_jwks_url: "",
  oidc_connect_scopes: "openid email profile",
  oidc_connect_redirect_url: "",
  oidc_connect_frontend_redirect_url: "/auth/oidc/callback",
  oidc_connect_token_auth_method: "client_secret_post",
  oidc_connect_use_pkce: true,
  oidc_connect_validate_id_token: true,
  oidc_connect_allowed_signing_algs: "RS256,ES256,PS256",
  oidc_connect_clock_skew_seconds: 120,
  oidc_connect_require_email_verified: false,
  oidc_connect_userinfo_email_path: "",
  oidc_connect_userinfo_id_path: "",
  oidc_connect_userinfo_username_path: "",
  enable_model_fallback: false,
  fallback_model_anthropic: "",
  fallback_model_openai: "",
  fallback_model_gemini: "",
  fallback_model_antigravity: "",
  grok_default_text_model: "grok-4.5",
  grok_cross_client_model_map_enabled: false,
  enable_identity_patch: false,
  identity_patch_prompt: "",
  ops_monitoring_enabled: false,
  ops_realtime_monitoring_enabled: false,
  ops_query_mode_default: "auto",
  ops_metrics_interval_seconds: 60,
  min_claude_code_version: "",
  max_claude_code_version: "",
  allow_ungrouped_key_scheduling: false,
  openai_ttft_mode: "semantic",
  openai_ws_new_account_default_mode: "off",
  openai_native_tpm_stream_recovery_enabled: true,
  openai_responses_history_failover_enabled: false,
  enable_fingerprint_unification: true,
  enable_metadata_passthrough: false,
  enable_cch_signing: false,
  enable_claude_oauth_system_prompt_injection: true,
  claude_oauth_system_prompt: "",
  claude_oauth_system_prompt_blocks: "",
  enable_anthropic_cache_ttl_1h_injection: false,
  rewrite_message_cache_control: false,
  upstream_balance_auto_pause_enabled: true,
  upstream_charged_failure: {
    enabled: true,
    rate_limit_first_wait_seconds: 15,
    rate_limit_next_wait_seconds: 30,
    rate_limit_no_alternative_wait_seconds: 45,
    rate_limit_switch_after: 3,
    rate_limit_avoid_minutes: 10,
    unclear_switch_after: 2,
    avoid_minutes: 60,
  },
  enable_client_dateline_normalization: true,
  antigravity_user_agent_version: "",
  openai_codex_user_agent: "",
  payment_enabled: true,
  payment_min_amount: 1,
  payment_max_amount: 10000,
  payment_daily_limit: 50000,
  payment_order_timeout_minutes: 30,
  payment_max_pending_orders: 3,
  payment_enabled_types: [],
  payment_balance_disabled: false,
  payment_balance_recharge_multiplier: 1,
  payment_subscription_usd_to_cny_rate: 0,
  payment_recharge_fee_rate: 0,
  payment_recharge_bonus_tiers: [],
  payment_recharge_bonus_mode: "bonus",
  payment_recharge_bonus_notice: "",
  payment_load_balance_strategy: "round-robin",
  payment_product_name_prefix: "",
  payment_product_name_suffix: "",
  payment_help_image_url: "",
  payment_help_text: "",
  payment_cancel_rate_limit_enabled: false,
  payment_cancel_rate_limit_max: 10,
  payment_cancel_rate_limit_window: 1,
  payment_cancel_rate_limit_unit: "day",
  payment_cancel_rate_limit_window_mode: "rolling",
  payment_visible_method_alipay_source: "alipay_direct",
  payment_visible_method_wxpay_source: "invalid-source",
  payment_visible_method_alipay_enabled: true,
  payment_visible_method_wxpay_enabled: true,
  openai_low_upstream_rate_priority_enabled: false,
  openai_oauth_scheduling_rate_multiplier: 1,
  openai_advanced_scheduler_enabled: false,
  openai_advanced_scheduler_sticky_weighted_enabled: false,
  openai_advanced_scheduler_subscription_priority_enabled: false,
  openai_advanced_scheduler_lb_top_k: "",
  openai_advanced_scheduler_weight_priority: "",
  openai_advanced_scheduler_weight_load: "",
  openai_advanced_scheduler_weight_queue: "",
  openai_advanced_scheduler_weight_error_rate: "",
  openai_advanced_scheduler_weight_ttft: "",
  openai_advanced_scheduler_weight_reset: "",
  openai_advanced_scheduler_weight_quota_headroom: "",
  openai_advanced_scheduler_weight_upstream_cost: "",
  openai_advanced_scheduler_weight_previous_response: "",
  openai_advanced_scheduler_weight_session_sticky: "",
  openai_advanced_scheduler_effective_lb_top_k: "7",
  openai_advanced_scheduler_effective_weight_priority: "1",
  openai_advanced_scheduler_effective_weight_load: "1",
  openai_advanced_scheduler_effective_weight_queue: "0.7",
  openai_advanced_scheduler_effective_weight_error_rate: "0.8",
  openai_advanced_scheduler_effective_weight_ttft: "0.5",
  openai_advanced_scheduler_effective_weight_reset: "0",
  openai_advanced_scheduler_effective_weight_quota_headroom: "0",
  openai_advanced_scheduler_effective_weight_upstream_cost: "0",
  openai_advanced_scheduler_effective_weight_previous_response: "5",
  openai_advanced_scheduler_effective_weight_session_sticky: "3",
  balance_low_notify_enabled: false,
  balance_low_notify_threshold: 0,
  balance_low_notify_recharge_url: "",
  balance_recharge_notify_enabled: true,
  subscription_purchase_notify_enabled: false,
  subscription_expiry_notify_enabled: true,
  account_quota_notify_enabled: false,
  account_quota_notify_emails: [],
  // 平台限额嵌套字段（新后端契约）
  default_platform_quotas: {
    anthropic:   { daily: null, weekly: null, monthly: null },
    openai:      { daily: null, weekly: 12.5, monthly: null },
    gemini:      { daily: null, weekly: null, monthly: 200 },
    antigravity: { daily: null, weekly: null, monthly: null },
  },
};

function mountView() {
  return mount(SettingsView, {
    global: {
      stubs: {
        AppLayout: AppLayoutStub,
        Select: SelectStub,
        Toggle: ToggleStub,
        Icon: true,
        ConfirmDialog: true,
        PaymentProviderList: true,
        PaymentProviderDialog: true,
        GroupBadge: true,
        GroupOptionItem: true,
        ProxySelector: true,
        ImageUpload: ImageUploadStub,
        BackupSettings: true,
        ForkEmailSignupFilterSettings: true,
        UserAccountBlockSettings: true,
        AdminAccessKeysSettings: true,
        EmailTemplateEditor: true,
      },
    },
  });
}

async function openPaymentTab(wrapper: ReturnType<typeof mountView>) {
  const paymentTabButton = wrapper
    .findAll("button")
    .find((node) => node.text().includes("admin.settings.tabs.payment"));

  expect(paymentTabButton).toBeDefined();
  await paymentTabButton?.trigger("click");
  await flushPromises();
}

async function openSecurityTab(wrapper: ReturnType<typeof mountView>) {
  const securityTabButton = wrapper
    .findAll("button")
    .find((node) => node.text().includes("admin.settings.tabs.security"));

  expect(securityTabButton).toBeDefined();
  await securityTabButton?.trigger("click");
  await flushPromises();
}

async function openGatewayTab(wrapper: ReturnType<typeof mountView>) {
  const gatewayTabButton = wrapper
    .findAll("button")
    .find((node) => node.text().includes("admin.settings.tabs.gateway"));

  expect(gatewayTabButton).toBeDefined();
  await gatewayTabButton?.trigger("click");
  await flushPromises();
}

async function openUsersTab(wrapper: ReturnType<typeof mountView>) {
  const usersTabButton = wrapper
    .findAll("button")
    .find((node) => node.text().includes("admin.settings.tabs.users"));

  expect(usersTabButton).toBeDefined();
  await usersTabButton?.trigger("click");
  await flushPromises();
}

function shopFields(wrapper: ReturnType<typeof mountView>) {
  const fields = wrapper.get('[aria-labelledby="settings-tab-partner"]').findAll("input");
  return {
    radios: fields.filter(node => node.attributes("name") === "redeem-shop"),
    addresses: fields.filter(node => node.attributes("type") === "url"),
    rates: fields.filter(node => node.attributes("type") === "number"),
  };
}

function toggleByLabel(wrapper: ReturnType<typeof mountView>, labelKey: string) {
  const label = wrapper.findAll("label").find((node) => node.text() === labelKey);
  expect(label).toBeDefined();
  const row = label!.element.parentElement!.parentElement!;
  const toggle = wrapper
    .findAll("input.toggle-stub")
    .find((node) => node.element.parentElement === row);
  expect(toggle).toBeDefined();
  return toggle!;
}

describe("admin SettingsView email domain quota copy", () => {
  it("documents the email domain quota and empty-whitelist behavior in both locales", () => {
    expect(zhCommon.auth.emailDomainRegistrationLimit).toContain("主流邮箱");
    expect(zhCommon.auth.emailDomainRegistrationLimit).toContain("联系客服");
    expect(enCommon.auth.emailDomainRegistrationLimit).toContain("mainstream email");
    expect(enCommon.auth.emailDomainRegistrationLimit).toContain("contact support");

    // 白名单 hint 描述严格默认语义；额度语义移入独立开关的 hint。
    const zhWhitelistHint = zhSettings.settings.registration.emailSuffixWhitelistHint;
    const enWhitelistHint = enSettings.settings.registration.emailSuffixWhitelistHint;
    expect(zhWhitelistHint).toContain("留空则不限制");
    expect(enWhitelistHint).toContain("leave empty for no restriction");

    const zhQuotaHint = zhSettings.settings.registration.emailDomainQuotaHint;
    const enQuotaHint = enSettings.settings.registration.emailDomainQuotaHint;
    expect(zhQuotaHint).toContain("其他可注册主域名各限注册一个账户");
    expect(zhQuotaHint).toContain("关闭时非白名单域名直接拒绝");
    expect(enQuotaHint).toContain("one account");
    expect(enQuotaHint).toContain("When disabled");
  });
});

describe("admin SettingsView payment visible method controls", () => {
  beforeEach(() => {
    getSettings.mockReset();
    updateRequestBodyFix.mockReset();
    updateWSIngressSettings.mockReset();
    updateSettings.mockReset();
    getWebSearchEmulationConfig.mockReset();
    updateWebSearchEmulationConfig.mockReset();
    getAdminApiKey.mockReset();
    getOverloadCooldownSettings.mockReset();
    getRateLimit429CooldownSettings.mockReset();
    updateRateLimit429CooldownSettings.mockReset();
    getStreamTimeoutSettings.mockReset();
    getRectifierSettings.mockReset();
    getBetaPolicySettings.mockReset();
    getUpstreamBillingProbeSettings.mockReset();
    updateUpstreamBillingProbeSettings.mockReset();
    getOllamaCloudUsageSettings.mockReset();
    updateOllamaCloudUsageSettings.mockReset();
    getGroups.mockReset();
    listProxies.mockReset();
    getProviders.mockReset();
    updateProvider.mockReset();
    createProvider.mockReset();
    deleteProvider.mockReset();
    fetchPublicSettings.mockReset();
    adminSettingsFetch.mockReset();
    showError.mockReset();
    showSuccess.mockReset();
    localeRef.value = "zh-CN";

    getSettings.mockResolvedValue({ ...baseSettingsResponse });
    updateSettings.mockImplementation(async (payload) => ({
      ...baseSettingsResponse,
      ...payload,
    }));
    getWebSearchEmulationConfig.mockResolvedValue({
      enabled: false,
      providers: [],
    });
    updateWebSearchEmulationConfig.mockResolvedValue({
      enabled: false,
      providers: [],
    });
    getAdminApiKey.mockResolvedValue({
      exists: false,
      masked_key: "",
    });
    getOverloadCooldownSettings.mockResolvedValue({
      enabled: true,
      cooldown_minutes: 10,
    });
    getRateLimit429CooldownSettings.mockResolvedValue({
      enabled: true,
      cooldown_seconds: 5,
    });
    updateRateLimit429CooldownSettings.mockImplementation(async (payload) => payload);
    getStreamTimeoutSettings.mockResolvedValue({
      enabled: true,
      action: "temp_unsched",
      temp_unsched_minutes: 5,
      threshold_count: 3,
      threshold_window_minutes: 10,
    });
    getRectifierSettings.mockResolvedValue({
      enabled: true,
      thinking_signature_enabled: true,
      thinking_budget_enabled: true,
      apikey_signature_enabled: false,
      apikey_signature_patterns: [],
    });
    getBetaPolicySettings.mockResolvedValue({
      rules: [],
    });
    getUpstreamBillingProbeSettings.mockResolvedValue({
      enabled: true,
      interval_minutes: 30,
    });
    updateUpstreamBillingProbeSettings.mockImplementation(async (payload) => payload);
    getOllamaCloudUsageSettings.mockResolvedValue({
      enabled: false,
      interval_minutes: 60,
      debounce_minutes: 1,
    });
    updateOllamaCloudUsageSettings.mockImplementation(async (payload) => payload);
    getGroups.mockResolvedValue([]);
    listProxies.mockResolvedValue({
      items: [],
    });
    getProviders.mockResolvedValue({
      data: [],
    });
    fetchPublicSettings.mockResolvedValue(undefined);
    adminSettingsFetch.mockResolvedValue(undefined);
  });

  it("saves and rolls back each body fix without saving the whole form", async () => {
    const off = { revision: 0, ws_bridge_tool_detection: false, http_tool_rewrite: false };
    const bridge = { ...off, revision: 1, ws_bridge_tool_detection: true };
    const both = { ...bridge, revision: 2, http_tool_rewrite: true };
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, request_body_fixes: { saved: off, effective: off } });
    updateRequestBodyFix.mockResolvedValueOnce({ saved: bridge, effective: bridge })
      .mockResolvedValueOnce({ saved: both, effective: both })
      .mockResolvedValueOnce({ saved: { ...off, revision: 3, http_tool_rewrite: true }, effective: { ...off, revision: 3, http_tool_rewrite: true } });
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    const switches = wrapper.get('[data-testid="request-body-fixes"]').findAll('input[type="checkbox"]');
    expect(switches).toHaveLength(2);
    for (const [index, enabled] of [[0,true],[1,true],[0,false]] as const) {
      await switches[index]!.setValue(enabled);
      await flushPromises();
      expect((switches[index]!.element as HTMLInputElement).checked).toBe(enabled);
    }
    expect(updateRequestBodyFix.mock.calls).toEqual([
      ["ws_bridge_tool_detection",true,0],["http_tool_rewrite",true,1],["ws_bridge_tool_detection",false,2],
    ]);
    expect((switches[1]!.element as HTMLInputElement).checked).toBe(true);
    expect(updateSettings).not.toHaveBeenCalled();
    expect(updateWSIngressSettings).not.toHaveBeenCalled();
    wrapper.unmount();
  });

  it.each(["stale","unknown","inconsistent"])("never shows an unconfirmed HTTP rollback as saved: %s", async (failure) => {
    const saved = { revision: 4, ws_bridge_tool_detection: true, http_tool_rewrite: true };
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, request_body_fixes: { saved, effective: saved } });
    if(failure==="inconsistent") updateRequestBodyFix.mockResolvedValueOnce({ saved: {...saved, revision: 5, http_tool_rewrite:false},effective: saved });
    else updateRequestBodyFix.mockRejectedValueOnce({ status: failure==="stale"?409:503 });
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    const card=wrapper.get('[data-testid="request-body-fixes"]');
    const httpSwitch = () => card.findAll('input[type="checkbox"]')[1]!;
    await httpSwitch().setValue(false);
    await flushPromises();
    expect(updateRequestBodyFix).toHaveBeenCalledWith("http_tool_rewrite",false,4);
    expect((httpSwitch().element as HTMLInputElement).checked).toBe(true);
    expect(httpSwitch().attributes("disabled")).toBeDefined();
    expect(card.text()).toContain("admin.settings.requestBodyFixes."+(failure==="stale"?"conflict":"unknown"));
    wrapper.unmount();
  });

  it("loads WS configuration from the existing settings request and saves only the dedicated card", async () => {
    const overrides = {
      enabled: null, budget_mode: "inherit", budget_bytes: null,
      first_message_timeout_seconds: null, client_read_limit_bytes: null,
      max_ingress_connections_per_api_key: null,
    };
    const deployed = {
      enabled: true, budget_mode: "auto", budget_bytes: 3 * 1024 ** 3,
      first_message_timeout_seconds: 120, client_read_limit_bytes: 64 * 1024 ** 2,
      max_ingress_connections_per_api_key: 64,
    };
    const config = {
      overrides, deployment: deployed, effective: deployed,
      automatic_budget_bytes: deployed.budget_bytes, manual_budget_max_bytes: 4 * 1024 ** 3,
      config_state: "ready",
    };
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, ws_ingress_config: config });
    updateWSIngressSettings.mockImplementation(async (request) => ({
      ...config, overrides: request,
      effective: { ...deployed, first_message_timeout_seconds: request.first_message_timeout_seconds },
    }));
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    const card = wrapper.get('[data-testid="ws-ingress-settings"]');
    const save = card.get('[data-testid="ws-settings-save"]');
    expect((save.element as HTMLButtonElement).disabled).toBe(true);
    expect(getSettings).toHaveBeenCalledTimes(1);
    expect(updateWSIngressSettings).not.toHaveBeenCalled();
    await card.get('#ws-first-timeout').setValue('60');
    expect((save.element as HTMLButtonElement).disabled).toBe(false);
    const enter = new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true });
    card.get('#ws-first-timeout').element.dispatchEvent(enter);
    expect(enter.defaultPrevented).toBe(true);
    expect(updateSettings).not.toHaveBeenCalled();
    await save.trigger('click');
    await flushPromises();
    expect(updateWSIngressSettings).toHaveBeenCalledWith({ ...overrides, first_message_timeout_seconds: 60 });
    expect(updateSettings).not.toHaveBeenCalled();
    expect(getSettings).toHaveBeenCalledTimes(1);
    expect((save.element as HTMLButtonElement).disabled).toBe(true);
    // Browsers expose malformed partial numeric input as value="" + badInput.
    // It must not silently clear the existing 60-second override.
    const timeoutInput = card.get('#ws-first-timeout');
    await timeoutInput.setValue('');
    Object.defineProperty(timeoutInput.element, 'validity', { configurable: true, value: { valid: false, badInput: true } });
    await save.trigger('click');
    expect(updateWSIngressSettings).toHaveBeenCalledTimes(1);
    Reflect.deleteProperty(timeoutInput.element, 'validity');
    await timeoutInput.setValue('60');
    await card.get('#ws-budget-mode').setValue('manual');
    await card.get('#ws-budget-mib').setValue('4097');
    await save.trigger('click');
    expect(updateWSIngressSettings).toHaveBeenCalledTimes(1);
    await card.get('#ws-budget-mib').setValue('3072');
    await save.trigger('click');
    await flushPromises();
    expect(updateWSIngressSettings).toHaveBeenLastCalledWith(expect.objectContaining({ budget_mode: 'manual', budget_bytes: 3 * 1024 ** 3 }));
    await card.get('#ws-budget-mode').setValue('auto');
    await save.trigger('click');
    await flushPromises();
    expect(updateWSIngressSettings).toHaveBeenLastCalledWith(expect.objectContaining({ budget_mode: 'auto', budget_bytes: null }));
    await card.get('#ws-budget-mode').setValue('inherit');
    await save.trigger('click');
    await flushPromises();
    expect(updateWSIngressSettings).toHaveBeenLastCalledWith(expect.objectContaining({ budget_mode: 'inherit', budget_bytes: null }));
    expect(updateSettings).not.toHaveBeenCalled();
    await wrapper.get('form').trigger('submit');
    await flushPromises();
    expect(updateSettings).toHaveBeenCalled();
    expect(updateSettings.mock.calls.at(-1)?.[0]).not.toHaveProperty('ws_ingress_config');
    wrapper.unmount();
  });

  it("allows the larger inherited message limit and fixed key preset in one settings save", async () => {
    const MiB = 1024 ** 2;
    const overrides = {
      enabled: null, budget_mode: "manual", budget_bytes: 1024 * MiB,
      first_message_timeout_seconds: null, client_read_limit_bytes: null,
      max_ingress_connections_per_api_key: null,
    };
    const deployed = {
      enabled: true, budget_mode: "auto", budget_bytes: 3072 * MiB,
      ws_budget_bytes: 2048 * MiB, ws_connection_budget_bytes: 768 * MiB, ws_user_budget_bytes: 1024 * MiB,
      first_message_timeout_seconds: 120, client_read_limit_bytes: 64 * MiB,
      max_ingress_connections_per_api_key: 64, key_connection_follow_user_concurrency: true,
    };
    const config = {
      overrides, deployment: deployed,
      effective: { ...deployed, budget_mode: "manual", budget_bytes: 1024 * MiB, ws_budget_bytes: 512 * MiB,
        ws_connection_budget_bytes: 256 * MiB, ws_user_budget_bytes: 256 * MiB },
      automatic_budget_bytes: deployed.budget_bytes, manual_budget_max_bytes: 8192 * MiB,
      default_ws_budget_bytes: 2048 * MiB, default_ws_connection_budget_bytes: 768 * MiB, default_ws_user_budget_bytes: 1024 * MiB,
      http_body_limit_bytes: 256 * MiB, message_limit_max_bytes: 127 * MiB,
      config_state: "ready",
    };
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, ws_ingress_config: config });
    updateWSIngressSettings.mockImplementation(async (request) => ({
      ...config, overrides: request,
      effective: { ...deployed, client_read_limit_bytes: request.client_read_limit_bytes,
        max_ingress_connections_per_api_key: request.max_ingress_connections_per_api_key, key_connection_follow_user_concurrency: false },
      message_limit_max_bytes: 383 * MiB,
    }));
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    const card = wrapper.get('[data-testid="ws-ingress-settings"]');
    expect(Number(card.get('#ws-message-mib').attributes('max'))).toBe(127);
    await card.get('#ws-budget-mode').setValue('auto');
    expect(Number(card.get('#ws-message-mib').attributes('max'))).toBeGreaterThanOrEqual(256);
    const messagePreset = card.findAll('button').find(button => button.text() === '256 MiB')!;
    expect((messagePreset.element as HTMLButtonElement).disabled).toBe(false);
    await messagePreset.trigger('click');
    await card.get('#ws-key-mode').setValue('fixed');
    for (const count of ['64', '128', '256', '512', '1024']) {
      const button = card.findAll('button').find(item => item.text() === count)!;
      expect(button.exists()).toBe(true);
      expect((button.element as HTMLButtonElement).disabled).toBe(false);
    }
    await card.findAll('button').find(button => button.text() === '512')!.trigger('click');
    await card.get('[data-testid="ws-settings-save"]').trigger('click');
    await flushPromises();
    expect(updateWSIngressSettings).toHaveBeenCalledTimes(1);
    expect(updateWSIngressSettings).toHaveBeenCalledWith(expect.objectContaining({
      budget_mode: 'auto', budget_bytes: null, client_read_limit_bytes: 256 * MiB,
      max_ingress_connections_per_api_key: 512, key_connection_follow_user_concurrency: false,
    }));
    expect(updateSettings).not.toHaveBeenCalled();
    wrapper.unmount();
  });

  it("allows a deliberate same-value repair of degraded WS configuration and preserves effective values on failure", async () => {
    const overrides = {
      enabled: null, budget_mode: "inherit", budget_bytes: null,
      first_message_timeout_seconds: null, client_read_limit_bytes: null,
      max_ingress_connections_per_api_key: null,
    };
    const deployed = {
      enabled: true, budget_mode: "auto", budget_bytes: 3 * 1024 ** 3,
      first_message_timeout_seconds: 120, client_read_limit_bytes: 64 * 1024 ** 2,
      max_ingress_connections_per_api_key: 64,
    };
    const config = {
      overrides, deployment: deployed, effective: { ...deployed, enabled: false },
      automatic_budget_bytes: deployed.budget_bytes, manual_budget_max_bytes: 4 * 1024 ** 3,
      config_state: "degraded",
    };
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, ws_ingress_config: config });
    updateWSIngressSettings.mockRejectedValueOnce({ message: "fixture failure" });
    updateWSIngressSettings.mockResolvedValueOnce({ ...config, effective: deployed, config_state: "ready" });
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    const card = wrapper.get('[data-testid="ws-ingress-settings"]');
    const save = card.get('[data-testid="ws-settings-save"]');
    expect((save.element as HTMLButtonElement).disabled).toBe(false);
    await save.trigger('click');
    await flushPromises();
    expect(updateWSIngressSettings).toHaveBeenCalledWith(overrides);
    expect(card.text()).toContain("admin.settings.wsIngress.degraded");
    await save.trigger('click');
    await flushPromises();
    expect(updateWSIngressSettings).toHaveBeenCalledTimes(2);
    expect((save.element as HTMLButtonElement).disabled).toBe(true);
    wrapper.unmount();
  });

  it("keeps custom-menu settings available without the retired guide configuration", async () => {
    const wrapper = mountView();
    await flushPromises();
    expect(wrapper.find('[data-guide-settings]').exists()).toBe(false);
    const addMenu = wrapper.findAll('button').find(button => button.text().includes('admin.settings.customMenu.add'));
    expect(addMenu?.isVisible()).toBe(true);
    await addMenu!.trigger('click');
    expect(wrapper.findAll('[data-testid="custom-menu-hide-open-button"]')).toHaveLength(1);
    wrapper.unmount();
  });

  it("saves the enterprise billing percentages and blocks a zero invoice fee", async () => {
    const wrapper = mountView();
    await flushPromises();
    const tab = wrapper.findAll("button").find((item) => item.text().includes("admin.settings.tabs.enterprise"));
    await tab!.trigger("click");
    const bank = wrapper.get<HTMLInputElement>('input[name="enterprise_bank_credit_percent"]');
    const fee = wrapper.get<HTMLInputElement>('input[name="enterprise_invoice_fee_percent"]');
    await bank.setValue("90");
    await fee.setValue("7.5");
    await wrapper.get("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings.mock.lastCall?.[0]).toMatchObject({
      enterprise_billing: { bank_credit_percent: 90, invoice_fee_percent: 7.5 },
    });
    updateSettings.mockClear();
    await fee.setValue("0");
    await wrapper.get("form").trigger("submit.prevent");
    expect(updateSettings).not.toHaveBeenCalled();
    expect(showError).toHaveBeenCalledWith("enterprise.billingInvalid");
    wrapper.unmount();
  });

  it("saves the site defaults for new employees and rejects blank limits", async () => {
    const wrapper = mountView();
    await flushPromises();
    const tab = wrapper.findAll("button").find((item) => item.text().includes("admin.settings.tabs.enterprise"));
    await tab!.trigger("click");
    const daily = wrapper.get<HTMLInputElement>('input[name="enterprise_member_daily_limit"]');
    const monthly = wrapper.get<HTMLInputElement>('input[name="enterprise_member_total_limit"]');
    expect(daily.element.value).toBe("100");
    expect(monthly.element.value).toBe("3000");
    await daily.setValue("0");
    await monthly.setValue("1800.5");
    await wrapper.get("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings.mock.lastCall?.[0]).toMatchObject({
      enterprise_member_daily_limit: 0, enterprise_member_total_limit: 1800.5,
    });
    updateSettings.mockClear();
    await monthly.setValue("");
    await wrapper.get("form").trigger("submit.prevent");
    expect(updateSettings).not.toHaveBeenCalled();
    expect(showError).toHaveBeenCalledWith("enterprise.memberLimitsInvalid");
    wrapper.unmount();
  });

  it("edits both transfer limits in the enterprise and subsites tab and preserves an explicit zero", async () => {
    const wrapper = mountView();
    await flushPromises();
    const tab = wrapper.findAll("button").find((item) => item.text().includes("admin.settings.tabs.enterprise"));
    expect(tab).toBeDefined();
    await tab!.trigger("click");
    const personal = wrapper.get<HTMLInputElement>('input[name="enterprise_transfer_personal_limit"]');
    const company = wrapper.get<HTMLInputElement>('input[name="enterprise_transfer_company_limit"]');
    expect(personal.isVisible()).toBe(true);
    expect(company.isVisible()).toBe(true);
    expect(personal.element.value).toBe("1");
    expect(company.element.value).toBe("10");
    await personal.setValue("1.25");
    await company.setValue("0");
    await wrapper.get("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings.mock.lastCall?.[0]).toMatchObject({
      enterprise_transfer_personal_limit: 1.25,
      enterprise_transfer_company_limit: 0,
    });
    updateSettings.mockClear();
    await personal.setValue("");
    await wrapper.get("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).not.toHaveBeenCalled();
    expect(showError).toHaveBeenCalledWith("enterprise.transferInvalid");
    wrapper.unmount();
  });

  it("saves the user cache-rate switch without overwriting the old default range", async () => {
    const wrapper = mountView();
    await flushPromises();
    (wrapper.vm as any).form.allow_user_view_cache_hit_rate = true;
    await wrapper.find('form').trigger('submit.prevent');
    await flushPromises();

    const [payload] = updateSettings.mock.lastCall ?? [];
    expect(payload?.allow_user_view_cache_hit_rate).toBe(true);
    expect(Object.hasOwn(payload ?? {}, 'cache_hit_rate_default_range')).toBe(false);
    expect(setCacheHitRateDefaultRangeLocal).not.toHaveBeenCalled();
    expect(wrapper.find('#cache-hit-rate-default-range').exists()).toBe(false);
    wrapper.unmount();
  });

  it("loads and saves the open button visibility for each custom menu", async () => {
    const menuItems = [
      { id: "docs", label: "Docs", url: "https://example.com/docs", icon_svg: "", visibility: "user", sort_order: 0 },
      { id: "help", label: "Help", url: "https://example.com/help", icon_svg: "", visibility: "user", sort_order: 1, hide_open_button: true },
    ];
    getSettings.mockResolvedValue({ ...baseSettingsResponse, custom_menu_items: menuItems });
    const wrapper = mountView();
    await flushPromises();

    const toggles = wrapper.findAll<HTMLInputElement>('[data-testid="custom-menu-hide-open-button"]');
    expect(toggles.map(toggle => toggle.element.checked)).toEqual([false, true]);
    await toggles[0].setValue(true);
    await toggles[1].setValue(false);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledWith(expect.objectContaining({
      custom_menu_items: [
        { ...menuItems[0], hide_open_button: true },
        { ...menuItems[1], hide_open_button: false },
      ],
    }));
    wrapper.unmount();
  });

  it("keeps enterprise opening and partner sites independent in the same tab", async () => {
    const wrapper = mountView();
    await flushPromises();
    document.body.appendChild(wrapper.element);
    const opening = wrapper.get<HTMLInputElement>('[aria-labelledby="enterprise-opening-label"]');
    const partner = wrapper.get<HTMLInputElement>('[aria-labelledby="partner-enable-label"]');
    expect(opening.isVisible()).toBe(false);
    expect(partner.isVisible()).toBe(false);

    await wrapper.get("#settings-tab-enterprise").trigger("click");
    await flushPromises();
    expect(opening.isVisible()).toBe(true);
    expect(partner.isVisible()).toBe(true);
    expect(opening.element.checked).toBe(false);
    expect(partner.element.checked).toBe(false);

    await opening.setValue(true);
    await wrapper.get("#partner-enable-label").trigger("click");
    expect(partner.element.checked).toBe(true);
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings.mock.lastCall?.[0]).toMatchObject({
      enterprise_opening_enabled: true, partner_policy: { enabled: true },
    });
    await opening.setValue(false);
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings.mock.lastCall?.[0]).toMatchObject({
      enterprise_opening_enabled: false, partner_policy: { enabled: true },
    });
    wrapper.unmount();
  });

  it("saves a platform offer override without losing choices for absent groups", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      partner_policy: { enabled: true, min_recharge: 100, min_days: 15, group_offers: { 19: false } },
    });
    getGroups.mockResolvedValueOnce([
      { id: 48, name: "Retail", platform: "openai", subscription_type: "standard", status: "active" },
    ]);
    const wrapper = mountView();
    await flushPromises();
    await wrapper.get("#settings-tab-enterprise").trigger("click");
    const selector = wrapper.get('[data-test="partner-offer-48"]');
    await selector.setValue("disabled");
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings.mock.lastCall?.[0]).toHaveProperty("partner_policy.group_offers", { 19: false, 48: false });
    wrapper.unmount();
  });

  it("offers active composite drawing groups and saves the choice", async () => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, quick_import_image_group_id: 0 });
    getGroups.mockResolvedValueOnce([
      { id: 48, name: "Composite", platform: "composite", status: "active", allow_image_generation: true },
      { id: 49, name: "Disabled", platform: "composite", status: "inactive" },
    ]);
    const wrapper = mountView();
    await flushPromises();
    const selector = wrapper.get('[data-testid="quick-import-image-group"]');
    expect(selector.find('option[value="48"]').exists()).toBe(true);
    expect(selector.find('option[value="49"]').exists()).toBe(false);
    const picker = wrapper.findAllComponents(SelectStub).find(component => component.element === selector.element);
    picker!.vm.$emit("update:modelValue", 48);
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings.mock.lastCall?.[0]).toHaveProperty("quick_import_image_group_id", 48);
    wrapper.unmount();
  });

  it("offers active OpenAI groups and only saves an explicit image group change", async () => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, quick_import_image_group_id: 0 });
    getGroups.mockResolvedValueOnce([
      { id: 34, name: "专门画图分组", platform: "openai", status: "active", allow_image_generation: true },
      { id: 35, name: "Inactive", platform: "openai", status: "inactive" },
      { id: 36, name: "Claude", platform: "anthropic", status: "active" },
    ]);
    const wrapper = mountView();
    await flushPromises();
    const selector = wrapper.get('[data-testid="quick-import-image-group"]');
    expect(selector.findAll("option").map((option) => option.attributes("value"))).toEqual(["0", "-1", "__group_category:openai", "34"]);
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings.mock.lastCall?.[0]).not.toHaveProperty("quick_import_image_group_id");
    const picker = wrapper.findAllComponents(SelectStub).find((component) => component.element === selector.element);
    expect(picker).toBeDefined();
    picker!.vm.$emit("update:modelValue", 34);
    let finishSave!: () => void;
    updateSettings.mockImplementationOnce(async (payload) => {
      await new Promise<void>((resolve) => { finishSave = resolve; });
      return { ...baseSettingsResponse, ...payload };
    });
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(selector.attributes("disabled")).toBeDefined();
    finishSave();
    await flushPromises();
    expect(updateSettings.mock.lastCall?.[0]).toHaveProperty("quick_import_image_group_id", 34);
    expect(selector.attributes("disabled")).toBeUndefined();
    wrapper.unmount();
  });

  it("saves the ordered GPT group list, clears it, and does not change the image group", async () => {
    const groups = [
      { id: 47, name: "Image", platform: "openai", status: "active", allow_image_generation: true },
      { id: 48, name: "First", platform: "openai", status: "active", allow_image_generation: true },
      { id: 49, name: "Second", platform: "composite", status: "active", allow_image_generation: true },
    ];
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, quick_import_image_group_id: 47, quick_import_gpt_group_ids: [] });
    getGroups.mockResolvedValueOnce(groups);
    const wrapper = mountView();
    await flushPromises();
    expect(getGroups).toHaveBeenCalledWith();
    const picker = wrapper.get('[data-testid="quick-import-gpt-add"]');
    expect(picker.find('option[value="47"]').exists()).toBe(false);
    const add = wrapper.findAllComponents(SelectStub).find(component => component.element === picker.element)!;
    add.vm.$emit("update:modelValue", 48);
    await flushPromises();
    add.vm.$emit("update:modelValue", 49);
    await flushPromises();
    await wrapper.get('[data-testid="gpt-move-up-49"]').trigger("click");
    updateSettings.mockImplementationOnce(async payload => ({ ...baseSettingsResponse, ...payload }));
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings.mock.lastCall?.[0]).toHaveProperty("quick_import_gpt_group_ids", [49,48]);
    expect(updateSettings.mock.lastCall?.[0]).not.toHaveProperty("quick_import_image_group_id");
    wrapper.unmount();

    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, quick_import_image_group_id: 47, quick_import_gpt_group_ids: [49,48] });
    getGroups.mockResolvedValueOnce(groups);
    const reopened = mountView();
    await flushPromises();
    expect(reopened.findAll('[data-testid^="gpt-selected-"]').map(row => row.attributes("data-testid"))).toEqual(["gpt-selected-49","gpt-selected-48"]);
    await reopened.get('[data-testid="gpt-remove-49"]').trigger("click");
    await reopened.get('[data-testid="gpt-remove-48"]').trigger("click");
    updateSettings.mockImplementationOnce(async payload => ({ ...baseSettingsResponse, ...payload }));
    await reopened.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings.mock.lastCall?.[0]).toHaveProperty("quick_import_gpt_group_ids", []);
    reopened.unmount();
  });

  it("rejects a change that makes the image group overlap with GPT groups", async () => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, quick_import_image_group_id: 47, quick_import_gpt_group_ids: [48] });
    getGroups.mockResolvedValueOnce([
      { id: 47, name: "Image", platform: "openai", status: "active", allow_image_generation: true },
      { id: 48, name: "Text", platform: "openai", status: "active", allow_image_generation: true },
    ]);
    const wrapper = mountView();
    await flushPromises();
    const target = wrapper.get('[data-testid="quick-import-image-group"]');
    wrapper.findAllComponents(SelectStub).find(c => c.element === target.element)!.vm.$emit("update:modelValue",48);
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings).not.toHaveBeenCalled();
    wrapper.unmount();
  });

  it("only offers enabled, domestic OpenAI-compatible groups for the DSH binding", async () => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, auto_connect_dsh_group_id: 51 });
    getGroups.mockResolvedValueOnce([
      { id: 50, name: "Ordinary", platform: "openai", status: "active" },
      { id: 51, name: "Domestic", platform: "openai", display_category: "domestic", status: "active" },
      { id: 52, name: "Other protocol", platform: "gemini", display_category: "domestic", status: "active" },
      { id: 53, name: "Disabled", platform: "openai", display_category: "domestic", status: "inactive" },
      { id: 54, name: "Provider", platform: "deepseek", display_category: "domestic", status: "active" },
    ]);
    const wrapper = mountView();
    await flushPromises();
    const target = wrapper.get('[data-testid="auto-connect-dsh-group"]');
    const ids = target.findAll("option").map(o => o.attributes("value")).filter((v): v is string => !!v && /^\d+$/.test(v));
    expect(ids).toEqual(["0", "51", "54"]);
    const picker = wrapper.findAllComponents(SelectStub).find(c => c.element === target.element)!;
    expect(picker.props("modelValue")).toBe(51);
    picker.vm.$emit("update:modelValue", 54);
    updateSettings.mockResolvedValueOnce({ ...baseSettingsResponse, auto_connect_dsh_group_id: 54 });
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings.mock.lastCall?.[0]).toHaveProperty("auto_connect_dsh_group_id", 54);
    expect(updateSettings.mock.lastCall?.[0]).not.toHaveProperty("auto_connect_codex_group_id");
    picker.vm.$emit("update:modelValue", 0);
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings.mock.lastCall?.[0]).toHaveProperty("auto_connect_dsh_group_id", 0);
    wrapper.unmount();
  });

  it("saves and clears assistant group choices without submitting unrelated groups", async () => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, auto_connect_claude_group_id: 37 });
    getGroups.mockResolvedValueOnce([
      { id: 35, name: "Codex", platform: "openai", status: "active" },
      { id: 36, name: "Antigravity", platform: "gemini", status: "active" },
      { id: 37, name: "Claude", platform: "anthropic", status: "active" },
    ]);
    const wrapper = mountView();
    await flushPromises();
    const choose = (app: string, id: number) => {
      const element = wrapper.get(`[data-testid="auto-connect-${app}-group"]`).element;
      wrapper.findAllComponents(SelectStub).find(component => component.element === element)!.vm.$emit("update:modelValue", id);
    };
    choose("codex", 35);
    choose("claude", 0);
    updateSettings.mockResolvedValueOnce({ ...baseSettingsResponse, auto_connect_codex_group_id: 35 });
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    const payload = updateSettings.mock.lastCall?.[0];
    expect(payload).toHaveProperty("auto_connect_codex_group_id", 35);
    expect(payload).toHaveProperty("auto_connect_claude_group_id", 0);
    expect(payload).not.toHaveProperty("auto_connect_antigravity_group_id");
    expect(payload).not.toHaveProperty("quick_import_image_group_id");
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings.mock.lastCall?.[0]).not.toHaveProperty("auto_connect_claude_group_id");
    wrapper.unmount();
  });

  it("saves the exact text model ID and supports clearing it", async () => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, quick_import_image_group_id: 47, quick_import_text_model_id: "" });
    const wrapper = mountView();
    await flushPromises();
    const input = wrapper.get('[data-testid="quick-import-text-model"]');
    for (const value of ["custom-text-model", ""]) {
      await input.setValue(value);
      updateSettings.mockImplementationOnce(async payload => ({ ...baseSettingsResponse, ...payload }));
      await wrapper.get("form").trigger("submit");
      await flushPromises();
      expect(updateSettings.mock.lastCall?.[0]).toHaveProperty("quick_import_text_model_id", value);
      expect(updateSettings.mock.lastCall?.[0]).not.toHaveProperty("quick_import_image_group_id");
    }
    wrapper.unmount();
  });

  it.each([
    ["/app/data/geoip/country.mmdb", true, "countryDBLoaded"],
    ["/app/data/geoip/missing.mmdb", false, "countryDBFailed"],
    ["", false, "countryDBUnconfigured"],
  ] as const)("shows read-only country database status for %s", async (path, loaded, status) => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      registration_overseas_verify_enabled: false,
      registration_overseas_email_verify_enabled: false,
      registration_country_db_path: path,
      registration_country_db_loaded: loaded,
    });
    const wrapper = mountView();
    await flushPromises();
    await openSecurityTab(wrapper);
    const info = wrapper.get('[data-testid="registration-country-db"]');
    expect(info.text()).toContain(path || "—");
    expect(info.text()).toContain(`admin.settings.registration.${status}`);
    expect(info.text().match(/countryDB(Loaded|Failed|Unconfigured)/g)).toHaveLength(1);
    expect(info.find("input, button").exists()).toBe(false);

    await toggleByLabel(wrapper, "admin.settings.registration.overseasVerify").setValue(true);
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(updateSettings).toHaveBeenCalledOnce();
    expect(updateSettings.mock.calls[0][0]).not.toHaveProperty("registration_country_db_path");
    expect(updateSettings.mock.calls[0][0]).not.toHaveProperty("registration_country_db_loaded");
    expect(info.text()).toContain(`admin.settings.registration.${status}`);
    expect(getSettings).toHaveBeenCalledOnce();
  });

  it("hides country database status when an older server omits it", async () => {
    const wrapper = mountView();
    await flushPromises();
    await openSecurityTab(wrapper);
    expect(wrapper.find('[data-testid="registration-country-db"]').exists()).toBe(false);
  });

  it("defaults missing registration risk settings and saves each switch independently", async () => {
    const wrapper = mountView();
    await flushPromises();
    const overseas = toggleByLabel(wrapper, "admin.settings.registration.overseasVerify");
    const repeat = toggleByLabel(wrapper, "admin.settings.registration.repeatIPVerify");
    const overseasEmail = toggleByLabel(wrapper, "admin.settings.registration.overseasEmailVerify");
    expect((overseas.element as HTMLInputElement).checked).toBe(true);
    expect((repeat.element as HTMLInputElement).checked).toBe(true);
    expect((overseasEmail.element as HTMLInputElement).checked).toBe(false);
    await overseas.setValue(false);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenLastCalledWith(expect.objectContaining({
      registration_overseas_verify_enabled: false, registration_overseas_email_verify_enabled: false, registration_repeat_ip_verify_enabled: true,
    }));
    await overseas.setValue(true);
    await overseasEmail.setValue(true);
    await repeat.setValue(false);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenLastCalledWith(expect.objectContaining({
      registration_overseas_verify_enabled: true, registration_overseas_email_verify_enabled: true, registration_repeat_ip_verify_enabled: false,
    }));
    wrapper.unmount();
  });

  it("saves either partner shop alone, keeps its rate, and clears both without disabling redemption", async () => {
    const wrapper = mountView();
    await flushPromises();
    await wrapper.get("#settings-tab-partner").trigger("click");
    const { radios, addresses, rates } = shopFields(wrapper);
    const submit = async () => {
      await wrapper.get("form").trigger("submit.prevent");
      await flushPromises();
      return updateSettings.mock.calls.at(-1)?.[0];
    };
    await addresses[0].setValue("https://shop.example.org/shop/A");
    await rates[0].setValue("1.8");
    expect((await submit())?.redeem_shops).toEqual({
      active: 1,
      first: { url: "https://shop.example.org/shop/A", fee_rate: 1.8 },
      second: { url: "", fee_rate: 0 },
    });
    await addresses[1].setValue("https://shop.example.org/shop/B");
    await rates[1].setValue("3");
    expect((await submit())?.redeem_shops).toMatchObject({
      active: 1, second: { url: "https://shop.example.org/shop/B", fee_rate: 3 },
    });
    await radios[1].setValue(true);
    await addresses[0].setValue("");
    expect((await submit())?.redeem_shops).toMatchObject({
      active: 2, second: { url: "https://shop.example.org/shop/B", fee_rate: 3 },
    });
    await addresses[1].setValue("");
    expect(await submit()).toMatchObject({
      redeem_page_enabled: true,
      redeem_shops: { first: { url: "" }, second: { url: "" } },
    });
  });

  it("rejects invalid shop settings and brings the administrator back to the correct tab", async () => {
    const wrapper = mountView();
    await flushPromises();
    await wrapper.get("#settings-tab-partner").trigger("click");
    const { radios, addresses, rates } = shopFields(wrapper);
    for (const [url, fee, selected] of [
      ["https://shop.example.org/shop/A", "1.8", 1],
      ["https://shop.example.org/shop/A", "100", 0],
      ["https://shop.example.org/shop/A", "-1", 0],
      ["javascript:alert(1)", "1.8", 0],
      ["https://person@shop.example.org/shop/A", "1.8", 0],
    ] as const) {
      await radios[selected].setValue(true);
      await addresses[0].setValue(url);
      await rates[0].setValue(fee);
      await wrapper.get("#settings-tab-features").trigger("click");
      await wrapper.get("form").trigger("submit.prevent");
      await flushPromises();
      expect(updateSettings).not.toHaveBeenCalled();
      expect(showError).toHaveBeenLastCalledWith("admin.settings.partner.invalid");
      expect(wrapper.get("#settings-tab-partner").attributes("aria-selected")).toBe("true");
      expect((addresses[0].element as HTMLInputElement).value).toBe(url);
    }
  });

  it("changes sidebar visibility independently of the selected shop and its rate", async () => {
    const wrapper = mountView();
    await flushPromises();
    document.body.appendChild(wrapper.element);
    await wrapper.get("#settings-tab-features").trigger("click");
    await flushPromises();
    const toggle = toggleByLabel(wrapper, "admin.settings.partner.enabled");
    const panel = wrapper.get('[aria-labelledby="settings-tab-partner"]');
    expect(panel.attributes("style")).toContain("display: none");
    expect(wrapper.get('input[name="redeem-shop"]').isVisible()).toBe(false);
    expect(toggle.isVisible()).toBe(false);
    await wrapper.get("#settings-tab-partner").trigger("click");
    await flushPromises();
    expect(panel.attributes("style") ?? "").not.toContain("display: none");
    expect(wrapper.get('input[name="redeem-shop"]').isVisible()).toBe(true);
    expect(toggle.isVisible()).toBe(true);
    expect(wrapper.get("#settings-tab-partner").attributes("aria-selected")).toBe("true");
    expect(zhSettings.settings.tabs.partner).toBe("分站设置");
    expect(zhSettings.settings.partner.shops).toBe("主站店铺");
    expect((toggle.element as HTMLInputElement).checked).toBe(true);
    // Another tab may configure the shops after this page was loaded.
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings.mock.calls.at(-1)?.[0]).not.toHaveProperty("redeem_shops");
    const { addresses, rates, radios } = shopFields(wrapper);
    await addresses[0].setValue("https://shop.example.org/product/A");
    await rates[0].setValue("1.8");
    await addresses[1].setValue("https://shop.example.org/product/B");
    await rates[1].setValue("3");
    await radios[1].setValue(true);
    await toggle.setValue(false);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenLastCalledWith(expect.objectContaining({
      redeem_page_enabled: false,
      redeem_shops: {
        active: 2,
        first: { url: "https://shop.example.org/product/A", fee_rate: 1.8 },
        second: { url: "https://shop.example.org/product/B", fee_rate: 3 },
      },
    }));
    expect(fetchPublicSettings).toHaveBeenCalledWith(true);
    expect((toggle.element as HTMLInputElement).checked).toBe(false);
    await toggle.setValue(true);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenLastCalledWith(expect.objectContaining({ redeem_page_enabled: true }));
    expect(updateSettings.mock.calls.at(-1)?.[0]).not.toHaveProperty("redeem_shops");
    wrapper.element.remove();
    wrapper.unmount();
  });

  it.each([true, false])("keeps compact home value %s without a visible switch", async (enabled) => {
    let settings = { ...baseSettingsResponse, compact_home_enabled: enabled };
    getSettings.mockImplementation(async () => ({ ...settings }));
    updateSettings.mockImplementation(async (payload) => {
      settings = { ...settings, ...payload };
      return { ...settings };
    });

    const wrapper = mountView();
    await flushPromises();
    expect(wrapper.find('[data-testid="compact-home-toggle"]').exists()).toBe(false);
    expect(wrapper.text()).not.toContain("admin.settings.site.compactHome");
    for (const locale of [zhSettings, enSettings]) {
      expect(locale.settings.site).not.toHaveProperty("compactHome");
      expect(locale.settings.site).not.toHaveProperty("compactHomeHint");
    }

    const content = 'textarea[placeholder="admin.settings.site.homeContentPlaceholder"]';
    const home = "<p>Custom home</p>";
    await wrapper.get(content).setValue(home);
    await wrapper.get("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenLastCalledWith(
      expect.objectContaining({ compact_home_enabled: enabled, home_content: home }),
    );

    await wrapper.get('input[placeholder="admin.settings.site.siteNamePlaceholder"]').setValue("New name");
    await wrapper.get("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenCalledTimes(2);
    expect(updateSettings).toHaveBeenLastCalledWith(
      expect.objectContaining({ site_name: "New name", compact_home_enabled: enabled, home_content: home }),
    );
    wrapper.unmount();
    const reopened = mountView();
    await flushPromises();
    expect(reopened.get<HTMLTextAreaElement>(content).element.value).toBe(home);
    expect(reopened.find('[data-testid="compact-home-toggle"]').exists()).toBe(false);
  });

  it("renders panel rate limit card and saves settings", async () => {
    getPanelRateLimitSettings.mockClear();
    updatePanelRateLimitSettings.mockClear();
    getPanelRateLimitSettings.mockResolvedValue({
      enabled: true,
      user_rpm: 240,
      heavy_rpm: 60,
      exempt_admin: true,
      public_ip_rpm: 300,
    });
    updatePanelRateLimitSettings.mockImplementation(async (payload) => payload);

    const wrapper = mountView();
    await flushPromises();

    expect(getPanelRateLimitSettings).toHaveBeenCalled();
    expect(wrapper.text()).toContain("admin.settings.panelRateLimit.title");
    expect(wrapper.text()).toContain("admin.settings.panelRateLimit.proxySafeNote");

    const userRpmInput = wrapper.find('[data-testid="panel-rate-limit-user-rpm"]');
    expect(userRpmInput.exists()).toBe(true);
    await userRpmInput.setValue("120");

    const saveButton = wrapper.find('[data-testid="panel-rate-limit-save"]');
    expect(saveButton.exists()).toBe(true);
    await saveButton.trigger("click");
    await flushPromises();

    expect(updatePanelRateLimitSettings).toHaveBeenCalledWith({
      enabled: true,
      user_rpm: 120,
      heavy_rpm: 60,
      exempt_admin: true,
      public_ip_rpm: 300,
    });
    expect(showSuccess).toHaveBeenCalled();
  });

  it("does not render legacy visible payment method controls", async () => {
    const wrapper = mountView();

    await flushPromises();
    await openPaymentTab(wrapper);

    expect(wrapper.text()).not.toContain("可见方式");
    expect(wrapper.text()).not.toContain("支付来源");
  });

  it("saves SearchApi through the existing web search provider editor", async () => {
    getWebSearchEmulationConfig.mockResolvedValue({ enabled: true, providers: [] });
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    const addProvider = wrapper.findAll("button").find(button =>
      button.text() === "admin.settings.webSearchEmulation.addProvider");
    expect(addProvider).toBeDefined();
    await addProvider!.trigger("click");
    const provider = wrapper.findAll("select").find(select => select.find('option[value="searchapi"]').exists());
    expect(provider).toBeDefined();
    await provider!.setValue("searchapi");
    await wrapper.get('input[placeholder="admin.settings.webSearchEmulation.apiKeyPlaceholder"]').setValue("fixture-search-key");
    await wrapper.get("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateWebSearchEmulationConfig).toHaveBeenCalledWith(expect.objectContaining({
      enabled: true,
      providers: [expect.objectContaining({ type: "searchapi", api_key: "fixture-search-key" })],
    }));
    wrapper.unmount();
  });

  it("does not replay stale security switches when saving another tab", async () => {
    getSettings.mockResolvedValue({
      ...baseSettingsResponse,
      step_up_enabled: false,
      session_binding_enabled: false,
    });
    const wrapper = mountView();
    await flushPromises();

    // Another admin changed these after the page loaded. Model a partial PUT.
    const current = {
      ...baseSettingsResponse,
      totp_enabled: true,
      step_up_enabled: true,
      session_binding_enabled: true,
      passkey_enabled: false,
    };
    updateSettings.mockImplementation(async (payload) => ({ ...current, ...payload }));
    await wrapper.get('input[placeholder="admin.settings.site.siteNamePlaceholder"]').setValue("First name");
    await wrapper.get("form").trigger("submit.prevent");
    await flushPromises();

    await openSecurityTab(wrapper);
    expect(wrapper.get<HTMLInputElement>('[data-testid="totp-toggle"]').element.checked).toBe(true);
    expect(wrapper.get<HTMLInputElement>('[data-testid="step-up-toggle"]').element.checked).toBe(true);
    await wrapper.get('input[placeholder="admin.settings.site.siteNamePlaceholder"]').setValue("Second name");
    await wrapper.get("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings.mock.calls.map(([payload]) => payload.site_name)).toEqual([
      "First name", "Second name",
    ]);
    for (const [payload] of updateSettings.mock.calls) {
      expect(payload).not.toHaveProperty("totp_enabled");
      expect(payload).not.toHaveProperty("step_up_enabled");
      expect(payload).not.toHaveProperty("passkey_enabled");
      expect(payload).not.toHaveProperty("session_binding_enabled");
    }
  });

  it("keeps an explicit step-up disable across verification without replaying TOTP", async () => {
    getSettings.mockResolvedValue({
      ...baseSettingsResponse,
      step_up_enabled: true,
      totp_enabled: true,
      totp_encryption_key_configured: true,
    });
    const wrapper = mountView();
    await flushPromises();
    await openSecurityTab(wrapper);
    const totp = wrapper.get('[data-testid="totp-toggle"]');
    await totp.setValue(false);
    await totp.setValue(true);
    await wrapper.get('[data-testid="step-up-toggle"]').setValue(false);
    updateSettings.mockRejectedValueOnce({ reason: "STEP_UP_REQUIRED" });
    await wrapper.get("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenCalledTimes(1);
    const prompt = wrapper.getComponent(TotpStepUpDialog).props("controller");
    expect(prompt.visible.value).toBe(true);
    prompt.onVerified();
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledTimes(2);
    for (const [payload] of updateSettings.mock.calls) {
      expect(payload.step_up_enabled).toBe(false);
      expect(payload).not.toHaveProperty("totp_enabled");
    }
  });

  it("retries explicit TOTP edits after a failed save and clears them only on success", async () => {
    getSettings.mockResolvedValue({ ...baseSettingsResponse, totp_encryption_key_configured: true });
    const wrapper = mountView();
    await flushPromises();
    await openSecurityTab(wrapper);
    await wrapper.get('[data-testid="totp-toggle"]').setValue(true);
    updateSettings.mockRejectedValueOnce(new Error("save failed"));
    for (let i = 0; i < 3; i++) {
      await wrapper.get("form").trigger("submit.prevent");
      await flushPromises();
    }
    expect(updateSettings.mock.calls.map(([payload]) => payload.totp_enabled)).toEqual([
      true, true, undefined,
    ]);
  });

  it("shows valid passkey RP configuration and persists the sign-in toggle", async () => {
    const wrapper = mountView();

    await flushPromises();
    await openSecurityTab(wrapper);

    const settings = wrapper.get('[data-testid="passkey-settings"]');
    const toggle = settings.get('[data-testid="passkey-toggle"]');
    expect(toggle.attributes("disabled")).toBeUndefined();
    expect(settings.text()).toContain("sub3.nebula-spaces.com");
    expect(settings.text()).toContain("https://sub3.nebula-spaces.com");
    expect(settings.text()).not.toContain("webauthn.enabled");

    await toggle.setValue(false);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({ passkey_enabled: false }),
    );
  });

  it("keeps the shared check-in toggle independent of unsaved captcha credentials and handles a stale revision",async()=>{
    const checkin={config:{enabled:false,newcomer_captcha:false,veteran_threshold:5,reward_policy:{enabled:true,base_mean:.13,tiers:[{min_recharge:100,mean:.16}],concentration:19,lucky_enabled:false,lucky_probability:3,lucky_min:.30}},config_valid:true,config_revision:'r1'};
    getSettings.mockResolvedValueOnce({...baseSettingsResponse,turnstile_site_key:'fixture-old',checkin});
    saveCheckinConfig.mockReset().mockRejectedValueOnce({message:'config changed'}).mockResolvedValueOnce({config:{...checkin.config,newcomer_captcha:true},config_revision:'r3'});
    reloadCheckinConfig.mockReset().mockResolvedValue({...checkin,config_revision:'r2'});
    const wrapper=mountView();await flushPromises();await openSecurityTab(wrapper);
    const toggle=()=>wrapper.get('[data-testid="settings-checkin-captcha-toggle"] input');
    const publicKey=wrapper.get('input[placeholder="0x4AAAAAAA..."]');
    await publicKey.setValue('fixture-new');expect(toggle().attributes('disabled')).toBeDefined();
    await publicKey.setValue('fixture-old');expect(toggle().attributes('disabled')).toBeUndefined();
    await toggle().setValue(true);await flushPromises();
    expect(saveCheckinConfig).toHaveBeenCalledWith({...checkin.config,newcomer_captcha:true},'r1');
    expect(wrapper.text()).toContain('config changed');expect(updateSettings).not.toHaveBeenCalled();
    await wrapper.findAll('button').find(b=>b.text()==='admin.checkin.reloadConfig')!.trigger('click');await flushPromises();
    expect(reloadCheckinConfig).toHaveBeenCalledTimes(1);
    // The checkbox test double retains its native checked property after a rejected write.
    // Dispatch the second explicit toggle event rather than relying on that stale DOM property.
    await toggle().trigger('change');await flushPromises();
    expect(saveCheckinConfig).toHaveBeenLastCalledWith({...checkin.config,newcomer_captcha:true},'r2');
    expect(updateSettings).not.toHaveBeenCalled();
  });

  it("repairs a conflicting legacy provider selection by explicitly selecting the displayed provider",async()=>{
    getSettings.mockResolvedValueOnce({...baseSettingsResponse,turnstile_enabled:true,tencent_captcha_enabled:true,tencent_captcha_app_id:'123456789'});
    const wrapper=mountView();await flushPromises();await openSecurityTab(wrapper);
    expect(wrapper.text()).toContain('admin.settings.captcha.invalidPolicy');
    await wrapper.get('[data-testid="captcha-provider-tencent"]').trigger('click');
    await wrapper.find('form').trigger('submit.prevent');await flushPromises();
    expect(updateSettings).toHaveBeenCalledWith(expect.objectContaining({captcha_scene_policy:{provider:'tencent',register:true,login:true,forgot_password:true}}));
  });

  it("人机验证切换到腾讯天御并保存四项配置", async () => {
    const wrapper = mountView();
    await flushPromises();
    await openSecurityTab(wrapper);

    const masterToggle = wrapper.get('[data-testid="captcha-scene-register"]');
    await masterToggle.setValue(true);
    // 默认选中 Turnstile
    expect(wrapper.text()).toContain("admin.settings.turnstile.siteKey");

    await wrapper.get('[data-testid="captcha-provider-tencent"]').trigger("click");
    await flushPromises();

    const card = wrapper
      .findAll(".card")
      .find((node) => node.text().includes("admin.settings.captcha.title"));
    expect(card).toBeDefined();
    expect(card!.text()).not.toContain("admin.settings.turnstile.siteKey");
    expect(card!.get('a[href="https://console.cloud.tencent.com/captcha"]').exists()).toBe(true);
    expect(card!.get('a[href="https://console.cloud.tencent.com/cam/capi"]').exists()).toBe(true);
    expect(
      card!.get('a[href="https://cloud.tencent.com/document/product/1110/36841"]').exists(),
    ).toBe(true);
    const inputs = card!.findAll("input").filter((input) => input.attributes("type") !== "checkbox");
    await inputs[0]!.setValue("123456789");
    await inputs[1]!.setValue("app-secret-value");
    await inputs[2]!.setValue("cloud-secret-id-value");
    await inputs[3]!.setValue("cloud-secret-key-value");

    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        turnstile_enabled: false,
        tencent_captcha_enabled: false,
        aliyun_captcha_enabled: false,
        captcha_scene_policy: {provider:"tencent",register:true,login:false,forgot_password:false},
        tencent_captcha_app_id: "123456789",
        tencent_captcha_app_secret_key: "app-secret-value",
        tencent_captcha_cloud_secret_id: "cloud-secret-id-value",
        tencent_captcha_cloud_secret_key: "cloud-secret-key-value",
        tencent_captcha_region: "cn",
      }),
    );
  });

  it("腾讯天御切换到国际站后保存站点并更新控制台入口", async () => {
    const wrapper = mountView();
    await flushPromises();
    await openSecurityTab(wrapper);

    await wrapper.get('[data-testid="captcha-scene-register"]').setValue(true);
    await wrapper.get('[data-testid="captcha-provider-tencent"]').trigger("click");
    await wrapper.get('[data-testid="tencent-captcha-region-intl"]').trigger("click");

    const card = wrapper
      .findAll(".card")
      .find((node) => node.text().includes("admin.settings.captcha.title"));
    expect(card).toBeDefined();
    expect(card!.get('a[href="https://console.tencentcloud.com/captcha/graphical"]').exists()).toBe(
      true,
    );
    expect(card!.get('a[href="https://console.tencentcloud.com/cam/capi"]').exists()).toBe(true);

    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        tencent_captcha_enabled: false,
        captcha_scene_policy: {provider:"tencent",register:true,login:false,forgot_password:false},
        tencent_captcha_region: "intl",
      }),
    );
  });

  it("人机验证切换到阿里云并保存配置", async () => {
    const wrapper = mountView();
    await flushPromises();
    await openSecurityTab(wrapper);

    const masterToggle = wrapper.get('[data-testid="captcha-scene-register"]');
    await masterToggle.setValue(true);

    await wrapper.get('[data-testid="captcha-provider-aliyun"]').trigger("click");
    await flushPromises();

    const card = wrapper
      .findAll(".card")
      .find((node) => node.text().includes("admin.settings.captcha.title"));
    expect(card).toBeDefined();
    expect(card!.text()).toContain("admin.settings.aliyunCaptcha.region");
    expect(card!.text()).not.toContain("admin.settings.turnstile.siteKey");
    const inputs = card!.findAll("input").filter((input) => input.attributes("type") !== "checkbox");
    await inputs[0]!.setValue("prefix-1");
    await inputs[1]!.setValue("scene-1");
    await inputs[2]!.setValue("ak-id");
    await inputs[3]!.setValue("ak-secret-value");

    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        turnstile_enabled: false,
        tencent_captcha_enabled: false,
        aliyun_captcha_enabled: false,
        captcha_scene_policy: {provider:"aliyun",register:true,login:false,forgot_password:false},
        aliyun_captcha_prefix: "prefix-1",
        aliyun_captcha_scene_id: "scene-1",
        aliyun_captcha_access_key_id: "ak-id",
        aliyun_captcha_access_key_secret: "ak-secret-value",
        aliyun_captcha_region: "cn",
      }),
    );
  });

  it("关闭人机验证总开关会同时关闭所有服务商", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      tencent_captcha_enabled: true,
      tencent_captcha_app_id: "123456789",
      tencent_captcha_app_secret_key_configured: true,
      tencent_captcha_cloud_secret_id_configured: true,
      tencent_captcha_cloud_secret_key_configured: true,
    });
    const wrapper = mountView();
    await flushPromises();
    await openSecurityTab(wrapper);

    const masterToggle = wrapper.get('[data-testid="captcha-scene-register"]');
    expect((masterToggle.element as HTMLInputElement).checked).toBe(true);
    // 加载后选中项跟随已启用的服务商
    expect(wrapper.text()).toContain("admin.settings.tencentCaptcha.appId");

    await masterToggle.setValue(false);
    await wrapper.get('[data-testid="captcha-scene-login"]').setValue(false);
    await wrapper.get('[data-testid="captcha-scene-forgot_password"]').setValue(false);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        turnstile_enabled: false,
        tencent_captcha_enabled: true,
        aliyun_captcha_enabled: false,
        captcha_scene_policy: {provider:"tencent",register:false,login:false,forgot_password:false},
      }),
    );
  });

  it("disables passkey sign-in when the RP configuration is unavailable", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      passkey_enabled: false,
      passkey_configured: false,
      passkey_rp_id: "",
      passkey_rp_origins: [],
    });
    const wrapper = mountView();

    await flushPromises();
    await openSecurityTab(wrapper);

    const settings = wrapper.get('[data-testid="passkey-settings"]');
    expect(settings.get('[data-testid="passkey-toggle"]').attributes("disabled")).toBeDefined();
    const status = settings.get('[data-testid="passkey-config-status"]');
    expect(status.text()).toContain(
      "admin.settings.security.passkeyNotConfigured",
    );
    expect(status.text()).toContain("webauthn.enabled");
    expect(status.text()).toContain("webauthn.rp_id");
    expect(status.text()).toContain("webauthn.rp_origins");
    expect(status.text()).toContain("然后重启服务");
  });

  it("loads, edits, validates, and saves forwarded client-IP headers", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      api_key_acl_trust_forwarded_ip: false,
      forwarded_client_ip_headers: ["cf-connecting-ip", "X-Real-IP"],
    });
    const wrapper = mountView();

    await flushPromises();
    await openSecurityTab(wrapper);

    const card = wrapper
      .findAll(".card")
      .find((node) => node.text().includes("admin.settings.apiKeyAcl.title"));
    expect(card).toBeDefined();
    const toggle = card!.get('input[type="checkbox"]');
    expect((toggle.element as HTMLInputElement).checked).toBe(false);
    expect(card!.find('[data-testid="forwarded-client-ip-headers-input"]').exists()).toBe(false);

    await toggle.setValue(true);
    expect(card!.findAll('[data-testid="forwarded-client-ip-header-tag"]')).toHaveLength(2);
    expect(card!.text()).toContain("Cf-Connecting-Ip");
    expect(card!.text()).toContain("X-Real-Ip");
    showError.mockClear();

    const input = card!.get('[data-testid="forwarded-client-ip-headers-input"]');
    await input.setValue("x-client-ip");
    await input.trigger("keydown", { key: "Enter" });
    await input.setValue("X-CLIENT-IP");
    await input.trigger("keydown", { key: "Enter" });
    await input.setValue("invalid header");
    await input.trigger("keydown", { key: "Enter" });
    expect(showError).toHaveBeenCalledTimes(1);
    expect(card!.findAll('[data-testid="forwarded-client-ip-header-tag"]')).toHaveLength(3);

    const realIpTag = card!
      .findAll('[data-testid="forwarded-client-ip-header-tag"]')
      .find((tag) => tag.text().includes("X-Real-Ip"));
    expect(realIpTag).toBeDefined();
    await realIpTag!.get("button").trigger("click");
    expect(card!.text()).not.toContain("X-Real-Ip");

    await toggle.setValue(false);
    expect(card!.find('[data-testid="forwarded-client-ip-headers-input"]').exists()).toBe(false);
    await toggle.setValue(true);
    expect(card!.text()).toContain("X-Client-Ip");

    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        api_key_acl_trust_forwarded_ip: true,
        forwarded_client_ip_headers: ["Cf-Connecting-Ip", "X-Client-Ip"],
      }),
    );
  });

  it("loads, validates, and saves frontend_url_allowlist under password reset settings", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      email_verify_enabled: true,
      password_reset_enabled: true,
      frontend_url: "https://main.example.com",
      frontend_url_allowlist: [
        "https://mirror.example.com",
        "https://alt.example.com/portal",
      ],
    });
    const wrapper = mountView();

    await flushPromises();
    await openSecurityTab(wrapper);

    const textarea = wrapper.get('[data-testid="frontend-url-allowlist-input"]');
    expect((textarea.element as HTMLTextAreaElement).value).toBe(
      "https://mirror.example.com\nhttps://alt.example.com/portal",
    );

    // Invalid entry blocks submit and surfaces an error
    showError.mockClear();
    updateSettings.mockClear();
    await textarea.setValue("https://mirror.example.com\nhttps://user:pass@evil.example.com");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(showError).toHaveBeenCalledTimes(1);
    expect(updateSettings).not.toHaveBeenCalled();

    // Valid entries trim trailing slashes, skip blank lines, and deduplicate
    showError.mockClear();
    await textarea.setValue(
      "  https://mirror.example.com/ \n\nhttps://mirror.example.com\nhttps://new.example.com:8443/sub/\n",
    );
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(showError).not.toHaveBeenCalled();
    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        frontend_url: "https://main.example.com",
        frontend_url_allowlist: [
          "https://mirror.example.com",
          "https://new.example.com:8443/sub",
        ],
      }),
    );
  });

  it("loads, edits, and saves recharge bonus tiers and the notice", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      payment_recharge_bonus_tiers: [
        { min_amount: 500, bonus_percent: 30 },
        { min_amount: 100, bonus_percent: 20 },
      ],
      payment_recharge_bonus_notice: "满 100 送 20%",
    });
    const wrapper = mountView();

    await flushPromises();
    await openPaymentTab(wrapper);

    // 回填按阈值升序，并渲染区间预览（首段为「不赠送」）
    let rows = wrapper.findAll('[data-testid="recharge-bonus-tier-row"]');
    expect(rows).toHaveLength(2);
    const minValue = (row: (typeof rows)[number]) =>
      (row.get('[data-testid="recharge-bonus-tier-min-input"]').element as HTMLInputElement).value;
    expect(minValue(rows[0]!)).toBe("100");
    expect(minValue(rows[1]!)).toBe("500");
    expect(wrapper.get('[data-testid="recharge-bonus-tier-preview"]').text()).toContain(
      "admin.settings.payment.rechargeBonus.previewRangeNone",
    );

    await wrapper.get('[data-testid="recharge-bonus-tier-add"]').trigger("click");
    rows = wrapper.findAll('[data-testid="recharge-bonus-tier-row"]');
    expect(rows).toHaveLength(3);
    expect(rows[2]!.find('[data-testid="recharge-bonus-tier-incomplete"]').exists()).toBe(true);

    // 与已有档位重复的阈值行内报错，改成新阈值后消失
    await rows[2]!.get('[data-testid="recharge-bonus-tier-min-input"]').setValue("100");
    await rows[2]!.get('[data-testid="recharge-bonus-tier-percent-input"]').setValue("25");
    rows = wrapper.findAll('[data-testid="recharge-bonus-tier-row"]');
    expect(rows[2]!.find('[data-testid="recharge-bonus-tier-error"]').exists()).toBe(true);
    await rows[2]!.get('[data-testid="recharge-bonus-tier-min-input"]').setValue("1000");
    rows = wrapper.findAll('[data-testid="recharge-bonus-tier-row"]');
    expect(rows[2]!.find('[data-testid="recharge-bonus-tier-error"]').exists()).toBe(false);

    // 切到折扣模式：百分比 ≥ 100 行内报错，改回 < 100 后消失
    await wrapper.get('[data-testid="recharge-bonus-mode-discount"]').trigger("click");
    rows = wrapper.findAll('[data-testid="recharge-bonus-tier-row"]');
    await rows[2]!.get('[data-testid="recharge-bonus-tier-percent-input"]').setValue("100");
    rows = wrapper.findAll('[data-testid="recharge-bonus-tier-row"]');
    expect(rows[2]!.get('[data-testid="recharge-bonus-tier-error"]').text()).toContain("invalidDiscountPercent");
    await rows[2]!.get('[data-testid="recharge-bonus-tier-percent-input"]').setValue("25");
    rows = wrapper.findAll('[data-testid="recharge-bonus-tier-row"]');
    expect(rows[2]!.find('[data-testid="recharge-bonus-tier-error"]').exists()).toBe(false);
    expect(wrapper.get('[data-testid="recharge-bonus-tier-preview"]').text()).toContain(
      "admin.settings.payment.rechargeBonus.previewRangeDiscount",
    );

    const notice = wrapper.get('[data-testid="recharge-bonus-notice-input"]');
    expect((notice.element as HTMLTextAreaElement).value).toBe("满 100 送 20%");
    await notice.setValue("**新活动**");

    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        payment_recharge_bonus_tiers: [
          { min_amount: 100, bonus_percent: 20 },
          { min_amount: 500, bonus_percent: 30 },
          { min_amount: 1000, bonus_percent: 25 },
        ],
        payment_recharge_bonus_mode: "discount",
        payment_recharge_bonus_notice: "**新活动**",
      }),
    );
  });

  it("drops incomplete recharge bonus rows and submits an empty list when cleared", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      payment_recharge_bonus_tiers: [{ min_amount: 100, bonus_percent: 20 }],
    });
    const wrapper = mountView();

    await flushPromises();
    await openPaymentTab(wrapper);

    await wrapper.get('[data-testid="recharge-bonus-tier-remove"]').trigger("click");
    await wrapper.get('[data-testid="recharge-bonus-tier-add"]').trigger("click");
    expect(wrapper.findAll('[data-testid="recharge-bonus-tier-row"]')).toHaveLength(1);

    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({ payment_recharge_bonus_tiers: [] }),
    );
  });

  it("links payment guidance to README sections instead of removed payment docs", async () => {
    const wrapper = mountView();

    await flushPromises();
    await openPaymentTab(wrapper);

    const paymentLinks = wrapper
      .findAll("a")
      .filter((node) =>
        ["查看支付配置说明", "查看支持的支付方式"].includes(node.text()),
      );

    expect(paymentLinks).toHaveLength(2);
    expect(paymentLinks[0]?.attributes("href")).toBe(
      "https://github.com/Wei-Shaw/sub2api/blob/main/docs/PAYMENT_CN.md",
    );
    expect(paymentLinks[1]?.attributes("href")).toBe(
      "https://github.com/Wei-Shaw/sub2api/blob/main/docs/PAYMENT_CN.md#支持的支付方式",
    );
    for (const link of paymentLinks) {
      expect(link.attributes("href")).toContain("docs/PAYMENT");
    }
  });

  it("does not submit legacy visible payment method settings", async () => {
    const wrapper = mountView();

    await flushPromises();
    await openPaymentTab(wrapper);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledTimes(1);
    const payload = updateSettings.mock.calls[0]?.[0];
    expect(payload).not.toHaveProperty("payment_visible_method_alipay_source");
    expect(payload).not.toHaveProperty("payment_visible_method_wxpay_source");
    expect(payload).not.toHaveProperty("payment_visible_method_alipay_enabled");
    expect(payload).not.toHaveProperty("payment_visible_method_wxpay_enabled");
  });

  it("关闭邮箱验证时仍可配置找回密码和 SMTP 并保存", async () => {
    const wrapper = mountView();
    await flushPromises();
    await openSecurityTab(wrapper);

    const smtpTitle = "admin.settings.smtp.title";
    const frontendUrl = "admin.settings.registration.frontendUrl";
    expect(wrapper.text()).toContain(smtpTitle);
    expect(wrapper.text()).toContain("admin.settings.testEmail.title");
    expect(wrapper.findAll(`input[placeholder="${frontendUrl}Placeholder"]`)).toHaveLength(1);
    expect(wrapper.find('[data-testid="frontend-url-allowlist-input"]').exists()).toBe(false);

    await toggleByLabel(wrapper, "admin.settings.registration.passwordReset").setValue(true);
    expect(wrapper.text()).toContain(smtpTitle);
    expect(wrapper.text()).toContain("admin.settings.testEmail.title");
    expect(wrapper.findAll(`input[placeholder="${frontendUrl}Placeholder"]`)).toHaveLength(1);
    expect(wrapper.find('[data-testid="frontend-url-allowlist-input"]').exists()).toBe(true);

    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings.mock.calls[0]?.[0]).toMatchObject({
      email_verify_enabled: false,
      password_reset_enabled: true,
    });
  });

  it("可关闭充值成功通知并保存", async () => {
    const wrapper = mountView();
    await flushPromises();

    const toggle = toggleByLabel(wrapper, "admin.settings.balanceRechargeNotify.enabled");
    expect((toggle.element as HTMLInputElement).checked).toBe(true);
    await toggle.setValue(false);

    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings.mock.calls[0]?.[0]).toMatchObject({
      balance_recharge_notify_enabled: false,
      subscription_expiry_notify_enabled: true,
    });
  });

  it("订阅开通通知可独立开启并保存", async () => {
    const wrapper = mountView();
    await flushPromises();
    const purchaseToggle = toggleByLabel(wrapper, "admin.settings.subscriptionPurchaseNotify.enabled");
    expect((purchaseToggle.element as HTMLInputElement).checked).toBe(false);
    await purchaseToggle.setValue(true);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings.mock.calls[0]?.[0]).toMatchObject({
      balance_recharge_notify_enabled: true,
      subscription_purchase_notify_enabled: true,
      subscription_expiry_notify_enabled: true,
    });
  });

  it("submits the admin recharge affiliate rebate setting", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      affiliate_enabled: true,
      affiliate_admin_recharge_enabled: true,
    });

    const wrapper = mountView();

    await flushPromises();
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledTimes(1);
    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        affiliate_admin_recharge_enabled: true,
      }),
    );
  });

  it("submits Anthropic cache TTL injection gateway setting", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      enable_anthropic_cache_ttl_1h_injection: true,
    });

    const wrapper = mountView();

    await flushPromises();
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledTimes(1);
    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        enable_anthropic_cache_ttl_1h_injection: true,
      }),
    );
  });

  it("submits message cache_control rewrite gateway setting", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      rewrite_message_cache_control: true,
    });

    const wrapper = mountView();

    await flushPromises();
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledTimes(1);
    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        rewrite_message_cache_control: true,
      }),
    );
  });

  it("submits Claude OAuth system prompt injection gateway settings", async () => {
    const blocks = `[{"type":"text","text":"custom block","cache_control":true}]`;
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      enable_claude_oauth_system_prompt_injection: false,
      claude_oauth_system_prompt_blocks: blocks,
    });

    const wrapper = mountView();

    await flushPromises();
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledTimes(1);
    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        enable_claude_oauth_system_prompt_injection: false,
      }),
    );
    const payload = updateSettings.mock.calls[0][0] as {
      claude_oauth_system_prompt_blocks: string;
    };
    expect(JSON.parse(payload.claude_oauth_system_prompt_blocks)).toEqual([
      {
        enabled: true,
        type: "text",
        text: "custom block",
        cache_control: {
          type: "ephemeral",
          ttl: "5m",
        },
      },
    ]);
  });

  it("submits Antigravity user agent version gateway setting", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      antigravity_user_agent_version: "1.23.2",
    });

    const wrapper = mountView();

    await flushPromises();
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledTimes(1);
    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        antigravity_user_agent_version: "1.23.2",
      }),
    );
  });

  it("updates provider enablement immediately and reloads providers", async () => {
    const provider = {
      id: 7,
      provider_key: "alipay",
      name: "Official Alipay",
      config: {},
      supported_types: ["alipay"],
      enabled: false,
      payment_mode: "",
      refund_enabled: false,
      allow_user_refund: false,
      limits: "",
      sort_order: 0,
    };
    getProviders.mockReset();
    getProviders
      .mockResolvedValueOnce({ data: [provider] })
      .mockResolvedValueOnce({ data: [{ ...provider, enabled: true }] });
    updateProvider.mockResolvedValue({ data: { ...provider, enabled: true } });

    const PaymentProviderListStub = defineComponent({
      emits: ["toggleField"],
      setup(_, { emit }) {
        return () =>
          h(
            "button",
            {
              class: "provider-toggle-stub",
              onClick: () => emit("toggleField", provider, "enabled"),
            },
            "toggle provider",
          );
      },
    });

    const wrapper = mount(SettingsView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub,
          Select: SelectStub,
          Toggle: ToggleStub,
          Icon: true,
          ConfirmDialog: true,
          PaymentProviderList: PaymentProviderListStub,
          PaymentProviderDialog: true,
          GroupBadge: true,
          GroupOptionItem: true,
          ProxySelector: true,
          ImageUpload: ImageUploadStub,
          BackupSettings: true,
          ForkEmailSignupFilterSettings: true,
          UserAccountBlockSettings: true,
        EmailTemplateEditor: true,
        },
      },
    });

    await flushPromises();
    await openPaymentTab(wrapper);
    await wrapper.get(".provider-toggle-stub").trigger("click");
    await flushPromises();

    expect(updateProvider).toHaveBeenCalledWith(7, { enabled: true });
    expect(getProviders).toHaveBeenCalledTimes(2);
  });

  it("renders advanced scheduler copy as local experimental gateway policy", async () => {
    const wrapper = mountView();

    await flushPromises();

    expect(wrapper.text()).toContain("OpenAI 实验调度策略");
    expect(wrapper.text()).toContain(
      "默认关闭。开启后仅影响本网关在 OpenAI 账号间的实验性调度选择逻辑",
    );
    expect(wrapper.text()).not.toContain("OpenAI 高级调度器");
  });

  it("summarizes target and other-model actions, then switches to all models", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      openai_fast_policy_settings: {
        rules: [
          {
            service_tier: "all",
            action: "filter",
            scope: "all",
            model_whitelist: ["gpt-5.6-sol"],
            fallback_action: "pass",
          },
        ],
      },
    });
    const wrapper = mountView();

    await flushPromises();
    await openGatewayTab(wrapper);

    const summary = wrapper.get('[data-testid="openai-fast-policy-summary-0"]');
    expect(summary.text()).toContain("目标模型");
    expect(summary.text()).toContain("过滤");
    expect(summary.text()).toContain("其他模型");
    expect(summary.text()).toContain("透传");

    await wrapper
      .get(
        '[role="group"][aria-labelledby="openai-fast-policy-models-label-0"] input[type="text"]',
      )
      .setValue("");
    expect(summary.text()).toContain("全部模型");
    expect(summary.text()).toContain("过滤");
    expect(summary.text()).not.toContain("其他模型");
    expect(summary.text()).not.toContain("透传");
  });

  it("keeps unread gateway defaults out of the save path without blocking other cards", async () => {
    getOverloadCooldownSettings.mockRejectedValueOnce(new Error("offline"));
    getRateLimit429CooldownSettings.mockRejectedValueOnce(new Error("offline"));
    getStreamTimeoutSettings.mockRejectedValueOnce(new Error("offline"));
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    for (const id of ["overload", "rate", "timeout"]) {
      expect(wrapper.get('[data-testid="' + id + '-unread"]').text()).toContain("failureRules.readFailed");
      expect(wrapper.get("#rule-" + id).element.closest(".card")?.querySelector("button")).toBeNull();
    }
    expect(wrapper.get('[data-testid="upstream-balance-auto-pause-toggle"]').isVisible()).toBe(true);
    expect(getSettings).toHaveBeenCalledTimes(1);
    expect(updateSettings).not.toHaveBeenCalled();
  });

  it("loads and saves upstream billing probe settings from the gateway tab", async () => {
    getUpstreamBillingProbeSettings.mockResolvedValueOnce({
      enabled: false,
      interval_minutes: 45,
    });

    const wrapper = mountView();

    await flushPromises();
    await openGatewayTab(wrapper);

    const card = wrapper.get('[data-testid="upstream-billing-probe-settings"]');
    expect(card.isVisible()).toBe(true);
    expect(card.text()).toContain("上游倍率自动探测");
    expect(
      (card.get('[data-testid="upstream-billing-probe-enabled"]').element as HTMLInputElement)
        .checked,
    ).toBe(false);
    expect(card.find('[data-testid="upstream-billing-probe-interval"]').exists()).toBe(false);

    await card.get('[data-testid="upstream-billing-probe-enabled"]').setValue(true);
    await card.get('[data-testid="upstream-billing-probe-interval"]').setValue(60);
    await card.get('[data-testid="upstream-billing-probe-save"]').trigger("click");
    await flushPromises();

    expect(updateUpstreamBillingProbeSettings).toHaveBeenCalledWith({
      enabled: true,
      schedule_mode: "interval",
      interval_minutes: 60,
    });
    expect(showSuccess).toHaveBeenCalledWith("上游倍率自动探测设置已保存");
  });

  it("switches from a cleared custom interval to fixed morning/evening rounds", async () => {
    getUpstreamBillingProbeSettings.mockResolvedValueOnce({ enabled: true, interval_minutes: 45, schedule_mode: "interval" });
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    const card = wrapper.get('[data-testid="upstream-billing-probe-settings"]');
    await card.get('[data-testid="upstream-billing-probe-interval"]').setValue("");
    await card.get("#upstream-billing-schedule").setValue("twice_daily");
    expect(card.text()).toContain("06:00");
    expect(card.find('[data-testid="upstream-billing-probe-interval"]').exists()).toBe(false);
    updateUpstreamBillingProbeSettings.mockRejectedValueOnce(new Error("fixture failure"));
    await card.get('[data-testid="upstream-billing-probe-save"]').trigger("click");
    await flushPromises();
    expect(showError).toHaveBeenCalled();
    expect((card.get("#upstream-billing-schedule").element as HTMLSelectElement).value).toBe("twice_daily");
    await card.get('[data-testid="upstream-billing-probe-save"]').trigger("click");
    await flushPromises();
    expect(updateUpstreamBillingProbeSettings).toHaveBeenLastCalledWith({ enabled: true, schedule_mode: "twice_daily", interval_minutes: 720 });
    await card.get("#upstream-billing-schedule").setValue("interval");
    expect(card.get('[data-testid="upstream-billing-probe-interval"]').isVisible()).toBe(true);
  });

  it("loads and saves configurable Grok cross-client model mapping", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      grok_default_text_model: "grok-4.1-fast",
      grok_cross_client_model_map_enabled: true,
    });
    const wrapper = mountView();

    await flushPromises();
    await openGatewayTab(wrapper);

    const modelInput = wrapper.get('[data-testid="grok-default-text-model"]');
    const mappingToggle = wrapper.get(
      '[data-testid="grok-cross-client-model-map-toggle"]',
    );
    expect((modelInput.element as HTMLInputElement).value).toBe("grok-4.1-fast");
    expect((mappingToggle.element as HTMLInputElement).checked).toBe(true);

    await modelInput.setValue("grok-custom-text");
    await mappingToggle.setValue(false);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    const payload = updateSettings.mock.calls.at(-1)?.[0] as Record<string, unknown>;
    expect(payload.grok_default_text_model).toBe("grok-custom-text");
    expect(payload.grok_cross_client_model_map_enabled).toBe(false);
  });

  it("loads and saves charged-failure conversation settings and disables inputs when off", async () => {
    const settings = { ...baseSettingsResponse.upstream_charged_failure, enabled: false };
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, upstream_charged_failure: settings });
    updateSettings.mockImplementation(async (payload) => ({ ...baseSettingsResponse, ...payload }));
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    const toggle = wrapper.get<HTMLInputElement>('[data-testid="upstream-charged-failure-toggle"]');
    const first = wrapper.get<HTMLInputElement>('[data-testid="charged-failure-rate_limit_first_wait_seconds"]');
    expect(toggle.element.checked).toBe(false);
    expect(first.element.closest("fieldset")?.disabled).toBe(true);
    await toggle.setValue(true);
    expect(first.element.closest("fieldset")?.disabled).toBe(false);
    await first.setValue(12);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenCalledWith(expect.objectContaining({
      upstream_charged_failure: { ...settings, enabled: true, rate_limit_first_wait_seconds: 12 },
    }));
    wrapper.unmount();
  });

  it("loads and saves the upstream balance auto-pause switch and reloads the persisted value", async () => {
    let enabled = false;
    getSettings.mockImplementation(async () => ({
      ...baseSettingsResponse,
      upstream_balance_auto_pause_enabled: enabled,
      upstream_failure_rules: { openai_403: { mode: "escalate", revision: 5, threshold: 3, window_minutes: 180, pause_minutes: 10 } },
    }));
    updateSettings.mockImplementation(async (payload) => {
      enabled = payload.upstream_balance_auto_pause_enabled;
      return { ...baseSettingsResponse, ...payload };
    });
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);

    expect(wrapper.text()).toContain("admin.settings.gatewayForwarding.upstreamBalanceAutoPause");
    const toggle = wrapper.get<HTMLInputElement>('[data-testid="upstream-balance-auto-pause-toggle"]');
    expect(toggle.isVisible()).toBe(true);
    expect(toggle.element.checked).toBe(false);
    await toggle.setValue(true);
    expect(wrapper.get(".settings-save-dock button").attributes("type")).toBe("submit");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenCalledWith(expect.objectContaining({ upstream_balance_auto_pause_enabled: true }));
    expect(updateSettings.mock.calls[0][0]).not.toHaveProperty("upstream_failure_rules");

    await toggle.setValue(false);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenLastCalledWith(expect.objectContaining({ upstream_balance_auto_pause_enabled: false }));
    expect(updateSettings).toHaveBeenCalledTimes(2);

    wrapper.unmount();
    const reloaded = mountView();
    await flushPromises();
    await openGatewayTab(reloaded);
    expect(reloaded.get<HTMLInputElement>('[data-testid="upstream-balance-auto-pause-toggle"]').element.checked).toBe(false);
  });

  it("uses a 24-hour fallback and preserves a loaded legacy block duration without rewriting it", async () => {
    const fallback = mountView();
    await flushPromises();
    const fallbackCard = fallback.getComponent({ name: "UserAccountBlockSettings" });
    expect(fallbackCard.props("modelValue")).toBe(24);
    expect(fallbackCard.props("savedDuration")).toBe(24);
    fallback.unmount();

    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, user_account_block_duration_hours: 12 });
    const wrapper = mountView();
    await flushPromises();
    const card = wrapper.getComponent({ name: "UserAccountBlockSettings" });
    expect(card.props("modelValue")).toBe(12);
    expect(card.props("savedDuration")).toBe(12);
    updateSettings.mockResolvedValueOnce({ ...baseSettingsResponse, user_account_block_duration_hours: 12 });
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings.mock.calls.at(-1)?.[0]).not.toHaveProperty("user_account_block_duration_hours");
  });

  it("passes in-flight states and keeps the server-confirmed duration when a later save step fails", async () => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, user_account_block_duration_hours: 12 });
    const wrapper = mountView();
    await flushPromises();
    const card = wrapper.getComponent({ name: "UserAccountBlockSettings" });
    card.vm.$emit("update:modelValue", 168);
    await flushPromises();
    expect(card.props("modelValue")).toBe(168);
    expect(card.props("savedDuration")).toBe(12);
    let finish!: (value: typeof baseSettingsResponse & { user_account_block_duration_hours: number }) => void;
    updateSettings.mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
    fetchPublicSettings.mockRejectedValueOnce(new Error("later refresh failed"));
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(card.props("saving")).toBe(true);
    expect(updateSettings).toHaveBeenLastCalledWith(expect.objectContaining({ user_account_block_duration_hours: 168 }));
    finish({ ...baseSettingsResponse, user_account_block_duration_hours: 168 });
    await flushPromises();
    expect(card.props("saving")).toBe(false);
    expect(card.props("modelValue")).toBe(168);
    expect(card.props("savedDuration")).toBe(168);

    card.vm.$emit("update:modelValue", 24);
    await flushPromises();
    updateSettings.mockRejectedValueOnce(new Error("main save unconfirmed"));
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(card.props("modelValue")).toBe(24);
    expect(card.props("savedDuration")).toBe(168);
  });

  it("passes a settings read failure to the account block card", async () => {
    getSettings.mockRejectedValueOnce(new Error("settings unavailable"));
    const wrapper = mountView();
    await flushPromises();
    expect(wrapper.getComponent({ name: "UserAccountBlockSettings" }).props("loadFailed")).toBe(true);
  });

  it("does not save when loading the upstream balance auto-pause setting fails", async () => {
    getSettings.mockRejectedValueOnce(new Error("test settings unavailable"));
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);

    expect(wrapper.get(".settings-save-dock button").attributes("disabled")).toBeDefined();
    expect(wrapper.get('[data-testid="upstream-balance-auto-pause-toggle"]').attributes("disabled")).toBeDefined();
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(showError).toHaveBeenCalled();
    expect(updateSettings).not.toHaveBeenCalled();
    expect(showSuccess).not.toHaveBeenCalled();
  });

  it("reports an upstream balance auto-pause save failure through existing feedback", async () => {
    updateSettings.mockRejectedValueOnce(new Error("test save failed"));
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    await wrapper.get('[data-testid="upstream-balance-auto-pause-toggle"]').setValue(false);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenCalledWith(expect.objectContaining({ upstream_balance_auto_pause_enabled: false }));
    expect(showError).toHaveBeenCalled();
    expect(showSuccess).not.toHaveBeenCalled();
  });

  it("loads and saves the Gemini response limit in MiB including zero", async () => {
    getSettings.mockResolvedValueOnce({ ...baseSettingsResponse, gemini_image_response_read_max_mib: 285 });
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    const input = wrapper.get<HTMLInputElement>('[data-testid="gemini-image-response-limit"]');
    expect(input.element.value).toBe("285");
    for (const value of [0, 216]) {
      await input.setValue(String(value));
      await wrapper.get("form").trigger("submit");
      await flushPromises();
      expect(updateSettings.mock.lastCall?.[0]).toHaveProperty("gemini_image_response_read_max_mib", value);
    }
    wrapper.unmount();
  });

  it("keeps stream diagnostics in System Settings and only sends explicit changes", async () => {
    const now = 1_800_000_000_000;
    const week = 168 * 3600 * 1000;
    let until = 0;
    const response = () => ({
      ...baseSettingsResponse,
      ops_monitoring_enabled: true,
      openai_stream_diagnostics_until: until,
      openai_stream_diagnostics_server_time: now,
    });
    getSettings.mockImplementation(async () => response());
    updateSettings.mockImplementation(async payload => {
      if (payload.openai_stream_diagnostics_enabled !== undefined) {
        until = payload.openai_stream_diagnostics_enabled ? now + week : 0;
      }
      return response();
    });
    const wrapper = mountView();
    try {
      await flushPromises();
      const tabs = wrapper.findAll('[role="tab"]').map(tab => tab.attributes("id"));
      expect(tabs[tabs.indexOf("settings-tab-features") + 1]).toBe("settings-tab-diagnostics");
      await wrapper.get("#settings-tab-diagnostics").trigger("click");
      const toggle = wrapper.get<HTMLInputElement>('[data-testid="stream-diagnostics-toggle"]');
      expect(toggle.element.checked).toBe(false);
      expect(toggle.element.disabled).toBe(false);
      for (const next of [true, false]) {
        await toggle.setValue(next);
        await wrapper.get("form").trigger("submit.prevent");
        await flushPromises();
        const payload = updateSettings.mock.lastCall?.[0];
        expect(payload.openai_stream_diagnostics_enabled).toBe(next);
        expect(payload).not.toHaveProperty("openai_stream_diagnostics_until");
        expect(payload).not.toHaveProperty("openai_stream_diagnostics_server_time");
        expect(toggle.element.checked).toBe(next);
        expect(wrapper.text().includes("admin.settings.diagnostics.until")).toBe(next);
        await wrapper.get("#settings-tab-general").trigger("click");
        await wrapper.get("form").trigger("submit.prevent");
        await flushPromises();
        expect(updateSettings.mock.lastCall?.[0]).not.toHaveProperty("openai_stream_diagnostics_enabled");
        await wrapper.get("#settings-tab-diagnostics").trigger("click");
      }
    } finally {
      wrapper.unmount();
    }
  });

  it("blocks unsupported diagnostics and lets an admin stop an existing window when monitoring is off", async () => {
    for (const [until, disabled] of [[undefined, true], [0, true], [6000, false]] as const) {
      getSettings.mockResolvedValue({
        ...baseSettingsResponse,
        ops_monitoring_enabled: false,
        openai_stream_diagnostics_until: until,
        openai_stream_diagnostics_server_time: 1000,
      });
      const wrapper = mountView();
      try {
        await flushPromises();
        await wrapper.get("#settings-tab-diagnostics").trigger("click");
        const toggle = wrapper.get<HTMLInputElement>('[data-testid="stream-diagnostics-toggle"]');
        expect(toggle.element.disabled).toBe(disabled);
        expect(toggle.element.checked).toBe(Boolean(until));
      } finally {
        wrapper.unmount();
      }
    }
  });

  it("reflects server expiry without sending a settings request", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    getSettings.mockResolvedValue({
      ...baseSettingsResponse,
      openai_stream_diagnostics_until: 1235000,
      openai_stream_diagnostics_server_time: 1234000,
    });
    const wrapper = mountView();
    try {
      await flushPromises();
      await wrapper.get("#settings-tab-diagnostics").trigger("click");
      const toggle = wrapper.get<HTMLInputElement>('[data-testid="stream-diagnostics-toggle"]');
      expect(toggle.element.checked).toBe(true);
      await vi.advanceTimersByTimeAsync(1000);
      expect(toggle.element.checked).toBe(false);
      expect(wrapper.text()).not.toContain("admin.settings.diagnostics.until");
      expect(getSettings).toHaveBeenCalledTimes(1);
      expect(updateSettings).not.toHaveBeenCalled();
    } finally {
      wrapper.unmount();
      vi.useRealTimers();
    }
  });

  it("saves and reloads the shared history switch independently of TPM recovery", async () => {
    let enabled = false;
    getSettings.mockImplementation(async () => ({
      ...baseSettingsResponse,
      openai_responses_history_failover_enabled: enabled,
    }));
    updateSettings.mockImplementation(async (payload) => {
      enabled = payload.openai_responses_history_failover_enabled;
      return { ...baseSettingsResponse, ...payload };
    });
    const selector = '[data-testid="openai-responses-history-failover-toggle"]';
    for (const next of [true, false]) {
      const wrapper = mountView();
      await flushPromises();
      await openGatewayTab(wrapper);
      const toggle = wrapper.get<HTMLInputElement>(selector);
      const details = wrapper.get<HTMLDetailsElement>('[data-testid="responses-history-details"]');
      expect(details.element.open).toBe(false);
      expect(details.get("summary").text()).toContain("openaiResponsesHistoryFailoverHint");
      details.get<HTMLElement>("summary").element.click();
      expect(details.element.open).toBe(true);
      expect(details.text()).toContain("historyEncrypted");
      expect(details.text()).toContain("historyCompaction");
      details.get<HTMLElement>("summary").element.click();
      expect(details.element.open).toBe(false);
      expect(toggle.element.checked).toBe(!next);
      expect(toggle.attributes("disabled")).toBeUndefined();
      await toggle.setValue(next);
      await wrapper.find("form").trigger("submit.prevent");
      await flushPromises();
      expect(updateSettings).toHaveBeenLastCalledWith(expect.objectContaining({
        openai_responses_history_failover_enabled: next,
        openai_native_tpm_stream_recovery_enabled: true,
      }));
      expect(toggle.element.checked).toBe(next);
      wrapper.unmount();
    }
    const reloaded = mountView();
    await flushPromises();
    await openGatewayTab(reloaded);
    expect(reloaded.get<HTMLInputElement>(selector).element.checked).toBe(false);
    reloaded.unmount();
  });

  it("omits the history switch for older servers", async () => {
    const { openai_responses_history_failover_enabled: _missing, ...legacy } = baseSettingsResponse;
    getSettings.mockResolvedValueOnce(legacy);
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    expect(wrapper.get('[data-testid="openai-responses-history-failover-toggle"]').attributes("disabled")).toBeDefined();
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings.mock.lastCall?.[0]).not.toHaveProperty("openai_responses_history_failover_enabled");
    wrapper.unmount();
  });

  it("shows the actual history switch value when the server contradicts the save", async () => {
    updateSettings.mockResolvedValueOnce({ ...baseSettingsResponse });
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    const toggle = wrapper.get<HTMLInputElement>('[data-testid="openai-responses-history-failover-toggle"]');
    await toggle.setValue(true);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(toggle.element.checked).toBe(false);
    expect(wrapper.text()).toContain("admin.settings.gatewayForwarding.openaiResponsesHistoryFailoverUnconfirmed");
    expect(showSuccess).not.toHaveBeenCalled();
    wrapper.unmount();
  });

  it("marks the history switch as unconfirmed when saving fails", async () => {
    updateSettings.mockRejectedValueOnce(new Error("save failed"));
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    await wrapper.get<HTMLInputElement>('[data-testid="openai-responses-history-failover-toggle"]').setValue(true);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(wrapper.text()).toContain("admin.settings.gatewayForwarding.openaiResponsesHistoryFailoverUnconfirmed");
    expect(showError).toHaveBeenCalled();
    expect(showSuccess).not.toHaveBeenCalled();
    wrapper.unmount();
  });

  it("persists the native TPM recovery toggle and displays actual values after reload", async () => {
    let enabled = false;
    getSettings.mockImplementation(async () => ({
      ...baseSettingsResponse,
      openai_native_tpm_stream_recovery_enabled: enabled,
    }));
    updateSettings.mockImplementation(async (payload) => {
      enabled = payload.openai_native_tpm_stream_recovery_enabled;
      return { ...baseSettingsResponse, ...payload };
    });
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    const toggle = wrapper.get<HTMLInputElement>('[data-testid="openai-native-tpm-recovery-toggle"]');
    expect(toggle.element.checked).toBe(false);
    expect(toggle.attributes("disabled")).toBeUndefined();
    await toggle.setValue(true);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenLastCalledWith(expect.objectContaining({ openai_native_tpm_stream_recovery_enabled: true }));
    await toggle.setValue(false);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenLastCalledWith(expect.objectContaining({ openai_native_tpm_stream_recovery_enabled: false }));
    wrapper.unmount();
    const reloaded = mountView();
    await flushPromises();
    await openGatewayTab(reloaded);
    expect(reloaded.get<HTMLInputElement>('[data-testid="openai-native-tpm-recovery-toggle"]').element.checked).toBe(false);
  });

  it("omits the toggle when connected to an older server", async () => {
    const { openai_native_tpm_stream_recovery_enabled: _missing, ...legacy } = baseSettingsResponse;
    getSettings.mockResolvedValueOnce(legacy);
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    expect(wrapper.get('[data-testid="openai-native-tpm-recovery-toggle"]').attributes("disabled")).toBeDefined();
    expect(wrapper.text()).toContain("admin.settings.gatewayForwarding.openaiNativeTPMRecoveryUnsupported");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings.mock.calls.at(-1)?.[0]).not.toHaveProperty("openai_native_tpm_stream_recovery_enabled");
  });

  it("does not claim recovery-toggle save success after a failed save", async () => {
    updateSettings.mockRejectedValueOnce(new Error("test save failed"));
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);
    await wrapper.get('[data-testid="openai-native-tpm-recovery-toggle"]').setValue(false);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(wrapper.text()).toContain("admin.settings.gatewayForwarding.openaiNativeTPMRecoveryUnconfirmed");
    expect(showError).toHaveBeenCalled();
    expect(showSuccess).not.toHaveBeenCalled();
  });

  it("has the agreed upstream balance auto-pause description in both languages", () => {
    expect(zhSettings.settings.gatewayForwarding.upstreamBalanceAutoPause).toBe("上游余额耗尽自动暂停调度");
    expect(zhSettings.settings.gatewayForwarding.upstreamBalanceAutoPauseHint).toBe("开启后，仅当上游明确返回余额已耗尽时，池模式 API Key 账号临时暂停调度10分钟。到期重新参与调度，仍报余额耗尽则再次暂停。普通403/429和单次预扣不足不触发。已有自定义规则优先，关闭不解除已生效的暂停。");
    expect(enSettings.settings.gatewayForwarding.upstreamBalanceAutoPauseHint).toContain("10 minutes");
    expect(enSettings.settings.gatewayForwarding.upstreamBalanceAutoPauseHint).toContain("single pre-charge");
    expect(enSettings.settings.gatewayForwarding.upstreamBalanceAutoPauseHint).toContain("does not lift existing pauses");
  });

  it("loads and saves the OpenAI Responses first-token metric mode", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      openai_ttft_mode: "visible",
    });
    const wrapper = mountView();

    await flushPromises();
    await openGatewayTab(wrapper);

    const modeSelect = wrapper.get('[data-testid="openai-ttft-mode"]');
    expect((modeSelect.element as HTMLSelectElement).value).toBe("visible");

    await modeSelect.setValue("semantic");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    const payload = updateSettings.mock.calls.at(-1)?.[0] as Record<string, unknown>;
    expect(payload.openai_ttft_mode).toBe("semantic");
  });

  it("loads and saves the default WS mode for new OpenAI accounts", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      openai_ws_new_account_default_mode: "http_bridge",
    });
    const wrapper = mountView();
    await flushPromises();
    await openGatewayTab(wrapper);

    const modeSelect = wrapper.get<HTMLSelectElement>('[data-testid="openai-ws-new-account-default-mode"]');
    expect(modeSelect.element.value).toBe("http_bridge");
    await modeSelect.setValue("passthrough");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings.mock.lastCall?.[0]).toHaveProperty("openai_ws_new_account_default_mode", "passthrough");
    expect(modeSelect.element.value).toBe("passthrough");
  });

  it("loads fail-safe-off Ollama Cloud usage refresh settings and saves an explicit opt-in", async () => {
    const wrapper = mountView();

    await flushPromises();
    await openGatewayTab(wrapper);

    const card = wrapper.get('[data-testid="ollama-cloud-usage-global-settings"]');
    expect(card.isVisible()).toBe(true);
    expect(
      (card.get('[data-testid="ollama-cloud-usage-global-enabled"]').element as HTMLInputElement)
        .checked,
    ).toBe(false);
    expect(card.find('[data-testid="ollama-cloud-usage-global-interval"]').exists()).toBe(false);

    await card.get('[data-testid="ollama-cloud-usage-global-enabled"]').setValue(true);
    await card.get('[data-testid="ollama-cloud-usage-global-debounce"]').setValue(3);
    await card.get('[data-testid="ollama-cloud-usage-global-interval"]').setValue(90);
    await card.get('[data-testid="ollama-cloud-usage-global-save"]').trigger("click");
    await flushPromises();

    expect(updateOllamaCloudUsageSettings).toHaveBeenCalledWith({
      enabled: true,
      interval_minutes: 90,
      debounce_minutes: 3,
    });
  });

  it.each([false, true])("clears the OAuth rate without losing zero (weighted=%s)", async (weighted) => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      openai_low_upstream_rate_priority_enabled: !weighted,
      openai_advanced_scheduler_enabled: weighted,
      openai_oauth_scheduling_rate_multiplier: 0.7,
    });
    const wrapper = mountView();
    await flushPromises();
    const input = wrapper.get('[data-testid="openai-oauth-scheduling-rate-multiplier"]');
    expect(input.attributes("required")).toBeUndefined();
    await input.setValue("");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenLastCalledWith(expect.objectContaining({
      openai_oauth_scheduling_rate_multiplier: null,
    }));
    await input.setValue("0");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenLastCalledWith(expect.objectContaining({
      openai_oauth_scheduling_rate_multiplier: 0,
    }));
    updateSettings.mockClear();
    await input.setValue("-1");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).not.toHaveBeenCalled();
    expect(showError).toHaveBeenCalledWith("OAuth 调度参考倍率必须是非负数字，或留空以使用账号倍率。");
  });

  it("loads and preserves an explicitly cleared OAuth rate", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      openai_advanced_scheduler_enabled: true,
      openai_oauth_scheduling_rate_multiplier: null,
    });
    const wrapper = mountView();
    await flushPromises();
    const input = wrapper.get<HTMLInputElement>('[data-testid="openai-oauth-scheduling-rate-multiplier"]');
    expect(input.element.value).toBe("");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();
    expect(updateSettings).toHaveBeenCalledWith(expect.objectContaining({
      openai_oauth_scheduling_rate_multiplier: null,
    }));
  });

  it("places and explains rate controls for both scheduling modes", async () => {
    const wrapper = mountView();

    await flushPromises();
    expect(
      wrapper.find('[data-testid="openai-oauth-scheduling-rate-multiplier"]').exists(),
    ).toBe(false);

    const lowRateToggle = wrapper.get('[data-testid="openai-low-rate-priority-toggle"]');
    await lowRateToggle.setValue(true);
    const priorityModeText = wrapper.text();
    expect(priorityModeText).toContain(
      "OAuth 账号按此参考倍率参与低倍率优先排序；留空时使用各自的账号倍率。",
    );
    expect(priorityModeText.indexOf("低倍率优先")).toBeLessThan(
      priorityModeText.indexOf("OAuth 调度参考倍率"),
    );
    expect(priorityModeText.indexOf("OAuth 调度参考倍率")).toBeLessThan(
      priorityModeText.indexOf("OpenAI 实验调度策略"),
    );

    const oauthRateInput = wrapper.get(
      '[data-testid="openai-oauth-scheduling-rate-multiplier"]',
    );
    await oauthRateInput.setValue("0.05");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        openai_low_upstream_rate_priority_enabled: true,
        openai_oauth_scheduling_rate_multiplier: 0.05,
      }),
    );

    await wrapper
      .get('[data-testid="openai-advanced-scheduler-toggle"]')
      .setValue(true);
    expect(
      wrapper.find('[data-testid="openai-low-rate-priority-toggle"]').exists(),
    ).toBe(false);
    expect(
      wrapper.find('[data-testid="openai-oauth-scheduling-rate-multiplier"]').exists(),
    ).toBe(true);
    const weightedModeText = wrapper.text();
    expect(weightedModeText).toContain(
      "计算“计费倍率”得分时，OAuth 账号使用此参考倍率；留空时使用各自的账号倍率。",
    );
    expect(weightedModeText).not.toContain(
      "OAuth 账号按此参考倍率参与低倍率优先排序；",
    );
    expect(weightedModeText.indexOf("订阅优先")).toBeLessThan(
      weightedModeText.indexOf("OAuth 调度参考倍率"),
    );
    expect(weightedModeText.indexOf("OAuth 调度参考倍率")).toBeLessThan(
      weightedModeText.indexOf("调度权值覆盖"),
    );
    expect(weightedModeText).toContain("计费倍率");
  });

  it("passes translated upload and remove labels to the payment help image uploader", async () => {
    const wrapper = mountView();

    await flushPromises();
    await openPaymentTab(wrapper);

    const imageUploads = wrapper.findAll(".image-upload-stub");
    expect(imageUploads.length).toBeGreaterThan(0);

    const paymentHelpImageUpload = imageUploads.find(
      (node) => node.attributes("data-placeholder") === "admin.settings.payment.helpImagePlaceholder",
    );

    expect(paymentHelpImageUpload).toBeDefined();
    expect(paymentHelpImageUpload?.attributes("data-upload-label")).toBe("上传图片");
    expect(paymentHelpImageUpload?.attributes("data-remove-label")).toBe("移除");
  });

  it("normalizes null supported_types from API so provider card stays visible", async () => {
    // Backend returns null for supported_types when the list is empty
    // (Go nil slice → JSON null). Without normalization, ProviderCard's
    // isSelected() throws TypeError on null.includes(), causing the card
    // to vanish from the list.
    const providerWithNullTypes = {
      id: 42,
      provider_key: "easypay",
      name: "EasyPay",
      config: {},
      supported_types: null as unknown as string[],
      enabled: true,
      payment_mode: "",
      refund_enabled: false,
      allow_user_refund: false,
      limits: "",
      sort_order: 0,
    };
    getProviders.mockReset();
    getProviders.mockResolvedValue({ data: [providerWithNullTypes] });

    let receivedProviders: Array<Record<string, unknown>> = [];
    const PaymentProviderListCapture = defineComponent({
      props: {
        providers: {
          type: Array,
          default: () => [],
        },
      },
      setup(props) {
        receivedProviders = props.providers as Array<Record<string, unknown>>;
        return () => h("div", { class: "provider-list-capture" });
      },
    });

    const wrapper = mount(SettingsView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub,
          Select: SelectStub,
          Toggle: ToggleStub,
          Icon: true,
          ConfirmDialog: true,
          PaymentProviderList: PaymentProviderListCapture,
          PaymentProviderDialog: true,
          GroupBadge: true,
          GroupOptionItem: true,
          ProxySelector: true,
          ImageUpload: ImageUploadStub,
          BackupSettings: true,
          ForkEmailSignupFilterSettings: true,
          UserAccountBlockSettings: true,
        EmailTemplateEditor: true,
        },
      },
    });

    await flushPromises();
    await openPaymentTab(wrapper);

    // The provider should still be in the list
    expect(receivedProviders.length).toBe(1);
    // supported_types should be normalized to an empty array, not null
    expect(Array.isArray(receivedProviders[0].supported_types)).toBe(true);
    expect(receivedProviders[0].supported_types).toEqual([]);
  });
  it("saves site-wide IP blacklist independently of the parent settings form", async () => {
    globalIPBlacklist.get.mockClear();
    globalIPBlacklist.save.mockClear();
    const wrapper = mountView();
    await flushPromises();
    await openSecurityTab(wrapper);
    expect(globalIPBlacklist.get).not.toHaveBeenCalled();
    await wrapper.get('[data-testid="global-access-ip-blacklist-edit"]').trigger("click");
    await flushPromises();
    expect(globalIPBlacklist.get).toHaveBeenCalledTimes(1);
    const textarea = document.body.querySelector<HTMLTextAreaElement>('[data-testid="global-access-ip-blacklist-draft"]');
    expect(textarea).not.toBeNull();
    textarea!.value = "192.0.2.0/24";
    textarea!.dispatchEvent(new Event("input", { bubbles: true }));
    await flushPromises();
    const save = document.body.querySelector<HTMLButtonElement>('[data-testid="global-access-ip-blacklist-save"]');
    expect(save?.type).toBe("button");
    save!.click();
    await flushPromises();
    expect(globalIPBlacklist.save).toHaveBeenCalledWith(["192.0.2.0/24"]);
    expect(updateSettings).not.toHaveBeenCalled();
    expect(globalIPBlacklist.get).toHaveBeenCalledTimes(1);
    wrapper.unmount();
  });
  it("saves registration IP blacklist without submitting the parent settings form", async () => {
    ipBlacklist.get.mockClear();
    ipBlacklist.save.mockClear();
    const wrapper = mountView();
    await flushPromises();
    await openSecurityTab(wrapper);
    expect(ipBlacklist.get).not.toHaveBeenCalled();
    await wrapper.get('[data-testid="ip-blacklist-edit"]').trigger("click");
    await flushPromises();
    const editor = wrapper.getComponent({ name: "RegistrationIPBlacklistEditor" });
    expect(ipBlacklist.get).toHaveBeenCalledTimes(1);
    const textarea = document.body.querySelector<HTMLTextAreaElement>('[data-testid="ip-blacklist-draft"]');
    expect(textarea).not.toBeNull();
    textarea!.value = "192.0.2.1";
    textarea!.dispatchEvent(new Event("input", { bubbles: true }));
    await flushPromises();
    const save = document.body.querySelector<HTMLButtonElement>('[data-testid="ip-blacklist-save"]');
    expect(save?.type).toBe("button");
    save!.click();
    await flushPromises();
    expect(ipBlacklist.save).toHaveBeenCalledWith(["192.0.2.1"]);
    expect(updateSettings).not.toHaveBeenCalled();
    expect(editor.exists()).toBe(true);
    wrapper.unmount();
  });
});

describe("admin SettingsView wechat connect controls", () => {
  beforeEach(() => {
    getSettings.mockReset();
    updateSettings.mockReset();
    getWebSearchEmulationConfig.mockReset();
    updateWebSearchEmulationConfig.mockReset();
    getAdminApiKey.mockReset();
    getOverloadCooldownSettings.mockReset();
    getRateLimit429CooldownSettings.mockReset();
    updateRateLimit429CooldownSettings.mockReset();
    getStreamTimeoutSettings.mockReset();
    getRectifierSettings.mockReset();
    getBetaPolicySettings.mockReset();
    getGroups.mockReset();
    listProxies.mockReset();
    getProviders.mockReset();
    updateProvider.mockReset();
    createProvider.mockReset();
    deleteProvider.mockReset();
    fetchPublicSettings.mockReset();
    adminSettingsFetch.mockReset();
    showError.mockReset();
    showSuccess.mockReset();

    getSettings.mockResolvedValue({
      ...baseSettingsResponse,
      payment_visible_method_wxpay_source: "official_wxpay",
    });
    updateSettings.mockImplementation(async (payload) => ({
      ...baseSettingsResponse,
      payment_visible_method_wxpay_source: "official_wxpay",
      ...payload,
    }));
    getWebSearchEmulationConfig.mockResolvedValue({
      enabled: false,
      providers: [],
    });
    updateWebSearchEmulationConfig.mockResolvedValue({
      enabled: false,
      providers: [],
    });
    getAdminApiKey.mockResolvedValue({
      exists: false,
      masked_key: "",
    });
    getOverloadCooldownSettings.mockResolvedValue({
      enabled: true,
      cooldown_minutes: 10,
    });
    getRateLimit429CooldownSettings.mockResolvedValue({
      enabled: true,
      cooldown_seconds: 5,
    });
    updateRateLimit429CooldownSettings.mockImplementation(async (payload) => payload);
    getStreamTimeoutSettings.mockResolvedValue({
      enabled: true,
      action: "temp_unsched",
      temp_unsched_minutes: 5,
      threshold_count: 3,
      threshold_window_minutes: 10,
    });
    getRectifierSettings.mockResolvedValue({
      enabled: true,
      thinking_signature_enabled: true,
      thinking_budget_enabled: true,
      apikey_signature_enabled: false,
      apikey_signature_patterns: [],
    });
    getBetaPolicySettings.mockResolvedValue({
      rules: [],
    });
    getGroups.mockResolvedValue([]);
    listProxies.mockResolvedValue({
      items: [],
    });
    getProviders.mockResolvedValue({
      data: [],
    });
    fetchPublicSettings.mockResolvedValue(undefined);
    adminSettingsFetch.mockResolvedValue(undefined);
  });

  it("loads and echoes WeChat Connect fields from the backend payload", async () => {
    const wrapper = mountView();

    await flushPromises();
    await openSecurityTab(wrapper);

    expect(
      (
        wrapper.get('[data-testid="wechat-connect-mp-app-id"]')
          .element as HTMLInputElement
      ).value,
    ).toBe("wx-app-id-123");
    expect(
      (
        wrapper.get('[data-testid="wechat-connect-open-enabled"]')
          .element as HTMLInputElement
      ).checked,
    ).toBe(false);
    expect(
      (
        wrapper.get('[data-testid="wechat-connect-mp-enabled"]')
          .element as HTMLInputElement
      ).checked,
    ).toBe(true);
    expect(wrapper.find('[data-testid="wechat-connect-scopes"]').exists()).toBe(
      false,
    );
    expect(
      wrapper
        .get('[data-testid="wechat-connect-mp-app-secret"]')
        .attributes("placeholder"),
    ).toContain("密钥已配置");
    expect(
      (
        wrapper.get('[data-testid="wechat-connect-frontend-redirect-url"]')
          .element as HTMLInputElement
      ).value,
    ).toBe("/auth/wechat/callback");
  });

  it("links GitHub OAuth Apps guide to GitHub developer settings", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      github_oauth_enabled: true,
    });

    const wrapper = mountView();

    await flushPromises();
    await openSecurityTab(wrapper);

    const link = wrapper.get('[data-testid="github-oauth-apps-guide-link"]');
    expect(link.text()).toContain("OAuth Apps");
    expect(link.attributes("href")).toBe("https://github.com/settings/developers");
    expect(link.attributes("target")).toBe("_blank");
    expect(link.attributes("rel")).toContain("noopener");
  });

  it("saves WeChat Connect fields using the backend contract and clears the secret after save", async () => {
    const wrapper = mountView();

    await flushPromises();
    await openSecurityTab(wrapper);

    await wrapper
      .get('[data-testid="wechat-connect-mp-app-id"]')
      .setValue("wx-app-id-updated");
    await wrapper
      .get('[data-testid="wechat-connect-mp-app-secret"]')
      .setValue("new-secret");
    await wrapper
      .get('[data-testid="wechat-connect-open-enabled"]')
      .setValue(true);
    await wrapper
      .get('[data-testid="wechat-connect-mp-enabled"]')
      .setValue(true);
    await wrapper
      .get('[data-testid="wechat-connect-redirect-url"]')
      .setValue("https://admin.example.com/api/v1/auth/oauth/wechat/callback");
    await wrapper
      .get('[data-testid="wechat-connect-frontend-redirect-url"]')
      .setValue("/auth/wechat/callback");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledTimes(1);
    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        wechat_connect_enabled: true,
        wechat_connect_app_id: "wx-app-id-updated",
        wechat_connect_open_enabled: true,
        wechat_connect_mp_enabled: true,
        wechat_connect_mp_app_id: "wx-app-id-updated",
        wechat_connect_mp_app_secret: "new-secret",
        wechat_connect_redirect_url:
          "https://admin.example.com/api/v1/auth/oauth/wechat/callback",
        wechat_connect_frontend_redirect_url: "/auth/wechat/callback",
      }),
    );
    expect(
      (
        wrapper.get('[data-testid="wechat-connect-mp-app-secret"]')
          .element as HTMLInputElement
      ).value,
    ).toBe("");
    expect(
      wrapper
        .get('[data-testid="wechat-connect-mp-app-secret"]')
        .attributes("placeholder"),
    ).toContain("密钥已配置");
  });

  it("keeps the grant filter inside only the email card when its grant panel is closed", async () => {
    const wrapper = mountView();
    await flushPromises();
    await openUsersTab(wrapper);

    expect(wrapper.find('[data-testid="auth-source-email-panel"]').exists()).toBe(false);
    const filterSelector = "fork-email-signup-filter-settings-stub";
    expect(wrapper.findAll(filterSelector)).toHaveLength(1);
    const emailToggle = wrapper.get('[data-testid="auth-source-email-enabled"]');
    const emailCard = emailToggle.element.parentElement?.parentElement;
    expect(emailCard?.querySelector(filterSelector)).not.toBeNull();
    for (const toggle of wrapper.findAll('[data-testid^="auth-source-"][data-testid$="-enabled"]')) {
      if (toggle.attributes("data-testid") === "auth-source-email-enabled") continue;
      expect(toggle.element.parentElement?.parentElement?.querySelector(filterSelector)).toBeNull();
    }
  });

  it("collapses auth source defaults until the source is enabled", async () => {
    const wrapper = mountView();

    await flushPromises();
    await openUsersTab(wrapper);

    expect(
      (
        wrapper.get('[data-testid="auth-source-email-enabled"]')
          .element as HTMLInputElement
      ).checked,
    ).toBe(false);
    expect(
      wrapper.find('[data-testid="auth-source-email-panel"]').exists(),
    ).toBe(false);
    expect(wrapper.text()).not.toContain("注册即授权");

    await wrapper
      .get('[data-testid="auth-source-email-enabled"]')
      .setValue(true);

    expect(
      wrapper.find('[data-testid="auth-source-email-panel"]').exists(),
    ).toBe(true);
    expect(wrapper.text()).toContain("首次绑定时授权");
  });

  it("preserves a saved subscription ID when group options fail and retries only groups", async () => {
    getSettings.mockResolvedValueOnce({...baseSettingsResponse,default_subscriptions:[{group_id:30,validity_days:30}]});
    getGroups.mockRejectedValueOnce(new Error("fixture options failure")).mockResolvedValueOnce([
      {id:30,name:"Confirmed group",platform:"openai",subscription_type:"subscription",status:"active",rate_multiplier:1}
    ]);
    const wrapper=mountView();
    await flushPromises();await openUsersTab(wrapper);
    const select=wrapper.findComponent(".default-sub-group-select");
    expect(select.props("modelValue")).toBe(30);
    expect(select.props("options")).toContainEqual(expect.objectContaining({value:30,disabled:true}));
    const settingsCalls=getSettings.mock.calls.length;
    const groupsCalls=getGroups.mock.calls.length;
    await wrapper.findAll("button").find(b=>b.text().includes("admin.accounts.groupOptionsRetry"))!.trigger("click");
    await flushPromises();
    expect(select.props("modelValue")).toBe(30);
    expect(select.props("options")).toContainEqual(expect.objectContaining({value:30,label:"Confirmed group"}));
    expect(getGroups.mock.calls.length).toBe(groupsCalls+1);
    expect(getSettings.mock.calls.length).toBe(settingsCalls);
  });

  it("sorts subscription choices without changing either automatic gift target", async () => {
    const rows = [
      { id: 30, name: 'Anthropic first from API', platform: 'anthropic', sort_order: -30, subscription_type: 'subscription', status: 'active' },
      { id: 10, name: 'OpenAI first in display', platform: 'openai', sort_order: 0, subscription_type: 'subscription', status: 'active' },
    ];
    getGroups.mockResolvedValueOnce(rows);
    const wrapper = mountView();
    await flushPromises();
    await openUsersTab(wrapper);
    const add = wrapper.findAll('button').find(n => n.text() === 'admin.settings.defaults.addDefaultSubscription');
    expect(add).toBeDefined();
    await add!.trigger('click');
    const select = wrapper.findComponent('.default-sub-group-select');
    expect(select.props('modelValue')).toBe(30);
    expect((select.props('options') as { value: number }[]).map(o => o.value)).toEqual(['__group_category:openai', 10, '__group_category:anthropic', 30]);
    await wrapper.get('[data-testid="auth-source-email-enabled"]').setValue(true);
    const sourceAdd = wrapper.findAll('button').filter(n => n.text() === 'admin.settings.defaults.addDefaultSubscription')[1];
    await sourceAdd!.trigger('click');
    await wrapper.find('form').trigger('submit.prevent');
    await flushPromises();
    expect(updateSettings).toHaveBeenCalledWith(expect.objectContaining({
      default_subscriptions: [expect.objectContaining({ group_id: 30 })],
      auth_source_default_email_subscriptions: [expect.objectContaining({ group_id: 30 })],
    }));
    expect(rows.map(g => g.id)).toEqual([30, 10]);
  });

  it("preserves optional OIDC compatibility flags instead of forcing them on save", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      oidc_connect_enabled: true,
      oidc_connect_use_pkce: false,
      oidc_connect_validate_id_token: false,
    });

    const wrapper = mountView();

    await flushPromises();
    await openSecurityTab(wrapper);
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalledTimes(1);
    expect(updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        oidc_connect_use_pkce: false,
        oidc_connect_validate_id_token: false,
      }),
    );
  });
});

describe("admin SettingsView platform quota matrix", () => {
  beforeEach(() => {
    getSettings.mockReset();
    updateSettings.mockReset();
    getWebSearchEmulationConfig.mockReset();
    updateWebSearchEmulationConfig.mockReset();
    getAdminApiKey.mockReset();
    getOverloadCooldownSettings.mockReset();
    getRateLimit429CooldownSettings.mockReset();
    updateRateLimit429CooldownSettings.mockReset();
    getStreamTimeoutSettings.mockReset();
    getRectifierSettings.mockReset();
    getBetaPolicySettings.mockReset();
    getGroups.mockReset();
    listProxies.mockReset();
    getProviders.mockReset();
    updateProvider.mockReset();
    createProvider.mockReset();
    deleteProvider.mockReset();
    fetchPublicSettings.mockReset();
    adminSettingsFetch.mockReset();
    showError.mockReset();
    showSuccess.mockReset();
    localeRef.value = "zh-CN";

    getSettings.mockResolvedValue({ ...baseSettingsResponse });
    updateSettings.mockImplementation(async (payload) => ({
      ...baseSettingsResponse,
      ...payload,
    }));
    getWebSearchEmulationConfig.mockResolvedValue({ enabled: false, providers: [] });
    updateWebSearchEmulationConfig.mockResolvedValue({ enabled: false, providers: [] });
    getAdminApiKey.mockResolvedValue({ exists: false, masked_key: "" });
    getOverloadCooldownSettings.mockResolvedValue({});
    getRateLimit429CooldownSettings.mockResolvedValue({});
    updateRateLimit429CooldownSettings.mockResolvedValue({});
    getStreamTimeoutSettings.mockResolvedValue({});
    getRectifierSettings.mockResolvedValue({});
    getBetaPolicySettings.mockResolvedValue({});
    getGroups.mockResolvedValue([]);
    listProxies.mockResolvedValue({ items: [] });
    getProviders.mockResolvedValue({ data: [] });
  });

  it("从 baseSettings 加载默认平台配额数据并在 Users tab 渲染 6 平台行", async () => {
    const wrapper = mountView();
    await flushPromises();
    await openUsersTab(wrapper);

    expect(getSettings).toHaveBeenCalled();

    const html = wrapper.html();
    // 表格行的平台字段：font-mono 渲染纯英文 platform key
    expect(html).toContain("anthropic");
    expect(html).toContain("openai");
    expect(html).toContain("gemini");
    expect(html).toContain("antigravity");
    expect(html).toContain("typesafe");
  });

  it("保存时 updateSettings payload 应包含嵌套 default_platform_quotas 对象（含全平台）", async () => {
    const wrapper = mountView();
    await flushPromises();
    await openUsersTab(wrapper);

    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(updateSettings).toHaveBeenCalled();
    const lastCallArgs = updateSettings.mock.calls.at(-1);
    expect(lastCallArgs).toBeDefined();
    const payload = lastCallArgs![0] as Record<string, unknown>;

    // 应携带嵌套对象，而非扁平字段
    expect(payload).toHaveProperty("default_platform_quotas");
    const quotas = payload["default_platform_quotas"] as Record<string, unknown>;
    const platforms = ["anthropic", "openai", "gemini", "antigravity", "grok", "typesafe"];
    for (const p of platforms) {
      expect(quotas).toHaveProperty(p);
      const pq = quotas[p] as Record<string, unknown>;
      expect(pq).toHaveProperty("daily");
      expect(pq).toHaveProperty("weekly");
      expect(pq).toHaveProperty("monthly");
    }

    // 不应存在旧扁平字段
    expect(payload).not.toHaveProperty("default_platform_quota_anthropic_daily");
    expect(payload).not.toHaveProperty("default_platform_quota_openai_weekly");
  });

  it("预置 ollama_cloud/kimi 等新平台默认配额后不做修改直接保存，payload 仍包含（整体替换不丢行）", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      default_platform_quotas: {
        anthropic:   { daily: 5, weekly: null, monthly: null },
        ollama_cloud: { daily: 3, weekly: 30, monthly: 300 },
        kimi:         { daily: 1, weekly: null, monthly: null },
        zhipu:        { daily: null, weekly: 2, monthly: null },
        deepseek:     { daily: null, weekly: null, monthly: 4 },
        minimax:      { daily: 0.5, weekly: null, monthly: null },
        opencode_go:  { daily: 0.6, weekly: 6, monthly: 60 },
      },
    });

    const wrapper = mountView();
    await flushPromises();
    await openUsersTab(wrapper);

    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    const payload = updateSettings.mock.calls.at(-1)![0] as Record<string, unknown>;
    const quotas = payload["default_platform_quotas"] as Record<string, Record<string, unknown>>;

    // 整体替换语义下，这些平台配额行必须原样出现在提交 payload 中
    expect(quotas["ollama_cloud"]).toEqual({ daily: 3, weekly: 30, monthly: 300 });
    expect(quotas["kimi"]).toEqual({ daily: 1, weekly: null, monthly: null });
    expect(quotas["zhipu"]).toEqual({ daily: null, weekly: 2, monthly: null });
    expect(quotas["deepseek"]).toEqual({ daily: null, weekly: null, monthly: 4 });
    expect(quotas["minimax"]).toEqual({ daily: 0.5, weekly: null, monthly: null });
    expect(quotas["opencode_go"]).toEqual({ daily: 0.6, weekly: 6, monthly: 60 });
    // 已知平台不受影响
    expect(quotas["anthropic"]).toEqual({ daily: 5, weekly: null, monthly: null });
  });

  it("加载后 form.default_platform_quotas 含全 6 平台，从嵌套 JSON 正确读取数值", async () => {
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      default_platform_quotas: {
        anthropic: { daily: 5, weekly: null, monthly: null },
        openai:    { daily: null, weekly: 12.5, monthly: null },
        // gemini / antigravity 缺失 → 应被归一化为全 null
      },
    });

    const wrapper = mountView();
    await flushPromises();
    await openUsersTab(wrapper);

    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    const payload = updateSettings.mock.calls.at(-1)![0] as Record<string, unknown>;
    const quotas = payload["default_platform_quotas"] as Record<string, Record<string, unknown>>;

    expect(quotas["anthropic"]?.["daily"]).toBe(5);
    expect(quotas["openai"]?.["weekly"]).toBe(12.5);
    // 缺失平台应补全为 null
    expect(quotas["gemini"]).toEqual({ daily: null, weekly: null, monthly: null });
    expect(quotas["antigravity"]).toEqual({ daily: null, weekly: null, monthly: null });
    expect(quotas["typesafe"]).toEqual({ daily: null, weekly: null, monthly: null });
  });

  it("空输入（v-model.number 产出 \"\"）在提交时清洗为 null 而非空字符串", async () => {
    // 模拟后端返回带有 anthropic daily 值的配额
    getSettings.mockResolvedValueOnce({
      ...baseSettingsResponse,
      default_platform_quotas: {
        anthropic: { daily: 10, weekly: null, monthly: null },
        openai:    { daily: null, weekly: null, monthly: null },
        gemini:    { daily: null, weekly: null, monthly: null },
        antigravity: { daily: null, weekly: null, monthly: null },
      },
    });

    const wrapper = mountView();
    await flushPromises();
    await openUsersTab(wrapper);

    // 找到 anthropic daily 输入框并清空（模拟用户删除值）
    const inputs = wrapper.findAll('input[type="number"]');
    const anthropicDailyInput = inputs.find((i) => {
      const parent = i.element.closest("tr");
      return parent?.textContent?.includes("anthropic");
    });

    if (anthropicDailyInput) {
      // 设置为空字符串，模拟 v-model.number 在清空时产出 ""
      await anthropicDailyInput.setValue("");
    }

    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    const payload = updateSettings.mock.calls.at(-1)![0] as Record<string, unknown>;
    const quotas = payload["default_platform_quotas"] as Record<string, Record<string, unknown>>;
    // 不管输入是什么，提交值应为 null（而非 "" 或 NaN）
    expect(quotas["anthropic"]?.["daily"]).toBe(null);
  });
});
