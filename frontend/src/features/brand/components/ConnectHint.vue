<template>
  <Teleport v-if="seconds" to="body">
    <aside role="status" aria-live="polite" data-testid="connect-hint"
      class="fixed bottom-5 left-1/2 z-50 w-[calc(100%-2rem)] max-w-md -translate-x-1/2 rounded-xl border border-gray-200 bg-white px-4 py-3 text-sm text-gray-800 shadow-lg dark:border-dark-600 dark:bg-dark-800 dark:text-dark-100"
      @pointerenter="pause" @pointerleave="resume" @focusin="pause" @focusout="resume">
      <div class="flex items-center justify-between gap-3">
        <span>{{ t(link ? 'dashboard.autoConnect.opening' : 'dashboard.autoConnect.manual') }}</span>
        <button type="button" class="shrink-0 text-xs text-gray-500" @click="close">{{ t('common.close') }} <span aria-hidden="true">{{ seconds }}s</span></button>
      </div>
      <div class="mt-2 flex flex-wrap items-center gap-3">
        <button v-if="link" type="button" class="btn btn-primary btn-sm" @click="retry">{{ t('dashboard.autoConnect.retryOpen') }}</button>
        <button type="button" class="btn btn-secondary btn-sm" data-testid="copy-site-address"
          @click="copy">
          {{ copiedNow ? '✓ ' : '' }}{{ t(exact ? 'dashboard.autoConnect.copyImport' : 'dashboard.autoConnect.copySite') }}
        </button>
      </div>
      <p class="mt-2 break-all text-xs leading-5 text-gray-500 dark:text-dark-300">{{ origin }}</p>
      <p class="mt-1 text-xs leading-5 text-gray-500 dark:text-dark-300">{{ t('dashboard.autoConnect.getHelper') }}</p>
      <div v-if="contact" class="mt-1 flex flex-wrap items-center gap-2 text-sm">
        <button v-if="contact.account" class="inline-flex min-h-8 items-center gap-1 break-all text-primary-600"
          type="button" @click="copyNumber">{{ contact.label }} · {{ contact.account }} · {{ t('common.copy') }}</button>
        <a v-if="contact.link" :href="contact.link" class="text-primary-600 underline" target="_blank" rel="noopener noreferrer">{{ contact.label }}</a>
        <button v-if="contact.qr" type="button" class="text-primary-600 underline" @click="showContact">{{ t('community.scanToJoin') }}</button>
      </div>
    </aside>
  </Teleport>
  <QqGroupDialog v-if="qrVisible" :show="qrVisible" :brand="appStore.cachedPublicSettings?.site_brand" @close="qrVisible = false" />
</template>

<script lang="ts">
// The most recent click owns the single five-second hint, including on the
// key list where each row has an independent component instance.
let dismissCurrent: (() => void) | undefined
</script>

<script setup lang="ts">
import { ref, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useClipboard } from '@/composables/useClipboard'
import { useAppStore } from '@/stores/app'
import { useSiteContact } from '../siteContact'
import QqGroupDialog from './QqGroupDialog.vue'

const { t } = useI18n()
const { copyToClipboard } = useClipboard()
const copiedNow = ref(false)
async function copy() {
  const current = link
  const ok = await copyToClipboard(copyValue.value, t(exact.value ? 'dashboard.autoConnect.importCopied' : 'dashboard.autoConnect.addressCopied'))
  if (current !== link || !seconds.value || !ok) return
  copiedNow.value = true
  seconds.value = 5
}
const appStore = useAppStore()
const { contact, copyNumber } = useSiteContact(() => appStore.cachedPublicSettings?.site_brand)
const qrVisible = ref(false)
function showContact() {
  close()
  qrVisible.value = true
}
const origin = window.location.origin
const seconds = ref(0)
const copyValue = ref('')
const exact = ref(false)
let link = ''
let timer: number | undefined
function pause() { window.clearInterval(timer) }
function close() {
  pause()
  seconds.value = 0
  if (dismissCurrent === close) dismissCurrent = undefined
}
function resume() {
  pause()
  if (seconds.value) timer = window.setInterval(() => {
    if (--seconds.value <= 0) close()
  }, 1000)
}
function retry() {
  seconds.value = 5
  resume()
  if (link) window.location.href = link
}
function open(url: string, single = false) {
  if (appStore.cachedPublicSettings?.partner_preview_only) return
  dismissCurrent?.()
  dismissCurrent = close
  copiedNow.value = false
  link = url
  exact.value = single
  copyValue.value = single ? url : origin
  retry()
}
onUnmounted(close)
defineExpose({ open })
</script>
