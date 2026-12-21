<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import HelpTooltip from '@/components/common/HelpTooltip.vue'

const props = defineProps<{
  platform?: string
  type?: string
  detection?: Record<string, unknown>
  recheckPending?: boolean
}>()
const model = defineModel<string>({ default: '' })
const { t } = useI18n()
const emit = defineEmits<{ recheck: [] }>()
const checked = computed(() => props.detection?.checked === true)
const detectedHeader = computed(() => typeof props.detection?.header === 'string' ? props.detection.header : '')
const observedHeader = computed(() => typeof props.detection?.observed_header === 'string' ? props.detection.observed_header : '')
const warning = computed(() => {
  const value = props.detection?.warning
  if (value === 'multiple_headers' && !detectedHeader.value) return 'multiple_headers_unresolved'
  return typeof value === 'string' ? value : ''
})

interface HeaderExample {
  label: string
  header: string
  note?: string
}

// 各平台官方 API 在响应头中声明请求标识的头名。
const OFFICIAL_REQUEST_ID_HEADERS: Record<string, { platform: string; header: string }> = {
  openai: { platform: 'OpenAI', header: 'x-request-id' },
  anthropic: { platform: 'Anthropic', header: 'request-id' },
  gemini: { platform: 'Gemini', header: 'x-goog-request-id' },
  antigravity: { platform: 'Antigravity', header: 'x-goog-request-id' },
  grok: { platform: 'Grok', header: 'xai-request-id' }
}

// API Key 账号显示常见中转头，另提供平台官方 API 的示例。
const examples = computed<HeaderExample[]>(() => {
  const items: HeaderExample[] = []
  if (props.type === 'apikey') {
    items.push({
      label: 'sub2api',
      header: 'X-Client-Request-ID',
      note: t('admin.accounts.upstreamRequestIdHeaderHelp.sub2apiNote')
    })
    items.push({ label: 'new-api / one-api', header: 'X-Oneapi-Request-Id' })
  }
  const official = props.platform ? OFFICIAL_REQUEST_ID_HEADERS[props.platform] : undefined
  if (official) {
    items.push({
      label: t('admin.accounts.upstreamRequestIdHeaderHelp.official', { platform: official.platform }),
      header: official.header
    })
  }
  return items
})
</script>

<template>
  <div>
    <div class="flex items-center">
      <label class="input-label">{{ t('admin.accounts.upstreamRequestIdHeader') }}</label>
      <HelpTooltip width-class="w-80">
        <p>{{ t('admin.accounts.upstreamRequestIdHeaderHelp.intro') }}</p>
        <template v-if="examples.length">
          <p class="mt-2 font-medium">{{ t('admin.accounts.upstreamRequestIdHeaderHelp.examplesTitle') }}</p>
          <ul class="mt-1 space-y-1.5">
            <li v-for="item in examples" :key="item.label">
              <div class="flex items-center justify-between gap-3">
                <span class="text-gray-300">{{ item.label }}</span>
                <code class="select-all rounded bg-white/10 px-1.5 py-0.5 font-mono text-[11px] text-white">{{ item.header }}</code>
              </div>
              <p v-if="item.note" class="mt-0.5 text-gray-400">{{ item.note }}</p>
            </li>
          </ul>
        </template>
      </HelpTooltip>
    </div>
    <input
      v-model="model"
      data-testid="upstream-request-id-header"
      type="text"
      class="input"
      :placeholder="t('admin.accounts.upstreamRequestIdHeaderPlaceholder')"
    />
    <p v-if="recheckPending" class="input-hint">{{ t('admin.accounts.upstreamRequestIdDetection.pending') }}</p>
    <div v-else-if="checked" class="mt-1 flex flex-wrap items-start gap-x-2 gap-y-1 text-xs">
      <p v-if="warning" data-testid="upstream-request-id-warning" class="text-amber-600 dark:text-amber-400">
        {{ t('admin.accounts.upstreamRequestIdDetection.warnings.' + warning, { header: detectedHeader, observed: observedHeader }) }}
      </p>
      <p v-else-if="detectedHeader" class="text-gray-500 dark:text-gray-400">
        {{ t('admin.accounts.upstreamRequestIdDetection.confirmed', { header: detectedHeader }) }}
      </p>
      <button
        type="button"
        data-testid="upstream-request-id-recheck"
        class="text-primary-600 hover:underline dark:text-primary-400"
        @click="emit('recheck')"
      >
        {{ t('admin.accounts.upstreamRequestIdDetection.recheck') }}
      </button>
    </div>
  </div>
</template>
