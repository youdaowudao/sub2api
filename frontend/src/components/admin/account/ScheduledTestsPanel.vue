<template>
  <BaseDialog
    :show="show"
    :keep-mounted="accountId != null"
    :title="t('admin.scheduledTests.title')"
    width="wide"
    @close="emit('close')"
  >
    <div class="space-y-4">
      <!-- Add Plan Button -->
      <div class="flex items-center justify-between">
        <p class="text-sm text-gray-500 dark:text-gray-400">
          {{ t('admin.scheduledTests.title') }}
        </p>
        <button v-if="plans.length || !loading" type="button" class="btn btn-secondary btn-sm ml-auto mr-2" :disabled="loading" @click="refreshPlans">{{ t('admin.accounts.batchTest.refreshResults') }}</button>
        <button
          @click="showAddForm = !showAddForm"
          class="btn btn-primary flex items-center gap-1.5 text-sm"
        >
          <Icon name="plus" size="sm" :stroke-width="2" />
          {{ t('admin.scheduledTests.addPlan') }}
        </button>
      </div>

      <!-- Add Plan Form -->
      <div
        v-if="showAddForm"
        class="rounded-xl border border-primary-200 bg-primary-50/50 p-4 dark:border-primary-800 dark:bg-primary-900/20"
      >
        <div class="mb-3 text-sm font-medium text-gray-700 dark:text-gray-300">
          {{ t('admin.scheduledTests.addPlan') }}
        </div>
        <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div v-if="whitelistCount !== undefined" class="sm:col-span-2">
            <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">{{ t('admin.scheduledTests.range') }}</label>
            <Select v-model="newPlan.plan_kind" :options="scopeOptions" data-testid="scheduled-plan-scope" />
            <p v-if="newPlan.plan_kind === 'whitelist_periodic'" class="mt-2 text-xs text-gray-600 dark:text-gray-400">
              {{ t('admin.scheduledTests.whitelistDescription', { count: whitelistCount }) }}
              <span class="block">{{ t('admin.scheduledTests.whitelistRecovery') }}</span>
              <span class="block">{{ t('admin.accounts.quickTest.costHint') }}</span>
              <span class="block">{{ t('admin.scheduledTests.singleConcurrentHint') }}</span>
            </p>
          </div>
          <div v-if="newPlan.plan_kind === 'single'">
            <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
              {{ t('admin.scheduledTests.model') }}
            </label>
            <Select
              v-model="newPlan.model_id"
              :options="modelOptions"
              :placeholder="t('admin.scheduledTests.model')"
              :searchable="modelOptions.length > 5"
            />
          </div>
          <div>
            <label class="mb-1 flex items-center gap-1 text-xs font-medium text-gray-600 dark:text-gray-400">
              {{ t('admin.scheduledTests.period') }}
            </label>
            <Select
              data-testid="scheduled-plan-period"
              :model-value="periodValue(newPlan.cron_expression)"
              :options="periodOptions(newPlan.cron_expression)"
              @update:model-value="value => updatePeriod(newPlan, value)"
            />
          </div>
          <div v-if="newPlan.plan_kind === 'single'">
            <label class="mb-1 flex items-center gap-1 text-xs font-medium text-gray-600 dark:text-gray-400">
              {{ t('admin.scheduledTests.maxResults') }}
              <HelpTooltip>
                <template #trigger>
                  <span class="inline-flex h-4 w-4 cursor-help items-center justify-center rounded-full border border-gray-400/70 text-[10px] font-semibold text-gray-400 transition-colors hover:border-primary-500 hover:text-primary-600 dark:border-gray-500 dark:text-gray-500 dark:hover:border-primary-400 dark:hover:text-primary-400">
                    ?
                  </span>
                </template>
                <div class="space-y-1.5">
                  <p class="font-medium">{{ t('admin.scheduledTests.maxResultsTooltipTitle') }}</p>
                  <p>{{ t('admin.scheduledTests.maxResultsTooltipMeaning') }}</p>
                  <p>{{ t('admin.scheduledTests.maxResultsTooltipBody') }}</p>
                  <p>{{ t('admin.scheduledTests.maxResultsTooltipExample') }}</p>
                  <p>{{ t('admin.scheduledTests.maxResultsTooltipRange') }}</p>
                </div>
              </HelpTooltip>
            </label>
            <Input
              v-model="newPlan.max_results"
              type="number"
              placeholder="100"
            />
          </div>
          <div class="flex items-end">
            <label class="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
              <Toggle v-model="newPlan.enabled" />
              {{ t('admin.scheduledTests.enabled') }}
            </label>
          </div>
          <div v-if="newPlan.plan_kind === 'single'" class="flex items-end">
            <div>
              <label class="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
                <Toggle v-model="newPlan.auto_recover" />
                {{ t('admin.scheduledTests.autoRecover') }}
              </label>
              <p class="mt-0.5 text-xs text-gray-400 dark:text-gray-500">
                {{ t('admin.scheduledTests.autoRecoverHelp') }}
              </p>
            </div>
          </div>
        </div>
        <div class="mt-3 flex justify-end gap-2">
          <button
            @click="showAddForm = false; resetNewPlan()"
            class="rounded-lg bg-gray-100 px-3 py-1.5 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-300 dark:hover:bg-dark-500"
          >
            {{ t('common.cancel') }}
          </button>
          <button
            data-testid="scheduled-plan-create"
            @click="handleCreate"
            :disabled="!canCreate || creating"
            class="flex items-center gap-1.5 rounded-lg bg-primary-500 px-3 py-1.5 text-sm font-medium text-white transition-colors hover:bg-primary-600 disabled:cursor-not-allowed disabled:opacity-50"
          >
            <Icon v-if="creating" name="refresh" size="sm" class="animate-spin" :stroke-width="2" />
            {{ t('common.save') }}
          </button>
        </div>
      </div>

      <!-- Loading State -->
      <div v-if="loading" class="flex items-center justify-center py-8">
        <Icon name="refresh" size="md" class="animate-spin text-gray-400" :stroke-width="2" />
        <span class="ml-2 text-sm text-gray-500">{{ t('common.loading') }}...</span>
      </div>

      <p v-if="plansError" role="alert" class="text-sm text-red-600">{{ plansError }} · {{ t('admin.accounts.batchTest.historyReadFailed') }}</p>
      <!-- Empty State -->
      <div
        v-if="!loading && !plansError && plans.length === 0"
        class="rounded-xl border border-dashed border-gray-300 py-10 text-center dark:border-dark-600"
      >
        <Icon name="calendar" size="lg" class="mx-auto mb-2 text-gray-400" :stroke-width="1.5" />
        <p class="text-sm text-gray-500 dark:text-gray-400">
          {{ t('admin.scheduledTests.noPlans') }}
        </p>
      </div>

      <!-- Plans List -->
      <div v-if="plans.length" class="space-y-3">
        <div
          v-for="plan in plans"
          :key="plan.id"
          class="rounded-xl border border-gray-200 bg-white transition-all dark:border-dark-600 dark:bg-dark-800"
        >
          <!-- Plan Header -->
          <div
            class="flex cursor-pointer flex-wrap items-center justify-between gap-2 px-4 py-3"
            @click="toggleExpand(plan.id)"
          >
            <div class="flex min-w-0 flex-1 flex-wrap items-center gap-3">
              <!-- Model -->
              <div class="min-w-0">
                <div class="break-all text-sm font-medium text-gray-900 dark:text-gray-100">
                  {{ isWhitelist(plan) ? t('admin.scheduledTests.whitelist') : plan.model_id }}
                </div>
                <div class="mt-0.5 font-mono text-xs text-gray-500 dark:text-gray-400">
                  {{ periodLabel(plan.cron_expression) }}
                  <p v-if="isWhitelist(plan) && plan.enabled && !whitelistCount" class="text-amber-600">{{ t('admin.scheduledTests.waitingConfiguration') }}</p>
                  <p v-else-if="plan.batch" class="text-primary-600">{{ plan.batch.cancelled ? t('admin.accounts.batchTest.stopping') : t('admin.accounts.batchTest.backgroundActive') }}</p>
                </div>
              </div>

              <!-- Enabled Toggle -->
              <div class="flex items-center gap-1.5" @click.stop>
                <Toggle
                  :model-value="plan.enabled"
                  :disabled="!!plan.batch?.cancelled"
                  @update:model-value="(val: boolean) => handleToggleEnabled(plan, val)"
                />
                <span class="text-xs text-gray-500 dark:text-gray-400">
                  {{ plan.enabled ? t('admin.scheduledTests.enabled') : '' }}
                </span>
              </div>

              <!-- Auto Recover Badge -->
              <span
                v-if="plan.auto_recover && !isWhitelist(plan)"
                class="inline-flex items-center rounded-full bg-emerald-100 px-2 py-0.5 text-xs font-medium text-emerald-700 dark:bg-emerald-500/20 dark:text-emerald-400"
              >
                {{ t('admin.scheduledTests.autoRecover') }}
              </span>
            </div>

            <div class="flex items-center gap-3">
              <!-- Last Run -->
              <div v-if="plan.last_run_at" class="hidden text-right text-xs text-gray-500 dark:text-gray-400 sm:block">
                <div>{{ t('admin.scheduledTests.lastRun') }}</div>
                <div>{{ formatDateTime(plan.last_run_at) }}</div>
              </div>

              <!-- Next Run -->
              <div v-if="plan.next_run_at" class="hidden text-right text-xs text-gray-500 dark:text-gray-400 sm:block">
                <div>{{ plan.batch ? t('admin.scheduledTests.nextStep') : t('admin.scheduledTests.nextRun') }}</div>
                <div>{{ formatDateTime(plan.next_run_at) }}</div>
              </div>

              <!-- Actions -->
              <div class="flex items-center gap-1" @click.stop>
                <button
                  data-testid="scheduled-plan-edit"
                  @click="startEdit(plan)"
                  :disabled="!!plan.batch?.cancelled"
                  class="rounded-lg p-1.5 text-gray-400 transition-colors hover:bg-blue-50 hover:text-blue-500 dark:hover:bg-blue-900/20"
                  :title="t('admin.scheduledTests.editPlan')"
                >
                  <Icon name="edit" size="sm" :stroke-width="2" />
                </button>
                <button
                  @click="confirmDeletePlan(plan)"
                  :disabled="!!plan.batch?.cancelled"
                  class="rounded-lg p-1.5 text-gray-400 transition-colors hover:bg-red-50 hover:text-red-500 dark:hover:bg-red-900/20"
                  :title="t('admin.scheduledTests.deletePlan')"
                >
                  <Icon name="trash" size="sm" :stroke-width="2" />
                </button>
              </div>

              <!-- Expand indicator -->
              <Icon
                name="chevronDown"
                size="sm"
                :class="[
                  'text-gray-400 transition-transform duration-200',
                  expandedPlanId === plan.id ? 'rotate-180' : ''
                ]"
              />
            </div>
          </div>

          <WhitelistTestBatchDetails v-if="plan.batch" :batch="plan.batch" class="border-t border-gray-100 px-4 py-3 dark:border-dark-700" />

          <!-- Edit Form -->
          <div
            v-if="editingPlanId === plan.id"
            class="border-t border-blue-100 bg-blue-50/50 px-4 py-3 dark:border-blue-900 dark:bg-blue-900/10"
            @click.stop
          >
            <div class="mb-2 text-xs font-medium text-gray-600 dark:text-gray-400">
              {{ t('admin.scheduledTests.editPlan') }}
            </div>
            <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div v-if="!isWhitelist(plan)">
                <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                  {{ t('admin.scheduledTests.model') }}
                </label>
                <Select
                  v-model="editForm.model_id"
                  :options="modelOptions"
                  :placeholder="t('admin.scheduledTests.model')"
                  :searchable="modelOptions.length > 5"
                />
              </div>
              <div>
                <label class="mb-1 flex items-center gap-1 text-xs font-medium text-gray-600 dark:text-gray-400">
                  {{ t('admin.scheduledTests.period') }}
                </label>
                <Select
              data-testid="scheduled-plan-edit-period"
                  :model-value="periodValue(editForm.cron_expression)"
              :options="periodOptions(editForm.cron_expression)"
              @update:model-value="value => updatePeriod(editForm, value)"
            />
              </div>
              <div v-if="!isWhitelist(plan)">
                <label class="mb-1 flex items-center gap-1 text-xs font-medium text-gray-600 dark:text-gray-400">
                  {{ t('admin.scheduledTests.maxResults') }}
                  <HelpTooltip>
                    <template #trigger>
                      <span class="inline-flex h-4 w-4 cursor-help items-center justify-center rounded-full border border-gray-400/70 text-[10px] font-semibold text-gray-400 transition-colors hover:border-primary-500 hover:text-primary-600 dark:border-gray-500 dark:text-gray-500 dark:hover:border-primary-400 dark:hover:text-primary-400">
                        ?
                      </span>
                    </template>
                    <div class="space-y-1.5">
                      <p class="font-medium">{{ t('admin.scheduledTests.maxResultsTooltipTitle') }}</p>
                      <p>{{ t('admin.scheduledTests.maxResultsTooltipMeaning') }}</p>
                      <p>{{ t('admin.scheduledTests.maxResultsTooltipBody') }}</p>
                      <p>{{ t('admin.scheduledTests.maxResultsTooltipExample') }}</p>
                      <p>{{ t('admin.scheduledTests.maxResultsTooltipRange') }}</p>
                    </div>
                  </HelpTooltip>
                </label>
                <Input
                  v-model="editForm.max_results"
                  type="number"
                  placeholder="100"
                />
              </div>
              <div class="flex items-end">
                <label class="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
                  <Toggle v-model="editForm.enabled" />
                  {{ t('admin.scheduledTests.enabled') }}
                </label>
              </div>
              <div v-if="!isWhitelist(plan)" class="flex items-end">
                <div>
                  <label class="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
                    <Toggle v-model="editForm.auto_recover" />
                    {{ t('admin.scheduledTests.autoRecover') }}
                  </label>
                  <p class="mt-0.5 text-xs text-gray-400 dark:text-gray-500">
                    {{ t('admin.scheduledTests.autoRecoverHelp') }}
                  </p>
                </div>
              </div>
            </div>
            <div class="mt-3 flex justify-end gap-2">
              <button
                @click="cancelEdit"
                class="rounded-lg bg-gray-100 px-3 py-1.5 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-300 dark:hover:bg-dark-500"
              >
                {{ t('common.cancel') }}
              </button>
              <button
                data-testid="scheduled-plan-save"
                @click="handleEdit()"
                :disabled="(!isWhitelist(plan) && !editForm.model_id) || !editForm.cron_expression || updating || (isWhitelist(plan) && editForm.enabled && !plan.enabled && !whitelistCount)"
                class="flex items-center gap-1.5 rounded-lg bg-primary-500 px-3 py-1.5 text-sm font-medium text-white transition-colors hover:bg-primary-600 disabled:cursor-not-allowed disabled:opacity-50"
              >
                <Icon v-if="updating" name="refresh" size="sm" class="animate-spin" :stroke-width="2" />
                {{ t('common.save') }}
              </button>
            </div>
          </div>

          <!-- Expanded Results Section -->
          <div
            v-if="expandedPlanId === plan.id"
            class="border-t border-gray-100 px-4 py-3 dark:border-dark-700"
          >
            <div class="mb-2 text-xs font-medium text-gray-600 dark:text-gray-400">
              {{ t('admin.scheduledTests.results') }}
            </div>

            <!-- Results Loading -->
            <div v-if="loadingResults" class="flex items-center justify-center py-4">
              <Icon name="refresh" size="sm" class="animate-spin text-gray-400" :stroke-width="2" />
              <span class="ml-2 text-xs text-gray-500">{{ t('common.loading') }}...</span>
            </div>

            <p v-if="resultsError" role="alert" class="my-2 text-xs text-amber-600">{{ t('admin.accounts.batchTest.historyReadFailed') }} · {{ resultsError }}</p>
            <!-- No Results -->
            <div
              v-if="!loadingResults && !resultsError && results.length === 0"
              class="py-4 text-center text-xs text-gray-500 dark:text-gray-400"
            >
              {{ t('admin.scheduledTests.noResults') }}
            </div>

            <!-- Results List -->
            <div v-if="results.length" class="max-h-64 space-y-2 overflow-y-auto">
              <div
                v-for="result in results"
                :key="result.id"
                class="rounded-lg border border-gray-100 bg-gray-50 p-3 dark:border-dark-700 dark:bg-dark-900"
              >
                <div class="flex items-center justify-between">
                  <div class="flex items-center gap-2">
                    <!-- Status Badge -->
                    <span
                      :class="[
                        'inline-flex items-center rounded-full px-2 py-0.5 text-xs font-medium',
                        result.status === 'success' && !allSkipped(result)
                          ? 'bg-green-100 text-green-700 dark:bg-green-500/20 dark:text-green-400'
                          : result.status === 'running'
                            ? 'bg-blue-100 text-blue-700 dark:bg-blue-500/20 dark:text-blue-400'
                            : 'bg-red-100 text-red-700 dark:bg-red-500/20 dark:text-red-400'
                      ]"
                    >
                      {{
                        allSkipped(result) ? t('admin.scheduledTests.waitingConfiguration') : result.status === 'success'
                          ? t('admin.scheduledTests.success')
                          : result.status === 'running'
                            ? t('admin.scheduledTests.running')
                            : result.status === 'unknown' ? t('admin.accounts.batchTest.unknown') : t('admin.scheduledTests.failed')
                      }}
                    </span>

                    <!-- Latency -->
                    <span v-if="result.latency_ms > 0" class="text-xs text-gray-500 dark:text-gray-400">
                      {{ result.latency_ms }}ms
                    </span>
                  </div>

                  <!-- Started At -->
                  <span class="text-xs text-gray-400">
                    {{ formatDateTime(result.started_at) }}
                  </span>
                </div>

                <WhitelistTestBatchDetails v-if="result.batch" :batch="result.batch" class="mt-2" />
                <!-- Response / Error (collapsible) -->
                <div v-else-if="result.error_message" class="mt-2">
                  <div
                    class="cursor-pointer text-xs font-medium text-red-600 dark:text-red-400"
                    @click="toggleResultDetail(result.id)"
                  >
                    {{ t('admin.scheduledTests.errorMessage') }}
                    <Icon
                      name="chevronDown"
                      size="sm"
                      :class="[
                        'inline transition-transform duration-200',
                        expandedResultIds.has(result.id) ? 'rotate-180' : ''
                      ]"
                    />
                  </div>
                  <pre
                    v-if="expandedResultIds.has(result.id)"
                    class="mt-1 max-h-32 overflow-auto whitespace-pre-wrap rounded bg-red-50 p-2 text-xs text-red-700 dark:bg-red-900/20 dark:text-red-300"
                  >{{ result.error_message }}</pre>
                </div>
                <div v-else-if="result.response_text" class="mt-2">
                  <div
                    class="cursor-pointer text-xs font-medium text-gray-600 dark:text-gray-400"
                    @click="toggleResultDetail(result.id)"
                  >
                    {{ t('admin.scheduledTests.responseText') }}
                    <Icon
                      name="chevronDown"
                      size="sm"
                      :class="[
                        'inline transition-transform duration-200',
                        expandedResultIds.has(result.id) ? 'rotate-180' : ''
                      ]"
                    />
                  </div>
                  <pre
                    v-if="expandedResultIds.has(result.id)"
                    class="mt-1 max-h-32 overflow-auto whitespace-pre-wrap rounded bg-gray-100 p-2 text-xs text-gray-700 dark:bg-dark-800 dark:text-gray-300"
                  >{{ result.response_text }}</pre>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <ConfirmDialog
      :show="!!disablingPlan"
      :title="t('admin.scheduledTests.disableWhitelist')"
      :message="t('admin.scheduledTests.confirmCloseWhitelist')"
      :confirm-text="t('common.confirm')"
      :cancel-text="t('common.cancel')"
      @confirm="confirmDisable"
      @cancel="disablingPlan = null"
    />

    <!-- Delete Confirmation -->
    <ConfirmDialog
      :show="showDeleteConfirm"
      :title="t('admin.scheduledTests.deletePlan')"
      :message="deletingPlan && isWhitelist(deletingPlan) ? t('admin.scheduledTests.confirmCloseWhitelist') : t('admin.scheduledTests.confirmDelete')"
      :confirm-text="t('common.delete')"
      :cancel-text="t('common.cancel')"
      :danger="true"
      @confirm="handleDelete"
      @cancel="showDeleteConfirm = false"
    />
  </BaseDialog>
</template>

<script setup lang="ts">
import { ref, reactive, watch, onBeforeUnmount, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import HelpTooltip from '@/components/common/HelpTooltip.vue'
import Select, { type SelectOption } from '@/components/common/Select.vue'
import Input from '@/components/common/Input.vue'
import Toggle from '@/components/common/Toggle.vue'
import { Icon } from '@/components/icons'
import { adminAPI } from '@/api/admin'
import { useAppStore } from '@/stores/app'
import { formatDateTime } from '@/utils/format'
import type { ScheduledTestPlan, ScheduledTestResult } from '@/types'
import WhitelistTestBatchDetails from './WhitelistTestBatchDetails.vue'

const { t } = useI18n()
const presetPeriods = [
  { value: '*/15 * * * *', key: 'period15' },
  { value: '*/30 * * * *', key: 'period30' },
  { value: '0 * * * *', key: 'periodHour' },
  { value: '0 */6 * * *', key: 'period6Hours' },
  { value: '0 0 * * *', key: 'periodDay' }
]
function periodLabel(value: string) {
  const preset = presetPeriods.find(p => p.value === value)
  return t('admin.scheduledTests.' + (preset?.key || 'periodCustom'))
}
function periodValue(value: string) { return presetPeriods.some(p => p.value === value) ? value : 'custom' }
function periodOptions(value: string) {
  const options = presetPeriods.map(p => ({ value: p.value, label: t('admin.scheduledTests.' + p.key) }))
  if (value && periodValue(value) === 'custom') options.unshift({ value: 'custom', label: t('admin.scheduledTests.periodCustom') })
  return options
}
function updatePeriod(form: { cron_expression: string }, value: string | number | boolean | null) {
  if (typeof value === 'string' && presetPeriods.some(p => p.value === value)) form.cron_expression = value
}

const appStore = useAppStore()

const props = defineProps<{
  show: boolean
  accountId: number | null
  modelOptions: SelectOption[]
  whitelistCount?: number
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'schedule-changed', accountId: number, enabled: boolean): void
}>()

// State
function isWhitelist(plan: ScheduledTestPlan) { return plan.plan_kind === 'whitelist_periodic' }
function allSkipped(result: ScheduledTestResult) { return !!result.batch && !(result.batch.models || []).some(row => row.status !== 'skipped') }
const loading = ref(false)
const creating = ref(false)
const loadingResults = ref(false)
const plansError = ref('')
const plans = ref<ScheduledTestPlan[]>([])
const results = ref<ScheduledTestResult[]>([])
const resultsCache = reactive<Record<number, ScheduledTestResult[]>>({})
const resultErrors = reactive<Record<number, string>>({})
const expandedDetails = reactive<Record<number, Set<number>>>({})
const expandedPlanId = ref<number | null>(null)
const expandedResultIds = computed(() => expandedPlanId.value == null ? new Set<number>() : expandedDetails[expandedPlanId.value] ?? new Set<number>())
const resultsError = computed(() => expandedPlanId.value == null ? '' : resultErrors[expandedPlanId.value] || '')
let resultsRequestId = 0
watch(expandedPlanId, id => {
  if (id != null) expandedDetails[id] ??= new Set<number>()
  resultsRequestId++
  results.value = id == null ? [] : resultsCache[id] ?? []
  loadingResults.value = false
}, { flush: 'sync' })
onBeforeUnmount(() => { resultsRequestId++; planRequestId++ })
const showAddForm = ref(false)
const showDeleteConfirm = ref(false)
const deletingPlan = ref<ScheduledTestPlan | null>(null)
const disablingPlan = ref<{ plan: ScheduledTestPlan; edit: boolean } | null>(null)
const editingPlanId = ref<number | null>(null)
const updating = ref(false)
const editForm = reactive({
  model_id: '' as string,
  cron_expression: '*/30 * * * *' as string,
  max_results: '100' as string,
  enabled: true,
  auto_recover: false
})

const newPlan = reactive({
  plan_kind: 'single' as 'single' | 'whitelist_periodic',
  model_id: '' as string,
  cron_expression: '*/30 * * * *' as string,
  max_results: '100' as string,
  enabled: true,
  auto_recover: false
})

const scopeOptions = computed<SelectOption[]>(() => [
  { value: 'single', label: t('admin.scheduledTests.single') },
  { value: 'whitelist_periodic', label: t('admin.scheduledTests.whitelist'), disabled: plans.value.some(isWhitelist) }
])
const canCreate = computed(() => !!newPlan.cron_expression && (newPlan.plan_kind === 'single'
  ? !!newPlan.model_id
  : !!props.whitelistCount && !plans.value.some(isWhitelist)))
function notifyChanged() {
  if (props.accountId != null) emit('schedule-changed', props.accountId, plans.value.some(plan => plan.enabled && plan.plan_kind !== 'whitelist_manual'))
}

const resetNewPlan = () => {
  newPlan.plan_kind = 'single'
  newPlan.model_id = ''
  newPlan.cron_expression = '*/30 * * * *'
  newPlan.max_results = '100'
  newPlan.enabled = true
  newPlan.auto_recover = false
}

let planRequestId = 0
const loadPlans = async () => {
  if (!props.accountId) return
  const accountId = props.accountId
  const requestId = ++planRequestId
  const stale = () => requestId !== planRequestId || props.accountId !== accountId || !props.show
  loading.value = true
  try {
    const data = await adminAPI.scheduledTests.listByAccount(accountId)
    if (!stale()) { plans.value = data; plansError.value = ''; notifyChanged() }
  } catch (error: any) {
    if (!stale()) { plansError.value = error?.message || t('admin.accounts.batchTest.historyReadFailed'); appStore.showError(plansError.value) }
  } finally {
    if (!stale()) loading.value = false
  }
}

const handleCreate = async () => {
  if (!props.accountId || !canCreate.value) return
  const accountId = props.accountId
  creating.value = true
  try {
    const maxResults = Number(newPlan.max_results) || 100
    const created = await adminAPI.scheduledTests.create({
      account_id: accountId,
      model_id: newPlan.plan_kind === 'single' ? newPlan.model_id : '',
      plan_kind: newPlan.plan_kind,
      cron_expression: newPlan.cron_expression,
      enabled: newPlan.enabled,
      max_results: maxResults,
      auto_recover: newPlan.plan_kind === 'single' ? newPlan.auto_recover : false
    })
    if (!props.show || props.accountId !== accountId) return
    appStore.showSuccess(t('admin.scheduledTests.createSuccess'))
    showAddForm.value = false
    resetNewPlan()
    plans.value = [...plans.value.filter(plan => plan.id !== created.id), created]
    notifyChanged()
  } catch (error: any) {
    appStore.showError(error?.message || 'Failed to create plan')
  } finally {
    creating.value = false
  }
}

const handleToggleEnabled = async (plan: ScheduledTestPlan, enabled: boolean, confirmed = false) => {
  if (isWhitelist(plan) && enabled && !props.whitelistCount) {
    appStore.showError(t('admin.scheduledTests.waitingConfiguration'))
    return
  }
  if (isWhitelist(plan) && !enabled && !confirmed) {
    disablingPlan.value = { plan, edit: false }
    return
  }
  const accountId = props.accountId
  try {
    const updated = await adminAPI.scheduledTests.update(plan.id, { enabled })
    if (!props.show || props.accountId !== accountId) return
    const index = plans.value.findIndex((p) => p.id === plan.id)
    if (index !== -1) {
      plans.value[index] = updated
    }
    notifyChanged()
    appStore.showSuccess(t('admin.scheduledTests.updateSuccess'))
  } catch (error: any) {
    appStore.showError(error?.message || 'Failed to update plan')
  }
}

const startEdit = (plan: ScheduledTestPlan) => {
  editingPlanId.value = plan.id
  editForm.model_id = plan.model_id
  editForm.cron_expression = plan.cron_expression
  editForm.max_results = String(plan.max_results)
  editForm.enabled = plan.enabled
  editForm.auto_recover = plan.auto_recover
}

const cancelEdit = () => {
  editingPlanId.value = null
}

const handleEdit = async (confirmed = false) => {
  const plan = plans.value.find(row => row.id === editingPlanId.value)
  if (!plan || (!isWhitelist(plan) && !editForm.model_id) || !editForm.cron_expression) return
  if (isWhitelist(plan) && editForm.enabled && !plan.enabled && !props.whitelistCount) return
  if (isWhitelist(plan) && plan.enabled && !editForm.enabled && !confirmed) {
    disablingPlan.value = { plan, edit: true }
    return
  }
  const accountId = props.accountId
  updating.value = true
  try {
    const updated = await adminAPI.scheduledTests.update(plan.id, {
      ...(isWhitelist(plan) ? {} : { model_id: editForm.model_id, max_results: Number(editForm.max_results) || 100, auto_recover: editForm.auto_recover }),
      cron_expression: editForm.cron_expression,
      enabled: editForm.enabled
    })
    if (!props.show || props.accountId !== accountId) return
    const index = plans.value.findIndex((p) => p.id === plan.id)
    if (index !== -1) {
      plans.value[index] = updated
    }
    notifyChanged()
    appStore.showSuccess(t('admin.scheduledTests.updateSuccess'))
    editingPlanId.value = null
  } catch (error: any) {
    appStore.showError(error?.message || 'Failed to update plan')
  } finally {
    updating.value = false
  }
}

function confirmDisable() {
  const pending = disablingPlan.value
  disablingPlan.value = null
  if (!pending) return
  if (pending.edit) void handleEdit(true)
  else void handleToggleEnabled(pending.plan, false, true)
}
const confirmDeletePlan = (plan: ScheduledTestPlan) => {
  deletingPlan.value = plan
  showDeleteConfirm.value = true
}

const handleDelete = async () => {
  const plan = deletingPlan.value
  if (!plan) return
  const accountId = props.accountId
  try {
    await adminAPI.scheduledTests.delete(plan.id)
    if (!props.show || props.accountId !== accountId) return
    // An active periodic run may have an in-flight lease. Keep a disabled
    // stopping snapshot until an explicit refresh, with no extra delete-time read.
    if (isWhitelist(plan) && plan.batch) {
      plans.value = plans.value.map(p => p.id === plan.id ? { ...p, enabled: false, batch: { ...plan.batch!, cancelled: true } } : p)
      appStore.showSuccess(t('admin.accounts.batchTest.stopping'))
    } else {
      plans.value = plans.value.filter(p => p.id !== plan.id)
      appStore.showSuccess(t('admin.scheduledTests.deleteSuccess'))
    }
    notifyChanged()
    if (expandedPlanId.value === plan.id) {
      expandedPlanId.value = null
      results.value = []
    }
  } catch (error: any) {
    appStore.showError(error?.message || 'Failed to delete plan')
  } finally {
    showDeleteConfirm.value = false
    deletingPlan.value = null
  }
}

async function loadResults(planId: number) {
  if (expandedPlanId.value !== planId || !props.show) return
  loadingResults.value = true
  const requestId = ++resultsRequestId
  const accountID = props.accountId
  try {
    const data = await adminAPI.scheduledTests.listResults(planId, 20)
    if (requestId !== resultsRequestId || accountID !== props.accountId) return
    resultsCache[planId] = data
    results.value = data
    delete resultErrors[planId]
  } catch (error: unknown) {
    if (requestId !== resultsRequestId || accountID !== props.accountId) return
    resultErrors[planId] = error instanceof Error ? error.message : t('admin.accounts.batchTest.historyReadFailed')
  } finally {
    if (requestId === resultsRequestId) loadingResults.value = false
  }
}
const toggleExpand = async (planId: number) => {
  if (expandedPlanId.value === planId) { expandedPlanId.value = null; return }
  expandedPlanId.value = planId
  await loadResults(planId)
}
async function refreshPlans() {
  await loadPlans()
  if (expandedPlanId.value != null && plans.value.some(plan => plan.id === expandedPlanId.value)) await loadResults(expandedPlanId.value)
}
let displayedAccount: number | null = null
watch(
  () => [props.show, props.accountId] as const,
  async ([visible, id]) => {
    if (id != null && id !== displayedAccount) {
      displayedAccount = id
      planRequestId++; resultsRequestId++
      loading.value = false; loadingResults.value = false
      plans.value = []; plansError.value = ''; results.value = []; expandedPlanId.value = null
      for (const key of Object.keys(resultsCache)) delete resultsCache[Number(key)]
      for (const key of Object.keys(resultErrors)) delete resultErrors[Number(key)]
      for (const key of Object.keys(expandedDetails)) delete expandedDetails[Number(key)]
      showAddForm.value = false; showDeleteConfirm.value = false; disablingPlan.value = null; editingPlanId.value = null
      resetNewPlan()
    }
    if (visible && id != null) await loadPlans()
    else { planRequestId++; resultsRequestId++; loading.value = false; loadingResults.value = false }
  }, { immediate: true }
)

const toggleResultDetail = (resultId: number) => {
  if (expandedResultIds.value.has(resultId)) {
    expandedResultIds.value.delete(resultId)
  } else {
    expandedResultIds.value.add(resultId)
  }
}
</script>
