<template>
  <section class="card space-y-4 p-6" :aria-label="t('adminAccessKeys.title')">
    <h2 class="text-lg font-semibold">{{ t('adminAccessKeys.title') }}</h2>
    <p class="text-sm text-gray-500">{{ t('adminAccessKeys.authorizationHint') }}</p>
    <p v-if="error" role="alert" class="text-sm text-red-600">{{ error }}</p>
    <p v-if="notice" role="status" class="text-sm text-green-600">{{ notice }}</p>
    <div v-if="secret" class="space-y-2 rounded-lg border border-amber-300 p-4">
      <p>{{ t('adminAccessKeys.secretWarning') }}</p>
      <code class="block select-all break-all">{{ secret }}</code>
      <button type="button" class="btn btn-secondary btn-sm" @click="copySecret">{{ t('adminAccessKeys.copySecret') }}</button>
      <button type="button" data-test="dismiss-secret" class="btn btn-secondary btn-sm" @click="secret = ''">{{ t('adminAccessKeys.dismissSecret') }}</button>
    </div>
    <div class="flex gap-2">
      <button type="button" data-test="create" class="btn btn-primary" :disabled="busy || !ready" @click="edit()">{{ t('adminAccessKeys.create') }}</button>
      <button type="button" class="btn btn-secondary" :disabled="busy || loading || groupsLoading" @click="load">{{ t('adminAccessKeys.refresh') }}</button>
    </div>
    <p v-if="loading">{{ t('adminAccessKeys.loading') }}</p>
    <div class="min-h-5 text-xs text-gray-500">
      <span v-if="groupsLoading">{{ t('common.loading') }}</span>
      <button v-else-if="groupsFailed" type="button" class="text-amber-600" @click="loadGroups">{{ t('admin.accounts.groupOptionsUnavailable') }} {{ t('admin.accounts.groupOptionsRetry') }}</button>
    </div>
    <div v-for="item in items" :key="item.id" class="space-y-2 rounded-lg border border-gray-200 p-4 dark:border-dark-700">
      <p class="font-medium">{{ item.name }} <code>{{ item.key_prefix }}…</code> · {{ status(item) }}</p>
      <p v-if="item.enabled_until" class="text-sm text-gray-500">{{ t('adminAccessKeys.enabledUntil', { value: item.enabled_until }) }}</p>
      <p class="text-sm text-gray-500">{{ item.description || t('adminAccessKeys.noDescription') }} · {{ t('adminAccessKeys.expires', { value: item.expires_at || t('adminAccessKeys.never') }) }}</p>
      <p class="text-sm text-gray-500">{{ t('adminAccessKeys.lastUsed', { value: item.last_used_at || t('adminAccessKeys.neverUsed') }) }} {{ item.last_used_ip }}</p>
      <div class="space-y-1 text-sm text-gray-500" :aria-label="t('adminAccessKeys.summaryLabel')">
        <p v-if="item.policy.global_permissions.includes('video.full')" class="font-semibold">{{ t('adminAccessKeys.permissions.video_dfull.label') }} · {{ t('adminAccessKeys.videoScope') }}</p>
        <p v-if="item.policy.full_access" class="font-semibold text-red-600">{{ t('adminAccessKeys.fullAccessLabel') }}</p>

        <p>{{ t('adminAccessKeys.summary', { globals: item.policy.global_permissions.length, rules: item.policy.rules.length }) }}</p>
        <p v-for="(rule, index) in item.policy.rules" :key="index">{{ t('adminAccessKeys.ruleLine', { index: index + 1, summary: ruleSummary(rule) }) }}</p>
      </div>
      <div v-if="!item.revoked_at" class="flex flex-wrap gap-2">
        <button type="button" class="btn btn-secondary btn-sm" :disabled="busy || !ready" @click="edit(item)">{{ t('adminAccessKeys.editPermissions') }}</button>
        <button v-if="!isExpired(item) && isActive(item)" type="button" class="btn btn-secondary btn-sm" :disabled="busy || !ready" @click="setStatus(item, false)">{{ t('adminAccessKeys.disable') }}</button>
        <template v-if="!isExpired(item)">
          <button v-if="!isActive(item) || item.enabled_until" type="button" class="btn btn-secondary btn-sm" :disabled="busy || !ready" @click="setStatus(item, true)">{{ t('adminAccessKeys.enable') }}</button>
          <button v-for="hours in [2, 4]" :key="hours" type="button" class="btn btn-secondary btn-sm" :disabled="busy || !ready" @click="setStatus(item, true, hours)">{{ t('adminAccessKeys.enableHours', { hours }) }}</button>
        </template>
        <span v-else class="text-sm text-gray-500">{{ t('adminAccessKeys.expiredHint') }}</span>
        <button type="button" class="btn btn-secondary btn-sm" :disabled="busy || !ready" @click="rotateKey(item)">{{ t('adminAccessKeys.rotate') }}</button>
        <button type="button" class="btn btn-secondary btn-sm text-red-600" :disabled="busy || !ready" @click="revokeKey(item)">{{ t('adminAccessKeys.revoke') }}</button>
      </div>
      <div v-else>
        <button type="button" class="btn btn-secondary btn-sm text-red-600" :disabled="busy || !ready" @click="deleteRecord(item)">{{ t('adminAccessKeys.deleteRecord') }}</button>
      </div>
    </div>
    <div v-if="draft" class="space-y-4 rounded-lg border border-gray-200 p-4 dark:border-dark-700">
      <h3 class="font-semibold">{{ editingID ? t('adminAccessKeys.editTitle') : t('adminAccessKeys.createTitle') }}</h3>
      <label class="block">{{ t('adminAccessKeys.name') }}<input v-model="draft.name" data-test="name" class="input mt-1" maxlength="100" /></label>
      <label class="block">{{ t('adminAccessKeys.description') }}<textarea v-model="draft.description" class="input mt-1" maxlength="1000" /></label>
      <label class="block">{{ t('adminAccessKeys.expiration') }}<input v-model="expiration" type="datetime-local" class="input mt-1" /></label>
      <label class="block">{{ t('adminAccessKeys.allowedIps') }}<textarea v-model="ips" class="input mt-1" placeholder="192.0.2.1&#10;2001:db8::/32" /></label>
      <label class="flex gap-2"><input v-model="draft.enabled" type="checkbox" />{{ t('adminAccessKeys.enabled') }}</label>
      <p v-if="editingID" class="text-sm text-gray-500">{{ t('adminAccessKeys.windowEditHint') }}</p>
      <div class="space-y-2 rounded-lg border border-red-300 p-3">
        <label class="flex gap-2"><input data-test="full-access" type="checkbox" :checked="draft.policy.full_access || fullAccessPrompt" :disabled="busy" @change="changeFullAccess" />{{ t('adminAccessKeys.fullAccessLabel') }}</label>
        <p class="text-sm text-red-700 dark:text-red-300">{{ t('adminAccessKeys.fullAccessWarning') }}</p>
        <p v-if="draft.policy.full_access" class="text-sm">{{ t('adminAccessKeys.rulesSuspended') }}</p>
      </div>
      <fieldset :disabled="busy || !!draft.policy.full_access" class="space-y-4">
      <div class="space-y-2 rounded-lg border border-amber-300 p-3">
        <label class="flex gap-2 font-semibold"><input v-model="draft.policy.global_permissions" data-test="video-full" type="checkbox" value="video.full" :disabled="!supportsVideoFull" />{{ t('adminAccessKeys.permissions.video_dfull.label') }}</label>
        <p class="text-sm">{{ t('adminAccessKeys.videoScope') }}</p>
        <p class="text-sm text-amber-700 dark:text-amber-300">{{ t(supportsVideoFull ? 'adminAccessKeys.videoImpact' : 'adminAccessKeys.unavailable') }}</p>
      </div>
      <fieldset v-for="(rule, index) in draft.policy.rules" :key="index" class="space-y-3 rounded-lg border border-gray-200 p-3 dark:border-dark-700">
        <legend>{{ t('adminAccessKeys.ruleLegend', { index: index + 1 }) }}</legend>
        <label class="flex gap-2"><input v-model="rule.all_groups" :disabled="rule.permissions.includes('groups.full')" type="checkbox" />{{ t('adminAccessKeys.allGroups') }}</label>
        <label class="block">{{ t('adminAccessKeys.groups') }}<select v-model="rule.group_ids" :data-test="`groups-${index}`" multiple class="input mt-1" :disabled="rule.all_groups"><optgroup v-for="section in groupedGroups" :key="section.category" :label="t('keys.providers.' + section.category)"><option v-for="group in section.groups" :key="group.id" :value="group.id">{{ group.name }}</option></optgroup></select></label>
        <label class="flex gap-2 font-semibold"><input v-model="rule.permissions" :data-test="`group-full-${index}`" type="checkbox" value="groups.full" :disabled="!supportsGroupFull || rule.all_groups" />{{ t('adminAccessKeys.permissions.groups_dfull.label') }}</label>
        <p class="text-sm">{{ t(supportsGroupFull ? 'adminAccessKeys.groupScope' : 'adminAccessKeys.unavailable') }}</p>
        <p v-if="rule.permissions.includes('groups.full')" class="text-sm text-amber-700 dark:text-amber-300">{{ t('adminAccessKeys.replaceRule') }}</p>
        <template v-else>
        <p class="font-medium">{{ t('adminAccessKeys.partial') }}</p>
        <label class="flex gap-2"><input v-model="rule.include_ungrouped" type="checkbox" />{{ t('adminAccessKeys.includeUngrouped') }}</label>
        <div>{{ t('adminAccessKeys.accountTypes') }}<div class="flex flex-wrap gap-4"><label v-for="type in accountTypes" :key="type" class="flex gap-2"><input v-model="rule.account_types" type="checkbox" :value="type" />{{ type }}</label></div></div>
        <label class="block">{{ t('adminAccessKeys.platforms') }}<select v-model="rule.platforms" multiple class="input mt-1"><option v-for="platform in CONCRETE_PLATFORM_OPTIONS" :key="platform.value" :value="platform.value">{{ platform.label }}</option></select></label>
        <div>{{ t('adminAccessKeys.accountOperations') }}<div class="grid gap-2 sm:grid-cols-2"><label v-for="permission in accountPermissions" :key="permission.id" class="flex gap-2"><input v-model="rule.permissions" type="checkbox" :value="permission.id" />{{ permissionLabel(permission) }} <span class="text-xs text-gray-500">{{ permission.id }}</span></label></div></div>
        <div v-if="groupPermissions.length" class="space-y-2 rounded border border-amber-300 p-3">
          <p>{{ t('adminAccessKeys.groupOperations') }}</p>
          <p class="text-sm text-amber-700 dark:text-amber-300">{{ t('adminAccessKeys.modelAllowlistHint') }}</p>
          <div class="grid gap-2 sm:grid-cols-2"><label v-for="permission in groupPermissions" :key="permission.id" class="flex gap-2"><input v-model="rule.permissions" type="checkbox" :value="permission.id" />{{ permissionLabel(permission) }} <span class="text-xs text-gray-500">{{ permission.id }}</span></label></div>
          <template v-for="field in videoScopes" :key="field.key">
            <label v-if="rule.permissions.some(p=>p.startsWith(field.prefix))" class="block">
              {{ t('adminAccessKeys.'+field.key) }}
              <textarea class="input mt-1" :data-test="field.key" :value="rule[field.key]?.join('\n')" @change="rule[field.key]=scopeModels($event)" />
              <span class="text-xs text-gray-500">{{ t('adminAccessKeys.videoScopeHint') }}</span>
              <span v-if="field.key==='video_sale_models'&&rule.permissions.includes('groups.video_sale.delist')" class="block text-xs text-red-600">{{ t('adminAccessKeys.delistWarning') }}</span>
            </label>
          </template>
          <label v-if="rule.permissions.includes('groups.video_notes.write')" class="block">
            {{ t('adminAccessKeys.noteModels') }}
            <textarea data-test="video-note-models" class="input mt-1" :value="rule.video_note_models?.join('\n')" @change="setNoteModels(rule, $event)" />
            <span class="text-xs text-gray-500">{{ t('adminAccessKeys.noteModelsHint') }}</span>
          </label>
        </div>
        </template>
        <button type="button" class="btn btn-secondary btn-sm" @click="draft.policy.rules.splice(index, 1)">{{ t('adminAccessKeys.removeRule') }}</button>
      </fieldset>
      <button type="button" data-test="add-rule" class="btn btn-secondary btn-sm" @click="draft.policy.rules.push(emptyRule())">{{ t('adminAccessKeys.addRule') }}</button>
      <fieldset class="space-y-3 rounded-lg border border-amber-300 p-3">
        <legend>{{ t('adminAccessKeys.globalPermissions') }}</legend>
        <fieldset v-for="category in globalCategories" :key="category.name" class="space-y-2 rounded border border-gray-200 p-3 dark:border-dark-700">
          <legend class="text-sm font-medium">{{ category.name }}</legend>
          <label v-for="permission in category.permissions" :key="permission.id" class="flex gap-2"><input v-model="draft.policy.global_permissions" type="checkbox" :value="permission.id" />{{ permissionLabel(permission) }} <span class="text-xs text-gray-500">{{ permission.id }}</span></label>
        </fieldset>
      </fieldset>
      </fieldset>
      <div class="flex gap-2"><button type="button" data-test="save" class="btn btn-primary" :disabled="busy || fullAccessPrompt || !ready" @click="save">{{ busy ? t('adminAccessKeys.processing') : t('adminAccessKeys.save') }}</button><button type="button" class="btn btn-secondary" :disabled="busy" @click="draft = null">{{ t('adminAccessKeys.cancel') }}</button></div>
    </div>
    <BaseDialog :show="fullAccessPrompt" :title="t('adminAccessKeys.fullAccessConfirmTitle')" width="normal" @close="cancelFullAccess">
      <p class="text-red-700 dark:text-red-300">{{ t('adminAccessKeys.fullAccessWarning') }}</p>
      <label class="mt-4 block">{{ t('adminAccessKeys.fullAccessPhraseHint', { phrase: t('adminAccessKeys.fullAccessPhrase') }) }}<input v-model="fullAccessPhrase" data-test="full-access-phrase" class="input mt-1" autocomplete="off" /></label>
      <template #footer>
        <button type="button" data-test="full-access-cancel" class="btn btn-secondary" @click="cancelFullAccess">{{ t('adminAccessKeys.cancel') }}</button>
        <button type="button" data-test="full-access-confirm" class="btn btn-danger" :disabled="fullAccessPhrase !== t('adminAccessKeys.fullAccessPhrase')" @click="confirmFullAccess">{{ t('adminAccessKeys.fullAccessConfirmTitle') }}</button>
      </template>
    </BaseDialog>
    <TotpStepUpDialog :controller="stepUp" />
  </section>
</template>

<script setup lang="ts">
import { groupGroupsByCategory } from '@/utils/groupDisplay'
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import * as api from '@/api/admin/adminAccessKeys'
import type { AccessRule, AdminKey, AdminKeyInput, Permission } from '@/api/admin/adminAccessKeys'
import { getAllOptions } from '@/api/admin/groups'
import { CONCRETE_PLATFORM_OPTIONS } from '@/constants/platforms'
import BaseDialog from '@/components/common/BaseDialog.vue'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import { useAdminAccessKeyPermissions } from '@/composables/useAdminAccessKeyPermissions'
import { isStepUpCancelled, useStepUp } from '@/composables/useStepUp'

const { t, locale } = useI18n()
const { permissionLabel, permissionCategory } = useAdminAccessKeyPermissions()
const stepUp = useStepUp()
const items = ref<AdminKey[]>([])
const permissions = ref<Permission[]>([])
const groups = ref<{ id: number; name: string; platform: string; display_category?: string; sort_order?: number }[]>([])
const groupedGroups = computed(() => groupGroupsByCategory(groups.value))
const loading = ref(false)
const loaded = ref(false)
const groupsLoading = ref(false)
const groupsFailed = ref(false)
const groupsLoaded = ref(false)
const ready = computed(() => loaded.value && groupsLoaded.value && !loading.value && !groupsLoading.value)
const busy = ref(false)
const error = ref('')
const notice = ref('')
const secret = ref('')
const draft = ref<AdminKeyInput | null>(null)
const editingID = ref('')
const expiration = ref('')
const initialExpiration = ref('')
const ips = ref('')
const fullAccessPrompt = ref(false)
const fullAccessPhrase = ref('')
const fullAccessConfirmed = ref(false)
// 切换语言后重新阅读当前语言的风险说明，不能复用尚未保存的扩权确认。
watch(locale, () => {
  if (fullAccessConfirmed.value && draft.value) draft.value.policy.full_access = false
  fullAccessConfirmed.value = false
  cancelFullAccess()
})
const accountTypes = ['oauth', 'setup-token', 'apikey', 'upstream', 'bedrock', 'service_account']
const supportsGroupFull = computed(() => permissions.value.some(p => p.id === 'groups.full' && p.scope === 'group'))
const supportsVideoFull = computed(() => permissions.value.some(p => p.id === 'video.full' && p.scope === 'global'))
const accountPermissions = computed(() => permissions.value.filter(p => p.scope === 'account').sort((a, b) => Number(b.id === 'accounts.full') - Number(a.id === 'accounts.full')))
const groupPermissions = computed(() => permissions.value.filter(p => p.scope === 'group' && p.id !== 'groups.full'))
const globalCategories = computed(() => {
  const categories = new Map<string, Permission[]>()
  for (const permission of permissions.value.filter(p => p.scope === 'global' && p.id !== 'video.full')) {
    const name = permissionCategory(permission)
    categories.set(name, [...(categories.get(name) || []), permission])
  }
  return Array.from(categories, ([name, permissions]) => ({ name, permissions }))
})
// Go 的空切片可能序列化为 null；统一为空数组且不增加任何授权。
function normalizeItem(item: AdminKey): AdminKey {
  return { ...item, allowed_ips: item.allowed_ips ?? [], policy: {
    full_access: item.policy?.full_access ?? false,
    account_full_access: item.policy?.account_full_access ?? false,
    global_permissions: item.policy?.global_permissions ?? [],
    rules: (item.policy?.rules ?? []).map(rule => ({ ...rule,
      permissions: rule.permissions ?? [], group_ids: rule.group_ids ?? [],
      account_types: rule.account_types ?? [], platforms: rule.platforms ?? []
    }))
  } }
}
const videoScopes=[{key:'video_sale_models',prefix:'groups.video_sale.'},{key:'video_official_models',prefix:'groups.video_official.'}] as const
function scopeModels(event:Event){
 return [...new Set((event.target as HTMLTextAreaElement).value.split(/\r?\n/).map(id=>id.trim()).filter(Boolean))]
}
function setNoteModels(rule: AccessRule, event: Event) {
  rule.video_note_models = [...new Set((event.target as HTMLTextAreaElement).value.split(/\r?\n/).map(id => id.trim()).filter(Boolean))]
}
function ruleSummary(rule: AccessRule): string {
  const selectedGroups = rule.all_groups ? t('adminAccessKeys.allGroupsSummary') : rule.group_ids.map(id => groups.value.find(group => group.id === id)?.name || t('adminAccessKeys.groupFallback', { id })).join(t('adminAccessKeys.listSeparator')) || t('adminAccessKeys.noGroups')
  if (rule.permissions.includes('groups.full')) return selectedGroups + ' · ' + t('adminAccessKeys.permissions.groups_dfull.label')
  const groupLabel = selectedGroups + (rule.include_ungrouped ? t('adminAccessKeys.ungroupedSummary') : '')
  const types = rule.account_types.join(t('adminAccessKeys.listSeparator')) || t('adminAccessKeys.noAccountTypes')
  const platforms = rule.platforms.join(t('adminAccessKeys.listSeparator')) || t('adminAccessKeys.anyPlatform')
  const notes = rule.permissions.includes('groups.video_notes.write') ? ' · ' + t('adminAccessKeys.noteModels') + ' ' + (rule.video_note_models?.join(', ') || '—') : ''
  return t('adminAccessKeys.ruleSummary', { groups: groupLabel, types, platforms, count: rule.permissions.length }) + notes + videoScopes.filter(f=>rule.permissions.some(p=>p.startsWith(f.prefix))).map(f=>' · '+t('adminAccessKeys.'+f.key)+' '+(rule[f.key]?.join(', ')||'—')).join('') + (rule.permissions.includes('accounts.full') ? ` · ${t('adminAccessKeys.permissions.accounts_dfull.label')}` : '')
}
function emptyRule(): AccessRule { return { permissions: [], group_ids: [], all_groups: false, include_ungrouped: false, account_types: [], platforms: [] } }
function report(e: unknown) { if (!isStepUpCancelled(e)) error.value = (e as { message?: string })?.message || t('adminAccessKeys.operationFailed') }
async function loadGroups() {
  if (groupsLoading.value) return
  groupsLoading.value = true
  groupsLoaded.value = false
  groupsFailed.value = false
  try {
    groups.value = await getAllOptions({ includeInactive: true })
    groupsLoaded.value = true
  } catch { groupsFailed.value = true } finally { groupsLoading.value = false }
}
async function load() {
  if (loading.value || groupsLoading.value) return
  loading.value = true
  loaded.value = false
  error.value = ''
  void loadGroups()
  try {
    const result = await api.list()
    items.value = (result.items ?? []).map(normalizeItem)
    permissions.value = result.permissions ?? []
    loaded.value = true
  } catch (e) { report(e) } finally { loading.value = false }
}
function edit(item?: AdminKey) {
  if (!ready.value) return
  error.value = ''; notice.value = ''; secret.value = ''
  cancelFullAccess()
  fullAccessConfirmed.value = false
  editingID.value = item?.id || ''
  draft.value = item ? JSON.parse(JSON.stringify({ name: item.name, description: item.description, enabled: item.enabled, expires_at: item.expires_at, allowed_ips: item.allowed_ips, policy: item.policy, expected_updated_at: item.updated_at })) : { name: '', description: '', enabled: true, expires_at: null, allowed_ips: [], policy: { rules: [emptyRule()], global_permissions: [] } }
  if (draft.value && supportsGroupFull.value && !draft.value.policy.rules.length) draft.value.policy.rules.push(emptyRule())
  const date = item?.expires_at ? new Date(item.expires_at) : null
  expiration.value = date ? new Date(date.getTime() - date.getTimezoneOffset() * 60000).toISOString().slice(0, 16) : ''
  initialExpiration.value = expiration.value
  ips.value = item?.allowed_ips.join('\n') || ''
}
function changeFullAccess(event: Event) {
  if (!draft.value || busy.value) return
  if ((event.target as HTMLInputElement).checked) {
    fullAccessPhrase.value = ''
    fullAccessPrompt.value = true
  } else {
    draft.value.policy.full_access = false
    fullAccessConfirmed.value = false
  }
}
function cancelFullAccess() {
  fullAccessPrompt.value = false
  fullAccessPhrase.value = ''
}
function confirmFullAccess() {
  if (!draft.value || fullAccessPhrase.value !== t('adminAccessKeys.fullAccessPhrase')) return
  draft.value.policy.full_access = true
  fullAccessConfirmed.value = true
  cancelFullAccess()
}
async function mutate(action: () => Promise<void>) {
  if (!ready.value) return
  busy.value = true; error.value = ''; notice.value = ''; secret.value = ''
  try { await stepUp.run(action) } catch (e) { report(e) } finally { busy.value = false }
}
function replace(item: AdminKey) { items.value = [normalizeItem(item), ...items.value.filter(key => key.id !== item.id)] }
async function save() {
  if (!draft.value || busy.value || fullAccessPrompt.value || !ready.value) return
  if (!draft.value.name.trim()) { error.value = t('adminAccessKeys.nameRequired'); return }
  const date = expiration.value ? new Date(expiration.value) : null
  if (date && !Number.isFinite(date.getTime())) { error.value = t('adminAccessKeys.expirationInvalid'); return }
  const input: AdminKeyInput = JSON.parse(JSON.stringify(draft.value))
  if (input.policy.rules.some(rule => rule.permissions.includes('groups.full') && (!rule.group_ids.length || rule.all_groups))) {
    error.value = t('adminAccessKeys.groupRequired')
    return
  }
  if ((!supportsVideoFull.value && input.policy.global_permissions.includes('video.full')) ||
      (!supportsGroupFull.value && input.policy.rules.some(rule => rule.permissions.includes('groups.full')))) {
    error.value = t('adminAccessKeys.unavailable')
    return
  }
  // A blank editor row is not an additional saved group rule.
  const original = items.value.find(item => item.id === editingID.value)
  if (supportsGroupFull.value && !original?.policy.rules.length && input.policy.rules.length === 1 &&
      JSON.stringify(input.policy.rules[0]) === JSON.stringify(emptyRule())) input.policy.rules = []
  input.policy.rules = input.policy.rules.map(rule => rule.permissions.includes('groups.full')
    ? { ...emptyRule(), permissions: ['groups.full'], group_ids: rule.group_ids }
    : rule)
  if (input.policy.rules.some(rule => rule.permissions.includes('accounts.full') && (!rule.account_types.length || (!rule.all_groups && !rule.include_ungrouped && !rule.group_ids.length)))) { error.value = t('adminAccessKeys.accountFullAccessScopeRequired'); return }
  input.confirm_full_access = !!input.policy.full_access && fullAccessConfirmed.value
  delete input.policy.account_full_access
  input.name = input.name.trim()
  // 未修改日期时保留服务端原值，避免丢失秒数、微秒或时区精度。
  if (expiration.value !== initialExpiration.value) input.expires_at = date?.toISOString() || null
  input.allowed_ips = ips.value.split(/[\n,]/).map(ip => ip.trim()).filter(Boolean)
  await mutate(async () => {
    if (editingID.value) {
      try { replace(await api.update(editingID.value, input)) } catch (e) {
        const failure = e as { status?: number, code?: string }
        if (failure?.status === 409) throw new Error(t('adminAccessKeys.stale'))
        if (failure?.code === 'ERR_NETWORK' || failure?.code === 'ECONNABORTED') throw new Error(t('adminAccessKeys.uncertain'))
        throw e
      }
    }
    else { const result = await api.create(input); replace(result.item); secret.value = result.key }
    draft.value = null
    notice.value = t('adminAccessKeys.saved')
  })
}
async function setStatus(item: AdminKey, enabled: boolean, hours?: number) {
  if (busy.value) return
  await mutate(async () => {
    replace(await api.updateStatus(item.id, { enabled, ...(hours === undefined ? {} : { hours }), expected_updated_at: item.updated_at }))
    notice.value = t('adminAccessKeys.statusUpdated')
  })
}
async function rotateKey(item: AdminKey) {
  if (!confirm(t('adminAccessKeys.rotateConfirm', { name: item.name }))) return
  await mutate(async () => { const result = await api.rotate(item.id); replace(result.item); secret.value = result.key; notice.value = t('adminAccessKeys.rotated') })
}
async function revokeKey(item: AdminKey) {
  if (!confirm(t('adminAccessKeys.revokeConfirm', { name: item.name }))) return
  await mutate(async () => { await api.revoke(item.id); replace({ ...item, enabled: false, revoked_at: new Date().toISOString() }); if (editingID.value === item.id) draft.value = null; notice.value = t('adminAccessKeys.revoked') })
}
async function deleteRecord(item: AdminKey) {
  if (busy.value || !item.revoked_at) return
  if (!confirm(t('adminAccessKeys.deleteConfirm', { name: item.name }))) return
  await mutate(async () => {
    await api.deleteRecord(item.id)
    items.value = items.value.filter(key => key.id !== item.id)
    if (editingID.value === item.id) draft.value = null
    notice.value = t('adminAccessKeys.removed')
  })
}
async function copySecret() { try { await navigator.clipboard.writeText(secret.value); notice.value = t('adminAccessKeys.copied') } catch { error.value = t('adminAccessKeys.copyFailed') } }
const now = ref(Date.now())
let statusTimer: ReturnType<typeof setInterval> | undefined
function isExpired(item: AdminKey) { return !!item.expires_at && new Date(item.expires_at).getTime() <= now.value }
function windowElapsed(item: AdminKey) { return !!item.enabled_until && new Date(item.enabled_until).getTime() <= now.value }
function isActive(item: AdminKey) { return item.enabled && !item.revoked_at && !isExpired(item) && !windowElapsed(item) }
function status(item: AdminKey) {
  return item.revoked_at ? t('adminAccessKeys.statusRevoked') : isExpired(item) ? t('adminAccessKeys.statusExpired') : !item.enabled ? t('adminAccessKeys.statusDisabled') : windowElapsed(item) ? t('adminAccessKeys.statusWindowElapsed') : t('adminAccessKeys.statusEnabled')
}
onMounted(() => { void load(); statusTimer = setInterval(() => { now.value = Date.now() }, 1000) })
onUnmounted(() => { if (statusTimer !== undefined) clearInterval(statusTimer) })
</script>
