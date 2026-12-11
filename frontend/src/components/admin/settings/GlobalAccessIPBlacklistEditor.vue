<template>
  <div class="card">
    <div class="flex flex-col gap-3 p-6 sm:flex-row sm:items-start sm:justify-between">
      <div class="min-w-0">
        <h2 class="text-lg font-semibold text-gray-900 dark:text-white">{{ t('admin.settings.globalAccessIPBlacklist.title') }}</h2>
        <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t('admin.settings.globalAccessIPBlacklist.hint') }}</p>
      </div>
      <button type="button" class="btn btn-primary btn-sm shrink-0" data-testid="global-access-ip-blacklist-edit" @click="openEditor">
        {{ t('admin.settings.globalAccessIPBlacklist.edit') }}
      </button>
    </div>

    <BaseDialog :show="editorOpen" :title="t('admin.settings.globalAccessIPBlacklist.title')" width="wide"
      :close-on-escape="!saving && !loading" :close-on-click-outside="!saving && !loading" @close="closeEditor">
      <div class="space-y-3">
        <p v-if="loading" class="text-sm text-gray-500">{{ t('common.loading') }}</p>
        <p v-if="notice" class="break-words text-sm text-red-600 dark:text-red-400" role="alert">{{ notice }}</p>
        <p v-if="unconfirmedSaveError" class="break-words text-sm text-red-600 dark:text-red-400" role="alert">{{ unconfirmedSaveError }}</p>
        <p v-if="invalidStored && loaded" class="text-sm text-amber-600 dark:text-amber-400">{{ t('admin.settings.globalAccessIPBlacklist.invalidStored') }}</p>
        <p v-if="loaded" class="text-sm text-gray-700 dark:text-gray-300" data-testid="global-access-ip-blacklist-client-ip">
          {{ clientIP ? t('admin.settings.globalAccessIPBlacklist.currentIP', { ip: clientIP }) : t('admin.settings.globalAccessIPBlacklist.unknownIP') }}
        </p>
        <p class="text-sm text-amber-600 dark:text-amber-400">{{ t('admin.settings.globalAccessIPBlacklist.proxyHint') }}</p>
        <label for="global-access-ip-blacklist" class="input-label">{{ t('admin.settings.globalAccessIPBlacklist.label') }}</label>
        <textarea id="global-access-ip-blacklist" v-model="draft" rows="7" class="input w-full font-mono text-sm"
          :disabled="!loaded || loading || saving || !!unconfirmedSaveError" data-testid="global-access-ip-blacklist-draft" />
      </div>
      <template #footer>
        <div class="flex flex-wrap justify-end gap-2">
          <button type="button" class="btn btn-secondary" :disabled="loading || saving" data-testid="global-access-ip-blacklist-reload" @click="load">
            {{ t('admin.settings.globalAccessIPBlacklist.reload') }}
          </button>
          <button type="button" class="btn btn-secondary" :disabled="loading || saving" data-testid="global-access-ip-blacklist-cancel" @click="closeEditor">{{ t('common.cancel') }}</button>
          <button type="button" class="btn btn-primary" :disabled="!loaded || loading || saving || !!unconfirmedSaveError" data-testid="global-access-ip-blacklist-save" @click="save">
            {{ t('admin.settings.globalAccessIPBlacklist.save') }}
          </button>
        </div>
      </template>
    </BaseDialog>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { adminAPI } from '@/api'
import { useAppStore } from '@/stores'
import { extractApiErrorCode, extractApiErrorMessage } from '@/utils/apiError'

const { t } = useI18n()
const appStore = useAppStore()
const editorOpen = ref(false)
const loading = ref(false)
const saving = ref(false)
const loaded = ref(false)
const invalidStored = ref(false)
const unconfirmedSaveError = ref('')
const draft = ref('')
const clientIP = ref('')
const notice = ref('')

async function load() {
  if (loading.value || saving.value) return
  loading.value = true
  loaded.value = false
  notice.value = ''
  try {
    const { ips, client_ip } = await adminAPI.settings.getGlobalAccessIPBlacklist()
    invalidStored.value = ips === null
    draft.value = (ips ?? []).join('\n')
    clientIP.value = client_ip
    loaded.value = true
    unconfirmedSaveError.value = ''
  } catch (error) {
    notice.value = t('admin.settings.globalAccessIPBlacklist.loadFailed', {
      reason: extractApiErrorMessage(error, t('common.error')),
    })
  } finally {
    loading.value = false
  }
}

function openEditor() {
  if (editorOpen.value) return
  loaded.value = false
  invalidStored.value = false
  unconfirmedSaveError.value = ''
  draft.value = ''
  clientIP.value = ''
  notice.value = ''
  editorOpen.value = true
  void load()
}

function closeEditor() {
  if (!loading.value && !saving.value) editorOpen.value = false
}

async function save() {
  if (!loaded.value || loading.value || saving.value || unconfirmedSaveError.value) return
  saving.value = true
  notice.value = ''
  try {
    const ips = draft.value.split(/\r?\n/).map(ip => ip.trim()).filter(Boolean)
    const result = await adminAPI.settings.updateGlobalAccessIPBlacklist(ips)
    draft.value = result.ips.join('\n')
    invalidStored.value = false
    editorOpen.value = false
    appStore.showSuccess(t('admin.settings.globalAccessIPBlacklist.saved'))
  } catch (error) {
    const code = extractApiErrorCode(error)
    const reason = extractApiErrorMessage(error, t('common.error'))
    switch (code) {
      case 'GLOBAL_ACCESS_IP_BLACKLIST_INVALID':
        notice.value = t('admin.settings.globalAccessIPBlacklist.invalidInput', { reason })
        break
      case 'GLOBAL_ACCESS_IP_BLACKLIST_SELF_LOCK':
        notice.value = t('admin.settings.globalAccessIPBlacklist.selfLock')
        break
      case 'GLOBAL_ACCESS_IP_BLACKLIST_HEALTHCHECK':
        notice.value = t('admin.settings.globalAccessIPBlacklist.healthcheck')
        break
      case 'GLOBAL_ACCESS_IP_BLACKLIST_IP_UNKNOWN':
        notice.value = t('admin.settings.globalAccessIPBlacklist.unknownIPSave')
        break
      default:
        unconfirmedSaveError.value = t('admin.settings.globalAccessIPBlacklist.unknownSave', { reason })
    }
  } finally {
    saving.value = false
  }
}
</script>
