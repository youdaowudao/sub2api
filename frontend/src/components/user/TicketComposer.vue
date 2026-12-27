<template>
  <div class="space-y-3">
    <textarea v-model="text" :disabled="busy" :placeholder="t('tickets.description')"
      :aria-label="t('tickets.description')" class="input min-h-28 resize-y" @paste="paste" />
    <div v-if="files.length" class="flex flex-wrap gap-2">
      <div v-for="(image, index) in previews" :key="image" class="relative">
        <img :src="image" :alt="files[index].name" class="h-20 w-20 rounded-lg border object-contain" />
        <button type="button" :disabled="busy" :title="t('tickets.remove')" :aria-label="t('tickets.remove')"
          class="absolute right-0 top-0 rounded-full bg-gray-800 p-1 text-white" @click="remove(index)">
          <Icon name="x" size="sm" />
        </button>
      </div>
    </div>
    <div class="flex flex-wrap items-center gap-2">
      <input ref="picker" type="file" accept="image/*" multiple class="hidden" @change="choose" />
      <button type="button" class="btn btn-secondary" :disabled="busy" @click="picker?.click()">
        {{ t('tickets.attach') }}
      </button>
      <slot />
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'

defineProps<{ busy: boolean }>()
const text = defineModel<string>('text', { required: true })
const files = defineModel<File[]>('files', { required: true })
const { t } = useI18n()
const picker = ref<HTMLInputElement>()
const previews = ref<string[]>([])

watch(files, (next, _, cleanup) => {
  const urls = next.map(file => URL.createObjectURL(file))
  previews.value = urls
  cleanup(() => urls.forEach(url => URL.revokeObjectURL(url)))
}, { immediate: true })

function choose() {
  if (!picker.value?.files) return
  files.value = [...files.value, ...picker.value.files]
  picker.value.value = ''
}

function paste(event: ClipboardEvent) {
  const images = Array.from(event.clipboardData?.files ?? []).filter(file => file.type.startsWith('image/'))
  if (!images.length) return
  files.value = [...files.value, ...images]
  if (!event.clipboardData?.getData('text/plain')) event.preventDefault()
}

function remove(index: number) {
  files.value = files.value.filter((_, i) => i !== index)
}
</script>
