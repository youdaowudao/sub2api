import { defineComponent, h } from "vue";
import { flushPromises, mount } from "@vue/test-utils";
import { createPinia } from "pinia";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { AdminGroup } from "@/types";
import adminMessages from "@/i18n/locales/en/admin/overview";
import GroupsView from "@/views/admin/GroupsView.vue";

const {
  listGroups,
  getModelAllowlistCandidates,
  getUsageSummary,
  getCapacitySummary,
  getLiveCapability,
  createGroup,
  updateGroup,
  listCompositeRoutes,
  previewCompositeRoute,
} = vi.hoisted(() => ({
  listGroups: vi.fn(),
  getModelAllowlistCandidates: vi.fn(),
  getUsageSummary: vi.fn(),
  getCapacitySummary: vi.fn(),
  getLiveCapability: vi.fn(),
  createGroup: vi.fn(),
  updateGroup: vi.fn(),
  listCompositeRoutes: vi.fn(),
  previewCompositeRoute: vi.fn(),
}));

vi.mock("@/api/admin", () => ({
  adminAPI: {
    settings: { getSettings: vi.fn().mockResolvedValue({}) },
    payment: { getConfig: vi.fn().mockResolvedValue({}) },
    usage: { getCacheHitRate: vi.fn().mockResolvedValue({ items: [] }) },
    groups: {
      list: listGroups,
      getAll: vi.fn(),
      listAllForDisplay: vi.fn().mockResolvedValue([]),
      getModelAllowlistCandidates,
      getUsageSummary,
      getCapacitySummary,
      getLiveCapability,
      create: createGroup,
      update: updateGroup,
      listCompositeRoutes,
      previewCompositeRoute,
      delete: vi.fn(),
      duplicate: vi.fn(),
      updateSortOrder: vi.fn(),
    },
    accounts: {
      list: vi.fn(),
      getById: vi.fn().mockImplementation(async (id: number) => ({ id, name: "Account " + id })),
    },
  },
}));

vi.mock("@/stores/app", () => ({
  useAppStore: () => ({
    showError: vi.fn(),
    showSuccess: vi.fn(),
  }),
}));

vi.mock("@/stores/onboarding", () => ({
  useOnboardingStore: () => ({
    isCurrentStep: vi.fn(() => false),
    nextStep: vi.fn(),
  }),
}));

vi.mock("vue-i18n", async () => {
  const actual = await vi.importActual<typeof import("vue-i18n")>("vue-i18n");
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => key === "admin.groups.platforms.ollama_cloud"
        ? adminMessages.groups.platforms.ollama_cloud
        : key,
    }),
  };
});

const sourceGroup = {
  id: 42,
  name: "OpenAI",
  description: null,
  platform: "openai",
  rate_multiplier: 1,
  rpm_limit: 0,
  is_exclusive: false,
  status: "active",
  subscription_type: "standard",
  daily_limit_usd: null,
  weekly_limit_usd: null,
  monthly_limit_usd: null,
  long_context_pricing_enabled: true,
  force_openai_fast: false,
  force_openai_ultrafast: false,
  free_openai_fast: false,
  model_pricing: [],
  profit_control_enabled: false,
  profit_min_margin: 0,
  profit_safety_buffer: 0,
  allow_image_generation: false,
  allow_batch_image_generation: false,
  image_rate_independent: false,
  image_rate_multiplier: 1,
  batch_image_discount_multiplier: 0.5,
  batch_image_hold_multiplier: 0.6,
  image_price_1k: null,
  image_price_2k: null,
  image_price_4k: null,
  image_price_8k: null,
  video_rate_independent: false,
  video_rate_multiplier: 1,
  video_price_480p: null,
  video_price_720p: null,
  video_price_1080p: null,
  web_search_price_per_call: null,
  search_price_per_1k: null,
  audio_realtime_price_per_min: null,
  audio_tts_price_per_million_chars: null,
  audio_stt_price_per_hour: null,
  peak_rate_enabled: false,
  peak_start: "",
  peak_end: "",
  peak_rate_multiplier: 1,
  claude_code_only: false,
  fallback_group_id: null,
  fallback_group_id_on_invalid_request: null,
  allow_messages_dispatch: false,
  allow_live: false,
  require_oauth_only: false,
  require_privacy_set: false,
  created_at: "2026-09-05T00:00:00Z",
  updated_at: "2026-09-05T00:00:00Z",
  model_routing: null,
  model_routing_enabled: false,
  mcp_xml_inject: true,
  supported_model_scopes: [],
  account_count: 1,
  active_account_count: 1,
  rate_limited_account_count: 0,
  models_list_config: undefined,
  codex_models_manifest_config: {
    enabled: false,
    account_ids: [],
    fallback_to_scheduler: false,
  },
  sort_order: 10,
} satisfies AdminGroup;

const AppLayoutStub = defineComponent({
  template: "<main><slot /></main>",
});

const TablePageLayoutStub = defineComponent({
  template: '<section><slot name="filters" /><slot name="table" /><slot name="pagination" /></section>',
});

const DataTableStub = defineComponent({
  props: {
    data: { type: Array, default: () => [] },
  },
  template: '<div><div v-if="data.length"><slot name="cell-actions" :row="data[0]" /></div></div>',
});

const BaseDialogStub = defineComponent({
  props: {
    show: { type: Boolean, default: false },
  },
  template: '<div v-if="show"><slot /><slot name="footer" /></div>',
});

// 表单提交前会调用这些子组件的 validate()，自动桩不提供该方法。
const ValidatingFieldStub = defineComponent({
  setup(_, { expose }) {
    expose({ validate: () => true, resetValidation: () => undefined });
    return () => h("div");
  },
});

const mountView = () =>
  mount(GroupsView, {
    global: {
      plugins: [createPinia()],
      stubs: {
        AppLayout: AppLayoutStub,
        TablePageLayout: TablePageLayoutStub,
        DataTable: DataTableStub,
        Pagination: true,
        BaseDialog: BaseDialogStub,
        ConfirmDialog: true,
        EmptyState: true,
        Select: true,
        PlatformIcon: true,
        Icon: true,
        GroupCapacityBadge: true,
        GroupRateMultipliersModal: true,
        GroupRPMOverridesModal: true,
        ReasoningEffortPolicyFields: ValidatingFieldStub,
        CodexManifestAccountsField: ValidatingFieldStub,
        PricingEntryCard: true,
        VueDraggable: true,
      },
    },
  });

const openEditDialog = async (group: AdminGroup) => {
  listGroups.mockResolvedValue({
    items: [group],
    total: 1,
    page: 1,
    page_size: 20,
    pages: 1,
  });
  const wrapper = mountView();
  await flushPromises();
  const editButton = wrapper
    .findAll("button")
    .find((button) => button.text().includes("common.edit"));
  expect(editButton).toBeTruthy();
  await editButton!.trigger("click");
  await flushPromises();
  return wrapper;
};


describe("GroupsView routing order round trip", () => {
  beforeEach(() => {
    localStorage.clear();
    vi.clearAllMocks();
    getModelAllowlistCandidates.mockResolvedValue([]);
    getUsageSummary.mockResolvedValue([]);
    getCapacitySummary.mockResolvedValue([]);
    getLiveCapability.mockResolvedValue({ supported: false });
    updateGroup.mockResolvedValue({});
  });

  const patternInputs = (wrapper: ReturnType<typeof mountView>) =>
    wrapper.findAll<HTMLInputElement>('input[placeholder="admin.groups.modelRouting.modelPatternPlaceholder"]');
  const group = {
    ...sourceGroup,
    platform: "anthropic" as const,
    model_routing_enabled: true,
    model_routing: { a: [11], z: [22], m: [33] },
    model_routing_order: ["z", "a", "m"],
  };
  async function save(wrapper: ReturnType<typeof mountView>) {
    await wrapper.get("#edit-group-form").trigger("submit");
    await flushPromises();
    return updateGroup.mock.lastCall![1];
  }

  it("deleting all routing rows submits an empty map rather than null", async () => {
    const wrapper = await openEditDialog(group);
    for (const button of wrapper.findAll('button[title="admin.groups.modelRouting.removeRule"]')) {
      await button.trigger("click");
    }
    expect(patternInputs(wrapper)).toHaveLength(0);
    const request = await save(wrapper);
    expect(request.model_routing).toEqual({});
    expect(request.model_routing_order).toEqual([]);
    wrapper.unmount();
  });

  it("keeps the saved order and pairs after two saves and reopens", async () => {
    let persisted: AdminGroup = group;
    for (let i = 0; i < 3; i++) {
      const wrapper = await openEditDialog(persisted);
      expect(patternInputs(wrapper).map(input => input.element.value)).toEqual(["z", "a", "m"]);
      if (i < 2) {
        const request = await save(wrapper);
        expect(request.model_routing).toEqual(group.model_routing);
        expect(request.model_routing_order).toEqual(group.model_routing_order);
        persisted = { ...persisted, ...request };
      }
      wrapper.unmount();
    }
  });

  it("sorts older data deterministically", async () => {
    const wrapper = await openEditDialog({ ...group, model_routing_order: null });
    expect(patternInputs(wrapper).map(input => input.element.value)).toEqual(["a", "m", "z"]);
    wrapper.unmount();
  });
  it("shows account-pool candidates and retains the public model in the route preview", async () => {
    listGroups.mockResolvedValue({ items: [{ ...sourceGroup, platform: "composite" }], total: 1, page: 1, page_size: 20, pages: 1 });
    listCompositeRoutes.mockResolvedValue([]);
    previewCompositeRoute.mockResolvedValue({
      matched: true, source: "account_pool", public_model: "shared-chat",
      upstream_model: "", target_platform: "", candidate_platforms: ["openai", "ollama_cloud"],
    });
    const wrapper = mountView();
    try {
      await flushPromises();
      await wrapper.get('[data-testid="group-composite-routes"]').trigger("click");
      await flushPromises();
      // The required field with the same placeholder creates a route; the
      // optional field belongs to the preview entry point.
      const model = wrapper.get('input[placeholder="openrouter/gpt-5"]:not([required])');
      await model.setValue("shared-chat");
      await model.trigger("keyup.enter");
      await flushPromises();
      expect(previewCompositeRoute).toHaveBeenCalledWith(42, { model: "shared-chat", endpoint: "any" });
      expect(wrapper.text()).toContain("admin.groups.compositeRoutes.candidatePlatforms");
      expect(wrapper.text()).toContain("admin.groups.compositeRoutes.sources.accountPool");
      expect(wrapper.text()).toContain("Ollama Cloud");
      expect(wrapper.text()).toContain("shared-chat");
      expect(wrapper.text()).not.toContain("admin.groups.compositeRoutes.targetPlatform:");
    } finally { wrapper.unmount(); }
  });

});
