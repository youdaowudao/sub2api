<template>
  <section class="card" data-testid="request-body-fixes">
    <div class="border-b border-gray-100 px-6 py-4 dark:border-dark-700">
      <h2 class="text-lg font-semibold text-gray-900 dark:text-white">{{ t(key + 'title') }}</h2>
      <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t(key + 'hint') }}</p>
    </div>
    <div class="space-y-5 p-6 text-sm">
      <div v-for="field in fields" :key="field" class="flex items-start justify-between gap-4">
        <div>
          <span class="input-label">{{ t(key + field) }}</span>
          <p class="text-xs text-gray-500 dark:text-gray-400">{{ t(key + field + 'Hint') }}</p>
          <p v-if="field === 'http_tool_rewrite' && view.saved?.[field]" class="mt-1 text-xs text-amber-700 dark:text-amber-400">
            {{ t(key + 'warning') }}
          </p>
          <p v-if="ready && view.saved?.[field] !== view.effective?.[field]" class="text-xs text-amber-700 dark:text-amber-400">
            {{ t(key + 'syncing') }} {{ t(key + (view.effective?.[field] ? 'on' : 'off')) }}
          </p>
        </div>
        <Toggle v-if="ready && view.saved" :key="String(blocked)" :aria-label="t(key + field)" :disabled="busy || blocked"
          :model-value="view.saved[field]" @update:model-value="save(field, $event)" />
      </div>
      <p v-if="!ready || notice" role="status" aria-live="polite" class="text-sm text-gray-600 dark:text-gray-300">
        {{ t(key + (ready ? notice : 'unavailable')) }}
      </p>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Toggle from '@/components/common/Toggle.vue'
import { adminAPI } from '@/api'
import type { BodyFixKey, BodyFixView } from '@/api/admin/settings'

const props = defineProps<{ view: BodyFixView }>()
const emit = defineEmits<{ saved: [view: BodyFixView] }>()
const key = 'admin.settings.requestBodyFixes.'
const { t } = useI18n()
const fields = ['ws_bridge_tool_detection', 'http_tool_rewrite'] as const
const busy = ref(false)
const blocked = ref(false)
const notice = ref('')

function valid(value: BodyFixView['saved']) {
  return !!value && Number.isSafeInteger(value.revision) && value.revision >= 0 &&
    fields.every(field => typeof value[field] === 'boolean')
}

const ready = computed(() => valid(props.view.saved) && valid(props.view.effective))

watch(() => props.view, () => {
  blocked.value = false
  if (!busy.value && notice.value !== 'saved') notice.value = ''
})

async function save(field: BodyFixKey, enabled: boolean) {
  const previous = props.view.saved
  if (!previous || !ready.value || blocked.value || busy.value) return
  busy.value = true
  notice.value = 'busy'
  try {
    const view = await adminAPI.settings.updateRequestBodyFix(field, enabled, previous.revision)
    if (!valid(view?.saved) || !valid(view?.effective) || view.saved?.revision !== previous.revision + 1 ||
      !fields.every(k => view.saved?.[k] === (k === field ? enabled : previous[k])) ||
      view.effective?.revision !== view.saved?.revision ||
      !fields.every(k => view.effective?.[k] === view.saved?.[k])) {
      blocked.value = true
      notice.value = 'unknown'
      return
    }
    notice.value = 'saved'
    emit('saved', view)
  } catch (err) {
    blocked.value = true
    notice.value = (err as { status?: number })?.status === 409 ? 'conflict' : 'unknown'
  } finally {
    busy.value = false
  }
}
</script>
