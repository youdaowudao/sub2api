<template>
  <section class="card" aria-labelledby="user-account-block-title">
    <div class="border-b border-gray-100 px-6 py-4 dark:border-dark-700">
      <h2 id="user-account-block-title" class="text-lg font-semibold text-gray-900 dark:text-white">
        {{ t(`${ns}.title`) }}
      </h2>
      <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t(`${ns}.description`) }}</p>
    </div>

    <div class="space-y-4 px-6 py-4">
      <div class="max-w-sm">
        <label for="user-account-block-duration" class="input-label">{{ t(`${ns}.duration`) }}</label>
        <Select
          id="user-account-block-duration"
          :model-value="duration"
          :options="durationOptions"
          :disabled="saving || loadFailed || blocking"
          :aria-label="t(`${ns}.duration`)"
          @update:model-value="setDuration"
        />
        <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t(`${ns}.durationHint`) }}</p>
        <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t(`${ns}.unconfirmedSaveHint`) }}</p>
      </div>

      <div class="space-y-2 rounded-lg border border-gray-200 p-3 dark:border-dark-600">
        <div class="flex flex-wrap items-end gap-3">
          <div class="min-w-0 flex-1 basis-36">
            <label for="user-account-block-user-id" class="input-label">{{ t(`${ns}.userID`) }}</label>
            <input id="user-account-block-user-id" v-model="userIDInput" type="text" inputmode="numeric" class="input w-full" :disabled="blocking" @keydown.enter.prevent />
          </div>
          <div class="min-w-0 flex-1 basis-36">
            <label for="user-account-block-account-id" class="input-label">{{ t(`${ns}.accountID`) }}</label>
            <input id="user-account-block-account-id" v-model="accountIDInput" type="text" inputmode="numeric" class="input w-full" :disabled="blocking" @keydown.enter.prevent />
          </div>
          <button type="button" class="btn btn-primary btn-sm shrink-0" :disabled="!canAdd" @click="add">{{ t(`${ns}.add`) }}</button>
        </div>
        <p class="text-sm text-gray-500 dark:text-gray-400">{{ t(`${ns}.addHint`) }}</p>
        <p v-if="loadFailed" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ t(`${ns}.settingsReadFailed`) }}</p>
        <p v-else-if="saving || duration !== savedDuration" class="text-sm text-gray-500 dark:text-gray-400">{{ t(`${ns}.saveBeforeAdd`) }}</p>
        <p v-else-if="invalidIDInput" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ t(`${ns}.invalidIDInput`) }}</p>
      </div>

      <div class="flex flex-wrap items-center justify-between gap-2">
        <h3 class="font-medium text-gray-900 dark:text-white">{{ t(`${ns}.listTitle`) }}</h3>
        <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="load">
          {{ t(`${ns}.${loadError ? 'retry' : 'refresh'}`) }}
        </button>
      </div>

      <div :aria-busy="busy">
        <p v-if="loadError" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ loadError }}</p>
        <p v-else-if="busy && !loaded" class="text-sm text-gray-500 dark:text-gray-400">{{ t('common.loading') }}</p>
        <p v-else-if="loaded && items.length === 0" class="text-sm text-gray-500 dark:text-gray-400">{{ t(`${ns}.empty`) }}</p>
        <div v-else-if="items.length" class="overflow-x-auto">
          <AdminColumnTable layout-key="user-account-blocks" class="min-w-full divide-y divide-gray-100 text-left text-sm dark:divide-dark-700">
            <thead class="text-gray-500 dark:text-gray-400">
              <tr>
                <th :data-column-key="column" v-for="column in columns" :key="column" scope="col" class="whitespace-nowrap px-2 py-2 font-medium">
                  {{ t(`${ns}.${column}`) }}
                </th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-100 text-gray-900 dark:divide-dark-700 dark:text-white">
              <tr v-for="item in items" :key="`${item.user_id}:${item.account_id}`">
                <td class="whitespace-nowrap px-2 py-2">#{{ item.user_id }}</td>
                <td class="whitespace-nowrap px-2 py-2">#{{ item.account_id }}</td>
                <td class="whitespace-nowrap px-2 py-2">{{ formatDateTime(item.created_at) }}</td>
                <td class="whitespace-nowrap px-2 py-2">{{ formatDateTime(item.expires_at) }}</td>
                <td class="whitespace-nowrap px-2 py-2">
                  <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="remove(item)">
                    {{ t(`${ns}.remove`) }}
                  </button>
                </td>
              </tr>
            </tbody>
          </AdminColumnTable>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import AdminColumnTable from '@/components/common/AdminColumnTable.vue'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { deleteUserAccountBlock, listUserAccountBlocks, type UserAccountBlockItem } from '@/api/admin/settings'
import Select from '@/components/common/Select.vue'
import { useAppStore } from '@/stores/app'
import { extractApiErrorCode } from '@/utils/apiError'
import { formatDateTime } from '@/utils/format'
import { blockWriteErrorMessage } from './userAccountBlockErrors'
import { USER_ACCOUNT_BLOCK_DURATION_HOURS } from './userAccountBlockDuration'
import { isUserAccountBlockID, useUserAccountBlockAction } from '@/composables/useUserAccountBlockAction'

const props = defineProps<{ active: boolean; savedDuration: number; saving: boolean; loadFailed: boolean }>()
const duration = defineModel<number>({ required: true })
const { t } = useI18n()
const appStore = useAppStore()
const ns = 'admin.settings.userAccountBlock'
const columns = ['user', 'account', 'createdAt', 'expiresAt', 'action']
const durationOptions = computed(() => USER_ACCOUNT_BLOCK_DURATION_HOURS.map(value => ({
  value,
  label: value < 24 ? t(`${ns}.hours`, { n: value }) : value === 24 ? t(`${ns}.day`) : t(`${ns}.days`, { n: value / 24 }),
})))
const { blocking, block } = useUserAccountBlockAction()
const userIDInput = ref('')
const accountIDInput = ref('')

function parseID(input: string): number | undefined {
  const digits = input.trim().replace(/^#/, '')
  if (!/^[0-9]+$/.test(digits)) return
  const id = Number(digits)
  if (isUserAccountBlockID(id)) return id
}

const userID = computed(() => parseID(userIDInput.value))
const accountID = computed(() => parseID(accountIDInput.value))
const invalidIDInput = computed(() => (userIDInput.value.trim() !== '' && userID.value === undefined) || (accountIDInput.value.trim() !== '' && accountID.value === undefined))

const busy = ref(false)
const loaded = ref(false)
const loadError = ref('')
const items = ref<UserAccountBlockItem[]>([])
let reloadOnEntry = false
const canAdd = computed(() => !busy.value && !props.loadFailed && !props.saving && duration.value === props.savedDuration && userID.value !== undefined && accountID.value !== undefined)

function setDuration(value: string | number | boolean | null) {
  if (!props.saving && !props.loadFailed && !blocking.value && typeof value === 'number' && USER_ACCOUNT_BLOCK_DURATION_HOURS.includes(value)) duration.value = value
}

function finishRequest() {
  busy.value = false
  if (reloadOnEntry && props.active) void load()
}

async function load() {
  if (busy.value) return
  reloadOnEntry = false
  busy.value = true
  loadError.value = ''
  try {
    items.value = await listUserAccountBlocks()
    loaded.value = true
  } catch (error) {
    loadError.value = t(`${ns}.errors.${extractApiErrorCode(error) === 'RATE_LIMITED' ? 'readRateLimit' : 'loadFailed'}`)
  } finally {
    finishRequest()
  }
}

async function remove(item: UserAccountBlockItem) {
  if (busy.value) return
  busy.value = true
  try {
    await deleteUserAccountBlock(item.user_id, item.account_id)
    items.value = items.value.filter(existing => existing.user_id !== item.user_id || existing.account_id !== item.account_id)
    appStore.showSuccess(t(`${ns}.removed`))
  } catch (error) {
    const message = blockWriteErrorMessage(error, t, `${ns}.removeFailed`)
    if (message) appStore.showError(message)
  } finally {
    finishRequest()
  }
}

async function add() {
  if (!canAdd.value) return
  busy.value = true
  try {
    const item = await block(userID.value, accountID.value)
    if (!item) return
    items.value = [item, ...items.value.filter(existing => existing.user_id !== item.user_id || existing.account_id !== item.account_id)]
      .sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at) || a.user_id - b.user_id || a.account_id - b.account_id)
    userIDInput.value = ''
    accountIDInput.value = ''
  } finally {
    finishRequest()
  }
}

watch(() => props.active, (active, _, onCleanup) => {
  if (!active) return
  if (busy.value) {
    reloadOnEntry = true
    onCleanup(() => { reloadOnEntry = false })
  } else {
    void load()
  }
}, { immediate: true })
</script>
