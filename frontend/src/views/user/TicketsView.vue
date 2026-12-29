<template>
  <component :is="owner ? 'section' : AppLayout">
    <div class="space-y-4">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <nav class="flex gap-2" :aria-label="t(admin ? 'tickets.management' : 'tickets.personal')">
          <button v-for="tab in props.admin ? ['open', 'archive', 'finance'] : ['open', 'archive']" :key="tab" type="button" class="btn"
            :class="section === tab ? 'btn-primary' : 'btn-secondary'" :aria-pressed="section === tab"
            :disabled="busy" @click="switchSection(tab)">
            {{ t(tab === 'finance' ? 'enterprise.financeTickets' : 'tickets.' + tab) }}
            <span v-if="tab === 'finance' && auth.tickets?.finance" class="tabular-nums">{{ auth.tickets.finance }}</span>
          </button>
        </nav>
        <button v-if="!admin" type="button" class="btn btn-primary" :disabled="busy" @click="creating = true">
          <Icon name="plus" size="sm" /> {{ t('tickets.create') }}
        </button>
      </div>

      <FinanceTickets v-if="section === 'finance'" :key="auth.user?.id + ':' + financeCompanyId" :company-id="financeCompanyId"
        @close-company="router.replace({ query: { tab: 'finance' } })" />
      <template v-else>
      <form class="card flex flex-wrap items-center gap-3 p-4" @submit.prevent="loadList(1)">
        <input v-model="search" type="search" class="input min-w-40 flex-1"
          :aria-label="t('common.search')" :placeholder="t(admin ? 'tickets.adminSearch' : 'tickets.search')" />
        <input v-if="props.admin" v-model.trim="siteFilter" class="input w-32" type="text" inputmode="numeric"
          pattern="[1-9][0-9]*" :aria-label="t('tickets.siteNumber')" :placeholder="t('tickets.siteNumber')" />
        <select v-model="filter" class="input w-auto" :aria-label="t('tickets.status')" @change="loadList(1)">
          <option value="">{{ t('tickets.all') }}</option>
          <option v-for="state in filters" :key="state" :value="state">{{ t('tickets.' + state) }}</option>
        </select>
        <button type="submit" class="btn btn-secondary" :disabled="busy">{{ t('common.search') }}</button>
        <button type="button" class="btn btn-secondary" :disabled="busy" :title="t('common.refresh')"
          :aria-label="t('common.refresh')" @click="loadList(page)">
          <Icon name="refresh" size="md" :class="{ 'animate-spin': loading }" />
        </button>
      </form>

      <p v-if="listError" class="text-sm text-red-600" role="alert">{{ listError }}</p>
      <div v-if="undo" class="card flex items-center justify-between gap-2 p-3" role="status">
        <span>#{{ undo.id }} · {{ status(undo) }}</span>
        <button class="btn btn-secondary" :disabled="busy" @click="change(undo, 'undo')">{{ t('tickets.undo') }}</button>
      </div>
      <div v-if="limit.length && !creating && !detail" class="card p-4 text-amber-700 dark:text-amber-300" role="alert">
        {{ t('tickets.limit') }}
        <button v-for="entry in limit" :key="entry.id" class="block break-words text-left underline" @click="open(entry.id)">
          #{{ entry.id }} {{ entry.title }}
        </button>
      </div>
      <div class="card divide-y divide-gray-100 dark:divide-dark-700">
        <p v-if="!loading && !listError && !items.length" class="p-8 text-center text-sm text-gray-500">{{ t('tickets.empty') }}</p>
        <div v-for="item in items" :key="item.id" class="flex items-center gap-3 p-4">
          <button type="button" class="min-w-0 flex-1 space-y-1 text-left" :disabled="busy" @click="open(item.id)">
            <div class="flex flex-wrap items-center gap-2 text-xs text-gray-500">
              <span>#{{ item.id }}</span>
              <span v-if="admin">{{ siteLabel(item) }} · {{ item.email || '#' + item.user_id }}</span>
              <span class="badge" :class="item.pending ? 'badge-warning' : 'badge-primary'">{{ status(item) }}</span>
              <span v-if="item.unread" class="badge badge-danger">{{ t('tickets.unread') }}</span>
            </div>
            <div class="break-words font-medium text-gray-900 dark:text-white">{{ item.title }}</div>
            <div class="truncate text-sm text-gray-500">{{ item.preview }}</div>
            <div class="text-xs text-gray-400">{{ formatDateTime(item.updated_at) }}</div>
          </button>
          <button v-if="item.status === 'open'" type="button" class="flex min-h-14 min-w-16 flex-col items-center justify-center gap-1 rounded-xl bg-emerald-50 px-2 text-sm font-medium text-emerald-700 hover:bg-emerald-100 disabled:opacity-50 dark:bg-emerald-900/30 dark:text-emerald-300"
            :disabled="busy" :aria-label="t('tickets.' + finish) + ' #' + item.id" @click="change(item, finish)">
            <Icon name="check" class="h-7 w-7" :stroke-width="2.5" />
            {{ t('tickets.' + finish) }}
          </button>
          <button v-else type="button" class="btn btn-secondary" :disabled="busy" @click="change(item, 'reopen')">
            {{ t('tickets.reopen') }}
          </button>
        </div>
      </div>
      <div v-if="more || page > 1" class="flex justify-center gap-3">
        <button class="btn btn-secondary" :disabled="busy || page === 1" @click="loadList(page - 1)">{{ t('tickets.previous') }}</button>
        <button class="btn btn-secondary" :disabled="busy || !more" @click="loadList(page + 1)">{{ t('tickets.next') }}</button>
      </div>
      </template>
    </div>

    <BaseDialog :show="creating" :title="t('tickets.create')" width="wide" @close="closeCreate">
      <form class="space-y-4" @submit.prevent="create">
        <div v-if="orderID || errorID" class="flex items-center justify-between gap-2 text-sm">
          <span>{{ t(orderID ? 'tickets.order' : 'tickets.error') }} #{{ orderID || errorID }}</span>
          <button type="button" class="text-primary-600" :disabled="busy" @click="clearLink">{{ t('tickets.unlink') }}</button>
        </div>
        <input v-model="title" class="input" :disabled="busy" :placeholder="t('tickets.title')" :aria-label="t('tickets.title')" required />
        <TicketComposer v-model:text="draft" v-model:files="uploads" :busy="busy">
          <button type="submit" class="btn btn-primary ml-auto" :disabled="busy || !title.trim() || !hasContent">{{ t('common.submit') }}</button>
        </TicketComposer>
        <div v-if="limit.length" class="space-y-2 text-sm text-amber-700 dark:text-amber-300" role="alert">
          <p>{{ t('tickets.limit') }}</p>
          <button v-for="entry in limit" :key="entry.id" type="button" class="block break-words text-left underline"
            @click="creating = false; open(entry.id)">#{{ entry.id }} {{ entry.title }}</button>
        </div>
        <p v-if="error" role="alert" class="text-sm text-red-600">{{ error }}</p>
      </form>
    </BaseDialog>

    <BaseDialog :show="!!detail" :title="detail?.item.title || ''" width="wide" @close="closeDetail">
      <div v-if="detail" class="space-y-4">
        <div class="flex flex-wrap items-center gap-2 text-sm text-gray-500">
          <span>#{{ detail.item.id }} · {{ status(detail.item) }}</span>
          <template v-if="admin && detail.item.site_id && detail.item.user_id">
            <RouterLink class="text-primary-600 hover:underline" :to="customerURL(detail.item)">
              {{ t('partner.books.title') }} · #{{ detail.item.user_id }}
            </RouterLink>
            <RouterLink v-if="detail.item.order_id" class="text-primary-600 hover:underline"
              :to="customerURL(detail.item, 'orders', detail.item.order_id)">
              {{ t('tickets.order') }} #{{ detail.item.order_id }}
            </RouterLink>
            <RouterLink v-if="detail.item.error_id" class="text-primary-600 hover:underline"
              :to="customerURL(detail.item, 'errors', detail.item.error_id)">
              {{ t('tickets.error') }} #{{ detail.item.error_id }}
            </RouterLink>
          </template>
          <template v-else>
            <span v-if="detail.item.order_id">{{ t('tickets.order') }} #{{ detail.item.order_id }}</span>
            <span v-if="detail.item.error_id">{{ t('tickets.error') }} #{{ detail.item.error_id }}</span>
          </template>
          <button class="btn btn-secondary ml-auto" :disabled="busy" @click="open(detail.item.id)">{{ t('common.refresh') }}</button>
        </div>
        <button v-if="detail.more" class="btn btn-secondary" :disabled="busy" @click="open(detail.item.id, detail.messages[detail.messages.length - 1]?.id)">
          {{ t('tickets.older') }}
        </button>
        <article v-for="message in [...detail.messages].reverse()" :key="message.id"
          class="space-y-2 rounded-xl p-3" :class="message.staff ? 'bg-primary-50 dark:bg-primary-900/20' : 'bg-gray-50 dark:bg-dark-800'">
          <header class="flex flex-wrap items-center gap-2 text-xs text-gray-500 dark:text-gray-400">
            <span class="font-medium">{{ author(message) }}</span>
            <span>{{ formatDateTime(message.time) }}</span>
            <span v-if="admin && message.revisions?.length">{{ t('tickets.edited') }}</span>
            <button v-if="props.admin && message.revision_id" class="ml-auto text-primary-600 dark:text-primary-400"
              :disabled="busy" @click="edit(message)">{{ t('tickets.edit') }}</button>
          </header>
          <p v-if="message.body" class="whitespace-pre-wrap break-words text-sm">{{ message.body }}</p>
          <div v-if="message.images?.length" class="flex flex-wrap gap-2">
            <TicketPhoto v-for="image in message.images" :key="image.id" :admin="scope"
              :session-guard="identity.isCurrent" :ticket-id="detail.item.id" :message-id="message.id" :image-id="image.id" />
          </div>
          <p v-if="message.action !== 'create' && message.action !== 'reply'" class="text-sm">{{ t('tickets.' + message.action) }}</p>
          <details v-if="admin && message.revisions?.length" class="text-sm">
            <summary class="cursor-pointer">{{ t('tickets.history') }}</summary>
            <p class="whitespace-pre-wrap break-words">{{ t('tickets.original') }} · {{ message.original }}</p>
            <div v-for="rev in message.revisions" :key="rev.id" class="mt-2 border-t pt-2">
              <span class="text-xs text-gray-500">#{{ rev.actor_id }} · {{ formatDateTime(rev.time) }}</span>
              <p class="whitespace-pre-wrap break-words">{{ rev.body }}</p>
            </div>
          </details>
        </article>
        <form v-if="editing" class="space-y-2" @submit.prevent="saveEdit">
          <textarea v-model="editText" class="input min-h-28" :disabled="busy" :aria-label="t('tickets.edit')" />
          <div class="flex gap-2">
            <button class="btn btn-primary" :disabled="busy || !editText.trim()">{{ t('common.save') }}</button>
            <button type="button" class="btn btn-secondary" :disabled="busy" @click="editing = null">{{ t('common.cancel') }}</button>
          </div>
        </form>
        <template v-else-if="detail.item.status === 'open'">
          <TicketComposer v-model:text="replyText" v-model:files="replyFiles" :busy="busy">
            <button type="button" class="btn btn-primary" :disabled="busy || !canReply" @click="reply('reply')">{{ t('tickets.reply') }}</button>
            <button v-if="admin" type="button" class="btn btn-secondary" :disabled="busy || !canReply" @click="reply('reply_close')">{{ t('tickets.reply_close') }}</button>
          </TicketComposer>
          <div class="flex justify-end gap-2">
            <button v-if="!admin" class="btn btn-secondary" :disabled="busy" @click="change(detail.item, 'close')">{{ t('tickets.close') }}</button>
            <button class="btn btn-secondary" :disabled="busy" @click="change(detail.item, finish)">{{ t('tickets.' + finish) }}</button>
          </div>
        </template>
        <button v-else class="btn btn-secondary" :disabled="busy" @click="change(detail.item, 'reopen')">{{ t('tickets.reopen') }}</button>
        <p v-if="limit.length" role="alert" class="text-sm text-amber-700 dark:text-amber-300">{{ t('tickets.limit') }}</p>
        <p v-if="error" role="alert" class="text-sm text-red-600">{{ error }}</p>
      </div>
    </BaseDialog>
  </component>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '@/stores'
import { getAuthToken } from '@/api/auth'
import { captureCanvasIdentity } from '@/features/canvas/session'
import { customerPath } from '@/features/partner/customerRecords'
import { ticketsAPI, type TicketCommand, type TicketDetail, type TicketItem, type TicketMessage, type TicketResult } from '@/api/tickets'
import AppLayout from '@/components/layout/AppLayout.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import FinanceTickets from '@/features/enterprise/FinanceTickets.vue'
import TicketComposer from '@/components/user/TicketComposer.vue'
import TicketPhoto from '@/components/user/TicketPhoto.vue'
import { extractApiErrorMessage } from '@/utils/apiError'
import { formatDateTime } from '@/utils/format'

const props = defineProps<{ admin?: boolean; owner?: boolean }>()
const admin = computed(() => !!props.admin || !!props.owner)
const scope = computed(() => props.owner ? 'owner' as const : admin.value)
const auth = useAuthStore()
let identity = captureCanvasIdentity(auth)
const route = useRoute()
const router = useRouter()
const { t } = useI18n()
const items = ref<TicketItem[]>([])
const section = ref('open')
const financeCompanyId = computed(() => {
  const id = Number(route.query.company_id)
  return props.admin && Number.isSafeInteger(id) && id > 0 ? id : undefined
})
const filter = ref('')
const siteFilter = ref('')
const search = ref('')
const page = ref(1)
const more = ref(false)
const loading = ref(false)
const saving = ref(false)
const busy = computed(() => loading.value || saving.value)
const filters = computed(() => section.value === 'open' ? ['pending', 'answered'] : ['resolved', 'closed'])
const finish = computed(() => admin.value ? 'close' : 'resolve')
const error = ref('')
const listError = ref('')
const limit = ref<NonNullable<TicketResult['limit']>>([])
const undo = ref<TicketItem>()
const creating = ref(false)
const title = ref('')
const draft = ref('')
const uploads = ref<File[]>([])
const orderID = ref(0)
const errorID = ref(0)
const hasContent = computed(() => !!draft.value.trim() || uploads.value.length > 0)
const detail = ref<TicketDetail>()
const replyText = ref('')
const replyFiles = ref<File[]>([])
const canReply = computed(() => !!replyText.value.trim() || replyFiles.value.length > 0)
const editing = ref<TicketMessage | null>(null)
const editText = ref('')
let request = 0
let retry: { signature: string; files: File[]; id: string } | undefined

function status(item: TicketItem) {
  return t('tickets.' + (item.status === 'open' ? item.pending ? 'pending' : 'answered' : item.status))
}

function customerURL(item: TicketItem, book?: 'orders' | 'errors', record?: number) {
  const url = customerPath(item.user_id!, props.admin ? item.site_id : undefined)
  return book && record ? url + '?book=' + book + '&record=' + record : url
}

function siteLabel(item: TicketItem) {
  if (!item.site_id) return t('tickets.main')
  return [item.site_name, '#' + item.site_id].filter(Boolean).join(' ')
}

function author(message: TicketMessage) {
  if (admin.value) return (message.staff ? t('tickets.staff') : t('tickets.customer')) + ' #' + message.actor_id
  if (!message.staff) return t('tickets.me')
  const item = detail.value?.item
  const site = item?.site_id ? siteLabel(item) : ''
  return (site ? site + ' ' : '') + t('tickets.staff') + (message.number ? ' ' + message.number : '')
}

function clearLink() {
  orderID.value = 0
  errorID.value = 0
  if (route.query.order || route.query.error) void router.replace({ path: route.path })
}

function closeCreate() {
  if (saving.value) return
  creating.value = false
  error.value = ''
  limit.value = []
  clearLink()
}

function closeDetail() {
  if (saving.value) return
  if (loading.value) {
    request++
    loading.value = false
  }
  detail.value = undefined
  error.value = ''
  limit.value = []
  editing.value = null
}

function switchSection(tab: string) {
  if (section.value === tab) return
  if (props.admin && (tab === 'finance' || section.value === 'finance')) {
    void router.replace({ query: { ...route.query, tab: tab === 'finance' ? 'finance' : undefined, company_id: undefined } })
  }
  section.value = tab
  filter.value = ''
  undo.value = undefined
  items.value = []
  if (tab !== 'finance') void loadList(1)
}

watch(() => route.query.tab, tab => {
  if (!props.admin) return
  if (tab === 'finance' && section.value !== 'finance') {
    resetPage(true)
    section.value = 'finance'
  } else if (tab !== 'finance' && section.value === 'finance') switchSection('open')
})

async function loadList(next: number) {
  if (!checkSession()) return
  const token = ++request
  loading.value = true
  listError.value = ''
  try {
    const site = props.admin && siteFilter.value ? Number(siteFilter.value) : 0
    if (props.admin && siteFilter.value && (!Number.isSafeInteger(site) || site <= 0)) {
      listError.value = t('tickets.siteNumber')
      return
    }
    const params = {
      ...(site ? { site_id: site } : {}),
      page: next, archive: section.value === 'archive' ? 1 : 0, search: search.value.trim(), status: filter.value
    }
    const applyQueue = props.owner && !params.archive ? auth.ownerQueueReceipt('list') : undefined
    const response = await ticketsAPI.list(scope.value, params, { sessionGuard: identity.isCurrent })
    if (token !== request || !checkSession()) return
    if (!admin.value) {
      for (const item of response.items) item.unread = auth.syncTicket(item)
    } else if (applyQueue) {
      const complete = !params.status && !params.search && next === 1 && !response.more
      const seen = response.items.length + Number(response.more)
      if (complete || seen > (auth.tickets?.partner_open ?? 0)) applyQueue(seen)
    }
    page.value = next
    items.value = response.items
    more.value = response.more
  } catch (err) {
    if (token === request && checkSession()) listError.value = extractApiErrorMessage(err, t('tickets.loadError'))
  } finally {
    if (token === request) loading.value = false
  }
}

async function open(id: number, before?: number) {
  if (!checkSession()) return
  const token = ++request
  loading.value = true
  error.value = ''
  listError.value = ''
  limit.value = []
  try {
    const data = await ticketsAPI.detail(scope.value, id, before, { sessionGuard: identity.isCurrent })
    if (token !== request || !checkSession()) return
    if (!admin.value) data.item.unread = auth.syncTicket(data.item)
    const index = items.value.findIndex(item => item.id === id)
    if (before && detail.value?.item.id === id) {
      // Older pages must not advance the version of the conversation on screen.
      detail.value.messages.push(...data.messages)
      detail.value.more = data.more
      if (data.item.unread) detail.value.item.unread = true
    } else {
      if (detail.value?.item.id !== id) {
        replyText.value = ''
        replyFiles.value = []
        editing.value = null
      } else if (editing.value) {
        editing.value = data.messages.find(message => message.id === editing.value?.id) ?? null
      }
      detail.value = data
      if (index >= 0) {
        if (matchesFilter(data.item)) items.value[index] = data.item
        else items.value.splice(index, 1)
      }
    }
    if (data.read_through && !admin.value) {
      await nextTick()
      if (token !== request || !checkSession()) return
      const current = identity.isCurrent
      const receipt = await ticketsAPI.read(id, data.read_through, { sessionGuard: current })
      if (!current(getAuthToken())) return
      const unread = receipt.unread || auth.syncTicket({ id, answer_id: data.read_through, unread: false })
      if (token !== request || !checkSession()) return
      if (detail.value?.item.id === id) detail.value.item.unread = unread
    }
  } catch (err) {
    if (token !== request || !checkSession()) return
    const message = extractApiErrorMessage(err, t('tickets.loadError'))
    if (detail.value) error.value = message
    else listError.value = message
  } finally {
    if (token === request) loading.value = false
  }
}

function matchesFilter(item: TicketItem) {
  if ((item.status === 'open') !== (section.value === 'open')) return false
  if (!filter.value) return true
  return filter.value === (item.status === 'open' ? item.pending ? 'pending' : 'answered' : item.status)
}

function updateItem(item: TicketItem, result: TicketResult, action: TicketCommand['action']) {
  const wasOpen = item.status === 'open'
  const isOpen = result.status === 'open'
  const event = result.event
  Object.assign(item, { status: result.status, version: result.version, pending: result.pending, answered: result.answered })
  if (event) {
    item.updated_at = event.time
    if (action === 'reply' || action === 'reply_close') item.preview = event.body || t('tickets.image')
  }
  const delta = Number(isOpen) - Number(wasOpen)
  if (delta && !result.replayed) {
    if (props.admin || auth.isAdmin) auth.updateTickets({ managed: delta })
  }
  if (delta) {
    items.value = items.value.filter(row => row.id !== item.id)
    undo.value = isOpen ? undefined : { ...item }
  }
  if (!delta && filter.value && !matchesFilter(item)) items.value = items.value.filter(row => row.id !== item.id)
  if (detail.value?.item.id === item.id && event && action !== 'edit') detail.value.messages.unshift(event)
}

async function submit(id: number, command: Omit<TicketCommand, 'request_id'>, files: File[] = []) {
  if (busy.value || !checkSession()) return
  const token = request
  const signature = JSON.stringify([id, command])
  if (!retry || retry.signature !== signature || ((files.length > 0 || retry.files.length > 0) && retry.files !== files)) {
    retry = { signature, files, id: globalThis.crypto?.randomUUID?.() ?? Date.now() + '-' + Math.random().toString(36).slice(2) }
  }
  saving.value = true
  error.value = ''
  listError.value = ''
  limit.value = []
  try {
    const staff = scope.value
    const applyQueue = staff === 'owner' ? auth.ownerQueueReceipt('change') : undefined
    const current = identity.isCurrent
    const result = await ticketsAPI.submit(staff, id, { ...command, request_id: retry.id }, files, { sessionGuard: current })
    // The ticket has been saved even if the original page was closed before the response.
    if (!result.limit?.length && current(getAuthToken())) {
      if (result.partner_open !== undefined) applyQueue?.(result.partner_open)
      if (!staff) auth.syncTicket({ ...result, answer_id: 0, unread: false })
    }
    if (token !== request || !checkSession()) return
    retry = undefined
    if (result.limit?.length) {
      limit.value = result.limit
      return
    }
    if (result.replayed && id) {
      if (detail.value) await open(id)
      else await loadList(page.value)
      if (!checkSession()) return
    }
    return result
  } catch (err) {
    if (token !== request || !checkSession()) return
    const message = extractApiErrorMessage(err, t('tickets.submitError'))
    const reason = (err as { reason?: string }).reason
    if (id && (reason === 'TICKET_CHANGED' || reason === 'TICKET_CLOSED' || reason === 'TICKET_EDITED')) {
      retry = undefined
      if (detail.value) await open(id)
      else await loadList(page.value)
    }
    if (creating.value || detail.value) error.value = message
    else listError.value = message
  } finally {
    saving.value = false
  }
}

async function create() {
  const result = await submit(0, { action: 'create', title: title.value.trim(), body: draft.value,
    order_id: orderID.value || undefined, error_id: errorID.value || undefined }, uploads.value)
  if (!result) return
  if (!result.replayed && auth.isAdmin) auth.updateTickets({ managed: 1 })
  const item: TicketItem = { ...result, title: title.value.trim(), preview: draft.value || t('tickets.image'),
    unread: false, answer_id: 0, updated_at: result.event?.time ?? new Date().toISOString(), order_id: orderID.value, error_id: errorID.value }
  title.value = ''
  draft.value = ''
  uploads.value = []
  closeCreate()
  if (section.value !== 'open' || page.value > 1 || filter.value || search.value.trim()) {
    items.value = []
    more.value = false
  }
  section.value = 'open'
  filter.value = ''
  search.value = ''
  page.value = 1
  if (result.replayed) {
    await loadList(1)
  } else if (!items.value.some(row => row.id === item.id)) {
    items.value.unshift(item)
  }
}

async function change(item: TicketItem, action: TicketCommand['action']) {
  const result = await submit(item.id, { action, version: item.version })
  if (!result) return
  updateItem(item, result, action)
  if (result.status !== 'open') closeDetail()
  if (action === 'undo') {
    undo.value = undefined
    if (matchesFilter(item) && !items.value.some(row => row.id === item.id)) items.value.unshift(item)
  }
}

async function reply(action: 'reply' | 'reply_close') {
  if (!detail.value) return
  const item = detail.value.item
  const result = await submit(item.id, { action, body: replyText.value, version: item.version }, replyFiles.value)
  if (!result) return
  updateItem(item, result, action)
  replyText.value = ''
  replyFiles.value = []
  if (action === 'reply_close') closeDetail()
}

function edit(message: TicketMessage) {
  editing.value = message
  editText.value = message.body
}

async function saveEdit() {
  if (!editing.value || !detail.value) return
  const target = editing.value
  const result = await submit(detail.value.item.id, {
    action: 'edit', version: detail.value.item.version, revision_id: target.revision_id, target_id: target.id, body: editText.value
  })
  if (!result) return
  const current = detail.value.messages.find(message => message.id === target.id)
  if (current && result.event) {
    const event = result.event
    current.original ??= current.body
    current.revisions ??= []
    current.revisions.push({ id: event.id, actor_id: event.actor_id!, body: event.body, time: event.time })
    current.body = event.body
    current.revision_id = event.id
    if (detail.value.messages.find(message => message.action === 'reply' || message.action === 'reply_close' || message.action === 'create')?.id === target.id) {
      detail.value.item.preview = event.body
    }
  }
  updateItem(detail.value.item, result, 'edit')
  editing.value = null
}

watch(() => [route.query.order, route.query.error], () => {
  if (admin.value) return
  orderID.value = Number(route.query.order) || 0
  errorID.value = Number(route.query.error) || 0
  if (orderID.value || errorID.value) {
    title.value = t(orderID.value ? 'tickets.order' : 'tickets.error') + ' #' + (orderID.value || errorID.value)
    creating.value = true
  }
}, { immediate: true })

function resetPage(clearDraft: boolean) {
  request++
  loading.value = false
  saving.value = false
  retry = undefined
  closeDetail()
  if (clearDraft) {
    closeCreate()
    title.value = ''
    draft.value = ''
    uploads.value = []
    replyText.value = ''
    replyFiles.value = []
    editText.value = ''
  }
  section.value = 'open'
  filter.value = ''
  search.value = ''
  siteFilter.value = ''
  undo.value = undefined
  items.value = []
  listError.value = ''
  page.value = 1
  more.value = false
}

function checkSession() {
  if (identity.isCurrent(getAuthToken())) return true
  resetPage(true)
  listError.value = t('auth.reloginRequired')
  return false
}

watch([admin, () => auth.user?.id, () => auth.logoutVersion], (_, previous) => {
  resetPage(!!previous?.length || admin.value)
  identity = captureCanvasIdentity(auth)
  if (props.admin && route.query.tab === 'finance') section.value = 'finance'
  else if (auth.user?.id) void loadList(1)
}, { immediate: true, flush: 'sync' })

onMounted(() => window.addEventListener('storage', checkSession))
onBeforeUnmount(() => {
  window.removeEventListener('storage', checkSession)
  request++
})
</script>
