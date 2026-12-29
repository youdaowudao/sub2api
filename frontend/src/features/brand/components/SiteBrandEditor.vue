<template>
  <fieldset class="space-y-4 rounded-xl border border-gray-200 p-4 dark:border-dark-600">
    <legend class="px-1 font-medium">{{ t('community.settings') }}</legend>
    <p class="text-sm text-gray-500 dark:text-dark-400">{{ t('community.notice') }}</p>
    <div class="grid gap-4 sm:grid-cols-2">
      <label class="space-y-1">
        <span class="input-label">{{ t('community.kind') }}</span>
        <select class="input" :value="brand.kind || ''" data-testid="brand-kind" @change="changeKind">
          <option value="">{{ t('community.none') }}</option>
          <option v-for="kind in kinds" :key="kind" :value="kind">{{ t('community.' + kind) }}</option>
        </select>
      </label>
      <div v-for="field in fields" :key="field" class="min-w-0 space-y-1">
        <label :for="'brand-' + field" class="input-label">{{ t('community.' + field) }}</label>
        <ImageUpload
          v-if="field === 'qr_url' || field === 'group_file_url'"
          :key="String(brand.kind) + ':' + field"
          :model-value="brand[field]?.startsWith('data:image/') ? brand[field] || '' : ''" mode="image" size="sm"
          :hint="t('community.imageHelp')"
          @update:model-value="update(field, $event)"
        />
        <input v-if="!brand[field]?.startsWith('data:image/')" class="input" :value="brand[field] || ''" :id="'brand-' + field" :data-testid="'brand-' + field"
          :required="field === 'label' && brand.kind === 'other' && !!(brand.account?.trim() || brand.link?.trim()) && !brand.qr_url?.trim()"
          @input="update(field, ($event.target as HTMLInputElement).value)" />
      </div>
    </div>
    <div class="flex flex-wrap items-center gap-3">
      <span class="text-sm font-medium">{{ t('community.preview') }}</span>
      <button v-for="mode in modes" :key="mode" type="button"
        class="btn btn-sm" :class="preview === mode ? 'btn-primary' : 'btn-secondary'"
        :aria-pressed="preview === mode" @click="preview = mode">{{ t('community.' + mode) }}</button>
      <button type="button" class="btn btn-sm btn-secondary ml-auto" @click="model = {}">{{ t('community.clear') }}</button>
    </div>
    <div :class="{ 'mx-auto max-w-[360px]': preview === 'mobile' }">
      <QqGroupCard v-if="preview === 'desktop'" :brand="brand" />
      <QqGroupInline v-else :brand="brand" />
      <p v-if="!contact" class="text-sm text-gray-500">{{ t('community.hidden') }}</p>
      <p v-if="brand.signup?.trim()" class="mt-2 text-sm">{{ brand.signup }}</p>
      <p v-for="(message, index) in messages" :key="index" class="mt-2 break-words text-sm">{{ message }}</p>
    </div>
  </fieldset>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import ImageUpload from '@/components/common/ImageUpload.vue'
import type { SiteBrand } from '@/types'
import { useSiteContact } from '../siteContact'
import QqGroupCard from './QqGroupCard.vue'
import QqGroupInline from './QqGroupInline.vue'

const { t } = useI18n()
const props = defineProps<{ partner?: boolean }>()
const model = defineModel<SiteBrand | null>()
const brand = computed<SiteBrand>(() => model.value || {})
const { contact } = useSiteContact(() => brand.value)
const modes = ['desktop', 'mobile'] as const
const preview = ref<typeof modes[number]>('desktop')
const kinds = ['qq_group', 'qq', 'wechat', 'other'] as const
type Field = Exclude<keyof SiteBrand, 'kind'>
const fields = computed<Field[]>(() => {
  const result: Field[] = ['signup']
  if (props.partner) result.push('guide_url')
  if (brand.value.kind) {
    result.push('label', 'account', 'link', 'qr_url', 'welcome', 'help', 'reward')
    if (brand.value.kind === 'qq_group') result.push('group_file_url')
  }
  return result
})
const messages = computed(() => {
  const c = contact.value
  if (!c) return []
  return [preview.value === 'desktop' && c.welcome, c.help, c.reward].filter((message): message is string => Boolean(message))
})

function changeKind(event: Event) {
  const kind = (event.target as HTMLSelectElement).value as SiteBrand['kind']
  model.value = { kind: kind || undefined, signup: brand.value.signup, guide_url: brand.value.guide_url }
}

function update(field: Field, content: string) {
  model.value = { ...brand.value, [field]: content }
}
</script>
