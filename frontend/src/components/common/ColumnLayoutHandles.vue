<template>
  <button
    v-if="movable"
    type="button"
    class="col-reorder"
    data-test="col-reorder"
    :title="t('common.reorderColumnHint')"
    :aria-label="t('common.reorderColumnHint')"
    @pointerdown.stop="$emit('reorder', $event)"
    @click.stop
    @dblclick.stop
    @keydown.left.prevent.stop="$emit('move', -1)"
    @keydown.right.prevent.stop="$emit('move', 1)"
  >
    <svg aria-hidden="true" viewBox="0 0 12 16" width="12" height="16" fill="currentColor"><circle cx="4" cy="4" r="1.25"/><circle cx="8" cy="4" r="1.25"/><circle cx="4" cy="8" r="1.25"/><circle cx="8" cy="8" r="1.25"/><circle cx="4" cy="12" r="1.25"/><circle cx="8" cy="12" r="1.25"/></svg>
  </button>
  <span
    v-if="resizable"
    class="col-resizer"
    :class="{ 'is-resizing': resizing }"
    role="separator"
    aria-orientation="vertical"
    :title="t(adminMode ? 'common.resizeAdminColumnHint' : 'common.resizeColumnHint')"
    data-test="col-resizer"
    @pointerdown.stop="$emit('resize', $event)"
    @click.stop
    @dblclick.stop="$emit('reset', $event)"
  ></span>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'

defineProps<{ movable: boolean; resizable: boolean; resizing: boolean; adminMode: boolean }>()
defineEmits<{
  resize: [event: PointerEvent]
  reorder: [event: PointerEvent]
  reset: [event: MouseEvent]
  move: [delta: -1 | 1]
}>()
const { t } = useI18n()
</script>

<style>
.col-resizer {
  position: absolute;
  top: 0;
  right: 0;
  bottom: 0;
  width: 8px;
  cursor: col-resize;
  touch-action: none;
  z-index: 1;
}
.col-resizer::after {
  content: '';
  position: absolute;
  top: 25%;
  bottom: 25%;
  right: 3px;
  width: 2px;
  border-radius: 1px;
  background-color: rgb(229 231 235);
  transition: background-color 0.15s;
}
.col-resizer:hover::after,
.col-resizer.is-resizing::after {
  top: 0;
  bottom: 0;
  background-color: rgb(var(--p500));
}
.dark .col-resizer::after { background-color: rgb(55 65 81); }
.dark .col-resizer:hover::after,
.dark .col-resizer.is-resizing::after { background-color: rgb(45 212 191); }
.col-layout-movable { padding-inline-end: 1.55rem !important; }
.col-reorder {
  position: absolute;
  top: 50%;
  right: 8px;
  transform: translateY(-50%);
  width: 16px;
  height: 24px;
  color: currentColor;
  opacity: .55;
  cursor: grab;
  touch-action: none;
  z-index: 1;
  display: inline-flex;
  align-items: center;
  justify-content: center;
}
.col-reorder:hover, .col-reorder:focus-visible { opacity: 1; }
.col-layout-dragging .col-reorder { cursor: grabbing; opacity: 1; }
.col-layout-before { box-shadow: inset 3px 0 rgb(99 102 241); }
.col-layout-after { box-shadow: inset -3px 0 rgb(99 102 241); }
</style>
