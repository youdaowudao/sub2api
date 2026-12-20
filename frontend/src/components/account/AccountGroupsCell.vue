<template>
  <div v-if="groups && groups.length > 0" class="admin-expand-to-cell relative max-w-56">
    <div class="admin-expand-to-cell flex gap-1" :class="stable ? 'w-48 flex-col' : 'flex-wrap'">
      <GroupBadge
        v-for="group in displayGroups"
        :key="group.id"
        :name="group.name"
        :platform="group.platform"
        :subscription-type="group.subscription_type"
        :rate-multiplier="group.rate_multiplier"
        :show-rate="false"
        :truncate="false"
        :title="group.name"
        :class="stable && 'min-h-6'"
        class="min-w-0 max-w-full"
      />
      <!-- 更多数量徽章 -->
      <button
        v-if="hiddenCount > 0 || unresolvedCount > 0"
        ref="moreButtonRef"
        type="button"
        :aria-expanded="showPopover"
        @click.stop="showPopover = !showPopover"
        class="self-start rounded-md bg-gray-100 px-1.5 py-0.5 text-left text-xs font-medium text-gray-600 transition-colors hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-300 dark:hover:bg-dark-500"
      >
        <span v-if="unresolvedCount">{{ t('admin.accounts.groupNamesUnavailable', { count: unresolvedCount }) }}</span>
        <span v-if="hiddenCount">{{ unresolvedCount ? ' · ' : '' }}+{{ hiddenCount }}</span>
      </button>
    </div>

    <!-- Popover 显示完整列表 -->
    <Teleport to="body">
      <Transition
        enter-active-class="transition duration-150 ease-out"
        enter-from-class="opacity-0 scale-95"
        enter-to-class="opacity-100 scale-100"
        leave-active-class="transition duration-100 ease-in"
        leave-from-class="opacity-100 scale-100"
        leave-to-class="opacity-0 scale-95"
      >
        <div
          v-if="showPopover"
          ref="popoverRef"
          class="fixed z-50 flex max-h-[calc(100vh-1rem)] min-w-48 max-w-[min(24rem,calc(100vw-1rem))] flex-col rounded-lg border border-gray-200 bg-white p-3 shadow-lg dark:border-dark-600 dark:bg-dark-800"
          :style="popoverStyle"
        >
          <div class="mb-2 flex shrink-0 items-center justify-between">
            <span class="text-xs font-medium text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.groupCountTotal', { count: groups.length }) }}
            </span>
            <button
              @click="showPopover = false"
              class="rounded p-0.5 text-gray-400 hover:bg-gray-100 hover:text-gray-600 dark:hover:bg-dark-700 dark:hover:text-gray-300"
            >
              <svg class="h-3.5 w-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
                <path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" />
              </svg>
            </button>
          </div>
          <div class="flex min-h-0 flex-wrap gap-1.5 max-h-64 overflow-y-auto">
            <GroupBadge
              v-for="group in orderedGroups"
              :key="group.id"
              :name="group.name"
              :platform="group.platform"
              :subscription-type="group.subscription_type"
              :rate-multiplier="group.rate_multiplier"
              :show-rate="false"
              :truncate="false"
              class="min-w-0 max-w-full"
            />
          </div>
        </div>
      </Transition>
    </Teleport>

    <!-- 点击外部关闭 popover -->
    <div
      v-if="showPopover"
      class="fixed inset-0 z-40"
      @click="showPopover = false"
    />
  </div>
  <span v-else class="text-sm text-gray-400 dark:text-dark-500">-</span>
</template>

<script setup lang="ts">
import { sortGroupsForDisplay } from '@/utils/groupDisplayOrder'

import { ref, computed, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import GroupBadge from '@/components/common/GroupBadge.vue'
import type { AdminGroupOption } from '@/types'

interface Props {
  groups: (Pick<AdminGroupOption, 'id' | 'name'> & Partial<AdminGroupOption> & { unresolved?: boolean })[] | null | undefined
  stable?: boolean
  maxDisplay?: number
}

const props = withDefaults(defineProps<Props>(), {
  maxDisplay: 4
})

const { t } = useI18n()

const moreButtonRef = ref<HTMLElement | null>(null)
const popoverRef = ref<HTMLElement | null>(null)
const showPopover = ref(false)

const orderedGroups = computed(() => sortGroupsForDisplay(props.groups ?? []))
const namedGroups = computed(() => orderedGroups.value.filter(group => !group.unresolved))
const unresolvedCount = computed(() => orderedGroups.value.length - namedGroups.value.length)
const displayGroups = computed(() => {
  const hasMore = unresolvedCount.value > 0 || namedGroups.value.length > props.maxDisplay
  return hasMore ? namedGroups.value.slice(0, Math.max(0, props.maxDisplay - 1)) : namedGroups.value
})
const hiddenCount = computed(() => namedGroups.value.length - displayGroups.value.length)

// Popover 位置样式
const popoverStyle = computed(() => {
  if (!moreButtonRef.value) return {}
  const rect = moreButtonRef.value.getBoundingClientRect()
  const viewportHeight = window.innerHeight
  const viewportWidth = window.innerWidth

  let top = rect.bottom + 8
  let left = rect.left

  // 如果下方空间不足，显示在上方
  if (top + 280 > viewportHeight) {
    top = Math.max(8, rect.top - 280)
  }

  // 如果右侧空间不足，向左偏移
  if (left + 384 > viewportWidth) {
    left = Math.max(8, viewportWidth - 392)
  }

  return {
    top: `${top}px`,
    left: `${left}px`
  }
})

// 关闭 popover 的键盘事件
const handleKeydown = (e: KeyboardEvent) => {
  if (e.key === 'Escape') {
    showPopover.value = false
  }
}

onMounted(() => {
  window.addEventListener('keydown', handleKeydown)
})

onUnmounted(() => {
  window.removeEventListener('keydown', handleKeydown)
})
</script>
