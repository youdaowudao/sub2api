<template>
  <div data-testid="gemini-fallback-panel" class="w-full space-y-2 rounded-lg border border-gray-200 p-3 text-xs dark:border-dark-500">
    <label class="flex items-center gap-2 font-medium text-gray-700 dark:text-gray-200">
      <input type="checkbox" :checked="modelValue.enabled" @change="update({ enabled: ($event.target as HTMLInputElement).checked })" />
      {{ t('admin.accounts.quickTest.enableFallback') }}
    </label>
    <p class="text-xs text-gray-500">{{ t('admin.accounts.quickTest.fallbackScope') }}</p>
    <div v-for="(target, index) in targets" :key="index" class="flex min-w-0 flex-wrap items-center gap-2">
      <span class="w-4 shrink-0 font-mono text-gray-500">{{ index + 1 }}</span>
      <input v-if="index > 0" :value="target" class="input min-w-0 flex-1 text-xs" :placeholder="t('admin.accounts.actualModel')" @input="editTarget(index, ($event.target as HTMLInputElement).value)" />
      <span v-else class="min-w-0 flex-1 break-all font-medium">{{ target }}</span>
      <span class="break-words text-gray-500" :class="statusClass(target)">{{ targetStatus(target) }}</span>
      <AccountQuickModelTest v-if="index > 0" :account="account" :mapping-key="mappingKey" :target="target" :active="active" :connection-dirty="connectionDirty" :batch-busy="batchBusy || busyTargets?.has(target)" @busy="value => emit('busy', target, value)" />
      <button type="button" class="btn btn-secondary btn-sm px-2" :disabled="index===0" :aria-label="t('admin.accounts.quickTest.moveUp')" @click="move(index,-1)">↑</button>
      <button type="button" class="btn btn-secondary btn-sm px-2" :disabled="index===targets.length-1" :aria-label="t('admin.accounts.quickTest.moveDown')" @click="move(index,1)">↓</button>
      <button v-if="index>0" type="button" class="px-2 text-red-500" :aria-label="t('common.delete')" @click="remove(index)">×</button>
    </div>
    <button type="button" class="text-primary-600 dark:text-primary-400" @click="update({targets:[...modelValue.targets,'']})">+ {{ t('admin.accounts.quickTest.addFallback') }}</button>
    <p class="text-gray-500">{{ t('admin.accounts.quickTest.stateSnapshot') }}</p>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Account } from '@/types'
import { savedGeminiFallbacks, type GeminiFallbackRow } from '@/utils/accountQuickModelTest'
import AccountQuickModelTest from './AccountQuickModelTest.vue'

const props = defineProps<{
  account: Account | null
  mappingKey: string
  primary: string
  modelValue: GeminiFallbackRow
  active: boolean
  connectionDirty: boolean
  batchBusy?: boolean
  busyTargets?: Set<string>
}>()
const emit = defineEmits<{ 'update:modelValue': [row: GeminiFallbackRow]; 'update:primary': [target: string]; busy: [target: string, value: boolean] }>()
const { t } = useI18n()
const targets = computed(() => [props.primary, ...props.modelValue.targets])
function update(patch: Partial<GeminiFallbackRow>) { emit('update:modelValue', { ...props.modelValue, ...patch }) }
function move(index: number, delta: number) {
  const next = [...targets.value]
  const other = index + delta
  if (other < 0 || other >= next.length) return
  ;[next[index], next[other]] = [next[other], next[index]]
  emit('update:primary', next[0])
  update({ targets: next.slice(1) })
}
function editTarget(index: number, value: string) {
  const next = [...props.modelValue.targets]
  next[index - 1] = value
  update({ targets: next })
}
function remove(index: number) {
  const next = props.modelValue.targets.filter((_, i) => i !== index - 1)
  update({ targets: next, enabled: next.length > 0 && props.modelValue.enabled })
}
const savedRow = computed(() => savedGeminiFallbacks(props.account)[props.mappingKey])
const savedConfig = computed(() => {
  const original = (props.account?.credentials?.model_mapping as Record<string,string> | undefined)?.[props.mappingKey]
  return original === props.primary && savedRow.value?.enabled === props.modelValue.enabled && JSON.stringify(savedRow.value?.targets) === JSON.stringify(props.modelValue.targets)
})
function blocked(target: string) {
  const until = props.account?.extra?.model_rate_limits?.[target]?.rate_limit_reset_at
  return until && Date.parse(until) > Date.now() ? until : ''
}
function accountPaused() {
  const account = props.account
  return account && (!account.schedulable || account.status !== 'active' || [account.rate_limit_reset_at, account.overload_until, account.temp_unschedulable_until].some(until => until && Date.parse(until) > Date.now()) || (account.auto_pause_on_expired && account.expires_at != null && account.expires_at * 1000 <= Date.now()))
}
function targetStatus(target: string) {
  if (!target) return ''
  if (accountPaused()) return t('admin.accounts.quickTest.accountPaused')
  const until = blocked(target)
  if (until) return t('admin.accounts.quickTest.pausedUntil', { time: new Date(until).toLocaleTimeString([], { hour:'2-digit', minute:'2-digit' }) })
  if (savedConfig.value && props.modelValue.enabled && props.account?.gemini_fallback_runtime?.[props.mappingKey] === target) return t('admin.accounts.quickTest.preferred')
  return t('admin.accounts.quickTest.untested')
}
function statusClass(target: string) {
  if (accountPaused() || blocked(target)) return 'text-amber-600 dark:text-amber-400'
  if (savedConfig.value && props.modelValue.enabled && props.account?.gemini_fallback_runtime?.[props.mappingKey] === target) return 'text-emerald-600 dark:text-emerald-400'
  return ''
}
</script>
