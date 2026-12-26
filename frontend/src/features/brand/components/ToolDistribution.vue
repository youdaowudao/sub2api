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
  <section v-if="packages.length || command" class="card space-y-3 p-5" data-testid="owner-tools">
    <h3 v-if="!edit" class="font-semibold">{{ t('toolDistribution.title') }}</h3>
    <p v-if="packages.length" class="text-sm text-gray-500 dark:text-dark-400">{{ t('toolDistribution.ownerHelp') }}</p>
    <div v-if="packages.length" class="flex flex-wrap gap-3">
      <a v-for="item in packages" :key="item.key" :href="item.href" target="_blank" rel="noopener noreferrer"
        class="btn btn-secondary w-full sm:w-auto">
        <Icon name="download" size="sm" class="mr-2" />{{ t('toolDistribution.' + item.key) }}
      </a>
    </div>
    <button v-if="command" type="button" class="btn btn-secondary" @click="copyToClipboard(command, t('dashboard.quickStart.step3HelperCopied'))">
      <Icon :name="copied ? 'check' : 'copy'" size="sm" class="mr-2" />{{ t('toolDistribution.copy') }}
    </button>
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
const { copied, copyToClipboard } = useClipboard()
const platforms = ['windows', 'mac', 'image_windows', 'image_mac'] as const
const fields = [...platforms, 'helper_script', 'codex_scripts'] as const
const packages = computed(() => platforms.map(key => ({
  key, href: toolAddress(props.modelValue?.[key], props.host)
})).filter(item => item.href))
const command = computed(() => helperInstallCommand(props.modelValue?.helper_script, props.host))

function update(key: keyof ToolDownloads, event: Event) {
  emit('update:modelValue', { ...props.modelValue, [key]: (event.target as HTMLInputElement).value.trim() })
}
</script>
