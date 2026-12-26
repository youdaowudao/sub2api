<template>
  <button type="button" data-testid="auto-connect-entry"
    class="auto-connect-entry" :class="{ 'auto-connect-tight': compact, 'auto-connect-link': inline }" @click="show = true">
    <Icon name="bolt" size="sm" />
    {{ t('dashboard.autoConnect.entry') }}
  </button>
  <BaseDialog v-if="show" :show="show" width="narrow" :title="t('dashboard.autoConnect.entry')" @close="show = false">
    <div class="space-y-4 text-sm leading-6 text-gray-700 dark:text-dark-200">
      <p>{{ t('dashboard.autoConnect.startInApp') }}</p>
      <div class="space-y-2 rounded-xl bg-gray-50 p-3 dark:bg-dark-800">
        <p class="text-gray-500 dark:text-dark-300">{{ t('dashboard.autoConnect.checkSite') }}</p>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <span class="break-all font-semibold">{{ origin }}</span>
          <button type="button" class="btn btn-secondary btn-sm" data-testid="copy-site-address"
            @click="copyToClipboard(origin, t('dashboard.autoConnect.addressCopied'))">
            <Icon :name="copied ? 'check' : 'copy'" size="sm" class="mr-1.5" />
            {{ t('dashboard.autoConnect.copySite') }}
          </button>
        </div>
      </div>
      <p>{{ t('dashboard.autoConnect.continueInBrowser') }}</p>
      <div class="space-y-2">
        <p class="text-sm text-gray-500 dark:text-dark-400">{{ t('dashboard.autoConnect.getHelper') }}</p>
        <QqGroupInline :brand="appStore.cachedPublicSettings?.site_brand" />
      </div>
    </div>
  </BaseDialog>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useAppStore } from '@/stores/app'
import QqGroupInline from './QqGroupInline.vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import { useClipboard } from '@/composables/useClipboard'

defineProps<{ compact?: boolean; inline?: boolean }>()
const { t } = useI18n()
const show = ref(false)
const appStore = useAppStore()
const origin = window.location.origin
const { copied, copyToClipboard } = useClipboard()
</script>

<style scoped>
.auto-connect-entry {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: none;
  white-space: nowrap;
  gap: 6px;
  height: 40px;
  padding: 0 18px;
  color: white;
  background: linear-gradient(135deg, rgb(var(--p600)), #0891b2 55%, #2563eb);
  border-radius: 12px;
  box-shadow: 0 3px 9px -3px rgb(8 145 178 / 45%);
  font-size: 14px;
  font-weight: 600;
  transition: filter .15s, transform .15s;
}
.auto-connect-entry:hover { filter: brightness(1.05); }
.auto-connect-entry:active { transform: scale(.98); }
.auto-connect-entry:focus-visible { outline: 2px solid rgb(var(--p500)); outline-offset: 3px; }
.auto-connect-tight { height: 36px; padding: 0 16px; }
.auto-connect-link {
  background: none;
  color: rgb(var(--p600));
  padding: 0;
  height: auto;
  box-shadow: none;
}
.auto-connect-link:hover { text-decoration: underline; }
.dark .auto-connect-link { color: rgb(var(--p400)); }
@media (max-width: 420px) {
  .auto-connect-entry { padding-inline: 10px; }
  .auto-connect-entry:not(.auto-connect-link, .auto-connect-tight) { flex: 1 1 0; }
  .auto-connect-link { padding-inline: 0; }
}
</style>
