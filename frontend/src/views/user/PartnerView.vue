<template>
  <AppLayout>
    <div class="space-y-6">
      <div v-if="busy && !workspace" class="flex justify-center py-12">
        <div class="h-8 w-8 animate-spin rounded-full border-2 border-primary-500 border-t-transparent"></div>
      </div>
      <div v-else-if="!workspace" class="card space-y-3 p-6">
        <p role="alert">{{ failure }}</p>
        <button class="btn btn-secondary" @click="load(false)">{{ t('partner.refresh') }}</button>
      </div>
      <div v-else-if="!workspace.site" class="card space-y-5 p-6">
        <h2 class="text-lg font-semibold">{{ t('partner.progress') }}</h2>
        <template v-if="workspace.policy.enabled">
          <p>{{ t('partner.either') }}</p>
          <div class="grid gap-6 sm:grid-cols-2">
            <div v-for="row in progress" :key="row.label" class="min-w-0">
              <span class="text-sm text-gray-500">{{ row.label }}</span>
              <p class="my-2 text-2xl font-semibold tabular-nums">{{ row.current }} / {{ row.goal }}</p>
              <progress class="h-2 w-full accent-primary-600" :value="row.goal === 0 ? 1 : Math.min(row.current, row.goal)" :max="row.goal || 1" />
              <p v-if="row.current < row.goal" class="text-sm text-gray-500">
                {{ t(row.unit, { amount: row.unit === 'partner.daysLeft' ? row.goal - row.current : Number((row.goal - row.current).toFixed(8)) }) }}
              </p>
            </div>
          </div>
          <p class="text-sm text-gray-500">{{ t('partner.rechargeHint') }}</p>
          <p v-if="workspace.eligible && workspace.ready !== false" class="text-sm text-emerald-600">{{ t('partner.qualified') }}</p>
          <p v-if="workspace.ready === false" class="text-sm text-amber-700 dark:text-amber-300">{{ t('partner.entryPending') }}</p>
          <button type="button" class="btn btn-primary" :disabled="!workspace.eligible || workspace.ready === false || busy" @click="load(true)">{{ t('partner.create') }}</button>
        </template>
        <p v-else>{{ t('partner.closed') }}</p>
        <button type="button" class="btn btn-secondary ml-2" :disabled="busy" @click="load(false)">{{ t('partner.refresh') }}</button>
      </div>
      <template v-else>
        <nav class="flex flex-nowrap gap-2 overflow-x-auto pb-1 sm:flex-wrap" :aria-label="t('partner.title')">
          <button v-for="tab in visibleTabs" :key="tab" type="button" class="btn shrink-0 whitespace-nowrap" :class="tab === current ? 'btn-primary' : 'btn-secondary'"
            :aria-pressed="tab === current" @click="current = tab">{{ tab === 'tickets' ? t('tickets.management') : tab === 'home' || tab === 'settings' || tab === 'wallet' || tab === 'guide' ? t('partner.' + tab) : t('partner.admin.' + tab) }}<span v-if="tab === 'tickets' && auth.tickets?.partner_open" class="ml-1 rounded-full bg-amber-700 px-2 text-xs text-white">{{ auth.tickets.partner_open }}</span></button>
        </nav>
        <div v-show="current === 'home'" class="card space-y-4 p-6">
          <h2 class="break-words text-xl font-semibold">{{ workspace.site.name || (workspace.site.temporary ? t('partner.home') : workspace.site.host) }}</h2>
          <p v-if="workspace.site.addresses?.web?.length || !workspace.site.temporary">{{ t('partner.address') }} · {{ workspace.site.host }}</p>
          <button v-if="workspace.ready && workspace.policy.enabled && !workspace.site.published && !workspace.site.addresses && workspace.site.host.endsWith('.localhost')"
            type="button" :disabled="busy" class="btn btn-secondary" @click="load(true)">{{ t('partner.assignBackup') }}</button>
          <div v-if="workspace.site.temporary" class="rounded-lg border border-gray-200 p-4 dark:border-dark-700">
            <p class="font-medium">{{ t('partner.backup') }}</p>
            <p class="mt-1 text-sm text-gray-500">{{ t('partner.backupHint') }}</p>
            <div class="mt-2 flex flex-wrap items-center gap-3">
              <span class="min-w-0 select-all break-all">{{ workspace.site.temporary }}</span>
              <a :href="workspace.site.temporary" class="btn btn-secondary btn-sm" target="_blank" rel="noopener noreferrer">{{ t('partner.inspect') }}</a>
            </div>
          </div>
          <div class="flex flex-wrap items-center justify-between gap-3 border-y border-gray-200 py-4 dark:border-dark-600">
            <div>
              <p class="font-medium">{{ t('partner.topUp.balance') }} · {{ workspace.site.name || (workspace.site.temporary ? t('partner.home') : workspace.site.host) }}</p>
              <p class="text-sm text-gray-500">¥{{ workspace.site.wallet_balance ?? 0 }}</p>
            </div>
            <button type="button" class="btn btn-primary" data-testid="wallet-shortcut" @click="current = 'wallet'">
              {{ t('partner.topUp.shortcut') }}
            </button>
          </div>
          <p v-if="!workspace.policy.enabled">{{ t('partner.pausedAll') }}</p>
          <p v-else-if="workspace.site.admin_paused">{{ t('partner.adminPaused') }}</p>
          <p v-else-if="workspace.site.owner_paused">{{ t('partner.ownerPaused') }}</p>
          <p v-else>{{ t(workspace.site.state === 'active' ? 'partner.active' : 'partner.paused') }}</p>
          <button class="btn btn-secondary" type="button" data-testid="owner-state" :disabled="busy" @click="toggleSite">
            {{ t(workspace.site.owner_paused ? 'partner.ownerResume' : 'partner.ownerPause') }}
          </button>
          <p v-if="workspace.site.pause_reason" class="break-all text-gray-500">{{ workspace.site.pause_reason }}</p>
          <div class="flex flex-wrap gap-2">
            <a data-testid="open-site" v-if="previewURL && previewURL !== workspace.site.temporary" :href="previewURL" target="_blank" rel="noopener noreferrer" class="btn btn-primary">{{ t('partner.openSite') }}</a>
            <button type="button" class="btn btn-secondary" @click="current = 'settings'">{{ t('partner.settings') }}</button>
            <button type="button" class="btn btn-secondary" @click="current = 'guide'">{{ t('partner.guide') }}</button>
          </div>
        </div>
        <TicketsView v-if="current === 'tickets'" owner />
        <PartnerGuide v-if="current === 'guide'" :site="workspace.site" :tools="workspace.policy.tools" :origin="shareURL"
          @wallet="current = 'wallet'" />
        <PartnerWallet v-if="current === 'wallet'" :site="workspace.site" @balance="workspace.site.wallet_balance = $event" />
        <PartnerFinance v-if="current === 'finance'" @balance="workspace.site.wallet_balance = $event" />
        <PartnerInvitations v-if="current === 'codes'" :key="'codes'" balance-codes :paused="!operating" />
        <form v-show="current === 'settings'" class="card space-y-5 p-5" @submit.prevent="save">
          <label v-if="workspace.policy.collection_enabled" class="flex items-center gap-2">
            <input v-model="form.online_payment" type="checkbox" />
            {{ t('partner.online.accept', { rate: workspace.policy.collection_rate }) }}
          </label>
          <label class="block"><span class="input-label">{{ t('partner.name') }}</span>
            <input v-model="form.name" class="input" />
          </label>
          <div class="space-y-1">
            <label for="partner-logo" class="input-label">{{ t('partner.logo') }}</label>
            <ImageUpload :model-value="form.logo?.startsWith('data:image/') ? form.logo : ''" mode="image" size="sm"
              :hint="t('community.imageHelp')" @update:model-value="form.logo = $event" />
            <input v-if="!form.logo?.startsWith('data:image/')" id="partner-logo" v-model="form.logo" class="input" />
          </div>
          <SiteAddressFields v-model="form.requested_addresses" />
          <p class="text-sm text-gray-500">{{ t('partner.saveDraft') }}</p>
          <div v-if="workspace.site.published && workspace.site.domain_proof && (requestedNames.length || liveNames.size) && draftSaved" class="space-y-3">
            <p class="text-sm">{{ t(requestedNames.length ? 'partner.verifyHelp' : 'partner.retainBackup') }}</p>
            <div v-for="origin in requestedNames" :key="origin" class="rounded-lg bg-gray-50 p-3 text-sm dark:bg-dark-800">
              <p class="break-all font-medium">{{ origin }}</p>
              <template v-if="!liveNames.has(origin)">
                <p class="mt-1 select-all break-all">TXT · _sub2api.{{ origin }}</p>
                <p class="select-all break-all">sub2api={{ workspace.site.domain_proof }}</p>
                <p class="mt-1 select-all break-all">{{ t('partner.pointAt') }} {{ workspace.policy.domain_suffix }}</p>
              </template>
              <span v-else class="text-emerald-600">{{ t('partner.addressLive') }}</span>
            </div>
            <button type="button" :disabled="busy || !draftSaved || blockedSwitch" class="btn btn-secondary" @click="activateDomains">
              {{ t(verifying ? 'partner.verifying' : requestedNames.length ? 'partner.checkAndEnable' : 'partner.retireCustom') }}
            </button>
            <p v-if="waitSeconds" class="text-sm text-amber-700 dark:text-amber-300">
              {{ t('partner.switchIn') }} <time class="font-mono tabular-nums">{{ remainingTime }}</time>
            </p>
            <p v-if="addressMessage" role="status" class="text-sm">{{ addressMessage }}</p>
          </div>
          <div v-if="workspace.site.addresses && (workspace.site.addresses.web?.length || workspace.site.addresses.api?.length)" class="space-y-1 text-sm">
            <p class="font-medium text-emerald-700 dark:text-emerald-400">{{ t('partner.activeAddresses') }}</p>
            <p v-if="workspace.site.addresses.web?.length" class="break-words [overflow-wrap:anywhere]">{{ t('partner.webAddresses') }} · {{ workspace.site.addresses.web.join(' · ') }}</p>
            <p class="break-words [overflow-wrap:anywhere]">{{ t('partner.apiAddresses') }} · {{ (workspace.site.addresses.api?.length ? workspace.site.addresses.api : workspace.site.addresses.web?.slice(0, 1) ?? []).join(' · ') }}</p>
          </div>
          <SiteBrandEditor partner v-model="form.site_brand" />
          <button type="submit" class="btn btn-primary" :disabled="busy">{{ t('partner.save') }}</button>
        </form>
        <PartnerInvitations v-if="current === 'invitations'" key="invitations" />
        <PartnerRegistrationEditor v-if="current === 'registration'" />
        <PartnerGroups v-if="operating && current === 'groups'" />
        <PartnerRecords :paused="!operating" v-if="current === 'customers' || current === 'events'" :key="current" :mode="current" @balance="workspace.site.wallet_balance = $event" />
      </template>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import PartnerWallet from '@/features/partner/components/PartnerWallet.vue'
import PartnerInvitations from '@/features/partner/components/PartnerInvitations.vue'
import PartnerRegistrationEditor from '@/features/partner/components/PartnerRegistrationEditor.vue'
import PartnerGroups from '@/features/partner/components/PartnerGroups.vue'
import PartnerFinance from '@/features/partner/components/PartnerFinance.vue'
import PartnerRecords from '@/features/partner/components/PartnerRecords.vue'
import { computed, defineAsyncComponent, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import ImageUpload from '@/components/common/ImageUpload.vue'
import { useAuthStore } from '@/stores/auth'
import PartnerGuide from '@/features/partner/components/PartnerGuide.vue'
import SiteAddressFields from '@/features/brand/components/SiteAddressFields.vue'
import SiteBrandEditor from '@/features/brand/components/SiteBrandEditor.vue'
import { getWorkspace, setOwnerState, enableDomains, saveBrand, type PartnerSite, type PartnerWorkspace } from '@/api/partner'
import { useAppStore } from '@/stores/app'
import { extractApiErrorMessage } from '@/utils/apiError'

const { t } = useI18n()
const appStore = useAppStore()
const workspace = ref<PartnerWorkspace>()
const busy = ref(false)
const failure = ref('')
const TicketsView = defineAsyncComponent(() => import('./TicketsView.vue'))
const auth = useAuthStore()
const tabs = ['home', 'settings', 'wallet', 'finance', 'codes', 'groups', 'registration', 'invitations', 'customers', 'events', 'tickets', 'guide'] as const
const operating = computed(() => !!workspace.value?.policy.enabled && workspace.value.site?.state === 'active')
const visibleTabs = computed(() => tabs.filter(tab => tab !== 'groups' || operating.value))
const current = ref<typeof tabs[number]>('home')
const form = ref<Pick<PartnerSite, 'name' | 'logo' | 'site_brand' | 'requested_addresses' | 'online_payment'>>({ name: '', logo: '', site_brand: {} })
const verifying = ref(false)
const addressMessage = ref('')
const draftSaved = computed(() => {
  const saved = workspace.value?.site?.requested_addresses
  return JSON.stringify(structuredCloneForAddresses(saved)) === JSON.stringify(form.value.requested_addresses)
})
const hostNames = (values?: { web?: string[]; api?: string[] }) => {
  const all = [...(values?.web ?? []), ...(values?.api ?? [])]
  const hostnames = all.map(value => {
    const raw = value.trim()
    if (!raw) return ''
    try {
      const address = new URL(raw.includes('://') ? raw : 'https://' + raw)
      return address.hostname.replace(/\.$/, '')
    } catch {
      // Invalid drafts can still be saved along with the site's brand.
      return ''
    }
  })
  return [...new Set(hostnames.filter(Boolean))]
}
const requestedNames = computed(() => hostNames(workspace.value?.site?.requested_addresses))
const liveNames = computed(() => new Set(hostNames(workspace.value?.site?.addresses)))

const waitSeconds = ref(0)
let timer: ReturnType<typeof setInterval> | undefined

function stopClock() {
  if (timer !== undefined) clearInterval(timer)
  timer = undefined
}

function startClock(seconds: number) {
  stopClock()
  waitSeconds.value = seconds
  if (seconds <= 0) return
  const deadline = Date.now() + seconds * 1000
  timer = setInterval(() => {
    waitSeconds.value = Math.max(0, Math.ceil((deadline - Date.now()) / 1000))
    if (!waitSeconds.value) stopClock()
  }, 1000)
}

onUnmounted(stopClock)
const remainingTime = computed(() =>
  [Math.floor(waitSeconds.value / 60), waitSeconds.value % 60].map(num => String(num).padStart(2, '0')).join(':')
)
const blockedSwitch = computed(() => {
  if (!waitSeconds.value) return false
  const next = new Set(requestedNames.value)
  return requestedNames.value.some(host => !liveNames.value.has(host)) &&
    [...liveNames.value].some(host => !next.has(host))
})

async function toggleSite() {
  const site = workspace.value?.site
  if (!site || busy.value) return
  const active = !!site.owner_paused
  if (!window.confirm(t(active ? 'partner.confirmOwnerResume' : 'partner.confirmOwnerPause'))) return
  busy.value = true
  try {
    Object.assign(site, await setOwnerState(active))
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error, t('common.saveFailed')))
  } finally {
    busy.value = false
  }
}

const previewURL = computed(() => {
  const w = workspace.value
  if (!w?.policy.enabled || w.site?.state !== 'active' || !w.site.host) return ''
  if (w.site.addresses?.api?.length && !w.site.addresses.web?.length) return w.site.temporary || ''
  if (w.site.addresses?.web?.[0]) return w.site.addresses.web[0]
  if (w.site.temporary) return w.site.temporary
  const url = new URL(window.location.origin)
  url.hostname = w.site.host
  return url.origin
})
// Preview aliases are local to the owner's computer. Never distribute
// them as a customer installation hint outside a local preview.
const shareURL = computed(() => {
  if (workspace.value?.site?.temporary) return workspace.value.site.addresses?.web?.length ? previewURL.value : ''
  if (workspace.value?.site?.addresses?.web?.length) return previewURL.value
  return /^(localhost|127\.0\.0\.1)$/.test(location.hostname) ? previewURL.value : ''
})

const progress = computed(() => {
  const w = workspace.value
  if (!w) return []
  return [
    { label: t('partner.recharge'), unit: 'partner.rechargeLeft', current: w.recharge, goal: w.policy.min_recharge },
    { label: t('partner.days'), unit: 'partner.daysLeft', current: w.age_days, goal: w.policy.min_days }
  ]
})

function structuredCloneForAddresses(value?: PartnerSite['addresses']) {
  return value ? { web: [...(value.web || [])], api: [...(value.api || [])] } : undefined
}

async function activateDomains() {
  const site = workspace.value?.site
  if (blockedSwitch.value || busy.value || !site?.domain_proof || !workspace.value) return
  busy.value = verifying.value = true
  addressMessage.value = ''
  try {
    const updated = await enableDomains(site.domain_proof)
    workspace.value.site = { ...updated, wallet_balance: site.wallet_balance }
    showSite(updated)
    addressMessage.value = t('partner.addressLive')
  } catch (error) {
    const seconds = Number((error as { metadata?: { wait_seconds?: string } })?.metadata?.wait_seconds)
    if (Number.isFinite(seconds) && seconds > 0) startClock(seconds)
    addressMessage.value = extractApiErrorMessage(error, t('partner.verifyAgain'))
  } finally {
    busy.value = verifying.value = false
  }
}

function showSite(site: PartnerSite) {
  startClock(site.domain_wait_seconds ?? 0)
  form.value = { requested_addresses: structuredCloneForAddresses(site.requested_addresses ?? site.addresses), online_payment: site.online_payment, name: site.name, logo: site.logo, site_brand: site.site_brand ?? {} }
}

async function load(create: boolean) {
  if (busy.value) return
  busy.value = true
  failure.value = ''
  try {
    workspace.value = await getWorkspace(create)
    if (workspace.value.site) showSite(workspace.value.site)
  } catch (error) {
    failure.value = extractApiErrorMessage(error, t('partner.loadFailed'))
    appStore.showError(failure.value)
  } finally {
    busy.value = false
  }
}

async function save() {
  if (busy.value || !workspace.value?.site) return
  busy.value = true
  try {
    addressMessage.value = ''
    const site = await saveBrand({ ...form.value, site_brand: form.value.site_brand || {} })
    workspace.value.site = { ...site, temporary: site.temporary ?? workspace.value.site.temporary, addresses: workspace.value.site.addresses, host: workspace.value.site.host, wallet_balance: workspace.value.site.wallet_balance }
    showSite(site)
    appStore.showSuccess(t('partner.saved'))
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error, t('common.saveFailed')))
  } finally {
    busy.value = false
  }
}

onMounted(() => load(false))
</script>
