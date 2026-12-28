<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { errorText } from './api'
import { invoiceItem, invoices, type InvoiceProfile } from './invoice'
import UButton from './ui/UButton.vue'
import UFormField from './ui/UFormField.vue'
import UInput from './ui/UInput.vue'

const { t } = useI18n()
const profiles = ref<InvoiceProfile[]>()
const draft = ref<InvoiceProfile>()
const removal = ref<InvoiceProfile>()
const issue = ref('')
const busy = ref(false)

async function load() {
  issue.value = ''
  try {
    profiles.value = await invoices.profiles()
  } catch (error) {
    issue.value = errorText(error, t('enterprise.failed'))
  }
}

function edit(profile?: InvoiceProfile) {
  issue.value = ''
  draft.value = profile ? { ...profile } : { id: 0, revision: 0, title: '', tax_id: '', email: '' }
}

async function save() {
  if (busy.value) return
  issue.value = ''
  busy.value = true
  try {
    if (removal.value) await invoices.deleteProfile(removal.value)
    else if (draft.value) {
      if (!/^[\p{Script=Han}（）·]+$/u.test(draft.value.title) || !/\p{Script=Han}/u.test(draft.value.title)) {
        issue.value = t('enterprise.titleHint')
        return
      }
      if (!/^[A-Z0-9]+$/.test(draft.value.tax_id)) {
        issue.value = t('enterprise.taxHint')
        return
      }
      await invoices.saveProfile(draft.value)
    }
    draft.value = undefined
    removal.value = undefined
    await load()
  } catch (error) {
    removal.value = undefined
    issue.value = errorText(error, t('enterprise.failedSave'))
  } finally {
    busy.value = false
  }
}
onMounted(load)
</script>

<template>
  <section class="ent-card space-y-4">
    <div class="ent-heading">
      <h3>{{ t('enterprise.invoiceProfiles') }}</h3>
      <UButton v-if="profiles && !draft" :label="t('enterprise.addProfile')" :disabled="busy" @click="edit()" />
    </div>
    <p class="ent-sub">{{ t('enterprise.invoiceItem') }} {{ invoiceItem }}</p>
    <p v-if="profiles && !profiles.length && !draft" class="ent-empty">{{ t('enterprise.noProfiles') }}</p>
    <div v-for="profile in profiles" :key="profile.id" class="space-y-3 rounded-xl border border-gray-200 p-4 dark:border-dark-600">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <b class="[overflow-wrap:anywhere]">{{ profile.title }}</b>
        <div class="flex gap-2">
          <UButton size="sm" color="neutral" variant="outline" :label="t('common.edit')" @click="edit(profile)" />
          <UButton size="sm" color="error" variant="ghost" :label="t('common.delete')" @click="removal = profile" />
        </div>
      </div>
      <div class="grid gap-2 text-sm sm:grid-cols-2">
        <div><p class="ent-sub">{{ t('enterprise.tax') }}</p><p class="break-all font-mono">{{ profile.tax_id }}</p></div>
        <div><p class="ent-sub">{{ t('enterprise.invoiceEmail') }}</p><p class="break-all">{{ profile.email }}</p></div>
      </div>
    </div>
    <BaseDialog v-if="draft" :show="true" :title="t(draft.id ? 'enterprise.editProfile' : 'enterprise.addProfile')" @close="!busy && (draft = undefined, issue = '')">
      <form class="space-y-4" @submit.prevent="save">
        <fieldset class="space-y-4" :disabled="busy">
          <UFormField :label="t('enterprise.title')" :help="t('enterprise.titleHint')" required>
            <UInput v-model.trim="draft.title" class="w-full" required />
          </UFormField>
          <UFormField :label="t('enterprise.tax')" :help="t('enterprise.taxHint')" required>
            <UInput v-model.trim="draft.tax_id" class="w-full" required />
          </UFormField>
          <UFormField :label="t('enterprise.invoiceEmail')" required>
            <UInput v-model.trim="draft.email" class="w-full" required type="email" />
          </UFormField>
        </fieldset>
        <p v-if="issue" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ issue }}</p>
        <div class="flex justify-end gap-2">
          <UButton color="neutral" :disabled="busy" :label="t('common.cancel')" @click="draft = undefined; issue = ''" />
          <UButton type="submit" :loading="busy" :label="t('common.save')" />
        </div>
      </form>
    </BaseDialog>
    <p v-if="issue && !draft" role="alert" class="text-red-600 dark:text-red-400">{{ issue }}</p>
    <UButton v-if="issue && !draft" :label="t('enterprise.retry')" @click="load" />
    <ConfirmDialog :show="!!removal" :title="t('common.delete')" :message="removal?.title ?? ''" danger
      @confirm="save" @cancel="!busy && (removal = undefined)" />
  </section>
</template>
