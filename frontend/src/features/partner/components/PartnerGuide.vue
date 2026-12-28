<template>
  <div class="min-w-0 space-y-4" data-testid="site-guide">
    <section class="card space-y-3 p-5">
      <h2 class="text-lg font-semibold">{{ t('partner.guide') }}</h2>
      <p v-if="!site.temporary || site.addresses?.web?.length" class="break-all text-sm text-gray-500 dark:text-dark-300">{{ site.name }} · {{ site.host }}</p>
      <template v-if="origin">
        <div v-for="link in links" :key="link.url + link.label" class="flex min-w-0 items-center justify-between gap-3 border-b py-2 dark:border-dark-700">
          <div class="min-w-0">
            <p class="text-sm font-medium">{{ link.label }}</p>
            <p class="break-words text-sm text-gray-500 [overflow-wrap:anywhere] dark:text-dark-300">{{ link.url }}</p>
          </div>
          <button type="button" class="btn btn-secondary btn-sm shrink-0" @click="copyToClipboard(link.url, t('partner.guideCopied'))">{{ t('common.copy') }}</button>
        </div>
        <p class="text-xs text-gray-500 dark:text-dark-300">{{ t('partner.canvasPending') }}</p>
        <p class="text-sm leading-6">{{ t('partner.guideShare') }}</p>
        <button type="button" class="btn btn-primary" @click="copyToClipboard(message, t('partner.guideCopied'))">
          {{ t('partner.copyGuide') }}
        </button>
        <p class="break-words rounded-lg bg-gray-50 p-3 text-sm leading-6 dark:bg-dark-800">{{ message }}</p>
      </template>
      <p v-else class="text-sm">{{ t('partner.guideInactive') }}</p>
    </section>
    <ToolDistribution v-if="origin" :model-value="tools" :host="site.host" />
    <section v-for="item in sections" :key="item" class="card space-y-2 p-5">
      <h3 class="font-semibold">{{ t('partner.guide' + item + 'Title') }}</h3>
      <p class="text-sm leading-6">{{ t('partner.guide' + item) }}</p>
      <p v-if="item === 'Money'" class="text-sm leading-6">{{ t('partner.guideOnce') }}</p>
      <button v-if="item === 'Money'" type="button" class="btn btn-secondary" @click="emit('wallet')">
        {{ t('partner.topUp.shortcut') }}
      </button>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useClipboard } from '@/composables/useClipboard'
import type { PartnerSite } from '@/api/partner'
import type { ToolDownloads } from '@/types'
import ToolDistribution from '@/features/brand/components/ToolDistribution.vue'

const props = defineProps<{ site: PartnerSite; origin: string; tools?: ToolDownloads }>()
const emit = defineEmits<{ wallet: [] }>()
const { t } = useI18n()
const { copyToClipboard } = useClipboard()
const links = computed(() => [
  ...(props.site.addresses?.web?.length ? props.site.addresses.web : [props.origin]).map(url => ({ label: t('partner.webAddresses'), url })),
  ...(props.site.addresses?.api?.length ? props.site.addresses.api : [props.origin]).map(url => ({ label: t('partner.apiAddresses'), url }))
])
const sections = ['Connect', 'Image', 'Money', 'Codes', 'Income'] as const
const message = computed(() => t('partner.shareText', {
  name: props.site.name || (props.site.temporary ? t('partner.home') : props.site.host), address: props.origin
}))
</script>
