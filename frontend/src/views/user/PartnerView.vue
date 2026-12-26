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
          <p v-if="workspace.eligible" class="text-sm text-emerald-600">{{ t('partner.qualified') }}</p>
          <button type="button" class="btn btn-primary" :disabled="!workspace.eligible || busy" @click="load(true)">{{ t('partner.create') }}</button>
        </template>
        <p v-else>{{ t('partner.closed') }}</p>
        <button type="button" class="btn btn-secondary ml-2" :disabled="busy" @click="load(false)">{{ t('partner.refresh') }}</button>
      </div>
      <template v-else>
        <nav class="flex flex-wrap gap-2" :aria-label="t('partner.title')">
          <button v-for="tab in visibleTabs" :key="tab" type="button" class="btn" :class="tab === current ? 'btn-primary' : 'btn-secondary'"
            :aria-pressed="tab === current" @click="current = tab">{{ tab === 'home' || tab === 'settings' || tab === 'wallet' ? t('partner.' + tab) : t('partner.admin.' + tab) }}</button>
        </nav>
        <div v-show="current === 'home'" class="card space-y-4 p-6">
          <h2 class="break-words text-xl font-semibold">{{ workspace.site.name || workspace.site.host }}</h2>
          <p>{{ t('partner.address') }} · {{ workspace.site.host }}</p>
          <div class="flex flex-wrap items-center justify-between gap-3 border-y border-gray-200 py-4 dark:border-dark-600">
            <div>
              <p class="font-medium">{{ t('partner.topUp.balance') }} · {{ workspace.site.name || workspace.site.host }}</p>
              <p class="text-sm text-gray-500">{{ t('partner.topUp.preview') }}</p>
            </div>
            <button type="button" class="btn btn-primary" data-testid="wallet-shortcut" @click="current = 'wallet'">
              {{ t('partner.topUp.shortcut') }}
            </button>
          </div>
          <p v-if="!workspace.policy.enabled">{{ t('partner.pausedAll') }}</p>
          <p v-else>{{ t(workspace.site.state === 'active' ? 'partner.active' : 'partner.paused') }}</p>
          <p v-if="workspace.site.pause_reason" class="break-all text-gray-500">{{ workspace.site.pause_reason }}</p>
          <a v-if="previewURL" :href="previewURL" target="_blank" rel="noopener noreferrer" class="btn btn-primary mr-2">{{ t('partner.openSite') }}</a>
          <button type="button" class="btn btn-secondary" @click="current = 'settings'">{{ t('partner.settings') }}</button>
        </div>
        <ToolDistribution v-if="current === 'home'" :model-value="workspace.policy.tools" :host="workspace.site.host" />
        <section v-if="current === 'wallet'" class="card space-y-5 p-5" data-testid="site-wallet">
          <div class="flex flex-wrap items-baseline justify-between gap-3">
            <h2 class="break-all text-lg font-semibold">
              {{ t('partner.topUp.target', { site: workspace.site.name || workspace.site.host }) }}
            </h2>
            <span class="text-sm">{{ t('partner.topUp.balance') }} · —</span>
          </div>
          <p class="text-sm text-gray-500">{{ t('partner.topUp.preview') }}</p>
          <div class="grid gap-6 md:grid-cols-2">
            <div class="space-y-2">
              <h3 class="font-medium">{{ t('partner.topUp.buy') }}</h3>
              <p class="text-sm">{{ t('partner.topUp.store') }}</p>
            </div>
            <fieldset disabled class="space-y-3">
              <label class="block">
                <span class="input-label">{{ t('partner.topUp.code') }}</span>
                <input class="input" type="text" :placeholder="t('partner.topUp.paste')" autocomplete="off" />
              </label>
              <button type="button" class="btn btn-primary" disabled>{{ t('partner.topUp.submit') }}</button>
            </fieldset>
          </div>
          <div class="space-y-3 border-t border-gray-200 pt-4 dark:border-dark-600">
            <h3 class="font-medium">{{ t('partner.topUp.history') }}</h3>
            <div class="grid grid-cols-3 gap-3 text-sm text-gray-500">
              <div v-for="key in ['when', 'amount', 'after']" :key="key">
                {{ t('partner.topUp.' + key) }}<div class="py-2">—</div>
              </div>
            </div>
          </div>
        </section>
        <form v-show="current === 'settings'" class="card space-y-5 p-5" @submit.prevent="save">
          <label class="block"><span class="input-label">{{ t('partner.name') }}</span>
            <input v-model="form.name" class="input" />
          </label>
          <div class="space-y-1">
            <label for="partner-logo" class="input-label">{{ t('partner.logo') }}</label>
            <ImageUpload :model-value="form.logo?.startsWith('data:image/') ? form.logo : ''" mode="image" size="sm"
              :hint="t('community.imageHelp')" @update:model-value="form.logo = $event" />
            <input v-if="!form.logo?.startsWith('data:image/')" id="partner-logo" v-model="form.logo" class="input" />
          </div>
          <SiteBrandEditor partner v-model="form.site_brand" />
          <button type="submit" class="btn btn-primary" :disabled="busy">{{ t('partner.save') }}</button>
        </form>
        <PartnerInvitations v-if="current === 'invitations'" />
        <PartnerRegistrationEditor v-if="current === 'registration'" />
        <PartnerGroups v-if="canEditGroups && current === 'groups'" />
        <PartnerRecords v-if="current === 'customers' || current === 'events'" :key="current" :mode="current" />
      </template>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import PartnerInvitations from '@/features/partner/components/PartnerInvitations.vue'
import PartnerRegistrationEditor from '@/features/partner/components/PartnerRegistrationEditor.vue'
import PartnerGroups from '@/features/partner/components/PartnerGroups.vue'
import PartnerRecords from '@/features/partner/components/PartnerRecords.vue'
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import ImageUpload from '@/components/common/ImageUpload.vue'
import ToolDistribution from '@/features/brand/components/ToolDistribution.vue'
import SiteBrandEditor from '@/features/brand/components/SiteBrandEditor.vue'
import { getWorkspace, saveBrand, type PartnerSite, type PartnerWorkspace } from '@/api/partner'
import { useAppStore } from '@/stores/app'
import { extractApiErrorMessage } from '@/utils/apiError'

const { t } = useI18n()
const appStore = useAppStore()
const workspace = ref<PartnerWorkspace>()
const busy = ref(false)
const failure = ref('')
const tabs = ['home', 'settings', 'wallet', 'groups', 'registration', 'invitations', 'customers', 'events'] as const
const canEditGroups = computed(() => !!workspace.value?.policy.enabled && workspace.value.site?.state === 'active')
const visibleTabs = computed(() => tabs.filter(tab => tab !== 'groups' || canEditGroups.value))
const current = ref<typeof tabs[number]>('home')
const form = ref<Pick<PartnerSite, 'name' | 'logo' | 'site_brand'>>({ name: '', logo: '', site_brand: {} })
const previewURL = computed(() => {
  const w = workspace.value
  if (!w?.policy.enabled || w.site?.state !== 'active' || !w.site.host) return ''
  const url = new URL(window.location.origin)
  url.hostname = w.site.host
  return url.origin
})
const progress = computed(() => {
  const w = workspace.value
  if (!w) return []
  return [
    { label: t('partner.recharge'), unit: 'partner.rechargeLeft', current: w.recharge, goal: w.policy.min_recharge },
    { label: t('partner.days'), unit: 'partner.daysLeft', current: w.age_days, goal: w.policy.min_days }
  ]
})

function showSite(site: PartnerSite) {
  form.value = { name: site.name, logo: site.logo, site_brand: site.site_brand ?? {} }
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
    const site = await saveBrand({ ...form.value, site_brand: form.value.site_brand || {} })
    workspace.value.site = site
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
