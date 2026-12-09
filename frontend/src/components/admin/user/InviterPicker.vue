<template>
  <fieldset :disabled="disabled" class="min-w-0 space-y-2">
    <legend class="input-label">
      {{ optional ? t('admin.users.inviter.optional') : t('admin.users.inviter.select') }}
    </legend>
    <select v-model="mode" class="input" :aria-label="t('admin.users.inviter.lookupMethod')">
      <option value="inviter_account">{{ t('admin.users.inviter.account') }}</option>
      <option value="inviter_code">{{ t('admin.users.inviter.code') }}</option>
    </select>
    <div class="flex gap-2">
      <input
        v-model="query"
        class="input min-w-0 flex-1"
        :aria-label="lookupLabel"
        :placeholder="lookupLabel"
        @keydown.enter.prevent="lookup"
      />
      <button type="button" data-test="lookup-inviter" class="btn btn-secondary shrink-0" :disabled="lookingUp || !query.trim()" @click="lookup">
        {{ lookingUp ? t('common.loading') : t('admin.users.inviter.lookup') }}
      </button>
    </div>
    <p v-if="modelValue" class="break-all text-sm text-gray-700 dark:text-gray-200" aria-live="polite">
      {{ t('admin.users.inviter.identity', { email: modelValue.email, id: modelValue.id }) }}
    </p>
    <p v-if="message" class="text-sm text-red-600 dark:text-red-400" role="alert">{{ message }}</p>
    <button v-if="query" type="button" data-test="clear-inviter-selection" class="btn btn-secondary btn-sm" @click="clear">
      {{ t('admin.users.inviter.clearSelection') }}
    </button>
  </fieldset>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { affiliatesAPI, type InviterLookupMode, type SimpleUser } from '@/api/admin/affiliates'

const props = defineProps<{ modelValue: SimpleUser | null; optional?: boolean; disabled?: boolean }>()
const emit = defineEmits<{
  'update:modelValue': [inviter: SimpleUser | null]
  unconfirmed: [hasUnconfirmedInput: boolean]
}>()
const { t } = useI18n()
const query = ref('')
const mode = ref<InviterLookupMode>('inviter_account')
const lookingUp = ref(false)
const message = ref('')
let requestVersion = 0
const lookupLabel = computed(() => t(mode.value === 'inviter_account' ? 'admin.users.inviter.account' : 'admin.users.inviter.code'))

watch([query, mode], () => {
  requestVersion++
  lookingUp.value = false
  message.value = ''
  emit('update:modelValue', null)
  emit('unconfirmed', !!query.value.trim())
}, { flush: 'sync' })
onBeforeUnmount(() => { requestVersion++ })

function clear() {
  query.value = ''
}

async function lookup() {
  const keyword = query.value.trim()
  if (!keyword || lookingUp.value || props.disabled) return
  const version = ++requestVersion
  lookingUp.value = true
  message.value = ''
  emit('update:modelValue', null)
  emit('unconfirmed', true)
  try {
    const [inviter] = await affiliatesAPI.lookupUsers(keyword, mode.value)
    if (version !== requestVersion) return
    if (inviter) {
      emit('update:modelValue', inviter)
      emit('unconfirmed', false)
    } else {
      message.value = t('admin.users.inviter.notFound')
    }
  } catch (error) {
    if (version !== requestVersion) return
    const reason = (error as { reason?: string })?.reason
    message.value = t(reason === 'INVITER_ACCOUNT_AMBIGUOUS'
      ? 'admin.users.inviter.ambiguous'
      : 'admin.users.inviter.lookupFailed')
  } finally {
    if (version === requestVersion) lookingUp.value = false
  }
}
</script>
