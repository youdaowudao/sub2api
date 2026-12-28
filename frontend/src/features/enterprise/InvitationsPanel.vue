<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore, useAuthStore } from '@/stores'
import { useClipboard } from '@/composables/useClipboard'
import { formatDateTimeToMinute } from '@/utils/format'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Pagination from '@/components/common/Pagination.vue'
import UButton from './ui/UButton.vue'
import UFormField from './ui/UFormField.vue'
import UInput from './ui/UInput.vue'
import UBadge from './ui/UBadge.vue'
import { enterprise, errorText, invitationPath, type Invitation, type Invitations } from './api'

const { t } = useI18n()
const app = useAppStore()
const auth = useAuthStore()
const preferenceKey = `enterprise.invitation.${auth.user?.enterprise_id}.${auth.user?.id}`
const history = ref(false)
const { copyToClipboard } = useClipboard()
const data = ref<Invitations>()
const page = ref(1)
const size = 5
const loading = ref(false)
const busy = ref(false)
const failed = ref(false)
const issue = ref('')
const uses = ref<string | number>('')
const hours = ref<string | number>('')
const revoke = ref<Invitation>()
const newest = ref<number>()
const createdOnFailure = ref<Invitation>()
let generation = 0
function restorePreferences() {
  let defaults = data.value?.defaults
  try {
    const saved = JSON.parse(localStorage.getItem(preferenceKey) || 'null')
    if (saved && [saved.uses, saved.hours].every(n => Number.isSafeInteger(n) && n > 0)) defaults = saved
  } catch {
    // Private browsing may disable storage.
  }
  uses.value = defaults?.uses ?? ''
  hours.value = defaults?.hours ?? ''
}

function showHistory(value: boolean) {
  history.value = value
  page.value = 1
  void load()
}
async function load(created?: Invitation) {
  const current = ++generation
  loading.value = true
  failed.value = false
  try {
    const result = await enterprise.invitations(page.value, size, history.value ? 'history' : 'active')
    if (current === generation) {
      data.value = result
      createdOnFailure.value = undefined
      if (uses.value === '' && hours.value === '') restorePreferences()
    }
  } catch {
    if (current === generation) {
      failed.value = true
      if (created) createdOnFailure.value = created
    }
  } finally {
    if (current === generation) loading.value = false
  }
}
async function submit() {
  if (busy.value || !data.value) return
  const settings = { uses: Number(uses.value), hours: Number(hours.value) }
  if (![settings.uses, settings.hours].every(n => Number.isSafeInteger(n) && n > 0)) {
    issue.value = t('enterprise.invalidInput')
    return
  }
  busy.value = true
  issue.value = ''
  try {
    const link = await enterprise.create(settings)
    newest.value = link.id
    try {
      localStorage.setItem(preferenceKey, JSON.stringify(settings))
    } catch {
      // The generated link is still usable without browser storage.
    }
    if (page.value === 1 && !history.value) {
      data.value.items = [link, ...data.value.items].slice(0, size)
      data.value.total++
    } else {
      history.value = false
      page.value = 1
      await load(link)
    }
    if (!failed.value) app.showSuccess(t('enterprise.linkCreated'))
  } catch (error) {
    issue.value = errorText(error, t('enterprise.failedSave'))
  } finally {
    busy.value = false
  }
}
async function confirmRevoke() {
  if (busy.value || !revoke.value) return
  const link = revoke.value
  busy.value = true
  try {
    await enterprise.revoke(link.id)
    revoke.value = undefined
    if (createdOnFailure.value) {
      createdOnFailure.value = undefined
      await load()
    } else if (data.value) {
      data.value.items = data.value.items.filter(row => row.id !== link.id)
      data.value.total--
      if (!data.value.items.length && page.value > 1) page.value--
      if (data.value.total >= size || !data.value.items.length) await load()
    }
  } catch (error) {
    app.showError(errorText(error, t('enterprise.failedSave')))
  } finally {
    busy.value = false
  }
}
function url(link: Invitation) {
  return link.code ? new URL(invitationPath(link.code), window.location.origin).href : ''
}
async function copy(link: Invitation) {
  if (link.code) await copyToClipboard(url(link), t('enterprise.copied'))
}
onMounted(load)
</script>

<template>
  <div v-if="loading" class="ent-empty" role="status">{{ t('enterprise.load') }}</div>
  <div v-else-if="failed" class="ent-empty" role="alert">
    {{ t(createdOnFailure ? 'enterprise.createdRefreshFailed' : 'enterprise.failed') }}
    <UButton :label="t('enterprise.retry')" @click="load()" />
  </div>
  <div v-if="!loading && data && (!failed || createdOnFailure)" class="space-y-5">
    <div v-if="!failed" class="ent-heading">
      <div>
        <h3>{{ t('enterprise.links') }}</h3>
        <p class="ent-sub">{{ t('enterprise.shareHint') }}</p>
      </div>
      <UButton color="neutral" variant="outline" :disabled="busy" :label="t(history ? 'enterprise.activeLinks' : 'enterprise.linkHistory')" @click="showHistory(!history)" />
    </div>
    <form v-if="!failed" class="space-y-3 rounded-xl bg-gray-50 p-4 dark:bg-dark-700" @submit.prevent="submit">
      <div class="grid gap-3 sm:grid-cols-2">
        <UFormField :label="t('enterprise.limit')" required>
          <UInput v-model="uses" type="number" class="w-full" min="1" step="1" required />
        </UFormField>
        <UFormField :label="t('enterprise.hours')" required>
          <UInput v-model="hours" type="number" class="w-full" min="1" step="1" required />
        </UFormField>
      </div>
      <div v-if="issue" role="alert" class="text-sm text-red-600 dark:text-red-300">{{ issue }}</div>
      <div class="flex justify-end">
        <UButton type="submit" :loading="busy" :label="t('enterprise.generate')" />
      </div>
    </form>
    <div v-if="!createdOnFailure && !data.items.length" class="ent-empty">{{ t(history ? 'enterprise.noHistory' : 'enterprise.noLinks') }}</div>
    <div v-for="link in createdOnFailure ? [createdOnFailure] : data.items" :key="link.id" class="ent-row" :class="{ 'rounded-xl px-3 bg-primary-50 dark:bg-primary-900/30': link.id === newest }">
      <div class="min-w-0 flex-1 space-y-1.5">
        <p v-if="link.code" class="select-all break-all text-sm text-primary-700 dark:text-primary-300">{{ url(link) }}</p>
        <div class="flex flex-wrap items-center gap-2">
          <UBadge :color="link.state === 'active' ? 'success' : 'neutral'" :label="t('enterprise.' + link.state)" />
          <span>{{ t('enterprise.used') }} {{ link.used }} / {{ link.max_uses }}<template v-if="link.state === 'active'"> · {{ t('enterprise.remaining') }} {{ link.max_uses - link.used }}</template></span>
        </div>
        <div class="ent-sub">{{ t('enterprise.expires') }} {{ formatDateTimeToMinute(link.expires_at) }}</div>
      </div>
      <div v-if="link.state === 'active'" class="flex gap-2">
        <UButton size="sm" :variant="link.id === newest ? 'solid' : 'soft'" :label="t('enterprise.copy')" @click="copy(link)" />
        <UButton v-if="link.can_revoke" size="sm" color="neutral" variant="ghost" :label="t('enterprise.revoke')" @click="revoke = link" />
      </div>
    </div>
    <Pagination v-if="!failed && data.total > size" :total="data.total" :page="page" :page-size="size" :show-page-size-selector="false" @update:page="page = $event; load()" />
    <ConfirmDialog :show="!!revoke" :title="t('enterprise.revoke')" :message="t('enterprise.revokeHint')" danger @cancel="revoke = undefined" @confirm="confirmRevoke" />
  </div>
</template>
