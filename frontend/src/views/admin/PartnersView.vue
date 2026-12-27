<template>
  <AppLayout>
    <div class="space-y-5">
      <template v-if="!site">
        <form class="flex flex-wrap gap-3" @submit.prevent="refresh">
          <input v-model="search" type="search" class="input min-w-0 flex-1" :placeholder="t('partner.admin.search')" />
          <button type="submit" class="btn btn-primary" :disabled="loading">{{ t('common.search') }}</button>
        </form>
        <p v-if="failure" role="alert" class="text-red-500">{{ failure }}</p>
        <div v-if="directory" class="card space-y-4 p-5">
          <p class="font-semibold">{{ t('partner.admin.total', { count: directory.total }) }} · {{ t('partner.admin.running', { count: directory.running }) }} · {{ t('partner.admin.customerCount') }} {{ directory.customers }}</p>
          <div v-if="!directory.sites.length" class="py-6 text-center text-gray-500">{{ t('partner.admin.noRows') }}</div>
          <ul v-else class="divide-y divide-gray-200 dark:divide-dark-600">
            <li v-for="item in directory.sites" :key="item.id" class="flex flex-wrap items-center justify-between gap-4 py-4">
              <div class="min-w-0 space-y-1 break-words">
                <p class="font-medium">#{{ item.id }} · {{ item.name || item.host }}</p>
                <p class="text-sm text-gray-500">{{ item.host }} · {{ t('partner.admin.owner') }} #{{ item.owner_id }} · {{ item.email }}</p>
                <p v-if="item.requested_addresses && (item.requested_addresses.web?.length || item.requested_addresses.api?.length)" class="break-all text-sm">
                  {{ t('partner.requested') }} #{{ item.id }} · {{ item.requested_addresses.web?.join(' · ') }}
                  <span v-if="item.requested_addresses.api?.length"> · API {{ item.requested_addresses.api.join(' · ') }}</span>

                  <button type="button" class="btn btn-secondary btn-sm" @click="review(item)">{{ t('partner.reviewRequest') }}</button>
                </p>
                <p class="text-sm">{{ t(item.state === 'active' ? 'partner.active' : 'partner.paused') }} · {{ t('partner.admin.customerCount') }} {{ item.customers }}</p>
                <p v-if="item.owner_paused" class="text-sm text-amber-700 dark:text-amber-300">{{ t('partner.ownerPaused') }}</p>
                <p v-if="item.pause_reason"  class="max-w-xl break-all text-sm">{{ item.pause_reason }}</p>
              </div>
              <div class="flex flex-wrap gap-2">
                <button v-for="mode in modes" :key="mode" class="btn btn-sm btn-secondary" @click="openItem(item, mode)">{{ t('partner.admin.' + mode) }}</button>
                <button type="button" :disabled="loading" class="btn btn-sm btn-secondary" @click="changeStatus(item)">
                  {{ t(item.admin_paused ? 'partner.admin.resume' : 'partner.admin.suspend') }}
                </button>
              </div>
            </li>
          </ul>
          <div class="flex flex-wrap items-center justify-end gap-3">
            <button class="btn btn-sm btn-secondary" :disabled="loading || page <= 1" @click="load(page - 1)">{{ t('partner.admin.first') }}</button>
            <span>{{ page }}</span>
            <button class="btn btn-sm btn-secondary" :disabled="loading || (page - 1) * 20 + directory.sites.length >= directory.total" @click="load(page + 1)">{{ t('partner.admin.last') }}</button>
          </div>
        </div>
      </template>
      <template v-else>
        <button class="btn btn-secondary" type="button" @click="site = undefined">{{ t('partner.admin.back') }}</button>
        <h2 class="text-xl font-semibold">{{ site.name || site.host }} · {{ t('partner.admin.' + tab) }}</h2>
        <PartnerFinance v-if="tab === 'finance'" :key="site.id" :admin-site-id="site.id" />
        <PartnerRecords v-else :key="site.id + '-' + tab" :admin-site-id="site.id" :mode="tab" />
      </template>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import AppLayout from '@/components/layout/AppLayout.vue'
import PartnerFinance from '@/features/partner/components/PartnerFinance.vue'
import PartnerRecords from '@/features/partner/components/PartnerRecords.vue'
import { getPartnerDirectory, setPartnerState, type PartnerDirectory, type PartnerSummary } from '@/api/partner'
import { extractApiErrorMessage } from '@/utils/apiError'

const { t } = useI18n()
function review(item: PartnerSummary) {
  const addresses = item.requested_addresses
  if (!addresses?.web?.length && !addresses?.api?.length) return
  try {
    sessionStorage.setItem('partner-review', JSON.stringify({
      id: String(item.id), name: item.name || item.host, web: addresses.web ?? [], api: addresses.api ?? []
    }))
    window.location.assign('/admin/settings#tool-directory')
  } catch {
    appStore.showError(t('partner.loadFailed'))
  }
}
const appStore = useAppStore()
const modes = ['customers', 'finance', 'events'] as const
const site = ref<PartnerSummary>()
const tab = ref<typeof modes[number]>('customers')
const directory = ref<PartnerDirectory>()
const failure = ref('')
const loading = ref(false)
const search = ref('')
const activeSearch = ref('')
const page = ref(1)

function refresh() {
  activeSearch.value = search.value.trim()
  void load(1)
}

function openItem(selected: PartnerSummary, mode: typeof modes[number]) {
  site.value = selected
  tab.value = mode
}

async function load(target: number) {
  if (loading.value) return
  loading.value = true
  failure.value = ''
  try {
    directory.value = await getPartnerDirectory(activeSearch.value, target)
    page.value = target
  } catch (err) {
    failure.value = extractApiErrorMessage(err, t('partner.loadFailed'))
  } finally {
    loading.value = false
  }
}

async function changeStatus(selected: PartnerSummary) {
  const active = !!selected.admin_paused
  const reason = window.prompt(t('partner.admin.reason') + ' · ' + selected.host)
  if (reason === null) return
  loading.value = true
  try {
    const result = await setPartnerState(selected.id, active, reason.trim())
    if (directory.value && result.state !== selected.state) {
      directory.value.running += result.state === 'active' ? 1 : -1
    }
    Object.assign(selected, result)
  } catch (err) {
    appStore.showError(extractApiErrorMessage(err, t('common.saveFailed')))
  } finally {
    loading.value = false
  }
}

onMounted(() => load(1))
</script>
