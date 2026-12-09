<template>
  <BaseDialog :show="show" :keep-mounted="true" :title="t('admin.groups.modelTest.title')" width="wide" @close="close">
    <div class="space-y-4 text-sm">
      <div class="rounded-lg border border-gray-200 bg-gray-50 px-3 py-2 dark:border-dark-600 dark:bg-dark-700">
        <p class="font-medium break-all">{{ group.name }}</p>
        <p class="text-xs text-gray-500 dark:text-gray-400">{{ group.platform }}</p>
      </div>
      <p v-if="group.status !== 'active'" role="alert" class="text-amber-600">{{ t('admin.groups.modelTest.inactive') }}</p>
        <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.groups.modelTest.costHint') }}</p>
        <label class="block"><span class="input-label">{{ t('admin.groups.modelTest.protocol') }}</span>
          <select v-model="protocol" class="input w-full" data-testid="group-test-protocol">
            <option v-for="option in protocols" :key="option" :value="option">{{ t('admin.groups.modelTest.protocols.' + option) }}</option>
          </select>
        </label>
        <p class="text-xs text-gray-500">{{ t('admin.groups.modelTest.directoryHint') }}</p>
        <p v-if="loading" role="status">{{ t('admin.groups.modelTest.loading') }}</p>
        <div v-if="directoryFailed" role="alert" class="flex items-center justify-between gap-2 text-red-600">
          <span>{{ t('admin.groups.modelTest.directoryFailed') }}</span>
          <button class="btn btn-secondary btn-sm" type="button" @click="load">{{ t('admin.groups.modelTest.retry') }}</button>
        </div>
          <div class="flex flex-wrap items-center justify-between gap-2">
            <label class="flex items-center gap-2">
              <input type="checkbox" class="checkbox" :checked="allSelected" :disabled="running || !eligible.length" data-testid="group-test-select-all" @change="toggleAll">
              {{ t('admin.groups.modelTest.selectAll') }}
            </label>
            <label v-if="!running" class="flex items-center gap-2 text-xs">
              {{ t('admin.accounts.batchTest.concurrency') }}
              <input :value="concurrencyInput" data-testid="group-test-concurrency" type="number" min="1" step="1" class="input w-24 py-1 text-sm" :aria-invalid="!validConcurrency" @input="concurrencyInput = ($event.target as HTMLInputElement).value">
            </label>
            <span class="text-xs text-gray-500">{{ t('admin.groups.modelTest.progress', { selected: selected.length, done: doneCount, total: displayedModels.length }) }}</span>
          </div>
          <p v-if="!running && !validConcurrency" class="text-xs text-red-600" role="alert">{{ t('admin.accounts.batchTest.invalidConcurrency') }}</p>
          <div class="max-h-96 overflow-y-auto divide-y divide-gray-100 rounded-lg border border-gray-200 dark:divide-dark-600 dark:border-dark-600">
            <div v-for="model in displayedModels" :key="model.id" class="px-3 py-2" data-testid="group-test-model">
              <div class="flex items-start gap-2">
                <input v-model="selected" type="checkbox" class="checkbox mt-0.5" :value="model.id" :disabled="running || loading || directoryFailed || group.status !== 'active' || !model.testable" :aria-label="model.id">
                <span class="min-w-0 flex-1 break-all">{{ model.id }}</span>
                <span class="shrink-0 text-xs" :class="statusClass(rowStatus(model))" data-testid="group-test-status">{{ t('admin.groups.modelTest.status.' + rowStatus(model)) }}
                  <template v-if="rows[model.id]?.complete">· {{ ((rows[model.id].complete?.elapsed_ms || 0) / 1000).toFixed(1) }}s</template>
                </span>
              </div>
              <p v-if="!models.some(row => row.id === model.id)" class="ml-6 text-xs text-gray-500">{{ t('admin.accounts.batchTest.notInDirectory') }}</p>
              <p v-else-if="!model.testable" class="ml-6 text-xs text-gray-500">{{ t('admin.groups.modelTest.reason.' + (model.reason || 'protocol')) }}</p>
              <details v-if="rows[model.id]" class="ml-6 mt-1 text-xs">
                <summary class="cursor-pointer text-gray-500">{{ t('admin.groups.modelTest.details') }} · {{ t('admin.groups.modelTest.protocols.' + protocol) }}</summary>
                <ol class="mt-2 space-y-2">
                  <li v-for="attempt in rows[model.id].attempts" :key="attempt.sequence" class="rounded bg-gray-50 p-2 dark:bg-dark-700" data-testid="group-test-attempt">
                    <div class="flex flex-wrap justify-between gap-1">
                      <span>#{{ attempt.sequence }} · {{ t('admin.groups.modelTest.action.' + attempt.action) }}</span>
                      <span :class="statusClass(attempt.status)">{{ t('admin.groups.modelTest.attemptStatus.' + attempt.status) }}<template v-if="attempt.http_status"> · HTTP {{ attempt.http_status }}</template><template v-if="attempt.elapsed_ms !== undefined"> · {{ (attempt.elapsed_ms / 1000).toFixed(1) }}s</template></span>
                    </div>
                    <p class="break-all">{{ attempt.group_name }} / {{ attempt.account_name }} (#{{ attempt.account_id }})</p>
                    <p class="break-all">{{ t('admin.groups.modelTest.upstreamModel') }}: {{ attempt.upstream_model || t('admin.groups.modelTest.unknown') }}</p>
                    <p v-if="attempt.error" class="whitespace-pre-wrap break-all text-red-600 dark:text-red-400">{{ attempt.error }}</p>
                  </li>
                </ol>
                <p v-if="rows[model.id].complete?.error" class="mt-2 whitespace-pre-wrap break-all text-amber-600">{{ rows[model.id].complete?.error }}</p>
              </details>
            </div>
            <p v-if="!loading && !directoryFailed && group.status === 'active' && !models.length" class="p-3 text-gray-500">{{ t('admin.groups.modelTest.empty') }}</p>
          </div>
          <p v-if="stopping" class="text-xs text-gray-500" role="status">{{ t('admin.accounts.batchTest.finishingCount', { count: finishingCount }) }}</p>
          <div class="flex flex-wrap justify-end gap-2">
            <button v-if="running" type="button" class="btn btn-secondary" :disabled="stopping" data-testid="group-test-stop" @click="stop">{{ t(stopping ? 'admin.groups.modelTest.stopping' : 'admin.groups.modelTest.stop') }}</button>
            <template v-else>
              <button type="button" class="btn btn-secondary" :disabled="!failed.length || !canStart" @click="run(failed)">{{ t('admin.groups.modelTest.retryFailed') }}</button>
              <button type="button" class="btn btn-primary" :disabled="!selected.length || !canStart" data-testid="group-test-start" @click="run(selected)">{{ t('admin.groups.modelTest.start') }}</button>
            </template>
          </div>
    </div>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import type { AdminGroup } from '@/types'
import { getGroupTestModels, groupTestProtocols, testGroupModel, type GroupTestAttempt, type GroupTestComplete, type GroupTestModel } from '@/api/admin/groupTest'
import { runTestBatch } from '@/utils/runTestBatch'

const props = withDefaults(defineProps<{ group: AdminGroup; show?: boolean }>(), { show: true })
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const protocols = computed(() => groupTestProtocols(props.group.platform))
const protocol = ref(protocols.value[0])
const concurrencyInput = ref('10')
const concurrency = computed(() => Number(concurrencyInput.value))
const validConcurrency = computed(() => /^\d+$/.test(concurrencyInput.value) && Number.isSafeInteger(concurrency.value) && concurrency.value > 0)
type ProtocolState = {
  models: GroupTestModel[]
  selected: string[] | null
  rows: Record<string, { attempts: GroupTestAttempt[]; complete?: GroupTestComplete }>
  loading: boolean
  failed: boolean
  running: boolean
  stopping: boolean
}
const states = reactive<Record<string, ProtocolState>>({})
function stateFor(endpoint: string): ProtocolState {
  states[endpoint] ??= { models: [], selected: null, rows: Object.create(null), loading: false, failed: false, running: false, stopping: false }
  return states[endpoint]
}
const currentState = computed(() => stateFor(protocol.value))
const models = computed({ get: () => currentState.value.models, set: value => { currentState.value.models = value } })
const selected = computed({ get: () => currentState.value.selected ?? [], set: value => { currentState.value.selected = value } })
const rows = computed(() => currentState.value.rows)
const loading = computed(() => currentState.value.loading)
const directoryFailed = computed(() => currentState.value.failed)
const displayedModels = computed(() => [...models.value, ...Object.keys(rows.value).filter(id => !models.value.some(model => model.id === id)).map(id => ({ id, testable: false } as GroupTestModel))])
const running = computed(() => currentState.value.running)
const stopping = computed(() => currentState.value.stopping)
const canStart = computed(() => !running.value && !loading.value && !directoryFailed.value && props.group.status === 'active' && validConcurrency.value)
let mounted = true
let directoryController: AbortController | undefined
let generation = 0
const eligible = computed(() => models.value.filter(model => model.testable).map(model => model.id))
const allSelected = computed(() => eligible.value.length > 0 && selected.value.length === eligible.value.length)
const failed = computed(() => eligible.value.filter(id => rows.value[id]?.complete?.status === 'failure'))
const doneCount = computed(() => Object.values(rows.value).filter(row => row.complete).length)
const finishingCount = computed(() => Object.values(rows.value).filter(row => !row.complete).length)

function toggleAll() { selected.value = allSelected.value ? [] : [...eligible.value] }

function rowStatus(model: GroupTestModel) {
  const row = rows.value[model.id]
  return row?.complete?.status || (row ? 'running' : !model.testable ? 'skipped' : 'pending')
}

function statusClass(status: string) {
  if (['success', 'retry_success', 'switch_success'].includes(status)) return 'text-emerald-600'
  if (['failure', 'failed'].includes(status)) return 'text-red-600'
  if (['incomplete', 'not_applicable', 'transport_unconfirmed'].includes(status)) return 'text-amber-600'
  return 'text-gray-500'
}

async function load() {
  if (props.group.status !== 'active') return
  directoryController?.abort()
  const controller = new AbortController()
  directoryController = controller
  const version = ++generation
  const state = stateFor(protocol.value)
  state.loading = true
  state.failed = false
  try {
    const result = await getGroupTestModels(props.group.id, protocol.value, controller.signal)
    if (!mounted || version !== generation) return
    state.models = result.models
    const eligible = result.models.filter(model => model.testable).map(model => model.id)
    if (state.selected === null) state.selected = eligible
    else state.selected = state.selected.filter(id => eligible.includes(id))
  } catch {
    if (mounted && version === generation) state.failed = true
  } finally {
    if (version === generation) state.loading = false
  }
}

async function run(ids: string[]) {
  if (!canStart.value) return
  const groupId = props.group.id, endpoint = protocol.value
  const state = stateFor(endpoint)
  const eligibleIds = new Set(eligible.value)
  const round = [...new Set(ids)].filter(id => eligibleIds.has(id))
  if (!round.length) return
  state.running = true
  state.stopping = false
  try {
    await runTestBatch(round, concurrency.value, () => state.stopping || !mounted, async id => {
      state.rows[id] = { attempts: [] }
      const row = state.rows[id]
      const started = performance.now()
      let result: GroupTestComplete
      try {
        result = await testGroupModel(groupId, id, endpoint, attempt => {
          if (!mounted) return
          const index = row.attempts.findIndex(item => item.sequence === attempt.sequence)
          if (attempt.status === 'not_sent') {
            // An explicit plugin pre-dispatch rejection retracts only the
            // provisional row; retain all earlier real routing attempts.
            if (index !== -1) row.attempts.splice(index, 1)
            return
          }
          if (index === -1) row.attempts.push(attempt)
          else row.attempts[index] = attempt
          row.attempts.sort((a, b) => a.sequence - b.sequence)
        })
      } catch {
        result = { status: 'incomplete', elapsed_ms: performance.now() - started }
      }
      if (!mounted) return
      // A success must correspond to the actual completed route, not
      // simply a terminal label with missing attempt evidence.
      const success = ['success', 'retry_success', 'switch_success'].includes(result.status)
      const attempts = row.attempts
      const last = attempts[attempts.length - 1]
      row.complete = success && (!last || last.status !== 'success' || !last.upstream_model || (result.status !== 'success' && attempts.length < 2))
        ? { ...result, status: 'incomplete' }
        : result
    })
  } finally {
    if (mounted) { state.running = false; state.stopping = false }
  }
}
function stop() {
  const state = currentState.value
  if (state.running) state.stopping = true
}
function stopAll() {
  for (const state of Object.values(states)) {
    if (state.running) state.stopping = true
  }
}
function close() { stopAll(); emit('close') }
watch(protocol, () => void load(), { immediate: true })
watch(() => props.show, value => { if (!value) stopAll(); else void load() })
onBeforeUnmount(() => { mounted = false; generation++; directoryController?.abort(); stopAll() })
</script>
