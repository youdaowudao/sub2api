<template>
  <div class="profile-totp">
    <div class="set-row">
      <span class="set-ic" :class="{ 'totp-enabled-icon': status?.feature_enabled && status.enabled }"><Icon name="shield" size="md" /></span>
      <div class="set-main">
        <b>{{ t('profile.totp.title') }}
          <span v-if="!loading && status?.feature_enabled" class="chip" :class="{ 'chip-ok': status.enabled }">{{ status.enabled ? t('profile.totp.enabled') : t('profile.totp.notEnabled') }}</span>
        </b>
        <small>{{ t('profile.totp.description') }}</small>
        <small v-if="!loading && status && !status.feature_enabled">{{ t('profile.totp.featureDisabled') }} · {{ t('profile.totp.featureDisabledHint') }}</small>
        <small v-else-if="!loading && status?.enabled && status.enabled_at">{{ t('profile.totp.enabledAt') }}: {{ formatDate(status.enabled_at) }}</small>
      </div>
      <div v-if="loading" class="animate-spin h-6 w-6 rounded-full border-b-2 border-primary-500"></div>
      <button v-else-if="status?.feature_enabled && status.enabled" type="button" class="btn btn-danger btn-sm" @click="showDisableDialog = true">{{ t('profile.totp.disable') }}</button>
      <button v-else-if="!status || status.feature_enabled" type="button" class="btn btn-primary btn-sm" @click="showSetupModal = true">{{ t('profile.totp.enable') }}</button>
    </div>
    <TotpSetupModal v-if="showSetupModal" @close="showSetupModal = false" @success="handleSetupSuccess" />
    <TotpDisableDialog v-if="showDisableDialog" @close="showDisableDialog = false" @success="handleDisableSuccess" />
  </div>
</template>

<script setup lang="ts">
import Icon from '@/components/icons/Icon.vue'
import { ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { totpAPI } from '@/api'
import type { TotpStatus } from '@/types'
import TotpSetupModal from './TotpSetupModal.vue'
import TotpDisableDialog from './TotpDisableDialog.vue'

const { t } = useI18n()

const loading = ref(true)
const status = ref<TotpStatus | null>(null)
const showSetupModal = ref(false)
const showDisableDialog = ref(false)

const loadStatus = async () => {
  loading.value = true
  try {
    status.value = await totpAPI.getStatus()
  } catch (error) {
    console.error('Failed to load TOTP status:', error)
  } finally {
    loading.value = false
  }
}

const handleSetupSuccess = () => {
  showSetupModal.value = false
  loadStatus()
}

const handleDisableSuccess = () => {
  showDisableDialog.value = false
  loadStatus()
}

const formatDate = (timestamp: number) => {
  // Backend returns Unix timestamp in seconds, convert to milliseconds
  const date = new Date(timestamp * 1000)
  return date.toLocaleDateString(undefined, {
    year: 'numeric',
    month: 'long',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit'
  })
}

onMounted(() => {
  loadStatus()
})
</script>
