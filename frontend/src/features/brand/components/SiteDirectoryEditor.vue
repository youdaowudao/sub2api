<template>
  <fieldset id="tool-directory" class="space-y-3 rounded-xl border border-gray-200 p-4 dark:border-dark-700">
    <legend class="px-1 font-semibold">{{ t('partner.directory') }}</legend>
    <p class="text-sm text-gray-500 dark:text-dark-300">{{ t('partner.directoryHelp') }}</p>
    <article v-for="(site, i) in sites" :key="site.site_id" class="space-y-3 border-t pt-3 dark:border-dark-700">
      <div class="flex items-center justify-between gap-2">
        <span v-if="site.site_id === 'main'" class="font-medium">{{ t('partner.mainSite') }}</span>
        <span v-else class="break-all font-medium">{{ t('partner.siteNumber') }} #{{ site.site_id }}</span>
        <button v-if="site.site_id !== 'main' || !alreadyBound && sites.length === 1" type="button" class="btn btn-secondary btn-sm"
          @click="remove(i)">{{ t('common.remove') }}</button>
      </div>
      <SiteAddressFields :model-value="site" @update:model-value="change(i, $event)" />
    </article>
    <div class="flex flex-wrap gap-2">
      <button v-if="!sites.length" type="button" class="btn btn-secondary btn-sm" @click="add">{{ t('partner.bindMain') }}</button>
      <a v-else-if="!selfService" class="btn btn-secondary btn-sm" href="/admin/partners">{{ t('partner.addSite') }}</a>
    </div>
    <p v-if="pending && !selfService" class="break-all text-sm">{{ pending.name }} · #{{ pending.id }} · {{ t('partner.registrationPending') }}</p>
    <button v-if="pending && sites.length && !selfService" type="button" class="btn btn-secondary btn-sm" @click="importOwner">
      {{ t('partner.fillRequest') }}
    </button>
  </fieldset>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { VerifiedSite, SiteOrigins } from '@/types'
import SiteAddressFields from './SiteAddressFields.vue'

const { t } = useI18n()
const props = defineProps<{ website: string; endpoint: string; selfService?: boolean }>()
const sites = defineModel<VerifiedSite[]>({ default: () => [] })
function change(index: number, value: SiteOrigins) {
  sites.value = sites.value.map((site, i) => i === index ? { ...value, site_id: site.site_id } : site)
}
type PendingSite = SiteOrigins & { id: string; name: string }
const pending = ref<PendingSite>()
function loadRequest() {
  try {
    const raw = sessionStorage.getItem('partner-review')
    if (!raw) return
    const request = JSON.parse(raw)
    if (!/^[1-9][0-9]*$/.test(request.id) || !Array.isArray(request.web) || !Array.isArray(request.api)) return
    pending.value = request
    sessionStorage.removeItem('partner-review')
  } catch { /* A closed tab cannot approve a pending request. */ }
}
loadRequest()
onMounted(() => {
  alreadyBound.value = sites.value.some(site => site.site_id === 'main')
  if (pending.value) document.getElementById('tool-directory')?.scrollIntoView?.({ block: 'center' })
})
function importOwner() {
  if (!pending.value) return
  const { id, web, api } = pending.value
  if ((!web.length && !api.length) || ![...web, ...api].every(url => typeof url === 'string')) return
  const next = { site_id: id, web, api }
  const current = sites.value.findIndex(site => site.site_id === id)
  if (current < 0) sites.value = [...sites.value, next]
  else sites.value = sites.value.map((item, i) => current === i ? next : item)
  pending.value = undefined
}
const alreadyBound = ref(false)
function remove(index: number) {
  sites.value = sites.value.filter((_, i) => i !== index)
}
function add() {
  const first = !sites.value.length
  sites.value = [...sites.value, {
    site_id: 'main',
    web: first ? [props.website || window.location.origin] : [],
    api: first && props.endpoint ? [props.endpoint] : []
  }]
}
</script>
