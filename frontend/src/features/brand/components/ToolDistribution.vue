<template>
  <fieldset v-if="edit" class="space-y-4 rounded-xl border border-gray-200 p-4 dark:border-dark-600">
    <legend class="px-1 font-medium">{{ t('toolDistribution.title') }}</legend>
    <p class="text-sm text-gray-500 dark:text-dark-400">{{ t('toolDistribution.adminHelp') }}</p>
    <div class="grid gap-3 sm:grid-cols-2">
      <label v-for="key in fields" :key="key" class="min-w-0 space-y-1">
        <span class="input-label">{{ t('toolDistribution.' + key) }}</span>
        <input class="input" :value="modelValue?.[key]" :data-testid="'tool-' + key"
          inputmode="url" autocomplete="off" @input="update(key, $event)" />
      </label>
    </div>
  </fieldset>
  <section v-if="packages.length || commands.length" class="card space-y-3 p-5" data-testid="owner-tools">
    <h3 v-if="!edit" class="font-semibold">{{ t('toolDistribution.title') }}</h3>
    <p v-if="packages.length" class="text-sm text-gray-500 dark:text-dark-400">{{ t('toolDistribution.ownerHelp') }}</p>
    <div v-if="packages.length" class="flex flex-wrap gap-3">
      <a v-for="item in packages" :key="item.key" :href="item.href" target="_blank" rel="noopener noreferrer"
        class="btn btn-secondary w-full sm:w-auto">
        <Icon name="download" size="sm" class="mr-2" />{{ t('toolDistribution.' + item.key) }}
      </a>
    </div>
    <div v-for="item in commands" :key="item.key" class="flex min-w-0 flex-wrap items-center gap-3">
      <div class="min-w-0 flex-1 basis-64">
        <p class="text-sm font-medium">{{ t('toolDistribution.' + item.key) }}</p>
        <code class="mt-1 block whitespace-pre-wrap break-all text-xs text-gray-500 dark:text-dark-300">{{ item.value }}</code>
      </div>
      <button type="button" class="btn btn-secondary btn-sm" :aria-label="t('toolDistribution.' + item.key) + ' · ' + t('common.copy')" :data-testid="'copy-' + item.key"
        @click="copyToClipboard(item.value, t('dashboard.quickStart.step3HelperCopied'))">
        <Icon name="copy" size="sm" class="mr-2" />{{ t(item.key === 'codex_scripts' ? 'common.copy' : 'toolDistribution.commands') }}
      </button>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { useClipboard } from '@/composables/useClipboard'
import type { ToolDownloads } from '@/types'
import { helperInstallCommand, toolAddress } from '../tools'

const props = defineProps<{ edit?: boolean; host?: string; modelValue?: ToolDownloads }>()
const emit = defineEmits<{ 'update:modelValue': [tools: ToolDownloads] }>()
const { t } = useI18n()
const { copyToClipboard } = useClipboard()
const platforms = ['windows', 'mac', 'image_windows', 'image_mac'] as const
const scripts = ['helper_script', 'helper_unix', 'image_script', 'image_unix'] as const
const fields = [...platforms, ...scripts, 'codex_scripts'] as const
const packages = computed(() => platforms.map(key => ({
  key, href: toolAddress(props.modelValue?.[key], props.host)
})).filter(item => item.href))
const commands = computed(() => {
  const items: { key: keyof ToolDownloads; value: string }[] = scripts.map(key => ({
    key, value: helperInstallCommand(props.modelValue?.[key], props.host, key.endsWith('_unix'))
  })).filter(item => item.value)
  const base = toolAddress(props.modelValue?.codex_scripts, props.host)
  if (base && !props.edit && !new URL(base).search && !new URL(base).hash) {
    items.push({ key: 'codex_scripts', value: base.replace(/\/?$/, '/') })
  }
  return items
})

function update(key: keyof ToolDownloads, event: Event) {
  emit('update:modelValue', { ...props.modelValue, [key]: (event.target as HTMLInputElement).value.trim() })
}
</script>
