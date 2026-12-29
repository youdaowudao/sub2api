<template>
  <button v-if="!appStore.cachedPublicSettings?.partner_preview_only" v-bind="$attrs" type="button" data-testid="auto-connect-entry"
    class="auto-connect-entry" :class="{ 'auto-connect-tight': compact, 'auto-connect-link': inline }" @click="open">
    <Icon name="bolt" size="sm" />
    {{ t('dashboard.autoConnect.entry') }}
  </button>
  <ConnectHint ref="hint" />
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import Icon from '@/components/icons/Icon.vue'
import ConnectHint from './ConnectHint.vue'
import { launchIntent, startBatch } from '../toolIntent'
import { useAuthStore } from '@/stores/auth'

defineOptions({ inheritAttrs: false })
defineProps<{ compact?: boolean; inline?: boolean }>()
const { t } = useI18n()
const appStore = useAppStore()
const auth = useAuthStore()
const hint = ref<InstanceType<typeof ConnectHint>>()
function open() {
  if (appStore.cachedPublicSettings?.partner_preview_only) return
  const site = appStore.cachedPublicSettings?.tool_site_id
  if (site) startBatch(site, auth.user?.id)
  hint.value?.open(site ? launchIntent(site) : '')
}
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
