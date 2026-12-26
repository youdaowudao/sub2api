<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores'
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
const { copyToClipboard } = useClipboard()
const data = ref<Invitations>()
const page = ref(1)
const size = ref(10)
const loading = ref(false)
const busy = ref(false)
const failed = ref(false)
const issue = ref('')
const defaults = ref(false)
const uses = ref<string | number>('')
const hours = ref<string | number>('')
const revoke = ref<Invitation>()
const manual = ref('')
const newest = ref<number>()
const createdOnFailure = ref<Invitation>()
let generation = 0
function reset() {
  uses.value = data.value?.defaults?.uses ?? ''
  hours.value = data.value?.defaults?.hours ?? ''
  issue.value = ''
}
async function load(created?: Invitation) {
  const current = ++generation
  loading.value = true
  failed.value = false
  try {
    const result = await enterprise.invitations(page.value, size.value)
    if (current === generation) {
      data.value = result
      createdOnFailure.value = undefined
      reset()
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
  const savingDefaults = defaults.value
  const settings = { uses: Number(uses.value), hours: Number(hours.value) }
  if (![settings.uses, settings.hours].every(n => Number.isSafeInteger(n) && n > 0)) {
    issue.value = t('enterprise.invalidInput')
    return
  }
  busy.value = true
  issue.value = ''
  try {
    if (savingDefaults) {
      await enterprise.defaults(settings)
      data.value.defaults = settings
      defaults.value = false
    } else {
      const link = await enterprise.create(settings)
      newest.value = link.id
      if (page.value === 1) {
        data.value.items = [link, ...data.value.items].slice(0, size.value)
        data.value.total++
      } else {
        page.value = 1
        await load(link)
      }
    }
    reset()
    if (!failed.value) app.showSuccess(t(savingDefaults ? 'enterprise.saved' : 'enterprise.linkCreated'))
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
    link.state = 'revoked'
    link.code = undefined
    revoke.value = undefined
  } catch (error) {
    app.showError(errorText(error, t('enterprise.failedSave')))
  } finally {
    busy.value = false
  }
}
async function copy(link: Invitation) {
  if (!link.code) return
  const url = new URL(invitationPath(link.code), window.location.origin).href
  if (!await copyToClipboard(url, t('enterprise.copied'))) manual.value = url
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
        <h3>{{ t(defaults ? 'enterprise.defaults' : 'enterprise.links') }}</h3>
        <p class="ent-sub">{{ t(defaults ? 'enterprise.defaultsHint' : 'enterprise.shareHint') }}</p>
      </div>
      <UButton color="neutral" variant="outline" :disabled="busy" :label="t(defaults ? 'enterprise.cancel' : 'enterprise.configure')" @click="defaults = !defaults; reset()" />
    </div>
    <form v-if="!failed" class="space-y-3 rounded-xl p-4" :class="defaults ? 'bg-primary-50 dark:bg-primary-900/30' : 'bg-gray-50 dark:bg-dark-700'" @submit.prevent="submit">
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
        <UButton type="submit" :loading="busy" :label="t(defaults ? 'enterprise.inviteSettings' : 'enterprise.generate')" />
      </div>
    </form>
    <div v-if="manual">
      <label class="text-sm">{{ t('enterprise.copyFail') }}<input class="input mt-2" :value="manual" readonly @focus="($event.target as HTMLInputElement).select()" /></label>
    </div>
    <div v-if="!createdOnFailure && !data.items.length" class="ent-empty">{{ t('enterprise.noLinks') }}</div>
    <div v-for="link in createdOnFailure ? [createdOnFailure] : data.items" :key="link.id" class="ent-row" :class="{ 'rounded-xl px-3 bg-primary-50 dark:bg-primary-900/30': link.id === newest }">
      <div class="space-y-1.5">
        <div class="flex flex-wrap items-center gap-2">
          <UBadge :color="link.state === 'active' ? 'success' : 'neutral'" :label="t('enterprise.' + link.state)" />
          <span>{{ t('enterprise.used') }} {{ link.used }} / {{ link.max_uses }} · {{ t('enterprise.remaining') }} {{ link.max_uses - link.used }}</span>
        </div>
        <div class="ent-sub">{{ t('enterprise.expires') }} {{ formatDateTimeToMinute(link.expires_at) }}</div>
      </div>
      <div v-if="link.state === 'active'" class="flex gap-2">
        <UButton size="sm" :variant="link.id === newest ? 'solid' : 'soft'" :label="t('enterprise.copy')" @click="copy(link)" />
        <UButton size="sm" color="neutral" variant="ghost" :label="t('enterprise.revoke')" @click="revoke = link" />
      </div>
    </div>
    <Pagination v-if="!failed && data.total > size" :total="data.total" :page="page" :page-size="size" :show-page-size-selector="false" @update:page="page = $event; load()" />
    <ConfirmDialog :show="!!revoke" :title="t('enterprise.revoke')" :message="t('enterprise.revokeHint')" danger @cancel="revoke = undefined" @confirm="confirmRevoke" />
  </div>
</template>
