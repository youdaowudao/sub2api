<template>
  <BaseDialog :show="true" :title="t(`${prefix}.investigate`)" width="wide"
    :show-close-button="!saving" :close-on-escape="!saving" @close="close">
    <div class="space-y-4">
      <div class="space-y-1 text-sm text-gray-700 dark:text-gray-300" data-test="registration-ip-user">
        <p>{{ t('admin.users.columns.id') }}: {{ user.id }}</p>
        <p class="break-all">{{ t('common.email') }}: {{ user.email }}</p>
        <p>{{ t(`${prefix}.accountCreatedAt`) }}: {{ formatDateTime(user.created_at) }}</p>
      </div>
      <p v-if="loading" class="text-sm text-gray-500" role="status">{{ t(`${prefix}.lookupLoading`) }}</p>
      <p v-if="notice" class="break-words text-sm text-red-600 dark:text-red-400" role="alert" data-test="registration-ip-error">{{ notice }}</p>
      <p v-if="!loading && !loadFailed && !candidates.length" class="text-sm text-gray-500" data-test="registration-ip-empty">{{ t(`${prefix}.noRegistrationIP`) }}</p>
      <fieldset v-if="candidates.length" class="space-y-2" :disabled="saving" data-test="registration-ip-candidates">
        <legend class="input-label">{{ t(`${prefix}.registrationIP`) }}</legend>
        <div v-for="candidate in candidates" :key="candidate.ip" class="rounded-lg border border-gray-200 p-3 dark:border-dark-600">
          <label class="flex items-start gap-2">
            <input v-model="selectedIP" type="radio" :value="candidate.ip" name="registration-ip" :disabled="!candidate.valid" class="mt-1" />
            <span class="min-w-0">
              <span class="block break-all font-mono text-sm text-gray-900 dark:text-white">{{ candidate.ip }}</span>
              <span class="block text-xs text-gray-500 dark:text-gray-400">{{ t(`${prefix}.registrationRecordTime`) }}：{{ formatDateTime(candidate.createdAt) }}</span>
            </span>
          </label>
          <div v-if="candidate.valid" class="ml-5 text-sm" data-test="registration-ip-geo">
            <p v-if="countryLabel(candidate.ip)" class="mt-1 text-gray-700 dark:text-gray-300">{{ t(`${prefix}.country`) }}：{{ countryLabel(candidate.ip) }}</p>
            <IpGeoCell :ip="candidate.ip" />
            <p v-if="getEntry(candidate.ip).status === 'success'" class="mt-1 break-words text-xs text-gray-500 dark:text-gray-400">
              {{ t('usage.ipGeo.detailOrg') }}：{{ getEntry(candidate.ip).detail?.organization || t(`${prefix}.organizationUnavailable`) }}
            </p>
          </div>
          <p v-else class="ml-5 text-sm text-amber-600 dark:text-amber-400">{{ t(`${prefix}.invalidCandidate`) }}</p>
        </div>
      </fieldset>
      <p v-if="candidates.length" class="text-sm text-gray-500 dark:text-gray-400">{{ t(`${prefix}.checkRegistrationRecord`) }}</p>

      <template v-if="selectedIP">
        <section v-for="section in sections" :key="section.kind" :data-test="`ip-related-${section.kind}`" class="space-y-3 rounded-lg border border-gray-200 p-3 dark:border-dark-600">
          <h4 class="font-medium text-gray-900 dark:text-white">{{ t(`${prefix}.${section.kind === 'registered' ? 'relatedRegistered' : 'relatedUsed'}`) }}</h4>
          <p class="text-xs text-gray-500 dark:text-gray-400">{{ t(`${prefix}.${section.kind === 'registered' ? 'tieHint' : 'usageHint'}`) }}</p>
          <div v-if="section.kind === 'used'" class="flex flex-wrap items-end gap-2">
            <label class="text-sm text-gray-700 dark:text-gray-300">
              {{ t(`${prefix}.usageWindow`) }}
              <select v-model="usageWindow" class="input mt-1" :disabled="saving" data-test="ip-usage-window">
                <option value="24h">{{ t(`${prefix}.usage24h`) }}</option>
                <option value="7d">{{ t(`${prefix}.usage7d`) }}</option>
              </select>
            </label>
            <button type="button" class="btn btn-secondary" :disabled="saving || used.status === 'loading'" data-test="ip-usage-query" @click="loadRelated('used', 1)">{{ t(`${prefix}.queryUsage`) }}</button>
          </div>
          <p v-if="section.state.status === 'idle' && section.kind === 'used'" class="text-sm text-gray-500">{{ t(`${prefix}.usageIdle`) }}</p>
          <p v-if="section.state.status === 'loading'" role="status" class="text-sm text-gray-500">{{ t('common.loading') }}</p>
          <div v-if="section.state.status === 'error'" role="alert" class="space-y-2 text-sm text-red-600 dark:text-red-400">
            <p class="break-words">{{ section.state.error }}</p>
            <button type="button" class="btn btn-secondary" :disabled="saving" data-test="ip-related-retry" @click="loadRelated(section.kind, section.state.page)">{{ t('common.tryAgain') }}</button>
          </div>
          <template v-if="section.state.result">
            <p class="text-sm text-gray-700 dark:text-gray-300" data-test="ip-related-total">{{ t(`${prefix}.relatedCount`, { count: section.state.result.total }) }}</p>
            <div v-if="section.state.result.page > section.state.result.pages || (section.state.result.total > 0 && !section.state.result.items.length)" class="space-y-2 text-sm text-gray-500">
              <p>{{ t(`${prefix}.emptyPage`) }}</p>
              <button type="button" class="btn btn-secondary" :disabled="saving" data-test="ip-related-first-page" @click="loadRelated(section.kind, 1)">{{ t(`${prefix}.firstPage`) }}</button>
            </div>
            <p v-else-if="!section.state.result.total" class="text-sm text-gray-500">{{ t(`${prefix}.${section.kind === 'registered' ? 'registeredEmpty' : 'usedEmpty'}`) }}</p>
            <div v-else class="overflow-x-auto">
              <AdminColumnTable :layout-key="`registration-ip:${section.kind}`" class="w-full text-left text-sm text-gray-700 dark:text-gray-300">
                <thead class="border-b border-gray-200 text-xs text-gray-500 dark:border-dark-600 dark:text-gray-400">
                  <tr>
                    <th data-column-key="id" class="whitespace-nowrap px-2 py-2">{{ t('admin.users.columns.id') }}</th>
                    <th data-column-key="email" class="px-2 py-2">{{ t('common.email') }}</th>
                    <th data-column-key="time" class="whitespace-nowrap px-2 py-2">{{ t(section.kind === 'registered' ? `${prefix}.accountCreatedAt` : `${prefix}.lastUsed`) }}</th>
                    <th data-column-key="status-or-count" class="whitespace-nowrap px-2 py-2">{{ t(section.kind === 'registered' ? 'common.status' : `${prefix}.usageCount`) }}</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="row in section.state.result.items" :key="row.user_id" class="border-b border-gray-100 last:border-0 dark:border-dark-700" data-test="ip-related-row">
                    <td class="whitespace-nowrap px-2 py-2">{{ row.user_id }}</td>
                    <td class="break-all px-2 py-2">{{ row.email }} <span v-if="row.user_id === user.id" class="block text-xs text-primary-600 dark:text-primary-400">{{ t(`${prefix}.currentUser`) }}</span></td>
                    <td class="whitespace-nowrap px-2 py-2">{{ displayTime(section.kind === 'registered' ? row.created_at : row.last_used_at) }}</td>
                    <td class="whitespace-nowrap px-2 py-2">{{ section.kind === 'registered' ? (row.status === 'active' ? t('common.active') : row.status === 'disabled' ? t('common.disabled') : (row.status || '-')) : row.usage_count }}</td>
                  </tr>
                </tbody>
              </AdminColumnTable>
            </div>
            <fieldset v-if="section.state.result.pages > 1 && section.state.result.items.length" :disabled="saving">
              <Pagination :total="section.state.result.total" :page="section.state.result.page" :page-size="pageSize" :persist-page-size="false" :show-page-size-selector="false" :show-jump="false" @update:page="changePage(section.kind, $event)" />
            </fieldset>
          </template>
        </section>
      </template>
      <p class="text-sm text-gray-500 dark:text-gray-400">{{ t(`${prefix}.addEffect`) }}</p>
    </div>
    <template #footer>
      <div class="flex flex-wrap justify-end gap-2">
        <button v-if="loadFailed" type="button" class="btn btn-secondary" :disabled="loading || saving" @click="load">{{ t('common.tryAgain') }}</button>
        <button type="button" class="btn btn-secondary" :disabled="saving" data-test="registration-ip-cancel" @click="close">{{ t('common.close') }}</button>
        <button type="button" class="btn btn-primary" :disabled="!canConfirm" data-test="registration-ip-confirm" @click="confirm">{{ saving ? t('common.saving') : t(`${prefix}.confirmAdd`) }}</button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import AdminColumnTable from '@/components/common/AdminColumnTable.vue'
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import IpGeoCell from '@/components/common/IpGeoCell.vue'
import Pagination from '@/components/common/Pagination.vue'
import { adminAPI } from '@/api/admin'
import type { AuditLog, IPRelatedUser, IPRelatedUsersKind, IPUsageWindow } from '@/api/admin/audit'
import type { AdminUser, PaginatedResponse } from '@/types'
import { useAppStore } from '@/stores/app'
import { extractApiErrorCode, extractApiErrorMessage } from '@/utils/apiError'
import { formatDateTime } from '@/utils/format'
import { fetchBatch, getEntry } from '@/utils/ipGeoLookup'

const props = defineProps<{ user: AdminUser }>()
const emit = defineEmits<{ (e: 'close'): void }>()
const { t, locale } = useI18n()
const appStore = useAppStore()
const prefix = 'admin.settings.registration.ipBlacklist'
const candidates = ref<Array<{ ip: string; createdAt: string; valid: boolean }>>([])
const selectedIP = ref('')
const loading = ref(false)
const saving = ref(false)
const loadFailed = ref(false)
const notice = ref('')
const canConfirm = computed(() => !loading.value && !saving.value && !loadFailed.value && candidates.value.some(candidate => candidate.valid && candidate.ip === selectedIP.value))
let disposed = false

function validLiteralIP(address: string): boolean {
  if (/^(0|[1-9]\d{0,2})(\.(0|[1-9]\d{0,2})){3}$/.test(address)) {
    return address.split('.').every(part => Number(part) <= 255)
  }
  if (!address.includes(':') || !/^[0-9a-fA-F:.]+$/.test(address)) return false
  try { return new URL(`http://[${address}]/`).hostname.startsWith('[') } catch { return false }
}

function countryLabel(ip: string): string {
  const entry = getEntry(ip)
  const code = entry.status === 'success' ? entry.detail?.countryCode : undefined
  if (!code) return ''
  try {
    // DisplayNames may not be available in older browsers or TS ES2020 libs.
    const DisplayNames = (Intl as typeof Intl & { DisplayNames?: new (language: string, options: { type: 'region' }) => { of(code: string): string | undefined } }).DisplayNames
    const name = DisplayNames ? new DisplayNames(locale?.value || 'en', { type: 'region' }).of(code) : undefined
    return name && name !== code ? `${name} (${code})` : code
  } catch { return code }
}

const displayTime = (value?: string) => value ? formatDateTime(value) : '-'
const pageSize = 20
const usageWindow = ref<IPUsageWindow>('24h')
type RelatedState = { status: 'idle' | 'loading' | 'success' | 'error'; page: number; result: PaginatedResponse<IPRelatedUser> | null; error: string }
const newRelatedState = (): RelatedState => ({ status: 'idle', page: 1, result: null, error: '' })
const registered = reactive(newRelatedState())
const used = reactive(newRelatedState())
const states = { registered, used }
const sections = [{ kind: 'registered' as const, state: registered }, { kind: 'used' as const, state: used }]
const controllers: Partial<Record<IPRelatedUsersKind, AbortController>> = {}

function resetRelated(kind: IPRelatedUsersKind) {
  controllers[kind]?.abort()
  delete controllers[kind]
  Object.assign(states[kind], newRelatedState())
}

async function loadRelated(kind: IPRelatedUsersKind, page: number) {
  const state = states[kind]
  const ip = selectedIP.value
  if (disposed || saving.value || !candidates.value.some(candidate => candidate.valid && candidate.ip === ip) || state.status === 'loading') return
  const controller = new AbortController()
  controllers[kind]?.abort()
  controllers[kind] = controller
  Object.assign(state, { status: 'loading', page, result: null, error: '' })
  try {
    const result = await adminAPI.audit.listIPRelatedUsers({ ip, kind, page, page_size: pageSize, ...(kind === 'used' ? { window: usageWindow.value } : {}) }, { signal: controller.signal })
    if (disposed || controllers[kind] !== controller || controller.signal.aborted) return
    Object.assign(state, { status: 'success', result, page: result.page })
  } catch (error) {
    if (disposed || controllers[kind] !== controller || controller.signal.aborted) return
    state.status = 'error'
    const key = kind === 'registered' ? 'registeredFailed' : 'usedFailed'
    state.error = `${t(`${prefix}.${key}`)} ${extractApiErrorMessage(error, t('common.error'))}`
  } finally {
    if (controllers[kind] === controller) delete controllers[kind]
  }
}

function changePage(kind: IPRelatedUsersKind, page: number) {
  if (states[kind].status === 'success' && states[kind].page !== page) void loadRelated(kind, page)
}

watch(selectedIP, (ip) => {
  resetRelated('registered')
  resetRelated('used')
  usageWindow.value = '24h'
  if (ip) void loadRelated('registered', 1)
}, { flush: 'sync' })
watch(usageWindow, () => resetRelated('used'), { flush: 'sync' })

// The server filters the registration request email exactly; list results
// omit the request body. Check the remaining record identity and status here.
function matchesUserRegistration(log: AuditLog, user: AdminUser): boolean {
  return log.action === 'auth.register' && log.method === 'POST' && log.path === '/api/v1/auth/register' &&
    log.status_code >= 200 && log.status_code < 300 && !!log.client_ip?.trim() &&
    (log.actor_user_id == null || log.actor_user_id === user.id) &&
    Date.parse(log.created_at) >= Date.parse(user.created_at)
}

async function load() {
  if (loading.value || saving.value) return
  loading.value = true
  loadFailed.value = false
  notice.value = ''
  candidates.value = []
  selectedIP.value = ''
  const found = new Map<string, string>()
  try {
    if (!props.user.email.trim() || !Number.isFinite(Date.parse(props.user.created_at))) return
    for (let page = 1; ; page++) {
      const result = await adminAPI.audit.list({
        registration_email: props.user.email, start_time: props.user.created_at,
        success: 'true', page, page_size: 200
      })
      if (disposed) return
      for (const log of result.items || []) {
        if (!matchesUserRegistration(log, props.user)) continue
        const address = log.client_ip.trim()
        if (!found.has(address)) found.set(address, log.created_at)
      }
      if (page >= result.pages) break
    }
    candidates.value = [...found].map(([ip, createdAt]) => ({ ip, createdAt, valid: validLiteralIP(ip) }))
    const valid = candidates.value.filter(candidate => candidate.valid)
    if (valid.length) void fetchBatch(valid.map(candidate => candidate.ip))
    if (valid.length === 1) selectedIP.value = valid[0].ip
  } catch (error) {
    if (disposed) return
    loadFailed.value = true
    notice.value = `${t(`${prefix}.lookupFailed`)} ${extractApiErrorMessage(error, t('common.error'))}`
  } finally {
    loading.value = false
  }
}

async function confirm() {
  if (disposed || !canConfirm.value) return
  saving.value = true
  notice.value = ''
  try {
    const result = await adminAPI.settings.appendRegistrationIPBlacklist(selectedIP.value)
    appStore.showSuccess(t(`${prefix}.${result.added ? 'addSuccess' : 'alreadyAdded'}`))
    dispose()
    emit('close')
  } catch (error) {
    const code = extractApiErrorCode(error)
    const message = extractApiErrorMessage(error, t('common.error'))
    const key = code === 'REGISTRATION_IP_BLACKLIST_CHANGED' ? 'appendConflict'
      : code === 'REGISTRATION_IP_BLACKLIST_INVALID' ? 'appendInvalid' : 'appendFailed'
    notice.value = `${t(`${prefix}.${key}`)} ${message}`
  } finally {
    saving.value = false
  }
}

function dispose() {
  disposed = true
  resetRelated('registered')
  resetRelated('used')
}
function close() {
  if (!saving.value) {
    dispose()
    emit('close')
  }
}

// Mounted only after clicking the investigation button, not during list loading.
onMounted(load)
onUnmounted(dispose)
</script>
