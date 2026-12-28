<template>
  <BaseDialog v-if="contact?.qr" :show="show" :title="contact.label" width="narrow" @close="emit('close')">
    <div class="text-center" data-testid="qq-dialog">
      <p v-if="contact.account" class="break-words">{{ contact.account }}</p>
      <img v-if="show" :src="contact.qr" :alt="t('community.qrAlt', { label: contact.label })"
        class="mx-auto my-4 w-72 max-w-full rounded-xl" referrerpolicy="no-referrer" data-testid="qq-qr-image" />
      <p class="text-sm text-gray-400">{{ t('community.saveHint') }}</p>
      <a v-if="contact.link" :href="contact.link" target="_blank" rel="noopener noreferrer"
        class="brand-gradient-btn mt-4 flex h-11 items-center justify-center rounded-xl text-white"
        data-testid="qq-join-link">{{ t('community.openLink') }}</a>
    </div>
  </BaseDialog>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import type { SiteBrand } from '@/types'
import { useSiteContact } from '../siteContact'

const props = defineProps<{ show: boolean; brand?: SiteBrand | null }>()
const emit = defineEmits<{ close: [] }>()
const { contact } = useSiteContact(() => props.brand)
const { t } = useI18n()
</script>
