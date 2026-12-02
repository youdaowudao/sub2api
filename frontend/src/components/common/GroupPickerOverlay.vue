<template>
  <div ref="viewport" class="group-picker-viewport">
    <div ref="panel" class="group-picker-panel" :style="panelStyle">
      <slot />
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'

const props = defineProps<{ anchor: HTMLElement | null; columns: number }>()
const viewport = ref<HTMLElement | null>(null)
const panel = ref<HTMLElement | null>(null)
const inset = 8
const anchorGap = 4
const columnWidth = 288
const left = ref(inset)
const top = ref(inset)
let observer: ResizeObserver | undefined

const panelStyle = computed(() => ({
  width: `min(${Math.max(1, props.columns) * columnWidth}px, calc(100% - ${inset * 2}px))`,
  marginLeft: `${left.value}px`,
  marginTop: `${top.value}px`,
}))

function positionPanel() {
  if (!viewport.value || !panel.value || !props.anchor) return
  const { clientWidth, clientHeight } = viewport.value
  const { offsetWidth, offsetHeight } = panel.value
  const rect = props.anchor.getBoundingClientRect()
  left.value = Math.max(inset, Math.min(rect.left, clientWidth - offsetWidth - inset))
  const lastTop = clientHeight - offsetHeight - inset
  const below = rect.bottom + anchorGap
  const above = rect.top - anchorGap - offsetHeight
  top.value = below > lastTop && above >= inset
    ? above
    : Math.max(inset, Math.min(below, lastTop))
}

function onScroll(event: Event) {
  if (event.target !== viewport.value) positionPanel()
}

watch(() => [props.anchor, props.columns], positionPanel, { flush: 'post' })

onMounted(() => {
  positionPanel()
  window.addEventListener('resize', positionPanel)
  window.addEventListener('scroll', onScroll, { capture: true, passive: true })
  if (typeof ResizeObserver !== 'undefined' && viewport.value && panel.value) {
    observer = new ResizeObserver(positionPanel)
    observer.observe(viewport.value)
    observer.observe(panel.value)
  }
})

onBeforeUnmount(() => {
  observer?.disconnect()
  window.removeEventListener('resize', positionPanel)
  window.removeEventListener('scroll', onScroll, true)
})
</script>

<style scoped>
.group-picker-viewport {
  position: fixed;
  inset: 0;
  z-index: 100000020;
  overflow: hidden auto;
  overscroll-behavior: contain;
  pointer-events: none;
}

.group-picker-panel {
  margin-bottom: 8px;
  pointer-events: auto;
}
</style>
